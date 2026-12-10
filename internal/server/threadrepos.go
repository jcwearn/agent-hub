package server

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jcwearn/agent-hub/internal/github"
)

// prTTL is how long a branch's pull request is cached: the chips are
// refetched as the agent works, and GitHub need not be asked each time.
const prTTL = 30 * time.Second

type prCache struct {
	mu      sync.Mutex
	entries map[string]prEntry
}

type prEntry struct {
	pr *github.PR
	at time.Time
}

// get returns the cached pull request for repo's branch, or looks it up.
// A failed lookup is not cached.
func (c *prCache) get(ctx context.Context, prs PRs, repo, branch string) (*github.PR, error) {
	key := strings.ToLower(repo) + " " + branch
	c.mu.Lock()
	e, ok := c.entries[key]
	c.mu.Unlock()
	if ok && time.Since(e.at) < prTTL {
		return e.pr, nil
	}
	pr, err := prs.BranchPR(ctx, repo, branch)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]prEntry{}
	}
	c.entries[key] = prEntry{pr: pr, at: time.Now()}
	c.mu.Unlock()
	return pr, nil
}

type repoBranch struct {
	Name string     `json:"name"`
	PR   *github.PR `json:"pr"`
}

type threadRepo struct {
	Repo     string       `json:"repo"`
	URL      string       `json:"url"`
	Branches []repoBranch `json:"branches"`
}

// threadRepos lists the thread's repos, with the agent/ branches it created
// in each and their pull requests. A repo the agent pushed to without it
// being named is listed too.
func (s *Server) threadRepos(w http.ResponseWriter, r *http.Request) {
	chat, id := s.opts.Chat, s.chatID(r)
	names, err := chat.Store.ThreadRepos(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	refs, err := chat.Store.ThreadAgentRefs(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	repos := []threadRepo{}
	index := map[string]int{}
	add := func(name string) int {
		key := strings.ToLower(name)
		if i, ok := index[key]; ok {
			return i
		}
		// agent_refs keeps repos lower-cased; the registry has GitHub's
		// spelling.
		if chat.Repos != nil {
			if repo, ok := chat.Repos.Resolve(name); ok {
				name = repo.FullName
			}
		}
		index[key] = len(repos)
		repos = append(repos, threadRepo{Repo: name, URL: "https://github.com/" + name, Branches: []repoBranch{}})
		return index[key]
	}
	for _, n := range names {
		add(n)
	}
	for _, ref := range refs {
		i := add(ref.Repo)
		b := repoBranch{Name: strings.TrimPrefix(ref.Ref, "refs/heads/")}
		if chat.PRs != nil {
			pr, err := chat.prs.get(r.Context(), chat.PRs, repos[i].Repo, b.Name)
			if err != nil {
				slog.Warn("look up a branch's pull request", "repo", repos[i].Repo, "branch", b.Name, "err", err)
			}
			b.PR = pr
		}
		repos[i].Branches = append(repos[i].Branches, b)
	}
	writeJSON(w, http.StatusOK, map[string]any{"repos": repos})
}

const (
	// reviewWindow is how recently a thread must have been active for its
	// pull requests to be listed for review.
	reviewWindow = 30 * 24 * time.Hour
	// prLookups is how many branches are looked up on GitHub at once.
	prLookups = 8
)

type openPR struct {
	github.PR
	Repo        string `json:"repo"`
	Branch      string `json:"branch"`
	ThreadID    int64  `json:"threadId"`
	ThreadTitle string `json:"threadTitle"`
}

// openPRs lists the open pull requests from the agent/ branches of recently
// active threads, newest thread first: the PRs waiting on a review.
func (s *Server) openPRs(w http.ResponseWriter, r *http.Request) {
	prs := []openPR{}
	chat := s.opts.Chat
	if chat == nil || chat.PRs == nil {
		writeJSON(w, http.StatusOK, map[string]any{"prs": prs})
		return
	}
	refs, err := chat.Store.RecentAgentRefs(r.Context(), reviewWindow)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	found := make([]*github.PR, len(refs))
	sem := make(chan struct{}, prLookups)
	var wg sync.WaitGroup
	for i, ref := range refs {
		repo := ref.Repo
		if chat.Repos != nil {
			if rp, ok := chat.Repos.Resolve(repo); ok {
				repo = rp.FullName
			}
		}
		refs[i].Repo = repo
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			pr, err := chat.prs.get(r.Context(), chat.PRs, repo, strings.TrimPrefix(ref.Ref, "refs/heads/"))
			if err != nil {
				slog.Warn("look up a branch's pull request", "repo", repo, "ref", ref.Ref, "err", err)
			}
			found[i] = pr
		})
	}
	wg.Wait()
	for i, pr := range found {
		if pr == nil || pr.State != "open" {
			continue
		}
		ref := refs[i]
		prs = append(prs, openPR{PR: *pr, Repo: ref.Repo, Branch: strings.TrimPrefix(ref.Ref, "refs/heads/"),
			ThreadID: ref.ThreadID, ThreadTitle: ref.ThreadTitle})
	}
	writeJSON(w, http.StatusOK, map[string]any{"prs": prs})
}
