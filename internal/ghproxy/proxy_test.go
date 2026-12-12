package ghproxy

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/jcwearn/agent-hub/internal/github"
	"github.com/jcwearn/agent-hub/internal/sessions"
	"github.com/jcwearn/agent-hub/internal/store"
	"github.com/jcwearn/agent-hub/internal/store/storetest"
)

func TestMain(m *testing.M) { os.Exit(storetest.Main(m)) }

func bufioReader(b []byte) *bufio.Reader { return bufio.NewReader(bytes.NewReader(b)) }

// fakeGitHub stands in for *github.Client. Tokens name their access and
// repos, so tests can see exactly what each request was given.
type fakeGitHub struct {
	mu     sync.Mutex
	tokens []string
	refs   map[string]string // repo ref -> sha, as GitHub has them
	// refDelay slows RefSHA, as a round trip to GitHub would.
	refDelay time.Duration
}

func (f *fakeGitHub) Token(_ context.Context, repos []string, access github.Access) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	tok := "ghs-" + access.String() + "-" + strings.Join(repos, ",")
	f.tokens = append(f.tokens, tok)
	return tok, nil
}

func (f *fakeGitHub) Lookup(name string) (github.Repo, bool) {
	switch strings.ToLower(name) {
	case "octo/app":
		return github.Repo{FullName: "octo/app", DefaultBranch: "main"}, true
	case "octo/infra":
		return github.Repo{FullName: "octo/infra", DefaultBranch: "main"}, true
	}
	return github.Repo{}, false
}

func (f *fakeGitHub) Names() []string { return []string{"octo/app", "octo/infra"} }

func (f *fakeGitHub) IssueAuthor(_ context.Context, _ string, n int) (string, error) {
	if n == 1 {
		return bot, nil
	}
	return "jcwearn", nil
}

func (f *fakeGitHub) Node(_ context.Context, id string) (github.NodeInfo, error) {
	switch id {
	case "R_app":
		return github.NodeInfo{Repo: "octo/app"}, nil
	case "PR_bot":
		return github.NodeInfo{Repo: "octo/app", Author: bot, Number: 1}, nil
	case "PR_human":
		return github.NodeInfo{Repo: "octo/app", Author: "jcwearn", Number: 2}, nil
	}
	return github.NodeInfo{}, errors.New("no such node")
}

func (f *fakeGitHub) RefSHA(_ context.Context, repo, ref string) (string, error) {
	f.mu.Lock()
	delay := f.refDelay
	f.mu.Unlock()
	time.Sleep(delay)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refs[repo+" "+ref], nil
}

func (f *fakeGitHub) setRef(repo, ref, sha string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refs[repo+" "+ref] = sha
}

type upstreamRequest struct {
	method, path, rawPath, query string
	header                       http.Header
	body                         []byte
}

// sessionsByToken admits two sessions, on two threads.
type sessionsByToken map[string]store.Session

func (s sessionsByToken) SessionByTokenHash(_ context.Context, hash []byte) (store.Session, error) {
	for tok, sess := range s {
		if bytes.Equal(hash, sessions.HashToken(tok)) {
			return sess, nil
		}
	}
	return store.Session{}, store.ErrNotFound
}

type rig struct {
	url      string
	st       *store.Store
	gh       *fakeGitHub
	proxy    *Proxy
	thread   int64
	other    int64
	logs     *bytes.Buffer
	logMu    *sync.Mutex
	mu       sync.Mutex
	upstream []upstreamRequest
	blobSeen http.Header
	// rejectPushes makes GitHub refuse every push (a protected branch, say).
	rejectPushes bool
}

const (
	sessionToken = "session-token-A"
	otherToken   = "session-token-B"
)

