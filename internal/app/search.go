package app

import (
	"context"
	"errors"
	"maps"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
	"mte/internal/workspace"
)

const (
	resultLimit             = 300
	defaultSearchMaxResults = 20000
	maxSearchMaxResults     = 1000000
)

// A non-nil empty exclusion set disables files.exclude and search.exclude
// while keeping .git metadata protected.
var noSearchExclusions = &workspace.Exclusions{}

func (a *app) searchMaxResults() int {
	n, err := strconv.Atoi(a.prefs.get(searchMaxResults, workspaceScope))
	if err != nil || n < 0 {
		return defaultSearchMaxResults
	}
	return n
}

type searchQuery struct {
	text        string
	paths       bool
	quick       bool
	limit       int
	useExcludes bool
	options     workspace.SearchOptions
}

type searchRequest struct {
	searchQuery
	refresh  int
	versions map[*document]uint64
}

type searchBatch struct {
	hits               []workspace.ContentMatch
	message            string
	limit              int
	docVersions        map[string]uint64
	pending, truncated bool
	complete           bool
	cancel             context.CancelFunc // Only available while the search is pending.
}

func (q searchQuery) find(ctx context.Context, root string, buffers map[string]func() string) ([]workspace.ContentMatch, bool, error) {
	if q.paths {
		return workspace.SearchPathsWithOptions(ctx, root, q.text, q.options, resultLimit)
	}
	if q.quick {
		return workspace.SearchContentWithOptions(ctx, root, q.text, q.options, resultLimit, buffers)
	}
	limit := q.limit
	if limit <= 0 {
		limit = -1
	}
	return workspace.SearchWithOptions(ctx, root, q.text, q.options, limit, buffers)
}

// The sidebar and Quick Open share debounce, cancellation and live buffers.
// Each view owns its query and results, so switching modes cannot overwrite
// a search in the sidebar or apply a result from a disposed picker.
func watchSearch(a *app, root string, query func() searchQuery, show func(searchBatch)) {
	c := ui.Current()
	ui.WatchFunc(func() searchRequest {
		q := searchRequest{searchQuery: query(), refresh: a.refresh.Get()}
		useIgnore := a.prefs.get(searchUseIgnoreFiles, workspaceScope) == "true"
		useGlobal := a.prefs.get(searchUseGlobalIgnoreFiles, workspaceScope) == "true"
		smartCase := a.prefs.get(searchSmartCase, workspaceScope) == "true"
		if q.paths || q.quick {
			q.limit = resultLimit
			q.options.Exclusions = a.prefs.searchExclusions.Get()
			q.options.UseIgnoreFiles = useIgnore
			q.options.UseGlobalIgnoreFiles = useGlobal
		} else {
			q.limit = a.searchMaxResults()
			q.options.SmartCase = smartCase
			if q.useExcludes {
				q.options.Exclusions = a.prefs.searchExclusions.Get()
				q.options.UseIgnoreFiles = useIgnore
				q.options.UseGlobalIgnoreFiles = useGlobal
			} else {
				q.options.Exclusions = noSearchExclusions
				q.options.UseIgnoreFiles = false
				q.options.UseGlobalIgnoreFiles = false
			}
		}
		if !q.paths && q.text != "" {
			q.versions = make(map[*document]uint64)
			for _, d := range a.tabs.Get() {
				if d.edit == nil || d.isUntitled() {
					continue
				}
				rel := a.relative(d.path)
				if q.options.Folder != "" && !pathInside(rel, q.options.Folder) {
					continue
				}
				if !q.options.Exclusions.Hidden(rel, false) && (d.dirty() || q.options.OpenFilesOnly) {
					q.versions[d] = d.edit.Buffer.Version()
				}
			}
		}
		return q
	}, func(q, _ searchRequest) {
		if root == "" {
			show(searchBatch{message: loc.QuickNoFolder()})
			return
		}
		if !q.paths && q.text == "" {
			show(searchBatch{message: loc.QuickEnterText()})
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		show(searchBatch{message: loc.QuickSearching(), pending: true, cancel: cancel})
		stop := c.After(120*time.Millisecond, func() {
			if ctx.Err() != nil {
				return
			}
			// Only immutable snapshots cross the UI thread boundary.
			buffers := make(map[string]func() string, len(q.versions))
			for d := range q.versions {
				snap := d.edit.Buffer.Snapshot()
				if snap.Len() > workspace.MaxSearchBytes {
					// Skip both snap.String() allocation and stale disk fallback.
					buffers[a.relative(d.path)] = func() string { return "" }
					continue
				}
				buffers[a.relative(d.path)] = snap.String
			}
			var docVersions map[string]uint64
			if !q.paths && !q.quick {
				tabs := a.tabs.Peek()
				docVersions = make(map[string]uint64, len(tabs))
				for _, d := range tabs {
					if d.edit == nil || d.isUntitled() {
						continue
					}
					docVersions[a.relative(d.path)] = d.edit.Buffer.Version()
				}
			}
			go func() {
				rows, more, err := q.find(ctx, root, buffers)
				c.Post(func() {
					if ctx.Err() != nil {
						return
					}
					if err != nil {
						message := err.Error()
						switch {
						case errors.Is(err, workspace.ErrSearchPattern):
							message = loc.SearchBadRegex()
						case errors.Is(err, workspace.ErrSearchGlob):
							message = loc.SearchBadGlob()
						}
						show(searchBatch{message: message})
						return
					}
					batch := searchBatch{hits: rows, limit: q.limit, docVersions: docVersions, truncated: more, complete: true}
					if q.quick || q.paths {
						batch.message = loc.QuickResultCount(len(rows))
						if more {
							batch.message = loc.QuickLimitedResults(strconv.Itoa(resultLimit))
						}
					} else if len(rows) == 0 {
						batch.message = loc.SearchNoHits()
					}
					show(batch)
				})
			}()
		})
		ui.OnCleanup(func() { stop(); cancel() })
	}, func(x, y searchRequest) bool {
		return x.searchQuery == y.searchQuery && x.refresh == y.refresh && maps.Equal(x.versions, y.versions)
	})
}
