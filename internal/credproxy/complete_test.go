package credproxy

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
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

func TestLimitedUntil(t *testing.T) {
	r := newRig(t, nil)
	p := r.proxy
	now := time.Now()
	reset := now.Add(2 * time.Hour).Truncate(time.Second)

	p.noteLimit(http.Header{"Anthropic-Ratelimit-Unified-Reset": {strconv.FormatInt(reset.Unix(), 10)}, "Retry-After": {"5"}}, now)
	if got := p.LimitedUntil(); !got.Equal(reset) {
		t.Errorf("unified reset: %v, want %v", got, reset)
	}
	p.noteLimit(http.Header{"Retry-After": {"600"}}, now)
	if got := p.LimitedUntil(); !got.Equal(now.Add(10 * time.Minute)) {
		t.Errorf("retry-after: %v", got)
	}
	p.noteLimit(http.Header{}, now)
	if got := p.LimitedUntil(); !got.IsZero() {
		t.Errorf("no header: %v", got)
	}
	p.noteLimit(http.Header{"Retry-After": {"0"}}, now.Add(-time.Minute))
	if got := p.LimitedUntil(); !got.IsZero() {
		t.Errorf("past: %v", got)
	}
}

func TestA429IsNoted(t *testing.T) {
	reset := time.Now().Add(time.Hour).Truncate(time.Second)
	r := newRig(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Anthropic-Ratelimit-Unified-Reset", strconv.FormatInt(reset.Unix(), 10))
		w.WriteHeader(http.StatusTooManyRequests)
	})
	if res := r.do(t, http.MethodPost, "/anthropic/v1/messages", sessionToken, nil); res.code != http.StatusTooManyRequests {
		t.Fatalf("code = %d", res.code)
	}
	if got := r.proxy.LimitedUntil(); !got.Equal(reset) {
		t.Errorf("LimitedUntil = %v, want %v", got, reset)
	}
}
