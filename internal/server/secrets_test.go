package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jcwearn/agent-hub/internal/secrets"
	"github.com/jcwearn/agent-hub/internal/store"
)

// fakeChecker answers the ExternalSecret check with whatever the test set.
type fakeChecker struct {
	mu    sync.Mutex
	res   func(path string) (secrets.Result, error)
	calls []string
}

func (f *fakeChecker) Check(_ context.Context, threadID int64, repo, branch string, req secrets.Request) (secrets.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("%d %s %s %s %v", threadID, repo, branch, req.Path, req.Keys))
	return f.res(req.Path)
}

func (f *fakeChecker) set(res func(path string) (secrets.Result, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.res = res
}

// checked is what the check finds for path: its one key is own, unless the
// path says otherwise.
func checked(path string) (secrets.Result, error) {
	k := secrets.Key{Name: "demo.demo-app.TOKEN", Store: "bitwarden", Class: secrets.Own}
	if strings.Contains(path, "risky") {
		k = secrets.Key{Name: "demo.demo-app.TOKEN", Store: "bitwarden", Class: secrets.Approval, Reasons: []string{"shared credential"}}
	}
	return secrets.Result{Repo: "octo/cluster", Commit: "head1", MergeBase: "base1", MainCommit: "main1", Digest: "d-" + path,
		Namespace: "demo", Names: []string{"demo-app"}, Keys: []secrets.Key{k}}, nil
}

func (r *chatRig) requestSecret(t *testing.T, body string) (code int, out map[string]any) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, r.host+"/session/secrets", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+hostToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func secretReq(path string) string {
	return fmt.Sprintf(`{"repo":"octo/cluster","branch":"agent/demo","path":%q,"keys":[{"name":"demo.demo-app.TOKEN","description":"API token for the demo app","kind":"random"}]}`, path)
}

func TestRequestSecret(t *testing.T) {
	r := newChatRig(t)
	ctx := t.Context()
	if _, err := r.sessions.Ensure(ctx, r.thread.ID, "me"); err != nil {
		t.Fatal(err)
	}
	r.checker.set(checked)
	live := r.subscribe(t, "")

	// No value can come in, nor any field the endpoint does not know.
	for _, body := range []string{
		`{"repo":"octo/cluster","branch":"agent/demo","path":"apps/demo/es.yaml","value":"hunter2","keys":[{"name":"demo.demo-app.TOKEN","description":"d","kind":"random"}]}`,
		`{"repo":"octo/cluster","branch":"agent/demo","path":"apps/demo/es.yaml","keys":[{"name":"demo.demo-app.TOKEN","description":"d","kind":"entered","value":"hunter2"}]}`,
		`{"repo":"octo/cluster","branch":"agent/demo","path":"apps/demo/es.yaml","keys":[]}`,
		`{"repo":"octo/cluster","branch":"agent/demo","path":"apps/demo/es.yaml","keys":[{"name":"demo.demo-app.TOKEN","description":"d","kind":"generated"}]}`,
		`{"repo":"octo/cluster","branch":"agent/demo","path":"apps/demo/es.yaml","keys":[{"name":"demo.demo-app.TOKEN","description":"two\nlines","kind":"random"}]}`,
		`{"repo":"octo/cluster","branch":"agent/demo","path":"apps/demo/es.yaml","keys":[{"name":"demo.demo-app.TOKEN","description":"safe\u202e","kind":"random"}]}`,
		`{"repo":"octo/cluster","branch":"agent/demo","path":"apps/demo/es.yaml","keys":[{"name":"demo.demo-app.TOKEN","description":"","kind":"random"}]}`,
		secretReq("apps/demo/es.yaml") + `{}`,
		`not json`,
	} {
		if code, out := r.requestSecret(t, body); code != http.StatusBadRequest {
			t.Errorf("%s = %d %v; want 400", body, code, out)
		}
	}
	if len(r.checker.calls) != 0 {
		t.Errorf("checked a bad body: %v", r.checker.calls)
	}

	// A refusal reaches the agent, and is audited.
	r.checker.set(func(string) (secrets.Result, error) {
		return secrets.Result{}, &secrets.Refusal{Reason: "spec.dataFrom is not accepted"}
	})
	if code, out := r.requestSecret(t, secretReq("apps/demo/es.yaml")); code != http.StatusUnprocessableEntity || out["error"] != "spec.dataFrom is not accepted" {
		t.Errorf("refused = %d %v", code, out)
	}
	r.checker.set(func(string) (secrets.Result, error) { return secrets.Result{}, errors.New("GitHub is down") })
	if code, out := r.requestSecret(t, secretReq("apps/demo/es.yaml")); code != http.StatusBadGateway || strings.Contains(fmt.Sprint(out), "down") {
		t.Errorf("GitHub error = %d %v", code, out)
	}

	r.checker.set(checked)
	code, out := r.requestSecret(t, secretReq("apps/demo/es.yaml"))
	if code != http.StatusOK || out["approval"] != false || out["id"] == "" {
		t.Fatalf("raised = %d %v", code, out)
	}
	if call := r.checker.calls[len(r.checker.calls)-1]; call != fmt.Sprintf("%d octo/cluster agent/demo apps/demo/es.yaml [demo.demo-app.TOKEN]", r.thread.ID) {
		t.Errorf("check call = %s", call)
	}
	var raised store.SecretRequest
	_ = json.Unmarshal(live.expect(t, store.EventSecretRequest)[0].stored().Payload, &raised)
	if raised.RequestID != out["id"] || raised.Status != store.SecretPending || raised.Keys[0].Description != "API token for the demo app" ||
		raised.Keys[0].Kind != "random" || raised.Digest != "d-apps/demo/es.yaml" || raised.Repo != "octo/cluster" {
		t.Errorf("secret_request event = %+v", raised)
	}

	if code, _ := r.requestSecret(t, secretReq("apps/demo/es.yaml")); code != http.StatusConflict {
		t.Errorf("second card for the file = %d", code)
	}
	code, out = r.requestSecret(t, secretReq("apps/demo/risky.yaml"))
	if code != http.StatusOK || out["approval"] != true {
		t.Errorf("risky = %d %v", code, out)
	}
	if code, _ := r.requestSecret(t, secretReq("apps/demo/third.yaml")); code != http.StatusOK {
		t.Errorf("third = %d", code)
	}
	if code, _ := r.requestSecret(t, secretReq("apps/demo/fourth.yaml")); code != http.StatusTooManyRequests {
		t.Errorf("fourth open card = %d", code)
	}

	audit, _ := r.st.AuditForThread(ctx, r.thread.ID)
	var decisions []string
	for _, a := range audit {
		if a.Kind == "secret" {
			decisions = append(decisions, a.Decision)
			if strings.Contains(string(a.Payload), "API token") {
				t.Errorf("audit holds a description: %s", a.Payload)
			}
		}
	}
	if got := strings.Join(decisions, " "); got != "refused pending open needs_approval pending limit" {
		t.Errorf("audit decisions = %s", got)
	}
}

func TestAnswerSecret(t *testing.T) {
	r := newChatRig(t)
	ctx := t.Context()
	if _, err := r.sessions.Ensure(ctx, r.thread.ID, "me"); err != nil {
		t.Fatal(err)
	}
	r.checker.set(checked)
	raise := func(path string) string {
		code, out := r.requestSecret(t, secretReq(path))
		if code != http.StatusOK {
			t.Fatalf("raise %s = %d %v", path, code, out)
		}
		return out["id"].(string)
	}
	own, risky := raise("apps/demo/es.yaml"), raise("apps/demo/risky.yaml")
	live := r.subscribe(t, "")
	live.expect(t, store.EventSecretRequest, store.EventSecretRequest)

	for _, c := range []struct {
		body string
		want int
	}{
		{`{"response":"created","value":"hunter2"}`, http.StatusBadRequest},
		{`{"response":"created","text":"x"}`, http.StatusBadRequest},
		{`{"response":"maybe"}`, http.StatusUnprocessableEntity},
		{`{"response":"created","reason":"not_now"}`, http.StatusUnprocessableEntity},
		{`{"response":"declined"}`, http.StatusUnprocessableEntity},
		{`{"response":"declined","reason":"the value is hunter2"}`, http.StatusUnprocessableEntity},
		{`{"response":"approve"}`, http.StatusConflict}, // pending, not needs_approval
	} {
		if code, body := r.call(t, http.MethodPost, "/secrets/"+own, c.body); code != c.want {
			t.Errorf("%s = %d %s; want %d", c.body, code, body, c.want)
		}
	}
	if code, _ := r.call(t, http.MethodPost, "/secrets/nope", `{"response":"created"}`); code != http.StatusNotFound {
		t.Errorf("unknown card = %d", code)
	}
	// Another thread cannot reach the card.
	other, _ := r.st.CreateThread(ctx, "other", "me")
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("%s/api/threads/%d/secrets/%s", r.ui, other.ID, own), strings.NewReader(`{"response":"created"}`))
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Errorf("another thread = %v %v", resp, err)
	} else {
		_ = resp.Body.Close()
	}
	if r.checker.calls[len(r.checker.calls)-1] != fmt.Sprintf("%d octo/cluster agent/demo apps/demo/risky.yaml [demo.demo-app.TOKEN]", r.thread.ID) {
		t.Errorf("checked before the state was right: %v", r.checker.calls)
	}

	// A re-check that finds anything different refuses.
	for name, change := range map[string]func(*secrets.Result){
		"digest": func(res *secrets.Result) { res.Digest = "other" },
		"reasons": func(res *secrets.Result) {
			res.Keys[0].Reasons = append(res.Keys[0].Reasons, `the branch also changes "clusters/x"`)
		},
		"class":     func(res *secrets.Result) { res.Keys[0].Class = secrets.Own },
		"namespace": func(res *secrets.Result) { res.Namespace = "other" },
		"names":     func(res *secrets.Result) { res.Names = []string{"demo-app", "demo-db"} },
	} {
		r.checker.set(func(p string) (secrets.Result, error) { res, _ := checked(p); change(&res); return res, nil })
		if code, body := r.call(t, http.MethodPost, "/secrets/"+risky, `{"response":"approve"}`); code != http.StatusConflict || !strings.Contains(body, "changed") {
			t.Errorf("%s changed: approve = %d %s", name, code, body)
		}
	}
	r.checker.set(func(string) (secrets.Result, error) { return secrets.Result{}, &secrets.Refusal{Reason: "no file"} })
	if code, _ := r.call(t, http.MethodPost, "/secrets/"+risky, `{"response":"approve"}`); code != http.StatusConflict {
		t.Errorf("refused re-check = %d", code)
	}
	r.checker.set(func(string) (secrets.Result, error) { return secrets.Result{}, errors.New("down") })
	if code, _ := r.call(t, http.MethodPost, "/secrets/"+risky, `{"response":"approve"}`); code != http.StatusBadGateway {
		t.Errorf("GitHub down = %d", code)
	}

	// Unchanged: approve, then created.
	r.checker.set(func(p string) (secrets.Result, error) { res, err := checked(p); res.Commit = "head2"; return res, err })
	code, body := r.call(t, http.MethodPost, "/secrets/"+risky, `{"response":"approve"}`)
	var card store.SecretRequest
	_ = json.Unmarshal([]byte(body), &card)
	if code != http.StatusOK || card.Status != store.SecretPending || card.CheckedCommit != "head2" || card.ApprovedBy != "local" {
		t.Fatalf("approve = %d %s", code, body)
	}
	live.expect(t, store.EventSecretDecision)

	code, body = r.call(t, http.MethodPost, "/secrets/"+risky, `{"response":"created"}`)
	if code != http.StatusAccepted {
		t.Fatalf("created = %d %s", code, body)
	}
	events := live.expect(t, store.EventUserMessage, store.EventSecretDecision)
	var msg store.Message
	_ = json.Unmarshal(events[0].stored().Payload, &msg)
	if !strings.HasPrefix(msg.Text, "Secret card "+risky+" (octo/cluster apps/demo/risky.yaml): the user created demo.demo-app.TOKEN in Bitwarden.") {
		t.Errorf("message = %q", msg.Text)
	}
	if code, _ := r.call(t, http.MethodPost, "/secrets/"+risky, `{"response":"created"}`); code != http.StatusConflict {
		t.Errorf("created twice = %d", code)
	}

	// Without a GitHub App nothing can be re-checked, but declining works.
	r.chat.Secrets = nil
	if code, _ := r.call(t, http.MethodPost, "/secrets/"+own, `{"response":"created"}`); code != http.StatusServiceUnavailable {
		t.Errorf("created without GitHub = %d", code)
	}
	code, body = r.call(t, http.MethodPost, "/secrets/"+own, `{"response":"declined","reason":"use_handoff"}`)
	if code != http.StatusAccepted {
		t.Fatalf("declined = %d %s", code, body)
	}
	events = live.expect(t, store.EventUserMessage, store.EventSecretDecision)
	_ = json.Unmarshal(events[0].stored().Payload, &msg)
	if msg.Text != "Secret card "+own+" (octo/cluster apps/demo/es.yaml): the user declined it: raise a request_user_action handoff instead." {
		t.Errorf("decline message = %q", msg.Text)
	}

	audit, _ := r.st.AuditForThread(ctx, r.thread.ID)
	var decisions []string
	for _, a := range audit {
		if a.Kind == "secret" && a.Actor == "local" {
			decisions = append(decisions, a.Decision)
		}
	}
	if got := strings.Join(decisions, " "); got != "approve created declined" {
		t.Errorf("audit = %s", got)
	}
}
