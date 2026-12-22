package nui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type callFrame struct {
	URL    string `json:"url"`
	Line   int    `json:"lineNumber"`
	Column int    `json:"columnNumber"`
	Func   string `json:"functionName"`
}

type stackTrace struct {
	CallFrames []callFrame `json:"callFrames"`
}

func (s *stackTrace) top() callFrame {
	if s == nil || len(s.CallFrames) == 0 {
		return callFrame{}
	}
	return s.CallFrames[0]
}

func (s *stackTrace) lines() []string {
	if s == nil {
		return nil
	}
	var out []string
	for _, f := range s.CallFrames {
		if len(out) == 8 {
			break
		}
		name := f.Func
		if name == "" {
			name = "<anonymous>"
		}
		out = append(out, fmt.Sprintf("%s (%s:%d:%d)", name, publicURL(f.URL), f.Line+1, f.Column+1))
	}
	return out
}

// String renders an argument the way the console shows it.
func (o remoteObject) String() string {
	switch {
	case o.Type == "string":
		var s string
		json.Unmarshal(o.Value, &s)
		return s
	case len(o.Value) > 0:
		return string(o.Value)
	case o.Unserial != "":
		return o.Unserial
	case o.Preview != nil:
		parts := make([]string, 0, len(o.Preview.Properties))
		for _, p := range o.Preview.Properties {
			parts = append(parts, p.Name+": "+p.Value)
		}
		if o.Preview.Overflow {
			parts = append(parts, "…")
		}
		return o.Description + " {" + strings.Join(parts, ", ") + "}"
	case o.Description != "":
		return o.Description
	}
	return o.Type
}

// locate maps a script URL to a workspace file.
func (p *page) locate(resource, rawURL string) (file string) {
	u := parseURL(rawURL)
	if u.resource == "" || u.path == "" || p.m.env.Workspace == nil {
		return ""
	}
	if resource == "" || !strings.EqualFold(resource, u.resource) {
		resource = p.m.canonical(u.resource)
	}
	return p.m.env.Workspace.Resolve(resource + "/" + u.path)
}

func (p *page) console(session string, raw json.RawMessage) {
	var e struct {
		Type    string         `json:"type"`
		Args    []remoteObject `json:"args"`
		Context int64          `json:"executionContextId"`
		Stack   *stackTrace    `json:"stackTrace"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return
	}
	parts := make([]string, len(e.Args))
	for i, a := range e.Args {
		parts[i] = a.String()
	}
	level := map[string]string{"warning": "warn", "log": "log", "info": "info", "debug": "debug", "error": "error", "assert": "error", "trace": "debug"}[e.Type]
	if level == "" {
		return
	}
	top := e.Stack.top()
	rec := record{Type: typeConsole, Level: level, Resource: p.ctxResource(session, e.Context), Text: truncate(strings.Join(parts, " "), 4000), URL: publicURL(top.URL), Line: top.Line + 1}
	if e.Stack != nil {
		rec.Data, _ = json.Marshal(map[string]any{"stack": e.Stack.lines()})
	}
	p.m.recordConsole(p, rec, top.URL)
}

func (p *page) exception(session string, raw json.RawMessage) {
	var e struct {
		Details struct {
			Text      string        `json:"text"`
			URL       string        `json:"url"`
			Line      int           `json:"lineNumber"`
			Column    int           `json:"columnNumber"`
			Context   int64         `json:"executionContextId"`
			Exception *remoteObject `json:"exception"`
			Stack     *stackTrace   `json:"stackTrace"`
		} `json:"exceptionDetails"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return
	}
	d := e.Details
	text := d.Text
	if d.Exception != nil && d.Exception.Description != "" {
		text = d.Exception.Description
	}
	url, line := d.URL, d.Line+1
	if top := d.Stack.top(); url == "" {
		url, line = top.URL, top.Line+1
	}
	rec := record{Type: typeException, Level: "error", Resource: p.ctxResource(session, d.Context), Text: truncate(text, 4000), URL: publicURL(url), Line: line}
	if d.Stack != nil {
		rec.Data, _ = json.Marshal(map[string]any{"stack": d.Stack.lines()})
	}
	p.m.recordConsole(p, rec, url)
}

