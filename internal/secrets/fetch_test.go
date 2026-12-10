package secrets

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jcwearn/agent-hub/internal/github"
)

// fakeGetter serves files by "ref:path" and records every read.
type fakeGetter struct {
	files   map[string]string
	fail    map[string]error
	changed []github.Changed
	tree    []github.TreeEntry
	treeErr error
	reads   []string
}

func (g *fakeGetter) File(_ context.Context, repo, ref, path string) ([]byte, error) {
	if repo != "octo/cluster" {
		return nil, errors.New("wrong repo")
	}
	k := ref + ":" + path
	g.reads = append(g.reads, k)
	if err := g.fail[k]; err != nil {
		return nil, err
	}
	b, ok := g.files[k]
	if !ok {
		return nil, github.ErrNoFile
	}
	return []byte(b), nil
}

func (g *fakeGetter) ChangedFiles(_ context.Context, repo, base, head string) (string, []github.Changed, error) {
	if repo != "octo/cluster" || base != "main1" || head != "head1" {
		return "", nil, errors.New("wrong comparison")
	}
	return "base1", g.changed, nil
}

func (g *fakeGetter) Tree(_ context.Context, repo, ref string) ([]github.TreeEntry, error) {
	if repo != "octo/cluster" || ref != "main1" {
		return nil, errors.New("wrong tree")
	}
	g.reads = append(g.reads, "tree:"+ref)
	return g.tree, g.treeErr
}

func TestFetch(t *testing.T) {
	g := &fakeGetter{
		files: map[string]string{
			"head1:" + esPath:                        demoES,
			"head1:apps/demo/kustomization.yaml":     demoKust,
			"head1:apps/demo/deployment.yaml":        "kind: Deployment\n",
			"base1:" + esPath:                        "old\n",
			"head1:apps/kustomization.yaml":          "kind: Kustomization\n",
			"base1:apps/demo/kustomization.yaml":     "not read\n",
			"head1:apps/other/should-not-be-read.md": "x",
		},
		changed: []github.Changed{
			{Path: esPath, Status: "added"},
			{Path: "apps/demo/deployment.yaml", Status: "modified"},
			{Path: "apps/demo/gone.yaml", Status: "removed"},
		},
	}
	req := Request{Path: esPath, Keys: []string{"demo.demo-app.TOKEN"}}
	f, err := Fetch(t.Context(), g, "octo/cluster", "main1", "head1", req)
	if err != nil {
		t.Fatal(err)
	}
	if f.Commit != "head1" || f.MergeBase != "base1" || string(f.ExternalSecret) != demoES || string(f.Base) != "old\n" {
		t.Errorf("files = %+v", f)
	}
	if len(f.Kustomizations) != 2 || string(f.Kustomizations["apps/demo/kustomization.yaml"]) != demoKust || f.Kustomizations["apps/kustomization.yaml"] == nil {
		t.Errorf("kustomizations = %v", f.Kustomizations)
	}
	// Changed files under apps/demo/ are read at head; a removed one is not.
	if len(f.ChangedContent) != 2 || string(f.ChangedContent["apps/demo/deployment.yaml"]) != "kind: Deployment\n" {
		t.Errorf("changed content = %v", f.ChangedContent)
	}
	if slices.Contains(g.reads, "head1:apps/demo/gone.yaml") {
		t.Error("read a removed file")
	}
	for _, r := range g.reads {
		if r != "base1:"+esPath && r != "tree:main1" && !strings.HasPrefix(r, "head1:") {
			t.Errorf("read %s at the wrong commit", r)
		}
	}
	if !f.MainScanned || f.MainCommit != "main1" {
		t.Errorf("main scan = %v at %q", f.MainScanned, f.MainCommit)
	}
	// What Fetch read is what Check accepts.
	res, err := Check(req, f)
	if err != nil || res.Approval() {
		t.Errorf("Check = %+v, %v", res, err)
	}
}

func TestFetchSkipsChangedContent(t *testing.T) {
	for name, tc := range map[string]struct {
		path    string
		changed []github.Changed
	}{
		"change outside":    {esPath, []github.Changed{{Path: esPath}, {Path: "clusters/prod/apps.yaml"}}},
		"rename outside":    {esPath, []github.Changed{{Path: esPath}, {Path: "apps/demo/x.yaml", PreviousPath: "apps/other/x.yaml"}}},
		"not under apps":    {"infrastructure/demo/externalsecret.yaml", []github.Changed{{Path: "infrastructure/demo/externalsecret.yaml"}}},
		"too many changes":  {esPath, slices.Repeat([]github.Changed{{Path: esPath}}, maxChanged+1)},
		"nested under apps": {"apps/demo/sub/externalsecret.yaml", []github.Changed{{Path: "apps/demo/sub/externalsecret.yaml"}}},
	} {
		t.Run(name, func(t *testing.T) {
			g := &fakeGetter{files: map[string]string{"head1:" + tc.path: demoES}, changed: tc.changed}
			f, err := Fetch(t.Context(), g, "octo/cluster", "main1", "head1", Request{Path: tc.path})
			if err != nil {
				t.Fatal(err)
			}
			if f.ChangedContent != nil {
				t.Errorf("changed content read: %v", f.ChangedContent)
			}
		})
	}
}

