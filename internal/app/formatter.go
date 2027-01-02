package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"mte/internal/loc"
	"mte/internal/lsp"
	"mte/internal/osutil"
	"mte/internal/plugins"
	"mte/internal/settings"
)

const formatterExecTimeout = 10 * time.Second

type formatterManager struct {
	store    settings.Store
	postMu   sync.Mutex
	uiCtx    *ui.Context
	bound    bool
	envFunc  func() []string
	revision *ui.Signal[int]

	epoch  uint64
	gen    uint64
	cancel context.CancelFunc
}

func newFormatterManager(store settings.Store) *formatterManager {
	return &formatterManager{
		store:    store,
		revision: ui.NewSignal(0),
	}
}

func (m *formatterManager) bind(c *ui.Context) {
	if m == nil {
		return
	}
	m.postMu.Lock()
	m.uiCtx = c
	if c != nil {
		m.bound = true
	}
	m.postMu.Unlock()
}

func (m *formatterManager) post(fn func()) {
	if fn == nil {
		return
	}
	if m == nil {
		fn()
		return
	}
	m.postMu.Lock()
	c := m.uiCtx
	wasBound := m.bound
	m.postMu.Unlock()
	if c != nil {
		c.Post(fn)
		return
	}
	if wasBound {
		// Window already closed (bind(nil)); never run UI/buffer mutations on
		// a background goroutine.
		return
	}
	fn()
}

func (m *formatterManager) bump() {
	if m == nil || m.revision == nil {
		return
	}
	m.revision.Set(m.revision.Peek() + 1)
}

func (m *formatterManager) reset() {
	if m == nil {
		return
	}
	m.epoch++
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.bump()
}

func (m *formatterManager) startRun(timeout time.Duration) (context.Context, context.CancelFunc, uint64, uint64) {
	if m.cancel != nil {
		m.cancel()
	}
	m.gen++
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	m.cancel = cancel
	return ctx, cancel, m.epoch, m.gen
}

func (m *formatterManager) active(epoch, gen uint64) bool {
	return m != nil && m.epoch == epoch && m.gen == gen
}

func (m *formatterManager) env(a *app) []string {
	if m != nil && m.envFunc != nil {
		return m.envFunc()
	}
	if a != nil && a.lsp != nil {
		return a.lsp.env()
	}
	return loginShellEnv()
}

func (a *app) effectiveFormatConfig() settings.FormatConfig {
	return settings.MergeFormatConfigs(
		a.prefs.formatLayer(userScope),
		a.prefs.formatLayer(workspaceScope),
	)
}

func (a *app) isFormatOnSaveEnabled() bool {
	return a.pref(formatPrefOnSave) == "true"
}

func (a *app) isFixOnSaveEnabled() bool {
	return a.pref(formatPrefFixOnSave) == "true"
}

func (a *app) documentFormatLangID(d *document) string {
	if d == nil || d.edit == nil {
		return ""
	}
	lang := d.language.Peek()
	if lang == nil {
		lang = d.edit.Buffer.Language()
	}
	return lspLanguageID(lang, d.path)
}

// formatDocument executes the unified formatting flow for the whole document.
// When done is non-nil (e.g., save pipeline), done is always invoked once
// formatting completes, fails, is rejected, or is skipped.
func (a *app) formatDocument(d *document, done func()) {
	a.formatDocumentRange(d, -1, -1, done)
}

// formatSelection formats only the currently selected line range of d, using
// the same priority order as formatDocument (explicit/project tool -> LSP
// rangeFormatting or filtered formatting -> auto-detected external tool).
func (a *app) formatSelection(d *document) {
	if d == nil || d.edit == nil || d.edit.ReadOnly || d.saving.Peek() {
		return
	}
	sel := d.edit.Selection()
	if sel.Start() == sel.End() {
		a.formatDocument(d, nil)
		return
	}
	text := d.edit.Buffer.Snapshot().String()
	rangeStart, rangeEnd := selectionLineByteRange(text, sel.Start(), sel.End())
	if rangeStart >= rangeEnd {
		return
	}
	a.formatDocumentRange(d, rangeStart, rangeEnd, nil)
}

