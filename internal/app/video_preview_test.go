package app

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"mte/internal/loc"
	"mte/internal/settings"
)

type fakeVideoEngine struct {
	mu       sync.Mutex
	wake     func()
	state    ui.VideoState
	err      error
	w, h     int
	dur      time.Duration
	pos      time.Duration
	playing  bool
	loop     bool
	rate     float64
	volume   float64
	muted    bool
	closed   bool
	pix      []byte
	sentOnce bool
}

func newFakeVideoEngine(w, h int, dur time.Duration) *fakeVideoEngine {
	pix := make([]byte, w*h*4)
	for i := 0; i+3 < len(pix); i += 4 {
		pix[i] = 0x20
		pix[i+1] = 0x40
		pix[i+2] = 0x80
		pix[i+3] = 0xff
	}
	return &fakeVideoEngine{
		state:  ui.VideoReady,
		w:      w,
		h:      h,
		dur:    dur,
		rate:   1,
		volume: 1,
		pix:    pix,
	}
}

func (e *fakeVideoEngine) SetWake(wake func()) {
	e.mu.Lock()
	e.wake = wake
	e.mu.Unlock()
}

func (e *fakeVideoEngine) notify() {
	e.mu.Lock()
	wake := e.wake
	e.mu.Unlock()
	if wake != nil {
		wake()
	}
}

func (e *fakeVideoEngine) Frame(time.Time) (ui.VideoPicture, bool, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state == ui.VideoLoading || e.state == ui.VideoFailed || e.w <= 0 || e.h <= 0 {
		return ui.VideoPicture{}, false, false
	}
	changed := !e.sentOnce
	e.sentOnce = true
	return video.PictureBGRA(e.pix, e.w*4, e.w, e.h), changed, true
}

func (e *fakeVideoEngine) Interval() time.Duration { return 0 }

func (e *fakeVideoEngine) State() (ui.VideoState, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state, e.err
}

func (e *fakeVideoEngine) Size() (int, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state == ui.VideoLoading {
		return 0, 0
	}
	return e.w, e.h
}

func (e *fakeVideoEngine) Duration() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.dur
}

func (e *fakeVideoEngine) Position() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pos
}

func (e *fakeVideoEngine) Play() {
	e.mu.Lock()
	e.playing = true
	if e.state == ui.VideoEnded {
		e.state = ui.VideoReady
		e.pos = 0
	}
	e.mu.Unlock()
}

func (e *fakeVideoEngine) Pause() {
	e.mu.Lock()
	e.playing = false
	e.mu.Unlock()
}

func (e *fakeVideoEngine) Seek(d time.Duration) {
	e.mu.Lock()
	if d < 0 {
		d = 0
	}
	if e.dur > 0 && d > e.dur {
		d = e.dur
	}
	e.pos = d
	if e.state == ui.VideoEnded && d < e.dur {
		e.state = ui.VideoReady
	}
	e.mu.Unlock()
	e.notify()
}

func (e *fakeVideoEngine) SetLoop(loop bool) {
	e.mu.Lock()
	e.loop = loop
	e.mu.Unlock()
}

func (e *fakeVideoEngine) SetRate(r float64) {
	e.mu.Lock()
	e.rate = r
	e.mu.Unlock()
}

func (e *fakeVideoEngine) SetVolume(v float64) {
	e.mu.Lock()
	e.volume = v
	e.mu.Unlock()
}

func (e *fakeVideoEngine) SetMuted(m bool) {
	e.mu.Lock()
	e.muted = m
	e.mu.Unlock()
}

func (e *fakeVideoEngine) Close() error {
	e.mu.Lock()
	e.closed = true
	e.playing = false
	e.mu.Unlock()
	return nil
}

func (e *fakeVideoEngine) isClosed() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.closed
}

