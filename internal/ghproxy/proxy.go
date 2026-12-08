package ghproxy

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/jcwearn/agent-hub/internal/github"
	"github.com/jcwearn/agent-hub/internal/sessions"
	"github.com/jcwearn/agent-hub/internal/store"
)

// Body limits. REST bodies can carry file contents; GraphQL documents are
// small. Pushes are capped near GitHub's own limit.
const (
	maxRESTBody    = 50 << 20
	maxGraphQLBody = 1 << 20
	maxPushBody    = 2 << 30
)

// Config is where the proxy sends requests, and the bot it acts as.
type Config struct {
	// API is the REST and GraphQL base, https://api.github.com.
	API *url.URL
	// Git is the git smart-HTTP base, https://github.com.
	Git *url.URL
	// Bot is the App's bot login, REST spelling ("name[bot]").
	Bot string
	// Transport reaches GitHub; nil means http.DefaultTransport.
	Transport http.RoundTripper
}

// Proxy is the github-proxy: session pods' only way to act on GitHub. It
// holds no credential a session can see. Each request is checked against the
// policy, audited, and if allowed forwarded with an installation token
// narrowed to its repos. Mount it with the /github prefix stripped, behind
// sessions.Authenticate.
//
//	/api/...                                  REST, as sent to api.github.com
//	/graphql                                  GraphQL
//	/git/{owner}/{repo}[.git]/{info/refs,git-upload-pack,git-receive-pack}
type Proxy struct {
	cfg    Config
	gh     GitHub
	st     Store
	policy *Policy
	rp     *httputil.ReverseProxy
	counts *prometheus.CounterVec

	// verify checks pushed agent refs; tests shorten its retries.
	verifyTries int
}

// New returns the proxy.
func New(cfg Config, gh GitHub, st Store, reg prometheus.Registerer) *Proxy {
	transport := cfg.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	p := &Proxy{
		cfg:         cfg,
		gh:          gh,
		st:          st,
		policy:      &Policy{Bot: cfg.Bot, Facts: liveFacts{gh: gh, st: st}},
		verifyTries: 5,
		counts: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "agent_hub_github_proxy_decisions_total",
			Help: "github-proxy decisions, by kind (rest, graphql, git) and verdict (allow, needs_approval, deny).",
		}, []string{"kind", "verdict"}),
	}
	p.rp = &httputil.ReverseProxy{
		Rewrite:       rewrite,
		Transport:     &followOffHost{base: transport, api: cfg.API.Host},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			slog.Error("github proxy upstream", "method", r.Method, "path", r.URL.Path, "err", err)
			w.WriteHeader(http.StatusBadGateway)
		},
	}
	reg.MustRegister(p.counts)
	return p
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	sess, ok := sessions.SessionFrom(r.Context())
	if !ok {
		http.Error(w, "no session", http.StatusUnauthorized)
		return
	}
	path := r.URL.EscapedPath()
	switch {
	case strings.HasPrefix(path, "/api/"):
		p.rest(w, r, sess, strings.TrimPrefix(path, "/api"))
	case path == "/graphql":
		p.graphql(w, r, sess)
	case strings.HasPrefix(path, "/git/"):
		p.git(w, r, sess, strings.TrimPrefix(path, "/git/"))
	default:
		http.NotFound(w, r)
	}
}

func (p *Proxy) rest(w http.ResponseWriter, r *http.Request, sess store.Session, path string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		p.refuse(w, r, sess, "rest", r.Method+" "+path, deny("method "+r.Method+" is not allowed"), nil)
		return
	}
	body, ok := readBody(w, r, maxRESTBody)
	if !ok {
		return
	}
	target := r.Method + " " + path
	d := p.grant(r.Context(), sess, p.policy.REST(r.Context(), REST{Method: r.Method, Path: path, Body: body}))
	if d.Verdict != Allow {
		p.refuse(w, r, sess, "rest", target, d, nil)
		return
	}
	p.record(r.Context(), sess, "rest", target, d, nil)

	access := github.Write
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		access = github.Read
	}
	tok, ok := p.token(r.Context(), w, d.Repos, access)
	if !ok {
		return
	}
	u := *p.cfg.API
	u.Path, u.RawPath = joinPath(u.Path, path)
	u.RawQuery = r.URL.RawQuery
	p.forward(w, r, &u, "Bearer "+tok, bytes.NewReader(body), int64(len(body)), apiHeaders)
}