type lockedWriter struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (l lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{st: storetest.Open(t), gh: &fakeGitHub{refs: map[string]string{}}, logs: &bytes.Buffer{}, logMu: &sync.Mutex{}}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(lockedWriter{r.logMu, r.logs}, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	for _, th := range []*int64{&r.thread, &r.other} {
		created, err := r.st.CreateThread(t.Context(), "", "me@example.com")
		if err != nil {
			t.Fatal(err)
		}
		*th = created.ID
	}

	blob := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.blobSeen = req.Header.Clone()
		r.mu.Unlock()
		_, _ = io.WriteString(w, "LOG LINES")
	}))
	t.Cleanup(blob.Close)

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.upstream = append(r.upstream, upstreamRequest{req.Method, req.URL.Path, req.URL.RawPath, req.URL.RawQuery, req.Header.Clone(), b})
		r.mu.Unlock()
		switch {
		case strings.HasSuffix(req.URL.Path, "/logs"):
			http.Redirect(w, req, blob.URL+"/signed?sig=x", http.StatusFound)
		case strings.HasSuffix(req.URL.Path, "/git-receive-pack"):
			// GitHub applies the push: each command's ref moves.
			cmds, _, _, err := readCommands(bufioReader(b))
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/x-git-receive-pack-result")
			if r.rejectPushes {
				var rep bytes.Buffer
				writePkt(&rep, "unpack ok\n")
				for _, c := range cmds {
					writePkt(&rep, "ng "+c.Ref+" protected branch\n")
				}
				rep.WriteString("0000")
				_, _ = w.Write(rep.Bytes())
				return
			}
			repo := strings.TrimSuffix(strings.TrimPrefix(req.URL.Path, "/"), ".git/git-receive-pack")
			for _, c := range cmds {
				r.gh.setRef(repo, c.Ref, c.New)
			}
			_, _ = io.WriteString(w, "000eunpack ok\n0000")
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"upstream":true}`)
		}
	}))
	t.Cleanup(up.Close)
	u, _ := url.Parse(up.URL)

	r.proxy = New(Config{API: u, Git: u, Bot: bot, Transport: blob.Client().Transport}, r.gh, r.st, prometheus.NewRegistry())
	r.proxy.verifyTries = 2
	mux := http.NewServeMux()
	mux.Handle("/github/", http.StripPrefix("/github", r.proxy))
	auth := sessionsByToken{
		sessionToken: {ID: 3, ThreadID: r.thread, State: store.SessionRunning},
		otherToken:   {ID: 4, ThreadID: r.other, State: store.SessionRunning},
	}
	srv := httptest.NewServer(sessions.Authenticate(auth, func(int64) {}, mux))
	t.Cleanup(srv.Close)
	r.url = srv.URL
	return r
}

type response struct {
	code   int
	header http.Header
	body   string
}

func (r *rig) do(t *testing.T, token, method, path string, body io.Reader, header map[string]string) response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, r.url+path, body)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return response{resp.StatusCode, resp.Header, string(b)}
}

func (r *rig) sent() []upstreamRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]upstreamRequest(nil), r.upstream...)
}

func (r *rig) lastSent(t *testing.T) upstreamRequest {
	t.Helper()
	s := r.sent()
	if len(s) == 0 {
		t.Fatal("nothing reached GitHub")
	}
	return s[len(s)-1]
}

func (r *rig) audit(t *testing.T) []store.AuditEvent {
	t.Helper()
	got, err := r.st.AuditForThread(t.Context(), r.thread)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (r *rig) lastAudit(t *testing.T) store.AuditEvent {
	t.Helper()
	a := r.audit(t)
	if len(a) == 0 {
		t.Fatal("no audit rows")
	}
	return a[len(a)-1]
}

func payload(t *testing.T, a store.AuditEvent) map[string]any {
	t.Helper()
	var p map[string]any
	if err := json.Unmarshal(a.Payload, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRESTForwardsWithANarrowedToken(t *testing.T) {
	r := newRig(t)
	res := r.do(t, sessionToken, "POST", "/github/api/repos/octo/app/pulls", strings.NewReader(`{"head":"agent/x","base":"main"}`), map[string]string{
		"Content-Type":           "application/json",
		"X-Github-Api-Version":   "2022-11-28",
		"Cookie":                 "session=x",
		"X-Http-Method-Override": "DELETE",
		"X-Forwarded-For":        "10.0.0.1",
	})
	if res.code != http.StatusOK || res.body != `{"upstream":true}` {
		t.Fatalf("response = %d %s", res.code, res.body)
	}
	got := r.lastSent(t)
	if got.method != "POST" || got.path != "/repos/octo/app/pulls" || string(got.body) != `{"head":"agent/x","base":"main"}` {
		t.Errorf("upstream got %s %s %q", got.method, got.path, got.body)
	}
	if a := got.header.Get("Authorization"); a != "Bearer ghs-write-octo/app" {
		t.Errorf("upstream Authorization = %q", a)
	}
	for _, h := range []string{"Cookie", "X-Http-Method-Override", "X-Forwarded-For"} {
		if got.header.Get(h) != "" {
			t.Errorf("upstream got %s", h)
		}
	}
	if got.header.Get("X-Github-Api-Version") != "2022-11-28" || got.header.Get("Content-Type") != "application/json" {
		t.Errorf("upstream headers = %v", got.header)
	}

	a := r.lastAudit(t)
	if a.Kind != "github.rest" || a.Target != "POST /repos/octo/app/pulls" || a.Decision != "allow" || a.Actor != "session:3" {
		t.Errorf("audit = %+v", a)
	}
}

func TestRESTReadsKeepQueryAndEscapes(t *testing.T) {
	r := newRig(t)
	if res := r.do(t, sessionToken, "GET", "/github/api/repos/octo/app/contents/a%20b.md?ref=agent%2Fx", nil, nil); res.code != http.StatusOK {
		t.Fatalf("response = %d %s", res.code, res.body)
	}
	got := r.lastSent(t)
	if got.path != "/repos/octo/app/contents/a b.md" || got.query != "ref=agent%2Fx" {
		t.Errorf("upstream got path %q query %q", got.path, got.query)
	}
	if a := got.header.Get("Authorization"); a != "Bearer ghs-read-octo/app" {
		t.Errorf("read token = %q", a)
	}

	// A read outside /repos/ gets a read token over the registry.
	r.do(t, sessionToken, "GET", "/github/api/user", nil, nil)
	if a := r.lastSent(t).header.Get("Authorization"); a != "Bearer ghs-read-octo/app,octo/infra" {
		t.Errorf("registry read token = %q", a)
	}
}

// TestRefusals sends one request for each kind of refusal, end to end: each
// gets a 403 that names the reason, nothing reaches GitHub, and the refusal
// is in the audit log.
func TestRefusals(t *testing.T) {
	tests := []struct {
		name, method, path, body, verdict, reason string
	}{
		{"REST merge", "PUT", "/github/api/repos/octo/app/pulls/1/merge", `{}`, "deny", "merging"},
		{"approve", "POST", "/github/api/repos/octo/app/pulls/2/reviews", `{"event":"APPROVE"}`, "deny", "approving"},
		{"delete the repo", "DELETE", "/github/api/repos/octo/app", ``, "deny", "repository"},
		{"delete a branch through the API", "DELETE", "/github/api/repos/octo/app/git/refs/heads/agent/x", ``, "deny", "refs"},
		{"labels", "POST", "/github/api/repos/octo/app/issues/1/labels", `{"labels":["bug"]}`, "needs_approval", "approval first"},
		{"close someone else's PR", "PATCH", "/github/api/repos/octo/app/pulls/2", `{"state":"closed"}`, "needs_approval", "jcwearn"},
		{"outside the registry", "GET", "/github/api/repos/someone/else", ``, "deny", "registry"},
		{"bad method", "OPTIONS", "/github/api/repos/octo/app", ``, "deny", "OPTIONS"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t)
			res := r.do(t, sessionToken, tt.method, tt.path, strings.NewReader(tt.body), nil)
			var msg struct{ Message string }
			_ = json.Unmarshal([]byte(res.body), &msg)
			if res.code != http.StatusForbidden || !strings.Contains(msg.Message, tt.reason) || !strings.HasPrefix(msg.Message, "agent-hub policy: ") {
				t.Errorf("response = %d %s", res.code, res.body)
			}
			if n := len(r.sent()); n != 0 {
				t.Errorf("%d requests reached GitHub", n)
			}
			a := r.lastAudit(t)
			if p := payload(t, a); a.Decision != tt.verdict || a.Kind != "github.rest" || p["reason"] == "" || !strings.Contains(msg.Message, p["reason"].(string)) {
				t.Errorf("audit = %+v %s", a, a.Payload)
			}
		})
	}
}

func gqlBody(t *testing.T, query string, vars map[string]any) io.Reader {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	return bytes.NewReader(b)
}

func TestGraphQLProxied(t *testing.T) {
	r := newRig(t)

	// gh pr merge.
	res := r.do(t, sessionToken, "POST", "/github/graphql", gqlBody(t,
		`mutation PullRequestMerge($input: MergePullRequestInput!) { mergePullRequest(input: $input) { clientMutationId } }`,
		map[string]any{"input": map[string]any{"pullRequestId": "PR_bot"}}), nil)
	if res.code != http.StatusForbidden || !strings.Contains(res.body, "merging PRs is never allowed") {
		t.Errorf("merge: %d %s", res.code, res.body)
	}
	if len(r.sent()) != 0 {
		t.Error("the merge reached GitHub")
	}
	a := r.lastAudit(t)
	if a.Kind != "github.graphql" || a.Target != "mutation mergePullRequest" || a.Decision != "deny" || fmt.Sprint(payload(t, a)["mutations"]) != "[mergePullRequest]" {
		t.Errorf("merge audit = %+v %s", a, a.Payload)
	}

	// gh pr create: a write token for the PR's repo alone.
	res = r.do(t, sessionToken, "POST", "/github/graphql", gqlBody(t,
		`mutation($input: CreatePullRequestInput!) { createPullRequest(input: $input) { pullRequest { url } } }`,
		map[string]any{"input": map[string]any{"repositoryId": "R_app", "baseRefName": "main", "headRefName": "agent/x", "title": "t"}}), nil)
	if res.code != http.StatusOK {
		t.Fatalf("create: %d %s", res.code, res.body)
	}
	got := r.lastSent(t)
	if got.path != "/graphql" || got.header.Get("Authorization") != "Bearer ghs-write-octo/app" || !strings.Contains(string(got.body), "createPullRequest") {
		t.Errorf("create upstream = %s %v", got.path, got.header)
	}
	if a := r.lastAudit(t); a.Target != "mutation createPullRequest" || a.Decision != "allow" {
		t.Errorf("create audit = %+v", a)
	}

	// A query: a read token over the registry.
	if res := r.do(t, sessionToken, "POST", "/github/graphql", gqlBody(t, `{ viewer { login } }`, nil), nil); res.code != http.StatusOK {
		t.Fatalf("query: %d", res.code)
	}
	if a := r.lastSent(t).header.Get("Authorization"); a != "Bearer ghs-read-octo/app,octo/infra" {
		t.Errorf("query token = %q", a)
	}

	if res := r.do(t, sessionToken, "GET", "/github/graphql", nil, nil); res.code != http.StatusForbidden {
		t.Errorf("GET graphql: %d", res.code)
	}
}

func TestLogRedirectFollowedWithoutCredentials(t *testing.T) {
	r := newRig(t)
	res := r.do(t, sessionToken, "GET", "/github/api/repos/octo/app/actions/runs/9/logs", nil, nil)
	if res.code != http.StatusOK || res.body != "LOG LINES" {
		t.Fatalf("logs: %d %q", res.code, res.body)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.blobSeen == nil || r.blobSeen.Get("Authorization") != "" {
		t.Errorf("blob storage saw %v", r.blobSeen)
	}
}

func TestGitFetch(t *testing.T) {
	r := newRig(t)
	for _, path := range []string{"/github/git/octo/app.git/info/refs?service=git-upload-pack", "/github/git/octo/app/info/refs?service=git-upload-pack"} {
		if res := r.do(t, sessionToken, "GET", path, nil, nil); res.code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, res.code, res.body)
		}
		got := r.lastSent(t)
		if got.path != "/octo/app.git/info/refs" || got.query != "service=git-upload-pack" {
			t.Errorf("upstream got %s?%s", got.path, got.query)
		}
		if a := got.header.Get("Authorization"); a != basicAuth("ghs-read-octo/app") {
			t.Errorf("Authorization = %q", a)
		}
	}
	if res := r.do(t, sessionToken, "POST", "/github/git/octo/app.git/git-upload-pack", strings.NewReader("0000"), map[string]string{"Git-Protocol": "version=2"}); res.code != http.StatusOK {
		t.Fatalf("upload-pack: %d", res.code)
	}
	if got := r.lastSent(t); got.path != "/octo/app.git/git-upload-pack" || got.header.Get("Git-Protocol") != "version=2" || string(got.body) != "0000" {
		t.Errorf("upload-pack upstream = %+v", got)
	}
	// Advertising for a push needs a write token.
	r.do(t, sessionToken, "GET", "/github/git/octo/app.git/info/refs?service=git-receive-pack", nil, nil)
	if a := r.lastSent(t).header.Get("Authorization"); a != basicAuth("ghs-write-octo/app") {
		t.Errorf("receive-pack advertisement token = %q", a)
	}

	n := len(r.sent())
	for _, path := range []string{
		"/github/git/someone/else.git/info/refs?service=git-upload-pack",
		"/github/git/octo/app.git/info/refs",
		"/github/git/octo/app.git/info/refs?service=git-upload-archive",
	} {
		if res := r.do(t, sessionToken, "GET", path, nil, nil); res.code != http.StatusForbidden {
			t.Errorf("%s: %d", path, res.code)
		}
	}
	if res := r.do(t, sessionToken, "GET", "/github/git/../app.git/info/refs?service=git-upload-pack", nil, nil); res.code == http.StatusOK {
		t.Error("dot-dot owner accepted")
	}
	if len(r.sent()) != n {
		t.Error("a refused fetch reached GitHub")
	}
	if a := r.lastAudit(t); a.Kind != "github.git" || a.Decision != "deny" {
		t.Errorf("audit = %+v", a)
	}
}

var (
	sha0 = strings.Repeat("0", 40)
	shaA = strings.Repeat("a", 40)
	shaB = strings.Repeat("b", 40)
)

// pushBody is a receive-pack request: commands, flush, then a stand-in pack.
func pushBody(caps string, cmds ...RefUpdate) []byte {
	var b bytes.Buffer
	for i, c := range cmds {
		line := c.Old + " " + c.New + " " + c.Ref
		if i == 0 {
			line += "\x00" + caps
		}
		writePkt(&b, line+"\n")
	}
	b.WriteString("0000")
	b.WriteString("PACK-BYTES")
	return b.Bytes()
}

func (r *rig) push(t *testing.T, token, repo string, body []byte, header map[string]string) response {
	t.Helper()
	h := map[string]string{"Content-Type": "application/x-git-receive-pack-request"}
	for k, v := range header {
		h[k] = v
	}
	return r.do(t, token, "POST", "/github/git/"+repo+".git/git-receive-pack", bytes.NewReader(body), h)
}

func pushesSent(r *rig) int {
	n := 0
	for _, s := range r.sent() {
		if strings.HasSuffix(s.path, "git-receive-pack") {
			n++
		}
	}
	return n
}

func TestPushRefused(t *testing.T) {
	tests := []struct {
		name   string
		cmds   []RefUpdate
		reason string
	}{
		{"force-push to main", []RefUpdate{{shaA, shaB, "refs/heads/main"}}, "default branch"},
		{"git push --delete", []RefUpdate{{shaA, sha0, "refs/heads/agent/x"}}, "deleting"},
		{"push a tag", []RefUpdate{{sha0, shaA, "refs/tags/v1"}}, "tags"},
		{"push to renovate/*", []RefUpdate{{shaA, shaB, "refs/heads/renovate/x"}}, "approval first"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t)
			res := r.push(t, sessionToken, "octo/app", pushBody("report-status side-band-64k agent=git/2.50", tt.cmds...), nil)
			if res.code != http.StatusOK || res.header.Get("Content-Type") != "application/x-git-receive-pack-result" {
				t.Fatalf("response = %d %v", res.code, res.header)
			}
			// Band 2 carries the reason for "remote:"; band 1 the report.
			if !strings.Contains(res.body, "\x02"+tt.cmds[0].Ref+": agent-hub policy") ||
				!strings.Contains(res.body, "\x01") || !strings.Contains(res.body, "unpack ok\n") ||
				!strings.Contains(res.body, "ng "+tt.cmds[0].Ref+" agent-hub policy") || !strings.Contains(res.body, tt.reason) {
				t.Errorf("report = %q", res.body)
			}
			if pushesSent(r) != 0 {
				t.Error("the push reached GitHub")
			}
			a := r.lastAudit(t)
			if p := payload(t, a); a.Kind != "github.git" || a.Target != "push octo/app "+tt.cmds[0].Ref || a.Decision == "allow" ||
				p["new"] != tt.cmds[0].New || p["old"] != tt.cmds[0].Old || p["ref"] != tt.cmds[0].Ref {
				t.Errorf("audit = %+v %s", a, a.Payload)
			}
		})
	}
}

func TestPushReportWithoutSideBand(t *testing.T) {
	r := newRig(t)
	res := r.push(t, sessionToken, "octo/app", pushBody("report-status", RefUpdate{shaA, shaB, "refs/heads/main"}), nil)
	want := "000eunpack ok\n"
	if res.code != http.StatusOK || !strings.HasPrefix(res.body, want) || !strings.HasSuffix(res.body, "0000") || strings.Contains(res.body, "\x01") {
		t.Errorf("report = %d %q", res.code, res.body)
	}
	res = r.push(t, sessionToken, "octo/app", pushBody("", RefUpdate{shaA, shaB, "refs/heads/main"}), nil)
	if res.code != http.StatusForbidden || !strings.Contains(res.body, "default branch") {
		t.Errorf("no report-status: %d %q", res.code, res.body)
	}
}

func TestPushMixedRefusesEveryRef(t *testing.T) {
	r := newRig(t)
	res := r.push(t, sessionToken, "octo/app", pushBody("report-status",
		RefUpdate{sha0, shaA, "refs/heads/agent/new"},
		RefUpdate{shaA, shaB, "refs/heads/main"}), nil)
	if !strings.Contains(res.body, "ng refs/heads/agent/new another ref in this push was refused") ||
		!strings.Contains(res.body, "ng refs/heads/main agent-hub policy") {
		t.Errorf("report = %q", res.body)
	}
	if pushesSent(r) != 0 {
		t.Error("the push reached GitHub")
	}
	if _, ok, _ := r.st.AgentRefOwner(t.Context(), "octo/app", "refs/heads/agent/new"); ok {
		t.Error("recorded a ref from a refused push")
	}
}

func TestPushCreatesAndOwnsAgentBranch(t *testing.T) {
	r := newRig(t)
	body := pushBody("report-status side-band-64k", RefUpdate{sha0, shaA, "refs/heads/agent/new"})
	res := r.push(t, sessionToken, "octo/app", body, nil)
	if res.code != http.StatusOK || res.body != "000eunpack ok\n0000" {
		t.Fatalf("push = %d %q", res.code, res.body)
	}
	got := r.lastSent(t)
	if !bytes.Equal(got.body, body) || got.path != "/octo/app.git/git-receive-pack" {
		t.Errorf("upstream got %s %q", got.path, got.body)
	}
	if a := got.header.Get("Authorization"); a != basicAuth("ghs-write-octo/app") {
		t.Errorf("Authorization = %q", a)
	}
	owner, ok, err := r.st.AgentRefOwner(t.Context(), "octo/app", "refs/heads/agent/new")
	if !ok || err != nil || owner != r.thread {
		t.Fatalf("owner = %d, %v, %v", owner, ok, err)
	}

	// The thread can now force-push it; another thread cannot.
	if res := r.push(t, sessionToken, "octo/app", pushBody("report-status", RefUpdate{shaA, shaB, "refs/heads/agent/new"}), nil); res.body != "000eunpack ok\n0000" {
		t.Errorf("owner's force-push = %q", res.body)
	}
	before := pushesSent(r)
	res = r.push(t, otherToken, "octo/app", pushBody("report-status", RefUpdate{shaB, shaA, "refs/heads/agent/new"}), nil)
	if !strings.Contains(res.body, fmt.Sprintf("belongs to thread %d", r.thread)) || pushesSent(r) != before {
		t.Errorf("other thread's push = %q", res.body)
	}
	// And the same branch name in another repo is not this thread's.
	res = r.push(t, sessionToken, "octo/infra", pushBody("report-status", RefUpdate{shaA, shaB, "refs/heads/agent/new"}), nil)
	if !strings.Contains(res.body, "approval first") {
		t.Errorf("other repo = %q", res.body)
	}
}

// The push's response must not end before the branch is recorded, or the
// agent's next push could find it not yet the thread's.
func TestPushRecordedBeforeResponseEnds(t *testing.T) {
	r := newRig(t)
	r.gh.refDelay = 100 * time.Millisecond
	res := r.push(t, sessionToken, "octo/app", pushBody("report-status", RefUpdate{sha0, shaA, "refs/heads/agent/slow"}), nil)
	if res.body != "000eunpack ok\n0000" {
		t.Fatalf("push = %d %q", res.code, res.body)
	}
	owner, ok, err := r.st.AgentRefOwner(t.Context(), "octo/app", "refs/heads/agent/slow")
	if !ok || err != nil || owner != r.thread {
		t.Fatalf("owner = %d, %v, %v", owner, ok, err)
	}
}

func TestPushNotRecordedUnlessOnGitHub(t *testing.T) {
	r := newRig(t)
	r.rejectPushes = true
	res := r.push(t, sessionToken, "octo/app", pushBody("report-status", RefUpdate{sha0, shaA, "refs/heads/agent/ghost"}), nil)
	if res.code != http.StatusOK || !strings.Contains(res.body, "ng refs/heads/agent/ghost") {
		t.Fatalf("push = %d %q", res.code, res.body)
	}
	if _, ok, _ := r.st.AgentRefOwner(t.Context(), "octo/app", "refs/heads/agent/ghost"); ok {
		t.Error("recorded a ref GitHub rejected")
	}
}

func TestPushGzipAndProbe(t *testing.T) {
	r := newRig(t)
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	plain := pushBody("report-status", RefUpdate{shaA, shaB, "refs/heads/main"})
	_, _ = zw.Write(plain)
	_ = zw.Close()
	res := r.push(t, sessionToken, "octo/app", gz.Bytes(), map[string]string{"Content-Encoding": "gzip"})
	if !strings.Contains(res.body, "default branch") || pushesSent(r) != 0 {
		t.Errorf("gzip push = %q", res.body)
	}

	ok := pushBody("report-status", RefUpdate{sha0, shaA, "refs/heads/agent/gz"})
	gz.Reset()
	zw = gzip.NewWriter(&gz)
	_, _ = zw.Write(ok)
	_ = zw.Close()
	r.push(t, sessionToken, "octo/app", gz.Bytes(), map[string]string{"Content-Encoding": "gzip"})
	got := r.lastSent(t)
	if !bytes.Equal(got.body, ok) || got.header.Get("Content-Encoding") != "" {
		t.Errorf("gzip push forwarded as %q with %v", got.body, got.header)
	}

	// git's credential probe: a lone flush.
	if res := r.push(t, sessionToken, "octo/app", []byte("0000"), nil); res.code != http.StatusOK || string(r.lastSent(t).body) != "0000" {
		t.Errorf("probe = %d", res.code)
	}

	for name, body := range map[string]string{"garbage": "zzzz", "truncated": "00ff0000", "signed": "", "bad command": ""} {
		switch name {
		case "signed":
			var b bytes.Buffer
			writePkt(&b, "push-cert\x00report-status\n")
			body = b.String() + "0000"
		case "bad command":
			var b bytes.Buffer
			writePkt(&b, "not a command\n")
			body = b.String() + "0000"
		}
		n := pushesSent(r)
		if res := r.push(t, sessionToken, "octo/app", []byte(body), nil); res.code != http.StatusForbidden || pushesSent(r) != n {
			t.Errorf("%s: %d", name, res.code)
		}
	}
}

func TestSessionTokenRequired(t *testing.T) {
	r := newRig(t)
	for _, tok := range []string{"", "not-a-session"} {
		if res := r.do(t, tok, "GET", "/github/api/repos/octo/app", nil, nil); res.code != http.StatusUnauthorized {
			t.Errorf("token %q: %d", tok, res.code)
		}
	}
	if len(r.sent()) != 0 {
		t.Error("an unauthenticated request reached GitHub")
	}
}

func TestLogsHoldNoTokens(t *testing.T) {
	r := newRig(t)
	r.do(t, sessionToken, "POST", "/github/api/repos/octo/app/pulls", strings.NewReader(`{"title":"SECRET-BODY"}`), nil)
	r.do(t, sessionToken, "PUT", "/github/api/repos/octo/app/pulls/1/merge", strings.NewReader(`{}`), nil)
	r.push(t, sessionToken, "octo/app", pushBody("report-status", RefUpdate{sha0, shaA, "refs/heads/agent/l"}), nil)
	r.logMu.Lock()
	logs := r.logs.String()
	r.logMu.Unlock()
	for _, secret := range []string{"ghs-", sessionToken, "SECRET-BODY", "Basic ", base64.StdEncoding.EncodeToString([]byte("x-access-token"))[:12]} {
		if strings.Contains(logs, secret) {
			t.Errorf("logs contain %q:\n%s", secret, logs)
		}
	}
	if !strings.Contains(logs, "merging PRs is never allowed") {
		t.Errorf("refusal not logged:\n%s", logs)
	}
}

// grant approves an approval card for thread covering keys, as the relay does
// when the user allows it.
func (r *rig) grant(t *testing.T, thread int64, card string, keys ...store.GrantKey) {
	t.Helper()
	var reqs []store.ApprovalRequest
	for _, k := range keys {
		reqs = append(reqs, store.ApprovalRequest{GrantKey: k, Summary: k.Action + " " + k.Target})
	}
	if err := r.st.RequestApprovals(t.Context(), thread, card, reqs); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.DecideApprovals(t.Context(), thread, card, true, "me@example.com", 10*time.Minute); err != nil {
		t.Fatal(err)
	}
}

// TestApprovalGrants: a request that needs approval goes through once with
// an approval card's grant for exactly it, audited with who approved.
func TestApprovalGrants(t *testing.T) {
	r := newRig(t)
	renovate := store.GrantKey{Action: store.ActionPush, Repo: "octo/app", Target: "refs/heads/renovate/x"}

	// Another thread's grant does nothing for this one.
	r.grant(t, r.other, "card-other", renovate)
	push := func() response {
		return r.push(t, sessionToken, "octo/app", pushBody("report-status", RefUpdate{shaA, shaB, "refs/heads/renovate/x"}), nil)
	}
	if res := push(); !strings.Contains(res.body, "approval first") || pushesSent(r) != 0 {
		t.Fatalf("push with another thread's grant = %q", res.body)
	}

	r.grant(t, r.thread, "card-1", renovate)
	if res := push(); res.body != "000eunpack ok\n0000" || pushesSent(r) != 1 {
		t.Fatalf("granted push = %q", res.body)
	}
	a := r.lastAudit(t)
	if p := payload(t, a); a.Decision != "allow" || !strings.HasPrefix(p["reason"].(string), "approved: ") ||
		fmt.Sprint(p["approved_by"]) != "[me@example.com]" {
		t.Errorf("audit = %+v %s", a, a.Payload)
	}
	// One request per grant.
	if res := push(); !strings.Contains(res.body, "approval first") || pushesSent(r) != 1 {
		t.Errorf("second push = %q", res.body)
	}

	// A grant for one ref does not cover a push that also needs another.
	r.grant(t, r.thread, "card-2", renovate)
	res := r.push(t, sessionToken, "octo/app", pushBody("report-status",
		RefUpdate{shaA, shaB, "refs/heads/renovate/x"}, RefUpdate{shaA, shaB, "refs/heads/renovate/y"}), nil)
	if !strings.Contains(res.body, "approval first") || pushesSent(r) != 1 {
		t.Errorf("push with one of two refs granted = %q", res.body)
	}
	// ...and was not spent by that refusal.
	if res := push(); res.body != "000eunpack ok\n0000" {
		t.Errorf("grant spent by a refused push: %q", res.body)
	}

	// REST: labels on #2, and only #2.
	r.grant(t, r.thread, "card-3", store.GrantKey{Action: store.ActionLabel, Repo: "octo/app", Target: "2"})
	if res := r.do(t, sessionToken, "POST", "/github/api/repos/octo/app/issues/3/labels", strings.NewReader(`{"labels":["x"]}`), nil); res.code != http.StatusForbidden {
		t.Errorf("labels on #3 with a grant for #2 = %d", res.code)
	}
	if res := r.do(t, sessionToken, "POST", "/github/api/repos/octo/app/issues/2/labels", strings.NewReader(`{"labels":["x"]}`), nil); res.code != http.StatusOK {
		t.Errorf("granted labels = %d %s", res.code, res.body)
	}

	// A workflow_dispatch grant covers one dispatch in its repo.
	r.grant(t, r.thread, "card-4", store.GrantKey{Action: store.ActionWorkflow, Repo: "octo/app"})
	dispatch := func() int {
		return r.do(t, sessionToken, "POST", "/github/api/repos/octo/app/actions/workflows/deploy.yml/dispatches", strings.NewReader(`{"ref":"main"}`), nil).code
	}
	if c := dispatch(); c != http.StatusOK {
		t.Errorf("granted dispatch = %d", c)
	}
	if c := dispatch(); c != http.StatusForbidden {
		t.Errorf("second dispatch = %d", c)
	}

	// GraphQL: closing someone else's PR, by the node's number.
	r.grant(t, r.thread, "card-5", store.GrantKey{Action: store.ActionClose, Repo: "octo/app", Target: "2"})
	q := `mutation($id: ID!) { closePullRequest(input: {pullRequestId: $id}) { clientMutationId } }`
	if res := r.do(t, sessionToken, "POST", "/github/graphql", gqlBody(t, q, map[string]any{"id": "PR_human"}), nil); res.code != http.StatusOK {
		t.Errorf("granted close = %d %s", res.code, res.body)
	}
	if res := r.do(t, sessionToken, "POST", "/github/graphql", gqlBody(t, q, map[string]any{"id": "PR_human"}), nil); res.code != http.StatusForbidden {
		t.Errorf("second close = %d", res.code)
	}
}
