package github

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func newClient(t *testing.T, extra http.HandlerFunc) (*Client, *harness) {
	t.Helper()
	h := newHarness(t)
	h.gh.extra = extra
	r := NewRegistry(h.app, h.reg)
	if err := r.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	return &Client{App: h.app, Tokens: NewTokens(h.app, h.reg), Registry: r}, h
}

func TestIssueAuthor(t *testing.T) {
	c, h := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/octo/Repo-1/issues/5":
			_, _ = w.Write([]byte(`{"user":{"login":"agent-hub[bot]"}}`))
		default:
			http.NotFound(w, r)
		}
	})
	got, err := c.IssueAuthor(t.Context(), "octo/Repo-1", 5)
	if err != nil || got != "agent-hub[bot]" {
		t.Errorf("IssueAuthor = %q, %v", got, err)
	}
	// Looked up with a read-only token for that repo alone.
	body := h.gh.lastRequest()
	if r := body["repositories"].([]any); len(r) != 1 || r[0] != "repo-1" {
		t.Errorf("token repos = %v", r)
	}
	if p := body["permissions"].(map[string]any); p["contents"] != "read" || p["issues"] != "read" {
		t.Errorf("token permissions = %v", p)
	}
	if _, err := c.IssueAuthor(t.Context(), "octo/Repo-1", 6); err == nil {
		t.Error("missing issue: no error")
	}
}

func TestNode(t *testing.T) {
	answers := map[string]string{
		"PR_bot":  `{"data":{"node":{"__typename":"PullRequest","number":4,"repository":{"nameWithOwner":"octo/Repo-0"},"author":{"__typename":"Bot","login":"agent-hub"}}}}`,
		"I_human": `{"data":{"node":{"__typename":"Issue","number":9,"repository":{"nameWithOwner":"octo/Repo-1"},"author":{"__typename":"User","login":"jcwearn"}}}}`,
		"R_repo":  `{"data":{"node":{"__typename":"Repository","nameWithOwner":"octo/Repo-2"}}}`,
		"U_user":  `{"data":{"node":{"__typename":"User"}}}`,
		"L_label": `{"data":{"node":{"__typename":"Label","name":"release:minor","repository":{"nameWithOwner":"octo/Repo-3"}}}}`,
		"missing": `{"data":{"node":null}}`,
		"bad":     `{"data":null,"errors":[{"message":"Could not resolve to a node"}]}`,
	}
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		if r.URL.Path != "/graphql" || json.NewDecoder(r.Body).Decode(&req) != nil || !strings.Contains(req.Query, "RepositoryNode") {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(answers[req.Variables["id"].(string)]))
	})
	for id, want := range map[string]NodeInfo{
		"PR_bot":  {Repo: "octo/Repo-0", Author: "agent-hub[bot]", Number: 4},
		"I_human": {Repo: "octo/Repo-1", Author: "jcwearn", Number: 9},
		"R_repo":  {Repo: "octo/Repo-2"},
		"U_user":  {},
		"L_label": {Repo: "octo/Repo-3", Name: "release:minor"},
	} {
		if got, err := c.Node(t.Context(), id); err != nil || got != want {
			t.Errorf("Node(%s) = %+v, %v; want %+v", id, got, err, want)
		}
	}
	for _, id := range []string{"missing", "bad"} {
		if _, err := c.Node(t.Context(), id); err == nil {
			t.Errorf("Node(%s): no error", id)
		}
	}
}

func TestRefSHA(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/repos/octo/Repo-0/git/ref/heads/agent/x":
			_, _ = w.Write([]byte(`{"ref":"refs/heads/agent/x","object":{"sha":"abc"}}`))
		case "/repos/octo/Repo-0/git/ref/heads/agent/a%23b":
			_, _ = w.Write([]byte(`{"ref":"refs/heads/agent/a#b","object":{"sha":"def"}}`))
		case "/repos/octo/Repo-0/git/ref/heads/agent/prefix":
			_, _ = w.Write([]byte(`{"ref":"refs/heads/agent/prefix-longer","object":{"sha":"zzz"}}`))
		default:
			http.NotFound(w, r)
		}
	})
	for ref, want := range map[string]string{
		"refs/heads/agent/x":      "abc",
		"refs/heads/agent/a#b":    "def",
		"refs/heads/agent/prefix": "",
		"refs/heads/agent/gone":   "",
	} {
		if got, err := c.RefSHA(t.Context(), "octo/Repo-0", ref); err != nil || got != want {
			t.Errorf("RefSHA(%s) = %q, %v; want %q", ref, got, err, want)
		}
	}
	if _, err := c.RefSHA(t.Context(), "octo/Repo-0", "heads/x"); err == nil {
		t.Error("short ref name: no error")
	}
}

func TestBranchPR(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/repos/octo/Repo-0/pulls" || q.Get("state") != "all" {
			http.NotFound(w, r)
			return
		}
		switch q.Get("head") {
		case "octo:agent/open":
			_, _ = w.Write([]byte(`[{"number":3,"state":"open","draft":true,"html_url":"https://github.com/octo/Repo-0/pull/3","merged_at":null}]`))
		case "octo:agent/a#b":
			_, _ = w.Write([]byte(`[{"number":4,"state":"closed","draft":false,"html_url":"u4","merged_at":"2026-12-01T00:00:00Z"}]`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	})
	pr, err := c.BranchPR(t.Context(), "octo/Repo-0", "agent/open")
	if err != nil || pr == nil || *pr != (PR{Number: 3, State: "open", Draft: true, URL: "https://github.com/octo/Repo-0/pull/3"}) {
		t.Errorf("open = %+v, %v", pr, err)
	}
	if pr, err := c.BranchPR(t.Context(), "octo/Repo-0", "agent/a#b"); err != nil || pr == nil || pr.State != "merged" {
		t.Errorf("merged = %+v, %v", pr, err)
	}
	if pr, err := c.BranchPR(t.Context(), "octo/Repo-0", "agent/none"); err != nil || pr != nil {
		t.Errorf("none = %+v, %v", pr, err)
	}
}
