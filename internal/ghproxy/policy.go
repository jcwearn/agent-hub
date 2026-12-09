// Package ghproxy decides what session pods may do on GitHub. Every REST
// call, GraphQL mutation and git push an agent makes passes through the
// controller's github-proxy, which asks this package first. The policy is
// the capability table in docs/plans/agent-hub/plan.md: what is not
// explicitly allowed is refused.
//
// The policy itself does no I/O. What it needs to know about GitHub (who
// opened a PR, which thread created a branch) it asks through Facts, which
// the proxy implements.
package ghproxy

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/jcwearn/agent-hub/internal/store"
)

// Verdict is what the proxy does with a request.
type Verdict int

const (
	// Deny refuses the request.
	Deny Verdict = iota
	// Approve needs a human's approval in the UI: the proxy forwards it only
	// with a grant for each of the decision's Asks, from an approval card.
	Approve
	// Allow forwards the request.
	Allow
)

func (v Verdict) String() string {
	switch v {
	case Allow:
		return "allow"
	case Approve:
		return "needs_approval"
	default:
		return "deny"
	}
}

// Decision is a verdict and why.
type Decision struct {
	Verdict Verdict
	Reason  string
	// Repos the request acts on (owner/name), when known.
	Repos []string
	// Asks are what an Approve decision needs granted: one grant each.
	Asks []store.GrantKey
	// ApprovedBy names who approved the grants that let it through.
	ApprovedBy []string
}

// asking adds what an Approve decision needs granted: action in repo on
// target (a ref, an issue or PR number, or "" for any).
func (d Decision) asking(action, repo, target string) Decision {
	d.Asks = append(d.Asks, store.GrantKey{Action: action, Repo: strings.ToLower(repo), Target: target})
	return d
}

func number(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func allow(reason string, repos ...string) Decision {
	return Decision{Verdict: Allow, Reason: reason, Repos: repos}
}

func approve(reason string, repos ...string) Decision {
	return Decision{Verdict: Approve, Reason: reason, Repos: repos}
}

func deny(reason string, repos ...string) Decision {
	return Decision{Verdict: Deny, Reason: reason, Repos: repos}
}

// worse returns the stricter of two decisions: one denied part denies the
// whole request.
func worse(a, b Decision) Decision {
	if b.Verdict < a.Verdict {
		b.Repos = appendNew(b.Repos, a.Repos...)
		return b
	}
	a.Repos = appendNew(a.Repos, b.Repos...)
	if a.Verdict == Approve && b.Verdict == Approve {
		a.Asks = append(a.Asks, b.Asks...)
	}
	return a
}

func appendNew(dst []string, src ...string) []string {
	for _, s := range src {
		found := false
		for _, d := range dst {
			if strings.EqualFold(d, s) {
				found = true
				break
			}
		}
		if !found {
			dst = append(dst, s)
		}
	}
	return dst
}

// Node is what the policy needs to know about a GraphQL node a mutation
// targets.
type Node struct {
	// Repo is the owner/name of the repository the node belongs to, or the
	// repository itself for a Repository node. Empty if it belongs to none.
	Repo string
	// Author is the login of whoever opened the PR or issue, as the REST API
	// spells it (an App's bot is "name[bot]"). Empty for other node types.
	Author string
	// Number is the PR's or issue's number; 0 for other node types.
	Number int
	// Name is a label's name; "" for other node types.
	Name string
}

// Facts answers the policy's questions about GitHub and the hub. A lookup
// error refuses the request: the policy never guesses.
type Facts interface {
	// Repo reports whether owner/name is in the registry, and its default
	// branch.
	Repo(fullName string) (defaultBranch string, ok bool)
	// Author is the login (REST spelling) of whoever opened issue or PR
	// number n in repo.
	Author(ctx context.Context, repo string, n int) (string, error)
	// Node resolves a GraphQL node id.
	Node(ctx context.Context, id string) (Node, error)
	// RefOwner is the thread that created ref (refs/heads/...) in repo
	// through the proxy, if any did.
	RefOwner(ctx context.Context, repo, ref string) (thread int64, ok bool, err error)
}

// Policy decides requests for one bot identity.
type Policy struct {
	// Bot is the App's bot login, as the REST API spells it
	// ("jcwearn-agent-hub[bot]"). PRs and issues it opened are the agents'.
	Bot   string
	Facts Facts
}

func (p *Policy) isBot(login string) bool {
	return login != "" && strings.EqualFold(login, p.Bot)
}

// repo checks that owner/name is in the registry, returning its canonical
// default branch.
func (p *Policy) repo(fullName string) (string, Decision, bool) {
	branch, ok := p.Facts.Repo(fullName)
	if !ok {
		return "", deny(fmt.Sprintf("%s is not in the registry (repos the GitHub App is installed on)", fullName), fullName), false
	}
	if branch == "" {
		// Without it, a push to the default branch could not be recognised.
		return "", deny(fmt.Sprintf("%s has no known default branch", fullName), fullName), false
	}
	return branch, Decision{}, true
}

// Fetch decides a clone, fetch or ref advertisement.
func (p *Policy) Fetch(repo string) Decision {
	if _, d, ok := p.repo(repo); !ok {
		return d
	}
	return allow("read", repo)
}
