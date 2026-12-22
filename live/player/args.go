package player

import (
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/FRFlo/lugo/live"
)

// Bounds of the GTA V world, generous enough for every map and for aircraft.
const (
	maxXY   = 10000
	minZ    = -2000
	maxZ    = 4000
	maxHead = 360
)

var (
	modelName   = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	controlName = regexp.MustCompile(`^[A-Za-z0-9_]{1,40}$`)
	weathers    = []string{"EXTRASUNNY", "CLEAR", "CLOUDS", "SMOG", "FOGGY", "OVERCAST", "RAIN", "THUNDER", "CLEARING", "NEUTRAL", "SNOW", "BLIZZARD", "SNOWLIGHT", "XMAS", "HALLOWEEN"}
)

func invalid(format string, args ...any) error { return live.Errorf(live.CodeInvalid, format, args...) }

// number checks an optional float; required values use need.
func number(name string, v *float64, lo, hi float64) error {
	if v == nil {
		return nil
	}
	if math.IsNaN(*v) || math.IsInf(*v, 0) || *v < lo || *v > hi {
		return invalid("%s must be a finite number between %g and %g", name, lo, hi)
	}
	return nil
}

func need(name string, v *float64, lo, hi float64) error {
	if v == nil {
		return invalid("%s is required", name)
	}
	return number(name, v, lo, hi)
}

// positive checks a value where zero means "use the default".
func positive(name string, v, lo, hi float64) error {
	if v == 0 {
		return nil
	}
	return number(name, &v, lo, hi)
}

func integer(name string, v *int, lo, hi int) error {
	if v != nil && (*v < lo || *v > hi) {
		return invalid("%s must be an integer between %d and %d", name, lo, hi)
	}
	return nil
}

func oneOf(name, v string, allowed ...string) error {
	if !slices.Contains(allowed, v) {
		return invalid("%s must be one of %s", name, strings.Join(allowed, ", "))
	}
	return nil
}