func (a *app) formatDocumentRange(d *document, rangeStart, rangeEnd int, done func()) {
	fromSave := done != nil
	isSelection := rangeStart >= 0 && rangeEnd > rangeStart
	finish := func() {
		if done != nil {
			done()
		}
	}
	if d == nil || d.edit == nil || d.edit.ReadOnly || d.saving.Peek() {
		finish()
		return
	}
	langID := a.documentFormatLangID(d)
	if langID == "" {
		if !fromSave {
			a.notifyInfo("", loc.LspFormatterUnavailable())
		}
		finish()
		return
	}

	snap := d.edit.Buffer.Snapshot()
	ver := snap.Version()
	ind := d.indent.Peek()
	tabSize := ind.Width
	if tabSize <= 0 {
		tabSize = 4
	}
	ending := append([]byte(nil), d.ending.Peek()...)
	wsRoot := a.root.Peek()
	filePath := d.path
	userCfg := a.prefs.formatLayer(userScope)
	wsCfg := a.prefs.formatLayer(workspaceScope)

	_, lspSrv, _ := a.lsp.readyServerWithCap(d, func(c lsp.ServerCapabilities) bool {
		if isSelection {
			return c.RangeFormatting || c.Formatting
		}
		return c.Formatting
	})
	lspReady := lspSrv != nil
	lspName := ""
	if lspSrv != nil && lspSrv.spec != nil {
		lspName = lspSrv.spec.name
	}

	var pluginFormatters []builtinFormatter
	if a.plugins != nil {
		pluginFormatters = a.plugins.formatterSnapshot()
	}

	_, cancel, epoch, gen := a.formatter.startRun(formatterExecTimeout)

	go func() {
		env := a.formatter.env(a)
		plan := resolveFormatPlan(formatResolveInput{
			workspaceRoot:    wsRoot,
			filePath:         filePath,
			langID:           langID,
			tabSize:          tabSize,
			userCfg:          userCfg,
			wsCfg:            wsCfg,
			lspReady:         lspReady,
			lspServerName:    lspName,
			env:              env,
			pluginFormatters: pluginFormatters,
		})

		a.formatter.post(func() {
			if !a.formatter.active(epoch, gen) || a.currentViewOf(d) == nil || d.saving.Peek() || d.edit.Buffer.Version() != ver {
				cancel()
				finish()
				return
			}

			switch plan.kind {
			case formatPlanDisabled:
				cancel()
				if !fromSave {
					a.notifyInfo("", loc.FormatDisabledForLanguage(langID))
				}
				finish()
				return

			case formatPlanNone:
				cancel()
				if !fromSave {
					a.notifyInfo("", loc.LspFormatterUnavailable())
				}
				finish()
				return

			case formatPlanError:
				cancel()
				if !fromSave {
					a.notifyError("", loc.LspFormatFailed(plan.errText), "")
				}
				finish()
				return

			case formatPlanLSP:
				cancel()
				a.formatRangeWithLSP(d, rangeStart, rangeEnd, done)
				return

			case formatPlanExternal:
				trusted := a.isWorkspaceTrusted(plan.root)
				if plan.requiresApprovalFor(trusted) {
					cancel()
					if !fromSave {
						trustRoot := a.trustRootFor(plan.root)
						if plan.pluginID != "" {
							a.notifyWarn("", loc.PluginsRestrictedWorkspace(a.pluginDisplayName(plan.pluginID)))
						} else if trustRoot == "" {
							a.notifyWarn("", loc.WorkspaceTrustHeaderRestrictedSubtitle())
						}
						if trustRoot != "" {
							a.promptWorkspaceTrustWithAction(trustRoot, func() {
								if a.currentViewOf(d) == nil || d.saving.Peek() || d.edit.Buffer.Version() != ver {
									return
								}
								a.formatDocumentRange(d, rangeStart, rangeEnd, nil)
							})
						}
					}
					finish()
					return
				}
				cancel()
				execCtx, execCancel, nextEpoch, nextGen := a.formatter.startRun(formatterExecTimeout)
				execEnv := env
				if len(plan.env) > 0 {
					execEnv = mergeEnv(env, plugins.SanitizePluginEnv(plan.env))
				}
				a.executeExternalFormatPlan(d, plan, snap.String(), ver, ending, rangeStart, rangeEnd, execEnv, execCtx, execCancel, nextEpoch, nextGen, fromSave, finish)
			}
		})
	}()
}

