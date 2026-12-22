package nui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/FRFlo/lugo/live"
)

const (
	pollInterval   = 60 * time.Millisecond
	defaultLocate  = 3 * time.Second
	maxActionDelay = 60 * time.Second
)

type base struct {
	Client   string `json:"client"`
	Resource string `json:"resource"`
}

type locator struct {
	Ref      string `json:"ref,omitempty"`
	Selector string `json:"selector,omitempty"`
	Role     string `json:"role,omitempty"`
	Name     string `json:"name,omitempty"`
	Text     string `json:"text,omitempty"`
	Exact    bool   `json:"exact,omitempty"`
}

func (l locator) empty() bool { return l == locator{} }

func (l locator) String() string {
	var parts []string
	for _, kv := range [][2]string{{"ref", l.Ref}, {"selector", l.Selector}, {"role", l.Role}, {"name", l.Name}, {"text", l.Text}} {
		if kv[1] != "" {
			parts = append(parts, fmt.Sprintf("%s=%q", kv[0], kv[1]))
		}
	}
	return strings.Join(parts, " ")
}

type element struct {
	Ref        string  `json:"ref"`
	Tag        string  `json:"tag"`
	Role       string  `json:"role,omitempty"`
	Name       string  `json:"name,omitempty"`
	Rect       boxRect `json:"rect"`
	Visible    bool    `json:"visible"`
	Enabled    bool    `json:"enabled"`
	Editable   bool    `json:"editable,omitempty"`
	InViewport bool    `json:"inViewport,omitempty"`
	Center     point   `json:"center"`
	Covered    *struct {
		By  string `json:"by"`
		Ref string `json:"ref"`
	} `json:"covered,omitempty"`
}

// boxRect is a box in the coordinates of one frame's viewport.
type boxRect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

type findSpec struct {
	locator
	Scroll  bool `json:"scroll,omitempty"`
	Lenient bool `json:"lenient,omitempty"`
}

type findResult struct {
	Status     string    `json:"status"`
	Count      int       `json:"count"`
	Candidates []element `json:"candidates"`
	Element    *element  `json:"element"`
}

// brief is what an action reports about its target.
type brief struct {
	Ref  string  `json:"ref"`
	Tag  string  `json:"tag"`
	Role string  `json:"role,omitempty"`
	Name string  `json:"name,omitempty"`
	Rect boxRect `json:"rect"`
}

func (e *element) brief() *brief {
	return &brief{Ref: e.Ref, Tag: e.Tag, Role: e.Role, Name: e.Name, Rect: e.Rect}
}

func (e element) String() string {
	return fmt.Sprintf("%s %s %q (ref %s)", e.Tag, e.Role, e.Name, e.Ref)
}

// target is an element ready to be acted on, with the frame it lives in.
type target struct {
	located
	el  element
	off point // origin of the frame's viewport in the page viewport
}

// abs converts a point of the frame's viewport to page coordinates.
func (t target) abs(x, y float64) point { return point{x + t.off.X, y + t.off.Y} }

type locateOptions struct {
	timeout time.Duration
	enabled bool
	// passive returns the element as soon as it exists, shown or not, for
	// inspection rather than action.
	passive bool
}

func timeout(ms int, fallback time.Duration) time.Duration {
	if ms <= 0 {
		return fallback
	}
	return min(time.Duration(ms)*time.Millisecond, maxActionDelay)
}

// find waits briefly for exactly one element that a user could act on: shown,
// enabled when it matters, inside the viewport, still and not covered. An
// ambiguous locator fails at once, with the candidates.
func (l located) find(ctx context.Context, loc locator, opt locateOptions) (*element, error) {
	if loc.empty() {
		return nil, live.Errorf(live.CodeInvalid, "give ref, selector, role, name or text to designate the element")
	}
	deadline := time.Now().Add(opt.timeout)
	var previous *boxRect
	for {
		var res findResult
		if err := l.p.dom(ctx, l.f, "find", findSpec{locator: loc, Scroll: true}, &res); err != nil {
			return nil, err
		}
		problem := "no element matches " + loc.String()
		code := live.CodeNotFound
		if opt.passive && res.Element != nil {
			return res.Element, nil
		}
		switch res.Status {
		case "ambiguous":
			lines := make([]string, len(res.Candidates))
			for i, c := range res.Candidates {
				lines[i] = "  " + c.String()
			}
			return nil, live.Errorf(live.CodeInvalid, "%d elements match %s:\n%s", res.Count, loc, strings.Join(lines, "\n")).
				WithHint("Repeat the call with the ref of the one you mean.")
		case "hidden":
			problem, code = fmt.Sprintf("the element matching %s is not visible", loc), live.CodeFailed
		case "ok":
			e := res.Element
			code = live.CodeFailed
			switch {
			case !e.Visible:
				problem = fmt.Sprintf("%s is not visible", e)
			case opt.enabled && !e.Enabled:
				problem = fmt.Sprintf("%s is disabled", e)
			case !e.InViewport:
				problem = fmt.Sprintf("%s is outside the visible area", e)
			case e.Covered != nil:
				problem = fmt.Sprintf("%s is covered by %s (ref %s)", e, e.Covered.By, e.Covered.Ref)
			case previous == nil || *previous != e.Rect:
				problem = fmt.Sprintf("%s is still moving", e)
			default:
				return e, nil
			}
			previous = &e.Rect
		}
		if res.Status != "ok" {
			previous = nil
		}
		if !time.Now().Before(deadline) || !pause(ctx, pollInterval) {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, live.Errorf(code, "%s (waited %s)", problem, opt.timeout)
		}
	}
}

// target resolves the frame and the element of an action.
func (f *feature) target(ctx context.Context, b base, loc locator, opt locateOptions, needOffset bool) (*manager, *target, error) {
	m, err := f.manager(b.Client)
	if err != nil {
		return nil, nil, err
	}
	l, err := m.resolve(ctx, b.Resource)
	if err != nil {
		return nil, nil, err
	}
	el, err := l.find(ctx, loc, opt)
	if err != nil {
		return nil, nil, err
	}
	t := &target{located: l, el: *el}
	if needOffset {
		if t.off, err = l.p.offset(ctx, l.f); err != nil {
			return nil, nil, err
		}
	}
	return m, t, nil
}
