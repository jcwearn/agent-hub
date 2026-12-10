package relay

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"unicode"
	"unicode/utf8"

	"github.com/jcwearn/agent-hub/internal/secrets"
	"github.com/jcwearn/agent-hub/internal/sessions"
	"github.com/jcwearn/agent-hub/internal/store"
)

// SecretChecker runs the ExternalSecret check for a thread's request.
type SecretChecker interface {
	Check(ctx context.Context, threadID int64, repo, branch string, req secrets.Request) (secrets.Result, error)
}

// SecretStore records secret cards.
type SecretStore interface {
	RaiseSecretRequest(ctx context.Context, r store.SecretRequest) (store.SecretRequest, store.Event, error)
	Audit(ctx context.Context, e store.AuditEvent) (store.AuditEvent, error)
}

// Limits on a request_secret body. agent-host's zod schema mirrors them.
const (
	maxSecretBody        = 32 << 10
	maxSecretKeys        = 50
	maxSecretRepo        = 200
	maxSecretBranch      = 255
	maxSecretPath        = 512
	maxSecretName        = 200
	maxSecretDescription = 300
	maxAuditReason       = 1024
)

type secretKeyBody struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Kind        string `json:"kind"`
}

type secretBody struct {
	Repo   string          `json:"repo"`
	Branch string          `json:"branch"`
	Path   string          `json:"path"`
	Keys   []secretKeyBody `json:"keys"`
}

// validate checks the body's shape; the check itself judges the content.
func (b secretBody) validate() string {
	switch {
	case b.Repo == "" || len(b.Repo) > maxSecretRepo:
		return fmt.Sprintf("repo must be owner/name, at most %d characters", maxSecretRepo)
	case b.Branch == "" || len(b.Branch) > maxSecretBranch:
		return fmt.Sprintf("branch must be given, at most %d characters", maxSecretBranch)
	case b.Path == "" || len(b.Path) > maxSecretPath:
		return fmt.Sprintf("path must be given, at most %d characters", maxSecretPath)
	case len(b.Keys) == 0 || len(b.Keys) > maxSecretKeys:
		return fmt.Sprintf("keys must list 1 to %d Bitwarden names", maxSecretKeys)
	}
	for _, k := range b.Keys {
		switch {
		case k.Name == "" || len(k.Name) > maxSecretName:
			return fmt.Sprintf("each key needs a name of at most %d characters", maxSecretName)
		case k.Kind != "entered" && k.Kind != "random":
			return fmt.Sprintf("key %s: kind must be entered or random", k.Name)
		case !oneLine(k.Description, maxSecretDescription):
			return fmt.Sprintf("key %s: description must be one line of 1 to %d printable characters", k.Name, maxSecretDescription)
		}
	}
	return ""
}