func (a *app) executeExternalFormatPlan(
	d *document,
	plan formatPlan,
	inputText string,
	ver uint64,
	ending []byte,
	rangeStart, rangeEnd int,
	env []string,
	ctx context.Context,
	cancel context.CancelFunc,
	epoch, gen uint64,
	fromSave bool,
	finish func(),
) {
	isSelection := rangeStart >= 0 && rangeEnd > rangeStart

	go func() {
		defer cancel()
		outText, err := runExternalFormatter(ctx, plan, inputText, env)
		var edits []editor.Edit
		if err == nil {
			normalized := normalizeFormatterLineEndings(outText, ending)
			if isSelection {
				edits = computeFormatSelectionEdits(inputText, normalized, rangeStart, rangeEnd)
			} else {
				edits = computeFormatEdits(inputText, normalized)
			}
		}

		a.formatter.post(func() {
			if !a.formatter.active(epoch, gen) {
				finish()
				return
			}
			if err != nil {
				if !fromSave && !errors.Is(err, context.Canceled) {
					a.notifyError("", loc.LspFormatFailed(err.Error()), "")
				}
				finish()
				return
			}
			if a.currentViewOf(d) == nil || d.saving.Peek() || d.edit.Buffer.Version() != ver {
				finish()
				return
			}
			if len(edits) > 0 {
				d.edit.Buffer.Edit(edits...)
				stepName := loc.LspFormatDocument()
				if isSelection {
					stepName = loc.FormatSelection()
				}
				d.edit.Buffer.NameStep(stepName)
				for _, v := range a.tabs.viewsOf(d) {
					v.refreshBuffer()
				}
				a.lsp.notifyBufferChanged(a, d)
			}
			finish()
		})
	}()
}

func runExternalFormatter(ctx context.Context, plan formatPlan, input string, env []string) (string, error) {
	cmd := exec.CommandContext(ctx, plan.program, plan.args...)
	if plan.workDir != "" {
		cmd.Dir = plan.workDir
	}
	if len(env) > 0 {
		cmd.Env = env
	}
	osutil.HideWindow(cmd)
	osutil.PrepareProcessGroup(cmd)
	cmd.WaitDelay = 2 * time.Second
	cmd.Stdin = strings.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("%s timed out", plan.toolName)
		}
		if ctx.Err() == context.Canceled {
			return "", context.Canceled
		}
		msg := firstNonEmptyLine(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s: %s", plan.toolName, msg)
	}
	return stdout.String(), nil
}

func firstNonEmptyLine(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			if len(line) > 160 {
				return line[:160] + "…"
			}
			return line
		}
	}
	return ""
}

// runSavePipeline executes the save workflow in deterministic order:
// Fix (optional LSP code actions) -> Format (optional, respecting onSaveExclude) -> Save.
func (a *app) runSavePipeline(d *document, save func()) {
	if d == nil || d.edit == nil || d.isUntitled() || d.edit.ReadOnly {
		save()
		return
	}
	cfg := a.effectiveFormatConfig()
	langID := a.documentFormatLangID(d)
	if isLanguageExcludedFromFormatOnSave(cfg.OnSaveExclude, langID) {
		save()
		return
	}
	doFormat := func() {
		if a.currentViewOf(d) == nil || !d.canSave() {
			return
		}
		if a.isFormatOnSaveEnabled() {
			a.formatDocument(d, save)
			return
		}
		save()
	}
	if a.isFixOnSaveEnabled() {
		a.fixDocumentOnSaveWithLSP(d, func() {
			a.fixDocumentOnSaveWithPlugins(d, doFormat)
		})
		return
	}
	doFormat()
}

