package app

import (
	"context"
	"net/http"
	"path"
	"reflect"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mte/internal/gitview"
	"mte/internal/loc"
)

const (
	historyPage    = 100
	historyNearEnd = 10
)

type timelineKind int

const (
	commitRow timelineKind = iota
	folderRow
	fileRow
	noteRow
)

// A comparison always names two immutable revisions. Only the root commit
// has no parent. All its child rows carry the same outgoing graph lanes.
type timelineRevision struct {
	commit     *gitview.Commit
	parent     string
	graph      *gitGraphRow
	scope      gitview.HistoryScope
	headBranch string
	upstream   string
	detached   bool
}

type timelineNode struct {
	*timelineRevision
	kind       timelineKind
	key, label string
	notice     func() string
	change     gitview.Change
	folders    []*timelineNode
	files      *ui.Signal[[]*timelineNode] // filled lazily for expanded commits
}

// Keep subjects and paths verbatim. Resolve notices in the current language
// even for rows retained across many history refreshes.
func (n *timelineNode) title() string {
	if n.notice != nil {
		return n.notice()
	}
	if n.kind == commitRow && n.label == "" {
		return loc.GitNoSubject()
	}
	return n.label
}

func (n *timelineNode) children() []*timelineNode {
	if n.kind == commitRow {
		return n.files.Get()
	}
	return n.folders
}

func newCommitRow(rev *timelineRevision) *timelineNode {
	c := rev.commit
	loading := &timelineNode{timelineRevision: rev, key: c.Hash + ":loading", kind: noteRow, notice: loc.GitReadingChanges}
	return &timelineNode{timelineRevision: rev, key: c.Hash, kind: commitRow,
		label: c.Subject, files: ui.NewSignalFunc([]*timelineNode{loading}, nil)}
}

func commitTree(rev *timelineRevision, changes []gitview.Change) ([]*timelineNode, []string) {
	var expand []string
	prefix := rev.commit.Hash + "/"
	rows := gitFileTree(changes, func(dir, label string, children []*timelineNode) *timelineNode {
		key := prefix + dir + "/"
		expand = append(expand, key)
		return &timelineNode{timelineRevision: rev, kind: folderRow, key: key, label: label,
			change: gitview.Change{Path: dir}, folders: children}
	}, func(ch gitview.Change) *timelineNode {
		return &timelineNode{timelineRevision: rev, kind: fileRow, key: prefix + ch.Path, label: path.Base(ch.Path), change: ch}
	})
	return rows, expand
}

type commitDetailKey struct {
	root, hash, parent string
}

type timelineCommitDetail struct {
	loaded  bool
	ok      bool
	details gitview.CommitDetails
}

type commitAvatarEntry struct {
	loaded bool
	src    ui.ImageSource
}

type commitCardCache struct {
	details       map[commitDetailKey]timelineCommitDetail
	detailInFly   map[commitDetailKey]bool
	detailWaiters map[commitDetailKey][]func(timelineCommitDetail)
	remotes       map[string][]gitview.Remote
	remoteInFly   map[string]bool
	remoteWaiters map[string][]func([]gitview.Remote)
	avatars       map[string]commitAvatarEntry
	avatarInFly   map[string]bool
	avatarWaiters map[string][]func(commitAvatarEntry)
	avatarClient  *http.Client
}

func (c *commitCardCache) detail(key commitDetailKey) timelineCommitDetail {
	if c.details == nil {
		return timelineCommitDetail{}
	}
	return c.details[key]
}

const (
	commitDetailCacheMax = 64
	commitRemoteCacheMax = 8
	commitAvatarCacheMax = 128
	commitBodyCacheMax   = 4 << 10
)

func (c *commitCardCache) cacheDetail(key commitDetailKey, detail timelineCommitDetail) {
	if c.details == nil {
		c.details = make(map[commitDetailKey]timelineCommitDetail)
	}
	if len(c.details) >= commitDetailCacheMax {
		clear(c.details)
	}
	if len(detail.details.Body) > commitBodyCacheMax {
		cut := commitBodyCacheMax
		for cut > 0 && (detail.details.Body[cut]&0xc0) == 0x80 {
			cut--
		}
		detail.details.Body = detail.details.Body[:cut] + "…"
	}
	c.details[key] = detail
}

