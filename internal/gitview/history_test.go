package gitview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestHistoryGraphAndMerge(t *testing.T) {
	dir, git, write := repository(t)
	ctx := t.Context()
	for _, all := range []bool{false, true} {
		if log, more, err := History(ctx, dir, all, 1); err != nil || more || len(log) != 0 {
			t.Fatalf("unborn HEAD: %+v %v %v", log, more, err)
		}
	}
	git("commit", "--allow-empty", "-m", "base")
	git("switch", "-c", "topic/本地")
	write("feature", "feature")
	git("add", ".")
	git("commit", "-m", "feature")
	git("switch", "main")
	write("main", "main")
	git("add", ".")
	git("commit", "-m", "main")
	git("merge", "--no-ff", "-m", "合并, feature", "topic/本地")
	git("tag", "-a", "v1,2", "-m", "version")
	git("update-ref", "refs/remotes/origin/main", "HEAD")
	git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	log, more, err := History(ctx, dir, false, 4)
	if err != nil || more || len(log) != 4 {
		t.Fatalf("history: %+v %v %v", log, more, err)
	}
	merge := log[0]
	if !merge.Head || merge.Subject != "合并, feature" || merge.Author != "MTE tests" || merge.AuthorEmail != "test@example.invalid" || merge.Date.IsZero() || len(merge.Parents) != 2 {
		t.Fatalf("merge metadata: %+v", merge)
	}
	if len(merge.Refs) != 3 || !merge.HasRemote || merge.Refs[0] != "main" ||
		!slices.Contains(merge.Refs, "origin/main") || !slices.Contains(merge.Refs, "v1,2") {
		t.Fatalf("merge refs: %v", merge.Refs)
	}
	if log[3].Subject != "base" || len(log[3].Parents) != 0 ||
		!slices.Equal(log[1].Parents, []string{log[3].Hash}) || !slices.Equal(log[2].Parents, log[1].Parents) {
		t.Fatalf("parent graph: %+v", log)
	}
	for i, path := range []string{"feature", "main"} {
		parent := merge.Parents[i]
		files, err := CommitFiles(ctx, dir, merge.Hash, parent)
		if err != nil || !slices.Equal(files, []Change{{Path: path, Status: "A"}}) {
			t.Fatalf("merge parent %d: %+v %v", i, files, err)
		}
		before, after, err := CompareCommit(ctx, dir, merge.Hash, parent, files[0])
		if err != nil || before != "" || after != path {
			t.Fatalf("merge diff: %q -> %q %v", before, after, err)
		}
	}
	if first, more, err := History(ctx, dir, true, 1); err != nil || !more || len(first) != 1 ||
		first[0].Hash != merge.Hash || !slices.Equal(first[0].Parents, merge.Parents) {
		t.Fatalf("first page: %+v %v %v", first, more, err)
	}
}

func TestHistoryAllAndDetached(t *testing.T) {
	dir, git, _ := repository(t)
	ctx := t.Context()
	git("commit", "--allow-empty", "-m", "first")
	git("switch", "--detach")
	git("commit", "--allow-empty", "-m", "remote")
	git("update-ref", "refs/remotes/upstream/test", "HEAD")
	git("switch", "--detach", "main")
	git("commit", "--allow-empty", "-m", "tag")
	git("tag", "v1")
	git("switch", "--detach", "main")
	git("commit", "--allow-empty", "-m", "detached")
	log, more, err := History(ctx, dir, false, 10)
	if err != nil || more || len(log) != 2 || !log[0].Head || log[0].Subject != "detached" {
		t.Fatalf("detached: %+v %v %v", log, more, err)
	}
	all, more, err := History(ctx, dir, true, 10)
	if err != nil || more || len(all) != 4 {
		t.Fatalf("all refs: %+v %v %v", all, more, err)
	}
	want := map[string]string{"remote": "upstream/test", "tag": "v1", "first": "main"}
	for _, c := range all {
		if c.Head != (c.Subject == "detached") || !c.Head && !slices.Contains(c.Refs, want[c.Subject]) {
			t.Fatalf("unexpected refs: %+v", c)
		}
	}
}

