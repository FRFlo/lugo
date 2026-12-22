package game

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

func TestDownscaleAveragesBlocks(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			v := uint8(0)
			if (x+y)%2 == 0 {
				v = 200
			}
			src.SetRGBA(x, y, color.RGBA{v, v, 100, 255})
		}
	}
	dst := downscale(src, 2)
	if b := dst.Bounds(); b.Dx() != 2 || b.Dy() != 2 {
		t.Fatalf("size = %v", b)
	}
	if c := dst.RGBAAt(1, 1); c != (color.RGBA{100, 100, 100, 255}) {
		t.Fatalf("pixel = %v", c)
	}
	if downscale(src, 10) != src || downscale(src, 0) != src {
		t.Fatal("an image that already fits must be returned unchanged")
	}
	wide := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	if b := downscale(wide, 640).Bounds(); b.Dx() != 640 || b.Dy() != 360 {
		t.Fatalf("aspect ratio lost: %v", b)
	}
	if b := downscale(image.NewRGBA(image.Rect(0, 0, 100, 1)), 3).Bounds(); b.Dy() != 1 {
		t.Fatalf("thin image: %v", b)
	}
}

func TestFrameCheck(t *testing.T) {
	black := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for i := 3; i < len(black.Pix); i += 4 {
		black.Pix[i] = 255
	}
	if ok, why := frameCheck(black); ok || why == "" {
		t.Fatalf("black frame accepted: %q", why)
	}
	grey := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for i := range grey.Pix {
		grey.Pix[i] = 128
	}
	if ok, _ := frameCheck(grey); ok {
		t.Fatal("uniform frame accepted")
	}
	if ok, _ := frameCheck(gradient(1, rect{W: 100, H: 100})); !ok {
		t.Fatal("a real picture was rejected")
	}
	// A single bright pixel in a dark frame is still a picture.
	black.SetRGBA(50, 50, color.RGBA{255, 255, 255, 255})
	if ok, _ := frameCheck(black); !ok {
		t.Fatal("a frame with content was rejected")
	}
}

func TestCaptureWritesPNGOfTheClientArea(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.sys.setForeground(notepadWin) // the game must be brought to the front first
	out, err := r.call(t, "game.capture", `{"maxWidth":100}`)
	if err != nil {
		t.Fatal(err)
	}
	res := out.(captureResult)
	if res.Width != 100 || res.Height != 50 || res.SourceWidth != 200 || res.SourceHeight != 100 || res.Time.IsZero() {
		t.Fatalf("result = %+v", res)
	}
	if got := r.grab.rects[0]; got != (rect{10, 20, 200, 100}) {
		t.Fatalf("grabbed %+v", got)
	}
	data, err := res.ImagePNG()
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds().Dx() != 100 {
		t.Fatalf("png: %v %v", img, err)
	}
	if onDisk, err := os.ReadFile(res.Path); err != nil || !bytes.Equal(onDisk, data) || res.Bytes != len(data) {
		t.Fatalf("file %s: %v", res.Path, err)
	}
	if _, err := r.call(t, "game.capture", `{"region":{"x":20,"y":10,"width":50,"height":40}}`); err != nil {
		t.Fatal(err)
	}
	if got := r.grab.rects[1]; got != (rect{30, 30, 50, 40}) {
		t.Fatalf("region grabbed %+v", got)
	}
	if _, err := r.call(t, "game.capture", `{"region":{"x":190,"y":10,"width":50,"height":40}}`); code(err) != live.CodeInvalid {
		t.Fatalf("region outside: %v", err)
	}
}

func TestCaptureReportsUnreliableFrames(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.grab.img = func(_ int, rc rect) *image.RGBA { return image.NewRGBA(image.Rect(0, 0, rc.W, rc.H)) }
	_, err := r.call(t, "game.capture", `{}`)
	if code(err) != live.CodeFailed || err == nil || !contains(err.Error(), "unreliable") {
		t.Fatalf("err = %v", err)
	}
}

func TestCaptureNeverShowsAnotherApplication(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.sys.focusable = false
	r.sys.setForeground(notepadWin)
	if _, err := r.call(t, "game.capture", `{}`); code(err) != live.CodeUnavailable || len(r.grab.rects) != 0 {
		t.Fatalf("err = %v, grabs = %d", err, len(r.grab.rects))
	}
	// The game is covered while the screen is copied.
	r.sys.setForeground(gameWin)
	r.grab.img = func(n int, rc rect) *image.RGBA {
		r.sys.setForeground(notepadWin)
		return gradient(n, rc)
	}
	if _, err := r.call(t, "game.capture", `{}`); code(err) != live.CodeUnavailable {
		t.Fatalf("covered during capture: %v", err)
	}
}

func TestRecordWritesAnAVI(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	out, err := r.call(t, "game.record", `{"action":"start","fps":10,"maxWidth":100}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.call(t, "game.record", `{"action":"start"}`); code(err) != live.CodeInvalid {
		t.Fatalf("second start: %v", err)
	}
	time.Sleep(350 * time.Millisecond)
	// Frames taken while another window is in front are skipped, not recorded.
	r.sys.setForeground(notepadWin)
	time.Sleep(250 * time.Millisecond)
	stopped, err := r.call(t, "game.record", `{"action":"stop"}`)
	if err != nil {
		t.Fatal(err)
	}
	res := stopped.(recordResult)
	if res.Recording || res.Path != out.(recordResult).Path || res.Frames < 3 || res.Skipped == 0 || res.StoppedBy != "stop" || res.Width != 100 || res.Height != 50 {
		t.Fatalf("result = %+v", res)
	}
	data, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	info := parseAVI(t, data)
	if info.frames != res.Frames || info.width != 100 || info.height != 50 || info.fps != 10 {
		t.Fatalf("avi = %+v, result %+v", info, res)
	}
	if int64(len(data)) != res.Bytes {
		t.Fatalf("bytes %d != %d", len(data), res.Bytes)
	}
	if _, err := r.call(t, "game.record", `{"action":"stop"}`); err != nil {
		t.Fatalf("stopping twice returns the video again: %v", err)
	}
}

func TestEmergencyStopEndsRecording(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.m.releaseOnStop()
	if _, err := r.call(t, "game.record", `{"action":"start","fps":10}`); err != nil {
		t.Fatal(err)
	}
	r.env.Registry.Stop("test")
	select {
	case <-r.target().rec.done:
	case <-time.After(2 * time.Second):
		t.Fatal("recording still running")
	}
}

func contains(s, sub string) bool { return bytes.Contains([]byte(s), []byte(sub)) }
