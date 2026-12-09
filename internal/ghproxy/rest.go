package ghproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/jcwearn/agent-hub/internal/store"
)

// REST is one call to the REST API, with the path as the client sent it to
// api.github.com (for example /repos/owner/name/pulls/1).
type REST struct {
	Method string
	Path   string
	Body   []byte
}

// restRule is one write the policy knows about, matched against the path
// after /repos/{owner}/{name}/. In a pattern, {n} matches an issue or PR
// number and {id} any single segment.
type restRule struct {
	method  string
	pattern string
	decide  func(ctx context.Context, p *Policy, c restCall) Decision
}

// restCall is a matched request.
type restCall struct {
	repo string
	n    int // the {n} segment, if the pattern has one
	body []byte
}

// restRules are the writes agents may make, or may ask for. Any write not
// listed is refused.
var restRules = []restRule{
	{http.MethodPut, "pulls/{n}/merge", fixed(Deny, "merging PRs is never allowed")},
	{http.MethodPut, "pulls/{n}/update-branch", fixed(Deny, "updating a PR branch from its base is not allowed; push to the branch instead")},
	{http.MethodPost, "pulls", fixed(Allow, "open a PR")},
	{http.MethodPatch, "pulls/{n}", editIssue},
	{http.MethodPost, "pulls/{n}/reviews", review},
	{http.MethodPost, "pulls/{n}/reviews/{id}/events", review},
	{http.MethodPost, "pulls/{n}/comments", fixed(Allow, "comment on a PR")},
	{http.MethodPost, "pulls/{n}/comments/{id}/replies", fixed(Allow, "reply to a review comment")},
	{http.MethodPost, "issues", createIssue},
	{http.MethodPatch, "issues/{n}", editIssue},
	{http.MethodPost, "issues/{n}/comments", fixed(Allow, "comment on an issue or PR")},
	{http.MethodPost, "issues/{n}/labels", addLabels},
	{http.MethodPut, "issues/{n}/labels", labels},
	{http.MethodDelete, "issues/{n}/labels", labels},
	{http.MethodDelete, "issues/{n}/labels/{id}", labels},
	{http.MethodPost, "actions/runs/{id}/rerun", fixed(Allow, "re-run a workflow")},
	{http.MethodPost, "actions/runs/{id}/rerun-failed-jobs", fixed(Allow, "re-run failed jobs")},
	{http.MethodPost, "actions/jobs/{id}/rerun", fixed(Allow, "re-run a job")},
	{http.MethodPost, "actions/workflows/{id}/dispatches", dispatch},
}

// freeLabels may go on the agents' own PRs and issues without approval: the
// release labels every PR needs. They take effect only when the user merges,
// and the label is on the PR for review. Other labels and any removal still
// need approval.
var freeLabels = map[string]bool{"release:skip": true, "release:patch": true, "release:minor": true, "release:major": true}

// addLabels allows adding only release labels, by name, to the agent's own
// PR or issue.
func addLabels(ctx context.Context, p *Policy, c restCall) Decision {
	var body struct {
		Labels []string `json:"labels"`
	}
	if json.Unmarshal(c.body, &body) != nil || len(body.Labels) == 0 {
		return labels(ctx, p, c)
	}
	for _, l := range body.Labels {
		if !freeLabels[l] {
			return labels(ctx, p, c)
		}
	}
	author, err := p.Facts.Author(ctx, c.repo, c.n)
	if err != nil || !p.isBot(author) {
		return labels(ctx, p, c)
	}
	return allow("add a release label to the agent's own PR or issue", c.repo)
}

func labels(_ context.Context, _ *Policy, c restCall) Decision {
	return approve("labels can drive release workflows", c.repo).asking(store.ActionLabel, c.repo, number(c.n))
}

func dispatch(_ context.Context, _ *Policy, c restCall) Decision {
	return approve("workflow_dispatch can deploy", c.repo).asking(store.ActionWorkflow, c.repo, "")
}

func fixed(v Verdict, reason string) func(context.Context, *Policy, restCall) Decision {
	return func(_ context.Context, _ *Policy, c restCall) Decision {
		return Decision{Verdict: v, Reason: reason, Repos: []string{c.repo}}
	}
}

