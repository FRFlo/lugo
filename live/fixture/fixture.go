// Package fixture gives the agent the state behind a game: the framework (job,
// money, items), the database and a way to return to a known state.
//
// The companion enforces what is allowed; this package orchestrates it, keeps
// snapshots and fixtures on disk and checks every result by reading it back.
package fixture

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/FRFlo/lugo/live"
)

// Register adds the framework.*, db.* and fixture.* actions. Nothing here
// connects: the server is only called when an action runs.
func Register(env *live.Env) error {
	newFeature(env, 250*time.Millisecond).add()
	return nil
}

func newFeature(env *live.Env, poll time.Duration) *feature { return &feature{env: env, poll: poll} }

func (f *feature) add() {
	f.env.Registry.Add(f.frameworkActions()...)
	f.env.Registry.Add(f.dbActions()...)
	f.env.Registry.Add(f.fixtureActions()...)
}

type feature struct {
	env *live.Env
	// poll is the interval at which a reset waits for the game to settle.
	poll time.Duration
}

const (
	clientProperty = `"client":{"type":"string","description":"Declared client name; defaults to the first declared client."}`
	longTimeout    = 10 * time.Minute
)

var nameRule = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func validName(kind, name string) error {
	if !nameRule.MatchString(name) {
		return live.Errorf(live.CodeInvalid, "%s name %q must be 1 to 64 letters, digits, dots, dashes or underscores", kind, name)
	}
	return nil
}

