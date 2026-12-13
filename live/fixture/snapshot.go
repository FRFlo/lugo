package fixture

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/FRFlo/lugo/live"
)

const (
	pageRows       = 500
	stageBytes     = 120 << 10 // the companion refuses requests above 256 KiB
	defaultMaxRows = 20000
	maxRowsLimit   = 200000
	maxTables      = 50
)

const snapshotProperties = `"name":{"type":"string","description":"Letters, digits, dot, dash and underscore. An existing snapshot of that name is replaced."},` +
	`"tables":{"type":"array","minItems":1,"maxItems":50,"description":"List parent tables before the tables that reference them: a restore deletes in reverse order and inserts in order.","items":{"type":"object","additionalProperties":false,"required":["table"],"properties":{` +
	`"table":{"type":"string","description":"A base table of the current database."},` +
	`"where":{"type":"object","description":"Equality filter per column, for example {\"owner\":\"char1:abc\"}. Only these rows are saved and later restored. null matches NULL. Text and numeric columns only."}}}},` +
	`"maxRows":{"type":"integer","minimum":1,"maximum":200000,"description":"Largest number of rows per table. Default 20000. A larger table fails instead of being cut: add a where filter."}`

// row maps a column to its value as text. A column that is NULL is absent, so
// numbers, dates and binary data survive without any JSON number rounding.
type row map[string]string

// UnmarshalJSON accepts [], which the companion writes for an empty object.
func (r *row) UnmarshalJSON(data []byte) error {
	if bytes.Equal(data, []byte("[]")) {
		*r = row{}
		return nil
	}
	return json.Unmarshal(data, (*map[string]string)(r))
}

type filter struct {
	Column string  `json:"column"`
	Value  *string `json:"value"`
}

type column struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type snapTable struct {
	Table       string   `json:"table"`
	Where       []filter `json:"where,omitempty"`
	Columns     []column `json:"columns"`
	Fingerprint string   `json:"fingerprint"`
	RowCount    int      `json:"rowCount"`
	Rows        []row    `json:"rows"`
}

type snapshotFile struct {
	Name     string      `json:"name"`
	Created  time.Time   `json:"created"`
	Database string      `json:"database"`
	Tables   []snapTable `json:"tables"`
}

type scope struct {
	Table string                     `json:"table"`
	Where map[string]json.RawMessage `json:"where"`
}

type snapshotArgs struct {
	Name    string  `json:"name"`
	Tables  []scope `json:"tables"`
	MaxRows int     `json:"maxRows"`
}

type schemaReply struct {
	Database string `json:"database"`
	Tables   []struct {
		Name    string `json:"name"`
		Columns []struct {
			Name     string `json:"name"`
			Type     string `json:"type"`
			Nullable bool   `json:"nullable"`
			Key      string `json:"key"`
			Extra    string `json:"extra"`
		} `json:"columns"`
	} `json:"tables"`
}

// fingerprints hashes the shape of each table: a restore into another shape
// would silently lose or invent data.
func (s schemaReply) fingerprints() map[string]string {
	prints := map[string]string{}
	for _, t := range s.Tables {
		h := sha256.New()
		for _, c := range t.Columns {
			fmt.Fprintf(h, "%s|%s|%t|%s|%s\n", c.Name, c.Type, c.Nullable, c.Key, c.Extra)
		}
		prints[t.Name] = hex.EncodeToString(h.Sum(nil))[:16]
	}
	return prints
}

func filters(where map[string]json.RawMessage) ([]filter, error) {
	list := make([]filter, 0, len(where))
	for name, raw := range where {
		f := filter{Column: name}
		text := strings.TrimSpace(string(raw))
		switch {
		case text == "null":
		case text == "true" || text == "false":
			v := map[string]string{"true": "1", "false": "0"}[text]
			f.Value = &v
		case strings.HasPrefix(text, `"`):
			var v string
			if err := json.Unmarshal(raw, &v); err != nil {
				return nil, live.Errorf(live.CodeInvalid, "where.%s: %v", name, err)
			}
			f.Value = &v
		case strings.HasPrefix(text, "{") || strings.HasPrefix(text, "["):
			return nil, live.Errorf(live.CodeInvalid, "where.%s must be a string, number, boolean or null", name)
		default:
			f.Value = &text // keep the digits as written: no float rounding
		}
		list = append(list, f)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Column < list[j].Column })
	return list, nil
}

