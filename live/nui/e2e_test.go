package nui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

const rootPage = `<!doctype html><meta charset=utf-8><body style="margin:0">
<iframe name="myres" src="%s/res.html" style="position:absolute;left:30px;top:40px;width:420px;height:320px;border:0"></iframe>
<iframe name="ghost" src="%s/ghost.html" style="display:none"></iframe></body>`

const resPage = `<!doctype html><meta charset=utf-8><title>Garage</title>
<style>body{margin:0;font:14px sans-serif} button{margin:4px} #tip{display:none} #hov:hover+#tip{display:block}
#list{height:60px;overflow:auto;border:1px solid #888;width:200px} .row{height:30px}
#cover{position:fixed;left:0;top:0;width:100%;height:100%;display:none;background:rgba(0,0,0,.1)}</style>
<h1>Garage</h1>
<div id=menu>
<button id=buy onclick="window.clicks=(window.clicks||0)+1">Buy</button>
<button id=sell disabled>Sell</button>
<button class=dup>Dup</button><button class=dup>Dup</button>
<label>Name <input id=name></label>
<input id=secret type=password>
<select id=size><option value=s>Small</option><option value=l>Large</option></select>
<div id=hov>Hover me</div><div id=tip>Tip!</div>
<div id=list><div class=row>r1</div><div class=row>r2</div><div class=row>r3</div><div class=row>r4</div><div class=row>r5</div><div class=row>r6</div></div>
<div id=late style="display:none">Late arrival</div>
</div>
<div id=cover></div>
<script>
window.GetParentResourceName = function () { return location.host; };
window.msgs = []; window.keys = []; window.over = 0; window.dbl = 0;
window.addEventListener('message', function (e) { window.msgs.push(e.data); });
window.addEventListener('keydown', function (e) { window.keys.push(e.key); });
document.getElementById('hov').addEventListener('mouseover', function () { window.over++; });
document.getElementById('buy').addEventListener('dblclick', function () { window.dbl++; });
</script>`

