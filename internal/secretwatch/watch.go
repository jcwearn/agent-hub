// Package secretwatch tells an agent when the PR behind a created secret card
// merges, so it confirms the ExternalSecret synced.
package secretwatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jcwearn/agent-hub/internal/github"
	"github.com/jcwearn/agent-hub/internal/relay"
	"github.com/jcwearn/agent-hub/internal/store"
)

// Actor sends the messages and appears in the audit log.
const Actor = "agent-hub"

const (
	// every is how often merged PRs are looked for.
	every = 2 * time.Minute
	// window is how long after Created a card is watched. A PR that never
	// merges into the default branch (closed, abandoned, never opened) ends
	// the watch quietly then.
	window = 30 * 24 * time.Hour
	// maxBranches is how many branches one tick asks GitHub about.
	maxBranches = 25
	// compareFor is how long after a merge a failed read of the merged file
	// is retried before the message goes without the comparison.
	compareFor = time.Hour
)

// Store is what the watch needs from the database.
type Store interface {
	WatchedSecrets(ctx context.Context, since time.Time) ([]store.SecretRequest, error)
	NotifySecretSynced(ctx context.Context, threadID int64, requestID string, pr int, changed bool, text, by string) (store.SecretRequest, store.Message, []store.Event, error)
	Audit(ctx context.Context, e store.AuditEvent) (store.AuditEvent, error)
}

// GitHub is what the watch reads from GitHub.
type GitHub interface {
	MergedPR(ctx context.Context, repo, branch, base string, since time.Time) (*github.Merged, error)
	File(ctx context.Context, repo, ref, path string) ([]byte, error)
	Lookup(fullName string) (github.Repo, bool)
}

var _ GitHub = (*github.Client)(nil)

// Sessions starts a thread's session.
type Sessions interface {
	Ensure(ctx context.Context, threadID int64, actor string) (store.Session, error)
}

// Agents delivers a message to a thread's agent-host.
type Agents interface {
	SendUser(ctx context.Context, threadID int64, m store.Message) error
}

// Watcher looks for merged PRs behind created secret cards.
type Watcher struct {
	Store    Store
	GitHub   GitHub
	Sessions Sessions
	Agents   Agents
	Publish  func(store.Event)
	// Now is the clock; tests replace it.
	Now func() time.Time
}

func (w *Watcher) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

// Run looks for merges every two minutes until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		w.tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

type branch struct{ repo, name string }

// tick asks GitHub once per watched branch, newest cards first, and notifies
// the cards whose PR merged into the default branch after they were raised.
func (w *Watcher) tick(ctx context.Context) {
	cards, err := w.Store.WatchedSecrets(ctx, w.now().Add(-window))
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("secret watch: cards", "err", err)
		}
		return
	}
	var order []branch
	byBranch := map[branch][]store.SecretRequest{}
	for _, c := range cards {
		b := branch{c.Repo, c.Branch}
		if _, ok := byBranch[b]; !ok {
			order = append(order, b)
		}
		byBranch[b] = append(byBranch[b], c)
	}
	if len(order) > maxBranches {
		order = order[:maxBranches]
	}
	for _, b := range order {
		w.branch(ctx, b, byBranch[b])
	}
}

func (w *Watcher) branch(ctx context.Context, b branch, cards []store.SecretRequest) {
	r, ok := w.GitHub.Lookup(b.repo)
	if !ok {
		slog.Warn("secret watch: repo not installed", "repo", b.repo)
		return
	}
	since := cards[0].CreatedAt
	for _, c := range cards {
		if c.CreatedAt.Before(since) {
			since = c.CreatedAt
		}
	}
	m, err := w.GitHub.MergedPR(ctx, r.FullName, b.name, r.DefaultBranch, since)
	if err != nil {
		slog.Warn("secret watch: merged PR", "repo", b.repo, "branch", b.name, "err", err)
		return
	}
	if m == nil {
		return
	}
	for _, c := range cards {
		if !m.MergedAt.Before(c.CreatedAt) {
			w.notify(ctx, c, m)
		}
	}
}