// oneLine reports whether s is 1 to limit printable characters, with no line
// breaks, control or formatting characters (bidi overrides among them).
func oneLine(s string, limit int) bool {
	if s == "" || utf8.RuneCountInString(s) > limit || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// RequestSecret answers agent-host's request_secret tool: POST
// /session/secrets. It checks the ExternalSecret on the thread's branch
// and, if it passes, raises a secret card: needs_approval when any key
// needs approving, else pending. Values never pass through: the body is
// decoded strictly, so a value field (or any other) is a 400. Every
// outcome is audited. It must sit behind sessions.Authenticate.
func RequestSecret(st SecretStore, chk SecretChecker, publish func(store.Event)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, ok := sessions.SessionFrom(r.Context())
		if !ok {
			http.Error(w, "no session", http.StatusUnauthorized)
			return
		}
		var body secretBody
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSecretBody))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || dec.Decode(&struct{}{}) != io.EOF {
			writeRepoJSON(w, http.StatusBadRequest, map[string]string{"error": "the body must be {repo, branch, path, keys: [{name, description, kind}]} and nothing else; never send a secret value"})
			return
		}
		if msg := body.validate(); msg != "" {
			writeRepoJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
			return
		}
		actor := fmt.Sprintf("session:%d", sess.ID)
		names := make([]string, len(body.Keys))
		for i, k := range body.Keys {
			names[i] = k.Name
		}
		audit := func(decision, reason string, res secrets.Result) {
			payload := map[string]any{"branch": body.Branch, "keys": names}
			if res.Commit != "" {
				payload["commit"], payload["names"] = res.Commit, res.Names
			}
			if reason != "" {
				payload["reason"] = truncate(reason, maxAuditReason)
			}
			raw, _ := json.Marshal(payload)
			if _, err := st.Audit(r.Context(), store.AuditEvent{
				Actor: actor, ThreadID: &sess.ThreadID, Kind: "secret", Target: body.Repo + ":" + body.Path,
				Decision: decision, Payload: raw,
			}); err != nil {
				slog.Error("audit secret request", "thread", sess.ThreadID, "err", err)
			}
		}

		res, err := chk.Check(r.Context(), sess.ThreadID, body.Repo, body.Branch, secrets.Request{Path: body.Path, Keys: names})
		var refusal *secrets.Refusal
		switch {
		case errors.As(err, &refusal):
			audit("refused", refusal.Reason, res)
			writeRepoJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": refusal.Reason})
			return
		case err != nil:
			slog.Warn("secret check", "thread", sess.ThreadID, "err", err)
			writeRepoJSON(w, http.StatusBadGateway, map[string]string{"error": "agent-hub could not read the branch from GitHub; try again"})
			return
		}

		specs := map[string]secretKeyBody{}
		for _, k := range body.Keys {
			specs[k.Name] = k
		}
		card := store.SecretRequest{
			ThreadID: sess.ThreadID, RequestID: rand.Text(), Repo: res.Repo, Branch: body.Branch, Path: body.Path,
			Namespace: res.Namespace, Names: res.Names, Commit: res.Commit, MergeBase: res.MergeBase,
			MainCommit: res.MainCommit, Digest: res.Digest, Status: store.SecretPending,
		}
		if res.Approval() {
			card.Status = store.SecretNeedsApproval
		}
		for _, k := range res.Keys {
			card.Keys = append(card.Keys, store.SecretKey{
				Name: k.Name, Store: k.Store, Class: string(k.Class), Reasons: k.Reasons,
				Description: specs[k.Name].Description, Kind: specs[k.Name].Kind,
			})
		}
		card, ev, err := st.RaiseSecretRequest(r.Context(), card)
		switch {
		case errors.Is(err, store.ErrSecretOpen):
			audit("open", err.Error(), res)
			writeRepoJSON(w, http.StatusConflict, map[string]string{"error": err.Error() + "; wait for the answer before asking again"})
			return
		case errors.Is(err, store.ErrSecretLimit):
			audit("limit", err.Error(), res)
			writeRepoJSON(w, http.StatusTooManyRequests, map[string]string{"error": fmt.Sprintf("%s (%d); wait for the user to answer one", err, store.MaxOpenSecrets)})
			return
		case err != nil:
			slog.Error("raise secret card", "thread", sess.ThreadID, "err", err)
			writeRepoJSON(w, http.StatusInternalServerError, map[string]string{"error": "agent-hub could not record the card"})
			return
		}
		publish(ev)
		audit(card.Status, "", res)
		type keyOut struct {
			Name    string   `json:"name"`
			Class   string   `json:"class"`
			Reasons []string `json:"reasons,omitempty"`
		}
		out := struct {
			ID       string   `json:"id"`
			Approval bool     `json:"approval"`
			Keys     []keyOut `json:"keys"`
		}{ID: card.RequestID, Approval: card.Status == store.SecretNeedsApproval}
		for _, k := range card.Keys {
			out.Keys = append(out.Keys, keyOut{Name: k.Name, Class: k.Class, Reasons: k.Reasons})
		}
		writeRepoJSON(w, http.StatusOK, out)
	}
}

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