// fixDocumentOnSaveWithPlugins runs workspace-trusted plugin fixers
// (stdin/stdout -> incremental diff preserving undo stack) during save.
func (a *app) fixDocumentOnSaveWithPlugins(d *document, done func()) {
	finish := func() {
		if done != nil {
			done()
		}
	}
	if a == nil || a.plugins == nil || d == nil || d.edit == nil || d.edit.ReadOnly || d.saving.Peek() {
		finish()
		return
	}
	fixers := a.plugins.fixerSnapshot()
	if len(fixers) == 0 {
		finish()
		return
	}
	langID := a.documentFormatLangID(d)
	if langID == "" {
		finish()
		return
	}
	snap := d.edit.Buffer.Snapshot()
	ver := snap.Version()
	ind := d.indent.Peek()
	tabSize := ind.Width
	if tabSize <= 0 {
		tabSize = 4
	}
	ending := append([]byte(nil), d.ending.Peek()...)
	wsRoot := a.root.Peek()
	filePath := d.path
	inputText := snap.String()
	trustEnabled := a.workspaceTrustEnabled()
	var trustPolicy settings.WorkspaceTrustPolicy
	if a.trust != nil {
		trustPolicy = a.trust.policySnapshot()
	}

	fixCtx, fixCancel, epoch, gen := a.formatter.startRun(formatterExecTimeout * time.Duration(max(1, len(fixers))))

	go func() {
		defer fixCancel()
		env := a.formatter.env(a)
		plans := resolvePluginFixerPlans(wsRoot, filePath, langID, tabSize, env, fixers)
		if len(plans) == 0 {
			a.formatter.post(finish)
			return
		}
		// Filter by Workspace Trust snapshot before executing.
		var runnable []formatPlan
		for _, plan := range plans {
			if trustEnabled && !trustPolicy.IsTrusted(plan.root) {
				continue
			}
			runnable = append(runnable, plan)
		}
		if len(runnable) == 0 {
			a.formatter.post(finish)
			return
		}
		curText := inputText
		changed := false
		usedPlugins := make(map[string]bool)
		for _, plan := range runnable {
			if fixCtx.Err() != nil {
				break
			}
			perCtx, perCancel := context.WithTimeout(fixCtx, formatterExecTimeout)
			outText, err := runExternalFormatter(perCtx, plan, curText, mergeEnv(env, plugins.SanitizePluginEnv(plan.env)))
			perCancel()
			if err != nil {
				continue
			}
			// Guard against in-place tools that exit 0 with empty stdout wiping a non-empty buffer.
			if strings.TrimSpace(curText) != "" && outText == "" {
				continue
			}
			norm := normalizeFormatterLineEndings(outText, ending)
			if norm != curText {
				curText = norm
				changed = true
				if plan.pluginID != "" {
					usedPlugins[plan.pluginID] = true
				}
			}
		}
		var edits []editor.Edit
		if changed && fixCtx.Err() == nil {
			edits = computeFormatEdits(inputText, curText)
		}
		a.formatter.post(func() {
			if !a.formatter.active(epoch, gen) || a.root.Peek() != wsRoot || a.currentViewOf(d) == nil || d.saving.Peek() || d.edit.Buffer.Version() != ver {
				finish()
				return
			}
			// Verify every contributing plugin is still active before mutating the buffer.
			if a.plugins != nil && a.plugins.registry() != nil {
				for pid := range usedPlugins {
					if p := a.plugins.registry().Get(pid); p == nil || !p.Active() {
						finish()
						return
					}
				}
			}
			if len(edits) > 0 {
				d.edit.Buffer.Edit(edits...)
				d.edit.Buffer.NameStep(loc.FormatFixOnSave())
				for _, v := range a.tabs.viewsOf(d) {
					v.refreshBuffer()
				}
				a.lsp.notifyBufferChanged(a, d)
			}
			finish()
		})
	}()
}

