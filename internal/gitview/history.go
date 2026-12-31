package gitview

import (
	"context"
	"errors"
	"math"
	"net"
	"net/url"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"mte/internal/loc"
)

type Commit struct {
	Hash, Subject, Author, AuthorEmail string
	Date                               time.Time
	Parents, Refs                      []string
	LocalBranches                      []string
	RemoteBranches                     []string
	Tags                               []string
	Head, HasRemote                    bool
}

type CommitDetails struct {
	Body       string
	Files      int
	Insertions int
	Deletions  int
}

type RemoteCommitLink struct {
	Provider string
	URL      string
}

type HistoryMode int

const (
	HistoryAuto HistoryMode = iota
	HistoryAll
	HistoryRefs
)

type HistoryScope struct {
	Mode HistoryMode
	Refs []string
}

func (s HistoryScope) Equal(other HistoryScope) bool {
	return s.Mode == other.Mode && slices.Equal(s.Refs, other.Refs)
}

func isValidHistoryRef(ref string) bool {
	if ref == "" || strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, "\x00\r\n") {
		return false
	}
	return strings.HasPrefix(ref, "refs/heads/") ||
		strings.HasPrefix(ref, "refs/remotes/") ||
		strings.HasPrefix(ref, "refs/tags/")
}

// History walks the repository graph without a path filter. Filtering the
// walk to a subfolder would rewrite parents and hide some merge commits.
func History(ctx context.Context, root string, all bool, limit int) ([]Commit, bool, error) {
	mode := HistoryAuto
	if all {
		mode = HistoryAll
	}
	return HistoryFor(ctx, root, HistoryScope{Mode: mode}, limit)
}

// HistoryFor walks the repository graph for the requested scope: Auto (HEAD and
// its upstream if present), All (every local/remote branch and tag), or Refs
// (an explicit list of full ref names).
func HistoryFor(ctx context.Context, root string, scope HistoryScope, limit int) ([]Commit, bool, error) {
	return history(ctx, root, scope, limit, "")
}

// FileHistory limits the walk to the active file. Use a literal pathspec so
// names containing glob characters never select another file's commits.
func FileHistory(ctx context.Context, root, path string, limit int) ([]Commit, bool, error) {
	if !validPath(path) {
		return nil, false, errors.New(loc.GitInvalidPath())
	}
	return history(ctx, root, HistoryScope{Mode: HistoryAuto}, limit, path)
}

