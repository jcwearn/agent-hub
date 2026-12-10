package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/jcwearn/agent-hub/internal/secrets"
	"github.com/jcwearn/agent-hub/internal/store"
)

// secretBody is the answer to a secret card. There is no free text: a
// value field, or any other, is refused by the strict decode.
type secretBody struct {
	Response string `json:"response"`
	Reason   string `json:"reason"`
}

// answerSecret records the user's answer to a secret card. Approve and
// created first re-check the ExternalSecret on the branch, and refuse if
// anything the card showed has changed. Approve answers 200 with the card;
// created and declined send the agent a message, starting the session if it
// is stopped, and answer 202 with it, like postMessage.
func (s *Server) answerSecret(w http.ResponseWriter, r *http.Request) {
	chat, id, user := s.opts.Chat, s.chatID(r), userFrom(r.Context())
	var body secretBody
	if !decodeLimit(w, r, &body, maxBody) {
		return
	}
	var want string
	switch body.Response {
	case store.SecretApprove:
		want = store.SecretNeedsApproval
	case store.SecretCreated:
		want = store.SecretPending
	case store.SecretDecline:
		if _, ok := store.SecretReasons[body.Reason]; !ok {
			writeError(w, http.StatusUnprocessableEntity, "declined needs a reason: wrong_keys, not_now, use_handoff or other")
			return
		}
	default:
		writeError(w, http.StatusUnprocessableEntity, "response must be approve, created or declined")
		return
	}
	if want != "" && body.Reason != "" {
		writeError(w, http.StatusUnprocessableEntity, "only declined takes a reason")
		return
	}
	requestID := r.PathValue("requestId")
	card, err := chat.Store.SecretRequest(r.Context(), id, requestID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such card")
		return
	case err != nil:
		writeStoreError(w, r, err)
		return
	}

	var checked string
	if want != "" {
		if card.Status != want {
			writeError(w, http.StatusConflict, store.ErrSecretState.Error())
			return
		}
		if chat.Secrets == nil {
			writeError(w, http.StatusServiceUnavailable, "agent-hub has no GitHub App, so it cannot re-check the ExternalSecret")
			return
		}
		res, err := chat.Secrets.Check(r.Context(), id, card.Repo, card.Branch, secrets.Request{Path: card.Path, Keys: keyNames(card)})
		var refusal *secrets.Refusal
		switch {
		case errors.As(err, &refusal):
			writeError(w, http.StatusConflict, "the ExternalSecret changed since the card was raised ("+refusal.Reason+"); decline it and ask the agent to call request_secret again")
			return
		case err != nil:
			slog.Warn("secret re-check", "thread", id, "card", requestID, "err", err)
			writeError(w, http.StatusBadGateway, "agent-hub could not re-check the branch on GitHub; try again")
			return
		case !sameCard(card, res):
			writeError(w, http.StatusConflict, "the ExternalSecret changed since the card was raised; decline it and ask the agent to call request_secret again")
			return
		}
		checked = res.Commit
	}

	card, msg, events, err := chat.Store.DecideSecretRequest(r.Context(), id, requestID, body.Response, body.Reason, checked, user, secretMessage)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such card")
		return
	case errors.Is(err, store.ErrSecretState):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		writeStoreError(w, r, err)
		return
	}
	for _, ev := range events {
		chat.Broker.PublishEvent(ev)
	}
	payload, _ := json.Marshal(map[string]any{"branch": card.Branch, "names": card.Names, "keys": keyNames(card),
		"checkedCommit": checked, "reason": body.Reason})
	if _, err := chat.Store.Audit(r.Context(), store.AuditEvent{
		Actor: user, ThreadID: &id, Kind: "secret", Target: card.Repo + ":" + card.Path, Decision: body.Response, Payload: payload,
	}); err != nil {
		slog.Error("audit secret answer", "thread", id, "err", err)
	}
	if msg == nil {
		writeJSON(w, http.StatusOK, card)
		return
	}
	s.deliver(w, r, *msg)
}

// sameCard reports whether a re-check found what the card shows: the same
// file, namespace and ExternalSecrets, and each key with the same store,
// class and reasons.
func sameCard(card store.SecretRequest, res secrets.Result) bool {
	if card.Digest != res.Digest || card.Namespace != res.Namespace || !slices.Equal(card.Names, res.Names) ||
		len(card.Keys) != len(res.Keys) {
		return false
	}
	for i, k := range card.Keys {
		got := res.Keys[i]
		if k.Name != got.Name || k.Store != got.Store || k.Class != string(got.Class) || !slices.Equal(k.Reasons, got.Reasons) {
			return false
		}
	}
	return true
}

func keyNames(card store.SecretRequest) []string {
	names := make([]string, len(card.Keys))
	for i, k := range card.Keys {
		names[i] = k.Name
	}
	return names
}

// secretMessage is how an answered secret card reaches the agent. It holds
// nothing the user typed: the decline reason is one of a fixed list.
func secretMessage(card store.SecretRequest) string {
	head := fmt.Sprintf("Secret card %s (%s %s): ", card.RequestID, card.Repo, card.Path)
	if card.Status == store.SecretDeclined {
		return head + "the user declined it: " + store.SecretReasons[card.Reason] + "."
	}
	return head + "the user created " + strings.Join(keyNames(card), ", ") + " in Bitwarden. Mark the PR ready " +
		"for review when the rest of it is ready. After the merge you will be told to confirm the ExternalSecret is SecretSynced."
}
