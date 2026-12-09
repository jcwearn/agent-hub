package ghproxy

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jcwearn/agent-hub/internal/store"
)

const bot = "agent-hub[bot]"

// facts is a fixed GitHub: two registry repos, a few PRs and issues, and two
// agent branches in octo/app belonging to threads 7 and 8.
type facts struct{}

func (facts) Repo(name string) (string, bool) {
	switch strings.ToLower(name) {
	case "octo/app":
		return "main", true
	case "octo/infra":
		return "trunk", true
	case "octo/broken":
		return "", true
	}
	return "", false
}

func (facts) Author(_ context.Context, repo string, n int) (string, error) {
	if !strings.EqualFold(repo, "octo/app") {
		return "", errors.New("not found")
	}
	switch n {
	case 1:
		return bot, nil
	case 2:
		return "jcwearn", nil
	case 3:
		return "renovate[bot]", nil
	}
	return "", errors.New("not found")
}

var nodes = map[string]Node{
	"R_app":       {Repo: "octo/app"},
	"R_other":     {Repo: "someone/else"},
	"PR_bot":      {Repo: "octo/app", Author: bot},
	"PR_human":    {Repo: "octo/app", Author: "jcwearn", Number: 2},
	"I_human":     {Repo: "octo/app", Author: "jcwearn", Number: 5},
	"PR_other":    {Repo: "someone/else", Author: bot},
	"PRR_review":  {Repo: "octo/app"},
	"U_user":      {},
	"L_minor":     {Repo: "octo/app", Name: "release:minor"},
	"L_skip":      {Repo: "octo/app", Name: "release:skip"},
	"L_major":     {Repo: "octo/app", Name: "release:major"},
	"L_bug":       {Repo: "octo/app", Name: "bug"},
	"L_elsewhere": {Repo: "someone/else", Name: "release:minor"},
}

func (facts) Node(_ context.Context, id string) (Node, error) {
	n, ok := nodes[id]
	if !ok {
		return Node{}, errors.New("no such node")
	}
	return n, nil
}

func (facts) RefOwner(_ context.Context, repo, ref string) (thread int64, ok bool, err error) {
	if !strings.EqualFold(repo, "octo/app") {
		return 0, false, nil
	}
	switch ref {
	case "refs/heads/agent/mine":
		return 7, true, nil
	case "refs/heads/agent/theirs":
		return 8, true, nil
	case "refs/heads/agent/broken-lookup":
		return 0, false, errors.New("database down")
	}
	return 0, false, nil
}

func policy() *Policy { return &Policy{Bot: bot, Facts: facts{}} }

func check(t *testing.T, d Decision, want Verdict, reason string) {
	t.Helper()
	if d.Verdict != want {
		t.Errorf("verdict = %s (%q), want %s", d.Verdict, d.Reason, want)
	}
	if reason != "" && !strings.Contains(d.Reason, reason) {
		t.Errorf("reason = %q, want it to mention %q", d.Reason, reason)
	}
	if d.Reason == "" {
		t.Error("no reason")
	}
}