func history(ctx context.Context, root string, scope HistoryScope, limit int, path string) ([]Commit, bool, error) {
	if root == "" {
		return nil, false, ErrNotRepository
	}
	if limit <= 0 || limit >= math.MaxInt32 {
		return nil, false, errors.New(loc.GitInvalidCount())
	}
	// HEAD may be unborn even if the repository has other branches.
	head, err := outputCommand(ctx, root, "rev-parse", "--verify", "--quiet", "HEAD")
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) {
		if exit != nil && strings.Contains(string(exit.Stderr), "not a git repository") {
			return nil, false, ErrNotRepository
		}
		return nil, false, err
	}
	args := []string{"log", "--date-order", "--no-patch", "--no-color", "--no-notes", "--no-show-signature",
		"--encoding=UTF-8", "--decorate=full", "-z", "--format=%H%x00%P%x00%an%x00%ae%x00%aI%x00%s%x00%D",
		"--max-count=" + strconv.Itoa(limit+1)}
	tip := gitLines(head)
	if path != "" {
		if tip == "" {
			return nil, false, nil
		}
		args = append(args, tip)
	} else {
		switch scope.Mode {
		case HistoryAll:
			if tip != "" {
				args = append(args, tip)
			}
			args = append(args, "--branches", "--remotes", "--tags")
		case HistoryRefs:
			refs, err := existingHistoryRefs(ctx, root, scope.Refs)
			if err != nil {
				return nil, false, err
			}
			if len(refs) == 0 {
				return nil, false, nil
			}
			args = append(args, refs...)
		default: // HistoryAuto
			if tip == "" {
				return nil, false, nil
			}
			args = append(args, tip)
			if upOut, upErr := outputCommand(ctx, root, "rev-parse", "--verify", "--quiet", "@{upstream}"); upErr == nil {
				if upstream := gitLines(upOut); commitID(upstream) && upstream != tip {
					args = append(args, upstream)
				}
			}
		}
	}
	args = append(args, "--")
	if path != "" {
		args = append(args, ":(literal)"+path)
	}
	out, err := outputCommand(ctx, root, args...)
	if err != nil || len(out) == 0 {
		return nil, false, err
	}
	// -z terminates each record, including one ending with an empty %D.
	fields := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	if len(fields)%7 != 0 {
		return nil, false, errors.New(loc.GitParseHistoryFailed())
	}
	var commits []Commit
	for len(fields) > 0 {
		if len(commits) == limit {
			return commits, true, nil
		}
		date, err := time.Parse(time.RFC3339, fields[4])
		if err != nil {
			return nil, false, err
		}
		refs, locals, remotes, tags := commitRefs(fields[6])
		commits = append(commits, Commit{
			Hash: fields[0], Head: tip != "" && fields[0] == tip, Parents: strings.Fields(fields[1]),
			Author: fields[2], AuthorEmail: fields[3], Date: date, Subject: fields[5], Refs: refs,
			LocalBranches: locals, RemoteBranches: remotes, Tags: tags,
			HasRemote: len(remotes) != 0,
		})
		fields = fields[7:]
	}
	return commits, false, nil
}

func existingHistoryRefs(ctx context.Context, root string, refs []string) ([]string, error) {
	cleaned := make([]string, 0, len(refs))
	want := make(map[string]bool, len(refs))
	for _, ref := range refs {
		if !isValidHistoryRef(ref) || want[ref] {
			continue
		}
		want[ref] = true
		cleaned = append(cleaned, ref)
	}
	if len(cleaned) == 0 {
		return nil, nil
	}
	args := append([]string{"for-each-ref", "--format=%(refname)"}, cleaned...)
	out, err := outputCommand(ctx, root, args...)
	if err != nil {
		return nil, err
	}
	found := make(map[string]bool, len(cleaned))
	for line := range strings.SplitSeq(gitLines(out), "\n") {
		if want[line] {
			found[line] = true
		}
	}
	existing := make([]string, 0, len(found))
	for _, ref := range cleaned {
		if found[ref] {
			existing = append(existing, ref)
		}
	}
	return existing, nil
}

func commitRefs(decorations string) (refs, branches, remotes, tags []string) {
	// Spaces are not valid in refnames. A comma alone, however, is valid.
	for ref := range strings.SplitSeq(decorations, ", ") {
		ref = strings.TrimPrefix(ref, "HEAD -> ")
		switch {
		case strings.HasPrefix(ref, "refs/heads/"):
			branches = append(branches, strings.TrimPrefix(ref, "refs/heads/"))
		case strings.HasPrefix(ref, "refs/remotes/") && !strings.HasSuffix(ref, "/HEAD"):
			remotes = append(remotes, strings.TrimPrefix(ref, "refs/remotes/"))
		case strings.HasPrefix(ref, "tag: refs/tags/"):
			tags = append(tags, strings.TrimPrefix(ref, "tag: refs/tags/"))
		}
	}
	refs = make([]string, 0, len(branches)+len(remotes)+len(tags))
	refs = append(refs, branches...)
	refs = append(refs, remotes...)
	refs = append(refs, tags...)
	return refs, branches, remotes, tags
}