func (p *Proxy) graphql(w http.ResponseWriter, r *http.Request, sess store.Session) {
	if r.Method != http.MethodPost {
		p.refuse(w, r, sess, "graphql", r.Method+" graphql", deny("GraphQL is POST only"), nil)
		return
	}
	body, ok := readBody(w, r, maxGraphQLBody)
	if !ok {
		return
	}
	d, mutations := p.policy.GraphQL(r.Context(), body)
	d = p.grant(r.Context(), sess, d)
	target := "query"
	if len(mutations) > 0 {
		target = "mutation " + strings.Join(mutations, ",")
	}
	extra := map[string]any{}
	if len(mutations) > 0 {
		extra["mutations"] = mutations
	}
	if d.Verdict != Allow {
		p.refuse(w, r, sess, "graphql", target, d, extra)
		return
	}
	p.record(r.Context(), sess, "graphql", target, d, extra)

	repos, access := d.Repos, github.Write
	if len(mutations) == 0 {
		repos, access = nil, github.Read
	}
	tok, ok := p.token(r.Context(), w, repos, access)
	if !ok {
		return
	}
	u := *p.cfg.API
	u.Path, u.RawPath = joinPath(u.Path, "/graphql")
	p.forward(w, r, &u, "Bearer "+tok, bytes.NewReader(body), int64(len(body)), apiHeaders)
}

// token mints a token for repos, or for every registry repo when repos is
// empty (reads outside /repos/, GraphQL queries).
func (p *Proxy) token(ctx context.Context, w http.ResponseWriter, repos []string, access github.Access) (string, bool) {
	if len(repos) == 0 {
		repos = p.gh.Names()
		if len(repos) == 0 {
			apiError(w, http.StatusServiceUnavailable, "agent-hub: the repo registry is not loaded yet")
			return "", false
		}
	}
	tok, err := p.gh.Token(ctx, repos, access)
	if err != nil {
		slog.Error("github proxy token", "repos", repos, "access", access, "err", err)
		apiError(w, http.StatusBadGateway, "agent-hub could not get a GitHub token")
		return "", false
	}
	return tok, true
}

// apiHeaders and gitHeaders are the request headers passed upstream; the
// rest (the session's Authorization, cookies, method overrides, forwarding
// headers) never reach GitHub.
var (
	apiHeaders = []string{"Accept", "Content-Type", "User-Agent", "X-Github-Api-Version", "If-None-Match",
		"If-Modified-Since", "Time-Zone", "Graphql-Features", "Range"}
	gitHeaders = []string{"Accept", "Content-Type", "Content-Encoding", "User-Agent", "Git-Protocol"}
)

type forwardKey struct{}

type forwardTo struct {
	url     *url.URL
	auth    string
	headers []string
}

func (p *Proxy) forward(w http.ResponseWriter, r *http.Request, u *url.URL, auth string, body io.Reader, length int64, headers []string) {
	out := r.Clone(context.WithValue(r.Context(), forwardKey{}, forwardTo{url: u, auth: auth, headers: headers}))
	out.Body = io.NopCloser(body)
	out.ContentLength = length
	if length < 0 {
		out.Header.Del("Content-Length")
	}
	p.rp.ServeHTTP(w, out)
}

func rewrite(pr *httputil.ProxyRequest) {
	f := pr.In.Context().Value(forwardKey{}).(forwardTo)
	pr.Out.URL = f.url
	pr.Out.Host = ""
	pr.Out.Header = http.Header{}
	for _, h := range f.headers {
		if v := pr.In.Header.Values(h); len(v) > 0 {
			pr.Out.Header[http.CanonicalHeaderKey(h)] = v
		}
	}
	pr.Out.Header.Set("Authorization", f.auth)
}

// followOffHost follows a redirect from the API to another host (Actions
// logs and artifacts redirect to signed blob-storage URLs) itself, without
// credentials. A session's gh sends every request through the proxy, so it
// could not follow one there.
type followOffHost struct {
	base http.RoundTripper
	api  string
}