// TestREST covers every REST row of the capability table.
func TestREST(t *testing.T) {
	tests := []struct {
		name, method, path, body string
		want                     Verdict
		reason                   string
	}{
		// Allowed autonomously.
		{"read a PR", "GET", "/repos/octo/app/pulls/2", "", Allow, ""},
		{"read case-insensitive repo", "GET", "/repos/Octo/App/contents/README.md?ref=main", "", Allow, ""},
		{"read CI logs", "GET", "/repos/octo/app/actions/runs/9/logs", "", Allow, ""},
		{"read outside /repos", "GET", "/user", "", Allow, ""},
		{"HEAD", "HEAD", "/repos/octo/app", "", Allow, ""},
		{"open a PR", "POST", "/repos/octo/app/pulls", `{"head":"agent/x","base":"main"}`, Allow, ""},
		{"edit own PR", "PATCH", "/repos/octo/app/pulls/1", `{"title":"t","body":"b"}`, Allow, ""},
		{"close own PR", "PATCH", "/repos/octo/app/pulls/1", `{"state":"closed"}`, Allow, ""},
		{"edit own issue", "PATCH", "/repos/octo/app/issues/1", `{"body":"b"}`, Allow, ""},
		{"comment on a PR", "POST", "/repos/octo/app/issues/2/comments", `{"body":"hi"}`, Allow, ""},
		{"review comment", "POST", "/repos/octo/app/pulls/2/comments", `{"body":"hi"}`, Allow, ""},
		{"reply to review comment", "POST", "/repos/octo/app/pulls/2/comments/55/replies", `{"body":"hi"}`, Allow, ""},
		{"review COMMENT", "POST", "/repos/octo/app/pulls/2/reviews", `{"event":"COMMENT","body":"x"}`, Allow, ""},
		{"pending review", "POST", "/repos/octo/app/pulls/2/reviews", `{"body":"x"}`, Allow, ""},
		{"open an issue", "POST", "/repos/octo/app/issues", `{"title":"t"}`, Allow, ""},
		{"open an issue, empty labels", "POST", "/repos/octo/app/issues", `{"title":"t","labels":[]}`, Allow, ""},
		{"release labels on own PR", "POST", "/repos/octo/app/issues/1/labels", `{"labels":["release:minor","release:skip"]}`, Allow, ""},
		{"re-run", "POST", "/repos/octo/app/actions/runs/9/rerun", "", Allow, ""},
		{"re-run failed jobs", "POST", "/repos/octo/app/actions/runs/9/rerun-failed-jobs", "", Allow, ""},
		{"re-run a job", "POST", "/repos/octo/app/actions/jobs/9/rerun", "", Allow, ""},

		// Needs in-UI approval.
		{"close someone else's PR", "PATCH", "/repos/octo/app/pulls/2", `{"state":"closed"}`, Approve, "jcwearn"},
		{"close someone else's issue with a reason", "PATCH", "/repos/octo/app/issues/3", `{"state":"closed","state_reason":"not_planned"}`, Approve, "renovate[bot]"},
		{"add labels", "POST", "/repos/octo/app/issues/1/labels", `{"labels":["bug"]}`, Approve, "labels"},
		{"release:major on own PR", "POST", "/repos/octo/app/issues/1/labels", `{"labels":["release:major"]}`, Allow, ""},
		{"a release label with another", "POST", "/repos/octo/app/issues/1/labels", `{"labels":["release:minor","bug"]}`, Approve, "labels"},
		{"release label on someone else's PR", "POST", "/repos/octo/app/issues/2/labels", `{"labels":["release:minor"]}`, Approve, "labels"},
		{"release label as objects", "POST", "/repos/octo/app/issues/1/labels", `{"labels":[{"name":"release:minor"}]}`, Approve, "labels"},
		{"release label replacing others", "PUT", "/repos/octo/app/issues/1/labels", `{"labels":["release:minor"]}`, Approve, "labels"},
		{"set labels", "PUT", "/repos/octo/app/issues/1/labels", `{"labels":["x"]}`, Approve, "labels"},
		{"remove a label", "DELETE", "/repos/octo/app/issues/1/labels/x", "", Approve, "labels"},
		{"remove all labels", "DELETE", "/repos/octo/app/issues/1/labels", "", Approve, "labels"},
		{"labels through PATCH, own PR", "PATCH", "/repos/octo/app/issues/1", `{"labels":["x"]}`, Approve, "labels"},
		{"issue with labels", "POST", "/repos/octo/app/issues", `{"title":"t","labels":["x"]}`, Approve, "labels"},
		{"workflow_dispatch", "POST", "/repos/octo/app/actions/workflows/deploy.yml/dispatches", `{"ref":"main"}`, Approve, "workflow_dispatch"},

		// Always denied.
		{"merge", "PUT", "/repos/octo/app/pulls/1/merge", `{}`, Deny, "merging"},
		{"approve a PR", "POST", "/repos/octo/app/pulls/2/reviews", `{"event":"APPROVE"}`, Deny, "approving"},
		{"approve, lower case", "POST", "/repos/octo/app/pulls/2/reviews", `{"event":"approve"}`, Deny, "approving"},
		{"submit a pending review as APPROVE", "POST", "/repos/octo/app/pulls/2/reviews/5/events", `{"event":"APPROVE"}`, Deny, "approving"},
		{"review event not a string", "POST", "/repos/octo/app/pulls/2/reviews", `{"event":["APPROVE"]}`, Deny, ""},
		{"update branch", "PUT", "/repos/octo/app/pulls/1/update-branch", `{}`, Deny, ""},
		{"edit someone else's PR", "PATCH", "/repos/octo/app/pulls/2", `{"title":"x"}`, Deny, "jcwearn"},
		{"close and retitle someone else's", "PATCH", "/repos/octo/app/pulls/2", `{"state":"closed","title":"x"}`, Deny, ""},
		{"reopen someone else's", "PATCH", "/repos/octo/app/issues/2", `{"state":"open"}`, Deny, ""},
		{"edit unknown issue", "PATCH", "/repos/octo/app/issues/99", `{"body":"x"}`, Deny, "could not check"},
		{"edit with bad body", "PATCH", "/repos/octo/app/issues/1", `nope`, Deny, "JSON"},
		{"create a ref", "POST", "/repos/octo/app/git/refs", `{"ref":"refs/heads/main","sha":"abc"}`, Deny, "refs"},
		{"move a ref", "PATCH", "/repos/octo/app/git/refs/heads/main", `{"sha":"abc","force":true}`, Deny, "refs"},
		{"delete a branch", "DELETE", "/repos/octo/app/git/refs/heads/agent/mine", "", Deny, ""},
		{"create a release", "POST", "/repos/octo/app/releases", `{"tag_name":"v1"}`, Deny, "releases"},
		{"delete the repo", "DELETE", "/repos/octo/app", "", Deny, "repository"},
		{"rename the repo", "PATCH", "/repos/octo/app", `{"name":"x"}`, Deny, "repository"},
		{"transfer", "POST", "/repos/octo/app/transfer", `{"new_owner":"x"}`, Deny, "settings"},
		{"rulesets", "POST", "/repos/octo/app/rulesets", `{}`, Deny, "settings"},
		{"branch protection", "DELETE", "/repos/octo/app/branches/main/protection", "", Deny, "settings"},
		{"collaborators", "PUT", "/repos/octo/app/collaborators/evil", `{}`, Deny, "settings"},
		{"webhooks", "POST", "/repos/octo/app/hooks", `{}`, Deny, "settings"},
		{"deploy keys", "POST", "/repos/octo/app/keys", `{}`, Deny, "settings"},
		{"Actions secrets", "PUT", "/repos/octo/app/actions/secrets/X", `{}`, Deny, "settings"},
		{"Actions permissions", "PUT", "/repos/octo/app/actions/permissions", `{}`, Deny, "settings"},
		{"delete an issue comment", "DELETE", "/repos/octo/app/issues/comments/5", "", Deny, "deleting"},
		{"delete a package", "DELETE", "/user/packages/container/x", "", Deny, ""},
		{"create a repo", "POST", "/user/repos", `{"name":"x"}`, Deny, ""},
		{"cancel a run (unlisted)", "POST", "/repos/octo/app/actions/runs/9/cancel", "", Deny, "not an allowed write"},
		{"write outside the registry", "POST", "/repos/someone/else/issues", `{"title":"t"}`, Deny, "registry"},
		{"read outside the registry", "GET", "/repos/someone/else", "", Deny, "registry"},
		{"repo without a default branch", "GET", "/repos/octo/broken", "", Deny, "default branch"},

		// Paths that could route differently at GitHub.
		{"dot-dot", "PUT", "/repos/octo/app/issues/../pulls/1/merge", `{}`, Deny, "malformed"},
		{"encoded dot-dot", "POST", "/repos/octo/app/pulls/%2e%2e/1/merge", `{}`, Deny, "malformed"},
		{"encoded slash", "PUT", "/repos/octo/app/pulls%2F1%2Fmerge", `{}`, Deny, "malformed"},
		{"double slash", "PUT", "/repos/octo//app/pulls/1/merge", `{}`, Deny, "malformed"},
		{"trailing slash", "POST", "/repos/octo/app/pulls/", `{}`, Deny, "malformed"},
		{"not a number", "PATCH", "/repos/octo/app/pulls/1a", `{"title":"x"}`, Deny, ""},
		{"too short", "POST", "/repos/octo", `{}`, Deny, "malformed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := policy().REST(t.Context(), REST{Method: tt.method, Path: tt.path, Body: []byte(tt.body)})
			check(t, d, tt.want, tt.reason)
		})
	}
}