func TestHistoryForScopes(t *testing.T) {
	dir, git, _ := repository(t)
	ctx := t.Context()
	git("commit", "--allow-empty", "-m", "base")
	git("tag", "v1.0")
	git("switch", "-c", "feat/a")
	git("commit", "--allow-empty", "-m", "feat a")
	git("switch", "main")
	git("switch", "-c", "side")
	git("commit", "--allow-empty", "-m", "side only")
	git("switch", "main")
	git("commit", "--allow-empty", "-m", "local main")
	// Simulate an upstream branch with an incoming commit that main has not pulled yet.
	git("remote", "add", "origin", "https://example.invalid/repo.git")
	git("switch", "--detach", "HEAD^")
	git("commit", "--allow-empty", "-m", "remote incoming")
	git("update-ref", "refs/remotes/origin/main", "HEAD")
	git("switch", "main")
	git("branch", "--set-upstream-to=origin/main", "main")

	subjects := func(commits []Commit) []string {
		out := make([]string, len(commits))
		for i, c := range commits {
			out[i] = c.Subject
		}
		return out
	}

	// HistoryAuto walks HEAD + upstream, excluding unrelated branches.
	auto, more, err := HistoryFor(ctx, dir, HistoryScope{Mode: HistoryAuto}, 20)
	if err != nil || more {
		t.Fatalf("auto history: %+v %v %v", auto, more, err)
	}
	gotAuto := subjects(auto)
	if !slices.Contains(gotAuto, "local main") || !slices.Contains(gotAuto, "remote incoming") || !slices.Contains(gotAuto, "base") {
		t.Fatalf("auto missing HEAD or upstream commits: %v", gotAuto)
	}
	if slices.Contains(gotAuto, "side only") || slices.Contains(gotAuto, "feat a") {
		t.Fatalf("auto leaked unrelated branch commits: %v", gotAuto)
	}

	// HistoryRefs walks only the explicitly selected refs, ignoring missing/invalid/prefix collisions.
	selected, more, err := HistoryFor(ctx, dir, HistoryScope{
		Mode: HistoryRefs,
		Refs: []string{"refs/heads/side", "refs/tags/v1.0", "refs/heads/feat", "refs/heads/missing", "--all"},
	}, 20)
	if err != nil || more {
		t.Fatalf("refs history: %+v %v %v", selected, more, err)
	}
	gotSel := subjects(selected)
	if !slices.Equal(gotSel, []string{"side only", "base"}) {
		t.Fatalf("selected refs = %v, want [side only base]", gotSel)
	}

	// Selecting only missing or invalid refs returns an empty slice cleanly without error.
	empty, more, err := HistoryFor(ctx, dir, HistoryScope{Mode: HistoryRefs, Refs: []string{"refs/heads/nope", "HEAD"}}, 20)
	if err != nil || more || len(empty) != 0 {
		t.Fatalf("missing refs = %+v %v %v", empty, more, err)
	}
}

func TestCommitFilesAndHistoricalText(t *testing.T) {
	dir, git, write := repository(t)
	ctx := t.Context()
	root := filepath.Join(dir, "src")
	name := "-文件 [a]"
	if runtime.GOOS != "windows" {
		name += "\n2"
	}
	write("src/"+name, "original\n")
	write("src/gone", "deleted")
	write("src/edit", "base")
	write("outside", "external")
	git("add", ".")
	git("commit", "-m", "base")
	git("mv", "src/"+name, "src/moved")
	git("mv", "outside", "src/incoming")
	git("rm", "src/gone")
	write("src/edit", "history")
	git("commit", "-am", "changes")
	write("src/edit", "staged")
	git("add", ".")
	write("src/edit", "working tree")
	if err := os.Remove(filepath.Join(root, "moved")); err != nil {
		t.Fatal(err)
	}
	log, _, err := History(ctx, root, false, 5)
	if err != nil || len(log) != 2 {
		t.Fatalf("log: %+v %v", log, err)
	}
	for i, want := range []map[Change][2]string{
		{
			{Path: "moved", OldPath: name, Status: "R"}: {"original\n", "original\n"},
			{Path: "gone", Status: "D"}:                 {"deleted", ""},
			{Path: "edit", Status: "M"}:                 {"base", "history"},
			{Path: "incoming", Status: "A"}:             {"", "external"},
		},
		{
			{Path: name, Status: "A"}:   {"", "original\n"},
			{Path: "gone", Status: "A"}: {"", "deleted"},
			{Path: "edit", Status: "A"}: {"", "base"},
		},
	} {
		hash, parent := log[i].Hash, ""
		if i == 0 {
			parent = log[1].Hash
		}
		files, err := CommitFiles(ctx, root, hash, parent)
		if err != nil || len(files) != len(want) {
			t.Fatalf("files %d: %+v %v", i, files, err)
		}
		for _, ch := range files {
			pair, ok := want[ch]
			before, after, err := CompareCommit(ctx, root, hash, parent, ch)
			if err != nil || !ok || before != pair[0] || after != pair[1] {
				t.Fatalf("change %+v: %q -> %q %v", ch, before, after, err)
			}
			delete(want, ch)
		}
	}
}

