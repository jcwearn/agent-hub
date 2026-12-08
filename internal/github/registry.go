package github

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Repo is one repo the App is installed on.
type Repo struct {
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
}

// Registry is the set of repos agents may work in: those the App is
// installed on. Anything else is refused by the github-proxy.
type Registry struct {
	app  *App
	size prometheus.Gauge

	mu     sync.RWMutex
	repos  map[string]Repo // by lower-cased full name
	loaded bool
}

// NewRegistry returns an empty registry; Refresh or Run fills it.
func NewRegistry(app *App, reg prometheus.Registerer) *Registry {
	r := &Registry{
		app: app,
		size: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "agent_hub_github_registry_repos",
			Help: "Repos the GitHub App is installed on, as of the last refresh.",
		}),
	}
	reg.MustRegister(r.size)
	return r
}

// perPage is GitHub's largest page.
const perPage = 100

// Refresh reads the installation's repos from GitHub, with a token that can
// read metadata and nothing else. On failure the previous list stays.
func (r *Registry) Refresh(ctx context.Context) error {
	tok, err := r.app.mint(ctx, nil, map[string]string{"metadata": "read"})
	if err != nil {
		return err
	}
	repos := map[string]Repo{}
	for page := 1; ; page++ {
		var resp struct {
			Total        int    `json:"total_count"`
			Repositories []Repo `json:"repositories"`
		}
		path := "/installation/repositories?per_page=" + strconv.Itoa(perPage) + "&page=" + strconv.Itoa(page)
		if err := r.app.do(ctx, tok.Token, http.MethodGet, path, nil, http.StatusOK, &resp); err != nil {
			return err
		}
		for _, repo := range resp.Repositories {
			repos[strings.ToLower(repo.FullName)] = repo
		}
		if len(resp.Repositories) < perPage || len(repos) >= resp.Total {
			break
		}
	}
	r.mu.Lock()
	r.repos, r.loaded = repos, true
	r.mu.Unlock()
	r.size.Set(float64(len(repos)))
	return nil
}

// Run refreshes the registry now and then every interval until ctx ends.
// Failures are logged and retried at the next tick; GitHub being down must
// not stop the controller.
func (r *Registry) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := r.Refresh(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Error("GitHub registry refresh", "err", err)
		} else {
			slog.Info("GitHub registry refreshed", "repos", r.Len())
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Lookup returns the repo with this full name (owner/name, any case), if the
// App is installed on it.
func (r *Registry) Lookup(fullName string) (Repo, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	repo, ok := r.repos[strings.ToLower(fullName)]
	return repo, ok
}

// Names returns every repo's full name, sorted.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.repos))
	for _, repo := range r.repos {
		names = append(names, repo.FullName)
	}
	slices.Sort(names)
	return names
}

// Len is the number of repos.
func (r *Registry) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.repos)
}

// Loaded reports whether a refresh has ever succeeded. Until one has, every
// repo is outside the registry.
func (r *Registry) Loaded() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.loaded
}

// List returns every repo, sorted by full name.
func (r *Registry) List() []Repo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	repos := make([]Repo, 0, len(r.repos))
	for _, repo := range r.repos {
		repos = append(repos, repo)
	}
	slices.SortFunc(repos, func(a, b Repo) int { return strings.Compare(strings.ToLower(a.FullName), strings.ToLower(b.FullName)) })
	return repos
}

// Resolve finds a repo by its full name (owner/name) or, when only one repo
// has it, by its name alone, in any case.
func (r *Registry) Resolve(name string) (Repo, bool) {
	if strings.Contains(name, "/") {
		return r.Lookup(name)
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var found Repo
	n := 0
	for _, repo := range r.repos {
		if _, short, _ := strings.Cut(repo.FullName, "/"); strings.EqualFold(short, name) {
			found = repo
			n++
		}
	}
	return found, n == 1
}