func TestVideoPathAlignment(t *testing.T) {
	reg := newEditorRegistry()

	// All local container extensions from MyGo's ui/video format table default to Video Preview.
	for _, name := range []string{
		"clip.mp4", "CLIP.MP4", "movie.m4v", "phone.3gp", "demo.mov",
		"stream.mkv", "vp9.webm", "disc.m2ts", "legacy.mpg", "legacy.mpeg", "cam.avi",
	} {
		if !isVideoPath(name) || !canOpenVideoPath(name) {
			t.Errorf("%q should be recognized as a supported video path", name)
		}
		if got := reg.resolve(name, nil); got != editorVideoPreview {
			t.Errorf("resolve(%q) = %q, want %q", name, got, editorVideoPreview)
		}
	}

	// TypeScript .ts files must stay text by default and must not show Video Preview in Open With,
	// while explicit editorAssociations can still open MPEG-TS .ts files in Video Preview.
	if isVideoPath("index.ts") {
		t.Fatal(".ts must not match default video preview")
	}
	if !canOpenVideoPath("clip.ts") {
		t.Fatal(".ts should remain allowed for explicit user editorAssociations")
	}
	if got := reg.resolve("index.ts", nil); got != editorText {
		t.Fatalf("resolve(index.ts) = %q, want %q", got, editorText)
	}
	for _, spec := range reg.availableFor("index.ts", nil) {
		if spec.ID == editorVideoPreview {
			t.Fatal("default availableFor(index.ts) should not include Video Preview")
		}
	}
	if got := reg.resolve("videos/clip.ts", map[string]string{"videos/*.ts": string(editorVideoPreview)}); got != editorVideoPreview {
		t.Fatalf("explicit association for MPEG-TS .ts resolved to %q, want %q", got, editorVideoPreview)
	}

	// Formats outside MyGo's ui/video local container list must not be claimed as video.
	for _, name := range []string{
		"stream.m3u8", "flash.flv", "old.wmv", "real.rmvb", "ogg.ogv", "dvd.vob",
		"anim.gif", "still.png", "audio.mp3", "clip.mp4.txt", "clip.mp4/readme",
	} {
		if isVideoPath(name) || canOpenVideoPath(name) {
			t.Errorf("%q must not be recognized as a video path", name)
		}
	}
}

