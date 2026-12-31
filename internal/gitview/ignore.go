package gitview

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"mte/internal/loc"
)

const maxGitignoreBytes = 4 << 20

// AddToGitignore appends a root-anchored pattern for relPath to root/.gitignore
// if an equivalent entry is not already present. It reports whether a new line
// was written.
func AddToGitignore(ctx context.Context, root, relPath string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if root == "" {
		return false, ErrNotRepository
	}
	clean := path.Clean(strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(relPath)), "/"))
	if !validPath(clean) || clean == ".gitignore" {
		return false, errors.New(loc.GitInvalidPath())
	}
	entry := "/" + clean

	base, err := os.OpenRoot(root)
	if err != nil {
		return false, err
	}
	defer base.Close()

	var existing []byte
	var perm os.FileMode = 0o644
	info, err := base.Lstat(".gitignore")
	switch {
	case err == nil:
		if !info.Mode().IsRegular() {
			return false, errors.New(loc.GitRegularFileDiff())
		}
		if info.Size() > maxGitignoreBytes {
			return false, errTooLarge
		}
		perm = info.Mode().Perm()
		f, err := base.Open(".gitignore")
		if err != nil {
			return false, err
		}
		existing, err = io.ReadAll(io.LimitReader(f, maxGitignoreBytes+1))
		f.Close()
		if err != nil {
			return false, err
		}
		if int64(len(existing)) > maxGitignoreBytes {
			return false, errTooLarge
		}
	case !errors.Is(err, os.ErrNotExist):
		return false, err
	}

	text := string(existing)
	for line := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == entry || trimmed == clean {
			return false, nil
		}
	}

	eol := "\n"
	if strings.Contains(text, "\r\n") {
		eol = "\r\n"
	}
	var b strings.Builder
	b.Grow(len(text) + len(entry) + 2*len(eol))
	b.WriteString(text)
	if len(text) > 0 && !strings.HasSuffix(text, "\n") && !strings.HasSuffix(text, "\r") {
		b.WriteString(eol)
	}
	b.WriteString(entry)
	b.WriteString(eol)

	f, err := base.OpenFile(".gitignore", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return false, err
	}
	_, writeErr := io.WriteString(f, b.String())
	closeErr := f.Close()
	if writeErr != nil {
		return false, writeErr
	}
	if closeErr != nil {
		return false, closeErr
	}
	return true, nil
}

// IgnoredPaths returns the ignored entries among the supplied workspace-relative
// paths. It only checks ancestors of listed entries, never walks the workspace.
func IgnoredPaths(ctx context.Context, root string, paths []string) (map[string]bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Check a checkout directory against its parent index, but its children
	// against its own. Git rejects paths inside a submodule in the parent.
	owners := map[string]string{".": root}
	var owner func(string) string
	owner = func(dir string) string {
		if repo, ok := owners[dir]; ok {
			return repo
		}
		repo := filepath.Join(root, dir)
		marker, err := os.Lstat(filepath.Join(repo, ".git"))
		if err != nil || !marker.IsDir() && !marker.Mode().IsRegular() {
			repo = owner(filepath.Dir(dir))
		}
		owners[dir] = repo
		return repo
	}
	batches := make(map[string][]string)
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !validPath(filepath.ToSlash(path)) {
			continue
		}
		repo := owner(filepath.Dir(path))
		batches[repo] = append(batches[repo], filepath.Join(root, path))
	}
	matches := make(map[string]bool)
	for repo, batch := range batches {
		if err := checkIgnored(ctx, repo, batch, matches); err != nil {
			return nil, err
		}
	}
	ignored := make(map[string]bool, len(matches))
	for path := range matches {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil, err
		}
		ignored[rel] = true
	}
	return ignored, ctx.Err()
}
