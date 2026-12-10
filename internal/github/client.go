package github

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client is what the github-proxy needs from GitHub: narrowed tokens, the
// registry, and the lookups behind its policy decisions. Each lookup mints
// (or reuses) a read-only token of its own.
type Client struct {
	App      *App
	Tokens   *Tokens
	Registry *Registry
}

// Token returns a token for repos with the given access.
func (c *Client) Token(ctx context.Context, repos []string, access Access) (string, error) {
	return c.Tokens.For(ctx, repos, access)
}

// Lookup returns the registry entry for owner/name.
func (c *Client) Lookup(fullName string) (Repo, bool) { return c.Registry.Lookup(fullName) }

// Names returns every registry repo's full name.
func (c *Client) Names() []string { return c.Registry.Names() }

// IssueAuthor is the login of whoever opened issue or PR n in repo, as the
// REST API spells it.
func (c *Client) IssueAuthor(ctx context.Context, repo string, n int) (string, error) {
	tok, err := c.Token(ctx, []string{repo}, Read)
	if err != nil {
		return "", err
	}
	var issue struct {
		User struct {
			Login string `json:"login"`
		} `json:"user"`
	}
	if err := c.App.do(ctx, tok, http.MethodGet, "/repos/"+repo+"/issues/"+strconv.Itoa(n), nil, http.StatusOK, &issue); err != nil {
		return "", err
	}
	if issue.User.Login == "" {
		return "", errors.New("the issue has no author")
	}
	return issue.User.Login, nil
}

// NodeInfo is the repository a GraphQL node belongs to, and for issues and
// PRs who opened them.
type NodeInfo struct {
	Repo   string
	Author string
	// Number is an issue's or PR's number, 0 for other nodes.
	Number int
	// Name is a label's name, "" for other nodes.
	Name string
}

const nodeQuery = `query($id: ID!) { node(id: $id) { __typename
  ... on Repository { nameWithOwner }
  ... on RepositoryNode { repository { nameWithOwner } }
  ... on Issue { number author { __typename login } }
  ... on PullRequest { number author { __typename login } }
  ... on Label { name repository { nameWithOwner } } } }`

