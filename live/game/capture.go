package game

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"time"

	"github.com/FRFlo/lugo/live"
)

type region struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// captureResult is returned by game.capture. The MCP layer shows the image of
// a result that implements ImagePNG.
type captureResult struct {
	Path         string    `json:"path"`
	Width        int       `json:"width"`
	Height       int       `json:"height"`
	SourceWidth  int       `json:"sourceWidth"`
	SourceHeight int       `json:"sourceHeight"`
	Bytes        int       `json:"bytes"`
	Time         time.Time `json:"time"`
	png          []byte
}

func (r captureResult) ImagePNG() ([]byte, error) { return r.png, nil }

// frameCheck says whether a frame shows anything: a black or uniform frame is
// what a protected or minimized window produces.
func frameCheck(img *image.RGBA) (bool, string) {
	b := img.Bounds()
	if b.Empty() {
		return false, "the frame is empty"
	}
	// About 4000 samples are enough to see that nothing varies.
	stepX, stepY := max(b.Dx()/64, 1), max(b.Dy()/64, 1)
	first := img.RGBAAt(b.Min.X, b.Min.Y)
	var lo, hi uint8 = 255, 0
	uniform := true
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			c := img.RGBAAt(x, y)
			for _, v := range [3]uint8{c.R, c.G, c.B} {
				lo, hi = min(lo, v), max(hi, v)
			}
			if absDiff(c.R, first.R) > 2 || absDiff(c.G, first.G) > 2 || absDiff(c.B, first.B) > 2 {
				uniform = false
			}
		}
	}
	switch {
	case uniform && hi <= 8:
		return false, "the frame is entirely black"
	case uniform:
		return false, "the frame is a single uniform colour"
	}
	return true, ""
}

func absDiff(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

// downscale shrinks an image to maxWidth pixels by averaging the source pixels
// of each target pixel. It never enlarges.
func downscale(src *image.RGBA, maxWidth int) *image.RGBA {
	b := src.Bounds()
	if maxWidth <= 0 || b.Dx() <= maxWidth {
		return src
	}
	w, h := maxWidth, max(b.Dy()*maxWidth/b.Dx(), 1)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0, y1 := b.Min.Y+y*b.Dy()/h, b.Min.Y+(y+1)*b.Dy()/h
		for x := 0; x < w; x++ {
			x0, x1 := b.Min.X+x*b.Dx()/w, b.Min.X+(x+1)*b.Dx()/w
			var r, g, bl, n int
			for sy := y0; sy < max(y1, y0+1); sy++ {
				for sx := x0; sx < max(x1, x0+1); sx++ {
					c := src.RGBAAt(sx, sy)
					r, g, bl, n = r+int(c.R), g+int(c.G), bl+int(c.B), n+1
				}
			}
			i := dst.PixOffset(x, y)
			dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = uint8(r/n), uint8(g/n), uint8(bl/n), 255
		}
	}
	return dst
}

// clip restricts a region to the client area.
func clip(area rect, r *region) (rect, error) {
	if r == nil {
		return area, nil
	}
	if r.Width <= 0 || r.Height <= 0 || r.X < 0 || r.Y < 0 || r.X+r.Width > area.W || r.Y+r.Height > area.H {
		return rect{}, live.Errorf(live.CodeInvalid, "the region must lie inside the game's client area of %dx%d pixels", area.W, area.H)
	}
	return rect{area.X + r.X, area.Y + r.Y, r.Width, r.Height}, nil
}

// frame takes one picture of the game's client area. The game must be the
// foreground window before and after: the screen is copied as composed, and
// anything covering the game would end up in the picture.
func (m *manager) frame(win window, r *region) (*image.RGBA, error) {
	foreground := func() bool {
		fg, err := m.p.sys.Foreground()
		return err == nil && fg.Handle == win.Handle && isGameWindow(fg)
	}
	area, err := m.p.sys.Client(win.Handle)
	if err != nil {
		return nil, err
	}
	if area, err = clip(area, r); err != nil {
		return nil, err
	}
	if !foreground() {
		return nil, covered()
	}
	img, err := m.p.grab.Grab(area)
	if err != nil {
		return nil, live.Errorf(live.CodeFailed, "capture failed: %v", err)
	}
	if !foreground() {
		return nil, covered()
	}
	return img, nil
}

func covered() error {
	return live.Errorf(live.CodeUnavailable, "the game is not the foreground window, so the screen would show something else")
}

func (m *manager) capturePNG(ctx context.Context, t *target, r *region, maxWidth int) (captureResult, error) {
	if maxWidth < 0 || maxWidth > 7680 {
		return captureResult{}, live.Errorf(live.CodeInvalid, "maxWidth is 1 to 7680")
	}
	t.input.mu.Lock()
	win, err := t.input.acquire(ctx)
	t.input.mu.Unlock()
	if err != nil {
		return captureResult{}, err
	}
	img, err := m.frame(win, r)
	if err != nil {
		return captureResult{}, err
	}
	if ok, why := frameCheck(img); !ok {
		return captureResult{}, live.Errorf(live.CodeFailed, "unreliable capture: %s", why).
			WithHint("The game may be in exclusive fullscreen, minimized or still loading. Use borderless windowed mode.")
	}
	res := captureResult{Time: time.Now(), SourceWidth: img.Bounds().Dx(), SourceHeight: img.Bounds().Dy()}
	img = downscale(img, maxWidth)
	res.Width, res.Height = img.Bounds().Dx(), img.Bounds().Dy()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return res, err
	}
	res.png, res.Bytes = buf.Bytes(), buf.Len()
	if res.Path, err = m.env.Artifact("captures", "capture-"+sanitize(t.cfg.Name)+"-"+res.Time.Format("20060102-150405.000")+".png"); err != nil {
		return res, err
	}
	return res, writeFile(res.Path, res.png)
}
