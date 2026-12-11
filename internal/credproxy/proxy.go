// Package credproxy forwards session pods' Anthropic API calls with the real
// OAuth token, so the token is mounted only in the controller. A session pod
// knows only its own session token, which works only here, only while the
// session is live, and only for the few endpoints Claude Code needs.
package credproxy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/jcwearn/agent-hub/internal/sessions"
)

// oauthBeta is the beta flag the API requires for OAuth tokens.
const oauthBeta = "oauth-2025-04-20"

// maxBody caps a request body. Long conversations are large, but not this large.
const maxBody = 64 << 20

// allowed is every request a session may make: the Messages API, token
// counting, and the CLI's connectivity probe.
var allowed = map[string]string{
	"/v1/messages":              http.MethodPost,
	"/v1/messages/count_tokens": http.MethodPost,
	"/api/hello":                http.MethodHead,
}

// Config is where the proxy sends requests and where it finds the token.
type Config struct {
	Upstream  *url.URL
	TokenFile string
	// Issued, if set, is when the token was issued. Otherwise the token
	// file's modification time stands in for it.
	Issued time.Time
}

// Proxy is the credential-injecting reverse proxy. Mount it with the
// /anthropic prefix stripped, behind sessions.Authenticate.
type Proxy struct {
	cfg      Config
	rp       *httputil.ReverseProxy
	requests *prometheus.CounterVec

	mu      sync.Mutex
	token   string
	modTime time.Time
	// limitedUntil is when the account's usage limit resets, from the last
	// 429's headers; zero when they did not say.
	limitedUntil time.Time
	// plan is the account's plan usage, from the last response that carried it.
	plan PlanUsage
}

// New reads the token, and fails if it cannot.
func New(cfg Config, reg prometheus.Registerer) (*Proxy, error) {
	p := &Proxy{
		cfg: cfg,
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "agent_hub_proxy_requests_total",
			Help: "Anthropic API requests through the credential proxy, by thread and status code (refused requests count as 403).",
		}, []string{"thread", "code"}),
	}
	if _, err := p.currentToken(); err != nil {
		return nil, err
	}
	p.rp = &httputil.ReverseProxy{
		Rewrite:        p.rewrite,
		FlushInterval:  -1,
		ModifyResponse: p.logResponse,
		ErrorHandler:   p.upstreamError,
	}
	reg.MustRegister(p.requests, prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "agent_hub_claude_token_age_seconds",
		Help: "Age of the Claude OAuth token: since CLAUDE_TOKEN_ISSUED if set, else since the token file changed.",
	}, p.tokenAge))
	return p, nil
}

// currentToken returns the token, reading the file again if it has changed
// since the last read. ESO rewrites the mounted Secret when the token is
// rotated, and requests pick up the new one without a restart.
func (p *Proxy) currentToken() (string, error) {
	fi, err := os.Stat(p.cfg.TokenFile)
	if err != nil {
		return p.fallback(fmt.Errorf("token file: %w", err))
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.token != "" && fi.ModTime().Equal(p.modTime) {
		return p.token, nil
	}
	b, err := os.ReadFile(p.cfg.TokenFile)
	if err != nil {
		return p.fallbackLocked(fmt.Errorf("token file: %w", err))
	}
	token := strings.TrimSpace(string(b))
	if token == "" {
		return p.fallbackLocked(errors.New("token file is empty"))
	}
	if p.token != "" && token != p.token {
		slog.Info("Claude token reloaded")
	}
	p.token, p.modTime = token, fi.ModTime()
	return token, nil
}

// fallback keeps using the last good token when the file is briefly
// unreadable, as it is while the kubelet swaps a Secret's files.
func (p *Proxy) fallback(err error) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.fallbackLocked(err)
}

func (p *Proxy) fallbackLocked(err error) (string, error) {
	if p.token == "" {
		return "", err
	}
	slog.Warn("using the last Claude token read", "err", err)
	return p.token, nil
}

func (p *Proxy) tokenAge() float64 {
	if !p.cfg.Issued.IsZero() {
		return time.Since(p.cfg.Issued).Seconds()
	}
	fi, err := os.Stat(p.cfg.TokenFile)
	if err != nil {
		return 0
	}
	return time.Since(fi.ModTime()).Seconds()
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	thread := threadOf(r)
	if method, ok := allowed[r.URL.Path]; !ok || r.Method != method {
		slog.Warn("proxy refused", "method", r.Method, "path", r.URL.Path, "thread", thread)
		p.requests.WithLabelValues(thread, "403").Inc()
		http.Error(w, "not allowed through the credential proxy", http.StatusForbidden)
		return
	}
	token, err := p.currentToken()
	if err != nil {
		p.requests.WithLabelValues(thread, "502").Inc()
		slog.Error("proxy", "method", r.Method, "path", r.URL.Path, "status", http.StatusBadGateway, "thread", thread, "err", err)
		http.Error(w, "the controller has no Claude token", http.StatusBadGateway)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	p.rp.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), tokenKey{}, token)))
}

type tokenKey struct{}

