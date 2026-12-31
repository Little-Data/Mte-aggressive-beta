package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"mte/internal/loc"
)

var videoPlaybackRates = []float64{0.5, 0.75, 1, 1.25, 1.5, 2}

// isVideoPath reports whether path uses a local video container extension
// directly aligned with MyGo's ui/video system media framework table.
// MPEG-TS (.ts) is excluded from default matching to avoid colliding with
// TypeScript source files, and HLS (.m3u8) is a text playlist for streams.
func isVideoPath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".m4v", ".3gp", ".mov", ".mkv", ".webm", ".m2ts", ".mpg", ".mpeg", ".avi":
		return true
	}
	return false
}

// canOpenVideoPath reports whether path may be opened with Video Preview,
// including explicit user editorAssociations for MPEG-TS (.ts) files.
func canOpenVideoPath(path string) bool {
	return isVideoPath(path) || strings.EqualFold(filepath.Ext(path), ".ts")
}

// videoPreview owns the reactive playback state and native VideoPlayer handle
// for a single video preview tab. Player creation and all player method calls
// happen strictly on the main UI thread.
type videoPreview struct {
	path       string
	size       int64
	player     *ui.Signal[*ui.VideoPlayer]
	openErr    *ui.Signal[error]
	seek       *ui.Signal[float64]
	volume     *ui.Signal[float64]
	muted      *ui.Signal[bool]
	loop       *ui.Signal[bool]
	rate       *ui.Signal[float64]
	lastVolume float64
	lastSeek   float64
	el         ui.Element
	opened     bool
	closed     bool
}

func newVideoPreview(path string, size int64) *videoPreview {
	return &videoPreview{
		path:       path,
		size:       size,
		player:     ui.NewSignal[*ui.VideoPlayer](nil),
		openErr:    ui.NewSignal[error](nil),
		seek:       ui.NewSignal(0.0),
		volume:     ui.NewSignal(1.0),
		muted:      ui.NewSignal(false),
		loop:       ui.NewSignal(false),
		rate:       ui.NewSignal(1.0),
		lastVolume: 1.0,
	}
}

func loadVideoDocument(_ context.Context, _ *app, req fileLoadRequest) (*document, error) {
	info, err := os.Stat(req.path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, loc.Error(loc.FilesInvalidVideo)
	}
	v := newVideoPreview(req.path, info.Size())
	return &document{
		path:       req.path,
		video:      v,
		custom:     v,
		editorKind: ui.NewSignal(editorVideoPreview),
	}, nil
}

func (a *app) openVideoPlayer(path string) (*ui.VideoPlayer, error) {
	if a != nil && a.openVideo != nil {
		return a.openVideo(path)
	}
	return video.Open(path)
}

func (v *videoPreview) ensureOpen(a *app) {
	if v == nil || v.closed || v.opened {
		return
	}
	v.opened = true
	p, err := a.openVideoPlayer(v.path)
	if err != nil {
		v.openErr.Set(err)
		return
	}
	p.SetVolume(v.volume.Peek()).
		SetMuted(v.muted.Peek()).
		SetLoop(v.loop.Peek()).
		SetRate(v.rate.Peek())
	v.openErr.Set(nil)
	v.player.Set(p)
}

func (v *videoPreview) reload(a *app) {
	if v == nil {
		return
	}
	if p := v.player.Peek(); p != nil {
		p.Close()
		v.player.Set(nil)
	}
	v.openErr.Set(nil)
	v.lastSeek = 0
	v.seek.Set(0)
	v.opened = false
	v.closed = false
	v.ensureOpen(a)
}

func (v *videoPreview) close() {
	if v == nil {
		return
	}
	v.closed = true
	if p := v.player.Peek(); p != nil {
		p.Close()
		v.player.Set(nil)
	}
}

func (v *videoPreview) focus() bool {
	if v != nil && v.el.Valid() {
		v.el.Focus()
		return true
	}
	return false
}

func (v *videoPreview) togglePlay() {
	if v == nil {
		return
	}
	p := v.player.Peek()
	if p == nil {
		return
	}
	if p.Playing() {
		p.Pause()
	} else {
		p.Play()
	}
}

func (v *videoPreview) toggleMute() {
	if v == nil {
		return
	}
	p := v.player.Peek()
	next := !v.muted.Peek()
	if !next && v.volume.Peek() <= 0 {
		vol := v.lastVolume
		if vol <= 0 {
			vol = 1
		}
		v.volume.Set(vol)
		if p != nil {
			p.SetVolume(vol)
		}
	}
	v.muted.Set(next)
	if p != nil {
		p.SetMuted(next)
	}
}

func (v *videoPreview) adjustVolume(delta float64) {
	if v == nil {
		return
	}
	base := v.volume.Peek()
	if v.muted.Peek() && delta > 0 {
		base = 0
	}
	next := min(max(base+delta, 0), 1)
	v.applyVolume(next)
}

func (v *videoPreview) applyVolume(vol float64) {
	if v == nil {
		return
	}
	vol = min(max(vol, 0), 1)
	p := v.player.Peek()
	if vol > 0 {
		v.lastVolume = vol
		if v.muted.Peek() {
			v.muted.Set(false)
			if p != nil {
				p.SetMuted(false)
			}
		}
	} else if !v.muted.Peek() {
		v.muted.Set(true)
		if p != nil {
			p.SetMuted(true)
		}
	}
	v.volume.Set(vol)
	if p != nil {
		p.SetVolume(vol)
	}
}

func (v *videoPreview) toggleLoop() {
	if v == nil {
		return
	}
	next := !v.loop.Peek()
	v.loop.Set(next)
	if p := v.player.Peek(); p != nil {
		p.SetLoop(next)
	}
}

func (v *videoPreview) setRate(r float64) {
	if v == nil || r <= 0 {
		return
	}
	v.rate.Set(r)
	if p := v.player.Peek(); p != nil {
		p.SetRate(r)
	}
}

func (v *videoPreview) seekTo(target time.Duration) {
	if v == nil {
		return
	}
	p := v.player.Peek()
	if p == nil {
		return
	}
	if target < 0 {
		target = 0
	}
	if dur := ui.Untrack(p.Duration); dur > 0 && target > dur {
		target = dur
	}
	v.lastSeek = target.Seconds()
	v.seek.Set(v.lastSeek)
	p.Seek(target)
}

func (v *videoPreview) stepSeek(delta time.Duration) {
	if v == nil {
		return
	}
	p := v.player.Peek()
	if p == nil {
		return
	}
	pos := ui.Untrack(p.Position)
	v.seekTo(pos + delta)
}

func formatVideoDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	sec := int(d.Round(time.Second) / time.Second)
	if sec >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", sec/3600, (sec%3600)/60, sec%60)
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

func formatVideoRate(r float64) string {
	return strconv.FormatFloat(r, 'f', -1, 64) + "×"
}