func (f *feature) schemaOf(ctx context.Context, tables []string) (schemaReply, error) {
	var reply schemaReply
	err := f.server(ctx, "db.schema", map[string]any{"tables": tables}, &reply)
	return reply, err
}

// readTable copies the rows in scope page by page.
func (f *feature) readTable(ctx context.Context, table string, where []filter, maxRows int) ([]column, []row, error) {
	var columns []column
	var rows []row
	for {
		var page struct {
			Columns []column `json:"columns"`
			Rows    []row    `json:"rows"`
			More    bool     `json:"more"`
		}
		params := map[string]any{"table": table, "offset": len(rows), "limit": pageRows}
		if len(where) > 0 {
			params["where"] = where
		}
		if err := f.server(ctx, "db.read", params, &page); err != nil {
			return nil, nil, err
		}
		columns = page.Columns
		rows = append(rows, page.Rows...)
		if len(rows) > maxRows {
			return nil, nil, live.Errorf(live.CodeInvalid, "table %s has more than %d rows in scope", table, maxRows).
				WithHint("Add a where filter to name the rows that matter, or raise maxRows.")
		}
		if !page.More {
			return columns, rows, nil
		}
		if len(page.Rows) == 0 {
			return nil, nil, live.Errorf(live.CodeFailed, "the companion returned an empty page of %s", table)
		}
	}
}

func (f *feature) snapshotPath(name string) (string, error) {
	if err := validName("snapshot", name); err != nil {
		return "", err
	}
	return f.env.Artifact("snapshots", name+".json")
}

func writeJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

type tableSummary struct {
	Table       string `json:"table"`
	Rows        int    `json:"rows"`
	Fingerprint string `json:"fingerprint"`
}

type snapshotResult struct {
	Name     string         `json:"name"`
	Database string         `json:"database"`
	Path     string         `json:"path"`
	Replaced bool           `json:"replaced"`
	Tables   []tableSummary `json:"tables"`
}

func (f *feature) snapshot(ctx context.Context, raw json.RawMessage) (any, error) {
	var a snapshotArgs
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	return f.takeSnapshot(ctx, a)
}

func (f *feature) takeSnapshot(ctx context.Context, a snapshotArgs) (*snapshotResult, error) {
	path, err := f.snapshotPath(a.Name)
	if err != nil {
		return nil, err
	}
	if len(a.Tables) == 0 || len(a.Tables) > maxTables {
		return nil, live.Errorf(live.CodeInvalid, "tables must list between 1 and %d tables", maxTables)
	}
	maxRows := a.MaxRows
	if maxRows == 0 {
		maxRows = defaultMaxRows
	}
	if maxRows < 0 || maxRows > maxRowsLimit {
		return nil, live.Errorf(live.CodeInvalid, "maxRows must be between 1 and %d", maxRowsLimit)
	}
	names := make([]string, len(a.Tables))
	seen := map[string]bool{}
	for i, t := range a.Tables {
		if seen[t.Table] {
			return nil, live.Errorf(live.CodeInvalid, "table %s is listed twice", t.Table)
		}
		seen[t.Table], names[i] = true, t.Table
	}
	schema, err := f.schemaOf(ctx, names)
	if err != nil {
		return nil, err
	}
	prints := schema.fingerprints()
	file := snapshotFile{Name: a.Name, Created: time.Now().UTC(), Database: schema.Database}
	result := &snapshotResult{Name: a.Name, Database: schema.Database, Path: path}
	for _, t := range a.Tables {
		where, err := filters(t.Where)
		if err != nil {
			return nil, err
		}
		columns, rows, err := f.readTable(ctx, t.Table, where, maxRows)
		if err != nil {
			return nil, err
		}
		file.Tables = append(file.Tables, snapTable{Table: t.Table, Where: where, Columns: columns, Fingerprint: prints[t.Table], RowCount: len(rows), Rows: rows})
		result.Tables = append(result.Tables, tableSummary{t.Table, len(rows), prints[t.Table]})
	}
	_, statErr := os.Stat(path)
	result.Replaced = statErr == nil
	if err := writeJSON(path, file); err != nil {
		return nil, live.Errorf(live.CodeFailed, "cannot write the snapshot: %v", err)
	}
	f.note(live.KindSQL, "db.snapshot", fmt.Sprintf("snapshot %s of %d tables saved", a.Name, len(file.Tables)))
	return result, nil
}