// CommitMessage reads the full commit message (%B) for hash.
func CommitMessage(ctx context.Context, root, hash string) (string, error) {
	if root == "" {
		return "", ErrNotRepository
	}
	if !commitID(hash) {
		return "", errors.New(loc.GitInvalidCommit())
	}
	out, err := outputCommand(ctx, root, "log", "-1", "--no-patch", "--no-color",
		"--no-notes", "--no-show-signature", "--encoding=UTF-8", "--format=%B", hash)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n"), nil
}

// ResolveCommit resolves a branch, tag, or commit reference to its full commit hash.
func ResolveCommit(ctx context.Context, root, ref string) (string, error) {
	if root == "" {
		return "", ErrNotRepository
	}
	if ref == "" || strings.HasPrefix(ref, "-") {
		return "", errors.New(loc.GitInvalidCommit())
	}
	out, err := outputCommand(ctx, root, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return "", errors.New(loc.GitInvalidCommit())
	}
	hash := gitLines(out)
	if !commitID(hash) {
		return "", errors.New(loc.GitInvalidCommit())
	}
	return hash, nil
}

// MergeBase returns the common ancestor commit hash of revisions a and b.
func MergeBase(ctx context.Context, root, a, b string) (string, error) {
	if root == "" {
		return "", ErrNotRepository
	}
	if a == "" || b == "" || strings.HasPrefix(a, "-") || strings.HasPrefix(b, "-") {
		return "", errors.New(loc.GitInvalidCommit())
	}
	out, err := outputCommand(ctx, root, "merge-base", "--", a, b)
	if err != nil {
		return "", err
	}
	hash := gitLines(out)
	if !commitID(hash) {
		return "", errors.New(loc.GitInvalidCommit())
	}
	return hash, nil
}

// CompareRangeFiles returns the changes introduced in targetHash relative to
// baseHash using three-dot semantics (baseHash...targetHash, i.e. diffing from
// merge-base(baseHash, targetHash) to targetHash), matching VS Code's Git graph
// comparisons. When targetHash is an ancestor of baseHash (or equal to it),
// effectiveBase equals targetHash and no changes are returned. For unrelated
// histories with no merge-base, it falls back to comparing baseHash to targetHash.
func CompareRangeFiles(ctx context.Context, root, baseHash, targetHash string) (effectiveBase string, files []Change, err error) {
	if root == "" || !commitID(baseHash) || !commitID(targetHash) {
		return "", nil, errors.New(loc.GitInvalidCommit())
	}
	if baseHash == targetHash {
		return baseHash, nil, nil
	}
	effectiveBase = baseHash
	if mb, mbErr := MergeBase(ctx, root, baseHash, targetHash); mbErr == nil && mb != "" {
		effectiveBase = mb
	}
	if effectiveBase == targetHash {
		return effectiveBase, nil, nil
	}
	files, err = CommitFiles(ctx, root, targetHash, effectiveBase)
	if err != nil {
		return "", nil, err
	}
	return effectiveBase, files, nil
}

// BranchBaseRef identifies the remote base branch (e.g. origin/main) used by
// "Compare with Merge Base", matching VS Code's GitHistoryProvider base ref.
type BranchBaseRef struct {
	Name string
	Ref  string
	Hash string
}