func gql(t *testing.T, query string, vars map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestGraphQL covers every GraphQL path to the capability table's rows,
// including attempts to hide a mutation.
func TestGraphQL(t *testing.T) {
	tests := []struct {
		name      string
		query     string
		vars      map[string]any
		want      Verdict
		reason    string
		mutations []string
	}{
		// Reads.
		{"query", `{ viewer { login } }`, nil, Allow, "", nil},
		{"named query", `query Q($o: String!) { repository(owner: $o, name: "app") { id } }`, map[string]any{"o": "octo"}, Allow, "", nil},

		// Allowed mutations.
		{"gh pr create", `mutation PullRequestCreate($input: CreatePullRequestInput!) { createPullRequest(input: $input) { pullRequest { url } } }`,
			map[string]any{"input": map[string]any{"repositoryId": "R_app", "baseRefName": "main", "headRefName": "agent/x", "title": "t"}}, Allow, "", []string{"createPullRequest"}},
		{"comment", `mutation { addComment(input: {subjectId: "PR_human", body: "hi"}) { clientMutationId } }`, nil, Allow, "", []string{"addComment"}},
		{"create issue", `mutation { createIssue(input: {repositoryId: "R_app", title: "t"}) { issue { url } } }`, nil, Allow, "", nil},
		{"edit own PR", `mutation($i: UpdatePullRequestInput!) { updatePullRequest(input: $i) { clientMutationId } }`,
			map[string]any{"i": map[string]any{"pullRequestId": "PR_bot", "title": "x"}}, Allow, "", nil},
		{"ready own PR", `mutation { markPullRequestReadyForReview(input: {pullRequestId: "PR_bot"}) { clientMutationId } }`, nil, Allow, "", nil},
		{"close own PR", `mutation { closePullRequest(input: {pullRequestId: "PR_bot"}) { clientMutationId } }`, nil, Allow, "", nil},
		{"review COMMENT", `mutation { addPullRequestReview(input: {pullRequestId: "PR_human", event: COMMENT, body: "x"}) { clientMutationId } }`, nil, Allow, "", nil},
		{"review thread", `mutation { addPullRequestReviewThread(input: {pullRequestReviewId: "PRR_review", body: "x", path: "a", line: 1}) { clientMutationId } }`, nil, Allow, "", nil},
		{"release labels on own PR", `mutation { addLabelsToLabelable(input: {labelableId: "PR_bot", labelIds: ["L_minor", "L_skip"]}) { clientMutationId } }`, nil, Allow, "", nil},
		{"release label on own PR edit", `mutation { updatePullRequest(input: {pullRequestId: "PR_bot", labelIds: ["L_minor"]}) { clientMutationId } }`, nil, Allow, "", nil},

		// Needs approval.
		{"close someone else's PR", `mutation { closePullRequest(input: {pullRequestId: "PR_human"}) { clientMutationId } }`, nil, Approve, "jcwearn", nil},
		{"close someone else's issue", `mutation { closeIssue(input: {issueId: "I_human"}) { clientMutationId } }`, nil, Approve, "", nil},
		{"close via updateIssue", `mutation { updateIssue(input: {id: "I_human", state: CLOSED}) { clientMutationId } }`, nil, Approve, "", nil},
		{"add labels", `mutation { addLabelsToLabelable(input: {labelableId: "PR_bot", labelIds: ["L1"]}) { clientMutationId } }`, nil, Approve, "labels", nil},
		{"remove labels", `mutation { removeLabelsFromLabelable(input: {labelableId: "PR_bot", labelIds: ["L1"]}) { clientMutationId } }`, nil, Approve, "labels", nil},
		{"release:major", `mutation { addLabelsToLabelable(input: {labelableId: "PR_bot", labelIds: ["L_major"]}) { clientMutationId } }`, nil, Allow, "", nil},
		{"another label", `mutation { addLabelsToLabelable(input: {labelableId: "PR_bot", labelIds: ["L_bug"]}) { clientMutationId } }`, nil, Approve, "labels", nil},
		{"remove a release label", `mutation { removeLabelsFromLabelable(input: {labelableId: "PR_bot", labelIds: ["L_minor"]}) { clientMutationId } }`, nil, Approve, "labels", nil},
		{"release label on someone else's PR", `mutation { addLabelsToLabelable(input: {labelableId: "PR_human", labelIds: ["L_minor"]}) { clientMutationId } }`, nil, Approve, "labels", nil},
		{"release label from another repo", `mutation { addLabelsToLabelable(input: {labelableId: "PR_bot", labelIds: ["L_elsewhere"]}) { clientMutationId } }`, nil, Approve, "labels", nil},
		{"labels on own PR edit", `mutation { updatePullRequest(input: {pullRequestId: "PR_bot", labelIds: ["L1"]}) { clientMutationId } }`, nil, Approve, "labels", nil},
		{"issue with labels", `mutation { createIssue(input: {repositoryId: "R_app", title: "t", labelIds: ["L1"]}) { clientMutationId } }`, nil, Approve, "labels", nil},

		// Always denied.
		{"gh pr merge", `mutation PullRequestMerge($input: MergePullRequestInput!) { mergePullRequest(input: $input) { clientMutationId } }`,
			map[string]any{"input": map[string]any{"pullRequestId": "PR_bot"}}, Deny, "merging", []string{"mergePullRequest"}},
		{"auto-merge", `mutation { enablePullRequestAutoMerge(input: {pullRequestId: "PR_bot"}) { clientMutationId } }`, nil, Deny, "merging", nil},
		{"merge queue", `mutation { enqueuePullRequest(input: {pullRequestId: "PR_bot"}) { clientMutationId } }`, nil, Deny, "merging", nil},
		{"approve review", `mutation { addPullRequestReview(input: {pullRequestId: "PR_human", event: APPROVE}) { clientMutationId } }`, nil, Deny, "approving", nil},
		{"approve via variable", `mutation($e: PullRequestReviewEvent!) { submitPullRequestReview(input: {pullRequestReviewId: "PRR_review", event: $e}) { clientMutationId } }`,
			map[string]any{"e": "APPROVE"}, Deny, "approving", nil},
		{"delete a branch", `mutation { deleteRef(input: {refId: "x"}) { clientMutationId } }`, nil, Deny, "deleting", nil},
		{"delete an issue", `mutation { deleteIssue(input: {issueId: "I_human"}) { clientMutationId } }`, nil, Deny, "deleting", nil},
		{"create a ref", `mutation { createRef(input: {repositoryId: "R_app", name: "refs/heads/main", oid: "x"}) { clientMutationId } }`, nil, Deny, "allowlist", nil},
		{"update branch protection", `mutation { updateBranchProtectionRule(input: {branchProtectionRuleId: "x"}) { clientMutationId } }`, nil, Deny, "allowlist", nil},
		{"edit someone else's PR", `mutation { updatePullRequest(input: {pullRequestId: "PR_human", title: "x"}) { clientMutationId } }`, nil, Deny, "jcwearn", nil},
		{"ready someone else's PR", `mutation { markPullRequestReadyForReview(input: {pullRequestId: "PR_human"}) { clientMutationId } }`, nil, Deny, "", nil},
		{"outside the registry", `mutation { createPullRequest(input: {repositoryId: "R_other", baseRefName: "main", headRefName: "x", title: "t"}) { clientMutationId } }`, nil, Deny, "registry", nil},
		{"comment outside the registry", `mutation { addComment(input: {subjectId: "PR_other", body: "x"}) { clientMutationId } }`, nil, Deny, "registry", nil},
		{"node in no repo", `mutation { addComment(input: {subjectId: "U_user", body: "x"}) { clientMutationId } }`, nil, Deny, "no repository", nil},
		{"unknown node", `mutation { addComment(input: {subjectId: "nope", body: "x"}) { clientMutationId } }`, nil, Deny, "could not look up", nil},
		{"missing variable", `mutation($i: AddCommentInput!) { addComment(input: $i) { clientMutationId } }`, nil, Deny, "input", nil},
		{"default value only", `mutation($id: ID = "PR_human") { closePullRequest(input: {pullRequestId: $id}) { clientMutationId } }`, nil, Deny, "pullRequestId", nil},
		{"no input", `mutation { addComment { clientMutationId } }`, nil, Deny, "no input", nil},
		{"subscription", `subscription { x }`, nil, Deny, "subscription", nil},

		// Hiding a mutation.
		{"alias", `mutation { innocent: mergePullRequest(input: {pullRequestId: "PR_bot"}) { clientMutationId } }`, nil, Deny, "merging", []string{"mergePullRequest"}},
		{"fragment", `mutation { ...M } fragment M on Mutation { mergePullRequest(input: {pullRequestId: "PR_bot"}) { clientMutationId } }`, nil, Deny, "merging", nil},
		{"nested fragment", `mutation { ...A } fragment A on Mutation { ...B } fragment B on Mutation { mergePullRequest(input: {pullRequestId: "PR_bot"}) { clientMutationId } }`, nil, Deny, "merging", nil},
		{"inline fragment", `mutation { ... on Mutation { mergePullRequest(input: {pullRequestId: "PR_bot"}) { clientMutationId } } }`, nil, Deny, "merging", nil},
		{"behind an allowed one", `mutation { addComment(input: {subjectId: "PR_bot", body: "x"}) { clientMutationId } m: mergePullRequest(input: {pullRequestId: "PR_bot"}) { clientMutationId } }`,
			nil, Deny, "merging", []string{"addComment", "mergePullRequest"}},
		{"second operation", `query A { viewer { login } } mutation B { mergePullRequest(input: {pullRequestId: "PR_bot"}) { clientMutationId } }`, nil, Deny, "merging", nil},
		{"skipped", `mutation { mergePullRequest(input: {pullRequestId: "PR_bot"}) @skip(if: true) { clientMutationId } }`, nil, Deny, "merging", nil},
		{"comment trick", "mutation { # addComment\n mergePullRequest(input: {pullRequestId: \"PR_bot\"}) { clientMutationId } }", nil, Deny, "merging", nil},
		{"undefined fragment", `mutation { ...M }`, nil, Deny, "not defined", nil},
		{"cyclic fragment", `mutation { ...A } fragment A on Mutation { ...A }`, nil, Deny, "itself", nil},
		{"does not parse", `mutation { mergePullRequest(`, nil, Deny, "parse", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, names := policy().GraphQL(t.Context(), gql(t, tt.query, tt.vars))
			check(t, d, tt.want, tt.reason)
			if tt.mutations != nil && !slices.Equal(names, tt.mutations) {
				t.Errorf("mutations = %v, want %v", names, tt.mutations)
			}
		})
	}

	for name, body := range map[string]string{"empty": ``, "not JSON": `x`, "no query": `{"variables":{}}`, "batched": `[{"query":"{viewer{login}}"}]`} {
		if d, _ := policy().GraphQL(t.Context(), []byte(body)); d.Verdict != Deny {
			t.Errorf("%s body: %s", name, d.Verdict)
		}
	}
}

