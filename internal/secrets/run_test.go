package secrets

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jcwearn/agent-hub/internal/github"
)

type fakeSource struct {
	*fakeGetter
	refs map[string]string
}

func (s *fakeSource) RefSHA(_ context.Context, repo, ref string) (string, error) {
	if repo != "octo/cluster" {
		return "", errors.New("wrong repo")
	}
	return s.refs[ref], nil
}

func (s *fakeSource) Lookup(fullName string) (github.Repo, bool) {
	if !strings.EqualFold(fullName, "octo/cluster") {
		return github.Repo{}, false
	}
	return github.Repo{FullName: "octo/cluster", DefaultBranch: "main"}, true
}

type fakeOwners map[string]int64

func (o fakeOwners) AgentRefOwner(_ context.Context, repo, ref string) (threadID int64, ok bool, err error) {
	if repo != "octo/cluster" {
		return 0, false, errors.New("wrong repo")
	}
	threadID, ok = o[ref]
	return threadID, ok, nil
}

func newChecker() *Checker {
	g := &fakeGetter{
		files: map[string]string{
			"head1:" + esPath:                    demoES,
			"head1:apps/demo/kustomization.yaml": demoKust,
		},
		changed: []github.Changed{{Path: esPath, Status: "added"}},
	}
	return &Checker{
		Source: &fakeSource{fakeGetter: g, refs: map[string]string{
			"refs/heads/main":         "main1",
			"refs/heads/agent/demo":   "head1",
			"refs/heads/agent/gone":   "",
			"refs/heads/agent/theirs": "head1",
		}},
		Owners: fakeOwners{"refs/heads/agent/demo": 7, "refs/heads/agent/gone": 7, "refs/heads/agent/theirs": 8},
		Repo:   "octo/cluster",
	}
}

func TestCheckerAccepts(t *testing.T) {
	res, err := newChecker().Check(t.Context(), 7, "Octo/Cluster", "agent/demo", Request{Path: esPath, Keys: []string{"demo.demo-app.TOKEN"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Repo != "octo/cluster" || res.Commit != "head1" || res.MainCommit != "main1" || res.MergeBase != "base1" || len(res.Digest) != 64 {
		t.Errorf("result = %+v", res)
	}
	if res.Approval() {
		t.Errorf("keys = %+v", res.Keys)
	}
}

func TestCheckerRefuses(t *testing.T) {
	req := Request{Path: esPath, Keys: []string{"demo.demo-app.TOKEN"}}
	for name, tc := range map[string]struct {
		thread       int64
		repo, branch string
		want         string
	}{
		"another repo":          {7, "octo/other", "agent/demo", "only for ExternalSecrets in octo/cluster"},
		"no branch":             {7, "octo/cluster", "", "give the branch"},
		"long branch":           {7, "octo/cluster", "agent/" + strings.Repeat("x", maxBranch), "give the branch"},
		"full ref":              {7, "octo/cluster", "refs/heads/agent/demo", "without refs/"},
		"default branch":        {7, "octo/cluster", "main", "not on main"},
		"another thread's":      {7, "octo/cluster", "agent/theirs", "not a branch this thread created"},
		"a branch nobody owns":  {7, "octo/cluster", "renovate/x", "not a branch this thread created"},
		"own branch, not there": {7, "octo/cluster", "agent/gone", "push it first"},
		"owner, other thread":   {8, "octo/cluster", "agent/demo", "not a branch this thread created"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := newChecker().Check(t.Context(), tc.thread, tc.repo, tc.branch, req)
			var r *Refusal
			if !errors.As(err, &r) || !strings.Contains(r.Reason, tc.want) {
				t.Errorf("err = %v; want a refusal mentioning %q", err, tc.want)
			}
		})
	}
}

func TestCheckerNotInstalled(t *testing.T) {
	c := newChecker()
	c.Repo = "octo/missing"
	_, err := c.Check(t.Context(), 7, "octo/missing", "agent/demo", Request{Path: esPath})
	var r *Refusal
	if !errors.As(err, &r) || !strings.Contains(r.Reason, "not installed") {
		t.Errorf("err = %v", err)
	}
}