func (c *commitCardCache) finishDetail(key commitDetailKey, detail timelineCommitDetail) {
	delete(c.detailInFly, key)
	if detail.ok {
		c.cacheDetail(key, detail)
	}
	waiters := c.detailWaiters[key]
	delete(c.detailWaiters, key)
	for _, fn := range waiters {
		fn(detail)
	}
}

func (c *commitCardCache) addDetailWaiter(key commitDetailKey, fn func(timelineCommitDetail)) {
	if c.detailWaiters == nil {
		c.detailWaiters = make(map[commitDetailKey][]func(timelineCommitDetail))
	}
	c.detailWaiters[key] = append(c.detailWaiters[key], fn)
}

func (c *commitCardCache) remotesFor(root string) ([]gitview.Remote, bool) {
	if c.remotes == nil {
		return nil, false
	}
	remotes, ok := c.remotes[root]
	return remotes, ok
}

func (c *commitCardCache) cacheRemotes(root string, remotes []gitview.Remote) {
	if c.remotes == nil {
		c.remotes = make(map[string][]gitview.Remote)
	}
	if len(c.remotes) >= commitRemoteCacheMax {
		clear(c.remotes)
	}
	c.remotes[root] = remotes
}

func (c *commitCardCache) finishRemotes(root string, remotes []gitview.Remote, ok bool) {
	delete(c.remoteInFly, root)
	if ok {
		c.cacheRemotes(root, remotes)
	}
	waiters := c.remoteWaiters[root]
	delete(c.remoteWaiters, root)
	if ok {
		for _, fn := range waiters {
			fn(remotes)
		}
	}
}

func (c *commitCardCache) addRemoteWaiter(root string, fn func([]gitview.Remote)) {
	if c.remoteWaiters == nil {
		c.remoteWaiters = make(map[string][]func([]gitview.Remote))
	}
	c.remoteWaiters[root] = append(c.remoteWaiters[root], fn)
}

func (c *commitCardCache) invalidateRemotes(root string) {
	if c.remotes == nil {
		return
	}
	delete(c.remotes, root)
}

func (c *commitCardCache) avatar(key string) commitAvatarEntry {
	if c.avatars == nil {
		return commitAvatarEntry{}
	}
	return c.avatars[key]
}

func (c *commitCardCache) finishAvatar(key string, entry commitAvatarEntry) {
	delete(c.avatarInFly, key)
	if c.avatars == nil {
		c.avatars = make(map[string]commitAvatarEntry)
	}
	if len(c.avatars) >= commitAvatarCacheMax {
		clear(c.avatars)
	}
	c.avatars[key] = entry
	waiters := c.avatarWaiters[key]
	delete(c.avatarWaiters, key)
	for _, fn := range waiters {
		fn(entry)
	}
}

func (c *commitCardCache) addAvatarWaiter(key string, fn func(commitAvatarEntry)) {
	if c.avatarWaiters == nil {
		c.avatarWaiters = make(map[string][]func(commitAvatarEntry))
	}
	c.avatarWaiters[key] = append(c.avatarWaiters[key], fn)
}

type timelineHoverTarget struct {
	node       *timelineNode
	el         ui.Element
	place      ui.Placement
	pointerX   float32
	hasPointer bool
}

type gitTimeline struct {
	app                *app
	status             func() *gitview.Status
	statusPeek         func() *gitview.Status
	root               string
	limit              *ui.Signal[int]
	reload             *ui.Signal[int]
	rows               *ui.Signal[[]*timelineNode]
	selected           *ui.Signal[string]
	message            *ui.Signal[func() string]
	expanded           *ui.Set[string]
	detailExpanded     *ui.Set[string]
	detailSelectedFile *ui.Signal[string]
	splitMode          *ui.Memo[bool]
	activeCommit       *ui.Memo[*timelineNode]
	listSize           ui.Reader[ui.Size]
	tree               *ui.TreeElement[*timelineNode, string]
	hoverPlace         *ui.Memo[ui.Placement]
	hovered            *ui.Signal[timelineHoverTarget]
	hoverRowNode       *timelineNode
	hoverRowEl         ui.Element
	hoverPointerX      float32
	hoverPointerValid  bool
	hoverInCard        bool
	hoverPrefetchStop  func()
	hoverOpenStop      func()
	hoverCloseStop     func()
	hoverFollowStop    func()
	more               bool
	loadedLimit        int
	scrollToTopOnNext  bool
	baseRef            gitview.BranchBaseRef
}

