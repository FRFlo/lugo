package nui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"time"

	"github.com/FRFlo/lugo/live"
)

// screenshot is the result of nui.screenshot. The MCP layer returns the image
// itself; the JSON form carries only the facts.
type screenshot struct {
	Path     string `json:"path"`
	Resource string `json:"resource,omitempty"`
	Scope    string `json:"scope"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	png      []byte
}

func (s *screenshot) ImagePNG() ([]byte, error) { return s.png, nil }

func (f *feature) screenshot(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		base
		locator
		TimeoutMs int `json:"timeoutMs"`
	}
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	m, err := f.manager(a.Client)
	if err != nil {
		return nil, err
	}
	shot := &screenshot{Scope: "layer"}
	var p *page
	params := map[string]any{"format": "png", "fromSurface": true}
	switch {
	case a.Resource == "" && a.locator.empty():
		if p, err = m.rootPage(ctx); err != nil {
			return nil, err
		}
	default:
		l, err := m.resolve(ctx, a.Resource)
		if err != nil {
			return nil, err
		}
		p, shot.Resource = l.p, l.resource
		off, err := l.p.offset(ctx, l.f)
		if err != nil {
			return nil, err
		}
		clip := boxRect{X: off.X, Y: off.Y}
		if a.locator.empty() {
			var info struct {
				Viewport struct{ W, H float64 } `json:"viewport"`
			}
			if err := l.p.dom(ctx, l.f, "frameInfo", nil, &info); err != nil {
				return nil, err
			}
			clip.W, clip.H, shot.Scope = info.Viewport.W, info.Viewport.H, "resource"
		} else {
			el, err := l.find(ctx, a.locator, locateOptions{timeout: timeout(a.TimeoutMs, defaultLocate), passive: true})
			if err != nil {
				return nil, err
			}
			if !el.Visible {
				return nil, live.Errorf(live.CodeFailed, "%s is not visible, so there is nothing to capture", el)
			}
			clip = boxRect{off.X + el.Rect.X, off.Y + el.Rect.Y, el.Rect.W, el.Rect.H}
			shot.Scope = "element"
		}
		params["clip"] = map[string]any{"x": clip.X, "y": clip.Y, "width": clip.W, "height": clip.H, "scale": 1}
	}
	// NUI is drawn over the game: keep the page background transparent.
	p.c.call(ctx, "", "Emulation.setDefaultBackgroundColorOverride", map[string]any{"color": map[string]any{"r": 0, "g": 0, "b": 0, "a": 0}}, nil)
	defer p.c.call(context.WithoutCancel(ctx), "", "Emulation.setDefaultBackgroundColorOverride", nil, nil)
	var res struct {
		Data string `json:"data"`
	}
	if err := p.c.call(ctx, "", "Page.captureScreenshot", params, &res); err != nil {
		return nil, err
	}
	if shot.png, err = base64.StdEncoding.DecodeString(res.Data); err != nil {
		return nil, live.Errorf(live.CodeFailed, "the screenshot is not valid base64")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(shot.png))
	if err != nil {
		return nil, live.Errorf(live.CodeFailed, "the browser returned an invalid PNG: %v", err)
	}
	shot.Width, shot.Height = cfg.Width, cfg.Height
	if shot.Path, err = f.env.Artifact("nui", fmt.Sprintf("nui-%d.png", time.Now().UnixMilli())); err != nil {
		return nil, err
	}
	if err := os.WriteFile(shot.Path, shot.png, 0o600); err != nil {
		return nil, err
	}
	return shot, nil
}

func (f *feature) reload(ctx context.Context, raw json.RawMessage) (any, error) {
	var a base
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	m, err := f.manager(a.Client)
	if err != nil {
		return nil, err
	}
	l, err := m.resolve(ctx, a.Resource)
	if err != nil {
		return nil, err
	}
	if l.f.Parent == "" {
		return nil, live.Errorf(live.CodeUnsupported, "%s is the top page of its browser: reloading it would reload every resource page at once", l.resource).
			WithHint("Restart the resource instead, which recreates its frame.")
	}
	session, ok := l.p.sessionOf(ctx, l.f.ID)
	if !ok {
		return nil, live.Errorf(live.CodeUnavailable, "the frame has no document yet")
	}
	old, _ := l.p.defaultCtx(ctx, l.f.ID, 0)
	var nav struct {
		Error string `json:"errorText"`
	}
	if err := l.p.c.call(ctx, session, "Page.navigate", map[string]any{"url": l.f.URL, "frameId": l.f.ID}, &nav); err != nil {
		return nil, err
	}
	if nav.Error != "" {
		return nil, live.Errorf(live.CodeFailed, "the page could not be reloaded: %s", nav.Error)
	}
	fresh := l.p.await(ctx, 10*time.Second, func() bool {
		for _, c := range l.p.ctxs {
			if c.Frame == l.f.ID && c.Default && c.ID != old.ID && c.Session == session {
				return true
			}
		}
		return false
	})
	if !fresh {
		return nil, live.Errorf(live.CodeTimeout, "%s did not load a new document", l.resource)
	}
	for ctx.Err() == nil {
		value, err := l.p.eval(ctx, l.f.ID, "document.readyState", false)
		if err == nil && string(value.Value) == `"complete"` {
			return map[string]any{"resource": l.resource, "reloaded": true, "confirmed": true, "url": publicURL(l.f.URL),
				"note": "Only this resource's page was reloaded. Its state is gone: the resource may have to send its data again."}, nil
		}
		if !pause(ctx, 50*time.Millisecond) {
			break
		}
	}
	return nil, live.Errorf(live.CodeTimeout, "%s did not finish loading", l.resource)
}
