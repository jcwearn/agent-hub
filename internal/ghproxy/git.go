package ghproxy

import (
	"context"
	"fmt"
	"strings"

	"github.com/jcwearn/agent-hub/internal/store"
)

// isZero reports whether id is git's "no object" id: the old side of a
// create, the new side of a delete. SHA-256 repos send a longer run of
// zeros, so any all-zero id counts.
func isZero(id string) bool {
	return id != "" && strings.Trim(id, "0") == ""
}

// RefUpdate is one command in a git push: move Ref from Old to New.
type RefUpdate struct {
	Old, New, Ref string
}

// AgentBranchPrefix is the namespace agents create branches in.
const AgentBranchPrefix = "refs/heads/agent/"

// RefDecision is the verdict on one ref of a push.
type RefDecision struct {
	Decision
	Update RefUpdate
	// Create is set when the push creates an agent branch, which the proxy
	// records as this thread's once GitHub accepts it.
	Create bool
}

// Push decides each ref update of a push by thread to repo. The proxy
// refuses the whole push if any ref is not allowed.
func (p *Policy) Push(ctx context.Context, thread int64, repo string, updates []RefUpdate) []RefDecision {
	out := make([]RefDecision, 0, len(updates))
	defaultBranch, d, ok := p.repo(repo)
	for _, u := range updates {
		rd := RefDecision{Update: u}
		if ok {
			rd = p.pushRef(ctx, thread, repo, defaultBranch, u)
		} else {
			rd.Decision = d
		}
		out = append(out, rd)
	}
	return out
}

func (p *Policy) pushRef(ctx context.Context, thread int64, repo, defaultBranch string, u RefUpdate) RefDecision {
	rd := RefDecision{Update: u}
	set := func(d Decision) RefDecision {
		d.Repos = []string{repo}
		for i := range d.Asks {
			d.Asks[i].Repo = strings.ToLower(repo)
		}
		rd.Decision = d
		return rd
	}
	branch, isBranch := strings.CutPrefix(u.Ref, "refs/heads/")
	switch {
	case !validRef(u.Ref):
		return set(deny(fmt.Sprintf("%q is not a valid ref", u.Ref)))
	case isZero(u.New):
		return set(deny("deleting branches, tags or refs is never allowed"))
	case strings.HasPrefix(u.Ref, "refs/tags/"):
		return set(deny("agents never push tags"))
	case !isBranch:
		return set(deny(fmt.Sprintf("agents push only branches, not %s", u.Ref)))
	case branch == defaultBranch:
		return set(deny(fmt.Sprintf("pushing to the default branch (%s) is never allowed; open a PR", branch)))
	}

	agent := strings.HasPrefix(u.Ref, AgentBranchPrefix)
	if isZero(u.Old) {
		if !agent {
			return set(deny(fmt.Sprintf("agents create branches only under agent/ (not %s)", branch)))
		}
		owner, exists, err := p.Facts.RefOwner(ctx, repo, u.Ref)
		if err != nil {
			return set(deny(fmt.Sprintf("could not check who created %s: %v", branch, err)))
		}
		if exists && owner != thread {
			// The branch was deleted outside the hub and is being recreated
			// by a different thread.
			return set(approve(fmt.Sprintf("%s was created by thread %d", branch, owner)).asking(store.ActionPush, repo, u.Ref))
		}
		rd.Create = true
		return set(allow("create the agent branch " + branch))
	}

	owner, exists, err := p.Facts.RefOwner(ctx, repo, u.Ref)
	switch {
	case err != nil:
		return set(deny(fmt.Sprintf("could not check who created %s: %v", branch, err)))
	case agent && exists && owner == thread:
		return set(allow("push to the thread's own branch " + branch))
	case agent && exists:
		return set(approve(fmt.Sprintf("%s belongs to thread %d", branch, owner)).asking(store.ActionPush, repo, u.Ref))
	}
	return set(approve(fmt.Sprintf("%s was not created by this thread", branch)).asking(store.ActionPush, repo, u.Ref))
}

// validRef is a conservative subset of git's ref-name rules: enough to
// refuse anything that could name one ref to the policy and another to
// GitHub.
func validRef(ref string) bool {
	if !strings.HasPrefix(ref, "refs/") || strings.HasSuffix(ref, "/") || strings.HasSuffix(ref, ".lock") ||
		strings.Contains(ref, "..") || strings.Contains(ref, "//") || strings.Contains(ref, "@{") {
		return false
	}
	for _, r := range ref {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(" ~^:?*[\\", r) {
			return false
		}
	}
	for seg := range strings.SplitSeq(ref, "/") {
		if seg == "" || strings.HasPrefix(seg, ".") {
			return false
		}
	}
	return true
}