func chromePath(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("LUGO_CHROME"); p != "" {
		return p
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "chrome"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	home, _ := os.UserHomeDir()
	if m, _ := filepath.Glob(filepath.Join(home, ".cache/ms-playwright/chromium-*/chrome-linux*/chrome")); len(m) > 0 {
		return m[0]
	}
	t.Skip("no Chromium found; set LUGO_CHROME to run the end-to-end test")
	return ""
}

var listening = regexp.MustCompile(`ws://127\.0\.0\.1:(\d+)/`)

// startChrome launches headless Chromium on a page reproducing FiveM's layout:
// a root page with one iframe per resource. frameHost decides whether the
// iframes are same-site (same process) or cross-site (own process).
func startChrome(t *testing.T, frameHost string) (devtools string) {
	t.Helper()
	chrome := chromePath(t)
	var origin string
	mux := http.NewServeMux()
	mux.HandleFunc("/res.html", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(resPage)) })
	mux.HandleFunc("/ghost.html", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<p>ghost</p>")) })
	mux.HandleFunc("/cb", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"ok":true}`)) })
	mux.HandleFunc("/root.html", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, rootPage, strings.Replace(origin, "127.0.0.1", frameHost, 1), origin)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	origin = server.URL
	ctx, cancel := context.WithCancel(context.Background())
	profile, err := os.MkdirTemp("", "lugo-nui-")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, chrome, "--headless=new", "--no-sandbox", "--disable-gpu", "--no-first-run", "--remote-debugging-port=0",
		"--user-data-dir="+profile, origin+"/root.html")
	stderr, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		cancel()
		t.Skipf("cannot start %s: %v", chrome, err)
	}
	// The browser may still be writing its profile when it exits: removal is best effort.
	t.Cleanup(func() { cancel(); cmd.Wait(); os.RemoveAll(profile) })
	found := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			if m := listening.FindStringSubmatch(scanner.Text()); m != nil {
				found <- "http://127.0.0.1:" + m[1]
			}
		}
	}()
	select {
	case devtools = <-found:
		return devtools
	case <-time.After(20 * time.Second):
		t.Skip("the browser did not report a DevTools port")
		return ""
	}
}

func TestEndToEndSameProcess(t *testing.T)  { endToEnd(t, "127.0.0.1") }
func TestEndToEndOutOfProcess(t *testing.T) { endToEnd(t, "localhost") }

func endToEnd(t *testing.T, frameHost string) {
	env := newTestEnv(t, startChrome(t, frameHost))
	if err := Register(env.Env); err != nil {
		t.Fatal(err)
	}
	res := map[string]any{"resource": "myres"}
	with := func(extra map[string]any) map[string]any {
		out := map[string]any{"resource": "myres"}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	eval := func(expr string) any {
		t.Helper()
		return env.must("nui.evaluate", with(map[string]any{"expression": expr}))["value"]
	}
	waitFor := func(expr string) {
		t.Helper()
		env.must("nui.wait", with(map[string]any{"selector": "#menu", "timeoutMs": 10000}))
		for i := 0; i < 100; i++ {
			if eval(expr) == true {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("%s never became true", expr)
	}

	t.Run("resources", func(t *testing.T) {
		var out map[string]any
		for i := 0; i < 100; i++ {
			out = env.must("nui.resources", map[string]any{})
			if strings.Contains(fmt.Sprint(out), "myres") {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		byName := map[string]map[string]any{}
		for _, r := range out["resources"].([]any) {
			item := r.(map[string]any)
			byName[item["resource"].(string)] = item
		}
		if byName["myres"] == nil || byName["myres"]["visible"] != true {
			t.Fatalf("myres should be visible: %v", out)
		}
		if g := byName["ghost"]; g == nil || g["visible"] != false {
			t.Fatalf("ghost should be hidden: %v", out)
		}
		if code := env.code("nui.snapshot", map[string]any{}); code != live.CodeInvalid {
			t.Fatalf("two resources need a name, got %s", code)
		}
	})
	waitFor("window.clicks === undefined && document.readyState === 'complete'")

	var buy, tree string
	t.Run("snapshot", func(t *testing.T) {
		out := env.must("nui.snapshot", res)
		tree = out["tree"].(string)
		for _, want := range []string{`heading "Garage"`, `button "Buy"`, `button "Sell" [disabled]`, `textbox "Name"`, `combobox`, `text "Hover me"`} {
			if !strings.Contains(tree, want) {
				t.Errorf("snapshot lacks %s:\n%s", want, tree)
			}
		}
		if strings.Contains(tree, "Late arrival") {
			t.Errorf("hidden content must not be listed:\n%s", tree)
		}
		buy = regexp.MustCompile(`button "Buy".* (e\d+) @`).FindStringSubmatch(tree)[1]
		if out["truncated"] != false {
			t.Errorf("unexpected truncation")
		}
		small := env.must("nui.snapshot", with(map[string]any{"maxNodes": 2}))
		if small["truncated"] != true {
			t.Errorf("maxNodes should truncate: %v", small)
		}
	})

	t.Run("click", func(t *testing.T) {
		out := env.must("nui.click", with(map[string]any{"role": "button", "name": "Buy"}))
		if out["confirmed"] != true || out["method"] != "input" {
			t.Fatalf("click not confirmed: %v", out)
		}
		env.must("nui.click", with(map[string]any{"ref": buy}))
		if got := eval("window.clicks"); got != float64(2) {
			t.Fatalf("clicks = %v, want 2 (real input must reach the page, offset included)", got)
		}
		env.must("nui.click", with(map[string]any{"selector": "#buy", "clickCount": 2}))
		if got := eval("window.dbl"); got != float64(1) {
			t.Fatalf("dblclick = %v", got)
		}
		env.must("nui.click", with(map[string]any{"text": "Buy", "synthetic": true}))
		if got := eval("window.clicks"); got != float64(5) {
			t.Fatalf("clicks = %v after a synthetic click, want 5 (the double click counted 2)", got)
		}
	})

	t.Run("strictness and actionability", func(t *testing.T) {
		_, err := env.call("nui.click", with(map[string]any{"selector": ".dup"}))
		if e := live.AsError(err); e.Code != live.CodeInvalid || !strings.Contains(e.Message, "2 elements match") || !strings.Contains(e.Message, "ref e") {
			t.Fatalf("ambiguity should list candidates: %v", err)
		}
		_, err = env.call("nui.click", with(map[string]any{"selector": "#sell", "timeoutMs": 300}))
		if e := live.AsError(err); e.Code != live.CodeFailed || !strings.Contains(e.Message, "disabled") {
			t.Fatalf("disabled button: %v", err)
		}
		if code := env.code("nui.click", with(map[string]any{"selector": "#nothing", "timeoutMs": 200})); code != live.CodeNotFound {
			t.Fatalf("missing element: %s", code)
		}
		if code := env.code("nui.click", with(map[string]any{"ref": "e9999"})); code != live.CodeNotFound {
			t.Fatalf("stale ref: %s", code)
		}
		eval("document.getElementById('cover').style.display='block'")
		_, err = env.call("nui.click", with(map[string]any{"selector": "#buy", "timeoutMs": 300}))
		if e := live.AsError(err); !strings.Contains(e.Message, "covered by div#cover") {
			t.Fatalf("covered element: %v", err)
		}
		eval("document.getElementById('cover').style.display='none'")
	})

	t.Run("fill select press", func(t *testing.T) {
		out := env.must("nui.fill", with(map[string]any{"selector": "#name", "value": "héllo wörld"}))
		if out["confirmed"] != true || eval("document.getElementById('name').value") != "héllo wörld" {
			t.Fatalf("fill: %v", out)
		}
		env.must("nui.fill", with(map[string]any{"selector": "#name", "value": ""}))
		if eval("document.getElementById('name').value") != "" {
			t.Fatalf("fill with an empty value should clear")
		}
		secret := env.must("nui.fill", with(map[string]any{"selector": "#secret", "value": "hunter22"}))
		if strings.Contains(fmt.Sprint(secret), "hunter22") || secret["confirmed"] != true {
			t.Fatalf("a password must be verified without being echoed: %v", secret)
		}
		env.must("nui.fill", with(map[string]any{"selector": "#name", "value": "sync", "synthetic": true}))
		if eval("document.getElementById('name').value") != "sync" {
			t.Fatalf("synthetic fill")
		}
		if code := env.code("nui.fill", with(map[string]any{"selector": "#buy", "value": "x"})); code != live.CodeInvalid {
			t.Fatalf("fill on a button: %s", code)
		}
		sel := env.must("nui.select", with(map[string]any{"selector": "#size", "option": "Large"}))
		if sel["confirmed"] != true || eval("document.getElementById('size').value") != "l" {
			t.Fatalf("select: %v", sel)
		}
		if code := env.code("nui.select", with(map[string]any{"selector": "#size", "option": "Huge"})); code != live.CodeNotFound {
			t.Fatalf("unknown option: %s", code)
		}
		press := env.must("nui.press", with(map[string]any{"selector": "#name", "key": "Enter"}))
		if press["confirmed"] != true || eval("window.keys.indexOf('Enter') >= 0") != true {
			t.Fatalf("press: %v", press)
		}
		env.must("nui.press", with(map[string]any{"key": "Control+a"}))
		if eval("window.keys.indexOf('a') >= 0") != true {
			t.Fatalf("chord not received")
		}
		if code := env.code("nui.press", with(map[string]any{"key": "Bogus"})); code != live.CodeInvalid {
			t.Fatalf("bad key: %s", code)
		}
	})

	t.Run("hover scroll drag wait", func(t *testing.T) {
		env.must("nui.hover", with(map[string]any{"selector": "#hov"}))
		if eval("window.over >= 1") != true || !strings.Contains(fmt.Sprint(env.must("nui.styles", with(map[string]any{"selector": "#tip"}))["styles"]), "display:block") {
			t.Fatalf("hover did not show the tooltip")
		}
		sc := env.must("nui.scroll", with(map[string]any{"selector": "#list", "deltaY": 50}))
		if sc["confirmed"] != true || eval("document.getElementById('list').scrollTop") == float64(0) {
			t.Fatalf("scroll: %v", sc)
		}
		env.must("nui.scroll", with(map[string]any{"selector": "#list", "deltaY": -500, "synthetic": true}))
		if eval("document.getElementById('list').scrollTop") != float64(0) {
			t.Fatalf("synthetic scroll")
		}
		if code := env.code("nui.scroll", with(map[string]any{})); code != live.CodeInvalid {
			t.Fatalf("scroll without delta: %s", code)
		}
		eval(`window.drag = []; ['mousedown','mouseup'].forEach(function(t){document.addEventListener(t,function(e){window.drag.push(t+':'+Math.round(e.clientX))},true)})`)
		d := env.must("nui.drag", with(map[string]any{"from": map[string]any{"selector": "#buy"}, "dx": 100}))
		if d["confirmed"] != true || !strings.Contains(fmt.Sprint(eval("window.drag.join()")), "mouseup:") {
			t.Fatalf("drag: %v", d)
		}
		eval("setTimeout(function () { document.getElementById('late').style.display = 'block'; }, 300); 0")
		out := env.must("nui.wait", with(map[string]any{"text": "Late arrival", "timeoutMs": 5000}))
		if out["met"] != true {
			t.Fatalf("wait visible: %v", out)
		}
		env.must("nui.wait", with(map[string]any{"selector": "#nothing", "state": "hidden", "timeoutMs": 500}))
		if code := env.code("nui.wait", with(map[string]any{"selector": "#sell", "state": "enabled", "timeoutMs": 300})); code != live.CodeTimeout {
			t.Fatalf("wait enabled on a disabled button: %s", code)
		}
	})

	t.Run("evaluate post message", func(t *testing.T) {
		// Recording starts when the recorder attaches, so traffic is made now.
		eval(`console.log('hello', {a: 1}); console.error('boom'); setTimeout(function () { throw new Error('uncaught'); }, 10);
			fetch('/missing').catch(function () {}); fetch('http://' + location.host + '/cb', {method: 'POST', body: JSON.stringify({id: 7})}); 0`)
		time.Sleep(500 * time.Millisecond)
		if v := eval("1+1"); v != float64(2) {
			t.Fatalf("evaluate: %v", v)
		}
		if v := eval("Promise.resolve({a:[1,2]})"); fmt.Sprint(v) != "map[a:[1 2]]" {
			t.Fatalf("promise: %v", v)
		}
		if code := env.code("nui.evaluate", with(map[string]any{"expression": "throw new Error('x')"})); code != live.CodeFailed {
			t.Fatalf("throw: %s", code)
		}
		big := env.must("nui.evaluate", with(map[string]any{"expression": "'x'.repeat(100000)"}))
		if big["truncated"] != true {
			t.Fatalf("large values must be bounded")
		}
		post := env.must("nui.post", with(map[string]any{"data": map[string]any{"action": "open", "n": 3}}))
		if post["confirmed"] != true || eval("window.msgs.length") != float64(1) {
			t.Fatalf("post: %v", post)
		}
		messages := env.must("nui.message", with(map[string]any{}))
		text := fmt.Sprint(messages["entries"])
		if !strings.Contains(text, "open") || !strings.Contains(text, "callback") || !strings.Contains(text, "ok") {
			t.Fatalf("recorded messages and callbacks: %v", text)
		}
		entries, _, _ := env.Timeline.Since(0, func(e live.Entry) bool { return e.Source == live.SourceNUI && e.Kind == live.KindEvent }, 20)
		if len(entries) < 2 || entries[0].Client != "main" || entries[0].Resource != "myres" {
			t.Fatalf("timeline events: %+v", entries)
		}
	})

	t.Run("console and network", func(t *testing.T) {
		out := env.must("nui.console", with(map[string]any{"level": "error"}))
		text := fmt.Sprint(out["entries"])
		if !strings.Contains(text, "boom") || !strings.Contains(text, "uncaught") {
			t.Fatalf("console: %v", text)
		}
		if all := fmt.Sprint(env.must("nui.console", with(map[string]any{}))["entries"]); !strings.Contains(all, "hello") || !strings.Contains(all, "Object {a: 1}") {
			t.Fatalf("log with preview: %v", all)
		}
		errs, _, _ := env.Timeline.Since(0, func(e live.Entry) bool { return e.Kind == live.KindError && e.Resource == "myres" }, 20)
		if len(errs) < 2 || errs[0].Line == 0 || errs[1].Name != "exception" {
			t.Fatalf("timeline errors: %+v", errs)
		}
		net := fmt.Sprint(env.must("nui.network", with(map[string]any{}))["entries"])
		if !strings.Contains(net, "/missing") || !strings.Contains(net, `"status":404`) && !strings.Contains(net, "status:404") {
			t.Fatalf("network: %v", net)
		}
		if failures, _, _ := env.Timeline.Since(0, func(e live.Entry) bool { return e.Kind == live.KindNetwork }, 5); len(failures) == 0 {
			t.Fatalf("network failures belong in the timeline")
		}
	})

	t.Run("screenshot styles performance", func(t *testing.T) {
		for _, args := range []map[string]any{{}, {"resource": "myres"}, with(map[string]any{"selector": "#buy"})} {
			shot, err := env.Registry.Call(context.Background(), "nui.screenshot", mustJSON(args))
			if err != nil {
				t.Fatalf("screenshot %v: %v", args, err)
			}
			data, err := shot.(interface{ ImagePNG() ([]byte, error) }).ImagePNG()
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil || img.Bounds().Dx() == 0 {
				t.Fatalf("screenshot %v is not a PNG: %v", args, err)
			}
			if _, err := os.Stat(shot.(*screenshot).Path); err != nil {
				t.Fatal(err)
			}
			if _, ok := args["selector"]; ok && img.Bounds().Dx() > 200 {
				t.Errorf("an element screenshot should be small, got %v", img.Bounds())
			}
		}
		st := env.must("nui.styles", with(map[string]any{"selector": "#list", "properties": []string{"overflow-y", "height"}}))
		if fmt.Sprint(st["styles"]) != "map[height:60px overflow-y:auto]" {
			t.Fatalf("styles: %v", st["styles"])
		}
		pageBox := st["pageBox"].(map[string]any)
		if pageBox["x"].(float64) < 30 || pageBox["y"].(float64) < 40 {
			t.Fatalf("the box in page coordinates must include the iframe offset: %v", pageBox)
		}
		perf := env.must("nui.performance", with(nil))
		if perf["metrics"].(map[string]any)["Nodes"] == nil || perf["dom"].(map[string]any)["elements"].(float64) < 10 {
			t.Fatalf("performance: %v", perf)
		}
		if _, ok := perf["longTasksNote"]; ok {
			t.Fatalf("long tasks should be recorded: %v", perf)
		}
	})

	t.Run("reload", func(t *testing.T) {
		eval("window.clicks = 99")
		out := env.must("nui.reload", with(nil))
		if out["confirmed"] != true {
			t.Fatalf("reload: %v", out)
		}
		if got := eval("window.clicks"); got != nil {
			t.Fatalf("the page kept its state after a reload: %v", got)
		}
		env.must("nui.click", with(map[string]any{"selector": "#buy"}))
		if got := eval("window.clicks"); got != float64(1) {
			t.Fatalf("the reloaded page does not react: %v", got)
		}
	})
}

func mustJSON(v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}
