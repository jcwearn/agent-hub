package ghproxy

import (
	"context"

	"github.com/jcwearn/agent-hub/internal/github"
	"github.com/jcwearn/agent-hub/internal/store"
)

// GitHub is what the proxy needs from internal/github (a *github.Client).
type GitHub interface {
	Token(ctx context.Context, repos []string, access github.Access) (string, error)
	Lookup(fullName string) (github.Repo, bool)
	Names() []string
	IssueAuthor(ctx context.Context, repo string, n int) (string, error)
	Node(ctx context.Context, id string) (github.NodeInfo, error)
	RefSHA(ctx context.Context, repo, ref string) (string, error)
}

// Store is what the proxy needs from the database.
type Store interface {
	AgentRefOwner(ctx context.Context, repo, ref string) (threadID int64, ok bool, err error)
	RecordAgentRef(ctx context.Context, repo, ref string, threadID int64) error
	UseGrants(ctx context.Context, threadID int64, keys []store.GrantKey) ([]store.Approval, bool, error)
	Audit(ctx context.Context, e store.AuditEvent) (store.AuditEvent, error)
}

// liveFacts answers the policy from GitHub and the database.
type liveFacts struct {
	gh GitHub
	st Store
}

func (f liveFacts) Repo(fullName string) (string, bool) {
	r, ok := f.gh.Lookup(fullName)
	return r.DefaultBranch, ok
}

func (f liveFacts) Author(ctx context.Context, repo string, n int) (string, error) {
	return f.gh.IssueAuthor(ctx, repo, n)
}

func (f liveFacts) Node(ctx context.Context, id string) (Node, error) {
	n, err := f.gh.Node(ctx, id)
	return Node{Repo: n.Repo, Author: n.Author, Number: n.Number, Name: n.Name}, err
}

func (f liveFacts) RefOwner(ctx context.Context, repo, ref string) (thread int64, ok bool, err error) {
	return f.st.AgentRefOwner(ctx, repo, ref)
}