// fixDocumentOnSaveWithLSP requests source.fixAll / source.organizeImports
// code actions from ready LSP servers and applies any returned edits before
// formatting and saving. Always invokes done.
func (a *app) fixDocumentOnSaveWithLSP(d *document, done func()) {
	finish := func() {
		if done != nil {
			done()
		}
	}
	if d == nil || d.edit == nil || d.edit.ReadOnly || d.saving.Peek() {
		finish()
		return
	}
	targets := a.lsp.readyServersFor(d)
	var active []lspReadyTarget
	for _, t := range targets {
		if t.server.caps.CodeAction {
			active = append(active, t)
		}
	}
	if len(active) == 0 {
		finish()
		return
	}

	snap := d.edit.Buffer.Snapshot()
	ver := snap.Version()
	endPos, err := lsp.OffsetToPosition(snap.String(), snap.Len(), lsp.PositionEncodingUTF16)
	if err != nil {
		finish()
		return
	}
	fullRange := lsp.Range{Start: lsp.Position{Line: 0, Character: 0}, End: endPos}

	ctx, cancel, gen := a.lsp.startLane(lspLaneCodeAction, lspFormatTimeout)
	epoch := a.lsp.epoch

	type query struct {
		target lspReadyTarget
		params lsp.CodeActionParams
		wake   uint64
	}
	queries := make([]query, 0, len(active))
	for _, t := range active {
		queries = append(queries, query{
			target: t,
			wake:   t.server.wake,
			params: lsp.CodeActionParams{
				TextDocument: lsp.TextDocumentIdentifier{URI: t.binding.uri},
				Range:        fullRange,
				Context: lsp.CodeActionContext{
					Only: []string{"source.fixAll", "source.organizeImports"},
				},
			},
		})
	}

	go func() {
		defer cancel()
		var collected []lspCodeActionCandidate
		for _, q := range queries {
			if err := a.lsp.syncOpenDocLocked(q.target.server, q.target.server.session, q.target.openDoc, snap); err != nil {
				continue
			}
			var raw json.RawMessage
			if err := q.target.server.session.Request(ctx, "textDocument/codeAction", q.params, &raw); err != nil {
				continue
			}
			actions, err := lsp.DecodeCodeActions(raw)
			if err != nil {
				continue
			}
			for _, act := range actions {
				if act.Disabled != nil {
					continue
				}
				if !strings.HasPrefix(act.Kind, "source.fixAll") && !strings.HasPrefix(act.Kind, "source.organizeImports") {
					continue
				}
				// Resolve lazily if the server omits Edit until codeAction/resolve.
				if act.Edit == nil && act.Command == nil && q.target.server.caps.CodeActionResolve && len(act.Raw) > 0 {
					var resolved lsp.CodeAction
					if err := q.target.server.session.Request(ctx, "codeAction/resolve", act.Raw, &resolved); err == nil {
						act = resolved
					}
				}
				if act.Edit != nil {
					collected = append(collected, lspCodeActionCandidate{
						server: q.target.server,
						action: act,
					})
				}
			}
		}

		a.lsp.post(func() {
			if !a.lsp.laneActive(lspLaneCodeAction, gen) || a.lsp.epoch != epoch {
				finish()
				return
			}
			if a.currentViewOf(d) == nil || d.saving.Peek() || d.edit.Buffer.Version() != ver {
				finish()
				return
			}
			for _, cand := range collected {
				if cand.action.Edit == nil || cand.server == nil {
					continue
				}
				if _, err := a.applyLSPWorkspaceEdit(*cand.action.Edit, cand.server.caps.PositionEncoding, cand.server.spec.root); err == nil {
					d.edit.Buffer.NameStep(loc.LspCodeActions())
				}
			}
			finish()
		})
	}()
}
