// Package nui drives the NUI layer of a running FiveM client through the
// Chrome DevTools Protocol that CEF exposes on port 13172: it lists resource
// pages, shows what they display, operates them like a user and records what
// they log, receive, send and fail to load.
//
// FiveM starts CEF with site isolation disabled, so every resource page is an
// iframe of one root page and shares its process. The code does not rely on
// it: frames are addressed by id and executed in the session that owns them,
// so out-of-process iframes (flattened auto-attach) work the same way.
package nui

import (
	"context"
	"encoding/json"

	"github.com/FRFlo/lugo/live"
)

type feature struct {
	env      *live.Env
	managers map[string]*manager
}

// Register adds the nui.* actions and starts one recorder per client whose
// game runs on this computer. Nothing connects until the game answers.
func Register(env *live.Env) error {
	f := &feature{env: env, managers: map[string]*manager{}}
	for i := range env.Config.Clients {
		client := &env.Config.Clients[i]
		m, err := newManager(env, client)
		if err != nil {
			return err
		}
		f.managers[client.Name] = m
		if client.Agent == nil {
			go m.run(env.Context)
		}
	}
	env.Registry.Add(f.actions()...)
	return nil
}

func (f *feature) manager(client string) (*manager, error) {
	c, err := f.env.Config.Client(client)
	if err != nil {
		return nil, err
	}
	return f.managers[c.Name], nil
}

func (f *feature) actions() []live.Action {
	local := func(name string, readOnly bool, input json.RawMessage, run runFunc) live.Action {
		return live.Action{Name: name, Local: true, ReadOnly: readOnly, Input: input, Run: run}
	}
	return []live.Action{
		local("nui.resources", true, schema(clientProps()), f.resources),
		local("nui.snapshot", true, schema(merge(clientProps(), props{
			"selector": str("CSS selector of the subtree to describe; default the whole page."),
			"maxNodes": integer("Most nodes to return (default 400, at most 2000). The tree is cut and truncated is true beyond it.", 1, 2000),
		})), f.snapshot),
		local("nui.click", false, schema(actProps(props{
			"button":     enum("Mouse button, default left.", "left", "middle", "right"),
			"clickCount": integer("1 for a click, 2 for a double click (default 1).", 1, 3),
		})), f.click),
		local("nui.fill", false, schema(actProps(props{"value": str("Text to type; an empty string clears the field.")}), "value"), f.fill),
		local("nui.select", false, schema(actProps(props{"option": str("Value or visible text of the <select> option.")}), "option"), f.selectOption),
		local("nui.press", false, schema(merge(actProps(nil), props{"key": str("Key or chord such as Enter, Escape, ArrowDown, a, Control+a or Shift+Tab. With a target the element is focused first.")}), "key"), f.press),
		local("nui.hover", false, schema(actProps(nil)), f.hover),
		local("nui.scroll", false, schema(actProps(props{
			"deltaX": number("Pixels to scroll right (negative: left)."),
			"deltaY": number("Pixels to scroll down (negative: up)."),
		})), f.scroll),
		local("nui.drag", false, schema(merge(clientProps(), props{
			"from":      locatorObject("Element to press."),
			"to":        locatorObject("Element to release on. Alternative to dx and dy."),
			"dx":        number("Pixels to move right instead of naming a destination, for sliders."),
			"dy":        number("Pixels to move down instead of naming a destination."),
			"timeoutMs": integer("How long to wait for the elements, default 3000.", 0, 60000),
			"synthetic": boolean("Dispatch DOM events instead of real mouse input."),
		}), "from"), f.drag),
		local("nui.wait", true, schema(merge(merge(clientProps(), locatorProps()), props{
			"state":     enum("What to wait for: visible (default), hidden (absent or not displayed) or enabled.", "visible", "hidden", "enabled"),
			"timeoutMs": integer("Deadline in milliseconds, default 5000.", 0, 60000),
		})), f.wait),
		local("nui.evaluate", false, schema(merge(clientProps(), props{
			"expression": str("JavaScript expression evaluated in the page's own world. A promise is awaited. The value must be JSON serializable."),
			"timeoutMs":  integer("Deadline in milliseconds, default 10000.", 0, 120000),
		}), "expression"), f.evaluate),
		local("nui.message", true, schema(merge(clientProps(), props{
			"kind":  enum("messages received by the page, callbacks it sent, or both (default).", "message", "callback", "all"),
			"since": integer("Cursor from a previous call: only newer records, oldest first. Omit for the latest ones.", 0, 1<<62),
			"limit": integer("Most records to return, default 50.", 1, 500),
		})), f.message),
		local("nui.post", false, schema(merge(clientProps(), props{
			"mode": enum("message (default) posts data to the page like SendNUIMessage; callback calls the NUI callback named by name from the page and returns its reply.", "message", "callback"),
			"name": str("Callback name, for mode callback."),
			"data": map[string]any{"description": "JSON value to send."},
		})), f.post),
		local("nui.console", true, schema(merge(clientProps(), props{
			"level": enum("Only this level or worse: debug, log, info, warn, error.", "debug", "log", "info", "warn", "error"),
			"since": integer("Cursor from a previous call: only newer records, oldest first. Omit for the latest ones.", 0, 1<<62),
			"limit": integer("Most records to return, default 50.", 1, 500),
		})), f.console),
		local("nui.network", true, schema(merge(clientProps(), props{
			"kind":   enum("failed (errors and HTTP 4xx/5xx), slow, or all kept requests (default failed).", "failed", "slow", "all"),
			"slowMs": integer("Duration from which a request is slow, default 1000. Requests under 200 ms are not kept.", 200, 600000),
			"since":  integer("Cursor from a previous call: only newer records, oldest first. Omit for the latest ones.", 0, 1<<62),
			"limit":  integer("Most records to return, default 50.", 1, 500),
		})), f.network),
		local("nui.screenshot", true, schema(merge(clientProps(), merge(locatorProps(), props{
			"timeoutMs": integer("How long to wait for the element, default 3000.", 0, 60000),
		}))), f.screenshot),
		local("nui.styles", true, schema(merge(clientProps(), merge(locatorProps(), props{
			"properties": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 60, "description": "CSS properties to read; default a set of layout properties."},
			"timeoutMs":  integer("How long to wait for the element, default 3000.", 0, 60000),
		}))), f.styles),
		local("nui.reload", false, schema(clientProps()), f.reload),
		local("nui.performance", true, schema(clientProps()), f.performance),
	}
}

type runFunc = func(ctx context.Context, args json.RawMessage) (any, error)