// comparison is how the merged file compares with the one the card was
// answered for.
type comparison int

const (
	same comparison = iota
	changed
	unknown
)

func (w *Watcher) compare(ctx context.Context, c store.SecretRequest, m *github.Merged) (comparison, bool) {
	if m.MergeCommit == "" {
		return unknown, true
	}
	b, err := w.GitHub.File(ctx, c.Repo, m.MergeCommit, c.Path)
	switch {
	case errors.Is(err, github.ErrNoFile):
		return changed, true
	case err != nil:
		slog.Warn("secret watch: merged file", "card", c.RequestID, "err", err)
		// Retried at the next tick, until the merge is old.
		return unknown, w.now().Sub(m.MergedAt) > compareFor
	}
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != c.Digest {
		return changed, true
	}
	return same, true
}

func (w *Watcher) notify(ctx context.Context, c store.SecretRequest, m *github.Merged) {
	cmp, ok := w.compare(ctx, c, m)
	if !ok {
		return
	}
	if _, err := w.Sessions.Ensure(ctx, c.ThreadID, Actor); err != nil {
		slog.Warn("secret watch: start session", "thread", c.ThreadID, "err", err)
		return
	}
	_, msg, events, err := w.Store.NotifySecretSynced(ctx, c.ThreadID, c.RequestID, m.Number, cmp != same, text(c, m.Number, cmp), Actor)
	if err != nil {
		if !errors.Is(err, store.ErrSecretState) {
			slog.Error("secret watch: notify", "card", c.RequestID, "err", err)
		}
		return
	}
	for _, ev := range events {
		w.Publish(ev)
	}
	payload, _ := json.Marshal(map[string]any{"id": c.RequestID, "pr": m.Number, "changed": cmp != same, "compared": cmp != unknown})
	if _, err := w.Store.Audit(ctx, store.AuditEvent{
		Actor: Actor, ThreadID: &c.ThreadID, Kind: "secret", Target: c.Repo + ":" + c.Path,
		Decision: store.SecretSyncedNotified, Payload: payload,
	}); err != nil {
		slog.Error("secret watch: audit", "card", c.RequestID, "err", err)
	}
	if err := w.Agents.SendUser(ctx, c.ThreadID, msg); err != nil && !errors.Is(err, relay.ErrNotConnected) {
		slog.Warn("secret watch: send", "thread", c.ThreadID, "err", err)
	}
}

// text is the message for a card whose PR merged. Everything in it was
// minted or validated by agent-hub: the card id, the repo, the path, the PR
// number, and the namespace and names, which the check holds to DNS names.
func text(c store.SecretRequest, pr int, cmp comparison) string {
	refs := make([]string, len(c.Names))
	for i, n := range c.Names {
		refs[i] = c.Namespace + "/" + n
	}
	first := ""
	if len(c.Names) > 0 {
		first = c.Names[0]
	}
	t := fmt.Sprintf("Secret card %s: PR #%d in %s merged. Flux applies it within its sync interval (minutes). "+
		"Confirm with kubectl that %s %s %s SecretSynced (`kubectl -n %s get externalsecret %s`); "+
		"if it is not there yet, wait and check again before you report the result.",
		c.RequestID, pr, c.Repo, plural(len(refs), "ExternalSecret", "ExternalSecrets"), strings.Join(refs, ", "),
		plural(len(refs), "is", "are"), c.Namespace, first)
	switch cmp {
	case changed:
		t += fmt.Sprintf(" Note: the merged %s is not the file the user created the values for (it changed after the card was answered). "+
			"Check which keys it reads before you confirm, and tell the user.", c.Path)
	case unknown:
		t += fmt.Sprintf(" Note: agent-hub could not compare the merged %s with the file the user answered for.", c.Path)
	}
	return t
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
