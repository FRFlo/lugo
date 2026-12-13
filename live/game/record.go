package game

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"os"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
)

const (
	maxVideoBytes = 64 << 20
	recordStop    = 5 * time.Second
)

type recordResult struct {
	Recording  bool   `json:"recording"`
	Path       string `json:"path"`
	Frames     int    `json:"frames"`
	Skipped    int    `json:"skippedFrames,omitempty"`
	DurationMs int64  `json:"durationMs"`
	Bytes      int64  `json:"bytes"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	FPS        int    `json:"fps"`
	// StoppedBy is stop, duration, size, focus or the reason of a failure.
	StoppedBy string `json:"stoppedBy,omitempty"`
}

type recorder struct {
	mu     sync.Mutex // start and stop
	cmu    sync.Mutex // cancel, so that an emergency stop never waits for mu
	cancel context.CancelFunc
	done   chan struct{}
	result recordResult // complete once done is closed
}

type recordArgs struct {
	FPS        int `json:"fps"`
	MaxSeconds int `json:"maxSeconds"`
	MaxWidth   int `json:"maxWidth"`
}

func (a *recordArgs) validate() error {
	for _, v := range []struct {
		value    *int
		fallback int
		low, max int
		name     string
	}{{&a.FPS, 5, 1, 10, "fps"}, {&a.MaxSeconds, 10, 1, 30, "maxSeconds"}, {&a.MaxWidth, 640, 64, 1920, "maxWidth"}} {
		if *v.value == 0 {
			*v.value = v.fallback
		}
		if *v.value < v.low || *v.value > v.max {
			return live.Errorf(live.CodeInvalid, "%s is %d to %d", v.name, v.low, v.max)
		}
	}
	return nil
}

func (m *manager) startRecording(ctx context.Context, t *target, a recordArgs) (recordResult, error) {
	if err := a.validate(); err != nil {
		return recordResult{}, err
	}
	r := &t.rec
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil && !isDone(r.done) {
		return recordResult{}, live.Errorf(live.CodeInvalid, "a recording is already running: stop it first")
	}
	t.input.mu.Lock()
	win, err := t.input.acquire(ctx)
	t.input.mu.Unlock()
	if err != nil {
		return recordResult{}, err
	}
	first, err := m.frame(win, nil)
	if err != nil {
		return recordResult{}, err
	}
	if ok, why := frameCheck(first); !ok {
		return recordResult{}, live.Errorf(live.CodeFailed, "unreliable capture: %s", why).
			WithHint("The game may be in exclusive fullscreen, minimized or still loading. Use borderless windowed mode.")
	}
	first = downscale(first, a.MaxWidth)
	started := time.Now()
	path, err := m.env.Artifact("videos", "video-"+sanitize(t.cfg.Name)+"-"+started.Format("20060102-150405")+".avi")
	if err != nil {
		return recordResult{}, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return recordResult{}, err
	}
	b := first.Bounds()
	video, err := newAVIWriter(file, b.Dx(), b.Dy(), a.FPS, maxVideoBytes)
	if err != nil {
		file.Close()
		return recordResult{}, err
	}
	res := recordResult{Recording: true, Path: path, Width: b.Dx(), Height: b.Dy(), FPS: a.FPS}
	runCtx, cancel := context.WithTimeout(m.env.Context, time.Duration(a.MaxSeconds)*time.Second)
	r.cmu.Lock()
	r.cancel, r.done = cancel, make(chan struct{})
	r.cmu.Unlock()
	go func() {
		defer close(r.done)
		defer cancel()
		done := m.recordFrames(runCtx, win, a, video, first, started)
		done.Path, done.Width, done.Height, done.FPS = path, res.Width, res.Height, a.FPS
		if err := video.Close(); err != nil && done.StoppedBy == "" {
			done.StoppedBy = "cannot write the video: " + err.Error()
		}
		if info, err := file.Stat(); err == nil {
			done.Bytes = info.Size()
		}
		file.Close()
		r.result = done
	}()
	m.note(t, "game.record", "recording started")
	return res, nil
}

// recordFrames captures until runCtx ends. Frames taken while the game is not
// in front are skipped, never recorded.
func (m *manager) recordFrames(ctx context.Context, win window, a recordArgs, video *aviWriter, first *image.RGBA, started time.Time) (res recordResult) {
	ticker := time.NewTicker(time.Second / time.Duration(a.FPS))
	defer ticker.Stop()
	img := first
	for {
		if img != nil {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 70}); err == nil && img.Bounds().Dx() == video.width && img.Bounds().Dy() == video.height {
				switch err := video.Add(buf.Bytes()); {
				case err == errAVIFull:
					res.StoppedBy = "size"
				case err != nil:
					res.StoppedBy = "cannot write the video: " + err.Error()
				}
			} else {
				res.Skipped++
			}
		}
		res.Frames, res.DurationMs = video.Frames(), time.Since(started).Milliseconds()
		if res.StoppedBy != "" {
			return res
		}
		select {
		case <-ctx.Done():
			res.StoppedBy = "duration"
			if ctx.Err() == context.Canceled {
				res.StoppedBy = "stop"
			}
			return res
		case <-ticker.C:
		}
		var err error
		if img, err = m.frame(win, nil); err == nil {
			img = downscale(img, a.MaxWidth)
		} else {
			img = nil
			res.Skipped++
			if _, gone := m.p.sys.Client(win.Handle); gone != nil {
				res.StoppedBy = "the game window is gone"
			}
		}
	}
}

// halt ends a running recording without waiting for it.
func (r *recorder) halt() {
	r.cmu.Lock()
	defer r.cmu.Unlock()
	if r.cancel != nil {
		r.cancel()
	}
}

func isDone(done chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

// stopRecording finishes the recording and returns its video. After a recording
// ended by itself it returns that video.
func (m *manager) stopRecording(t *target) (recordResult, error) {
	r := &t.rec
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel == nil {
		return recordResult{}, live.Errorf(live.CodeNotFound, "no recording was started")
	}
	r.cancel()
	select {
	case <-r.done:
	case <-time.After(recordStop):
		return recordResult{}, live.Errorf(live.CodeTimeout, "the recording did not stop in time")
	}
	m.note(t, "game.record", "recording stopped: "+r.result.StoppedBy)
	return r.result, nil
}
