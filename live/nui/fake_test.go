package nui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/FRFlo/lugo/live"
)

// fakeCDP speaks enough of the DevTools protocol for one page with a root
// frame (R) and a resource frame (F, nui://myres/index.html).
type fakeCDP struct {
	t       *testing.T
	server  *httptest.Server
	mu      sync.Mutex
	conns   []*websocket.Conn
	origins []string
	listed  int
	// dom answers calls of the page helper by method name.
	dom map[string]string
	// evaluate answers plain expressions with a JSON value.
	evaluate func(expression string) string
}

func newFakeCDP(t *testing.T) *fakeCDP {
	f := &fakeCDP{t: t, dom: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/json/list", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.listed++
		f.mu.Unlock()
		// The advertised address is hostile on purpose: it must never be dialled.
		w.Write([]byte(`[{"id":"PAGE1","type":"page","title":"nui","url":"nui://game/ui/root.html","webSocketDebuggerUrl":"ws://evil.invalid:1/devtools/page/PAGE1"},
			{"id":"W1","type":"service_worker","url":"x"},{"id":"DT","type":"page","url":"devtools://devtools/x"}]`))
	})
	mux.HandleFunc("/devtools/page/PAGE1", f.serve)
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeCDP) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.origins = append(f.origins, r.Header.Get("Origin"))
	f.mu.Unlock()
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	c.SetReadLimit(maxMessage)
	f.mu.Lock()
	f.conns = append(f.conns, c)
	f.mu.Unlock()
	for {
		_, data, err := c.Read(r.Context())
		if err != nil {
			return
		}
		var m cdpMessage
		json.Unmarshal(data, &m)
		f.answer(c, m)
	}
}

func (f *fakeCDP) send(c *websocket.Conn, v any) {
	data, _ := json.Marshal(v)
	f.mu.Lock()
	defer f.mu.Unlock()
	c.Write(context.Background(), websocket.MessageText, data)
}

func (f *fakeCDP) reply(c *websocket.Conn, id int64, result string) {
	f.send(c, map[string]any{"id": id, "result": json.RawMessage(result)})
}

func (f *fakeCDP) answer(c *websocket.Conn, m cdpMessage) {
	switch m.Method {
	case "Test.hang":
	case "Runtime.enable":
		for _, ctx := range []struct {
			id    int
			frame string
		}{{1, "R"}, {2, "F"}} {
			f.send(c, map[string]any{"method": "Runtime.executionContextCreated", "params": map[string]any{"context": map[string]any{"id": ctx.id, "name": "", "auxData": map[string]any{"frameId": ctx.frame, "isDefault": true}}}})
		}
		f.reply(c, m.ID, `{}`)
	case "Page.getFrameTree":
		f.reply(c, m.ID, `{"frameTree":{"frame":{"id":"R","url":"nui://game/ui/root.html"},"childFrames":[{"frame":{"id":"F","parentId":"R","url":"nui://myres/index.html?token=secret","name":"myres"}}]}}`)
	case "Page.createIsolatedWorld":
		f.reply(c, m.ID, `{"executionContextId":9}`)
	case "DOM.getFrameOwner":
		f.reply(c, m.ID, `{"backendNodeId":5}`)
	case "DOM.getBoxModel":
		f.reply(c, m.ID, `{"model":{"content":[30,40,330,40,330,240,30,240],"width":300,"height":200}}`)
	case "DOM.resolveNode":
		f.reply(c, m.ID, `{"object":{"objectId":"o1"}}`)
	case "Runtime.callFunctionOn":
		f.reply(c, m.ID, `{"result":{"type":"boolean","value":true}}`)
	case "Runtime.evaluate":
		var p struct {
			Expression string `json:"expression"`
		}
		json.Unmarshal(m.Params, &p)
		value := "null"
		switch {
		case p.Expression == domJS || p.Expression == hooksJS:
			f.reply(c, m.ID, `{"result":{"type":"undefined"}}`)
			return
		case strings.HasPrefix(p.Expression, "__lugoNui.call("):
			method := strings.Split(p.Expression, `"`)[1]
			value = `{"result":` + f.dom[method] + `}`
			if f.dom[method] == "" {
				value = `{"error":{"code":"not_found","message":"no such element"}}`
			}
		case f.evaluate != nil:
			value = f.evaluate(p.Expression)
		}
		f.reply(c, m.ID, `{"result":{"type":"object","value":`+value+`}}`)
	default:
		f.reply(c, m.ID, `{}`)
	}
}

