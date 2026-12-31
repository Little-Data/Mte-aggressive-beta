package app

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"mte/internal/gitview"
	"mte/internal/loc"
)

func sortedStrings(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

func (t *gitTimeline) buildCommitContextMenu(m *ui.Menu, n *timelineNode) {
	a := t.app
	c := n.commit
	root := t.root
	g := t.statusPeek()
	busy := a.scm.running.Peek() != ""
	action := func(run func()) func() { return a.targetGitAction(root, run) }

	localBranches := sortedStrings(c.LocalBranches)
	remoteBranches := sortedStrings(c.RemoteBranches)
	tags := sortedStrings(c.Tags)

	m.Item(loc.GitOpenChanges()).OnClick(action(func() { t.openCommitChanges(n) }))
	if remotes, ok := a.commitCards.remotesFor(root); ok {
		if link := gitview.ResolveRemoteCommitLink(remotes, c.Refs, c.Hash); link.URL != "" && ui.SafeToOpen(link.URL) {
			url := link.URL
			m.Item(loc.GitOpenOnRemote(link.Provider)).OnClick(func() {
				ui.Current().OpenURL(url)
			})
		}
	}

	m.Separator()
	if len(localBranches) > 0 || len(remoteBranches) > 0 || len(tags) > 0 {
		m.Submenu(loc.GitCheckout(), func(sub *ui.Menu) {
			a.stylePopupMenu(sub)
			for _, branch := range localBranches {
				name := branch
				sub.Item(name).Disabled(busy).OnClick(action(func() {
					if cur := a.git.Peek(); cur != nil && !cur.Detached && cur.Branch == name {
						return
					}
					a.switchBranchAt(root, name, false)
				}))
			}
			if len(localBranches) > 0 && (len(remoteBranches) > 0 || len(tags) > 0) {
				sub.Separator()
			}
			for _, remoteBranch := range remoteBranches {
				name := remoteBranch
				sub.Item(name).Disabled(busy).OnClick(action(func() {
					a.updateBranchAt(root, loc.GitSwitchBranch(), func(ctx context.Context, dir string) error {
						return gitview.SwitchRemote(ctx, dir, name)
					})
				}))
			}
			if len(remoteBranches) > 0 && len(tags) > 0 {
				sub.Separator()
			}
			for _, tag := range tags {
				name := tag
				sub.Item(name).Disabled(busy).OnClick(action(func() {
					a.updateBranchAt(root, loc.GitSwitchBranch(), func(ctx context.Context, dir string) error {
						return gitview.SwitchTag(ctx, dir, name)
					})
				}))
			}
		})
	}
	m.Item(loc.GitCheckoutDetachedCommit()).Disabled(busy).OnClick(action(func() {
		a.updateBranchAt(root, loc.GitCheckoutDetachedCommit(), func(ctx context.Context, dir string) error {
			return gitview.CheckoutDetached(ctx, dir, c.Hash)
		})
	}))

	m.Separator()
	m.Item(loc.GitCreateMenu()).Disabled(busy).OnClick(action(func() {
		a.promptGit(gitPrompt{
			title:       loc.GitCreateBranch(),
			label:       loc.GitNewBranch(),
			placeholder: loc.GitBranchHint(),
			submit: func(name string) {
				a.updateBranchAt(root, loc.GitCreateBranch(), func(ctx context.Context, dir string) error {
					return gitview.CreateBranchFrom(ctx, dir, name, c.Hash)
				})
			},
		})
	}))
	if len(localBranches) > 0 || len(remoteBranches) > 0 {
		m.Submenu(loc.GitDeleteBranchSubmenu(), func(sub *ui.Menu) {
			a.stylePopupMenu(sub)
			for _, branch := range localBranches {
				name := branch
				sub.Item(name).Disabled(busy).OnClick(action(func() {
					if cur := a.git.Peek(); cur != nil && !cur.Detached && cur.Branch == name {
						a.notifyInfo("Git", loc.GitCannotDeleteActiveBranch())
						return
					}
					a.confirmDeleteLocalBranchAt(root, name)
				}))
			}
			if len(localBranches) > 0 && len(remoteBranches) > 0 {
				sub.Separator()
			}
			for _, remoteBranch := range remoteBranches {
				full := remoteBranch
				sub.Item(full).Disabled(busy).OnClick(action(func() {
					if cur := a.git.Peek(); cur != nil && !cur.Detached && cur.Upstream == full {
						a.notifyInfo("Git", loc.GitCannotDeleteActiveRemoteBranch())
						return
					}
					a.confirmDeleteRemoteBranchAt(root, full)
				}))
			}
		})
	}

	m.Separator()
	m.Item(loc.GitCreateTag()).Disabled(busy).OnClick(action(func() {
		a.promptGit(gitPrompt{
			title:       loc.GitCreateTagTitle(),
			label:       loc.GitCreateTagTitle(),
			placeholder: loc.GitCreateTagHint(),
			submit: func(name string) {
				a.runGitAt(root, loc.GitCreateTagTitle(), false, func(ctx context.Context, dir string) error {
					return gitview.CreateTagAt(ctx, dir, name, c.Hash)
				}, func() {
					a.notifySuccess("Git", loc.GitActionSucceeded(loc.GitCreateTagTitle()))
				})
			},
		})
	}))
	if len(tags) > 0 {
		m.Submenu(loc.GitDeleteTagSubmenu(), func(sub *ui.Menu) {
			a.stylePopupMenu(sub)
			for _, tag := range tags {
				name := tag
				sub.Item(name).Disabled(busy).OnClick(action(func() {
					a.confirmDeleteTagAt(root, name)
				}))
			}
		})
	}

	m.Separator()
	m.Item(loc.GitCherryPick()).Disabled(busy).OnClick(action(func() {
		mainline := 0
		if len(c.Parents) > 1 {
			mainline = 1
			if idx := slices.Index(c.Parents, n.parent); idx >= 0 {
				mainline = idx + 1
			}
		}
		a.updateBranchAt(root, loc.GitCherryPick(), func(ctx context.Context, dir string) error {
			return gitview.CherryPick(ctx, dir, c.Hash, mainline)
		})
	}))

	m.Separator()
	hasRemote := g != nil && !g.Detached && !g.Unborn && g.Upstream != ""
	hasMergeBase := t.baseRef.Hash != "" && t.baseRef.Name != ""
	m.Item(loc.GitCompareWithRemote()).Disabled(busy || !hasRemote).OnClick(action(func() {
		if g != nil && !g.Detached && g.Upstream != "" {
			t.compareCommitWithRemote(n, g.Upstream)
		}
	}))
	baseRef := t.baseRef
	m.Item(loc.GitCompareWithMergeBase()).Disabled(busy || !hasMergeBase).OnClick(action(func() {
		if baseRef.Hash != "" {
			t.compareCommitWithMergeBase(n, baseRef)
		}
	}))
	m.Item(loc.GitCompareAgainst()).Disabled(busy).OnClick(action(func() {
		t.compareCommitAgainst(n)
	}))

	m.Separator()
	m.Item(loc.GitCopyCommitHash()).OnClick(func() { ui.Current().WriteClipboard(c.Hash) })
	m.Item(loc.GitCopyCommitMessage()).OnClick(func() { t.copyCommitMessage(n) })
	if len(c.Parents) > 1 {
		m.Separator()
		t.parentOptions(m, n)
	}
}

func (a *app) confirmDeleteLocalBranchAt(root, branch string) {
	a.askGitAt(root, gitQuestion{
		title:  loc.GitDeleteBranchQuestion(branch),
		accept: loc.Delete(),
		run: func() {
			a.runGitAt(root, loc.GitDeleteBranch(), false, func(ctx context.Context, dir string) error {
				return gitview.DeleteBranch(ctx, dir, branch)
			}, func() {
				a.notifySuccess("Git", loc.GitActionSucceeded(loc.GitDeleteBranch()))
			})
		},
	})
}

func (a *app) confirmDeleteTagAt(root, tag string) {
	a.askGitAt(root, gitQuestion{
		title:  loc.GitDeleteTagQuestion(tag),
		accept: loc.Delete(),
		run: func() {
			a.runGitAt(root, loc.GitDeleteTag(), false, func(ctx context.Context, dir string) error {
				return gitview.DeleteTag(ctx, dir, tag)
			}, func() {
				a.notifySuccess("Git", loc.GitActionSucceeded(loc.GitDeleteTag()))
			})
		},
	})
}

func (a *app) confirmDeleteRemoteBranchAt(root, full string) {
	resolveAndAsk := func(remotes []gitview.Remote) {
		remote, branch := splitRemoteBranch(full, remotes)
		if remote == "" || branch == "" {
			return
		}
		a.askGitAt(root, gitQuestion{
			title:  loc.GitDeleteRemoteBranchQuestion(full),
			accept: loc.Delete(),
			run: func() {
				a.runGitAt(root, loc.GitDeleteRemoteBranch(), false, func(ctx context.Context, dir string) error {
					return gitview.DeleteRemoteBranch(ctx, dir, remote, branch)
				}, func() {
					a.notifySuccess("Git", loc.GitActionSucceeded(loc.GitDeleteRemoteBranch()))
				})
			},
		})
	}
	if remotes, ok := a.commitCards.remotesFor(root); ok {
		resolveAndAsk(remotes)
		return
	}
	var remotes []gitview.Remote
	a.readGitOp(root, loc.GitDeleteRemoteBranch(), func(ctx context.Context, dir string) error {
		var err error
		remotes, err = gitview.Remotes(ctx, dir)
		return err
	}, func() {
		resolveAndAsk(remotes)
	})
}

func splitRemoteBranch(full string, remotes []gitview.Remote) (remote, branch string) {
	for _, r := range remotes {
		if rest, ok := strings.CutPrefix(full, r.Name+"/"); ok && len(r.Name) > len(remote) {
			remote, branch = r.Name, rest
		}
	}
	if remote != "" {
		return remote, branch
	}
	remote, branch, _ = strings.Cut(full, "/")
	return remote, branch
}

func commitDisplayLabel(c *gitview.Commit) string {
	if c == nil {
		return ""
	}
	if len(c.LocalBranches) > 0 {
		return c.LocalBranches[0]
	}
	if len(c.RemoteBranches) > 0 {
		return c.RemoteBranches[0]
	}
	if len(c.Tags) > 0 {
		return c.Tags[0]
	}
	return shortCommitHash(c.Hash)
}

func (t *gitTimeline) openCommitChanges(n *timelineNode) {
	a := t.app
	root := t.root
	if root == "" || root != a.gitRoot() {
		return
	}
	c := n.commit
	t.selected.Set(n.key)
	if !t.peekSplit() {
		t.expanded.Add(n.key)
	}
	var files []gitview.Change
	a.readGitOp(root, loc.GitOpenChanges(), func(ctx context.Context, dir string) error {
		var err error
		files, err = gitview.CommitFiles(ctx, dir, c.Hash, n.parent)
		return err
	}, func() {
		if len(files) == 0 {
			a.notifyInfo("Git", loc.GitNoCommitFiles())
			return
		}
		short := shortCommitHash(c.Hash)
		title := loc.GitMultiDiffCommitTitle(short, n.title(), len(files))
		tooltip := short + " · " + n.title()
		a.openMultiDiffTab(newMultiDiffDoc(root, title, tooltip, n.parent, c, files))
	})
}

func (t *gitTimeline) compareCommitWithRemote(n *timelineNode, upstream string) {
	a := t.app
	root := t.root
	c := n.commit
	var remoteHash string
	a.readGitOp(root, loc.GitCompareWithRemote(), func(ctx context.Context, dir string) error {
		var err error
		remoteHash, err = gitview.ResolveCommit(ctx, dir, "refs/remotes/"+upstream)
		return err
	}, func() {
		a.openRevisionComparison(root, remoteHash, upstream, c.Hash, commitDisplayLabel(c))
	})
}

func (t *gitTimeline) compareCommitWithMergeBase(n *timelineNode, baseRef gitview.BranchBaseRef) {
	a := t.app
	root := t.root
	c := n.commit
	if baseRef.Hash == "" {
		a.notifyInfo("Git", loc.GitNoMergeBase())
		return
	}
	a.openRevisionComparison(root, baseRef.Hash, baseRef.Name, c.Hash, commitDisplayLabel(c))
}

func (t *gitTimeline) compareCommitAgainst(n *timelineNode) {
	a := t.app
	root := t.root
	c := n.commit
	var refs []gitview.RefInfo
	a.readGitOp(root, loc.GitCompareAgainst(), func(ctx context.Context, dir string) error {
		var err error
		refs, err = gitview.CheckoutRefs(ctx, dir)
		return err
	}, func() {
		if a.picker.Peek() != nil || a.quick.open.Peek() || a.prefs.open.Peek() {
			return
		}
		now := time.Now()
		items := make([]pickItem, 0, len(refs)+len(t.rows.Peek()))
		refLabels := make(map[string]string, len(refs))
		for _, ref := range refs {
			it := refPickItem(ref, now)
			items = append(items, it)
			refLabels[it.ID] = ref.Name
		}
		commitCount := 0
		for _, row := range t.rows.Peek() {
			if row.kind != commitRow || row.commit == nil || row.commit.Hash == c.Hash {
				continue
			}
			short := shortCommitHash(row.commit.Hash)
			id := "commit/" + row.commit.Hash
			items = append(items, pickItem{
				ID:       id,
				Title:    row.title(),
				Detail:   short,
				Subtitle: row.commit.Author,
				Group:    loc.GitRecentCommits(),
				Icon:     gitCommitIcon,
			})
			refLabels[id] = short
			commitCount++
			if commitCount >= 50 {
				break
			}
		}
		if len(items) == 0 {
			a.notifyInfo("Git", loc.GitNoCommits())
			return
		}
		a.pick(loc.GitCompareAgainstTitle(), items, func(id string) {
			label := refLabels[id]
			targetLabel := commitDisplayLabel(c)
			if hash, ok := strings.CutPrefix(id, "commit/"); ok {
				a.openRevisionComparison(root, hash, label, c.Hash, targetLabel)
				return
			}
			spec := refFullSpec(id)
			if spec == "" {
				return
			}
			var baseHash string
			a.readGitOp(root, loc.GitCompareAgainst(), func(ctx context.Context, dir string) error {
				var err error
				baseHash, err = gitview.ResolveCommit(ctx, dir, spec)
				return err
			}, func() {
				a.openRevisionComparison(root, baseHash, label, c.Hash, targetLabel)
			})
		})
	})
}

func (a *app) openRevisionComparison(root, baseHash, baseLabel, targetHash, targetLabel string) {
	if baseHash == "" || targetHash == "" {
		return
	}
	if baseHash == targetHash {
		a.notifyInfo("Git", loc.GitNoComparisonChangesBetween(baseLabel, targetLabel))
		return
	}
	var (
		effectiveBase string
		files         []gitview.Change
	)
	a.readGitOp(root, loc.GitCompareFilesTitle(baseLabel, targetLabel), func(ctx context.Context, dir string) error {
		var err error
		effectiveBase, files, err = gitview.CompareRangeFiles(ctx, dir, baseHash, targetHash)
		return err
	}, func() {
		if len(files) == 0 {
			a.notifyInfo("Git", loc.GitNoComparisonChangesBetween(baseLabel, targetLabel))
			return
		}
		commit := &gitview.Commit{
			Hash:    targetHash,
			Subject: baseLabel + " ↔ " + targetLabel,
		}
		title := loc.GitMultiDiffCompareTitle(baseLabel, targetLabel, len(files))
		tooltip := baseLabel + " ↔ " + targetLabel
		a.openMultiDiffTab(newMultiDiffDoc(root, title, tooltip, effectiveBase, commit, files))
	})
}

func (t *gitTimeline) copyCommitMessage(n *timelineNode) {
	a := t.app
	root := t.root
	c := n.commit
	uiCtx := ui.Current()
	if cached := a.commitCards.detail(commitDetailKey{root: root, hash: c.Hash, parent: n.parent}); cached.loaded && cached.ok {
		msg := c.Subject
		if cached.details.Body != "" {
			msg = c.Subject + "\n\n" + cached.details.Body
		}
		uiCtx.WriteClipboard(msg)
		return
	}
	if root == "" {
		uiCtx.WriteClipboard(c.Subject)
		return
	}
	var msg string
	a.readGitOp(root, loc.GitCopyCommitMessage(), func(ctx context.Context, dir string) error {
		var err error
		msg, err = gitview.CommitMessage(ctx, dir, c.Hash)
		return err
	}, func() {
		if msg == "" {
			msg = c.Subject
		}
		uiCtx.WriteClipboard(msg)
	})
}