func (a *app) newTimeline() *gitTimeline {
	return &gitTimeline{
		app:                a,
		status:             a.git.Get,
		statusPeek:         a.git.Peek,
		root:               a.gitRoot(),
		limit:              ui.NewSignal(historyPage),
		reload:             ui.NewSignal(0),
		rows:               ui.NewSignalFunc([]*timelineNode{}, nil),
		selected:           ui.NewSignal(""),
		message:            ui.NewSignalFunc[func() string](nil, nil),
		expanded:           ui.NewSet[string](),
		detailExpanded:     ui.NewSet[string](),
		detailSelectedFile: ui.NewSignal(""),
		hovered:            ui.NewSignal(timelineHoverTarget{}),
	}
}

func (t *gitTimeline) refresh() {
	if t.app.scm.running.Peek() != "" {
		return
	}
	t.scrollToTopOnNext = true
	t.reload.Update(func(n int) int { return n + 1 })
	t.app.refreshGitInteractive()
}

func (t *gitTimeline) isSplit() bool {
	return t.splitMode != nil && t.splitMode.Get()
}

func (t *gitTimeline) peekSplit() bool {
	return t.splitMode != nil && t.splitMode.Peek()
}

func (t *gitTimeline) cancelHoverTimers() {
	if t.hoverPrefetchStop != nil {
		t.hoverPrefetchStop()
		t.hoverPrefetchStop = nil
	}
	if t.hoverOpenStop != nil {
		t.hoverOpenStop()
		t.hoverOpenStop = nil
	}
	if t.hoverCloseStop != nil {
		t.hoverCloseStop()
		t.hoverCloseStop = nil
	}
	if t.hoverFollowStop != nil {
		t.hoverFollowStop()
		t.hoverFollowStop = nil
	}
}

func (t *gitTimeline) closeHover() {
	t.cancelHoverTimers()
	t.hoverRowNode = nil
	t.hoverRowEl = ui.Element{}
	t.hoverInCard = false
	if t.hovered != nil && t.hovered.Peek().node != nil {
		t.hovered.Set(timelineHoverTarget{})
	}
}

type timelineTopInfo struct {
	topHash  string
	headHash string
	headRefs []string
}

func timelineSnapshot(rows []*timelineNode) timelineTopInfo {
	var info timelineTopInfo
	for _, row := range rows {
		if row.kind != commitRow || row.commit == nil {
			continue
		}
		if info.topHash == "" {
			info.topHash = row.commit.Hash
		}
		if row.commit.Head {
			info.headHash = row.commit.Hash
			info.headRefs = row.commit.Refs
			break
		}
	}
	return info
}

func commitsSnapshot(commits []gitview.Commit) (info timelineTopInfo, headIdx int) {
	headIdx = -1
	for i := range commits {
		c := &commits[i]
		if info.topHash == "" {
			info.topHash = c.Hash
		}
		if c.Head {
			info.headHash = c.Hash
			info.headRefs = c.Refs
			headIdx = i
			break
		}
	}
	return info, headIdx
}

