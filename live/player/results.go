package player

import (
	"context"
	"encoding/json"

	"github.com/FRFlo/lugo/live"
)

// Vec is a world position or direction.
type Vec struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

// Entity describes a ped, vehicle, object or pickup. Fields the game cannot
// provide are left out rather than guessed.
type Entity struct {
	Handle    int            `json:"handle"`
	Type      string         `json:"type"`
	Position  Vec            `json:"position"`
	Heading   float64        `json:"heading"`
	Model     uint32         `json:"model,omitempty"`
	ModelName string         `json:"modelName,omitempty"`
	NetID     int            `json:"netId,omitempty"`
	Owner     *int           `json:"owner,omitempty"`
	Distance  float64        `json:"distance,omitempty"`
	StateBag  map[string]any `json:"stateBag,omitempty"`
	IsPlayer  *bool          `json:"isPlayer,omitempty"`
	Health    *int           `json:"health,omitempty"`
	Dead      *bool          `json:"dead,omitempty"`
	// Vehicles only.
	Plate        string   `json:"plate,omitempty"`
	Speed        *float64 `json:"speed,omitempty"`
	EngineHealth *float64 `json:"engineHealth,omitempty"`
	BodyHealth   *float64 `json:"bodyHealth,omitempty"`
	Seat         *int     `json:"seat,omitempty"`
}

type stateResult struct {
	ServerID        int            `json:"serverId"`
	Spawned         bool           `json:"spawned"`
	Position        Vec            `json:"position"`
	Heading         float64        `json:"heading"`
	Health          int            `json:"health"`
	MaxHealth       int            `json:"maxHealth"`
	Armour          int            `json:"armour"`
	Dead            bool           `json:"dead"`
	Interior        int            `json:"interior"`
	Weapon          weapon         `json:"weapon"`
	ControlsEnabled bool           `json:"controlsEnabled"`
	NUIFocused      bool           `json:"nuiFocused"`
	Screen          string         `json:"screen"`
	Camera          camera         `json:"camera"`
	StateBag        map[string]any `json:"stateBag,omitempty"`
	Vehicle         *Entity        `json:"vehicle,omitempty"`
}

type weapon struct {
	Hash    uint32 `json:"hash"`
	Unarmed bool   `json:"unarmed"`
}

type camera struct {
	Mode     string  `json:"mode"`
	Position Vec     `json:"position"`
	Pitch    float64 `json:"pitch"`
	Heading  float64 `json:"heading"`
	FOV      float64 `json:"fov"`
}

type teleportResult struct {
	Confirmed   bool     `json:"confirmed"`
	Position    Vec      `json:"position"`
	Heading     float64  `json:"heading"`
	Distance    float64  `json:"distance"`
	GroundZ     *float64 `json:"groundZ,omitempty"`
	WithVehicle bool     `json:"withVehicle"`
}

type moveResult struct {
	Outcome   string  `json:"outcome"`
	Mode      string  `json:"mode"`
	Position  Vec     `json:"position"`
	Distance  float64 `json:"distance"`
	ElapsedMs int     `json:"elapsedMs"`
}

type lookResult struct {
	Confirmed        bool        `json:"confirmed"`
	Heading          float64     `json:"heading"`
	RequestedHeading float64     `json:"requestedHeading"`
	Camera           *lookCamera `json:"camera,omitempty"`
	InVehicle        bool        `json:"inVehicle"`
}

type lookCamera struct {
	Heading float64 `json:"heading"`
	Pitch   float64 `json:"pitch"`
}

type vehicleResult struct {
	Action    string  `json:"action"`
	Confirmed bool    `json:"confirmed"`
	Vehicle   *Entity `json:"vehicle,omitempty"`
}

type interactResult struct {
	Control           int `json:"control"`
	FramesApplied     int `json:"framesApplied"`
	FramesSeenPressed int `json:"framesSeenPressed"`
	DurationMs        int `json:"durationMs"`
}

type healthResult struct {
	Action    string      `json:"action"`
	Confirmed bool        `json:"confirmed"`
	Before    healthState `json:"before"`
	After     healthState `json:"after"`
}

type healthState struct {
	Health int  `json:"health"`
	Armour int  `json:"armour"`
	Dead   bool `json:"dead"`
}

