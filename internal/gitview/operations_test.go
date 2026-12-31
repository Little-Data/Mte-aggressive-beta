package gitview

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestBranchCommitRemoteStashTagWorktreeOperations(t *testing.T) {
	root, git, write := repository(t)
	write("a.txt", "one\n")
	git("add", ".")
	git("commit", "-m", "initial")

	// Commit amend & undo.
	write("a.txt", "two\n")
	git("add", ".")
	git("commit", "-m", "second")
	if msg, err := LastCommitMessage(t.Context(), root); err != nil || msg != "second" {
		t.Fatalf("LastCommitMessage = %q, %v", msg, err)
	}
	if err := CommitAmend(t.Context(), root, "second amended"); err != nil {
		t.Fatal(err)
	}
	if msg, err := LastCommitMessage(t.Context(), root); err != nil || msg != "second amended" {
		t.Fatalf("after CommitAmend: %q, %v", msg, err)
	}
	if err := UndoLastCommit(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	if msg, err := LastCommitMessage(t.Context(), root); err != nil || msg != "initial" {
		t.Fatalf("after UndoLastCommit: %q, %v", msg, err)
	}
	git("commit", "-m", "second restored")

	// Branch create, rename, merge, delete.
	if err := Switch(t.Context(), root, "feat", true); err != nil {
		t.Fatal(err)
	}
	if err := RenameBranch(t.Context(), root, "feature"); err != nil {
		t.Fatal(err)
	}
	write("b.txt", "feature\n")
	git("add", ".")
	git("commit", "-m", "feature commit")
	if err := Switch(t.Context(), root, "main", false); err != nil {
		t.Fatal(err)
	}
	if err := MergeBranch(t.Context(), root, "feature"); err != nil {
		t.Fatal(err)
	}
	if err := DeleteBranch(t.Context(), root, "feature"); err != nil {
		t.Fatal(err)
	}
	branches, err := Branches(t.Context(), root)
	if err != nil || slices.Contains(branches, "feature") {
		t.Fatalf("deleted branch still present: %v %v", branches, err)
	}

	// Remote add & remove.
	if err := AddRemote(t.Context(), root, "upstream", "https://example.invalid/repo.git"); err != nil {
		t.Fatal(err)
	}
	remotes, err := Remotes(t.Context(), root)
	if err != nil || len(remotes) != 1 || remotes[0].Name != "upstream" {
		t.Fatalf("Remotes = %+v, %v", remotes, err)
	}
	if err := RemoveRemote(t.Context(), root, "upstream"); err != nil {
		t.Fatal(err)
	}
	if remotes, err := Remotes(t.Context(), root); err != nil || len(remotes) != 0 {
		t.Fatalf("after RemoveRemote = %+v, %v", remotes, err)
	}

	// Stash push (including untracked), apply, drop, pop.
	write("untracked.txt", "temp\n")
	if err := StashPush(t.Context(), root, "wip", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "untracked.txt")); !os.IsNotExist(err) {
		t.Fatalf("untracked file was not stashed: %v", err)
	}
	stashes, err := Stashes(t.Context(), root)
	if err != nil || len(stashes) != 1 || stashes[0].Ref != "stash@{0}" {
		t.Fatalf("Stashes = %+v, %v", stashes, err)
	}
	if err := StashApply(t.Context(), root, stashes[0].Ref); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "untracked.txt")); err != nil {
		t.Fatalf("StashApply did not restore file: %v", err)
	}
	if err := StashDrop(t.Context(), root, stashes[0].Ref); err != nil {
		t.Fatal(err)
	}
	if stashes, err := Stashes(t.Context(), root); err != nil || len(stashes) != 0 {
		t.Fatalf("after StashDrop = %+v, %v", stashes, err)
	}
	if err := StashPush(t.Context(), root, "wip2", true); err != nil {
		t.Fatal(err)
	}
	if err := StashPop(t.Context(), root, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "untracked.txt")); err != nil {
		t.Fatalf("StashPop did not restore file: %v", err)
	}
	_ = os.Remove(filepath.Join(root, "untracked.txt"))

	// Tags create & delete.
	if err := CreateTag(t.Context(), root, "v1.0.0"); err != nil {
		t.Fatal(err)
	}
	tags, err := Tags(t.Context(), root)
	if err != nil || !slices.Contains(tags, "v1.0.0") {
		t.Fatalf("Tags = %v, %v", tags, err)
	}
	if err := DeleteTag(t.Context(), root, "v1.0.0"); err != nil {
		t.Fatal(err)
	}
	if tags, err := Tags(t.Context(), root); err != nil || slices.Contains(tags, "v1.0.0") {
		t.Fatalf("after DeleteTag = %v, %v", tags, err)
	}

	// Worktree add, list, remove, prune.
	wt := filepath.Join(t.TempDir(), "wt-one")
	if err := AddWorktree(t.Context(), root, wt, "wt-branch"); err != nil {
		t.Fatal(err)
	}
	wts, err := Worktrees(t.Context(), root)
	if err != nil || len(wts) != 2 {
		t.Fatalf("Worktrees = %+v, %v", wts, err)
	}
	if err := RemoveWorktree(t.Context(), root, wt); err != nil {
		t.Fatal(err)
	}
	if err := PruneWorktrees(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	if wts, err := Worktrees(t.Context(), root); err != nil || len(wts) != 1 {
		t.Fatalf("after RemoveWorktree = %+v, %v", wts, err)
	}

	// CheckoutRefs includes local branches, remote branches (with ahead/behind) and tags.
	bare := t.TempDir()
	git("init", "--bare", bare)
	git("remote", "add", "origin", bare)
	git("push", "-u", "origin", "main")
	write("ahead.txt", "ahead\n")
	git("add", ".")
	git("commit", "-m", "ahead commit")
	git("tag", "v2.0.0")
	refs, err := CheckoutRefs(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	var sawLocal, sawRemote, sawTag bool
	for _, r := range refs {
		switch {
		case r.Kind == RefLocalBranch && r.Name == "main":
			sawLocal = true
			if !r.Head || r.Ahead != 1 || r.Behind != 0 || r.Hash == "" || r.Author == "" || r.Subject != "ahead commit" || r.Date.IsZero() {
				t.Fatalf("unexpected local ref info: %+v", r)
			}
		case r.Kind == RefRemoteBranch && r.Name == "origin/main":
			sawRemote = true
		case r.Kind == RefTag && r.Name == "v2.0.0":
			sawTag = true
		}
	}
	if !sawLocal || !sawRemote || !sawTag {
		t.Fatalf("missing refs: local=%v remote=%v tag=%v refs=%+v", sawLocal, sawRemote, sawTag, refs)
	}
	if err := SwitchTag(t.Context(), root, "v2.0.0"); err != nil {
		t.Fatal(err)
	}
	if err := SwitchRemote(t.Context(), root, "origin/main"); err != nil {
		t.Fatal(err)
	}
}

func TestAddToGitignore(t *testing.T) {
	root, _, write := repository(t)
	write("tmp/debug.log", "hello\n")

	added, err := AddToGitignore(t.Context(), root, "tmp/debug.log")
	if err != nil || !added {
		t.Fatalf("AddToGitignore first add = (%v, %v), want (true, nil)", added, err)
	}
	got, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "/tmp/debug.log\n" {
		t.Fatalf("unexpected .gitignore content: %q", string(got))
	}

	// Duplicate entry is a no-op.
	added, err = AddToGitignore(t.Context(), root, "tmp/debug.log")
	if err != nil || added {
		t.Fatalf("AddToGitignore duplicate = (%v, %v), want (false, nil)", added, err)
	}

	// Preserves CRLF line endings and appends missing trailing newline.
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("/a.log\r\n/b.log"), 0o644); err != nil {
		t.Fatal(err)
	}
	added, err = AddToGitignore(t.Context(), root, "c.log")
	if err != nil || !added {
		t.Fatalf("AddToGitignore CRLF add = (%v, %v), want (true, nil)", added, err)
	}
	got, err = os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "/a.log\r\n/b.log\r\n/c.log\r\n" {
		t.Fatalf("unexpected CRLF .gitignore content: %q", string(got))
	}

	// Rejects .gitignore itself and invalid traversal paths.
	if _, err := AddToGitignore(t.Context(), root, ".gitignore"); err == nil {
		t.Fatal("expected error adding .gitignore to itself")
	}
	if _, err := AddToGitignore(t.Context(), root, "../outside.txt"); err == nil {
		t.Fatal("expected error for path outside repo")
	}
}