func (t *gitTimeline) watch() {
	type query struct {
		root   string
		status *gitview.Status
		scope  gitview.HistoryScope
		limit  int
		reload int
	}
	queryEqual := func(a, b query) bool {
		return a.root == b.root && a.status == b.status && a.scope.Equal(b.scope) && a.limit == b.limit && a.reload == b.reload
	}
	c := ui.Current()
	ui.WatchFunc(func() query {
		return query{t.app.activeGitRoot(), t.app.git.Get(), t.app.scm.historyScope.Get(), t.limit.Get(), t.reload.Get()}
	}, func(q, prev query) {
		if q.root != prev.root {
			// Restore the saved per-repository scope when switching repositories
			// (or on initial repo discovery when a restored scope exists), and
			// reset pagination while keeping current rows until history loads.
			reset := false
			if prev.root != "" {
				t.more = false
				t.loadedLimit = 0
				if saved := t.app.historyScopeFor(q.root); !q.scope.Equal(saved) {
					t.app.scm.historyScope.Set(saved)
					reset = true
				}
				if q.limit != historyPage {
					t.limit.Set(historyPage)
					reset = true
				}
			} else if q.root != "" && q.scope.Mode == gitview.HistoryAuto {
				if saved := t.app.historyScopeFor(q.root); saved.Mode != gitview.HistoryAuto {
					t.app.scm.historyScope.Set(saved)
					reset = true
				}
			}
			if reset {
				return
			}
		}
		if q.status == nil {
			t.more = false
			t.loadedLimit = 0
			t.baseRef = gitview.BranchBaseRef{}
			return
		}
		if !q.scope.Equal(prev.scope) && prev.status != nil && q.root == t.root {
			t.rows.Set(nil)
			t.expanded.Clear()
			t.detailExpanded.Clear()
			t.selected.Set("")
			t.detailSelectedFile.Set("")
			t.more = false
			t.loadedLimit = 0
		}
		if len(t.rows.Peek()) == 0 && t.message.Peek() == nil {
			t.message.Set(loc.GitReadingHistory)
		}
		scope := context.Background()
		if q.root != t.app.root.Peek() {
			scope = gitview.AtRoot(scope)
		}
		ctx, cancel := context.WithCancel(scope)
		ctx = t.app.gitContext(ctx)
		ui.OnCleanup(cancel)
		go func() {
			commits, more, err := gitview.HistoryFor(ctx, q.root, q.scope, q.limit)
			if ctx.Err() != nil {
				return
			}
			baseRef, _ := gitview.BranchBase(ctx, q.root, q.status)
			if ctx.Err() != nil {
				return
			}
			graph := buildGitGraph(commits)
			c.Post(func() {
				if ctx.Err() != nil || q.root != t.app.gitRoot() {
					return
				}
				// If every explicitly selected ref was deleted since the last
				// session, fall back cleanly to Auto rather than showing an empty graph.
				if err == nil && len(commits) == 0 && q.scope.Mode == gitview.HistoryRefs && q.scope.Equal(t.app.scm.historyScope.Peek()) {
					t.app.setHistoryScopeFor(q.root, gitview.HistoryScope{Mode: gitview.HistoryAuto})
					return
				}
				switched := q.root != t.root
				scopeChanged := !switched && !q.scope.Equal(prev.scope)
				isLoadMore := !switched && q.scope.Equal(prev.scope) && q.limit > prev.limit && prev.limit > 0
				prevRows := t.rows.Peek()
				hadRows := len(prevRows) > 0
				prevInfo := timelineSnapshot(prevRows)
				wasAtTop := false
				if t.tree != nil {
					first, _ := t.tree.Visible()
					wasAtTop = first == 0
				}
				forceTop := t.scrollToTopOnNext
				t.scrollToTopOnNext = false
				t.root = q.root
				t.loadedLimit = q.limit
				t.baseRef = baseRef
				if switched {
					t.expanded.Clear()
					t.detailExpanded.Clear()
					t.selected.Set("")
					t.detailSelectedFile.Set("")
					t.closeHover()
					clear(t.app.commitCards.details)
					t.app.commitCards.invalidateRemotes(q.root)
				}
				switch {
				case err != nil:
					t.message.Set(func() string { return loc.GitHistoryFailed(err.Error()) })
				case len(commits) == 0:
					t.message.Set(loc.GitNoCommits)
				default:
					t.message.Set(nil)
				}
				t.apply(commits, graph, q.scope, q.status, more, !switched)
				if len(commits) > 0 {
					t.app.prefetchCommitHoverData(q.root, "", "")
				}
				if len(commits) > 0 && t.tree != nil {
					nextInfo, headIdx := commitsSnapshot(commits)
					headChanged := hadRows && nextInfo.headHash != "" && nextInfo.headHash != prevInfo.headHash
					headRefsChanged := hadRows && nextInfo.headHash != "" && nextInfo.headHash == prevInfo.headHash && !slices.Equal(nextInfo.headRefs, prevInfo.headRefs)
					topChanged := hadRows && nextInfo.topHash != "" && nextInfo.topHash != prevInfo.topHash
					switch {
					case switched || scopeChanged || !hadRows || forceTop:
						t.tree.ScrollTo(0, s.Start)
					case !isLoadMore && (headChanged || headRefsChanged):
						if headIdx > 2 {
							if idx := t.index(nextInfo.headHash); idx >= 0 {
								t.tree.ScrollTo(idx, s.Start)
							} else {
								t.tree.ScrollTo(0, s.Start)
							}
						} else {
							t.tree.ScrollTo(0, s.Start)
						}
					case !isLoadMore && topChanged && wasAtTop:
						t.tree.ScrollTo(0, s.Start)
					}
				}
			})
		}()
	}, queryEqual)

	// Observe expansion (and the selected commit in split layout) rather than
	// clicks, so keyboard navigation, disclosure actions, and mouse clicks all
	// fetch the same set of commits.
	ui.WatchFunc(func() []*timelineNode {
		var open []*timelineNode
		var active *timelineNode
		if t.isSplit() && t.activeCommit != nil {
			active = t.activeCommit.Get()
		}
		for _, row := range t.rows.Get() {
			if row.kind == commitRow && (t.expanded.Has(row.key) || row == active) {
				open = append(open, row)
			}
		}
		return open
	}, func(open, _ []*timelineNode) {
		root := t.root
		if root == "" || root != t.app.gitRoot() {
			return
		}
		scope := context.Background()
		if root != t.app.root.Peek() {
			scope = gitview.AtRoot(scope)
		}
		ctx, cancel := context.WithCancel(scope)
		ctx = t.app.gitContext(ctx)
		ui.OnCleanup(cancel)
		var pending []*timelineNode
		for _, row := range open {
			files := row.files.Peek()
			if len(files) > 0 && files[0].kind == noteRow && files[0].key == row.key+":loading" {
				pending = append(pending, row)
			}
		}
		if len(pending) == 0 {
			return
		}
		go func() {
			for _, row := range pending {
				files, err := gitview.CommitFiles(ctx, root, row.key, row.parent)
				if ctx.Err() != nil {
					return
				}
				nodes, expand := commitTree(row.timelineRevision, files)
				if len(nodes) == 0 {
					notice := loc.GitNoCommitFiles
					if err != nil {
						notice = func() string { return loc.GitCommitFilesFailed(err.Error()) }
					}
					nodes = []*timelineNode{{timelineRevision: row.timelineRevision, kind: noteRow, key: row.key + ":info", notice: notice}}
				}
				c.Post(func() {
					if ctx.Err() != nil || root != t.root {
						return
					}
					for _, key := range expand {
						t.expanded.Add(key)
						t.detailExpanded.Add(key)
					}
					row.files.Set(nodes)
				})
			}
		}()
	}, slices.Equal)
}

