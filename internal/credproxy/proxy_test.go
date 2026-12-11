package credproxy

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/jcwearn/agent-hub/internal/sessions"
	"github.com/jcwearn/agent-hub/internal/store"
)

const (
	realToken    = "real-oauth-token-xyz"
	sessionToken = "session-token-abc"
	secretBody   = "SECRET-PROMPT-TEXT"
)

// liveTokens is a TokenLookup with one live session, on thread 7.
type liveTokens struct {
	mu      sync.Mutex
	revoked bool
}

func (l *liveTokens) SessionByTokenHash(_ context.Context, hash []byte) (store.Session, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.revoked || !bytes.Equal(hash, sessions.HashToken(sessionToken)) {
		return store.Session{}, store.ErrNotFound
	}
	return store.Session{ID: 3, ThreadID: 7, State: store.SessionRunning}, nil
}

type seen struct {
	method, path, query string
	header              http.Header
	body                string
}

type rig struct {
	url      string
	proxy    *Proxy
	reg      *prometheus.Registry
	tokens   *liveTokens
	file     string
	upstream chan seen
	logs     *syncBuffer
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// newRig wires the proxy as the controller does, in front of upstream.
func newRig(t *testing.T, upstream http.HandlerFunc) *rig {
	t.Helper()
	r := &rig{reg: prometheus.NewRegistry(), tokens: &liveTokens{}, upstream: make(chan seen, 10), logs: &syncBuffer{}}

	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(r.logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	if upstream == nil {
		upstream = func(w http.ResponseWriter, req *http.Request) {
			b, _ := io.ReadAll(req.Body)
			r.upstream <- seen{req.Method, req.URL.Path, req.URL.RawQuery, req.Header.Clone(), string(b)}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"type":"message"}`)
		}
	}
	up := httptest.NewServer(upstream)
	t.Cleanup(up.Close)
	u, _ := url.Parse(up.URL)

	r.file = filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(r.file, []byte(realToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := New(Config{Upstream: u, TokenFile: r.file}, r.reg)
	if err != nil {
		t.Fatal(err)
	}
	r.proxy = p
	mux := http.NewServeMux()
	mux.Handle("/anthropic/", http.StripPrefix("/anthropic", p))
	srv := httptest.NewServer(sessions.Authenticate(r.tokens, func(int64) {}, mux))
	t.Cleanup(srv.Close)
	r.url = srv.URL
	return r
}

type result struct {
	code   int
	header http.Header
	body   string
}

func (r *rig) request(t *testing.T, method, path, token string, header http.Header) *http.Request {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), method, r.url+path, strings.NewReader(`{"prompt":"`+secretBody+`"}`))
	for k, vs := range header {
		req.Header[k] = vs
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

// do sends a request and reads the whole response.
func (r *rig) do(t *testing.T, method, path, token string, header http.Header) result {
	t.Helper()
	resp, err := http.DefaultClient.Do(r.request(t, method, path, token, header))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return result{resp.StatusCode, resp.Header, string(b)}
}

func TestForwardsWithTheRealToken(t *testing.T) {
	r := newRig(t, nil)
	resp := r.do(t, http.MethodPost, "/anthropic/v1/messages?beta=true", sessionToken, http.Header{
		"X-Api-Key":      {"placeholder"},
		"Cookie":         {"a=b"},
		"Anthropic-Beta": {"fine-grained-tool-streaming-2025-05-14, oauth-2025-04-20", "interleaved-thinking-2025-05-14"},
	})
	if resp.code != http.StatusOK || resp.body != `{"type":"message"}` {
		t.Fatalf("response = %d %s", resp.code, resp.body)
	}

	got := <-r.upstream
	if got.method != http.MethodPost || got.path != "/v1/messages" || got.query != "beta=true" {
		t.Errorf("upstream got %s %s?%s", got.method, got.path, got.query)
	}
	if a := got.header.Get("Authorization"); a != "Bearer "+realToken {
		t.Errorf("upstream Authorization = %q", a)
	}
	if want := "fine-grained-tool-streaming-2025-05-14,interleaved-thinking-2025-05-14,oauth-2025-04-20"; got.header.Get("Anthropic-Beta") != want {
		t.Errorf("Anthropic-Beta = %q, want %q", got.header.Get("Anthropic-Beta"), want)
	}
	for _, h := range []string{"X-Api-Key", "Cookie", "X-Forwarded-For"} {
		if v := got.header.Get(h); v != "" {
			t.Errorf("upstream got %s: %q", h, v)
		}
	}
	for k, vs := range got.header {
		if strings.Contains(strings.Join(vs, ","), sessionToken) {
			t.Errorf("the session token reached upstream in %s", k)
		}
	}
	if !strings.Contains(got.body, secretBody) {
		t.Error("request body not forwarded")
	}

	for k, vs := range resp.header {
		if strings.Contains(strings.Join(vs, ","), realToken) {
			t.Errorf("the real token is in the response header %s", k)
		}
	}
	if strings.Contains(resp.body, realToken) {
		t.Error("the real token is in the response body")
	}
}

func TestOnlyTheAllowedEndpoints(t *testing.T) {
	r := newRig(t, nil)
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/anthropic/v1/messages/count_tokens"},
		{http.MethodHead, "/anthropic/api/hello"},
	} {
		if resp := r.do(t, c.method, c.path, sessionToken, nil); resp.code != http.StatusOK {
			t.Errorf("%s %s = %d, want 200", c.method, c.path, resp.code)
		}
		<-r.upstream
	}

	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/anthropic/v1/messages"},
		{http.MethodPost, "/anthropic/api/hello"},
		{http.MethodPost, "/anthropic/v1/messages/batches"},
		{http.MethodGet, "/anthropic/v1/models"},
		{http.MethodPost, "/anthropic/v1/files"},
		{http.MethodPost, "/anthropic/v1/messages/"},
		{http.MethodPost, "/anthropic/api/oauth/claude_cli/create_api_key"},
		{http.MethodPost, "/anthropic/v1/messages/../../v1/organizations"},
	} {
		if resp := r.do(t, c.method, c.path, sessionToken, nil); resp.code != http.StatusForbidden &&
			resp.code != http.StatusMovedPermanently && resp.code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want refused", c.method, c.path, resp.code)
		}
	}
	select {
	case s := <-r.upstream:
		t.Errorf("a refused request reached upstream: %s %s", s.method, s.path)
	default:
	}
	if n := testutil.ToFloat64(r.proxy.requests.WithLabelValues("7", "403")); n < 5 {
		t.Errorf("403 count = %v", n)
	}
}

func TestSessionTokenRequired(t *testing.T) {
	r := newRig(t, nil)
	for _, token := range []string{"", "wrong", realToken} {
		if resp := r.do(t, http.MethodPost, "/anthropic/v1/messages", token, nil); resp.code != http.StatusUnauthorized {
			t.Errorf("token %q: %d, want 401", token, resp.code)
		}
	}
	r.tokens.mu.Lock()
	r.tokens.revoked = true
	r.tokens.mu.Unlock()
	if resp := r.do(t, http.MethodPost, "/anthropic/v1/messages", sessionToken, nil); resp.code != http.StatusUnauthorized {
		t.Errorf("revoked token: %d, want 401", resp.code)
	}
	if len(r.upstream) != 0 {
		t.Error("an unauthenticated request reached upstream")
	}
}

func TestStreamsWithoutBuffering(t *testing.T) {
	release := make(chan struct{})
	r := newRig(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: content_block_delta\ndata: {}\n\n")
		w.(http.Flusher).Flush()
		<-release
		_, _ = io.WriteString(w, "event: message_stop\ndata: {}\n\n")
	})
	defer close(release)

	resp, err := http.DefaultClient.Do(r.request(t, http.MethodPost, "/anthropic/v1/messages", sessionToken, nil))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	line := make(chan string, 1)
	go func() {
		l, _ := bufio.NewReader(resp.Body).ReadString('\n')
		line <- l
	}()
	select {
	case l := <-line:
		if l != "event: content_block_delta\n" {
			t.Errorf("first line = %q", l)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the first delta was held back until the stream ended")
	}
}

func TestTokenReload(t *testing.T) {
	r := newRig(t, nil)
	send := func() string {
		r.do(t, http.MethodPost, "/anthropic/v1/messages", sessionToken, nil)
		return (<-r.upstream).header.Get("Authorization")
	}
	if got := send(); got != "Bearer "+realToken {
		t.Fatalf("Authorization = %q", got)
	}

	if err := os.WriteFile(r.file, []byte("rotated-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(r.file, later, later); err != nil {
		t.Fatal(err)
	}
	if got := send(); got != "Bearer rotated-token" {
		t.Errorf("after rotation Authorization = %q", got)
	}

	// While the kubelet swaps the files, the last token is used.
	if err := os.Remove(r.file); err != nil {
		t.Fatal(err)
	}
	if got := send(); got != "Bearer rotated-token" {
		t.Errorf("with the file missing Authorization = %q", got)
	}
}

func TestNewNeedsAToken(t *testing.T) {
	u, _ := url.Parse("https://api.example")
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty")
	_ = os.WriteFile(empty, []byte(" \n"), 0o600)
	for _, file := range []string{filepath.Join(dir, "missing"), empty} {
		if _, err := New(Config{Upstream: u, TokenFile: file}, prometheus.NewRegistry()); err == nil {
			t.Errorf("New with %s: no error", filepath.Base(file))
		}
	}
}

func TestLogsHoldNoSecrets(t *testing.T) {
	r := newRig(t, nil)
	r.do(t, http.MethodPost, "/anthropic/v1/messages?beta=true", sessionToken, http.Header{"X-Api-Key": {"placeholder"}})
	<-r.upstream
	r.do(t, http.MethodGet, "/anthropic/v1/models", sessionToken, nil)

	logs := r.logs.String()
	for _, want := range []string{"path=/v1/messages", "status=200", "thread=7", "path=/v1/models"} {
		if !strings.Contains(logs, want) {
			t.Errorf("logs lack %q:\n%s", want, logs)
		}
	}
	for _, secret := range []string{realToken, sessionToken, secretBody, "placeholder", "Authorization", "Bearer", "beta=true"} {
		if strings.Contains(logs, secret) {
			t.Errorf("logs contain %q:\n%s", secret, logs)
		}
	}
}

func TestTokenAge(t *testing.T) {
	r := newRig(t, nil)
	old := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(r.file, old, old)
	if age := r.proxy.tokenAge(); age < 47*3600 || age > 49*3600 {
		t.Errorf("age from mtime = %v", age)
	}
	r.proxy.cfg.Issued = time.Now().Add(-10 * 24 * time.Hour)
	if age := r.proxy.tokenAge(); age < 9.9*24*3600 || age > 10.1*24*3600 {
		t.Errorf("age from Issued = %v", age)
	}
	if n, err := testutil.GatherAndCount(r.reg, "agent_hub_claude_token_age_seconds"); err != nil || n != 1 {
		t.Errorf("token age metric: %d, %v", n, err)
	}
}

func TestPlanUsageFromEveryResponse(t *testing.T) {
	r := newRig(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/v1/messages" {
			w.Header().Set("Anthropic-Ratelimit-Unified-5h-Utilization", "0.34")
			w.Header().Set("Anthropic-Ratelimit-Unified-5h-Reset", "1765400000")
			w.Header().Set("Anthropic-Ratelimit-Unified-5h-Status", "allowed")
			w.Header().Set("Anthropic-Ratelimit-Unified-7d-Utilization", "0.61")
			w.Header().Set("Anthropic-Ratelimit-Unified-7d-Status", "allowed_warning")
		}
		_, _ = io.WriteString(w, `{}`)
	})
	if got := r.proxy.PlanUsage(); len(got.Windows) != 0 {
		t.Fatalf("plan usage before any response = %+v", got)
	}
	if resp := r.do(t, http.MethodPost, "/anthropic/v1/messages", sessionToken, nil); resp.code != http.StatusOK {
		t.Fatalf("response = %d", resp.code)
	}
	check := func() {
		t.Helper()
		got := r.proxy.PlanUsage()
		if len(got.Windows) != 2 || got.Seen.IsZero() {
			t.Fatalf("plan usage = %+v", got)
		}
		five, seven := got.Windows[0], got.Windows[1]
		if five.Type != "five_hour" || *five.Utilization != 0.34 || five.ResetsAt != 1765400000000 || five.Status != "allowed" {
			t.Errorf("5h window = %+v", five)
		}
		if seven.Type != "seven_day" || *seven.Utilization != 0.61 || seven.ResetsAt != 0 || seven.Status != "allowed_warning" {
			t.Errorf("7d window = %+v", seven)
		}
	}
	check()
	// A response without the headers keeps the last snapshot.
	if resp := r.do(t, http.MethodPost, "/anthropic/v1/messages/count_tokens", sessionToken, nil); resp.code != http.StatusOK {
		t.Fatalf("response = %d", resp.code)
	}
	check()
}

func TestPlanUsageIgnoresGarbledHeaders(t *testing.T) {
	p := &Proxy{}
	p.notePlan(http.Header{
		"Anthropic-Ratelimit-Unified-5h-Utilization": {"lots"},
		"Anthropic-Ratelimit-Unified-7d-Utilization": {"-1"},
		"Anthropic-Ratelimit-Unified-5h-Reset":       {"1765400000"},
	}, time.Now())
	if got := p.PlanUsage(); len(got.Windows) != 0 || !got.Seen.IsZero() {
		t.Errorf("plan usage = %+v, want none", got)
	}
}