const (
	zero = "0000000000000000000000000000000000000000"
	a    = "1111111111111111111111111111111111111111"
	b    = "2222222222222222222222222222222222222222"
)

// TestPush covers every git row of the capability table, for thread 7.
func TestPush(t *testing.T) {
	tests := []struct {
		name       string
		repo       string
		u          RefUpdate
		want       Verdict
		reason     string
		wantCreate bool
	}{
		{"create an agent branch", "octo/app", RefUpdate{zero, a, "refs/heads/agent/new"}, Allow, "", true},
		{"push to own branch", "octo/app", RefUpdate{a, b, "refs/heads/agent/mine"}, Allow, "", false},
		{"force-push own branch", "octo/app", RefUpdate{b, a, "refs/heads/agent/mine"}, Allow, "", false},
		{"recreate own deleted branch", "octo/app", RefUpdate{zero, a, "refs/heads/agent/mine"}, Allow, "", true},

		{"push to another thread's branch", "octo/app", RefUpdate{a, b, "refs/heads/agent/theirs"}, Approve, "thread 8", false},
		{"recreate another thread's branch", "octo/app", RefUpdate{zero, a, "refs/heads/agent/theirs"}, Approve, "thread 8", false},
		{"push to a renovate branch", "octo/app", RefUpdate{a, b, "refs/heads/renovate/foo"}, Approve, "not created by this thread", false},
		{"push to an agent branch made outside the hub", "octo/app", RefUpdate{a, b, "refs/heads/agent/manual"}, Approve, "", false},
		{"own branch name in another repo", "octo/infra", RefUpdate{a, b, "refs/heads/agent/mine"}, Approve, "", false},

		{"force-push to main", "octo/app", RefUpdate{b, a, "refs/heads/main"}, Deny, "default branch", false},
		{"push to main", "octo/app", RefUpdate{a, b, "refs/heads/main"}, Deny, "default branch", false},
		{"push to another default", "octo/infra", RefUpdate{a, b, "refs/heads/trunk"}, Deny, "default branch", false},
		{"git push --delete", "octo/app", RefUpdate{a, zero, "refs/heads/agent/mine"}, Deny, "deleting", false},
		{"delete main", "octo/app", RefUpdate{a, zero, "refs/heads/main"}, Deny, "deleting", false},
		{"delete, sha256 zeros", "octo/app", RefUpdate{a, zero + zero[:24], "refs/heads/agent/mine"}, Deny, "deleting", false},
		{"push a tag", "octo/app", RefUpdate{zero, a, "refs/tags/v1.0.0"}, Deny, "tags", false},
		{"move a tag", "octo/app", RefUpdate{a, b, "refs/tags/v1.0.0"}, Deny, "tags", false},
		{"other ref namespace", "octo/app", RefUpdate{zero, a, "refs/pull/1/head"}, Deny, "only branches", false},
		{"create outside agent/", "octo/app", RefUpdate{zero, a, "refs/heads/feature"}, Deny, "agent/", false},
		{"dot-dot ref", "octo/app", RefUpdate{zero, a, "refs/heads/agent/../main"}, Deny, "valid", false},
		{"lock ref", "octo/app", RefUpdate{zero, a, "refs/heads/agent/x.lock"}, Deny, "valid", false},
		{"no refs/ prefix", "octo/app", RefUpdate{zero, a, "main"}, Deny, "valid", false},
		{"lookup fails", "octo/app", RefUpdate{a, b, "refs/heads/agent/broken-lookup"}, Deny, "could not check", false},
		{"repo outside the registry", "someone/else", RefUpdate{zero, a, "refs/heads/agent/x"}, Deny, "registry", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := policy().Push(t.Context(), 7, tt.repo, []RefUpdate{tt.u})
			if len(got) != 1 {
				t.Fatalf("%d decisions", len(got))
			}
			check(t, got[0].Decision, tt.want, tt.reason)
			if got[0].Create != tt.wantCreate {
				t.Errorf("Create = %v", got[0].Create)
			}
			if got[0].Update != tt.u {
				t.Errorf("Update = %+v", got[0].Update)
			}
		})
	}

	// Each ref of a multi-ref push gets its own verdict.
	got := policy().Push(t.Context(), 7, "octo/app", []RefUpdate{
		{zero, a, "refs/heads/agent/new"},
		{a, b, "refs/heads/main"},
	})
	if got[0].Verdict != Allow || got[1].Verdict != Deny {
		t.Errorf("mixed push: %s, %s", got[0].Verdict, got[1].Verdict)
	}
}