func (f *fakeCDP) emit(method string, params any) {
	f.mu.Lock()
	conns := append([]*websocket.Conn{}, f.conns...)
	f.mu.Unlock()
	for _, c := range conns {
		f.send(c, map[string]any{"method": method, "params": params})
	}
}

func (f *fakeCDP) dropConnections() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.conns {
		c.CloseNow()
	}
	f.conns = nil
}

type fakeWorkspace struct{}

func (fakeWorkspace) Root() string                  { return "/ws" }
func (fakeWorkspace) Resources() []live.Resource    { return []live.Resource{{Name: "MyRes"}} }
func (fakeWorkspace) Symbols() []live.Symbol        { return nil }
func (fakeWorkspace) ResourceOf(path string) string { return "" }
func (fakeWorkspace) Resolve(path string) string {
	if path == "MyRes/html/app.js" {
		return "resources/MyRes/html/app.js"
	}
	return ""
}

func fakeEnv(t *testing.T) (*testEnv, *fakeCDP) {
	f := newFakeCDP(t)
	env := newTestEnv(t, f.server.URL)
	f.dom["frameInfo"] = `{"hasFocus":true,"contentVisible":true,"elements":5}`
	env.Workspace = fakeWorkspace{}
	if err := Register(env.Env); err != nil {
		t.Fatal(err)
	}
	return env, f
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestConnectsOnlyToConfiguredHostWithoutOrigin(t *testing.T) {
	env, f := fakeEnv(t)
	out := env.must("nui.resources", map[string]any{})
	resources := out["resources"].([]any)
	if len(resources) != 2 || out["pages"] != float64(1) {
		t.Fatalf("one page (workers and devtools pages are skipped), two frames: %v", out)
	}
	item := resources[1].(map[string]any)
	if item["resource"] != "MyRes" || item["visible"] != true || strings.Contains(item["url"].(string), "secret") {
		t.Fatalf("resource frame: %v", item)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, origin := range f.origins {
		if origin != "" {
			t.Fatalf("an Origin header was sent: %q", origin)
		}
	}
}

func TestUnavailableWhenGameIsDown(t *testing.T) {
	f := newFakeCDP(t)
	url := f.server.URL
	f.server.Close()
	env := newTestEnv(t, url)
	if err := Register(env.Env); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err := env.call("nui.resources", map[string]any{})
	e := live.AsError(err)
	if e.Code != live.CodeUnavailable || e.Hint == "" || time.Since(start) > 5*time.Second {
		t.Fatalf("got %v after %v", err, time.Since(start))
	}
	entries, _, _ := env.Timeline.Since(0, nil, 10)
	if len(entries) != 0 {
		t.Fatalf("the recorder must stay quiet while the game is down: %+v", entries)
	}
}

func TestEvaluateIsBounded(t *testing.T) {
	env, f := fakeEnv(t)
	f.evaluate = func(e string) string {
		if e == "big" {
			return `"` + strings.Repeat("x", 100000) + `"`
		}
		return "2"
	}
	if v := env.must("nui.evaluate", map[string]any{"resource": "myres", "expression": "1+1"}); v["value"] != float64(2) {
		t.Fatalf("%v", v)
	}
	if v := env.must("nui.evaluate", map[string]any{"resource": "myres", "expression": "big"}); v["truncated"] != true || len(v["preview"].(string)) > 3000 {
		t.Fatalf("large values are cut: %d", len(v))
	}
	if code := env.code("nui.evaluate", map[string]any{"resource": "myres", "expression": " "}); code != live.CodeInvalid {
		t.Fatal(code)
	}
	if code := env.code("nui.evaluate", map[string]any{"resource": "nope", "expression": "1"}); code != live.CodeInvalid {
		t.Fatalf("unknown resource lists the available ones: %s", code)
	}
	if code := env.code("nui.evaluate", map[string]any{"client": "ghost", "expression": "1"}); code != live.CodeNotAllowed {
		t.Fatalf("undeclared client: %s", code)
	}
}

func TestSnapshotAndInteractionUseHelperAnswers(t *testing.T) {
	env, f := fakeEnv(t)
	f.dom["snapshot"] = `{"tree":"- button \"Go\" e1 @0,0 10x10","nodes":1,"truncated":false}`
	out := env.must("nui.snapshot", map[string]any{"resource": "myres"})
	if out["resource"] != "MyRes" || !strings.Contains(out["tree"].(string), `button "Go"`) {
		t.Fatalf("%v", out)
	}
	// The helper reports an ambiguous locator: the action fails with candidates, without waiting.
	f.dom["find"] = `{"status":"ambiguous","count":2,"candidates":[{"ref":"e1","tag":"button","name":"A"},{"ref":"e2","tag":"button","name":"B"}]}`
	start := time.Now()
	_, err := env.call("nui.click", map[string]any{"resource": "myres", "role": "button"})
	if e := live.AsError(err); e.Code != live.CodeInvalid || !strings.Contains(e.Message, "ref e2") || time.Since(start) > time.Second {
		t.Fatalf("%v", err)
	}
	// An element that never becomes visible times out with a reason.
	f.dom["find"] = `{"status":"ok","count":1,"element":{"ref":"e1","tag":"div","visible":false}}`
	_, err = env.call("nui.click", map[string]any{"resource": "myres", "selector": "div", "timeoutMs": 150})
	if e := live.AsError(err); e.Code != live.CodeFailed || !strings.Contains(e.Message, "not visible") {
		t.Fatalf("%v", err)
	}
	if code := env.code("nui.click", map[string]any{"resource": "myres"}); code != live.CodeInvalid {
		t.Fatalf("a click needs a target: %s", code)
	}
	if code := env.code("nui.drag", map[string]any{"from": map[string]any{"ref": "e1"}}); code != live.CodeInvalid {
		t.Fatalf("a drag needs a destination: %s", code)
	}
	if code := env.code("nui.click", map[string]any{"role": "button", "bogus": 1}); code != live.CodeInvalid {
		t.Fatalf("unknown arguments are refused: %s", code)
	}
}

func TestRecordsPageEvents(t *testing.T) {
	env, f := fakeEnv(t)
	env.must("nui.resources", map[string]any{})
	f.emit("Runtime.consoleAPICalled", map[string]any{"type": "error", "executionContextId": 2,
		"args":       []any{map[string]any{"type": "string", "value": "bad"}, map[string]any{"type": "number", "value": 3}},
		"stackTrace": map[string]any{"callFrames": []any{map[string]any{"url": "nui://myres/html/app.js?v=1", "lineNumber": 11, "columnNumber": 3, "functionName": "go"}}}})
	f.emit("Runtime.consoleAPICalled", map[string]any{"type": "log", "executionContextId": 2, "args": []any{map[string]any{"type": "string", "value": "quiet"}}})
	f.emit("Runtime.exceptionThrown", map[string]any{"exceptionDetails": map[string]any{"text": "Uncaught", "url": "https://cfx-nui-myres/html/app.js", "lineNumber": 4, "executionContextId": 2,
		"exception": map[string]any{"type": "object", "description": "TypeError: x is undefined"}}})
	f.emit("Runtime.bindingCalled", map[string]any{"name": bindingName, "executionContextId": 2, "payload": `{"t":"message","json":"{\"action\":\"open\"}","size":17}`})
	f.emit("Runtime.bindingCalled", map[string]any{"name": bindingName, "executionContextId": 2, "payload": `{"t":"callback","name":"buy","method":"POST","status":200,"response":"{\"ok\":true}","durationMs":12}`})
	f.emit("Runtime.bindingCalled", map[string]any{"name": bindingName, "executionContextId": 1, "payload": `{"t":"message","json":"{\"type\":\"frameLoaded\"}"}`})
	f.emit("Network.requestWillBeSent", map[string]any{"requestId": "1", "frameId": "F", "timestamp": 1.0, "request": map[string]any{"url": "https://cfx-nui-myres/img.png?sig=abc", "method": "GET"}})
	f.emit("Network.loadingFailed", map[string]any{"requestId": "1", "timestamp": 1.1, "errorText": "net::ERR_FILE_NOT_FOUND"})
	f.emit("Network.requestWillBeSent", map[string]any{"requestId": "2", "frameId": "F", "timestamp": 2.0, "request": map[string]any{"url": "https://api.example/slow", "method": "GET"}})
	f.emit("Network.responseReceived", map[string]any{"requestId": "2", "response": map[string]any{"status": 200}})
	f.emit("Network.loadingFinished", map[string]any{"requestId": "2", "timestamp": 3.5})
	eventually(t, "records", func() bool { return env.must("nui.network", map[string]any{"kind": "all"})["cursor"] == float64(4) })

	console := env.must("nui.console", map[string]any{})["entries"].([]any)
	if len(console) != 3 {
		t.Fatalf("%v", console)
	}
	first := console[0].(map[string]any)
	if first["text"] != "bad 3" || first["file"] != "resources/MyRes/html/app.js" || first["line"] != float64(12) || first["resource"] != "MyRes" || strings.Contains(first["url"].(string), "v=1") {
		t.Fatalf("console error: %v", first)
	}
	if errs := env.must("nui.console", map[string]any{"level": "error"})["entries"].([]any); len(errs) != 2 {
		t.Fatalf("level filter: %v", errs)
	}
	traffic := env.must("nui.message", map[string]any{})["entries"].([]any)
	if len(traffic) != 2 || traffic[0].(map[string]any)["text"] != "open" || traffic[1].(map[string]any)["status"] != float64(200) {
		t.Fatalf("the root page's relays are not recorded: %v", traffic)
	}
	failed := env.must("nui.network", map[string]any{})["entries"].([]any)
	if len(failed) != 1 || failed[0].(map[string]any)["error"] != "net::ERR_FILE_NOT_FOUND" || strings.Contains(failed[0].(map[string]any)["url"].(string), "sig=") {
		t.Fatalf("failed requests: %v", failed)
	}
	if slow := env.must("nui.network", map[string]any{"kind": "slow"})["entries"].([]any); len(slow) != 1 {
		t.Fatalf("slow requests: %v", slow)
	}
	page := env.must("nui.console", map[string]any{"since": 1, "limit": 1})
	if len(page["entries"].([]any)) != 1 || page["cursor"] != float64(2) {
		t.Fatalf("cursor paging: %v", page)
	}

	got := map[string]live.Entry{}
	entries, _, _ := env.Timeline.Since(0, func(e live.Entry) bool { return e.Source == live.SourceNUI }, 50)
	for _, e := range entries {
		got[e.Kind+"/"+e.Name] = e
	}
	if e := got["error/console.error"]; e.Client != "main" || e.Resource != "MyRes" || e.File != "resources/MyRes/html/app.js" || e.Line != 12 {
		t.Fatalf("timeline console error: %+v", e)
	}
	if e := got["error/exception"]; !strings.Contains(e.Text, "TypeError") || e.File != "resources/MyRes/html/app.js" {
		t.Fatalf("timeline exception: %+v", e)
	}
	if got["event/message"].Text != "open" || got["event/buy"].Resource != "MyRes" || got["network/request_failed"].Kind == "" {
		t.Fatalf("timeline: %+v", got)
	}
	if _, ok := got["log/console.log"]; ok {
		t.Fatal("plain logs stay out of the timeline")
	}
}

func TestReconnectsAfterGameRestart(t *testing.T) {
	env, f := fakeEnv(t)
	env.must("nui.resources", map[string]any{})
	f.dropConnections()
	eventually(t, "reconnection", func() bool {
		out, err := env.call("nui.resources", map[string]any{})
		return err == nil && out["pages"] == float64(1)
	})
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.conns) != 1 {
		t.Fatalf("expected a fresh connection, have %d", len(f.conns))
	}
}

func TestCallTimeoutAndDisconnect(t *testing.T) {
	f := newFakeCDP(t)
	ws := "ws" + strings.TrimPrefix(f.server.URL, "http") + "/devtools/page/PAGE1"
	life, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, err := dial(context.Background(), life, ws, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	ctx, stop := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer stop()
	if err := c.call(ctx, "", "Test.hang", nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a silent peer must end in the caller's deadline: %v", err)
	}
	if err := c.call(context.Background(), "", "Page.enable", nil, nil); err != nil {
		t.Fatalf("the connection survives a caller giving up: %v", err)
	}
	f.dropConnections()
	eventually(t, "close", c.closed)
	if e := live.AsError(c.call(context.Background(), "", "Page.enable", nil, nil)); e.Code != live.CodeUnavailable {
		t.Fatalf("%v", e)
	}
}

func TestPostMessageReportsDeliveryOnlyWhenObserved(t *testing.T) {
	env, f := fakeEnv(t)
	out := env.must("nui.post", map[string]any{"resource": "myres", "data": map[string]any{"a": 1}})
	if out["confirmed"] != false || out["note"] == nil {
		t.Fatalf("no message event was seen, so nothing may be confirmed: %v", out)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		f.emit("Runtime.bindingCalled", map[string]any{"name": bindingName, "executionContextId": 2, "payload": `{"t":"message","json":"{\"a\":1}"}`})
	}()
	if out := env.must("nui.post", map[string]any{"resource": "myres", "data": map[string]any{"a": 1}}); out["confirmed"] != true {
		t.Fatalf("%v", out)
	}
	f.evaluate = func(e string) string {
		if !strings.Contains(e, `'https://'+"myres"+'/'+encodeURI("buy")`) || !strings.Contains(e, `{"id":2}`) {
			t.Errorf("callback expression: %s", e)
		}
		return `{"status":200,"body":"{\"ok\":true}"}`
	}
	cb := env.must("nui.post", map[string]any{"resource": "myres", "mode": "callback", "name": "buy", "data": map[string]any{"id": 2}})
	if cb["status"] != float64(200) || cb["reply"].(map[string]any)["ok"] != true {
		t.Fatalf("%v", cb)
	}
	if code := env.code("nui.post", map[string]any{"resource": "myres", "mode": "callback", "name": "../x"}); code != live.CodeInvalid {
		t.Fatal(code)
	}
}

func TestReloadRefusesTheRootPage(t *testing.T) {
	env, _ := fakeEnv(t)
	if code := env.code("nui.reload", map[string]any{"resource": "game"}); code != live.CodeUnsupported {
		t.Fatalf("%s", code)
	}
}

func TestEveryActionIsDescribedAndStrict(t *testing.T) {
	env, _ := fakeEnv(t)
	for _, lang := range []string{"en", "fr"} {
		data, err := os.ReadFile("../../localization/live_nui." + lang + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var messages map[string]string
		if err := json.Unmarshal(data, &messages); err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, a := range env.Registry.Actions() {
			if !strings.HasPrefix(a.Name, "nui.") {
				continue
			}
			count++
			if len(messages["live.action."+a.Name]) < 40 {
				t.Errorf("%s: no %s description", a.Name, lang)
			}
			if !a.Local || !strings.Contains(string(a.Input), `"additionalProperties":false`) || !strings.Contains(string(a.Input), `"client"`) {
				t.Errorf("%s must be local, strict and accept a client", a.Name)
			}
		}
		if count != 19 || len(messages) != 19 {
			t.Errorf("%s: %d actions, %d messages", lang, count, len(messages))
		}
	}
}

func TestParseChordAndURLs(t *testing.T) {
	c, err := parseChord("Control+Shift+a")
	if err != nil || !c.ctrl || !c.shift || c.key != "a" || c.modifiers() != 10 {
		t.Fatalf("%+v %v", c, err)
	}
	if c, _ := parseChord("Control++"); c.key != "+" || !c.ctrl {
		t.Fatalf("%+v", c)
	}
	if c, _ := parseChord("Escape"); c.vk != 27 {
		t.Fatalf("%+v", c)
	}
	for _, bad := range []string{"Hyper+a", "Foo"} {
		if _, err := parseChord(bad); err == nil {
			t.Errorf("%s should fail", bad)
		}
	}
	if u := parseURL("https://cfx-nui-Garage/html/a.js"); u.resource != "garage" || u.path != "html/a.js" {
		t.Fatalf("%+v", u)
	}
	if u := parseURL("https://example.com/a"); u.resource != "" {
		t.Fatalf("%+v", u)
	}
}

func TestRingPagingAndWait(t *testing.T) {
	r := newRing(3)
	for i := 0; i < 5; i++ {
		r.add(record{Text: string(rune('a' + i))})
	}
	latest, cursor := r.read(0, 2, nil)
	if len(latest) != 2 || latest[1].Text != "e" || cursor != 5 {
		t.Fatalf("%+v %d", latest, cursor)
	}
	next, cursor := r.read(3, 1, nil)
	if len(next) != 1 || next[0].Text != "d" || cursor != 4 {
		t.Fatalf("%+v %d", next, cursor)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, ok := r.wait(ctx, 5, nil); ok {
		t.Fatal("nothing new")
	}
	go func() { time.Sleep(10 * time.Millisecond); r.add(record{Text: "f"}) }()
	if rec, ok := r.wait(context.Background(), 5, nil); !ok || rec.Text != "f" {
		t.Fatalf("%+v", rec)
	}
}