// Reuse unchanged rows and their file trees across status refreshes and
// pagination, so a save does not collapse the comparison being read.
func (t *gitTimeline) update(commits []gitview.Commit, graph []gitGraphRow, more bool) {
	t.apply(commits, graph, t.app.scm.historyScope.Peek(), t.statusPeek(), more, true)
}

func (t *gitTimeline) apply(commits []gitview.Commit, graph []gitGraphRow, scope gitview.HistoryScope, status *gitview.Status, more, reuse bool) {
	t.more = more
	var prior map[string]*timelineNode
	if reuse {
		prior = make(map[string]*timelineNode)
		for _, n := range t.rows.Peek() {
			prior[n.key] = n
		}
	}
	rows := make([]*timelineNode, 0, len(commits))
	for i := range commits {
		c := &commits[i]
		rev := &timelineRevision{commit: c, graph: &graph[i], scope: scope}
		if status != nil {
			if c.Head {
				rev.headBranch = status.Branch
				rev.detached = status.Detached
			}
			if status.Upstream != "" && (c.Head || slices.Contains(c.RemoteBranches, status.Upstream)) {
				rev.upstream = status.Upstream
			}
		}
		if len(c.Parents) != 0 {
			rev.parent = c.Parents[0]
		}
		var reuseFiles *ui.Signal[[]*timelineNode]
		if old := prior[c.Hash]; old != nil {
			if slices.Contains(c.Parents, old.parent) {
				rev.parent = old.parent
			}
			if reflect.DeepEqual(old.timelineRevision, rev) {
				rows = append(rows, old)
				continue
			}
			if old.parent == rev.parent && reflect.DeepEqual(old.graph, rev.graph) {
				reuseFiles = old.files
			}
		}
		row := newCommitRow(rev)
		if reuseFiles != nil {
			row.files = reuseFiles
		}
		rows = append(rows, row)
	}
	t.rows.Set(rows)
}

func (t *gitTimeline) compareParent(n *timelineNode, parent string) {
	if t.root != t.app.gitRoot() {
		return
	}
	rows := slices.Clone(t.rows.Peek())
	for i, row := range rows {
		if row.key == n.key {
			if parent != row.parent {
				rev := *row.timelineRevision
				rev.parent = parent
				rows[i] = newCommitRow(&rev)
				t.rows.Set(rows)
			}
			t.selected.Set(n.key)
			if !t.peekSplit() {
				t.expanded.Add(n.key)
			}
			return
		}
	}
}