func TestFetch(t *testing.T) {
	check(t, policy().Fetch("octo/app"), Allow, "")
	check(t, policy().Fetch("someone/else"), Deny, "registry")
}

func TestWorse(t *testing.T) {
	d := worse(allow("a", "octo/app"), approve("b", "octo/infra"))
	if d.Verdict != Approve || d.Reason != "b" || !slices.Equal(d.Repos, []string{"octo/infra", "octo/app"}) {
		t.Errorf("worse = %+v", d)
	}
	if d := worse(deny("x"), allow("y")); d.Verdict != Deny || d.Reason != "x" {
		t.Errorf("worse = %+v", d)
	}
}

// TestApproveAsks: every Approve decision names exactly what an approval card
// must grant for it, so the proxy can match the card's grant.
func TestApproveAsks(t *testing.T) {
	ctx := t.Context()
	p := policy()
	key := func(action, target string) []store.GrantKey {
		return []store.GrantKey{{Action: action, Repo: "octo/app", Target: target}}
	}
	rest := func(method, path, body string) Decision {
		return p.REST(ctx, REST{Method: method, Path: path, Body: []byte(body)})
	}
	graphql := func(q string, vars map[string]any) Decision {
		d, _ := p.GraphQL(ctx, gql(t, q, vars))
		return d
	}
	tests := []struct {
		name string
		d    Decision
		want []store.GrantKey
	}{
		{"REST labels", rest("POST", "/repos/Octo/App/issues/2/labels", `{"labels":["x"]}`), key(store.ActionLabel, "2")},
		{"REST label removed", rest("DELETE", "/repos/octo/app/issues/2/labels/x", ""), key(store.ActionLabel, "2")},
		{"PATCH with labels", rest("PATCH", "/repos/octo/app/issues/2", `{"labels":["x"]}`), key(store.ActionLabel, "2")},
		{"close someone else's", rest("PATCH", "/repos/octo/app/pulls/2", `{"state":"closed"}`), key(store.ActionClose, "2")},
		{"new issue with labels", rest("POST", "/repos/octo/app/issues", `{"title":"t","labels":["x"]}`), key(store.ActionLabel, "")},
		{"dispatch", rest("POST", "/repos/octo/app/actions/workflows/deploy.yml/dispatches", `{"ref":"main"}`), key(store.ActionWorkflow, "")},
		{"GraphQL labels", graphql(`mutation($id: ID!) { addLabelsToLabelable(input: {labelableId: $id, labelIds: ["L"]}) { clientMutationId } }`,
			map[string]any{"id": "PR_human"}), key(store.ActionLabel, "2")},
		{"GraphQL close", graphql(`mutation($id: ID!) { closeIssue(input: {issueId: $id}) { clientMutationId } }`,
			map[string]any{"id": "I_human"}), key(store.ActionClose, "5")},
		{"GraphQL new issue with labels", graphql(`mutation($id: ID!) { createIssue(input: {repositoryId: $id, title: "t", labelIds: ["L"]}) { clientMutationId } }`,
			map[string]any{"id": "R_app"}), key(store.ActionLabel, "")},
		{"two mutations, two asks", graphql(`mutation($a: ID!, $b: ID!) {
			x: closePullRequest(input: {pullRequestId: $a}) { clientMutationId }
			y: closeIssue(input: {issueId: $b}) { clientMutationId } }`, map[string]any{"a": "PR_human", "b": "I_human"}),
			append(key(store.ActionClose, "2"), key(store.ActionClose, "5")...)},
	}
	for _, tt := range tests {
		if tt.d.Verdict != Approve || !slices.Equal(tt.d.Asks, tt.want) {
			t.Errorf("%s: %s %+v, want approve %+v", tt.name, tt.d.Verdict, tt.d.Asks, tt.want)
		}
	}
	// An approval does not lift a denial in the same request.
	d := graphql(`mutation($a: ID!, $b: ID!) {
		x: closePullRequest(input: {pullRequestId: $a}) { clientMutationId }
		y: mergePullRequest(input: {pullRequestId: $b}) { clientMutationId } }`, map[string]any{"a": "PR_human", "b": "PR_bot"})
	if d.Verdict != Deny {
		t.Errorf("close + merge = %s", d.Verdict)
	}
	pushes := p.Push(ctx, 7, "Octo/App", []RefUpdate{{Old: "a", New: "b", Ref: "refs/heads/renovate/x"}})
	if want := key(store.ActionPush, "refs/heads/renovate/x"); pushes[0].Verdict != Approve || !slices.Equal(pushes[0].Asks, want) {
		t.Errorf("push asks %+v, want %+v", pushes[0].Asks, want)
	}
}