// Node resolves a GraphQL node id. An author that is a GitHub App's bot gets
// the REST spelling, "name[bot]", so one comparison works for both APIs.
func (c *Client) Node(ctx context.Context, id string) (NodeInfo, error) {
	names := c.Names()
	if len(names) == 0 {
		return NodeInfo{}, errors.New("the registry is empty")
	}
	tok, err := c.Token(ctx, names, Read)
	if err != nil {
		return NodeInfo{}, err
	}
	var resp struct {
		Data struct {
			Node *struct {
				Typename      string `json:"__typename"`
				NameWithOwner string `json:"nameWithOwner"`
				Repository    *struct {
					NameWithOwner string `json:"nameWithOwner"`
				} `json:"repository"`
				Number int    `json:"number"`
				Name   string `json:"name"`
				Author *struct {
					Typename string `json:"__typename"`
					Login    string `json:"login"`
				} `json:"author"`
			} `json:"node"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	body := map[string]any{"query": nodeQuery, "variables": map[string]any{"id": id}}
	if err := c.App.do(ctx, tok, http.MethodPost, "/graphql", body, http.StatusOK, &resp); err != nil {
		return NodeInfo{}, err
	}
	if len(resp.Errors) > 0 {
		return NodeInfo{}, fmt.Errorf("GitHub: %s", resp.Errors[0].Message)
	}
	n := resp.Data.Node
	if n == nil {
		return NodeInfo{}, errors.New("no such node")
	}
	info := NodeInfo{Number: n.Number, Name: n.Name}
	switch {
	case n.Typename == "Repository":
		info.Repo = n.NameWithOwner
	case n.Repository != nil:
		info.Repo = n.Repository.NameWithOwner
	}
	if n.Author != nil {
		info.Author = n.Author.Login
		if n.Author.Typename == "Bot" && !strings.HasSuffix(info.Author, "[bot]") {
			info.Author += "[bot]"
		}
	}
	return info, nil
}

// RefSHA is the commit ref (refs/heads/...) points at in repo, or "" if it
// does not exist.
func (c *Client) RefSHA(ctx context.Context, repo, ref string) (string, error) {
	name, ok := strings.CutPrefix(ref, "refs/")
	if !ok {
		return "", fmt.Errorf("%q is not a full ref name", ref)
	}
	tok, err := c.Token(ctx, []string{repo}, Read)
	if err != nil {
		return "", err
	}
	var out struct {
		Ref    string `json:"ref"`
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	err = c.App.do(ctx, tok, http.MethodGet, "/repos/"+repo+"/git/ref/"+escapePath(name), nil, http.StatusOK, &out)
	var se *StatusError
	if errors.As(err, &se) && se.Code == http.StatusNotFound {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// The single-ref endpoint answers a prefix with a list; only an exact
	// match counts.
	if out.Ref != ref {
		return "", nil
	}
	return out.Object.SHA, nil
}

// PR is a pull request, as a thread's repo chips show it.
type PR struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	// State is open, closed or merged.
	State string `json:"state"`
	Draft bool   `json:"draft"`
	URL   string `json:"url"`
}

// BranchPR is the most recent pull request from branch into repo, or nil if
// there is none.
func (c *Client) BranchPR(ctx context.Context, repo, branch string) (*PR, error) {
	owner, _, ok := strings.Cut(repo, "/")
	if !ok {
		return nil, fmt.Errorf("%q is not owner/name", repo)
	}
	tok, err := c.Token(ctx, []string{repo}, Read)
	if err != nil {
		return nil, err
	}
	var pulls []struct {
		Number   int     `json:"number"`
		Title    string  `json:"title"`
		State    string  `json:"state"`
		Draft    bool    `json:"draft"`
		HTMLURL  string  `json:"html_url"`
		MergedAt *string `json:"merged_at"`
	}
	q := url.Values{"head": {owner + ":" + branch}, "state": {"all"}, "per_page": {"1"}}
	if err := c.App.do(ctx, tok, http.MethodGet, "/repos/"+repo+"/pulls?"+q.Encode(), nil, http.StatusOK, &pulls); err != nil {
		return nil, err
	}
	if len(pulls) == 0 {
		return nil, nil
	}
	p := pulls[0]
	pr := &PR{Number: p.Number, Title: p.Title, State: p.State, Draft: p.Draft, URL: p.HTMLURL}
	if p.MergedAt != nil {
		pr.State = "merged"
	}
	return pr, nil
}

// Merged is a pull request merged into a repo's base branch.
type Merged struct {
	Number      int
	MergeCommit string
	MergedAt    time.Time
}

// MergedPR is the most recently merged pull request from branch into base,
// merged at or after since, or nil if there is none. Only a PR whose base is
// base counts: an agent can retarget its own PR to a branch it pushes, and
// GitHub calls that merged too.
func (c *Client) MergedPR(ctx context.Context, repo, branch, base string, since time.Time) (*Merged, error) {
	owner, _, ok := strings.Cut(repo, "/")
	if !ok {
		return nil, fmt.Errorf("%q is not owner/name", repo)
	}
	tok, err := c.Token(ctx, []string{repo}, Read)
	if err != nil {
		return nil, err
	}
	var pulls []struct {
		Number         int        `json:"number"`
		MergedAt       *time.Time `json:"merged_at"`
		MergeCommitSHA string     `json:"merge_commit_sha"`
		Base           struct {
			Ref string `json:"ref"`
		} `json:"base"`
	}
	q := url.Values{"head": {owner + ":" + branch}, "base": {base}, "state": {"closed"},
		"sort": {"updated"}, "direction": {"desc"}, "per_page": {"30"}}
	if err := c.App.do(ctx, tok, http.MethodGet, "/repos/"+repo+"/pulls?"+q.Encode(), nil, http.StatusOK, &pulls); err != nil {
		return nil, err
	}
	var out *Merged
	for _, p := range pulls {
		if p.Base.Ref != base || p.MergedAt == nil || p.MergedAt.Before(since) {
			continue
		}
		if out == nil || p.MergedAt.After(out.MergedAt) {
			out = &Merged{Number: p.Number, MergeCommit: p.MergeCommitSHA, MergedAt: *p.MergedAt}
		}
	}
	return out, nil
}

// escapePath escapes each segment of a slash-separated path or ref.
func escapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// ErrNoFile is File's answer for a path that does not exist at ref.
var ErrNoFile = errors.New("no such file")

// maxFileSize is the largest file File returns. The contents API sends
// bigger ones without their content.
const maxFileSize = 1 << 20

// File is the content of path in repo at ref (a commit SHA, so that several
// reads see one tree). Only a regular file is returned: a directory, a
// symlink, a submodule or a file too large to inline is an error.
func (c *Client) File(ctx context.Context, repo, ref, path string) ([]byte, error) {
	tok, err := c.Token(ctx, []string{repo}, Read)
	if err != nil {
		return nil, err
	}
	var out struct {
		Type     string `json:"type"`
		Path     string `json:"path"`
		Encoding string `json:"encoding"`
		Size     int    `json:"size"`
		Content  string `json:"content"`
	}
	q := url.Values{"ref": {ref}}
	err = c.App.do(ctx, tok, http.MethodGet, "/repos/"+repo+"/contents/"+escapePath(path)+"?"+q.Encode(), nil, http.StatusOK, &out)
	var se *StatusError
	if errors.As(err, &se) && se.Code == http.StatusNotFound {
		return nil, ErrNoFile
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	switch {
	case out.Type != "file":
		return nil, fmt.Errorf("%s is a %s, not a file", path, out.Type)
	// A symlink to a file answers with the target's path and content.
	case out.Path != path:
		return nil, fmt.Errorf("%s resolves to %s", path, out.Path)
	case out.Size > maxFileSize || out.Encoding != "base64":
		return nil, fmt.Errorf("%s is too large (%d bytes)", path, out.Size)
	}
	b, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(out.Content, "\n", ""))
	if err != nil {
		return nil, fmt.Errorf("decoding %s: %w", path, err)
	}
	return b, nil
}

// Changed is a file a branch changes, as the compare API lists it.
type Changed struct {
	Path string
	// PreviousPath is a renamed file's old path, else "".
	PreviousPath string
	// Status is added, removed, modified, renamed, copied, changed or
	// unchanged.
	Status string
}

// maxCompareFiles is how many files the compare API lists at most. A list
// that long may be cut short, so it is an error rather than an answer.
const maxCompareFiles = 300

// ChangedFiles is the merge base of base and head and the files head
// changes since it.
func (c *Client) ChangedFiles(ctx context.Context, repo, base, head string) (string, []Changed, error) {
	tok, err := c.Token(ctx, []string{repo}, Read)
	if err != nil {
		return "", nil, err
	}
	var out struct {
		MergeBase struct {
			SHA string `json:"sha"`
		} `json:"merge_base_commit"`
		Files []struct {
			Filename         string `json:"filename"`
			PreviousFilename string `json:"previous_filename"`
			Status           string `json:"status"`
		} `json:"files"`
	}
	if err := c.App.do(ctx, tok, http.MethodGet, "/repos/"+repo+"/compare/"+escapePath(base)+"..."+escapePath(head), nil, http.StatusOK, &out); err != nil {
		return "", nil, err
	}
	if out.MergeBase.SHA == "" {
		return "", nil, errors.New("the comparison has no merge base")
	}
	if len(out.Files) >= maxCompareFiles {
		return "", nil, fmt.Errorf("the branch changes %d or more files", maxCompareFiles)
	}
	files := make([]Changed, len(out.Files))
	for i, f := range out.Files {
		files[i] = Changed{Path: f.Filename, PreviousPath: f.PreviousFilename, Status: f.Status}
	}
	return out.MergeBase.SHA, files, nil
}

// TreeEntry is one path in a commit's tree.
type TreeEntry struct {
	Path string
	// Mode is the git file mode: 100644 or 100755 for a regular file,
	// 120000 for a symlink, 040000 for a tree, 160000 for a submodule.
	Mode string
	// Type is blob, tree or commit (a submodule).
	Type string
	// Size is a blob's size in bytes, 0 for anything else.
	Size int
}

// Tree lists every path in repo at ref, recursively. A tree too large for
// GitHub to list in full is an error, so callers never act on part of it.
func (c *Client) Tree(ctx context.Context, repo, ref string) ([]TreeEntry, error) {
	tok, err := c.Token(ctx, []string{repo}, Read)
	if err != nil {
		return nil, err
	}
	var out struct {
		Tree []struct {
			Path string `json:"path"`
			Mode string `json:"mode"`
			Type string `json:"type"`
			Size int    `json:"size"`
		} `json:"tree"`
		Truncated bool `json:"truncated"`
	}
	if err := c.App.do(ctx, tok, http.MethodGet, "/repos/"+repo+"/git/trees/"+escapePath(ref)+"?recursive=1", nil, http.StatusOK, &out); err != nil {
		return nil, err
	}
	if out.Truncated {
		return nil, fmt.Errorf("the tree of %s at %s is too large to list", repo, ref)
	}
	entries := make([]TreeEntry, len(out.Tree))
	for i, e := range out.Tree {
		entries[i] = TreeEntry{Path: e.Path, Mode: e.Mode, Type: e.Type, Size: e.Size}
	}
	return entries, nil
}