func (t *followOffHost) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil || req.Method != http.MethodGet || req.URL.Host != t.api {
		return resp, err
	}
	switch resp.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
	default:
		return resp, nil
	}
	// A redirect without a usable Location goes back to the client as it is.
	loc, locErr := resp.Location()
	if locErr != nil || loc.Scheme != "https" || loc.Host == t.api {
		return resp, nil //nolint:nilerr // locErr only means "do not follow"
	}
	_ = resp.Body.Close()
	next, err := http.NewRequestWithContext(req.Context(), http.MethodGet, loc.String(), http.NoBody)
	if err != nil {
		return nil, err
	}
	next.Header.Set("User-Agent", req.Header.Get("User-Agent"))
	return t.base.RoundTrip(next)
}

func readBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			apiError(w, http.StatusRequestEntityTooLarge, "agent-hub: request body too large")
		} else {
			apiError(w, http.StatusBadRequest, "agent-hub: could not read the request body")
		}
		return nil, false
	}
	return b, true
}

// refuse records a refusal and answers it in the REST API's error shape, so
// gh prints the reason.
func (p *Proxy) refuse(w http.ResponseWriter, r *http.Request, sess store.Session, kind, target string, d Decision, extra map[string]any) {
	p.record(r.Context(), sess, kind, target, d, extra)
	apiError(w, http.StatusForbidden, refusal(d))
}

// grant lets an Approve decision through if the thread holds an approval
// card's grant for each of its asks, using them up.
func (p *Proxy) grant(ctx context.Context, sess store.Session, d Decision) Decision {
	if d.Verdict != Approve || len(d.Asks) == 0 {
		return d
	}
	used, ok, err := p.st.UseGrants(ctx, sess.ThreadID, d.Asks)
	if err != nil {
		slog.Error("github proxy: checking grants", "thread", sess.ThreadID, "err", err)
		return d
	}
	if !ok {
		return d
	}
	d.Verdict = Allow
	d.Reason = "approved: " + d.Reason
	for _, g := range used {
		d.ApprovedBy = appendNew(d.ApprovedBy, g.DecidedBy)
	}
	return d
}

// approvalHelp tells the agent how to get a request that needs approval
// approved.
const approvalHelp = "agent-hub shows the user an approval card for commands it recognises " +
	"(git push, gh pr/issue edit with labels, gh pr/issue close, gh workflow run, gh api to labels or dispatches); " +
	"run it as one of those. An approval covers one request for 10 minutes"

func refusal(d Decision) string {
	if d.Verdict == Approve {
		return "agent-hub policy: needs the user's approval first (" + d.Reason + "). " + approvalHelp + "."
	}
	return "agent-hub policy: " + d.Reason
}

func apiError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": msg})
}

// record writes a decision to the audit log, the metrics and the log.
func (p *Proxy) record(ctx context.Context, sess store.Session, kind, target string, d Decision, extra map[string]any) {
	p.counts.WithLabelValues(kind, d.Verdict.String()).Inc()
	payload := map[string]any{"reason": d.Reason, "session": sess.ID}
	if len(d.Repos) > 0 {
		payload["repos"] = d.Repos
	}
	if len(d.ApprovedBy) > 0 {
		payload["approved_by"] = d.ApprovedBy
	}
	for k, v := range extra {
		payload[k] = v
	}
	b, _ := json.Marshal(payload)
	thread := sess.ThreadID
	if _, err := p.st.Audit(ctx, store.AuditEvent{
		Actor: "session:" + strconv.FormatInt(sess.ID, 10), ThreadID: &thread,
		Kind: "github." + kind, Target: target, Decision: d.Verdict.String(), Payload: b,
	}); err != nil {
		slog.Error("audit", "kind", "github."+kind, "err", err)
	}
	level := slog.LevelInfo
	if d.Verdict != Allow {
		level = slog.LevelWarn
	}
	slog.Log(ctx, level, "github proxy", "kind", kind, "target", target, "verdict", d.Verdict.String(), "reason", d.Reason, "thread", sess.ThreadID)
}

// joinPath appends an escaped path to a base path, returning Path and
// RawPath so escapes the client sent reach GitHub unchanged.
func joinPath(base, escaped string) (path, raw string) {
	raw = strings.TrimSuffix(base, "/") + escaped
	path, err := url.PathUnescape(raw)
	if err != nil {
		return raw, ""
	}
	return path, raw
}

// basicAuth is how git authenticates to GitHub with an installation token.
func basicAuth(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
}