func (f *feature) loadSnapshot(name string) (*snapshotFile, error) {
	path, err := f.snapshotPath(name)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, live.Errorf(live.CodeNotFound, "no snapshot named %q", name).WithHint("db.snapshots lists them.")
	}
	if err != nil {
		return nil, live.Errorf(live.CodeFailed, "cannot read the snapshot: %v", err)
	}
	var file snapshotFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, live.Errorf(live.CodeFailed, "snapshot %q is corrupt: %v", name, err)
	}
	return &file, nil
}

// stage sends the rows to the companion in requests below its size limit.
func (f *feature) stage(ctx context.Context, id string, t snapTable) error {
	for start := 0; start < len(t.Rows); {
		size, end := 0, start
		for end < len(t.Rows) {
			encoded, err := json.Marshal(t.Rows[end])
			if err != nil {
				return err
			}
			if size > 0 && size+len(encoded) > stageBytes {
				break
			}
			if len(encoded) > 2*stageBytes {
				return live.Errorf(live.CodeFailed, "a row of %s is too large to send to the companion", t.Table)
			}
			size += len(encoded)
			end++
		}
		if err := f.server(ctx, "db.stage", map[string]any{"id": id, "table": t.Table, "rows": t.Rows[start:end]}, nil); err != nil {
			return err
		}
		start = end
	}
	return nil
}

type restoreResult struct {
	Name     string         `json:"name"`
	Verified bool           `json:"verified"`
	Tables   []tableSummary `json:"tables"`
	Warnings []string       `json:"warnings,omitempty"`
}

func (f *feature) restore(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		Name string `json:"name"`
	}
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	return f.restoreSnapshot(ctx, a.Name)
}

func (f *feature) restoreSnapshot(ctx context.Context, name string) (*restoreResult, error) {
	snap, err := f.loadSnapshot(name)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(snap.Tables))
	for i, t := range snap.Tables {
		names[i] = t.Table
	}
	schema, err := f.schemaOf(ctx, names)
	if err != nil {
		return nil, err
	}
	prints := schema.fingerprints()
	for _, t := range snap.Tables {
		if prints[t.Table] != t.Fingerprint {
			return nil, live.Errorf(live.CodeFailed, "the schema of %s changed since snapshot %q was taken", t.Table, name).
				WithHint("Nothing was changed. Take a new snapshot, or put the table back in its old shape.")
		}
	}
	idBytes := make([]byte, 8)
	if _, err := rand.Read(idBytes); err != nil {
		return nil, err
	}
	id := hex.EncodeToString(idBytes)
	for _, t := range snap.Tables {
		if err := f.stage(ctx, id, t); err != nil {
			f.server(context.WithoutCancel(ctx), "db.unstage", map[string]any{"id": id}, nil)
			return nil, err
		}
	}
	tables := make([]map[string]any, len(snap.Tables))
	for i, t := range snap.Tables {
		tables[i] = map[string]any{"table": t.Table}
		if len(t.Where) > 0 {
			tables[i]["where"] = t.Where
		}
	}
	if err := f.server(ctx, "db.restore", map[string]any{"id": id, "tables": tables}, nil); err != nil {
		return nil, err
	}
	result := &restoreResult{Name: name, Verified: true}
	for _, t := range snap.Tables {
		_, now, err := f.readTable(ctx, t.Table, t.Where, len(t.Rows)+1)
		if err != nil {
			return nil, live.Errorf(live.CodeFailed, "the restore ran but table %s could not be read back: %v", t.Table, err)
		}
		if !sameRows(t.Rows, now) {
			result.Verified = false
			result.Warnings = append(result.Warnings, fmt.Sprintf("table %s differs from the snapshot after the restore: %d rows now, %d expected; another resource may be writing to it", t.Table, len(now), len(t.Rows)))
		}
		result.Tables = append(result.Tables, tableSummary{t.Table, len(now), t.Fingerprint})
	}
	result.Warnings = append(result.Warnings, f.onlinePlayerWarnings(ctx, snap)...)
	f.note(live.KindSQL, "db.restore", fmt.Sprintf("snapshot %s restored, verified=%t", name, result.Verified))
	return result, nil
}