func TestHistoryValidationAndLimits(t *testing.T) {
	dir, git, write := repository(t)
	ctx := t.Context()
	if _, _, err := History(ctx, t.TempDir(), true, 1); !errors.Is(err, ErrNotRepository) {
		t.Fatalf("non-repository: %v", err)
	}
	if _, _, err := History(ctx, dir, true, 0); err == nil {
		t.Fatal("accepted invalid page size")
	}
	write("regular", "normal")
	write("large", strings.Repeat("x", maxBytes+1))
	write("binary", "abc\x00")
	git("add", ".")
	git("commit", "-m", "base")
	log, _, err := History(ctx, dir, false, 1)
	if err != nil || len(log) != 1 {
		t.Fatalf("log: %+v %v", log, err)
	}
	hash := log[0].Hash
	for _, invalid := range []string{"--all", "HEAD", hash + "^", hash[:8], "0x" + hash[2:]} {
		if _, err := CommitFiles(ctx, dir, hash, invalid); err == nil {
			t.Errorf("accepted parent %q", invalid)
		}
		if _, _, err := CompareCommit(ctx, dir, invalid, "", Change{Status: "A", Path: "regular"}); err == nil {
			t.Errorf("accepted revision %q", invalid)
		}
	}
	for _, path := range []string{"../outside", "/absolute", ".git/config", "binary", "large"} {
		if _, _, err := CompareCommit(ctx, dir, hash, "", Change{Status: "A", Path: path}); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := History(cancelled, dir, true, 1); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := CommitFiles(cancelled, dir, hash, ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, _, err := CompareCommit(cancelled, dir, hash, "", Change{Status: "A", Path: "large"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestCommitPreviewBytes(t *testing.T) {
	dir, git, write := repository(t)
	ctx := t.Context()
	v1 := "\x89PNG\r\n\x1a\n\x00v1\xff"
	v2 := "\x89PNG\r\n\x1a\n\x00v2\xff"
	gone := "\x89PNG\r\n\x1a\n\x00gone\xff"

	write("img.png", v1)
	write("gone.png", gone)
	git("add", ".")
	git("commit", "-m", "first")

	write("img.png", v2)
	git("rm", "gone.png")
	git("commit", "-am", "second")

	// Local working-tree deletion must not affect historical previews.
	if err := os.Remove(filepath.Join(dir, "img.png")); err != nil {
		t.Fatal(err)
	}

	log, _, err := History(ctx, dir, false, 2)
	if err != nil || len(log) != 2 {
		t.Fatalf("history: %+v %v", log, err)
	}
	second, first := log[0], log[1]

	if got, err := CommitPreviewBytes(ctx, dir, first.Hash, "", Change{Path: "img.png", Status: "A"}); err != nil || string(got) != v1 {
		t.Fatalf("root add: got %q, %v; want %q", got, err, v1)
	}
	if got, err := CommitPreviewBytes(ctx, dir, second.Hash, first.Hash, Change{Path: "img.png", Status: "M"}); err != nil || string(got) != v2 {
		t.Fatalf("second mod: got %q, %v; want %q", got, err, v2)
	}
	if got, err := CommitPreviewBytes(ctx, dir, second.Hash, first.Hash, Change{Path: "gone.png", Status: "D"}); err != nil || string(got) != gone {
		t.Fatalf("second del: got %q, %v; want %q", got, err, gone)
	}
	if _, err := CommitPreviewBytes(ctx, dir, "HEAD", "", Change{Path: "img.png", Status: "A"}); err == nil {
		t.Fatal("accepted symbolic revision")
	}
	if _, err := CommitPreviewBytes(ctx, dir, first.Hash, "", Change{Path: "gone.png", Status: "D"}); err == nil {
		t.Fatal("accepted deletion without parent")
	}
}

func TestReadCommitDetails(t *testing.T) {
	dir, git, write := repository(t)
	ctx := t.Context()

	write("a.txt", "line1\nline2\nline3\n")
	write("bin.dat", "\x00\x01\x02")
	git("add", ".")
	git("commit", "-m", "initial", "-m", "first line of body\nsecond line of body")

	write("a.txt", "line1\nchanged\nline3\nadded\n")
	git("mv", "bin.dat", "bin-moved.dat")
	git("add", ".")
	git("commit", "-m", "update and rename")

	git("commit", "--allow-empty", "-m", "empty commit")

	log, _, err := History(ctx, dir, false, 5)
	if err != nil || len(log) != 3 {
		t.Fatalf("history: %+v %v", log, err)
	}
	empty, second, first := log[0], log[1], log[2]

	d1, err := ReadCommitDetails(ctx, dir, first.Hash, "")
	if err != nil {
		t.Fatalf("root details: %v", err)
	}
	if d1.Files != 2 || d1.Insertions != 3 || d1.Deletions != 0 || d1.Body != "first line of body\nsecond line of body" {
		t.Fatalf("root details = %+v", d1)
	}

	d2, err := ReadCommitDetails(ctx, dir, second.Hash, first.Hash)
	if err != nil {
		t.Fatalf("second details: %v", err)
	}
	if d2.Files != 2 || d2.Insertions != 2 || d2.Deletions != 1 || d2.Body != "" {
		t.Fatalf("second details = %+v", d2)
	}

	// Empty parent on a non-root commit compares against its first parent (used by git blame).
	d2Auto, err := ReadCommitDetails(ctx, dir, second.Hash, "")
	if err != nil {
		t.Fatalf("second auto-parent details: %v", err)
	}
	if d2Auto != d2 {
		t.Fatalf("second auto-parent details = %+v, want %+v", d2Auto, d2)
	}

	d3, err := ReadCommitDetails(ctx, dir, empty.Hash, second.Hash)
	if err != nil {
		t.Fatalf("empty details: %v", err)
	}
	if d3.Files != 0 || d3.Insertions != 0 || d3.Deletions != 0 || d3.Body != "" {
		t.Fatalf("empty details = %+v", d3)
	}

	if _, err := ReadCommitDetails(ctx, dir, "HEAD", ""); err == nil {
		t.Fatal("accepted symbolic revision")
	}
}

func TestResolveRemoteCommitLink(t *testing.T) {
	const sha = "0eb91f22b46fb37d03ff3ec7d1d2bb6736b883a8"
	cases := []struct {
		name    string
		remotes []Remote
		refs    []string
		hash    string
		want    RemoteCommitLink
	}{
		{
			name:    "github https strips .git and credentials",
			remotes: []Remote{{Name: "origin", URL: "https://token@github.com/Open-Mte/mte.git"}},
			hash:    sha,
			want:    RemoteCommitLink{Provider: "GitHub", URL: "https://github.com/Open-Mte/mte/commit/" + sha},
		},
		{
			name:    "github scp ssh",
			remotes: []Remote{{Name: "origin", URL: "git@github.com:Open-Mte/mte.git"}},
			hash:    sha,
			want:    RemoteCommitLink{Provider: "GitHub", URL: "https://github.com/Open-Mte/mte/commit/" + sha},
		},
		{
			name:    "github ssh url with port",
			remotes: []Remote{{Name: "origin", URL: "ssh://git@github.com:22/Open-Mte/mte"}},
			hash:    sha,
			want:    RemoteCommitLink{Provider: "GitHub", URL: "https://github.com/Open-Mte/mte/commit/" + sha},
		},
		{
			name:    "gitlab nested group",
			remotes: []Remote{{Name: "origin", URL: "git@gitlab.com:org/team/repo.git"}},
			hash:    sha,
			want:    RemoteCommitLink{Provider: "GitLab", URL: "https://gitlab.com/org/team/repo/-/commit/" + sha},
		},
		{
			name:    "gitee",
			remotes: []Remote{{Name: "origin", URL: "https://gitee.com/user/proj.git"}},
			hash:    sha,
			want:    RemoteCommitLink{Provider: "Gitee", URL: "https://gitee.com/user/proj/commit/" + sha},
		},
		{
			name:    "bitbucket",
			remotes: []Remote{{Name: "origin", URL: "git@bitbucket.org:team/app.git"}},
			hash:    sha,
			want:    RemoteCommitLink{Provider: "Bitbucket", URL: "https://bitbucket.org/team/app/commits/" + sha},
		},
		{
			name: "prefers remote matching commit ref over origin",
			remotes: []Remote{
				{Name: "origin", URL: "https://github.com/fork/mte.git"},
				{Name: "upstream", URL: "https://github.com/Open-Mte/mte.git"},
			},
			refs: []string{"main", "upstream/main"},
			hash: sha,
			want: RemoteCommitLink{Provider: "GitHub", URL: "https://github.com/Open-Mte/mte/commit/" + sha},
		},
		{
			name:    "ignores local paths and invalid hashes",
			remotes: []Remote{{Name: "origin", URL: "/tmp/local-bare.git"}},
			hash:    sha,
			want:    RemoteCommitLink{},
		},
		{
			name:    "rejects non-sha hash",
			remotes: []Remote{{Name: "origin", URL: "https://github.com/Open-Mte/mte.git"}},
			hash:    "HEAD",
			want:    RemoteCommitLink{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveRemoteCommitLink(tc.remotes, tc.refs, tc.hash); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
	if got := ResolveRemoteIssueURL(RemoteCommitLink{Provider: "GitHub", URL: "https://github.com/Open-Mte/mte/commit/" + sha}, "21"); got != "https://github.com/Open-Mte/mte/issues/21" {
		t.Fatalf("github issue URL = %q", got)
	}
	if got := ResolveRemoteIssueURL(RemoteCommitLink{Provider: "GitLab", URL: "https://gitlab.com/org/team/repo/-/commit/" + sha}, "9"); got != "https://gitlab.com/org/team/repo/-/issues/9" {
		t.Fatalf("gitlab issue URL = %q", got)
	}
	if got := ResolveRemoteIssueURL(RemoteCommitLink{Provider: "GitHub", URL: "https://github.com/Open-Mte/mte/commit/" + sha}, "abc"); got != "" {
		t.Fatalf("accepted non-numeric issue = %q", got)
	}
}

func TestHistoryDateOrderKeepsRecentHeadInFirstPage(t *testing.T) {
	dir, git, _ := repository(t)
	ctx := t.Context()
	commitAt := func(msg string, ts int64) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", "commit", "--allow-empty", "-m", msg)
		cmd.Dir = dir
		when := fmt.Sprintf("%d +0000", ts)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+when, "GIT_COMMITTER_DATE="+when)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("commit %q: %s %v", msg, out, err)
		}
	}

	commitAt("base", 1700000000)
	git("switch", "-c", "other")
	for i := range 12 {
		commitAt(fmt.Sprintf("other-%d", i), 1700000100+int64(i)*10)
	}
	git("switch", "main")
	// Slightly older than other-11: under --topo-order all 12 commits of "other"
	// would precede HEAD and push HEAD past limit=10. Under --date-order HEAD
	// stays right near the top of the first page.
	commitAt("recent-head", 1700000100+11*10-5)

	commits, more, err := HistoryFor(ctx, dir, HistoryScope{Mode: HistoryAll}, 10)
	if err != nil || !more || len(commits) != 10 {
		t.Fatalf("HistoryFor: len=%d more=%v err=%v", len(commits), more, err)
	}
	if !commits[1].Head || commits[1].Subject != "recent-head" {
		t.Fatalf("expected recent-head at index 1 under --date-order, got top=%q second=%q (head=%v)",
			commits[0].Subject, commits[1].Subject, commits[1].Head)
	}
}

func TestGitDirs(t *testing.T) {
	dir, git, _ := repository(t)
	ctx := t.Context()
	git("commit", "--allow-empty", "-m", "base")

	dirs, err := GitDirs(ctx, dir)
	if err != nil || len(dirs) != 1 {
		t.Fatalf("root GitDirs: %v %v", dirs, err)
	}

	sub := filepath.Join(dir, "nested", "dir")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	subDirs, err := GitDirs(ctx, sub)
	if err != nil || len(subDirs) != 1 {
		t.Fatalf("subfolder GitDirs: %v %v", subDirs, err)
	}

	wt := filepath.Join(t.TempDir(), "wt")
	git("worktree", "add", "-b", "wt-branch", wt)
	wtDirs, err := GitDirs(ctx, wt)
	if err != nil || len(wtDirs) != 2 {
		t.Fatalf("worktree GitDirs = %v, err=%v; want 2 distinct dirs (git-dir + common-dir)", wtDirs, err)
	}

	if _, err := GitDirs(ctx, t.TempDir()); !errors.Is(err, ErrNotRepository) {
		t.Fatalf("non-repo GitDirs err = %v, want ErrNotRepository", err)
	}
}
