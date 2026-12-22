package player

const clientProperty = `"client":{"type":"string","description":"Declared client name; defaults to the first declared client."}`

// schema wraps the properties of an action, always closed to unknown fields.
func schema(required string, properties string) string {
	if required != "" {
		required = `,"required":[` + required + `]`
	}
	if properties != "" {
		properties = "," + properties
	}
	return `{"type":"object","additionalProperties":false,"properties":{` + clientProperty + properties + `}` + required + `}`
}

const (
	xProp = `"x":{"type":"number","minimum":-10000,"maximum":10000}`
	yProp = `"y":{"type":"number","minimum":-10000,"maximum":10000}`
	zProp = `"z":{"type":"number","minimum":-2000,"maximum":4000}`
)

var (
	stateSchema    = schema("", "")
	cleanupSchema  = schema("", "")
	teleportSchema = schema(`"x","y"`, xProp+","+yProp+","+
		zProp+`,"heading":{"type":"number","minimum":-360,"maximum":360,"description":"Degrees, 0 is north, counterclockwise."},`+
		`"withVehicle":{"type":"boolean","description":"Move the vehicle the player is in, with the player."},`+
		`"timeoutMs":{"type":"integer","minimum":1000,"maximum":60000,"description":"How long to wait for the destination to load. Default 15000."}`)
	moveSchema = schema(`"x","y"`, xProp+","+yProp+","+
		zProp+`,"mode":{"type":"string","enum":["auto","walk","drive"],"description":"auto drives when the player is the driver of a vehicle, else walks."},`+
		`"speed":{"type":"number","minimum":0.1,"maximum":60,"description":"Walking: blend ratio 1 walk, 2 run (default), 3 sprint. Driving: metres per second, default 15."},`+
		`"radius":{"type":"number","minimum":0.5,"maximum":100,"description":"Arrival radius in metres. Default 1.5 on foot, 6 driving."},`+
		`"timeoutMs":{"type":"integer","minimum":1000,"maximum":90000,"description":"Default 30000."}`)
	lookSchema = schema("", `"heading":{"type":"number","minimum":-360,"maximum":360,"description":"Degrees, 0 is north, counterclockwise. Exclusive with x and y."},`+
		`"pitch":{"type":"number","minimum":-89,"maximum":89,"description":"Camera pitch, with heading only."},`+
		xProp+","+yProp+","+zProp+`,"camera":{"type":"boolean","description":"Also turn the gameplay camera behind the player. Default true."}`)
	vehicleSchema = schema(`"action"`, `"action":{"type":"string","enum":["enter","leave","spawn","repair","delete"],"description":"delete only removes vehicles spawned by the companion."},`+
		`"model":{"type":"string","description":"Vehicle model name, spawn only."},`+
		`"vehicle":{"type":"integer","minimum":1,"maximum":65535,"description":"Network id of the target vehicle. Default: nearest for enter, the current one for repair and delete."},`+
		`"seat":{"type":"integer","minimum":-2,"maximum":15,"description":"enter only: -1 driver (default), 0 and up passengers, -2 any free seat."},`+
		`"radius":{"type":"number","minimum":1,"maximum":100,"description":"enter only: search radius in metres, default 20."},`+
		`"warp":{"type":"boolean","description":"spawn only: put the player in the driver seat. Default true."},`+
		`"timeoutMs":{"type":"integer","minimum":1000,"maximum":60000,"description":"Default 15000."}`)
	interactSchema = schema(`"control"`, `"control":{"type":["string","integer"],"description":"Game control name such as CONTEXT (the E prompt), ENTER, JUMP, VEH_HORN, or its index 0-360. INPUT_ prefix optional."},`+
		`"durationMs":{"type":"integer","minimum":50,"maximum":10000,"description":"How long to hold the control. Default 300."},`+
		`"pad":{"type":"integer","minimum":0,"maximum":2,"description":"Input group, 0 is the player control (default)."},`+
		`"amount":{"type":"number","minimum":-1,"maximum":1,"description":"Analog value to apply, default 1."}`)
	healthSchema = schema(`"action"`, `"action":{"type":"string","enum":["heal","revive","kill","armour"]},`+
		`"amount":{"type":"integer","minimum":0,"maximum":200,"description":"heal: health to set (default max). armour: 0-100 (default 100)."}`)
	bucketSchema   = schema("", `"bucket":{"type":"integer","minimum":0,"maximum":65535,"description":"Routing bucket to move the player and its vehicle to. Omit to read."}`)
	entitiesSchema = schema("", `"types":{"type":"array","items":{"type":"string","enum":["ped","vehicle","object","pickup"]},"description":"Default ped, vehicle and object."},`+
		`"radius":{"type":"number","minimum":1,"maximum":500,"description":"Metres around the origin (x, y, z), which defaults to the player position. Default 50."},`+
		`"limit":{"type":"integer","minimum":1,"maximum":200,"description":"Closest first. Default 50."},`+
		`"model":{"type":"string","description":"Keep only this model name."},`+
		`"networkedOnly":{"type":"boolean"},`+
		xProp+","+yProp+","+zProp)
	lookAtSchema  = schema("", `"distance":{"type":"number","minimum":1,"maximum":1000,"description":"Ray length in metres. Default 100."}`)
	screenSchema  = schema("", xProp+","+yProp+","+zProp+`,"screenX":{"type":"number","minimum":0,"maximum":1},"screenY":{"type":"number","minimum":0,"maximum":1}`)
	promptsSchema = schema("", `"radius":{"type":"number","minimum":1,"maximum":1000,"description":"Blip search radius. Default 100."},`+
		`"limit":{"type":"integer","minimum":1,"maximum":100,"description":"Default 20."}`)
	spawnSchema = schema(`"model"`, `"kind":{"type":"string","enum":["ped","vehicle","object"],"description":"Default ped."},`+
		`"model":{"type":"string","description":"Model name, for example a_m_y_hipster_01, adder or prop_barrel_01a."},`+
		xProp+","+yProp+","+zProp+`,"heading":{"type":"number","minimum":-360,"maximum":360},`+
		`"networked":{"type":"boolean","description":"Visible to the server and other players. Default true."},`+
		`"timeoutMs":{"type":"integer","minimum":1000,"maximum":30000,"description":"Model loading timeout. Default 10000."}`)
	setSchema = schema("", `"hour":{"type":"integer","minimum":0,"maximum":23},"minute":{"type":"integer","minimum":0,"maximum":59},`+
		`"weather":{"type":"string","description":"One of EXTRASUNNY, CLEAR, CLOUDS, SMOG, FOGGY, OVERCAST, RAIN, THUNDER, CLEARING, NEUTRAL, SNOW, BLIZZARD, SNOWLIGHT, XMAS, HALLOWEEN."},`+
		`"freeze":{"type":"boolean","description":"Keep reapplying the values every frame, against sync scripts."},`+
		`"release":{"type":"boolean","description":"Stop freezing and give time and weather back to the game. Exclusive with the others."}`)
)
