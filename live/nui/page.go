package nui

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
)

var (
	//go:embed js/hooks.js
	hooksJS string
	//go:embed js/dom.js
	domJS string
)

const (
	bindingName = "__lugoNuiReport"
	worldName   = "lugo"
	// minSlow is the shortest request kept for nui.network.
	minSlow = 200 * time.Millisecond
)

type frame struct {
	ID, Parent, URL, Name string
}

type execCtx struct {
	ID      int64
	Session string
	Frame   string
	World   string
	Default bool
}

type ctxKey struct {
	Session string
	ID      int64
}

type pendingRequest struct {
	url, method, frame string
	started            float64
	status             int
}

// page is one DevTools page target. Frames of the same process and frames that
// were moved to their own process (sessions, with flattened auto-attach) look
// the same to callers: a frame is found by id, and its execution contexts say
// which session to talk to.
type page struct {
	m      *manager
	target string
	c      *conn

	mu       sync.Mutex
	frames   map[string]*frame
	ctxs     map[ctxKey]execCtx
	worlds   map[string]ctxKey // frame -> isolated world holding the helper
	domOn    map[string]bool
	requests map[string]*pendingRequest
	changed  chan struct{}

	worldMu sync.Mutex
}

func newPage(ctx, life context.Context, m *manager, target, wsURL string) (*page, error) {
	p := &page{m: m, target: target, frames: map[string]*frame{}, ctxs: map[ctxKey]execCtx{}, worlds: map[string]ctxKey{},
		domOn: map[string]bool{}, requests: map[string]*pendingRequest{}, changed: make(chan struct{})}
	c, err := dial(ctx, life, wsURL, p.event)
	if err != nil {
		return nil, err
	}
	p.c = c
	if err := p.enable(ctx, ""); err != nil {
		c.close()
		return nil, err
	}
	return p, nil
}

// enable starts observing one session: console, network, frames and the
// recorder, and asks for the sessions of out-of-process frames.
func (p *page) enable(ctx context.Context, session string) error {
	steps := []struct {
		method string
		params any
	}{
		{"Runtime.enable", nil},
		{"Runtime.addBinding", map[string]any{"name": bindingName}},
		{"Page.enable", nil},
		{"Network.enable", map[string]any{"maxTotalBufferSize": 1 << 20, "maxResourceBufferSize": 1 << 18}},
		{"Log.enable", nil},
		{"Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": hooksJS}},
		{"Target.setAutoAttach", map[string]any{"autoAttach": true, "waitForDebuggerOnStart": false, "flatten": true}},
	}
	for _, step := range steps {
		if err := p.c.call(ctx, session, step.method, step.params, nil); err != nil {
			return fmt.Errorf("%s: %w", step.method, err)
		}
	}
	var tree struct {
		FrameTree frameTree `json:"frameTree"`
	}
	if err := p.c.call(ctx, session, "Page.getFrameTree", nil, &tree); err != nil {
		return err
	}
	p.mu.Lock()
	p.addTree(tree.FrameTree)
	var existing []execCtx
	for _, c := range p.ctxs {
		if c.Session == session && c.Default {
			existing = append(existing, c)
		}
	}
	p.mu.Unlock()
	// Frames that were loaded before we connected never ran the recorder.
	for _, c := range existing {
		p.c.call(ctx, session, "Runtime.evaluate", map[string]any{"expression": hooksJS, "contextId": c.ID}, nil)
	}
	return nil
}

type frameTree struct {
	Frame struct {
		ID       string `json:"id"`
		ParentID string `json:"parentId"`
		URL      string `json:"url"`
		Name     string `json:"name"`
	} `json:"frame"`
	Children []frameTree `json:"childFrames"`
}

func (p *page) addTree(t frameTree) {
	f := p.frames[t.Frame.ID]
	if f == nil {
		f = &frame{ID: t.Frame.ID}
		p.frames[f.ID] = f
	}
	if t.Frame.ParentID != "" {
		f.Parent = t.Frame.ParentID
	}
	f.URL, f.Name = t.Frame.URL, t.Frame.Name
	for _, child := range t.Children {
		child.Frame.ParentID = t.Frame.ID
		p.addTree(child)
	}
}

func (p *page) notify() {
	close(p.changed)
	p.changed = make(chan struct{})
}

