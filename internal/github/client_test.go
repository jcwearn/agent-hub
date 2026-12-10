package github

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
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

func TestMergedPR(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/repos/octo/Repo-0/pulls" || q.Get("state") != "closed" || q.Get("base") != "main" || q.Get("per_page") != "30" {
			http.NotFound(w, r)
			return
		}
		switch q.Get("head") {
		case "octo:agent/demo":
			// Newest first: a closed, unmerged follow-up; a PR GitHub calls
			// merged into another base; the real merge; an older merge.
			_, _ = w.Write([]byte(`[
				{"number":9,"merged_at":null,"base":{"ref":"main"}},
				{"number":8,"merged_at":"2026-12-09T00:00:00Z","merge_commit_sha":"x","base":{"ref":"agent/decoy"}},
				{"number":7,"merged_at":"2026-12-05T00:00:00Z","merge_commit_sha":"m7","base":{"ref":"main"}},
				{"number":2,"merged_at":"2026-11-01T00:00:00Z","merge_commit_sha":"m2","base":{"ref":"main"}}]`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	})
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	m, err := c.MergedPR(t.Context(), "octo/Repo-0", "agent/demo", "main", since)
	if err != nil || m == nil || m.Number != 7 || m.MergeCommit != "m7" || !m.MergedAt.Equal(time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("merged = %+v, %v", m, err)
	}
	if m, err := c.MergedPR(t.Context(), "octo/Repo-0", "agent/demo", "main", since.AddDate(0, 1, 0)); err != nil || m != nil {
		t.Errorf("merged before since = %+v, %v", m, err)
	}
	if m, err := c.MergedPR(t.Context(), "octo/Repo-0", "agent/none", "main", since); err != nil || m != nil {
		t.Errorf("none = %+v, %v", m, err)
	}
}

func TestFile(t *testing.T) {
	content := func(typ, path, enc string, size int, body string) string {
		b, _ := json.Marshal(map[string]any{"type": typ, "path": path, "encoding": enc, "size": size, "content": body})
		return string(b)
	}
	c, h := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ref") != "abc123" {
			http.NotFound(w, r)
			return
		}
		switch r.URL.EscapedPath() {
		case "/repos/octo/Repo-0/contents/apps/demo/externalsecret.yaml":
			// The API wraps base64 at 60 columns.
			_, _ = w.Write([]byte(content("file", "apps/demo/externalsecret.yaml", "base64", 11, "a2luZDog\nRm9vCg==\n")))
		case "/repos/octo/Repo-0/contents/apps/a%23b/x.yaml":
			_, _ = w.Write([]byte(content("file", "apps/a#b/x.yaml", "base64", 2, "aGk=")))
		case "/repos/octo/Repo-0/contents/apps/demo":
			_, _ = w.Write([]byte(`[{"type":"file","path":"apps/demo/x.yaml"}]`))
		case "/repos/octo/Repo-0/contents/apps/demo/link.yaml":
			_, _ = w.Write([]byte(content("file", "apps/other/externalsecret.yaml", "base64", 2, "aGk=")))
		case "/repos/octo/Repo-0/contents/apps/demo/sub":
			_, _ = w.Write([]byte(content("submodule", "apps/demo/sub", "", 0, "")))
		case "/repos/octo/Repo-0/contents/apps/demo/big.yaml":
			_, _ = w.Write([]byte(content("file", "apps/demo/big.yaml", "none", 2<<20, "")))
		case "/repos/octo/Repo-0/contents/apps/demo/huge.yaml":
			_, _ = w.Write([]byte(content("file", "apps/demo/huge.yaml", "base64", maxFileSize+1, "aGk=")))
		case "/repos/octo/Repo-0/contents/apps/demo/bad.yaml":
			_, _ = w.Write([]byte(content("file", "apps/demo/bad.yaml", "base64", 2, "!!!")))
		case "/repos/octo/Repo-0/contents/apps/demo/forbidden.yaml":
			http.Error(w, "nope", http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	})
	got, err := c.File(t.Context(), "octo/Repo-0", "abc123", "apps/demo/externalsecret.yaml")
	if err != nil || string(got) != "kind: Foo\n" {
		t.Errorf("File = %q, %v", got, err)
	}
	// Read with a read-only token for that repo alone.
	body := h.gh.lastRequest()
	if r := body["repositories"].([]any); len(r) != 1 || r[0] != "repo-0" {
		t.Errorf("token repos = %v", r)
	}
	if p := body["permissions"].(map[string]any); p["contents"] != "read" {
		t.Errorf("token permissions = %v", p)
	}
	if got, err := c.File(t.Context(), "octo/Repo-0", "abc123", "apps/a#b/x.yaml"); err != nil || string(got) != "hi" {
		t.Errorf("escaped path = %q, %v", got, err)
	}
	if _, err := c.File(t.Context(), "octo/Repo-0", "abc123", "apps/demo/gone.yaml"); !errors.Is(err, ErrNoFile) {
		t.Errorf("missing file = %v; want ErrNoFile", err)
	}
	// Another ref is another tree: not found there.
	if _, err := c.File(t.Context(), "octo/Repo-0", "def456", "apps/demo/externalsecret.yaml"); !errors.Is(err, ErrNoFile) {
		t.Errorf("other ref = %v; want ErrNoFile", err)
	}
	for _, p := range []string{"apps/demo", "apps/demo/link.yaml", "apps/demo/sub", "apps/demo/big.yaml", "apps/demo/huge.yaml", "apps/demo/bad.yaml", "apps/demo/forbidden.yaml"} {
		if _, err := c.File(t.Context(), "octo/Repo-0", "abc123", p); err == nil || errors.Is(err, ErrNoFile) {
			t.Errorf("File(%s) = %v; want an error other than ErrNoFile", p, err)
		}
	}
}