func TestTimelineCommitOperationsAndHelpers(t *testing.T) {
	root, git, write := repository(t)
	write("base.txt", "base\n")
	git("add", ".")
	git("commit", "-m", "base subject", "-m", "base body line")
	baseHash, err := ResolveCommit(t.Context(), root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	git("switch", "-c", "topic")
	write("topic.txt", "from topic\n")
	git("add", ".")
	git("commit", "-m", "topic change", "-m", "topic details")
	topicHash, err := ResolveCommit(t.Context(), root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	if err := CreateTagAt(t.Context(), root, "v0.1-base", baseHash); err != nil {
		t.Fatalf("CreateTagAt: %v", err)
	}
	gotBase, err := ResolveCommit(t.Context(), root, "refs/tags/v0.1-base")
	if err != nil || gotBase != baseHash {
		t.Fatalf("ResolveCommit tag = (%q, %v), want %q", gotBase, err, baseHash)
	}

	msg, err := CommitMessage(t.Context(), root, topicHash)
	if err != nil || msg != "topic change\n\ntopic details" {
		t.Fatalf("CommitMessage = (%q, %v)", msg, err)
	}

	git("switch", "main")
	write("main.txt", "on main\n")
	git("add", ".")
	git("commit", "-m", "main change")
	mainHash, err := ResolveCommit(t.Context(), root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	mb, err := MergeBase(t.Context(), root, mainHash, topicHash)
	if err != nil || mb != baseHash {
		t.Fatalf("MergeBase = (%q, %v), want %q", mb, err, baseHash)
	}

	// History exposes typed refs (local branches and tags).
	commits, _, err := History(t.Context(), root, true, 10)
	if err != nil {
		t.Fatal(err)
	}
	var sawTopic, sawTag bool
	for _, c := range commits {
		if c.Hash == topicHash && slices.Contains(c.LocalBranches, "topic") {
			sawTopic = true
		}
		if c.Hash == baseHash && slices.Contains(c.Tags, "v0.1-base") {
			sawTag = true
		}
	}
	if !sawTopic || !sawTag {
		t.Fatalf("typed commit refs missing: topic=%v tag=%v commits=%+v", sawTopic, sawTag, commits)
	}

	// CherryPick applies topicHash onto main.
	if err := CherryPick(t.Context(), root, topicHash, 0); err != nil {
		t.Fatalf("CherryPick: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "topic.txt"))
	if err != nil || string(data) != "from topic\n" {
		t.Fatalf("CherryPick did not apply topic.txt: %q, %v", string(data), err)
	}
}

func TestBranchBaseResolution(t *testing.T) {
	root, git, write := repository(t)
	write("a.txt", "v1\n")
	git("add", ".")
	git("commit", "-m", "initial")

	bare := t.TempDir()
	git("init", "--bare", bare)
	git("remote", "add", "origin", bare)
	git("push", "-u", "origin", "main")
	originMainHash, err := ResolveCommit(t.Context(), root, "refs/remotes/origin/main")
	if err != nil {
		t.Fatal(err)
	}

	// On main whose upstream is origin/main, merge base ref is empty (same as upstream).
	stMain, err := Read(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	base, err := BranchBase(t.Context(), root, &stMain)
	if err != nil || base.Hash != "" {
		t.Fatalf("BranchBase on main = (%+v, %v), want empty", base, err)
	}

	// Feature branch created from main without upstream resolves origin/main as merge base.
	git("switch", "-c", "feat/work")
	write("feat.txt", "work\n")
	git("add", ".")
	git("commit", "-m", "feat work")
	stFeat, err := Read(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	base, err = BranchBase(t.Context(), root, &stFeat)
	if err != nil || base.Name != "origin/main" || base.Hash != originMainHash {
		t.Fatalf("BranchBase on feat/work = (%+v, %v), want origin/main@%s", base, err, originMainHash)
	}

	// Even after publishing feat/work to origin/feat/work, merge base remains origin/main.
	git("push", "-u", "origin", "feat/work")
	stFeatPub, err := Read(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	base, err = BranchBase(t.Context(), root, &stFeatPub)
	if err != nil || base.Name != "origin/main" || base.Hash != originMainHash {
		t.Fatalf("BranchBase on published feat/work = (%+v, %v), want origin/main@%s", base, err, originMainHash)
	}

	// Detached HEAD has no merge base ref.
	git("switch", "--detach", "HEAD")
	stDetached, err := Read(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	base, err = BranchBase(t.Context(), root, &stDetached)
	if err != nil || base.Hash != "" {
		t.Fatalf("BranchBase on detached HEAD = (%+v, %v), want empty", base, err)
	}
}

func TestCompareRangeFilesThreeDotSemantics(t *testing.T) {
	root, git, write := repository(t)
	write("base.txt", "v1\n")
	git("add", ".")
	git("commit", "-m", "ancestor")
	ancestorHash, err := ResolveCommit(t.Context(), root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	write("main.txt", "main-only\n")
	git("add", ".")
	git("commit", "-m", "main tip")
	mainHash, err := ResolveCommit(t.Context(), root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	// Comparing main tip against its own ancestor yields no changes (merge-base == ancestor).
	effectiveBase, files, err := CompareRangeFiles(t.Context(), root, mainHash, ancestorHash)
	if err != nil || effectiveBase != ancestorHash || len(files) != 0 {
		t.Fatalf("CompareRangeFiles(main, ancestor) = (%q, %+v, %v), want (%q, empty, nil)", effectiveBase, files, err, ancestorHash)
	}

	// Diverged branch returns only changes introduced on the branch since merge-base, not main's changes.
	git("switch", "-c", "topic", ancestorHash)
	write("topic.txt", "topic-only\n")
	git("add", ".")
	git("commit", "-m", "topic tip")
	topicHash, err := ResolveCommit(t.Context(), root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	effectiveBase, files, err = CompareRangeFiles(t.Context(), root, mainHash, topicHash)
	if err != nil || effectiveBase != ancestorHash || len(files) != 1 || files[0].Path != "topic.txt" {
		t.Fatalf("CompareRangeFiles(main, topic) = (%q, %+v, %v), want (%q, [topic.txt], nil)", effectiveBase, files, err, ancestorHash)
	}
}