func TestFetchErrors(t *testing.T) {
	boom := errors.New("boom")
	cases := map[string]struct {
		g       *fakeGetter
		path    string
		refusal bool
	}{
		"bad path":       {&fakeGetter{}, "../x.yaml", true},
		"no file":        {&fakeGetter{}, esPath, true},
		"head read":      {&fakeGetter{fail: map[string]error{"head1:" + esPath: boom}}, esPath, false},
		"kustomization":  {&fakeGetter{files: map[string]string{"head1:" + esPath: demoES}, fail: map[string]error{"head1:apps/kustomization.yml": boom}}, esPath, false},
		"base read":      {&fakeGetter{files: map[string]string{"head1:" + esPath: demoES}, fail: map[string]error{"base1:" + esPath: boom}}, esPath, false},
		"changed read":   {&fakeGetter{files: map[string]string{"head1:" + esPath: demoES}, changed: []github.Changed{{Path: "apps/demo/x.yaml"}}, fail: map[string]error{"head1:apps/demo/x.yaml": boom}}, esPath, false},
		"changed absent": {&fakeGetter{files: map[string]string{"head1:" + esPath: demoES}, changed: []github.Changed{{Path: "apps/demo/x.yaml"}}}, esPath, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Fetch(t.Context(), tc.g, "octo/cluster", "main1", "head1", Request{Path: tc.path})
			var r *Refusal
			switch {
			case err == nil:
				t.Fatal("no error")
			case tc.refusal != errors.As(err, &r):
				t.Errorf("err = %v; refusal %v, want %v", err, errors.As(err, &r), tc.refusal)
			}
		})
	}
}

func TestFetchScansMain(t *testing.T) {
	blob := func(p string, size int) github.TreeEntry {
		return github.TreeEntry{Path: p, Mode: "100644", Type: "blob", Size: size}
	}
	tree := []github.TreeEntry{
		{Path: "apps", Mode: "040000", Type: "tree"},
		{Path: "apps/demo", Mode: "040000", Type: "tree"},
		blob(esPath, 10),
		blob("apps/demo/db-externalsecret.yaml", 10),
		blob("apps/demo/data/secret.json", 10),
		blob("apps/demo/README", 10),
		{Path: "apps/demo/exec.sh", Mode: "100755", Type: "blob", Size: 10},
		blob("apps/demo/logo.PNG", 10),
		blob("apps/demo/huge.yaml", maxScanSize+1),
		{Path: "apps/demo/link.yaml", Mode: "120000", Type: "blob", Size: 10},
		{Path: "apps/demo/vendor", Mode: "160000", Type: "commit"},
		blob("apps/demo-other/x.yaml", 10),
		blob("apps/other/x.yaml", 10),
	}
	files := map[string]string{"head1:" + esPath: demoES}
	for _, e := range tree {
		files["main1:"+e.Path] = "content of " + e.Path
	}
	g := &fakeGetter{files: files, tree: tree, changed: []github.Changed{{Path: esPath, Status: "added"}}}
	f, err := Fetch(t.Context(), g, "octo/cluster", "main1", "head1", Request{Path: esPath})
	if err != nil {
		t.Fatal(err)
	}
	var read []string
	for p := range f.MainFiles {
		read = append(read, p)
	}
	slices.Sort(read)
	want := []string{"apps/demo/README", "apps/demo/data/secret.json", "apps/demo/db-externalsecret.yaml", "apps/demo/exec.sh", esPath}
	if !slices.Equal(read, want) {
		t.Errorf("scanned %v; want %v", read, want)
	}
	if string(f.MainFiles[esPath]) != "content of "+esPath {
		t.Errorf("request path read %q", f.MainFiles[esPath])
	}
	slices.Sort(f.Unread)
	if want := []string{"apps/demo/huge.yaml", "apps/demo/link.yaml", "apps/demo/vendor"}; !slices.Equal(f.Unread, want) {
		t.Errorf("unread %v; want %v", f.Unread, want)
	}
	for _, r := range g.reads {
		if strings.HasPrefix(r, "main1:") && !strings.HasPrefix(r, "main1:apps/demo/") {
			t.Errorf("read %s outside apps/demo/", r)
		}
	}
}

func TestFetchScanCap(t *testing.T) {
	var tree []github.TreeEntry
	files := map[string]string{"head1:" + esPath: demoES}
	for i := range maxScanned + 5 {
		p := "apps/demo/f" + strconv.Itoa(i) + ".yaml"
		tree = append(tree, github.TreeEntry{Path: p, Mode: "100644", Type: "blob", Size: 1})
		files["main1:"+p] = "x"
	}
	g := &fakeGetter{files: files, tree: tree}
	f, err := Fetch(t.Context(), g, "octo/cluster", "main1", "head1", Request{Path: esPath})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.MainFiles) != maxScanned || len(f.Unread) != 5 {
		t.Errorf("read %d, unread %d", len(f.MainFiles), len(f.Unread))
	}
}

func TestFetchScanErrors(t *testing.T) {
	boom := errors.New("boom")
	for name, g := range map[string]*fakeGetter{
		"tree": {files: map[string]string{"head1:" + esPath: demoES}, treeErr: boom},
		"file": {files: map[string]string{"head1:" + esPath: demoES},
			tree: []github.TreeEntry{{Path: "apps/demo/x.yaml", Mode: "100644", Type: "blob", Size: 1}},
			fail: map[string]error{"main1:apps/demo/x.yaml": boom}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Fetch(t.Context(), g, "octo/cluster", "main1", "head1", Request{Path: esPath}); !errors.Is(err, boom) {
				t.Errorf("err = %v", err)
			}
		})
	}
	// No scan outside apps/<ns>/<file>: those keys need approval anyway.
	g := &fakeGetter{files: map[string]string{"head1:infrastructure/demo/es.yaml": demoES}, treeErr: boom}
	f, err := Fetch(t.Context(), g, "octo/cluster", "main1", "head1", Request{Path: "infrastructure/demo/es.yaml"})
	if err != nil || f.MainScanned {
		t.Errorf("infrastructure: %v, scanned %v", err, f.MainScanned)
	}
}