func TestVideoFormatters(t *testing.T) {
	for _, tc := range []struct {
		d    time.Duration
		want string
	}{
		{-2 * time.Second, "0:00"},
		{0, "0:00"},
		{5 * time.Second, "0:05"},
		{65 * time.Second, "1:05"},
		{3661 * time.Second, "1:01:01"},
	} {
		if got := formatVideoDuration(tc.d); got != tc.want {
			t.Errorf("formatVideoDuration(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
	if got := formatVideoRate(1); got != "1×" {
		t.Errorf("formatVideoRate(1) = %q, want 1×", got)
	}
	if got := formatVideoRate(1.25); got != "1.25×" {
		t.Errorf("formatVideoRate(1.25) = %q, want 1.25×", got)
	}
}

func TestVideoPreviewPlaybackControlsAndCleanup(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	write(t, root, "demo.mp4", "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom")
	write(t, root, "notes.txt", "hello world\n")

	var mu sync.Mutex
	var engines []*fakeVideoEngine

	a, tt, c := preferenceApp(t, root, store)
	a.openVideo = func(path string) (*ui.VideoPlayer, error) {
		eng := newFakeVideoEngine(320, 180, 90*time.Second)
		mu.Lock()
		engines = append(engines, eng)
		mu.Unlock()
		return ui.NewEngineVideoPlayer(eng), nil
	}
	until(t, tt, func() bool { return tt.HasExactText("demo.mp4") })

	// 1. Opening a video file defaults to Video Preview and displays metadata in the status bar.
	click(t, tt, "demo.mp4")
	until(t, tt, func() bool {
		d := a.current()
		return d != nil && d.peekKind() == editorVideoPreview && d.video != nil && d.video.player.Peek() != nil && d.video.player.Peek().Ready()
	})
	d := a.current()
	p := d.video.player.Peek()
	if !tt.HasExactText("320 × 180 px") || !tt.HasExactText("1:30") || !tt.HasExactText(loc.FilesVideoPreview()) {
		t.Fatalf("missing expected video status bar metadata: %q", tt.Texts())
	}
	if !p.Playing() {
		t.Fatal("expected mounted video player to start playing")
	}

	// 2. Clicking Pause/Play button toggles playback.
	click(t, tt, loc.VideoPause())
	until(t, tt, func() bool { return !p.Playing() })
	click(t, tt, loc.VideoPlay())
	until(t, tt, func() bool { return p.Playing() })

	// 3. Keyboard controls: Space (pause), Right (+5s), Shift+Right (+1s), Left (-5s), 0 (start), M (mute), L (loop), Down/Up (volume).
	tt.Key(0, ui.KeySpace)
	until(t, tt, func() bool { return !p.Playing() })

	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if got := engines[0].Position(); got != 5*time.Second {
		t.Fatalf("after Right key position = %v, want 5s", got)
	}
	tt.Key(ui.Shift, ui.KeyRight)
	tt.Frame()
	if got := engines[0].Position(); got != 6*time.Second {
		t.Fatalf("after Shift+Right position = %v, want 6s", got)
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if got := engines[0].Position(); got != 1*time.Second {
		t.Fatalf("after Left position = %v, want 1s", got)
	}
	tt.Key(0, ui.Key0)
	tt.Frame()
	if got := engines[0].Position(); got != 0 {
		t.Fatalf("after 0 key position = %v, want 0", got)
	}

	tt.Key(0, ui.KeyM)
	tt.Frame()
	if !p.Muted() {
		t.Fatal("M key should mute the video")
	}
	tt.Key(0, ui.KeyM)
	tt.Frame()
	if p.Muted() {
		t.Fatal("M key should unmute the video")
	}

	tt.Key(0, ui.KeyL)
	tt.Frame()
	if !p.Loop() {
		t.Fatal("L key should enable loop")
	}

	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if p.Volume() >= 1.0 {
		t.Fatalf("Down key should lower volume, got %v", p.Volume())
	}

	// 4. Playback speed popover menu changes playback rate.
	click(t, tt, loc.VideoSpeed())
	until(t, tt, func() bool { return tt.HasExactText("1.5×") })
	click(t, tt, "1.5×")
	until(t, tt, func() bool { return p.Rate() == 1.5 })

	// 5. Switching to another tab pauses the playing video without closing it; returning keeps the same engine.
	tt.Key(0, ui.KeySpace)
	until(t, tt, func() bool { return p.Playing() })
	c.Post(func() { a.openFile(filepath.Join(root, "notes.txt"), 0, 0) })
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "notes.txt" })
	if p.Playing() {
		t.Fatal("switching away from a video tab should pause playback")
	}
	if engines[0].isClosed() {
		t.Fatal("switching away from a video tab must not close its player")
	}
	c.Post(func() { a.openFile(filepath.Join(root, "demo.mp4"), 0, 0) })
	until(t, tt, func() bool { return a.current() == d })
	if len(engines) != 1 {
		t.Fatalf("revisiting the same video tab opened %d engines, want 1", len(engines))
	}

	// 6. Splitting the video tab creates an independent videoPreview; closing one split only closes its own engine.
	c.Post(func() { a.splitEditorTo(a.tabs.active.Peek(), dropRight) })
	until(t, tt, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(engines) == 2
	})
	splitDoc := a.current()
	if splitDoc == d || splitDoc.video == d.video {
		t.Fatal("split video tab should own an independent videoPreview")
	}
	c.Post(func() { a.closeTab(splitDoc) })
	until(t, tt, func() bool { return engines[1].isClosed() })
	if engines[0].isClosed() {
		t.Fatal("closing a split copy must not close the original tab's player")
	}

	// 7. Closing the original video tab closes its engine cleanly.
	c.Post(func() { a.closeTab(d) })
	until(t, tt, func() bool { return engines[0].isClosed() })

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestVideoPreviewErrorsAndReload(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	write(t, root, "clip.webm", "\x1a\x45\xdf\xa3webm")

	failOpen := true
	var eng *fakeVideoEngine

	a, tt, _ := preferenceApp(t, root, store)
	a.openVideo = func(path string) (*ui.VideoPlayer, error) {
		if failOpen {
			return nil, video.ErrUnsupported
		}
		eng = newFakeVideoEngine(160, 90, 12*time.Second)
		return ui.NewEngineVideoPlayer(eng), nil
	}
	until(t, tt, func() bool { return tt.HasExactText("clip.webm") })

	// 1. Open error (ErrUnsupported) renders friendly message and Reload button.
	click(t, tt, "clip.webm")
	until(t, tt, func() bool { return tt.HasText(loc.VideoUnsupportedSystem()) })
	if !tt.HasText(loc.VideoPlaybackFailed()) || !tt.HasText(loc.VideoRetry()) {
		t.Fatalf("expected video error UI, got %q", tt.Texts())
	}

	// 2. Clicking Reload retries and succeeds once opener is available.
	failOpen = false
	click(t, tt, loc.VideoRetry())
	until(t, tt, func() bool {
		d := a.current()
		return d != nil && d.video != nil && d.video.player.Peek() != nil && d.video.player.Peek().Ready()
	})
	if !tt.HasExactText("160 × 90 px") {
		t.Fatalf("reloaded video missing dimensions in status bar: %q", tt.Texts())
	}

	// 3. Runtime decoder error (VideoFailed) displays the failure notice with Open With action.
	eng.mu.Lock()
	eng.state = ui.VideoFailed
	eng.err = errors.New("unsupported codec vp9")
	eng.mu.Unlock()
	eng.notify()
	until(t, tt, func() bool { return tt.HasText("unsupported codec vp9") })
	if !tt.HasText(loc.VideoPlaybackFailed()) || !tt.HasText(loc.FilesOpenWith()) {
		t.Fatalf("expected runtime playback error UI, got %q", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestVideoPreviewRegistryAndSession(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	write(t, root, "sample.mov", "\x00\x00\x00\x14ftypqt  \x00\x00\x00\x00qt  ")

	var mu sync.Mutex
	var engines []*fakeVideoEngine
	opener := func(path string) (*ui.VideoPlayer, error) {
		eng := newFakeVideoEngine(64, 48, 3*time.Second)
		mu.Lock()
		engines = append(engines, eng)
		mu.Unlock()
		return ui.NewEngineVideoPlayer(eng), nil
	}

	a, tt, c := preferenceApp(t, root, store)
	a.openVideo = opener
	until(t, tt, func() bool { return tt.HasExactText("sample.mov") })

	// 1. Default open uses Video Preview.
	c.Post(func() { a.openFile(filepath.Join(root, "sample.mov"), 0, 0) })
	until(t, tt, func() bool {
		d := a.current()
		return d != nil && d.peekKind() == editorVideoPreview && d.video.player.Peek() != nil
	})
	firstEng := engines[0]

	// 2. Reopen Editor With -> Text Editor closes the video player and shows binary notice.
	c.Post(func() { a.pickEditorForTab(a.current()) })
	until(t, tt, func() bool { return tt.HasText(loc.EditorVideoPreviewName()) && tt.HasText(loc.EditorTextName()) })
	click(t, tt, loc.EditorTextName())
	until(t, tt, func() bool { return a.current().peekKind() == editorBinaryNotice })
	if !firstEng.isClosed() {
		t.Fatal("reopening video tab as text editor must close the replaced video player")
	}

	// 3. Clicking Open Anyway -> Video Preview restores video preview.
	click(t, tt, loc.EditorOpenAnyway())
	until(t, tt, func() bool { return tt.HasText(loc.EditorVideoPreviewName()) })
	click(t, tt, loc.EditorVideoPreviewName())
	until(t, tt, func() bool {
		return a.current().peekKind() == editorVideoPreview && a.current().video.player.Peek() != nil
	})

	// 4. Session save & restore preserves editorVideoPreview.
	snap := a.captureSession(false)
	if snap == nil {
		t.Fatal("captureSession returned nil")
	}
	if err := snap.write(store); err != nil {
		t.Fatal(err)
	}
	a2, tt2, c2 := preferenceApp(t, root, store)
	a2.openVideo = opener
	a2.session.busy = ui.NewSignal(false)
	c2.Post(func() { a2.resumeSession("") })
	until(t, tt2, func() bool {
		d := a2.current()
		return d != nil && d.peekKind() == editorVideoPreview && d.video != nil && d.video.player.Peek() != nil
	})
	if !tt2.HasExactText("64 × 48 px") || !tt2.HasExactText(loc.FilesVideoPreview()) {
		t.Fatalf("restored video tab missing preview status: %q", tt2.Texts())
	}

	if u := tt2.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt2.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestVideoPreviewDefaultOpenerSmoke(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	write(t, root, "sample.mp4", "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom")

	a, tt, c := preferenceApp(t, root, store)
	c.Post(func() { a.openFile(filepath.Join(root, "sample.mp4"), 0, 0) })
	until(t, tt, func() bool {
		d := a.current()
		if d == nil || d.peekKind() != editorVideoPreview || d.video == nil {
			return false
		}
		return d.video.player.Peek() != nil || d.video.openErr.Peek() != nil
	})
	if !tt.HasExactText(loc.FilesVideoPreview()) {
		t.Fatalf("missing video preview status label: %q", tt.Texts())
	}
	if d := a.current(); d != nil {
		c.Post(func() { a.closeTab(d) })
		until(t, tt, func() bool { return a.current() == nil })
	}
}
