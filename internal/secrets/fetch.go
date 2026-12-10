// Package secrets checks an ExternalSecret an agent wrote on its branch
// before a secret card is raised for it. Fetch reads what the check needs
// from GitHub at fixed commits; Check is pure.
package secrets

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/jcwearn/agent-hub/internal/github"
)

// Getter is what Fetch reads through.
type Getter interface {
	File(ctx context.Context, repo, ref, path string) ([]byte, error)
	ChangedFiles(ctx context.Context, repo, base, head string) (string, []github.Changed, error)
	Tree(ctx context.Context, repo, ref string) ([]github.TreeEntry, error)
}

var _ Getter = (*github.Client)(nil)

// Request is what the agent asks for: the ExternalSecret's path and the
// Bitwarden names it wants created.
type Request struct {
	Path string
	Keys []string
}

// Files is everything Check reads, as it was at one commit.
type Files struct {
	Commit    string
	MergeBase string
	// Changed is what the branch changes since the merge base.
	Changed []github.Changed
	// ExternalSecret is the file at Commit.
	ExternalSecret []byte
	// Base is the same path at MergeBase, nil if it did not exist.
	Base []byte
	// Kustomizations holds each kustomization file found in the
	// ExternalSecret's directory and those above it, by path.
	Kustomizations map[string][]byte
	// ChangedContent holds the changed files under apps/<ns>/ at Commit,
	// read only when every change is there.
	ChangedContent map[string][]byte
	// MainCommit is the default branch's tip the branch was compared with.
	MainCommit string
	// MainScanned is set when the files under apps/<ns>/ were listed at
	// MainCommit, for the check that an added key is not already in use.
	MainScanned bool
	// MainFiles holds those files, the requested path included, by path.
	MainFiles map[string][]byte
	// Unread lists the paths there that could not be scanned: links,
	// submodules, files too large, and any beyond maxScanned.
	Unread []string
}

// kustomizationNames are the file names kustomize looks for.
var kustomizationNames = []string{"kustomization.yaml", "kustomization.yml", "Kustomization"}

// maxChanged is how many changed files are read for an own key. More than
// that is an approval.
const maxChanged = 20

// The scan of apps/<ns>/ on the default branch reads at most maxScanned
// files of at most maxScanSize bytes; anything else there is unread, and
// makes every added key need approval.
const (
	maxScanned  = 100
	maxScanSize = 256 << 10
)

// skipped are the extensions of files the scan ignores: kustomize cannot
// load them as resources, so no ExternalSecret lives in one.
var skipped = []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".woff", ".woff2"}

// kustomizationPaths lists the kustomization files that could apply to a
// file at p: each name in its directory and every one above it.
func kustomizationPaths(p string) []string {
	var out []string
	for dir := path.Dir(p); ; dir = path.Dir(dir) {
		for _, n := range kustomizationNames {
			if dir == "." {
				out = append(out, n)
			} else {
				out = append(out, dir+"/"+n)
			}
		}
		if dir == "." {
			return out
		}
	}
}

// appDir is apps/<ns>/ for a path apps/<ns>/<file>, else "".
func appDir(p string) string {
	segs := strings.Split(p, "/")
	if len(segs) != 3 || segs[0] != "apps" {
		return ""
	}
	return "apps/" + segs[1] + "/"
}

// Fetch reads what Check needs for req, in repo at head compared with main
// (both commit SHAs; main is the default branch's tip). A *Refusal is the
// agent's to fix; any other error is a failed read.
func Fetch(ctx context.Context, g Getter, repo, main, head string, req Request) (Files, error) {
	if err := checkPath(req.Path); err != nil {
		return Files{}, err
	}
	base, changed, err := g.ChangedFiles(ctx, repo, main, head)
	if err != nil {
		return Files{}, err
	}
	f := Files{Commit: head, MergeBase: base, MainCommit: main, Changed: changed, Kustomizations: map[string][]byte{}}
	f.ExternalSecret, err = g.File(ctx, repo, head, req.Path)
	if errors.Is(err, github.ErrNoFile) {
		return Files{}, refuse("there is no %s on the branch; push it first", req.Path)
	}
	if err != nil {
		return Files{}, err
	}
	for _, p := range kustomizationPaths(req.Path) {
		b, err := g.File(ctx, repo, head, p)
		if errors.Is(err, github.ErrNoFile) {
			continue
		}
		if err != nil {
			return Files{}, err
		}
		f.Kustomizations[p] = b
	}
	f.Base, err = g.File(ctx, repo, base, req.Path)
	if errors.Is(err, github.ErrNoFile) {
		f.Base = nil
	} else if err != nil {
		return Files{}, err
	}
	if dir := appDir(req.Path); dir != "" && len(changed) <= maxChanged && allUnder(changed, dir) {
		f.ChangedContent = map[string][]byte{}
		for _, c := range changed {
			if c.Status == "removed" {
				continue
			}
			b, err := g.File(ctx, repo, head, c.Path)
			if err != nil {
				return Files{}, err
			}
			f.ChangedContent[c.Path] = b
		}
	}
	if dir := appDir(req.Path); dir != "" {
		if err := scanMain(ctx, g, repo, dir, &f); err != nil {
			return Files{}, err
		}
	}
	return f, nil
}

// scanMain reads the files under dir at f.MainCommit, for the check that an
// added key is not already used there.
func scanMain(ctx context.Context, g Getter, repo, dir string, f *Files) error {
	tree, err := g.Tree(ctx, repo, f.MainCommit)
	if err != nil {
		return err
	}
	f.MainFiles = map[string][]byte{}
	for _, e := range tree {
		if !strings.HasPrefix(e.Path, dir) || e.Type == "tree" {
			continue
		}
		if e.Type == "blob" && slices.Contains(skipped, strings.ToLower(path.Ext(e.Path))) {
			continue
		}
		regular := e.Type == "blob" && (e.Mode == "100644" || e.Mode == "100755")
		if !regular || e.Size > maxScanSize || len(f.MainFiles) >= maxScanned {
			f.Unread = append(f.Unread, e.Path)
			continue
		}
		b, err := g.File(ctx, repo, f.MainCommit, e.Path)
		if err != nil {
			return err
		}
		f.MainFiles[e.Path] = b
	}
	f.MainScanned = true
	return nil
}

// allUnder reports whether every changed path, old and new, is under dir.
func allUnder(changed []github.Changed, dir string) bool {
	for _, c := range changed {
		if !strings.HasPrefix(c.Path, dir) || (c.PreviousPath != "" && !strings.HasPrefix(c.PreviousPath, dir)) {
			return false
		}
	}
	return true
}
