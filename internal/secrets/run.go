package secrets

import (
	"context"
	"fmt"
	"strings"

	"github.com/jcwearn/agent-hub/internal/github"
)

// Source is what Checker reads GitHub through.
type Source interface {
	Getter
	RefSHA(ctx context.Context, repo, ref string) (string, error)
	Lookup(fullName string) (github.Repo, bool)
}

var _ Source = (*github.Client)(nil)

// Owners tells which thread created a branch.
type Owners interface {
	AgentRefOwner(ctx context.Context, repo, ref string) (threadID int64, ok bool, err error)
}

// maxBranch is the longest branch name accepted.
const maxBranch = 255

// Checker runs the check for a thread's request: the repo must be the one
// secret cards are for, and the branch one the thread created.
type Checker struct {
	Source Source
	Owners Owners
	// Repo is the repo whose ExternalSecrets secret cards are for
	// (owner/name).
	Repo string
}

// Check reads repo at the head of branch, compared with the default
// branch's tip, and checks req. A *Refusal is the agent's to fix; any other
// error is a failed read.
func (c *Checker) Check(ctx context.Context, threadID int64, repo, branch string, req Request) (Result, error) {
	if !strings.EqualFold(repo, c.Repo) {
		return Result{}, refuse("secret cards are only for ExternalSecrets in %s; for a secret anywhere else, use request_user_action", c.Repo)
	}
	r, ok := c.Source.Lookup(c.Repo)
	if !ok {
		return Result{}, refuse("agent-hub's GitHub App is not installed on %s", c.Repo)
	}
	switch {
	case branch == "" || len(branch) > maxBranch:
		return Result{}, refuse("give the branch the ExternalSecret is on, at most %d characters", maxBranch)
	case strings.HasPrefix(branch, "refs/"):
		return Result{}, refuse("give the branch name without refs/, for example agent/add-demo")
	case branch == r.DefaultBranch:
		return Result{}, refuse("the ExternalSecret must be on a branch of yours, not on %s", r.DefaultBranch)
	}
	ref := "refs/heads/" + branch
	owner, ok, err := c.Owners.AgentRefOwner(ctx, r.FullName, ref)
	if err != nil {
		return Result{}, err
	}
	if !ok || owner != threadID {
		return Result{}, refuse("%s is not a branch this thread created; push the ExternalSecret to an agent/ branch of your own, or use request_user_action", branch)
	}
	head, err := c.Source.RefSHA(ctx, r.FullName, ref)
	if err != nil {
		return Result{}, err
	}
	if head == "" {
		return Result{}, refuse("%s is not on GitHub; push it first", branch)
	}
	main, err := c.Source.RefSHA(ctx, r.FullName, "refs/heads/"+r.DefaultBranch)
	if err != nil {
		return Result{}, err
	}
	if main == "" {
		return Result{}, fmt.Errorf("the default branch %s of %s has no commit", r.DefaultBranch, r.FullName)
	}
	files, err := Fetch(ctx, c.Source, r.FullName, main, head, req)
	if err != nil {
		return Result{}, err
	}
	res, err := Check(req, files)
	if err != nil {
		return Result{}, err
	}
	res.Repo = r.FullName
	return res, nil
}
