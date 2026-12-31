package app

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/aac"
	_ "github.com/egoist/mygo/audio/aiff"
	_ "github.com/egoist/mygo/audio/flac"
	_ "github.com/egoist/mygo/audio/mp3"
	_ "github.com/egoist/mygo/audio/mp4"
	_ "github.com/egoist/mygo/audio/vorbis"
	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
)

const (
	maxAudioWaveformFileBytes = 64 << 20 // 64 MiB cap for background waveform peak decoding
	audioWaveformBars         = 120
)

var audioPlaybackRates = []float64{0.5, 0.75, 1, 1.25, 1.5, 2}

// isAudioPath reports whether path uses a local audio extension supported by
// MyGo's built-in audio package and registered format decoders.
func isAudioPath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".wav", ".mp3", ".flac", ".ogg", ".oga", ".m4a", ".aac", ".aif", ".aiff":
		return true
	}
	return false
}

// audioPlayback abstracts *audio.Player so tests can exercise playback UI and
// keyboard controls deterministically without touching system audio hardware.
type audioPlayback interface {
	Play()
	Pause()
	Playing() bool
	Seek(time.Duration)
	Position() time.Duration
	Duration() time.Duration
	SetVolume(float64)
	SetLoop(bool)
	SetSpeed(float64)
	OnEnd(func()) func()
	Err() error
	Close() error
}

type audioOpenResult struct {
	player     audioPlayback
	formatName string
	sampleRate int
	channels   int
}

type mygoAudioPlayer struct {
	p *audio.Player
}

func (m *mygoAudioPlayer) Play()                       { m.p.Play() }
func (m *mygoAudioPlayer) Pause()                      { m.p.Pause() }
func (m *mygoAudioPlayer) Playing() bool               { return m.p.Playing() }
func (m *mygoAudioPlayer) Seek(d time.Duration)        { m.p.Seek(d) }
func (m *mygoAudioPlayer) Position() time.Duration     { return m.p.Position() }
func (m *mygoAudioPlayer) Duration() time.Duration     { return m.p.Duration() }
func (m *mygoAudioPlayer) SetVolume(v float64)         { m.p.SetVolume(v) }
func (m *mygoAudioPlayer) SetLoop(on bool)             { m.p.SetLoop(on) }
func (m *mygoAudioPlayer) SetSpeed(r float64)          { m.p.SetSpeed(r) }
func (m *mygoAudioPlayer) OnEnd(fn func()) func()      { return m.p.OnEnd(fn) }
func (m *mygoAudioPlayer) Err() error                  { return m.p.Err() }
func (m *mygoAudioPlayer) Close() error                { m.p.Close(); return nil }

func openLocalAudioStream(path string) (*audioOpenResult, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	// Probe metadata with a lightweight header read before handing ownership of
	// f to audio.OpenStream.
	dec, formatName, err := audio.NewDecoder(f)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	sampleRate := dec.SampleRate()
	channels := dec.Channels()
	if closer, ok := dec.(interface{ Close() error }); ok {
		_ = closer.Close()
	}
	if _, err := f.Seek(0, 0); err != nil {
		_ = f.Close()
		return nil, err
	}
	p, err := audio.OpenStream(f)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	p.SetPreservesPitch(true).SetPrimary(true)
	return &audioOpenResult{
		player:     &mygoAudioPlayer{p: p},
		formatName: strings.ToUpper(formatName),
		sampleRate: sampleRate,
		channels:   channels,
	}, nil
}

