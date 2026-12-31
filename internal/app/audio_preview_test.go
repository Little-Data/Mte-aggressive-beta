package app

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
)

type fakeAudioPlayback struct {
	mu      sync.Mutex
	playing bool
	pos     time.Duration
	dur     time.Duration
	vol     float64
	loop    bool
	speed   float64
	err     error
	closed  bool
	onEnd   func()
}

func newFakeAudioPlayback(dur time.Duration) *fakeAudioPlayback {
	return &fakeAudioPlayback{dur: dur, vol: 1, speed: 1}
}

func (f *fakeAudioPlayback) Play() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.playing = true
	}
}

func (f *fakeAudioPlayback) Pause() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.playing = false
}

func (f *fakeAudioPlayback) Playing() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.playing
}

func (f *fakeAudioPlayback) Seek(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pos = d
	f.err = nil
}

func (f *fakeAudioPlayback) Position() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pos
}

func (f *fakeAudioPlayback) Duration() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dur
}

func (f *fakeAudioPlayback) SetVolume(v float64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.vol = v
}

func (f *fakeAudioPlayback) SetLoop(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loop = on
}

func (f *fakeAudioPlayback) SetSpeed(r float64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.speed = r
}

func (f *fakeAudioPlayback) OnEnd(fn func()) func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onEnd = fn
	return func() {
		f.mu.Lock()
		f.onEnd = nil
		f.mu.Unlock()
	}
}

func (f *fakeAudioPlayback) Err() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}

func (f *fakeAudioPlayback) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.playing = false
	f.closed = true
	return nil
}

func writeTestWAV(t *testing.T, path string, sampleRate, numSamples int) {
	t.Helper()
	dataSize := numSamples * 2 // 16-bit mono PCM
	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataSize))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:24], 1) // mono
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataSize))
	for i := range numSamples {
		val := int16((i % 64) * 200)
		binary.LittleEndian.PutUint16(buf[44+i*2:44+i*2+2], uint16(val))
	}
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIsAudioPathAndLocalWAVDecode(t *testing.T) {
	for _, p := range []string{"a.wav", "b.MP3", "c.flac", "d.ogg", "e.m4a", "f.aac", "g.aiff"} {
		if !isAudioPath(p) {
			t.Fatalf("isAudioPath(%q) = false, want true", p)
		}
	}
	for _, p := range []string{"a.mp4", "b.md", "c.ts", "d.png"} {
		if isAudioPath(p) {
			t.Fatalf("isAudioPath(%q) = true, want false", p)
		}
	}

	wavPath := filepath.Join(t.TempDir(), "tone.wav")
	writeTestWAV(t, wavPath, 8000, 8000) // 1 second
	res, err := openLocalAudioStream(wavPath)
	if err != nil {
		t.Fatalf("openLocalAudioStream failed: %v", err)
	}
	defer res.player.Close()
	if res.formatName != "WAV" || res.sampleRate != 8000 || res.channels != 1 {
		t.Fatalf("unexpected metadata: %+v", res)
	}
	if dur := res.player.Duration(); dur < 900*time.Millisecond || dur > 1100*time.Millisecond {
		t.Fatalf("unexpected duration: %v", dur)
	}
	peaks, err := decodeAudioWaveformPeaks(wavPath, 32)
	if err != nil || len(peaks) == 0 {
		t.Fatalf("decodeAudioWaveformPeaks = (%d, %v)", len(peaks), err)
	}
}