// REST decides a REST API call.
func (p *Policy) REST(ctx context.Context, r REST) Decision {
	path, _, _ := strings.Cut(r.Path, "?")
	segs := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for _, s := range segs {
		// GitHub decodes segments, so check what it will see: no empty,
		// dot or slash-bearing segment may smuggle a different route past
		// the rules below.
		dec, err := url.PathUnescape(s)
		if err != nil || dec == "" || dec == "." || dec == ".." || strings.ContainsAny(dec, `/\`) {
			return deny(fmt.Sprintf("malformed path %q", path))
		}
	}
	read := r.Method == http.MethodGet || r.Method == http.MethodHead

	if segs[0] != "repos" {
		if read {
			return allow("read")
		}
		return deny(fmt.Sprintf("%s %s is not an allowed write", r.Method, path))
	}
	if len(segs) < 3 {
		return deny(fmt.Sprintf("malformed path %q", path))
	}
	repo := segs[1] + "/" + segs[2]
	if _, d, ok := p.repo(repo); !ok {
		return d
	}
	if read {
		return allow("read", repo)
	}

	rest := segs[3:]
	for _, rule := range restRules {
		if rule.method != r.Method {
			continue
		}
		if n, ok := match(rule.pattern, rest); ok {
			return rule.decide(ctx, p, restCall{repo: repo, n: n, body: r.Body})
		}
	}
	return deny(restRefusal(r.Method, rest), repo)
}

// restRefusal names why a write that matched no rule is refused, for the
// writes the capability table calls out.
func restRefusal(method string, rest []string) string {
	what := method + " " + strings.Join(rest, "/")
	switch {
	case len(rest) == 0:
		return "changing or deleting a repository is never allowed"
	case rest[0] == "git" || rest[0] == "tags" || rest[0] == "releases":
		return "refs, tags and releases change only through git push to the agent's own branches"
	case rest[0] == "rulesets" || rest[0] == "branches" || rest[0] == "collaborators" || rest[0] == "hooks" ||
		rest[0] == "keys" || rest[0] == "transfer" || rest[0] == "environments" ||
		len(rest) > 1 && rest[0] == "actions" && (rest[1] == "secrets" || rest[1] == "variables" || rest[1] == "permissions"):
		return "repository settings are never changed by agents"
	case method == http.MethodDelete:
		return "deleting is never allowed (" + what + ")"
	}
	return what + " is not an allowed write"
}

// match matches path segments against a pattern, returning the {n} number.
func match(pattern string, segs []string) (int, bool) {
	parts := strings.Split(pattern, "/")
	if len(parts) != len(segs) {
		return 0, false
	}
	n := 0
	for i, part := range parts {
		switch part {
		case "{n}":
			v, err := strconv.Atoi(segs[i])
			if err != nil || v <= 0 {
				return 0, false
			}
			n = v
		case "{id}":
		default:
			if part != segs[i] {
				return 0, false
			}
		}
	}
	return n, true
}

// jsonObject decodes a request body that must be a JSON object.
func jsonObject(body []byte) (map[string]any, error) {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil || m == nil {
		return nil, fmt.Errorf("the body is not a JSON object")
	}
	return m, nil
}

// editIssue decides a PATCH to an issue or PR: the bot's own may be edited;
// someone else's may only be closed, with approval. Labels always need
// approval.
func editIssue(ctx context.Context, p *Policy, c restCall) Decision {
	body, err := jsonObject(c.body)
	if err != nil {
		return deny(err.Error(), c.repo)
	}
	if _, ok := body["labels"]; ok {
		return labels(ctx, p, c)
	}
	author, err := p.Facts.Author(ctx, c.repo, c.n)
	if err != nil {
		return deny(fmt.Sprintf("could not check who opened #%d: %v", c.n, err), c.repo)
	}
	if p.isBot(author) {
		return allow("edit the agent's own issue or PR", c.repo)
	}
	if closesOnly(body) {
		return approve(fmt.Sprintf("closing #%d, which %s opened", c.n, author), c.repo).asking(store.ActionClose, c.repo, number(c.n))
	}
	return deny(fmt.Sprintf("#%d was opened by %s; agents edit only their own", c.n, author), c.repo)
}

// closesOnly reports whether a PATCH does nothing but close.
func closesOnly(body map[string]any) bool {
	if body["state"] != "closed" {
		return false
	}
	for k := range body {
		if k != "state" && k != "state_reason" {
			return false
		}
	}
	return true
}

// review allows review comments and refuses approvals.
func review(_ context.Context, _ *Policy, c restCall) Decision {
	if len(c.body) == 0 {
		return allow("start a review", c.repo)
	}
	body, err := jsonObject(c.body)
	if err != nil {
		return deny(err.Error(), c.repo)
	}
	switch event := body["event"].(type) {
	case nil:
		return allow("start a review", c.repo)
	case string:
		if strings.EqualFold(event, "APPROVE") {
			return deny("approving PRs is never allowed", c.repo)
		}
		return allow("review comment", c.repo)
	default:
		return deny("a review event must be a string", c.repo)
	}
}

// createIssue allows new issues, but labels on them need approval.
func createIssue(_ context.Context, _ *Policy, c restCall) Decision {
	body, err := jsonObject(c.body)
	if err != nil {
		return deny(err.Error(), c.repo)
	}
	if ls, ok := body["labels"]; ok && ls != nil {
		if l, isList := ls.([]any); !isList || len(l) > 0 {
			return approve("labels can drive release workflows", c.repo).asking(store.ActionLabel, c.repo, "")
		}
	}
	return allow("open an issue", c.repo)
}