// sameRows compares two row sets without caring about their order.
func sameRows(want, got []row) bool {
	if len(want) != len(got) {
		return false
	}
	keys := func(rows []row) []string {
		list := make([]string, len(rows))
		for i, r := range rows {
			data, _ := json.Marshal(r) // map keys are sorted
			list[i] = string(data)
		}
		sort.Strings(list)
		return list
	}
	a, b := keys(want), keys(got)
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// onlinePlayerWarnings reports rows that belong to a connected, loaded
// character: the framework holds that player in memory and saves it over the
// restored rows.
func (f *feature) onlinePlayerWarnings(ctx context.Context, snap *snapshotFile) []string {
	var warnings []string
	for _, c := range f.env.Config.Clients {
		var who struct {
			Framework   string `json:"framework"`
			CharacterID string `json:"characterId"`
		}
		if err := f.server(ctx, "framework.player", map[string]any{"identifier": c.Identifier}, &who); err != nil {
			continue
		}
		for _, t := range snap.Tables {
			if rowsMention(t.Rows, who.CharacterID, c.Identifier) {
				warnings = append(warnings, fmt.Sprintf("Table %s holds rows of the online player %s. %s keeps player data in memory and may overwrite these rows when it saves the player; "+
					"the live framework state is authoritative until the player leaves. fixture.reset restores the live state after the database.", t.Table, c.Name, who.Framework))
			}
		}
	}
	return warnings
}

func rowsMention(rows []row, needles ...string) bool {
	for _, r := range rows {
		for _, v := range r {
			for _, n := range needles {
				if len(n) >= 6 && strings.Contains(v, n) {
					return true
				}
			}
		}
	}
	return false
}

func (f *feature) snapshots(context.Context, json.RawMessage) (any, error) {
	path, err := f.env.Artifact("snapshots", "x.json")
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	list := []map[string]any{}
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(filepath.Dir(path), e.Name()))
		if err != nil {
			continue
		}
		var meta struct {
			Created  time.Time `json:"created"`
			Database string    `json:"database"`
			Tables   []struct {
				Table       string          `json:"table"`
				RowCount    int             `json:"rowCount"`
				Fingerprint string          `json:"fingerprint"`
				Where       json.RawMessage `json:"where"`
			} `json:"tables"`
		}
		if json.Unmarshal(data, &meta) != nil {
			continue
		}
		tables := make([]map[string]any, len(meta.Tables))
		for i, t := range meta.Tables {
			tables[i] = map[string]any{"table": t.Table, "rows": t.RowCount, "fingerprint": t.Fingerprint, "where": t.Where}
		}
		list = append(list, map[string]any{"name": name, "created": meta.Created, "database": meta.Database, "tables": tables})
	}
	sort.Slice(list, func(i, j int) bool { return list[i]["name"].(string) < list[j]["name"].(string) })
	return map[string]any{"snapshots": list}, nil
}