func TestAudioPreviewPlaybackControlsAndLifecycle(t *testing.T) {
	root := t.TempDir()
	write(t, root, "track.mp3", "dummy")
	write(t, root, "readme.md", "# hi\n")

	fake := newFakeAudioPlayback(2 * time.Minute)
	a, tt := testApp(t, root)
	a.openAudio = func(string) (*audioOpenResult, error) {
		return &audioOpenResult{
			player:     fake,
			formatName: "MP3",
			sampleRate: 44100,
			channels:   2,
		}, nil
	}

	d := openPreferenceFile(t, a, tt, "track.mp3")
	tt.Frame()
	if d.peekKind() != editorAudioPreview || d.audio == nil {
		t.Fatalf("expected audio preview tab, got kind=%q audio=%v", d.peekKind(), d.audio)
	}
	until(t, tt, func() bool { return d.audio.player.Peek() != nil })
	if !tt.HasText("track.mp3") || !tt.HasText("2:00") || !tt.HasText(loc.FilesAudioPreview()) {
		t.Fatalf("missing audio preview UI elements: %q", tt.Texts())
	}

	// Populate sample peaks so the smooth curve waveform renders and handles double-click.
	d.audio.peaks.Set([]float32{0.2, 0.5, 0.85, 0.6, 0.95, 0.4, 0.7, 0.3})
	tt.Frame()
	_ = tt.Image()

	// Space toggles play/pause.
	tt.Key(0, ui.KeySpace)
	if !fake.Playing() || !d.audio.playing.Peek() {
		t.Fatal("Space did not start playback")
	}
	// Double-clicking the waveform (click 1 + click 2) toggles pause without jumping the playback position.
	fake.Seek(15 * time.Second)
	d.audio.syncFromPlayer()
	tt.Frame()
	vpBox := d.audio.el.Bounds()
	waveCenter := ui.Point{X: vpBox.X + vpBox.W/2, Y: vpBox.Y + (vpBox.H-42)/2}
	tt.ClickCount(waveCenter, 1)
	tt.ClickCount(waveCenter, 2)
	tt.Frame()
	if fake.Playing() || d.audio.playing.Peek() {
		t.Fatal("double-click on waveform did not pause playback")
	}
	if fake.Position() != 15*time.Second {
		t.Fatalf("double-click jumped position to %v, want 15s", fake.Position())
	}
	tt.ClickCount(waveCenter, 1)
	tt.ClickCount(waveCenter, 2)
	tt.Frame()
	if !fake.Playing() || !d.audio.playing.Peek() {
		t.Fatal("second double-click on waveform did not resume playback")
	}
	// Reset to 0 before keyboard seek checks.
	tt.Key(0, ui.KeyHome)
	// Right arrow steps forward by 5s, Shift+Right by 1s, Home resets to 0.
	tt.Key(0, ui.KeyRight)
	if fake.Position() != 5*time.Second {
		t.Fatalf("Right seek = %v, want 5s", fake.Position())
	}
	tt.Key(ui.Shift, ui.KeyRight)
	if fake.Position() != 6*time.Second {
		t.Fatalf("Shift+Right seek = %v, want 6s", fake.Position())
	}
	tt.Key(0, ui.KeyHome)
	if fake.Position() != 0 {
		t.Fatalf("Home seek = %v, want 0", fake.Position())
	}
	// M toggles mute, L toggles loop, Down lowers volume.
	tt.Key(0, ui.KeyM)
	if !d.audio.muted.Peek() || fake.vol != 0 {
		t.Fatalf("M did not mute: muted=%v vol=%v", d.audio.muted.Peek(), fake.vol)
	}
	tt.Key(0, ui.KeyM)
	if d.audio.muted.Peek() || fake.vol != 1 {
		t.Fatalf("M did not unmute: muted=%v vol=%v", d.audio.muted.Peek(), fake.vol)
	}
	tt.Key(0, ui.KeyL)
	if !d.audio.loop.Peek() || !fake.loop {
		t.Fatal("L did not enable loop")
	}
	tt.Key(0, ui.KeyDown)
	if d.audio.volume.Peek() >= 1 {
		t.Fatalf("Down did not lower volume: %v", d.audio.volume.Peek())
	}

	// Switching away to another tab pauses playback.
	openPreferenceFile(t, a, tt, "readme.md")
	tt.Frame()
	if fake.Playing() {
		t.Fatal("switching away from audio tab should pause playback")
	}

	// Closing the audio tab releases the player.
	a.closeTab(d)
	tt.Frame()
	if !fake.closed {
		t.Fatal("closing audio tab did not close audio player")
	}

	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestAudioPreviewOpenErrorAndRetry(t *testing.T) {
	root := t.TempDir()
	write(t, root, "bad.ogg", "not audio")

	attempts := 0
	fake := newFakeAudioPlayback(30 * time.Second)
	a, tt := testApp(t, root)
	a.openAudio = func(string) (*audioOpenResult, error) {
		attempts++
		if attempts == 1 {
			return nil, audio.ErrFormat
		}
		return &audioOpenResult{player: fake, formatName: "OGG"}, nil
	}

	d := openPreferenceFile(t, a, tt, "bad.ogg")
	tt.Frame()
	until(t, tt, func() bool { return tt.HasText(loc.AudioPlaybackFailed()) })
	if !tt.HasText(loc.AudioUnsupportedFormat()) {
		t.Fatalf("expected unsupported format message: %q", tt.Texts())
	}
	click(t, tt, loc.VideoRetry())
	tt.Frame()
	until(t, tt, func() bool { return d.audio.player.Peek() != nil })
	if attempts != 2 || !tt.HasText("0:30") {
		t.Fatalf("retry failed: attempts=%d texts=%q", attempts, tt.Texts())
	}

	// Runtime error also triggers error notice.
	fake.mu.Lock()
	fake.err = errors.New("decode failure")
	endFn := fake.onEnd
	fake.mu.Unlock()
	if endFn != nil {
		endFn()
	}
	until(t, tt, func() bool { return tt.HasText("decode failure") })
}
