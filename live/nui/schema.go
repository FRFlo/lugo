package nui

import "encoding/json"

type props = map[string]any

func str(desc string) props     { return props{"type": "string", "description": desc} }
func boolean(desc string) props { return props{"type": "boolean", "description": desc} }
func number(desc string) props  { return props{"type": "number", "description": desc} }

func integer(desc string, lo, hi int) props {
	return props{"type": "integer", "minimum": lo, "maximum": hi, "description": desc}
}

func enum(desc string, values ...string) props {
	return props{"type": "string", "enum": values, "description": desc}
}

func merge(a, b props) props {
	out := props{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

func schema(properties props, required ...string) json.RawMessage {
	s := props{"type": "object", "additionalProperties": false, "properties": properties}
	if len(required) > 0 {
		s["required"] = required
	}
	data, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return data
}

func clientProps() props {
	return props{
		"client":   str("Declared client (game) to use; default the first one."),
		"resource": str("Resource whose NUI page to use, as in its ui_page host name (case-insensitive). Optional when only one resource page is loaded or one was already used."),
	}
}

func locatorProps() props {
	return props{
		"ref":      str("Reference such as e12 from the latest nui.snapshot of that page."),
		"selector": str("CSS selector."),
		"role":     str("Accessible role such as button, link, textbox, checkbox, combobox, listitem, heading."),
		"name":     str("Accessible name of the element (case-insensitive substring)."),
		"text":     str("Visible text the element contains (case-insensitive substring); the nearest control is chosen."),
		"exact":    boolean("Match name and text exactly instead of as substrings."),
	}
}

func locatorObject(desc string) props {
	return props{"type": "object", "additionalProperties": false, "description": desc + " Give ref, selector, or role/name/text.", "properties": locatorProps()}
}

// actProps is the shape shared by the actions that operate on one element.
func actProps(extra props) props {
	return merge(merge(clientProps(), locatorProps()), merge(props{
		"timeoutMs": integer("How long to wait for the element to be visible, enabled and still, default 3000.", 0, 60000),
		"synthetic": boolean("Dispatch DOM events from the page instead of real DevTools input. Use it only when real input is ignored, because the game does not give the page focus; page handlers see untrusted events."),
	}, extra))
}
