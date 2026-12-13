package eval

import "strings"

const (
	sideProp   = `"side":{"type":"string","enum":["server","client"],"description":"Where to run. Default server. client runs in a declared game client."}`
	clientProp = `"client":{"type":"string","description":"Declared client name; defaults to the first declared client. Only with side client."}`
	// Other resources must load the trace file: they cannot be reached otherwise.
	resourceProp = `"resource":{"type":"string","maxLength":64,"description":"Resource to run in. Default: lugo_companion itself. Any other resource must load '@lugo_companion/trace.lua' as a shared_script of its fxmanifest.lua (it then works on both sides); otherwise the answer is unsupported with the line to add."}`
	// requiredResource is for helpers that act on a resource's own functions.
	requiredResource = `"resource":{"type":"string","maxLength":64,"description":"Resource that owns the function. It must load '@lugo_companion/trace.lua' as a shared_script of its fxmanifest.lua; otherwise the answer is unsupported with the line to add."}`

	argsProp    = `"args":{"type":"array","maxItems":64,"description":"JSON values handed to the code as ... (select('#', ...) counts them, nulls included)."}`
	sessionProp = `"session":{"type":"string","pattern":"^[A-Za-z0-9_.-]{1,32}$","description":"Name of a persistent environment: globals you assign stay between calls, locals do not, and reading falls back to the resource's own globals. Without it every call starts clean. Assign to _G.name to change a real global."}`
	resetProp   = `"reset":{"type":"boolean","description":"Empty the session before running."}`
	timeoutProp = `"timeoutMs":{"type":"integer","minimum":100,"maximum":100000,"description":"Deadline of the run. Default 5000. Code that waits is reported as timeout and stopped when it next runs; a loop that never waits is aborted."}`
)

// schema builds a closed object schema from property definitions.
func schema(required string, props ...string) string {
	if required != "" {
		required = `,"required":[` + required + `]`
	}
	return `{"type":"object","additionalProperties":false,"properties":{` + strings.Join(props, ",") + `}` + required + `}`
}

var (
	noArgsSchema = schema("")
	luaSchema    = schema(`"code"`, sideProp, clientProp, resourceProp,
		`"code":{"type":"string","minLength":1,"maxLength":100000,"description":"A Lua expression or chunk. It is tried as 'return <code>' first and as a chunk if that does not compile. Plain Lua 5.4: no backtick hashes, +=, or ?."}`,
		argsProp, sessionProp, resetProp, timeoutProp)
	fileSchema = schema(`"path"`, sideProp, clientProp, resourceProp,
		`"path":{"type":"string","description":"Workspace-relative path of a .lua file of at most 100000 bytes. It runs as one chunk, so errors name the file and line."}`,
		argsProp, sessionProp, resetProp, timeoutProp)
	watchSchema = schema(`"name","code"`, sideProp, clientProp, resourceProp,
		`"name":{"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$","description":"Name of the watch; its timeline entries are named watch:<name>."}`,
		`"code":{"type":"string","minLength":1,"maxLength":100000,"description":"A Lua expression or chunk, as in eval.lua. Keep it cheap and free of side effects: it runs on every interval."}`,
		`"intervalMs":{"type":"integer","minimum":200,"maximum":3600000,"description":"Time between evaluations. Default 1000."}`,
		`"durationMs":{"type":"integer","minimum":0,"maximum":86400000,"description":"Stop after this long. Omit to run until eval.unwatch, live.stop or the end of the session."}`,
		argsProp, sessionProp, resetProp, `"timeoutMs":{"type":"integer","minimum":100,"maximum":2000,"description":"Deadline of one evaluation. Default 2000."}`)
	unwatchSchema = schema(`"name"`, `"name":{"type":"string","pattern":"^[A-Za-z0-9_-]{1,32}$"}`)

	pathProp    = `"path":{"type":"string","maxLength":200,"description":"Dotted path from the resource's globals, for example Garage.spawnVehicle or a global function name."}`
	probeSchema = schema(`"resource","path"`, sideProp, clientProp, requiredResource, pathProp,
		`"condition":{"type":"string","maxLength":500,"description":"Lua expression on the call's arguments, as args[1]: only calls where it is true are recorded and counted. Example: args[1] == 'adder'."}`,
		`"maxHits":{"type":"integer","minimum":1,"maximum":1000,"description":"Recorded calls after which the probe removes itself. Default 50."}`)
	unprobeSchema = schema(`"resource","path"`, sideProp, clientProp, requiredResource, pathProp)
	listSchema    = schema(`"resource"`, sideProp, clientProp, requiredResource)
	patchSchema   = schema(`"resource","path","source"`, sideProp, clientProp, requiredResource, pathProp,
		`"source":{"type":"string","minLength":1,"maxLength":50000,"description":"One Lua function expression, for example function(model, plate) ... end. Upvalues of the old function that it uses by name are shared with it."}`)
	unpatchSchema = unprobeSchema
	inspectSchema = schema("", sideProp, clientProp, resourceProp,
		`"path":{"type":"string","maxLength":200,"description":"Dotted path from the resource's globals. Exclusive with globals."}`,
		`"globals":{"type":"boolean","description":"List the globals the resource defined itself (standard Lua, FiveM and native globals left out). Exclusive with path."}`,
		`"maxKeys":{"type":"integer","minimum":1,"maximum":500,"description":"At most this many keys or globals. Default 100."}`)
)