// object builds a closed object schema.
func object(required string, properties string) json.RawMessage {
	if required != "" {
		required = `,"required":[` + required + `]`
	}
	return json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{` + properties + `}` + required + `}`)
}

func (f *feature) identity(client string) (name, identifier string, err error) {
	cfg, err := f.env.Config.Client(client)
	if err != nil {
		return "", "", err
	}
	return cfg.Name, cfg.Identifier, nil
}

func (f *feature) server(ctx context.Context, method string, params, out any) error {
	if f.env.Companion == nil {
		return live.Errorf(live.CodeNotConfigured, "the companion is not configured")
	}
	return f.env.Companion.Server(ctx, method, params, out)
}

func (f *feature) clientCall(ctx context.Context, client, method string, params, out any) error {
	if f.env.Companion == nil {
		return live.Errorf(live.CodeNotConfigured, "the companion is not configured")
	}
	return f.env.Companion.Client(ctx, client, method, params, out)
}

func (f *feature) note(kind, name, text string) {
	f.env.Timeline.Append(live.Entry{Source: live.SourceServer, Kind: kind, Name: name, Text: text})
}

// forward runs a companion method for the declared client, adding its
// identifier. The result is returned as the companion wrote it.
func (f *feature) forward(ctx context.Context, method, client string, params map[string]any) (json.RawMessage, error) {
	_, identifier, err := f.identity(client)
	if err != nil {
		return nil, err
	}
	params["identifier"] = identifier
	var out json.RawMessage
	err = f.server(ctx, method, params, &out)
	return out, err
}

type clientArgs struct {
	Client string `json:"client"`
}

type itemArgs struct {
	clientArgs
	Item     string         `json:"item"`
	Count    int            `json:"count"`
	Metadata map[string]any `json:"metadata"`
}

type moneyArgs struct {
	clientArgs
	Account string   `json:"account"`
	Amount  *float64 `json:"amount"`
}

type jobArgs struct {
	clientArgs
	Job   string `json:"job"`
	Grade int    `json:"grade"`
}

type metadataArgs struct {
	clientArgs
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

type infoArgs struct {
	Jobs bool `json:"jobs"`
}

func (f *feature) frameworkActions() []live.Action {
	do := func(method string, readOnly bool, schema json.RawMessage, params func(json.RawMessage) (string, map[string]any, error)) live.Action {
		return live.Action{
			Name: method, Input: schema, ReadOnly: readOnly,
			Run: func(ctx context.Context, raw json.RawMessage) (any, error) {
				client, p, err := params(raw)
				if err != nil {
					return nil, err
				}
				return f.forward(ctx, method, client, p)
			},
		}
	}
	item := func(sign string) func(json.RawMessage) (string, map[string]any, error) {
		return func(raw json.RawMessage) (string, map[string]any, error) {
			var a itemArgs
			if err := live.Decode(raw, &a); err != nil {
				return "", nil, err
			}
			p := map[string]any{"item": a.Item, "count": a.Count}
			if a.Metadata != nil && sign == "give" {
				p["metadata"] = a.Metadata
			}
			return a.Client, p, nil
		}
	}
	return []live.Action{
		{
			Name: "framework.info", ReadOnly: true,
			Input: object("", `"jobs":{"type":"boolean","description":"Also list the jobs and their grades (first 100)."}`),
			Run: func(ctx context.Context, raw json.RawMessage) (any, error) {
				var a infoArgs
				if err := live.Decode(raw, &a); err != nil {
					return nil, err
				}
				var out json.RawMessage
				err := f.server(ctx, "framework.info", map[string]any{"jobs": a.Jobs}, &out)
				return out, err
			},
		},
		do("framework.player", true, object("", clientProperty), func(raw json.RawMessage) (string, map[string]any, error) {
			var a clientArgs
			err := live.Decode(raw, &a)
			return a.Client, map[string]any{}, err
		}),
		do("framework.give_item", false, object(`"item","count"`, clientProperty+
			`,"item":{"type":"string","description":"Item name as the inventory knows it, for example bread."}`+
			`,"count":{"type":"integer","minimum":1,"maximum":100000}`+
			`,"metadata":{"type":"object","description":"Item metadata. Only ox_inventory uses it."}`), item("give")),
		do("framework.remove_item", false, object(`"item","count"`, clientProperty+
			`,"item":{"type":"string"},"count":{"type":"integer","minimum":1,"maximum":100000}`), item("remove")),
		do("framework.set_money", false, object(`"account","amount"`, clientProperty+
			`,"account":{"type":"string","description":"Account name: money, bank or black_money on ESX; cash, bank or crypto on QBCore and Qbox."}`+
			`,"amount":{"type":"number","minimum":0,"description":"The new absolute balance, not a difference."}`),
			func(raw json.RawMessage) (string, map[string]any, error) {
				var a moneyArgs
				if err := live.Decode(raw, &a); err != nil {
					return "", nil, err
				}
				if a.Amount == nil {
					return "", nil, live.Errorf(live.CodeInvalid, "amount is required")
				}
				return a.Client, map[string]any{"account": a.Account, "amount": *a.Amount}, nil
			}),
		do("framework.set_job", false, object(`"job","grade"`, clientProperty+
			`,"job":{"type":"string","description":"Job name; framework.info with jobs lists them."}`+
			`,"grade":{"type":"integer","minimum":0,"maximum":1000}`),
			func(raw json.RawMessage) (string, map[string]any, error) {
				var a jobArgs
				err := live.Decode(raw, &a)
				return a.Client, map[string]any{"job": a.Job, "grade": a.Grade}, err
			}),
		do("framework.set_metadata", false, object(`"key","value"`, clientProperty+
			`,"key":{"type":"string","description":"Top level metadata key, for example hunger."}`+
			`,"value":{"description":"Any JSON value except null. ESX accepts numbers, strings and objects."}`),
			func(raw json.RawMessage) (string, map[string]any, error) {
				var a metadataArgs
				if err := live.Decode(raw, &a); err != nil {
					return "", nil, err
				}
				var value any
				if err := json.Unmarshal(a.Value, &value); err != nil || value == nil {
					return "", nil, live.Errorf(live.CodeInvalid, "value is required and cannot be null")
				}
				return a.Client, map[string]any{"key": a.Key, "value": value}, nil
			}),
	}
}

type queryArgs struct {
	SQL     string `json:"sql"`
	Params  []any  `json:"params"`
	MaxRows int    `json:"maxRows"`
}

type schemaArgs struct {
	Tables []string `json:"tables"`
}

func (a queryArgs) params(extra map[string]any) (map[string]any, error) {
	for i, p := range a.Params {
		switch p.(type) {
		case string, float64, bool:
		default:
			return nil, live.Errorf(live.CodeInvalid, "params[%d] must be a string, number or boolean; write NULL in the statement", i)
		}
	}
	extra["sql"] = a.SQL
	if a.Params != nil {
		extra["params"] = a.Params
	}
	return extra, nil
}

const paramsProperty = `"params":{"type":"array","items":{"type":["string","number","boolean"]},"description":"Values for the ? placeholders, in order. Never put values in the statement text."}`

func (f *feature) dbActions() []live.Action {
	return []live.Action{
		{
			Name: "db.query", ReadOnly: true,
			Input: object(`"sql"`, `"sql":{"type":"string","description":"One SELECT, SHOW, DESCRIBE or EXPLAIN statement. No comments, no semicolons inside, no INTO, no locking reads."},`+
				paramsProperty+`,"maxRows":{"type":"integer","minimum":1,"maximum":1000,"description":"Default 200. The result says when it was truncated."}`),
			Run: func(ctx context.Context, raw json.RawMessage) (any, error) {
				var a queryArgs
				if err := live.Decode(raw, &a); err != nil {
					return nil, err
				}
				p := map[string]any{}
				if a.MaxRows != 0 {
					p["maxRows"] = a.MaxRows
				}
				p, err := a.params(p)
				if err != nil {
					return nil, err
				}
				var out json.RawMessage
				err = f.server(ctx, "db.query", p, &out)
				return out, err
			},
		},
		{
			Name: "db.schema", ReadOnly: true,
			Input: object("", `"tables":{"type":"array","items":{"type":"string"},"description":"Only these tables. Default: all of them, up to 300."}`),
			Run: func(ctx context.Context, raw json.RawMessage) (any, error) {
				var a schemaArgs
				if err := live.Decode(raw, &a); err != nil {
					return nil, err
				}
				p := map[string]any{}
				if a.Tables != nil {
					p["tables"] = a.Tables
				}
				var out json.RawMessage
				err := f.server(ctx, "db.schema", p, &out)
				return out, err
			},
		},
		{
			Name: "db.execute",
			Input: object(`"sql"`, `"sql":{"type":"string","description":"Any SQL, sent to oxmysql as written: Lugo filters nothing, only the MySQL account limits what runs."},`+
				paramsProperty+`,"maxRows":{"type":"integer","minimum":1,"maximum":1000,"description":"Rows kept when the statement returns some. Default 200."}`),
			Run: func(ctx context.Context, raw json.RawMessage) (any, error) {
				var a queryArgs
				if err := live.Decode(raw, &a); err != nil {
					return nil, err
				}
				p := map[string]any{}
				if a.MaxRows != 0 {
					p["maxRows"] = a.MaxRows
				}
				p, err := a.params(p)
				if err != nil {
					return nil, err
				}
				var out struct {
					AffectedRows *int `json:"affectedRows"`
				}
				var result json.RawMessage
				if err := f.server(ctx, "db.execute", p, &result); err != nil {
					return nil, err
				}
				text := "a statement returned rows"
				if json.Unmarshal(result, &out) == nil && out.AffectedRows != nil {
					text = fmt.Sprintf("a statement changed %d rows", *out.AffectedRows)
				}
				f.note(live.KindSQL, "db.execute", text)
				return result, nil
			},
		},
		{
			Name: "db.snapshot", Timeout: longTimeout,
			Input: object(`"name","tables"`, snapshotProperties),
			Run:   f.snapshot,
		},
		{
			Name: "db.restore", Timeout: longTimeout,
			Input: object(`"name"`, `"name":{"type":"string","description":"Name given to db.snapshot."}`),
			Run:   f.restore,
		},
		{
			Name: "db.snapshots", ReadOnly: true,
			Input: object("", ""),
			Run:   f.snapshots,
		},
	}
}