type bucketResult struct {
	Confirmed    bool `json:"confirmed"`
	Bucket       int  `json:"bucket"`
	Before       *int `json:"before,omitempty"`
	VehicleMoved bool `json:"vehicleMoved,omitempty"`
}

type entitiesResult struct {
	Count     int      `json:"count"`
	Truncated bool     `json:"truncated"`
	Entities  []Entity `json:"entities"`
}

type lookAtResult struct {
	Hit       bool    `json:"hit"`
	Origin    Vec     `json:"origin"`
	Direction Vec     `json:"direction"`
	Position  *Vec    `json:"position,omitempty"`
	Normal    *Vec    `json:"normal,omitempty"`
	Distance  float64 `json:"distance,omitempty"`
	Entity    *Entity `json:"entity,omitempty"`
}

type screenResult struct {
	Width     int      `json:"width"`
	Height    int      `json:"height"`
	OnScreen  *bool    `json:"onScreen,omitempty"`
	ScreenX   *float64 `json:"screenX,omitempty"`
	ScreenY   *float64 `json:"screenY,omitempty"`
	PixelX    *int     `json:"pixelX,omitempty"`
	PixelY    *int     `json:"pixelY,omitempty"`
	World     *Vec     `json:"world,omitempty"`
	Direction *Vec     `json:"direction,omitempty"`
}

type promptsResult struct {
	HelpTextDisplayed bool          `json:"helpTextDisplayed"`
	HelpTextFadingOut bool          `json:"helpTextFadingOut"`
	PauseMenu         bool          `json:"pauseMenu"`
	NUIFocused        bool          `json:"nuiFocused"`
	Waypoint          *Vec          `json:"waypoint,omitempty"`
	Blips             []blip        `json:"blips"`
	Unavailable       []unavailable `json:"unavailable"`
}

type blip struct {
	Handle   int     `json:"handle"`
	Sprite   int     `json:"sprite"`
	Position Vec     `json:"position"`
	Distance float64 `json:"distance"`
}

// unavailable names what the game does not let a resource read, so the agent
// does not mistake silence for absence.
type unavailable struct {
	What   string `json:"what"`
	Reason string `json:"reason"`
}

type spawnResult struct {
	Confirmed bool   `json:"confirmed"`
	Entity    Entity `json:"entity"`
}

type cleanupResult struct {
	Confirmed bool        `json:"confirmed"`
	Deleted   int         `json:"deleted"`
	Remaining []remaining `json:"remaining"`
}

type remaining struct {
	Handle int    `json:"handle"`
	Kind   string `json:"kind"`
	Model  string `json:"model"`
}

type setResult struct {
	Confirmed bool          `json:"confirmed"`
	Released  bool          `json:"released,omitempty"`
	Frozen    bool          `json:"frozen,omitempty"`
	Time      *timeState    `json:"time,omitempty"`
	Weather   *weatherState `json:"weather,omitempty"`
	Note      string        `json:"note,omitempty"`
}

type timeState struct {
	Hour      int  `json:"hour"`
	Minute    int  `json:"minute"`
	Confirmed bool `json:"confirmed"`
}

type weatherState struct {
	Requested string `json:"requested"`
	Previous  string `json:"previous,omitempty"`
	Next      string `json:"next,omitempty"`
	Confirmed bool   `json:"confirmed"`
}

// bucketAction runs on the server, which alone knows routing buckets. The
// player is designated by the declared identifier, which the companion maps to
// a connected player.
func bucketAction(env *live.Env) live.Action {
	return live.Action{
		Name:    "player.bucket",
		Input:   json.RawMessage(bucketSchema),
		Timeout: shortTimeout,
		Run: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var args bucketArgs
			if err := live.Decode(raw, &args); err != nil {
				return nil, err
			}
			if err := args.validate(); err != nil {
				return nil, err
			}
			client, err := env.Config.Client(args.Client)
			if err != nil {
				return nil, err
			}
			params := struct {
				Identifier string `json:"identifier"`
				Bucket     *int   `json:"bucket,omitempty"`
			}{client.Identifier, args.Bucket}
			var result bucketResult
			if err := env.Companion.Server(ctx, "player.bucket", &params, &result); err != nil {
				return nil, err
			}
			if args.Bucket != nil {
				record(env, client.Name, "player.bucket", result)
			}
			return &result, nil
		},
	}
}