func timeout(v, hi int) error {
	if v != 0 && (v < 1000 || v > hi) {
		return invalid("timeoutMs must be between 1000 and %d", hi)
	}
	return nil
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// xy validates a position given by x and y, with an optional z.
func xy(x, y, z *float64, required bool) error {
	if x == nil && y == nil && !required {
		if z != nil {
			return invalid("z needs x and y")
		}
		return nil
	}
	return firstError(need("x", x, -maxXY, maxXY), need("y", y, -maxXY, maxXY), number("z", z, minZ, maxZ))
}

type stateArgs struct{ Base }

func (stateArgs) validate() error { return nil }

type teleportArgs struct {
	Base
	X           *float64 `json:"x"`
	Y           *float64 `json:"y"`
	Z           *float64 `json:"z,omitempty"`
	Heading     *float64 `json:"heading,omitempty"`
	WithVehicle bool     `json:"withVehicle,omitempty"`
	TimeoutMs   int      `json:"timeoutMs,omitempty"`
}

func (a *teleportArgs) validate() error {
	return firstError(xy(a.X, a.Y, a.Z, true), number("heading", a.Heading, -maxHead, maxHead), timeout(a.TimeoutMs, 60000))
}

type moveArgs struct {
	Base
	X         *float64 `json:"x"`
	Y         *float64 `json:"y"`
	Z         *float64 `json:"z,omitempty"`
	Mode      string   `json:"mode,omitempty"`
	Speed     float64  `json:"speed,omitempty"`
	Radius    float64  `json:"radius,omitempty"`
	TimeoutMs int      `json:"timeoutMs,omitempty"`
}

func (a *moveArgs) validate() error {
	if a.Mode != "" {
		if err := oneOf("mode", a.Mode, "auto", "walk", "drive"); err != nil {
			return err
		}
	}
	return firstError(xy(a.X, a.Y, a.Z, true), positive("speed", a.Speed, 0.1, 60), positive("radius", a.Radius, 0.5, 100), timeout(a.TimeoutMs, 90000))
}

type lookArgs struct {
	Base
	Heading *float64 `json:"heading,omitempty"`
	Pitch   *float64 `json:"pitch,omitempty"`
	X       *float64 `json:"x,omitempty"`
	Y       *float64 `json:"y,omitempty"`
	Z       *float64 `json:"z,omitempty"`
	Camera  *bool    `json:"camera,omitempty"`
}

func (a *lookArgs) validate() error {
	byCoords := a.X != nil || a.Y != nil
	if byCoords == (a.Heading != nil) {
		return invalid("give either heading, or x and y (with an optional z)")
	}
	if byCoords && a.Pitch != nil {
		return invalid("pitch only goes with heading: coordinates define the pitch")
	}
	if byCoords {
		return xy(a.X, a.Y, a.Z, true)
	}
	if a.Z != nil {
		return invalid("z goes with x and y")
	}
	return firstError(number("heading", a.Heading, -maxHead, maxHead), number("pitch", a.Pitch, -89, 89))
}

type vehicleArgs struct {
	Base
	Action    string  `json:"action"`
	Model     string  `json:"model,omitempty"`
	Vehicle   *int    `json:"vehicle,omitempty"`
	Seat      *int    `json:"seat,omitempty"`
	Radius    float64 `json:"radius,omitempty"`
	Warp      *bool   `json:"warp,omitempty"`
	TimeoutMs int     `json:"timeoutMs,omitempty"`
}

func (a *vehicleArgs) validate() error {
	if err := oneOf("action", a.Action, "enter", "leave", "spawn", "repair", "delete"); err != nil {
		return err
	}
	switch {
	case a.Action == "spawn" && !modelName.MatchString(a.Model):
		return invalid("spawn needs a model name such as adder")
	case a.Action != "spawn" && a.Model != "":
		return invalid("model only goes with spawn")
	case a.Action == "spawn" && a.Vehicle != nil, a.Action == "leave" && a.Vehicle != nil:
		return invalid("vehicle does not go with %s", a.Action)
	case a.Action != "enter" && (a.Seat != nil || a.Radius != 0):
		return invalid("seat and radius only go with enter")
	case a.Action != "spawn" && a.Warp != nil:
		return invalid("warp only goes with spawn")
	}
	return firstError(integer("vehicle", a.Vehicle, 1, 65535), integer("seat", a.Seat, -2, 15), positive("radius", a.Radius, 1, 100), timeout(a.TimeoutMs, 60000))
}

type interactArgs struct {
	Base
	// Control is a name such as CONTEXT or INPUT_CONTEXT, or a control index.
	Control    any      `json:"control"`
	DurationMs int      `json:"durationMs,omitempty"`
	Pad        *int     `json:"pad,omitempty"`
	Amount     *float64 `json:"amount,omitempty"`
}

func (a *interactArgs) validate() error {
	switch control := a.Control.(type) {
	case string:
		if !controlName.MatchString(control) {
			return invalid("control must be a control name such as CONTEXT")
		}
	case float64:
		if control != math.Trunc(control) || control < 0 || control > 360 {
			return invalid("control must be an integer between 0 and 360")
		}
	default:
		return invalid("control is required: a name such as CONTEXT or an index")
	}
	if a.DurationMs != 0 && (a.DurationMs < 50 || a.DurationMs > 10000) {
		return invalid("durationMs must be between 50 and 10000")
	}
	return firstError(integer("pad", a.Pad, 0, 2), number("amount", a.Amount, -1, 1))
}

type healthArgs struct {
	Base
	Action string `json:"action"`
	Amount *int   `json:"amount,omitempty"`
}

func (a *healthArgs) validate() error {
	if err := oneOf("action", a.Action, "heal", "revive", "kill", "armour"); err != nil {
		return err
	}
	switch a.Action {
	case "heal":
		return integer("amount", a.Amount, 1, 200)
	case "armour":
		return integer("amount", a.Amount, 0, 100)
	}
	if a.Amount != nil {
		return invalid("amount only goes with heal and armour")
	}
	return nil
}

type bucketArgs struct {
	Base
	Bucket *int `json:"bucket,omitempty"`
}

func (a *bucketArgs) validate() error { return integer("bucket", a.Bucket, 0, 65535) }

type entitiesArgs struct {
	Base
	Types         []string `json:"types,omitempty"`
	Radius        float64  `json:"radius,omitempty"`
	Limit         int      `json:"limit,omitempty"`
	Model         string   `json:"model,omitempty"`
	NetworkedOnly bool     `json:"networkedOnly,omitempty"`
	X             *float64 `json:"x,omitempty"`
	Y             *float64 `json:"y,omitempty"`
	Z             *float64 `json:"z,omitempty"`
}

func (a *entitiesArgs) validate() error {
	for _, kind := range a.Types {
		if err := oneOf("types", kind, "ped", "vehicle", "object", "pickup"); err != nil {
			return err
		}
	}
	if a.Model != "" && !modelName.MatchString(a.Model) {
		return invalid("model must be a model name")
	}
	if a.Limit < 0 || a.Limit > 200 {
		return invalid("limit must be between 1 and 200")
	}
	return firstError(xy(a.X, a.Y, a.Z, false), positive("radius", a.Radius, 1, 500))
}

type lookAtArgs struct {
	Base
	Distance float64 `json:"distance,omitempty"`
}

func (a *lookAtArgs) validate() error { return positive("distance", a.Distance, 1, 1000) }

type screenArgs struct {
	Base
	X       *float64 `json:"x,omitempty"`
	Y       *float64 `json:"y,omitempty"`
	Z       *float64 `json:"z,omitempty"`
	ScreenX *float64 `json:"screenX,omitempty"`
	ScreenY *float64 `json:"screenY,omitempty"`
}

func (a *screenArgs) validate() error {
	toScreen := a.X != nil || a.Y != nil || a.Z != nil
	toWorld := a.ScreenX != nil || a.ScreenY != nil
	switch {
	case toScreen == toWorld:
		return invalid("give either x, y and z (world to screen) or screenX and screenY (screen to world)")
	case toScreen:
		return firstError(need("x", a.X, -maxXY, maxXY), need("y", a.Y, -maxXY, maxXY), need("z", a.Z, minZ, maxZ))
	}
	return firstError(need("screenX", a.ScreenX, 0, 1), need("screenY", a.ScreenY, 0, 1))
}

type promptsArgs struct {
	Base
	Radius float64 `json:"radius,omitempty"`
	Limit  int     `json:"limit,omitempty"`
}

func (a *promptsArgs) validate() error {
	if a.Limit < 0 || a.Limit > 100 {
		return invalid("limit must be between 1 and 100")
	}
	return positive("radius", a.Radius, 1, 1000)
}

type spawnArgs struct {
	Base
	Kind      string   `json:"kind,omitempty"`
	Model     string   `json:"model"`
	X         *float64 `json:"x,omitempty"`
	Y         *float64 `json:"y,omitempty"`
	Z         *float64 `json:"z,omitempty"`
	Heading   *float64 `json:"heading,omitempty"`
	Networked *bool    `json:"networked,omitempty"`
	TimeoutMs int      `json:"timeoutMs,omitempty"`
}

func (a *spawnArgs) validate() error {
	if a.Kind != "" {
		if err := oneOf("kind", a.Kind, "ped", "vehicle", "object"); err != nil {
			return err
		}
	}
	if !modelName.MatchString(a.Model) {
		return invalid("model must be a model name such as a_m_y_hipster_01")
	}
	return firstError(xy(a.X, a.Y, a.Z, false), number("heading", a.Heading, -maxHead, maxHead), timeout(a.TimeoutMs, 30000))
}

type cleanupArgs struct{ Base }

func (cleanupArgs) validate() error { return nil }

type setArgs struct {
	Base
	Hour    *int   `json:"hour,omitempty"`
	Minute  *int   `json:"minute,omitempty"`
	Weather string `json:"weather,omitempty"`
	Freeze  bool   `json:"freeze,omitempty"`
	Release bool   `json:"release,omitempty"`
}

func (a *setArgs) validate() error {
	a.Weather = strings.ToUpper(a.Weather)
	switch {
	case a.Release && (a.Hour != nil || a.Minute != nil || a.Weather != "" || a.Freeze):
		return invalid("release goes alone")
	case !a.Release && a.Hour == nil && a.Weather == "":
		return invalid("give hour, weather or release")
	case a.Minute != nil && a.Hour == nil:
		return invalid("minute needs hour")
	case a.Weather != "" && !slices.Contains(weathers, a.Weather):
		return invalid("weather must be one of %s", strings.Join(weathers, ", "))
	}
	return firstError(integer("hour", a.Hour, 0, 23), integer("minute", a.Minute, 0, 59))
}