// event runs in the reader goroutine: it only updates state and spawns work.
func (p *page) event(session, method string, raw json.RawMessage) {
	switch method {
	case "Runtime.executionContextCreated":
		var e struct {
			Context struct {
				ID      int64  `json:"id"`
				Name    string `json:"name"`
				AuxData struct {
					FrameID   string `json:"frameId"`
					IsDefault bool   `json:"isDefault"`
				} `json:"auxData"`
			} `json:"context"`
		}
		if json.Unmarshal(raw, &e) != nil {
			return
		}
		c := execCtx{ID: e.Context.ID, Session: session, Frame: e.Context.AuxData.FrameID, Default: e.Context.AuxData.IsDefault}
		if !c.Default {
			c.World = e.Context.Name
		}
		p.mu.Lock()
		p.ctxs[ctxKey{session, c.ID}] = c
		p.notify()
		p.mu.Unlock()
	case "Runtime.executionContextDestroyed":
		var e struct {
			ID int64 `json:"executionContextId"`
		}
		if json.Unmarshal(raw, &e) == nil {
			p.dropContexts(func(k ctxKey) bool { return k == ctxKey{session, e.ID} })
		}
	case "Runtime.executionContextsCleared":
		p.dropContexts(func(k ctxKey) bool { return k.Session == session })
	case "Page.frameAttached":
		var e struct {
			ID     string `json:"frameId"`
			Parent string `json:"parentFrameId"`
		}
		if json.Unmarshal(raw, &e) == nil {
			p.mu.Lock()
			if p.frames[e.ID] == nil {
				p.frames[e.ID] = &frame{ID: e.ID}
			}
			p.frames[e.ID].Parent = e.Parent
			p.notify()
			p.mu.Unlock()
		}
	case "Page.frameNavigated":
		var e struct {
			Raw struct {
				ID       string `json:"id"`
				ParentID string `json:"parentId"`
				URL      string `json:"url"`
				Name     string `json:"name"`
			} `json:"frame"`
		}
		if json.Unmarshal(raw, &e) == nil {
			p.mu.Lock()
			f := p.frames[e.Raw.ID]
			if f == nil {
				f = &frame{ID: e.Raw.ID}
				p.frames[f.ID] = f
			}
			if e.Raw.ParentID != "" {
				f.Parent = e.Raw.ParentID
			}
			f.URL, f.Name = e.Raw.URL, e.Raw.Name
			p.notify()
			p.mu.Unlock()
		}
	case "Page.frameDetached":
		var e struct {
			ID     string `json:"frameId"`
			Reason string `json:"reason"`
		}
		// A swap moves the frame to another process; it is not gone.
		if json.Unmarshal(raw, &e) == nil && e.Reason != "swap" {
			p.mu.Lock()
			delete(p.frames, e.ID)
			p.notify()
			p.mu.Unlock()
		}
	case "Target.attachedToTarget":
		var e struct {
			Session string `json:"sessionId"`
			Info    struct {
				Type string `json:"type"`
			} `json:"targetInfo"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Info.Type == "iframe" {
			go func() {
				ctx, cancel := context.WithTimeout(p.c.life, 10*time.Second)
				defer cancel()
				p.enable(ctx, e.Session)
			}()
		}
	case "Runtime.consoleAPICalled":
		p.console(session, raw)
	case "Runtime.exceptionThrown":
		p.exception(session, raw)
	case "Log.entryAdded":
		p.logEntry(raw)
	case "Runtime.bindingCalled":
		p.binding(session, raw)
	case "Network.requestWillBeSent", "Network.responseReceived", "Network.loadingFinished", "Network.loadingFailed":
		p.network(session, method, raw)
	}
}

func (p *page) dropContexts(match func(ctxKey) bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k := range p.ctxs {
		if match(k) {
			delete(p.ctxs, k)
		}
	}
	for frameID, k := range p.worlds {
		if match(k) {
			delete(p.worlds, frameID)
		}
	}
	p.notify()
}

// resourceOf names the resource a frame belongs to. Resource pages are served
// from nui://<resource>/ or https://cfx-nui-<resource>/; any other page falls
// back to the name of its iframe, which FiveM sets to the resource name.
func (f *frame) resource() string {
	if r := parseURL(f.URL).resource; r != "" {
		return r
	}
	return strings.ToLower(f.Name)
}

func (p *page) frameResource(id string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if f := p.frames[id]; f != nil {
		return p.m.canonical(f.resource())
	}
	return ""
}

func (p *page) ctxResource(session string, id int64) string {
	p.mu.Lock()
	c, ok := p.ctxs[ctxKey{session, id}]
	p.mu.Unlock()
	if !ok {
		return ""
	}
	return p.frameResource(c.Frame)
}

func (p *page) frame(id string) (frame, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if f := p.frames[id]; f != nil {
		return *f, true
	}
	return frame{}, false
}

func (p *page) depth(f frame) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	depth := 0
	for cur := &f; cur.Parent != "" && depth < 16; depth++ {
		if cur = p.frames[cur.Parent]; cur == nil {
			break
		}
	}
	return depth
}

// await waits until cond holds, ctx ends or timeout passes.
func (p *page) await(ctx context.Context, timeout time.Duration, cond func() bool) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		p.mu.Lock()
		ok, changed := cond(), p.changed
		p.mu.Unlock()
		if ok {
			return true
		}
		select {
		case <-changed:
		case <-timer.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// defaultCtx returns the main-world context of a frame, waiting for it to be
// created: a frame that just navigated has none for a moment.
func (p *page) defaultCtx(ctx context.Context, frameID string, timeout time.Duration) (execCtx, bool) {
	var found execCtx
	ok := p.await(ctx, timeout, func() bool {
		for _, c := range p.ctxs {
			if c.Frame == frameID && c.Default && c.ID > found.ID {
				found = c
			}
		}
		return found.ID != 0
	})
	return found, ok
}

// eval evaluates an expression in the main world of a frame.
func (p *page) eval(ctx context.Context, frameID, expression string, await bool) (*remoteObject, error) {
	c, ok := p.defaultCtx(ctx, frameID, 2*time.Second)
	if !ok {
		return nil, live.Errorf(live.CodeUnavailable, "the frame has no JavaScript context: it is still loading or has no document")
	}
	return p.evalIn(ctx, c.Session, c.ID, expression, await)
}

type remoteObject struct {
	Type        string          `json:"type"`
	Subtype     string          `json:"subtype"`
	Value       json.RawMessage `json:"value"`
	Unserial    string          `json:"unserializableValue"`
	Description string          `json:"description"`
	Preview     *struct {
		Properties []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
			Type  string `json:"type"`
		} `json:"properties"`
		Overflow bool `json:"overflow"`
	} `json:"preview"`
}

func (p *page) evalIn(ctx context.Context, session string, contextID int64, expression string, await bool) (*remoteObject, error) {
	var res struct {
		Result    remoteObject `json:"result"`
		Exception *struct {
			Text      string        `json:"text"`
			Exception *remoteObject `json:"exception"`
		} `json:"exceptionDetails"`
	}
	err := p.c.call(ctx, session, "Runtime.evaluate", map[string]any{"expression": expression, "contextId": contextID, "returnByValue": true, "awaitPromise": await}, &res)
	if err != nil {
		return nil, err
	}
	if res.Exception != nil {
		text := res.Exception.Text
		if e := res.Exception.Exception; e != nil && e.Description != "" {
			text = e.Description
		} else if e != nil && len(e.Value) > 0 {
			text = string(e.Value)
		}
		return nil, live.Errorf(live.CodeFailed, "the expression threw: %s", truncate(text, 400))
	}
	return &res.Result, nil
}

// sessionOf returns the session whose process runs the frame.
func (p *page) sessionOf(ctx context.Context, frameID string) (string, bool) {
	c, ok := p.defaultCtx(ctx, frameID, 2*time.Second)
	return c.Session, ok
}

// world returns the isolated world of a frame with the helper installed.
func (p *page) world(ctx context.Context, f frame) (ctxKey, error) {
	p.worldMu.Lock()
	defer p.worldMu.Unlock()
	p.mu.Lock()
	key, ok := p.worlds[f.ID]
	p.mu.Unlock()
	if ok {
		return key, nil
	}
	session, ok := p.sessionOf(ctx, f.ID)
	if !ok {
		return ctxKey{}, live.Errorf(live.CodeUnavailable, "the frame has no document yet")
	}
	var created struct {
		ID int64 `json:"executionContextId"`
	}
	if err := p.c.call(ctx, session, "Page.createIsolatedWorld", map[string]any{"frameId": f.ID, "worldName": worldName}, &created); err != nil {
		return ctxKey{}, err
	}
	if _, err := p.evalIn(ctx, session, created.ID, domJS, false); err != nil {
		return ctxKey{}, err
	}
	key = ctxKey{session, created.ID}
	p.mu.Lock()
	p.worlds[f.ID] = key
	p.mu.Unlock()
	return key, nil
}

// dom calls a method of the page-side helper. A navigation between the lookup
// and the call destroys the world, so one retry is allowed.
func (p *page) dom(ctx context.Context, f frame, method string, arg, out any) error {
	data, err := json.Marshal(arg)
	if err != nil {
		return err
	}
	expression := fmt.Sprintf("__lugoNui.call(%q,%s)", method, data)
	for attempt := 0; ; attempt++ {
		key, err := p.world(ctx, f)
		var obj *remoteObject
		if err == nil {
			obj, err = p.evalIn(ctx, key.Session, key.ID, expression, false)
		}
		if err != nil {
			if attempt == 0 && ctx.Err() == nil {
				p.mu.Lock()
				delete(p.worlds, f.ID)
				p.mu.Unlock()
				continue
			}
			return err
		}
		var reply struct {
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(obj.Value, &reply); err != nil {
			return live.Errorf(live.CodeFailed, "the page helper answered with %q", truncate(string(obj.Value), 80))
		}
		if reply.Error != nil {
			return live.Errorf(reply.Error.Code, "%s", reply.Error.Message)
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal(reply.Result, out)
	}
}

// owner finds the iframe element hosting a frame, in the session of its parent.
func (p *page) owner(ctx context.Context, f frame) (session string, node int64, err error) {
	parent, ok := p.frame(f.Parent)
	if !ok {
		return "", 0, live.Errorf(live.CodeNotFound, "the parent frame is gone")
	}
	candidates := []string{}
	if s, ok := p.sessionOf(ctx, parent.ID); ok {
		candidates = append(candidates, s)
	}
	if s, ok := p.sessionOf(ctx, f.ID); ok {
		candidates = append(candidates, s)
	}
	for _, s := range candidates {
		p.mu.Lock()
		enabled := p.domOn[s]
		p.domOn[s] = true
		p.mu.Unlock()
		if !enabled {
			if err = p.c.call(ctx, s, "DOM.enable", nil, nil); err != nil {
				continue
			}
		}
		var owner struct {
			Node int64 `json:"backendNodeId"`
		}
		if err = p.c.call(ctx, s, "DOM.getFrameOwner", map[string]any{"frameId": f.ID}, &owner); err == nil {
			return s, owner.Node, nil
		}
	}
	return "", 0, err
}

type point struct{ X, Y float64 }

// offset is where the frame's viewport starts in the page viewport, which is
// the coordinate space of Input.dispatch*.
func (p *page) offset(ctx context.Context, f frame) (point, error) {
	var sum point
	for cur := f; cur.Parent != ""; {
		session, node, err := p.owner(ctx, cur)
		if err != nil {
			return sum, err
		}
		var box struct {
			Model struct {
				Content []float64 `json:"content"`
			} `json:"model"`
		}
		if err := p.c.call(ctx, session, "DOM.getBoxModel", map[string]any{"backendNodeId": node}, &box); err != nil || len(box.Model.Content) < 2 {
			return sum, live.Errorf(live.CodeFailed, "cannot measure the iframe of a frame: it is probably hidden")
		}
		sum.X += box.Model.Content[0]
		sum.Y += box.Model.Content[1]
		parent, _ := p.frame(cur.Parent)
		cur = parent
	}
	return sum, nil
}

// hostVisible tells whether the iframe element showing a frame is displayed.
func (p *page) hostVisible(ctx context.Context, f frame) (bool, string) {
	if f.Parent == "" {
		return true, ""
	}
	session, node, err := p.owner(ctx, f)
	if err != nil {
		return false, "its iframe is not displayed"
	}
	var box struct {
		Model struct {
			Width  int `json:"width"`
			Height int `json:"height"`
		} `json:"model"`
	}
	if p.c.call(ctx, session, "DOM.getBoxModel", map[string]any{"backendNodeId": node}, &box) != nil || box.Model.Width == 0 || box.Model.Height == 0 {
		return false, "its iframe is not displayed or has no size"
	}
	var resolved struct {
		Object struct {
			ID string `json:"objectId"`
		} `json:"object"`
	}
	if p.c.call(ctx, session, "DOM.resolveNode", map[string]any{"backendNodeId": node, "objectGroup": worldName}, &resolved) != nil {
		return true, ""
	}
	defer p.c.call(ctx, session, "Runtime.releaseObjectGroup", map[string]any{"objectGroup": worldName}, nil)
	var shown struct {
		Result remoteObject `json:"result"`
	}
	fn := `function(){for(var n=this;n;n=n.parentElement){var c=getComputedStyle(n);if(c.display==='none'||c.visibility==='hidden'||parseFloat(c.opacity)===0)return false}return true}`
	if p.c.call(ctx, session, "Runtime.callFunctionOn", map[string]any{"objectId": resolved.Object.ID, "functionDeclaration": fn, "returnByValue": true}, &shown) != nil {
		return true, ""
	}
	if string(shown.Result.Value) == "false" {
		return false, "its iframe is hidden by CSS"
	}
	return true, ""
}