// BranchBase resolves the remote base branch for the currently checked-out
// local branch:
//  1. branch.<name>.vscode-merge-base (if configured and resolves to a remote branch)
//  2. Branch reflog creation source (or HEAD checkout source when created from HEAD)
//  3. Default remote's HEAD branch (refs/remotes/<remote>/HEAD, falling back to main/master)
//
// Returns an empty BranchBaseRef when HEAD is detached/unborn, no remote base
// can be resolved, or the resolved base is identical to the branch's upstream.
func BranchBase(ctx context.Context, root string, status *Status) (BranchBaseRef, error) {
	if root == "" {
		return BranchBaseRef{}, ErrNotRepository
	}
	if status == nil || status.Detached || status.Unborn || status.Branch == "" {
		return BranchBaseRef{}, nil
	}
	branch := status.Branch

	resolveRemoteRef := func(ref string) (BranchBaseRef, bool) {
		ref = strings.TrimSpace(ref)
		if ref == "" || strings.HasPrefix(ref, "-") {
			return BranchBaseRef{}, false
		}
		if name, ok := strings.CutPrefix(ref, "refs/remotes/"); ok {
			if name == "" || strings.HasSuffix(name, "/HEAD") {
				return BranchBaseRef{}, false
			}
			hash, err := ResolveCommit(ctx, root, ref)
			if err != nil {
				return BranchBaseRef{}, false
			}
			return BranchBaseRef{Name: name, Ref: ref, Hash: hash}, true
		}
		// Direct remote branch shorthand such as "origin/main".
		if hash, err := ResolveCommit(ctx, root, "refs/remotes/"+ref); err == nil {
			return BranchBaseRef{Name: ref, Ref: "refs/remotes/" + ref, Hash: hash}, true
		}
		// Local branch name -> resolve its configured upstream remote branch.
		localName := strings.TrimPrefix(ref, "refs/heads/")
		if out, err := outputCommand(ctx, root, "rev-parse", "--symbolic-full-name", "--quiet", localName+"@{upstream}"); err == nil {
			if full := gitLines(out); strings.HasPrefix(full, "refs/remotes/") {
				if name := strings.TrimPrefix(full, "refs/remotes/"); name != "" && !strings.HasSuffix(name, "/HEAD") {
					if hash, err := ResolveCommit(ctx, root, full); err == nil {
						return BranchBaseRef{Name: name, Ref: full, Hash: hash}, true
					}
				}
			}
		}
		return BranchBaseRef{}, false
	}

	finalize := func(base BranchBaseRef) BranchBaseRef {
		if base.Name == "" || base.Hash == "" {
			return BranchBaseRef{}
		}
		if status.Upstream != "" && base.Name == status.Upstream {
			return BranchBaseRef{}
		}
		return base
	}

	// 1. Explicit branch.<name>.vscode-merge-base config.
	if out, err := outputCommand(ctx, root, "config", "--get", "branch."+branch+".vscode-merge-base"); err == nil {
		if base, ok := resolveRemoteRef(gitLines(out)); ok {
			return finalize(base), nil
		}
	}

	// 2. Branch creation source from reflog.
	if out, err := outputCommand(ctx, root, "reflog", "show", "--format=%gs", "--", "refs/heads/"+branch); err == nil {
		lines := strings.Split(gitLines(out), "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			if src, ok := strings.CutPrefix(strings.TrimSpace(lines[i]), "branch: Created from "); ok {
				src = strings.TrimSpace(src)
				if src != "" && src != "HEAD" {
					if base, ok := resolveRemoteRef(src); ok {
						return finalize(base), nil
					}
				} else if src == "HEAD" {
					if headOut, err := outputCommand(ctx, root, "reflog", "show", "--format=%gs", "--", "HEAD"); err == nil {
						suffix := " to " + branch
						headLines := strings.Split(gitLines(headOut), "\n")
						for j := len(headLines) - 1; j >= 0; j-- {
							line := strings.TrimSpace(headLines[j])
							if rest, ok := strings.CutPrefix(line, "checkout: moving from "); ok && strings.HasSuffix(rest, suffix) {
								prev := strings.TrimSpace(strings.TrimSuffix(rest, suffix))
								if base, ok := resolveRemoteRef(prev); ok {
									return finalize(base), nil
								}
								break
							}
						}
					}
				}
				break
			}
		}
	}

	// 3. Default remote's default branch.
	remotes, err := Remotes(ctx, root)
	if err != nil || len(remotes) == 0 {
		return BranchBaseRef{}, nil
	}
	defaultRemote := remotes[0].Name
	for _, r := range remotes {
		if r.Name == "origin" {
			defaultRemote = "origin"
			break
		}
	}
	if out, err := outputCommand(ctx, root, "symbolic-ref", "--quiet", "refs/remotes/"+defaultRemote+"/HEAD"); err == nil {
		if base, ok := resolveRemoteRef(gitLines(out)); ok {
			return finalize(base), nil
		}
	}
	for _, cand := range []string{"main", "master"} {
		if base, ok := resolveRemoteRef("refs/remotes/" + defaultRemote + "/" + cand); ok {
			return finalize(base), nil
		}
	}
	return BranchBaseRef{}, nil
}

