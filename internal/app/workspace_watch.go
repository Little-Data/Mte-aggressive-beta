package app

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mte/internal/gitview"
	"mte/internal/workspace"
)

const (
	workspaceWatchDebounce = 150 * time.Millisecond
	workspaceWatchMaxDelay = 500 * time.Millisecond
)

type watchFilesFunc func(context.Context, string, mygo.FileWatchOptions) (*mygo.FileWatcher, error)

// defaultWatchFiles can be disabled in tests so unrelated UI tests do not
// mount live OS filesystem watchers (FSEvents/ReadDirectoryChangesW/inotify).
var defaultWatchFiles watchFilesFunc = mygo.WatchFiles

type workspaceWatchScope struct {
	root       string
	exclusions *workspace.Exclusions
}

func (a *app) watchWorkspace() {
	a.watchGitMetadata()
	c := ui.Current()
	ui.Watch(func() workspaceWatchScope {
		return workspaceWatchScope{root: a.root.Get(), exclusions: a.prefs.exclusions.Get()}
	}, func(scope, _ workspaceWatchScope) {
		if scope.root == "" {
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		var stopRetry func()
		ui.OnCleanup(func() {
			cancel()
			if stopRetry != nil {
				stopRetry()
			}
		})
		watch := a.watchFiles
		if watch == nil {
			watch = defaultWatchFiles
		}
		if watch == nil {
			return
		}
		opts := mygo.FileWatchOptions{
			Recursive: true,
			HintsOnly: true,
			Debounce:  workspaceWatchDebounce,
			MaxDelay:  workspaceWatchMaxDelay,
			Ignore: func(rel string, isDir bool) bool {
				if rel == "" || rel == "." {
					return false
				}
				return scope.exclusions.Hidden(rel, isDir)
			},
		}
		go func() {
			w, err := watch(ctx, scope.root, opts)
			if err != nil {
				if ctx.Err() == nil {
					msg := "workspace watch: " + err.Error()
					c.Post(func() {
						if ctx.Err() == nil && a.root.Peek() == scope.root {
							a.output.log(outputChannelApp, outputLevelWarning, msg)
						}
					})
				}
				return
			}
			defer w.Close()
			for {
				events, err := w.Next(ctx)
				if err != nil {
					if ctx.Err() == nil && !errors.Is(err, io.EOF) {
						msg := "workspace watch stopped: " + err.Error()
						c.Post(func() {
							if ctx.Err() == nil && a.root.Peek() == scope.root {
								a.output.log(outputChannelApp, outputLevelWarning, msg)
							}
						})
					}
					return
				}
				if len(events) == 0 {
					continue
				}
				c.Post(func() {
					if ctx.Err() != nil || a.root.Peek() != scope.root {
						return
					}
					a.handleWorkspaceEvents(ctx, scope.root, events, &stopRetry)
				})
			}
		}()
	})
}

func (a *app) handleWorkspaceEvents(ctx context.Context, root string, events []mygo.FileEvent, stopRetry *func()) {
	c := ui.Current()
	if a.files.busy {
		// Wait for in-app file operations to finish before refreshing the tree
		// so intermediate move/trash states are not flashed in the explorer.
		if *stopRetry != nil {
			(*stopRetry)()
		}
		*stopRetry = c.After(250*time.Millisecond, func() {
			*stopRetry = nil
			if ctx.Err() == nil && a.root.Peek() == root {
				a.handleWorkspaceEvents(ctx, root, events, stopRetry)
			}
		})
		return
	}
	a.treeRefresh.Update(func(n int) int { return n + 1 })
	if a.quick.open.Peek() {
		a.quick.loadIndex(root)
	}
	if a.pref(gitAutorefresh) == "true" && (a.git.Peek() != nil || a.hasVisibleGitView()) && !a.scm.dialogOpen() && a.scm.running.Peek() == "" {
		if a.staleRepositories() {
			a.scm.rescan()
		}
		a.readGit()
	}
	if a.disk.affectsOpenFiles(root, events) {
		a.disk.checkNow()
	}
	a.lsp.notifyWatchedFiles(root, events)
}

func (m *diskMonitor) affectsOpenFiles(root string, events []mygo.FileEvent) bool {
	if len(m.files) == 0 {
		return false
	}
	for _, ev := range events {
		dir := root
		if ev.Path != "" && ev.Path != "." {
			dir = filepath.Join(root, filepath.FromSlash(ev.Path))
		}
		for _, w := range m.files {
			if pathInside(w.doc.path, dir) {
				return true
			}
		}
	}
	return false
}

type gitMetadataWatchScope struct {
	workspaceRoot string
	gitRoot       string
	hasGit        bool
	autoRefresh   bool
}

func ignoreGitMetadataPath(rel string, isDir bool) bool {
	if rel == "" || rel == "." {
		return false
	}
	if isDir {
		return rel != "refs" && !strings.HasPrefix(rel, "refs/") && rel != "rebase-merge" && rel != "rebase-apply"
	}
	if strings.HasSuffix(rel, ".lock") {
		return true
	}
	if strings.HasPrefix(rel, "refs/") || strings.HasPrefix(rel, "rebase-merge/") || strings.HasPrefix(rel, "rebase-apply/") {
		return false
	}
	switch rel {
	case "HEAD", "index", "packed-refs", "config", "MERGE_HEAD", "REBASE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD":
		return false
	default:
		return true
	}
}

// Watch the active repository's Git metadata (HEAD, index, refs, packed-refs)
// separately from workspace exclusions so commits, pushes, pulls, and branch
// switches performed in the integrated or external terminal refresh the Git
// status and timeline without waiting for window refocus or manual refresh.
func (a *app) watchGitMetadata() {
	c := ui.Current()
	ui.Watch(func() gitMetadataWatchScope {
		return gitMetadataWatchScope{
			workspaceRoot: a.root.Get(),
			gitRoot:       a.activeGitRoot(),
			hasGit:        a.git.Get() != nil,
			autoRefresh:   a.prefs.get(gitAutorefresh, workspaceScope) == "true",
		}
	}, func(scope, _ gitMetadataWatchScope) {
		if scope.workspaceRoot == "" || scope.gitRoot == "" || !scope.hasGit || !scope.autoRefresh {
			return
		}
		watch := a.watchFiles
		if watch == nil {
			watch = defaultWatchFiles
		}
		if watch == nil {
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		ui.OnCleanup(cancel)
		gitCtx := a.gitContext(ctx)
		if scope.gitRoot != scope.workspaceRoot {
			gitCtx = gitview.AtRoot(gitCtx)
		}
		go func() {
			dirs, err := gitview.GitDirs(gitCtx, scope.gitRoot)
			if err != nil || ctx.Err() != nil || len(dirs) == 0 {
				return
			}
			opts := mygo.FileWatchOptions{
				Recursive: true,
				Debounce:  workspaceWatchDebounce,
				MaxDelay:  workspaceWatchMaxDelay,
				Ignore:    ignoreGitMetadataPath,
			}
			for _, dir := range dirs {
				go func(path string) {
					w, err := watch(ctx, path, opts)
					if err != nil {
						return
					}
					defer w.Close()
					for {
						events, err := w.Next(ctx)
						if err != nil {
							return
						}
						if len(events) == 0 {
							continue
						}
						c.Post(func() {
							if ctx.Err() != nil || a.root.Peek() != scope.workspaceRoot || a.gitRoot() != scope.gitRoot {
								return
							}
							if a.pref(gitAutorefresh) == "true" && (a.git.Peek() != nil || a.hasVisibleGitView()) && !a.scm.dialogOpen() && a.scm.running.Peek() == "" {
								a.readGit()
							}
						})
					}
				}(dir)
			}
		}()
	})
}