// logEntry reports what the browser itself logs: blocked requests, CSP, deprecations.
func (p *page) logEntry(raw json.RawMessage) {
	var e struct {
		Entry struct {
			Level string `json:"level"`
			Text  string `json:"text"`
			URL   string `json:"url"`
			Line  int    `json:"lineNumber"`
		} `json:"entry"`
	}
	if json.Unmarshal(raw, &e) != nil || (e.Entry.Level != "error" && e.Entry.Level != "warning") {
		return
	}
	level := e.Entry.Level
	if level == "warning" {
		level = "warn"
	}
	rec := record{Type: typeConsole, Level: level, Text: truncate(e.Entry.Text, 4000), URL: publicURL(e.Entry.URL), Line: e.Entry.Line + 1}
	if u := parseURL(e.Entry.URL); u.resource != "" {
		rec.Resource = p.m.canonical(u.resource)
	}
	p.m.recordConsole(p, rec, e.Entry.URL)
}

// binding receives what the recorder script saw in the page.
func (p *page) binding(session string, raw json.RawMessage) {
	var e struct {
		Name    string `json:"name"`
		Payload string `json:"payload"`
		Context int64  `json:"executionContextId"`
	}
	if json.Unmarshal(raw, &e) != nil || e.Name != bindingName {
		return
	}
	var m struct {
		Type     string `json:"t"`
		Origin   string `json:"origin"`
		Size     int    `json:"size"`
		JSON     string `json:"json"`
		Preview  string `json:"preview"`
		Name     string `json:"name"`
		Method   string `json:"method"`
		Request  string `json:"request"`
		Status   int    `json:"status"`
		Response string `json:"response"`
		Error    string `json:"error"`
		Duration int64  `json:"durationMs"`
	}
	if json.Unmarshal([]byte(e.Payload), &m) != nil {
		return
	}
	resource := p.ctxResource(session, e.Context)
	if resource == "game" {
		// The root page only relays frameLoaded and frameBlurred between frames.
		return
	}
	switch m.Type {
	case "message":
		rec := record{Type: typeMessage, Resource: resource, Text: m.Preview}
		if m.JSON != "" && json.Valid([]byte(m.JSON)) {
			rec.Data, rec.Text = json.RawMessage(m.JSON), summarize(m.JSON)
		} else {
			rec.Data, _ = json.Marshal(map[string]any{"truncated": true, "bytes": m.Size, "preview": m.Preview})
		}
		p.m.recordTraffic(rec)
	case "callback":
		data, _ := json.Marshal(map[string]any{"request": m.Request, "response": m.Response})
		p.m.recordTraffic(record{Type: typeCallback, Resource: resource, Text: m.Name, Method: m.Method, Status: m.Status, Duration: m.Duration, Error: m.Error, Data: data})
	}
}

// summarize names a message by its action or type field, as NUI pages usually do.
func summarize(js string) string {
	var m map[string]any
	if json.Unmarshal([]byte(js), &m) == nil {
		for _, key := range []string{"action", "type", "event", "name"} {
			if s, ok := m[key].(string); ok && s != "" {
				return truncate(s, 120)
			}
		}
	}
	return truncate(js, 120)
}

func (p *page) network(session, method string, raw json.RawMessage) {
	var e struct {
		ID        string  `json:"requestId"`
		Timestamp float64 `json:"timestamp"`
		Frame     string  `json:"frameId"`
		Request   struct {
			URL    string `json:"url"`
			Method string `json:"method"`
		} `json:"request"`
		Response struct {
			Status int `json:"status"`
		} `json:"response"`
		Error    string `json:"errorText"`
		Canceled bool   `json:"canceled"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return
	}
	key := session + "/" + e.ID
	p.mu.Lock()
	req := p.requests[key]
	switch method {
	case "Network.requestWillBeSent":
		if len(p.requests) < 2000 {
			p.requests[key] = &pendingRequest{url: e.Request.URL, method: e.Request.Method, frame: e.Frame, started: e.Timestamp}
		}
		p.mu.Unlock()
		return
	case "Network.responseReceived":
		if req != nil {
			req.status = e.Response.Status
		}
		p.mu.Unlock()
		return
	}
	delete(p.requests, key)
	p.mu.Unlock()
	if req == nil || e.Canceled {
		return
	}
	rec := record{Type: typeRequest, Resource: p.frameResource(req.frame), URL: publicURL(req.url), Method: req.method, Status: req.status,
		Duration: int64((e.Timestamp - req.started) * 1000), Error: e.Error}
	if method == "Network.loadingFailed" && rec.Error == "" {
		rec.Error = "failed"
	}
	if rec.Error != "" || rec.Status >= 400 || time.Duration(rec.Duration)*time.Millisecond >= minSlow {
		p.m.recordRequest(rec)
	}
}
