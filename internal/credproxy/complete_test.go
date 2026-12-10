package credproxy

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestComplete(t *testing.T) {
	var got struct {
		auth, beta, path string
		body             map[string]any
	}
	r := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		got.auth, got.beta, got.path = req.Header.Get("Authorization"), req.Header.Get("Anthropic-Beta"), req.URL.Path
		b, _ := io.ReadAll(req.Body)
		_ = json.Unmarshal(b, &got.body)
		_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"Fix the flaky login test"}]}`)
	})
	out, err := r.proxy.Complete(t.Context(), "claude-haiku-5-5", "Name it.", "the login test is flaky", 30)
	if err != nil || out != "Fix the flaky login test" {
		t.Fatalf("Complete = %q, %v", out, err)
	}
	if got.auth != "Bearer "+realToken || got.beta != oauthBeta || got.path != "/v1/messages" {
		t.Errorf("request: auth %q beta %q path %q", got.auth, got.beta, got.path)
	}
	if got.body["model"] != "claude-haiku-5-5" || !strings.Contains(toJSON(got.body["system"]), "Name it.") {
		t.Errorf("body = %v", got.body)
	}
}

func TestCompleteError(t *testing.T) {
	r := newRig(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"overloaded"}`, http.StatusServiceUnavailable)
	})
	if _, err := r.proxy.Complete(t.Context(), "m", "s", "p", 10); err == nil || !strings.Contains(err.Error(), "503") {
		t.Errorf("err = %v, want a 503 error", err)
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