func commitID(id string) bool {
	// Only accept complete SHA-1 or SHA-256 object names, never options,
	// symbolic refs that can move, or revision expressions.
	return (len(id) == 40 || len(id) == 64) && strings.Trim(id, "0123456789abcdef") == ""
}

// CommitFiles compares one parent with the selected commit. A root commit
// has an empty parent and is compared against the empty tree.
func CommitFiles(ctx context.Context, root, hash, parent string) ([]Change, error) {
	if root == "" || !commitID(hash) || parent != "" && !commitID(parent) {
		return nil, errors.New(loc.GitInvalidCommit())
	}
	args := []string{"diff-tree", "-r", "-z", "--no-commit-id", "--relative", "--name-status",
		"--no-ext-diff", "--no-textconv", "--ignore-submodules=all", "--find-renames"}
	if parent == "" {
		args = append(args, "--root")
	} else {
		args = append(args, parent)
	}
	out, err := outputCommand(ctx, root, append(args, hash, "--", ".")...)
	if err != nil {
		return nil, err
	}
	var files []Change
	for data := string(out); data != ""; {
		status, rest, ok := strings.Cut(data, "\x00")
		if !ok || status == "" {
			return nil, errors.New(loc.GitParseCommitFilesFailed())
		}
		change := Change{Status: status[:1]}
		if change.Status == "R" || change.Status == "C" {
			change.OldPath, rest, _ = strings.Cut(rest, "\x00")
		}
		change.Path, data, _ = strings.Cut(rest, "\x00")
		if validPath(change.Path) && (change.OldPath == "" || validPath(change.OldPath)) {
			files = append(files, change)
		}
	}
	return files, nil
}

// CompareCommit reads both sides from the object database. Neither a
// checkout, an index update nor a local edit changes the comparison.
func CompareCommit(ctx context.Context, root, hash, parent string, ch Change) (before, after string, err error) {
	if root == "" || !commitID(hash) || parent != "" && !commitID(parent) || parent == "" && ch.Status != "A" {
		return "", "", errors.New(loc.GitInvalidCommit())
	}
	if !validPath(ch.Path) || ch.OldPath != "" && !validPath(ch.OldPath) {
		return "", "", errors.New(loc.GitInvalidPath())
	}
	if ch.Status != "A" {
		path := ch.Path
		if ch.OldPath != "" {
			path = ch.OldPath
		}
		before, err = blob(ctx, root, parent+":./"+path)
		if err != nil {
			return "", "", err
		}
	}
	if ch.Status != "D" {
		after, err = blob(ctx, root, hash+":./"+ch.Path)
	}
	return before, after, err
}