// rewrite sends the request upstream with the real token in place of the
// session's, and nothing else of the session's credentials or address.
func (p *Proxy) rewrite(pr *httputil.ProxyRequest) {
	pr.SetURL(p.cfg.Upstream)
	pr.Out.Host = ""
	h := pr.Out.Header
	h.Del("X-Api-Key")
	h.Del("Cookie")
	h.Del("Authorization")
	h.Set("Authorization", "Bearer "+pr.In.Context().Value(tokenKey{}).(string))

	var betas []string
	for _, v := range h.Values("Anthropic-Beta") {
		for b := range strings.SplitSeq(v, ",") {
			if b = strings.TrimSpace(b); b != "" && b != oauthBeta {
				betas = append(betas, b)
			}
		}
	}
	h.Set("Anthropic-Beta", strings.Join(append(betas, oauthBeta), ","))
}

func (p *Proxy) logResponse(resp *http.Response) error {
	r := resp.Request
	thread := threadOf(r)
	p.requests.WithLabelValues(thread, strconv.Itoa(resp.StatusCode)).Inc()
	slog.Info("proxy", "method", r.Method, "path", r.URL.Path, "status", resp.StatusCode, "thread", thread)
	if resp.StatusCode == http.StatusTooManyRequests {
		p.noteLimit(resp.Header, time.Now())
	}
	p.notePlan(resp.Header, time.Now())
	return nil
}

// PlanWindow is one of the subscription's usage windows, shaped as the web
// client's rate limits are.
type PlanWindow struct {
	// Type is five_hour or seven_day.
	Type   string `json:"type"`
	Status string `json:"status,omitempty"`
	// Utilization is as the API sends it: 0 to 1.
	Utilization *float64 `json:"utilization,omitempty"`
	// ResetsAt is milliseconds since the epoch, zero when unknown.
	ResetsAt int64 `json:"resetsAt,omitempty"`
}

// PlanUsage is the subscription's usage per window, as of Seen. The session
// CLI does not report it: it talks to this proxy with a bearer token, not as
// a subscriber, so only the proxy sees the headers.
type PlanUsage struct {
	Windows []PlanWindow `json:"windows"`
	Seen    time.Time    `json:"seen,omitzero"`
}

// planWindows maps the header names' window to the type the web client uses.
var planWindows = []struct{ header, typ string }{
	{"5h", "five_hour"},
	{"7d", "seven_day"},
}

// notePlan keeps the usage windows a response's unified rate-limit headers
// give. A response with none (an error, say) leaves the last snapshot.
func (p *Proxy) notePlan(h http.Header, now time.Time) {
	var windows []PlanWindow
	for _, w := range planWindows {
		prefix := "Anthropic-Ratelimit-Unified-" + w.header + "-"
		pw := PlanWindow{Type: w.typ, Status: h.Get(prefix + "Status")}
		if v, err := strconv.ParseFloat(h.Get(prefix+"Utilization"), 64); err == nil && v >= 0 {
			pw.Utilization = &v
		}
		if v, err := strconv.ParseInt(h.Get(prefix+"Reset"), 10, 64); err == nil && v > 0 {
			pw.ResetsAt = v * 1000
		}
		if pw.Utilization != nil {
			windows = append(windows, pw)
		}
	}
	if len(windows) == 0 {
		return
	}
	p.mu.Lock()
	p.plan = PlanUsage{Windows: windows, Seen: now}
	p.mu.Unlock()
}

// PlanUsage is the last plan usage seen; no windows when none has been.
func (p *Proxy) PlanUsage() PlanUsage {
	p.mu.Lock()
	defer p.mu.Unlock()
	return PlanUsage{Windows: append([]PlanWindow{}, p.plan.Windows...), Seen: p.plan.Seen}
}

// unifiedReset is the header a subscription's 429 gives its reset time in,
// as Unix seconds.
const unifiedReset = "Anthropic-Ratelimit-Unified-Reset"

// noteLimit records when a 429's limit resets: the unified reset time, else
// Retry-After seconds, else unknown (zero).
func (p *Proxy) noteLimit(h http.Header, now time.Time) {
	var until time.Time
	if v, err := strconv.ParseInt(h.Get(unifiedReset), 10, 64); err == nil && v > 0 {
		until = time.Unix(v, 0)
	} else if v, err := strconv.Atoi(h.Get("Retry-After")); err == nil && v >= 0 {
		until = now.Add(time.Duration(v) * time.Second)
	}
	slog.Warn("upstream rate limit", "unified_reset", h.Get(unifiedReset), "unified_status", h.Get("Anthropic-Ratelimit-Unified-Status"),
		"retry_after", h.Get("Retry-After"), "until", until)
	p.mu.Lock()
	p.limitedUntil = until
	p.mu.Unlock()
}

// LimitedUntil is when the last 429's limit resets, or zero when it is
// unknown or already past.
func (p *Proxy) LimitedUntil() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.limitedUntil.Before(time.Now()) {
		return time.Time{}
	}
	return p.limitedUntil
}

func (p *Proxy) upstreamError(w http.ResponseWriter, r *http.Request, err error) {
	thread := threadOf(r)
	p.requests.WithLabelValues(thread, "502").Inc()
	slog.Error("proxy", "method", r.Method, "path", r.URL.Path, "status", http.StatusBadGateway, "thread", thread, "err", err)
	w.WriteHeader(http.StatusBadGateway)
}

func threadOf(r *http.Request) string {
	if s, ok := sessions.SessionFrom(r.Context()); ok {
		return strconv.FormatInt(s.ThreadID, 10)
	}
	return ""
}