func decodeAudioWaveformPeaks(path string, maxBars int) ([]float32, error) {
	if maxBars <= 0 {
		return nil, nil
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > maxAudioWaveformFileBytes {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dec, _, err := audio.NewDecoder(f)
	if err != nil {
		return nil, err
	}
	if closer, ok := dec.(interface{ Close() error }); ok {
		defer closer.Close()
	}
	totalFrames := dec.Len()
	if totalFrames <= 0 {
		return nil, nil
	}
	framesPerPeak := max(1, int(totalFrames/int64(maxBars)))
	raw, _, err := audio.ReadPeaks(dec, framesPerPeak)
	if err != nil || len(raw) == 0 {
		return nil, err
	}
	bars := make([]float32, len(raw))
	var peakMax float32
	for i, pk := range raw {
		amp := max(-pk.Min, pk.Max)
		if amp < 0 {
			amp = 0
		}
		bars[i] = amp
		if amp > peakMax {
			peakMax = amp
		}
	}
	if peakMax > 0.01 {
		// Apply a gentle dynamic-range curve so loudly mastered tracks retain
		// visible musical contour instead of pinning flat at 100%.
		var minNonZero float32 = 1
		for i := range bars {
			v := min(1, bars[i]/peakMax)
			bars[i] = v
			if v > 0.02 && v < minNonZero {
				minNonZero = v
			}
		}
		floor := min(minNonZero*0.85, 0.55)
		span := max(float32(0.15), 1-floor)
		for i, v := range bars {
			if v <= 0.01 {
				bars[i] = 0.04
				continue
			}
			stretched := clampFloat32((v-floor)/span, 0, 1)
			curved := float32(math.Pow(float64(stretched), 1.45))
			bars[i] = 0.08 + 0.92*curved
		}
		// Light 3-tap smoothing gives bars natural rhythm without losing transients.
		if len(bars) >= 3 {
			smoothed := make([]float32, len(bars))
			smoothed[0] = 0.8*bars[0] + 0.2*bars[1]
			for i := 1; i < len(bars)-1; i++ {
				smoothed[i] = 0.15*bars[i-1] + 0.70*bars[i] + 0.15*bars[i+1]
			}
			last := len(bars) - 1
			smoothed[last] = 0.2*bars[last-1] + 0.8*bars[last]
			bars = smoothed
		}
	}
	return bars, nil
}

// audioPreview owns the reactive playback state and native audioPlayback handle
// for a single audio preview tab.
type audioPreview struct {
	path        string
	size        int64
	player      *ui.Signal[audioPlayback]
	openErr     *ui.Signal[error]
	playErr     *ui.Signal[error]
	playing     *ui.Signal[bool]
	ended       *ui.Signal[bool]
	position    *ui.Signal[time.Duration]
	duration    *ui.Signal[time.Duration]
	seek        *ui.Signal[float64]
	volume      *ui.Signal[float64]
	muted       *ui.Signal[bool]
	loop        *ui.Signal[bool]
	rate        *ui.Signal[float64]
	formatName  *ui.Signal[string]
	sampleRate  *ui.Signal[int]
	channels    *ui.Signal[int]
	peaks       *ui.Signal[[]float32]
	lastVolume  float64
	lastSeek    float64
	el          ui.Element
	offEnd      func()
	cancelPeaks context.CancelFunc
	opened      bool
	closed      bool
}

func newAudioPreview(path string, size int64) *audioPreview {
	return &audioPreview{
		path:       path,
		size:       size,
		player:     ui.NewSignal[audioPlayback](nil),
		openErr:    ui.NewSignal[error](nil),
		playErr:    ui.NewSignal[error](nil),
		playing:    ui.NewSignal(false),
		ended:      ui.NewSignal(false),
		position:   ui.NewSignal(time.Duration(0)),
		duration:   ui.NewSignal(time.Duration(0)),
		seek:       ui.NewSignal(0.0),
		volume:     ui.NewSignal(1.0),
		muted:      ui.NewSignal(false),
		loop:       ui.NewSignal(false),
		rate:       ui.NewSignal(1.0),
		formatName: ui.NewSignal(""),
		sampleRate: ui.NewSignal(0),
		channels:   ui.NewSignal(0),
		peaks:      ui.NewSignalFunc[[]float32](nil, nil),
		lastVolume: 1.0,
	}
}

func loadAudioDocument(_ context.Context, _ *app, req fileLoadRequest) (*document, error) {
	info, err := os.Stat(req.path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, loc.Error(loc.FilesInvalidAudio)
	}
	au := newAudioPreview(req.path, info.Size())
	return &document{
		path:       req.path,
		audio:      au,
		custom:     au,
		editorKind: ui.NewSignal(editorAudioPreview),
	}, nil
}

func (a *app) openAudioPlayer(path string) (*audioOpenResult, error) {
	if a != nil && a.openAudio != nil {
		return a.openAudio(path)
	}
	return openLocalAudioStream(path)
}

func (au *audioPreview) ensureOpen(a *app) {
	if au == nil || au.closed || au.opened {
		return
	}
	au.opened = true
	c := ui.Current()
	res, err := a.openAudioPlayer(au.path)
	if err != nil {
		au.openErr.Set(err)
		return
	}
	p := res.player
	au.applyPlayerVolume(p)
	p.SetLoop(au.loop.Peek())
	p.SetSpeed(au.rate.Peek())
	au.openErr.Set(nil)
	au.playErr.Set(nil)
	au.formatName.Set(res.formatName)
	au.sampleRate.Set(res.sampleRate)
	au.channels.Set(res.channels)
	au.duration.Set(p.Duration())
	au.position.Set(p.Position())
	au.lastSeek = p.Position().Seconds()
	au.seek.Set(au.lastSeek)
	au.playing.Set(p.Playing())
	au.ended.Set(false)
	au.offEnd = p.OnEnd(func() {
		c.Post(func() {
			if au.closed || au.player.Peek() != p {
				return
			}
			au.playing.Set(false)
			if err := p.Err(); err != nil {
				au.playErr.Set(err)
				return
			}
			au.ended.Set(true)
			dur := p.Duration()
			if dur > 0 {
				au.position.Set(dur)
				au.lastSeek = dur.Seconds()
				au.seek.Set(au.lastSeek)
			}
		})
	})
	au.player.Set(p)

	// Decode waveform peaks asynchronously only for real local files.
	if a == nil || a.openAudio == nil {
		ctx, cancel := context.WithCancel(context.Background())
		au.cancelPeaks = cancel
		path := au.path
		go func() {
			bars, err := decodeAudioWaveformPeaks(path, audioWaveformBars)
			if err != nil || len(bars) == 0 || ctx.Err() != nil {
				return
			}
			c.Post(func() {
				if ctx.Err() != nil || au.closed {
					return
				}
				au.peaks.Set(bars)
			})
		}()
	}
}

func (au *audioPreview) applyPlayerVolume(p audioPlayback) {
	if p == nil {
		return
	}
	if au.muted.Peek() {
		p.SetVolume(0)
	} else {
		p.SetVolume(au.volume.Peek())
	}
}

func (au *audioPreview) syncFromPlayer() {
	if au == nil || au.closed {
		return
	}
	p := au.player.Peek()
	if p == nil {
		return
	}
	if err := p.Err(); err != nil {
		au.playErr.Set(err)
		au.playing.Set(false)
		return
	}
	pos := p.Position()
	dur := p.Duration()
	if dur > 0 && pos > dur {
		pos = dur
	}
	au.duration.Set(dur)
	au.position.Set(pos)
	au.lastSeek = pos.Seconds()
	au.seek.Set(au.lastSeek)
	playing := p.Playing()
	au.playing.Set(playing)
	if !playing && dur > 0 && pos >= dur && !au.loop.Peek() {
		au.ended.Set(true)
	}
}

func (au *audioPreview) reload(a *app) {
	if au == nil {
		return
	}
	au.close()
	au.openErr.Set(nil)
	au.playErr.Set(nil)
	au.playing.Set(false)
	au.ended.Set(false)
	au.position.Set(0)
	au.duration.Set(0)
	au.lastSeek = 0
	au.seek.Set(0)
	au.peaks.Set(nil)
	au.opened = false
	au.closed = false
	au.ensureOpen(a)
}

func (au *audioPreview) close() {
	if au == nil {
		return
	}
	au.closed = true
	if au.cancelPeaks != nil {
		au.cancelPeaks()
		au.cancelPeaks = nil
	}
	if au.offEnd != nil {
		au.offEnd()
		au.offEnd = nil
	}
	if p := au.player.Peek(); p != nil {
		_ = p.Close()
		au.player.Set(nil)
	}
	au.playing.Set(false)
}

func (au *audioPreview) focus() bool {
	if au != nil && au.el.Valid() {
		au.el.Focus()
		return true
	}
	return false
}

func (au *audioPreview) togglePlay() {
	if au == nil {
		return
	}
	p := au.player.Peek()
	if p == nil {
		return
	}
	if p.Playing() {
		p.Pause()
		au.playing.Set(false)
		return
	}
	if au.ended.Peek() {
		au.ended.Set(false)
		au.lastSeek = 0
		au.seek.Set(0)
		au.position.Set(0)
		p.Seek(0)
	}
	au.playErr.Set(nil)
	p.Play()
	au.playing.Set(p.Playing())
}

func (au *audioPreview) pause() {
	if au == nil {
		return
	}
	if p := au.player.Peek(); p != nil && p.Playing() {
		p.Pause()
		au.playing.Set(false)
	}
}

func (au *audioPreview) toggleMute() {
	if au == nil {
		return
	}
	p := au.player.Peek()
	next := !au.muted.Peek()
	if !next && au.volume.Peek() <= 0 {
		vol := au.lastVolume
		if vol <= 0 {
			vol = 1
		}
		au.volume.Set(vol)
	}
	au.muted.Set(next)
	au.applyPlayerVolume(p)
}

func (au *audioPreview) adjustVolume(delta float64) {
	if au == nil {
		return
	}
	base := au.volume.Peek()
	if au.muted.Peek() && delta > 0 {
		base = 0
	}
	au.applyVolume(min(max(base+delta, 0), 1))
}

func (au *audioPreview) applyVolume(vol float64) {
	if au == nil {
		return
	}
	vol = min(max(vol, 0), 1)
	if vol > 0 {
		au.lastVolume = vol
		if au.muted.Peek() {
			au.muted.Set(false)
		}
	} else if !au.muted.Peek() {
		au.muted.Set(true)
	}
	au.volume.Set(vol)
	au.applyPlayerVolume(au.player.Peek())
}

func (au *audioPreview) toggleLoop() {
	if au == nil {
		return
	}
	next := !au.loop.Peek()
	au.loop.Set(next)
	if p := au.player.Peek(); p != nil {
		p.SetLoop(next)
	}
}

func (au *audioPreview) setRate(r float64) {
	if au == nil || r <= 0 {
		return
	}
	au.rate.Set(r)
	if p := au.player.Peek(); p != nil {
		p.SetSpeed(r)
	}
}

func (au *audioPreview) seekTo(target time.Duration) {
	if au == nil {
		return
	}
	p := au.player.Peek()
	if p == nil {
		return
	}
	if target < 0 {
		target = 0
	}
	if dur := au.duration.Peek(); dur > 0 && target > dur {
		target = dur
	}
	au.ended.Set(false)
	au.playErr.Set(nil)
	au.position.Set(target)
	au.lastSeek = target.Seconds()
	au.seek.Set(au.lastSeek)
	p.Seek(target)
}

func (au *audioPreview) stepSeek(delta time.Duration) {
	if au == nil {
		return
	}
	p := au.player.Peek()
	if p == nil {
		return
	}
	au.seekTo(p.Position() + delta)
}

func isUnsupportedAudioErr(err error) bool {
	return errors.Is(err, audio.ErrFormat)
}