func TestChangedFiles(t *testing.T) {
	many := make([]map[string]string, maxCompareFiles)
	for i := range many {
		many[i] = map[string]string{"filename": "f" + strconv.Itoa(i), "status": "added"}
	}
	manyJSON, _ := json.Marshal(map[string]any{"merge_base_commit": map[string]string{"sha": "base"}, "files": many})
	c, h := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/repos/octo/Repo-0/compare/main...abc123":
			_, _ = w.Write([]byte(`{"merge_base_commit":{"sha":"base1"},"files":[
				{"filename":"apps/demo/externalsecret.yaml","status":"added"},
				{"filename":"apps/demo/new.yaml","previous_filename":"apps/other/old.yaml","status":"renamed"}]}`))
		case "/repos/octo/Repo-0/compare/release/v1...abc123":
			_, _ = w.Write([]byte(`{"merge_base_commit":{"sha":"base2"},"files":[]}`))
		case "/repos/octo/Repo-0/compare/main...many":
			_, _ = w.Write(manyJSON)
		case "/repos/octo/Repo-0/compare/main...nobase":
			_, _ = w.Write([]byte(`{"files":[]}`))
		default:
			http.NotFound(w, r)
		}
	})
	base, files, err := c.ChangedFiles(t.Context(), "octo/Repo-0", "main", "abc123")
	want := []Changed{
		{Path: "apps/demo/externalsecret.yaml", Status: "added"},
		{Path: "apps/demo/new.yaml", PreviousPath: "apps/other/old.yaml", Status: "renamed"},
	}
	if err != nil || base != "base1" || !slices.Equal(files, want) {
		t.Errorf("ChangedFiles = %q, %+v, %v", base, files, err)
	}
	if r := h.gh.lastRequest()["repositories"].([]any); len(r) != 1 || r[0] != "repo-0" {
		t.Errorf("token repos = %v", r)
	}
	if base, files, err := c.ChangedFiles(t.Context(), "octo/Repo-0", "release/v1", "abc123"); err != nil || base != "base2" || len(files) != 0 {
		t.Errorf("slashed base = %q, %+v, %v", base, files, err)
	}
	for _, head := range []string{"many", "nobase", "gone"} {
		if _, _, err := c.ChangedFiles(t.Context(), "octo/Repo-0", "main", head); err == nil {
			t.Errorf("ChangedFiles(%s): no error", head)
		}
	}
}

func TestTree(t *testing.T) {
	c, h := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("recursive") != "1" {
			http.NotFound(w, r)
			return
		}
		switch r.URL.EscapedPath() {
		case "/repos/octo/Repo-0/git/trees/main1":
			_, _ = w.Write([]byte(`{"sha":"main1","truncated":false,"tree":[
				{"path":"apps","mode":"040000","type":"tree"},
				{"path":"apps/demo/externalsecret.yaml","mode":"100644","type":"blob","size":420},
				{"path":"apps/demo/link.yaml","mode":"120000","type":"blob","size":12},
				{"path":"apps/demo/vendor","mode":"160000","type":"commit"}]}`))
		case "/repos/octo/Repo-0/git/trees/huge":
			_, _ = w.Write([]byte(`{"sha":"huge","truncated":true,"tree":[]}`))
		default:
			http.NotFound(w, r)
		}
	})
	got, err := c.Tree(t.Context(), "octo/Repo-0", "main1")
	want := []TreeEntry{
		{Path: "apps", Mode: "040000", Type: "tree"},
		{Path: "apps/demo/externalsecret.yaml", Mode: "100644", Type: "blob", Size: 420},
		{Path: "apps/demo/link.yaml", Mode: "120000", Type: "blob", Size: 12},
		{Path: "apps/demo/vendor", Mode: "160000", Type: "commit"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Tree = %+v, %v", got, err)
	}
	if r := h.gh.lastRequest()["repositories"].([]any); len(r) != 1 || r[0] != "repo-0" {
		t.Errorf("token repos = %v", r)
	}
	for _, ref := range []string{"huge", "gone"} {
		if _, err := c.Tree(t.Context(), "octo/Repo-0", ref); err == nil {
			t.Errorf("Tree(%s): no error", ref)
		}
	}
}
