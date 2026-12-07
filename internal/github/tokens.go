package github

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Access is how much a token may do.
type Access int

const (
	// Read is for fetches, clones and API reads.
	Read Access = iota
	// Write is for pushes and the API writes the policy allows.
	Write
)

func (a Access) String() string {
	if a == Write {
		return "write"
	}
	return "read"
}

// permissions are what each access level asks for. Write asks for exactly
// what the App is granted; there is no administration, secrets or members
// permission to ask for.
func (a Access) permissions() map[string]string {
	if a == Write {
		return map[string]string{
			"contents":      "write",
			"pull_requests": "write",
			"issues":        "write",
			"workflows":     "write",
			"actions":       "write",
			"checks":        "read",
			"metadata":      "read",
		}
	}
	return map[string]string{
		"contents":      "read",
		"pull_requests": "read",
		"issues":        "read",
		"actions":       "read",
		"checks":        "read",
		"metadata":      "read",
	}
}

// refreshBefore is how long before expiry a cached token is replaced, so a
// token handed out is good for at least that long. GitHub's last an hour.
const refreshBefore = 5 * time.Minute

// Tokens hands out installation tokens narrowed to the repos a request is
// for and to read or write access, reusing one until it nears expiry.
type Tokens struct {
	app    *App
	counts *prometheus.CounterVec

	mu    sync.Mutex
	cache map[string]Token
}

// NewTokens returns a token cache for app.
func NewTokens(app *App, reg prometheus.Registerer) *Tokens {
	t := &Tokens{
		app:   app,
		cache: map[string]Token{},
		counts: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "agent_hub_github_tokens_total",
			Help: "Installation tokens handed out, by result: minted, cached (reused) or error.",
		}, []string{"result"}),
	}
	reg.MustRegister(t.counts)
	return t
}

// For returns a token for repos (full names, owner/name, all on the
// installation's account) with the given access.
func (t *Tokens) For(ctx context.Context, repos []string, access Access) (string, error) {
	if len(repos) == 0 {
		return "", fmt.Errorf("github: a token must name its repos")
	}
	_, owner, err := t.app.Installation(ctx)
	if err != nil {
		t.counts.WithLabelValues("error").Inc()
		return "", err
	}
	names := make([]string, 0, len(repos))
	for _, full := range repos {
		o, name, ok := strings.Cut(full, "/")
		if !ok || name == "" || !strings.EqualFold(o, owner) {
			t.counts.WithLabelValues("error").Inc()
			return "", fmt.Errorf("github: %q is not a repo of %s", full, owner)
		}
		names = append(names, strings.ToLower(name))
	}
	slices.Sort(names)
	names = slices.Compact(names)
	key := access.String() + ":" + strings.Join(names, ",")

	t.mu.Lock()
	defer t.mu.Unlock()
	if tok, ok := t.cache[key]; ok && t.app.now().Add(refreshBefore).Before(tok.ExpiresAt) {
		t.counts.WithLabelValues("cached").Inc()
		return tok.Token, nil
	}
	tok, err := t.app.InstallationToken(ctx, names, access.permissions())
	if err != nil {
		t.counts.WithLabelValues("error").Inc()
		return "", err
	}
	t.prune()
	t.cache[key] = tok
	t.counts.WithLabelValues("minted").Inc()
	return tok.Token, nil
}

// prune drops expired tokens, so the cache holds at most one live token per
// repo set and access level. Called with mu held.
func (t *Tokens) prune() {
	now := t.app.now()
	for k, tok := range t.cache {
		if !now.Before(tok.ExpiresAt) {
			delete(t.cache, k)
		}
	}
}