// CommitPreviewBytes reads the raw bytes for a non-text change in a commit:
// the commit's blob when present, or the parent's blob for a deletion.
func CommitPreviewBytes(ctx context.Context, root, hash, parent string, ch Change) ([]byte, error) {
	if root == "" || !commitID(hash) || parent != "" && !commitID(parent) || parent == "" && ch.Status != "A" {
		return nil, errors.New(loc.GitInvalidCommit())
	}
	if !validPath(ch.Path) || ch.OldPath != "" && !validPath(ch.OldPath) {
		return nil, errors.New(loc.GitInvalidPath())
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if ch.Status == "D" {
		path := ch.Path
		if ch.OldPath != "" {
			path = ch.OldPath
		}
		return blobBytes(ctx, root, parent+":./"+path, false)
	}
	return blobBytes(ctx, root, hash+":./"+ch.Path, false)
}

// ReadCommitDetails reads the commit message body and diff summary counts
// against parent. When parent is empty, Git compares against the first parent
// (or the empty tree for a root commit).
func ReadCommitDetails(ctx context.Context, root, hash, parent string) (CommitDetails, error) {
	if root == "" || !commitID(hash) || parent != "" && !commitID(parent) {
		return CommitDetails{}, errors.New(loc.GitInvalidCommit())
	}
	args := []string{"diff-tree", "-r", "-z", "--no-commit-id", "--numstat",
		"--no-ext-diff", "--no-textconv", "--ignore-submodules=all", "--find-renames"}
	if parent == "" {
		args = append(args, "--root", "-m", "--first-parent")
	} else {
		args = append(args, parent)
	}
	statOut, err := outputCommand(ctx, root, append(args, hash)...)
	if err != nil {
		return CommitDetails{}, err
	}
	files, insertions, deletions := parseNumstatZ(string(statOut))
	bodyOut, err := outputCommand(ctx, root, "log", "-1", "--no-patch", "--no-color",
		"--no-notes", "--no-show-signature", "--encoding=UTF-8", "--format=%b", hash)
	if err != nil {
		return CommitDetails{}, err
	}
	body := strings.TrimSpace(strings.ReplaceAll(string(bodyOut), "\r\n", "\n"))
	return CommitDetails{
		Body:       body,
		Files:      files,
		Insertions: insertions,
		Deletions:  deletions,
	}, nil
}

func parseNumstatZ(data string) (files, insertions, deletions int) {
	for data != "" {
		entry, rest, ok := strings.Cut(data, "\x00")
		if !ok {
			break
		}
		data = rest
		if entry == "" {
			continue
		}
		addStr, tail, ok := strings.Cut(entry, "\t")
		if !ok {
			continue
		}
		delStr, path, ok := strings.Cut(tail, "\t")
		if !ok {
			continue
		}
		if path == "" {
			// Under -z, rename/copy records emit an empty path after the second tab
			// followed by NUL-terminated old and new paths.
			_, data, _ = strings.Cut(data, "\x00")
			_, data, _ = strings.Cut(data, "\x00")
		}
		files++
		if addStr != "-" {
			if n, err := strconv.Atoi(addStr); err == nil && n > 0 {
				insertions += n
			}
		}
		if delStr != "-" {
			if n, err := strconv.Atoi(delStr); err == nil && n > 0 {
				deletions += n
			}
		}
	}
	return files, insertions, deletions
}

// ResolveRemoteCommitLink maps the repository's configured remotes and commit
// hash to a safe HTTPS commit URL on a recognized Git hosting provider.
func ResolveRemoteCommitLink(remotes []Remote, refs []string, hash string) RemoteCommitLink {
	if len(remotes) == 0 || !commitID(hash) {
		return RemoteCommitLink{}
	}
	tried := make(map[string]bool, len(remotes))
	tryName := func(name string) (RemoteCommitLink, bool) {
		if name == "" || tried[name] {
			return RemoteCommitLink{}, false
		}
		tried[name] = true
		for _, r := range remotes {
			if r.Name == name {
				if link := parseRemoteCommitURL(r.URL, hash); link.URL != "" {
					return link, true
				}
				return RemoteCommitLink{}, false
			}
		}
		return RemoteCommitLink{}, false
	}
	for _, ref := range refs {
		if name, _, ok := strings.Cut(ref, "/"); ok {
			if link, found := tryName(name); found {
				return link
			}
		}
	}
	if link, found := tryName("origin"); found {
		return link
	}
	for _, r := range remotes {
		if link, found := tryName(r.Name); found {
			return link
		}
	}
	return RemoteCommitLink{}
}

func parseRemoteCommitURL(rawURL, hash string) RemoteCommitLink {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || strings.ContainsAny(rawURL, "\r\n") {
		return RemoteCommitLink{}
	}
	var rawHost, rawPath string
	switch {
	case strings.HasPrefix(rawURL, "https://"),
		strings.HasPrefix(rawURL, "http://"),
		strings.HasPrefix(rawURL, "ssh://"),
		strings.HasPrefix(rawURL, "git://"):
		u, err := url.Parse(rawURL)
		if err != nil || u.Host == "" {
			return RemoteCommitLink{}
		}
		rawHost, rawPath = u.Host, u.Path
	default:
		hostPart, pathPart, ok := strings.Cut(rawURL, ":")
		if !ok || hostPart == "" || filepath.VolumeName(rawURL) != "" ||
			strings.ContainsAny(hostPart, "/\\") ||
			strings.HasPrefix(pathPart, ":") || strings.HasPrefix(pathPart, "//") {
			return RemoteCommitLink{}
		}
		if _, afterAt, hasAt := strings.Cut(hostPart, "@"); hasAt {
			hostPart = afterAt
		}
		rawHost, rawPath = hostPart, pathPart
	}
	host := strings.ToLower(strings.TrimSpace(rawHost))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "" || strings.ContainsAny(host, "/\\@ \t") {
		return RemoteCommitLink{}
	}
	cleaned := strings.Trim(rawPath, "/")
	cleaned = strings.TrimSuffix(cleaned, ".git")
	cleaned = strings.Trim(cleaned, "/")
	if cleaned == "" {
		return RemoteCommitLink{}
	}
	parts := strings.Split(cleaned, "/")
	escaped := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, " \t\r\n") {
			return RemoteCommitLink{}
		}
		escaped = append(escaped, url.PathEscape(part))
	}
	if len(escaped) < 2 {
		return RemoteCommitLink{}
	}
	repoPath := strings.Join(escaped, "/")
	switch {
	case host == "github.com":
		if len(escaped) != 2 {
			return RemoteCommitLink{}
		}
		return RemoteCommitLink{Provider: "GitHub", URL: "https://github.com/" + repoPath + "/commit/" + hash}
	case host == "gitlab.com" || strings.HasPrefix(host, "gitlab."):
		return RemoteCommitLink{Provider: "GitLab", URL: "https://" + host + "/" + repoPath + "/-/commit/" + hash}
	case host == "gitee.com":
		if len(escaped) != 2 {
			return RemoteCommitLink{}
		}
		return RemoteCommitLink{Provider: "Gitee", URL: "https://gitee.com/" + repoPath + "/commit/" + hash}
	case host == "bitbucket.org":
		if len(escaped) != 2 {
			return RemoteCommitLink{}
		}
		return RemoteCommitLink{Provider: "Bitbucket", URL: "https://bitbucket.org/" + repoPath + "/commits/" + hash}
	case host == "codeberg.org":
		if len(escaped) != 2 {
			return RemoteCommitLink{}
		}
		return RemoteCommitLink{Provider: "Codeberg", URL: "https://codeberg.org/" + repoPath + "/commit/" + hash}
	default:
		return RemoteCommitLink{}
	}
}

// ResolveRemoteIssueURL derives a safe HTTPS issue or PR URL from a resolved
// remote commit link and an all-digit issue number.
func ResolveRemoteIssueURL(link RemoteCommitLink, number string) string {
	if link.URL == "" || number == "" || strings.Trim(number, "0123456789") != "" {
		return ""
	}
	for _, sep := range []string{"/-/commit/", "/commits/", "/commit/"} {
		if base, _, ok := strings.Cut(link.URL, sep); ok && base != "" {
			if sep == "/-/commit/" {
				return base + "/-/issues/" + number
			}
			return base + "/issues/" + number
		}
	}
	return ""
}
