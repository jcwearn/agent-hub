// Package secrets checks an ExternalSecret an agent wrote on its branch
// before a secret card is raised for it. Fetch reads what the check needs
// from GitHub at fixed commits; Check is pure.
package secrets

import (
	"context"
	"errors"
	"path"
	"strings"

	"github.com/jcwearn/agent-hub/internal/github"
)

// Getter is what Fetch reads through.
type Getter interface {
	File(ctx context.Context, repo, ref, path string) ([]byte, error)
	ChangedFiles(ctx context.Context, repo, base, head string) (string, []github.Changed, error)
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
}

// kustomizationNames are the file names kustomize looks for.
var kustomizationNames = []string{"kustomization.yaml", "kustomization.yml", "Kustomization"}

// maxChanged is how many changed files are read for an own key. More than
// that is an approval.
const maxChanged = 20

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

// Fetch reads what Check needs for req, in repo at head (a commit SHA)
// compared with defaultBranch. A *Refusal is the agent's to fix; any other
// error is a failed read.
func Fetch(ctx context.Context, g Getter, repo, defaultBranch, head string, req Request) (Files, error) {
	if err := checkPath(req.Path); err != nil {
		return Files{}, err
	}
	base, changed, err := g.ChangedFiles(ctx, repo, defaultBranch, head)
	if err != nil {
		return Files{}, err
	}
	f := Files{Commit: head, MergeBase: base, Changed: changed, Kustomizations: map[string][]byte{}}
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
	return f, nil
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
