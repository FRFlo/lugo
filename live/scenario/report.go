package scenario

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/localization"
)

const keptReports = 30

// Report is the JSON written for one scenario.run.
type Report struct {
	ID          string     `json:"id"`
	Scenario    string     `json:"scenario"`
	Description string     `json:"description,omitempty"`
	Resources   []string   `json:"resources,omitempty"`
	Verdict     string     `json:"verdict"`
	Started     time.Time  `json:"started"`
	DurationMs  int64      `json:"durationMs"`
	Repeat      int        `json:"repeat"`
	PassRate    float64    `json:"passRate"`
	Runs        []*Run     `json:"runs"`
	DiffStat    string     `json:"diffStat,omitempty"`
	UsageBefore live.Usage `json:"usageBefore"`
	UsageAfter  live.Usage `json:"usageAfter"`
}

// Run is one execution of the scenario.
type Run struct {
	Index      int           `json:"index"`
	Verdict    string        `json:"verdict"`
	DurationMs int64         `json:"durationMs"`
	Failure    *Failure      `json:"failure,omitempty"`
	Steps      []StepReport  `json:"steps"`
	Errors     []ScriptError `json:"scriptErrors,omitempty"`
	Captures   []Capture     `json:"captures,omitempty"`
}

// Failure is the first thing that went wrong.
type Failure struct {
	Phase    string `json:"phase"`
	Step     int    `json:"step"`
	Name     string `json:"name,omitempty"`
	Message  string `json:"message"`
	Expected string `json:"expected,omitempty"`
	Actual   string `json:"actual,omitempty"`
}

type StepReport struct {
	Phase      string          `json:"phase"`
	Index      int             `json:"index"`
	Name       string          `json:"name,omitempty"`
	Do         string          `json:"do,omitempty"`
	Status     string          `json:"status"`
	DurationMs int64           `json:"durationMs"`
	Attempts   int             `json:"attempts,omitempty"`
	Message    string          `json:"message,omitempty"`
	Expected   string          `json:"expected,omitempty"`
	Actual     string          `json:"actual,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
	Entry      *EntryView      `json:"entry,omitempty"`
	Around     []EntryView     `json:"around,omitempty"`
}

// EntryView is a timeline entry shortened for a report.
type EntryView struct {
	Seq      uint64 `json:"seq"`
	Time     string `json:"time"`
	Source   string `json:"source"`
	Kind     string `json:"kind"`
	Resource string `json:"resource,omitempty"`
	Name     string `json:"name,omitempty"`
	Text     string `json:"text,omitempty"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
}

type ScriptError struct {
	Resource string `json:"resource"`
	Text     string `json:"text"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
}

func (e ScriptError) location() string {
	if e.File == "" {
		return ""
	}
	return fmt.Sprintf(" (%s:%d)", e.File, e.Line)
}

// Capture is a screenshot. The PNG is kept next to the report and embedded in the HTML.
type Capture struct {
	Label string `json:"label"`
	File  string `json:"file,omitempty"`
	Bytes int    `json:"bytes,omitempty"`
	Note  string `json:"note,omitempty"`
	data  []byte
}

func (c Capture) DataURI() template.URL {
	return template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(c.data))
}

func (c Capture) HasImage() bool { return len(c.data) > 0 }

func viewOf(e live.Entry) *EntryView {
	return &EntryView{Seq: e.Seq, Time: e.Time.Format("15:04:05.000"), Source: e.Source, Kind: e.Kind, Resource: e.Resource,
		Name: e.Name, Text: truncate(e.Text, 300), File: e.File, Line: e.Line}
}

// around returns the last timeline entries around a failing step.
func (f *feature) around(cursor uint64) []EntryView {
	entries, _, _ := f.env.Timeline.Since(cursor-min(cursor, 5), nil, 0)
	entries = entries[max(0, len(entries)-25):]
	views := make([]EntryView, len(entries))
	for i, e := range entries {
		views[i] = *viewOf(e)
	}
	return views
}

// scriptErrors lists the error entries of the resources recorded after cursor.
func (f *feature) scriptErrors(cursor uint64, resources []string) []ScriptError {
	set := map[string]bool{}
	for _, name := range resources {
		set[name] = true
	}
	entries, _, _ := f.env.Timeline.Since(cursor, func(e live.Entry) bool { return e.Kind == live.KindError && set[e.Resource] }, 50)
	errors := make([]ScriptError, len(entries))
	for i, e := range entries {
		errors[i] = ScriptError{Resource: e.Resource, Text: truncate(e.Text, 300), File: e.File, Line: e.Line}
	}
	return errors
}

// preview keeps a step result small: a report is a summary, not a dump.
func preview(value any) json.RawMessage {
	data, _ := json.Marshal(value)
	if len(data) <= 2048 {
		return data
	}
	return mustJSON(map[string]any{"truncated": true, "preview": truncate(string(data), 1000)})
}

var reportID = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[A-Za-z0-9_-]{1,64}-[0-9a-f]{6}$`)

func newReportID(name string, now time.Time) string {
	suffix := make([]byte, 3)
	_, _ = rand.Read(suffix)
	return now.UTC().Format("20060102-150405") + "-" + name + "-" + hex.EncodeToString(suffix)
}

// diffStat summarises the uncommitted changes of the workspace, when git exists.
func (f *feature) diffStat() string {
	out, err := git(f.env.Context, f.env.Workspace.Root(), "diff", "--stat=100", "HEAD", "--", ".")
	if err != nil {
		return ""
	}
	return truncate(strings.TrimSpace(out), 4000)
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	timeout, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(timeout, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	err := cmd.Run()
	return stdout.String(), err
}

// writeReport stores the JSON, the PNG captures and the HTML, then prunes old reports.
func (f *feature) writeReport(report *Report) (jsonPath, htmlPath string, err error) {
	if jsonPath, err = f.env.Artifact("reports", report.ID+".json"); err != nil {
		return "", "", err
	}
	htmlPath = strings.TrimSuffix(jsonPath, ".json") + ".html"
	n := 0
	for _, run := range report.Runs {
		for i := range run.Captures {
			c := &run.Captures[i]
			if len(c.data) == 0 {
				continue
			}
			n++
			path, err := f.env.Artifact("reports", fmt.Sprintf("%s-%d.png", report.ID, n))
			if err != nil {
				return "", "", err
			}
			if os.WriteFile(path, c.data, 0o600) == nil {
				c.File = path
			}
		}
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return "", "", err
	}
	var page bytes.Buffer
	if err := reportTemplate.Execute(&page, f.view(report)); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(htmlPath, page.Bytes(), 0o600); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(jsonPath, data, 0o600); err != nil {
		return "", "", err
	}
	f.prune(filepath.Dir(jsonPath))
	return jsonPath, htmlPath, nil
}

// newestFirst lists report identifiers by modification time, newest first.
func newestFirst(entries []os.DirEntry) []string {
	times := map[string]time.Time{}
	var ids []string
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !reportID.MatchString(id) {
			continue
		}
		if info, err := entry.Info(); err == nil {
			times[id] = info.ModTime()
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		if !times[ids[i]].Equal(times[ids[j]]) {
			return times[ids[i]].After(times[ids[j]])
		}
		return ids[i] > ids[j]
	})
	return ids
}

// prune keeps the newest reports.
func (f *feature) prune(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	ids := newestFirst(entries)
	if len(ids) <= keptReports {
		return
	}
	old := map[string]bool{}
	for _, id := range ids[keptReports:] {
		old[id] = true
	}
	for _, entry := range entries {
		name := entry.Name()
		id := reportOf(name)
		if old[id] {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// reportOf returns the identifier a report file belongs to, or "".
func reportOf(name string) string {
	for _, suffix := range []string{".json", ".html"} {
		if id, ok := strings.CutSuffix(name, suffix); ok {
			return id
		}
	}
	if base, ok := strings.CutSuffix(name, ".png"); ok {
		if i := strings.LastIndex(base, "-"); i >= 0 {
			return base[:i]
		}
	}
	return ""
}

var labelKeys = []string{"title", "verdict", "passed", "failed", "flaky", "cancelled", "skipped", "duration", "steps", "step", "phase", "status",
	"expected", "actual", "entries", "errors", "captures", "failure", "diffstat", "usage", "runs", "run", "passrate", "generated", "none",
	"setup", "teardown", "attempts", "message", "actions", "restarts", "resources", "no_image", "script_errors"}

type reportView struct {
	R      *Report
	L      map[string]string
	Lang   string
	Phases map[string]string
}

func (f *feature) view(report *Report) reportView {
	labels := map[string]string{}
	for _, key := range labelKeys {
		labels[key] = localization.Message(f.locale, "live.report."+key)
	}
	lang := "en"
	if strings.HasPrefix(strings.ToLower(f.locale), "fr") {
		lang = "fr"
	}
	return reportView{R: report, L: labels, Lang: lang}
}

//go:embed report.html.tmpl
var reportSource string

var reportTemplate = template.Must(template.New("report").Funcs(template.FuncMap{
	"pct": func(f float64) string { return fmt.Sprintf("%.0f%%", f*100) },
	"ms":  func(v int64) string { return (time.Duration(v) * time.Millisecond).String() },
}).Parse(reportSource))

// readReport loads a past report by identifier.
func (f *feature) readReport(id string) (json.RawMessage, string, error) {
	if !reportID.MatchString(id) {
		return nil, "", live.Errorf(live.CodeInvalid, "invalid report identifier %q", id)
	}
	path, err := f.env.Artifact("reports", id+".json")
	if err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", notFoundReport(err, id)
	}
	return data, strings.TrimSuffix(path, ".json") + ".html", nil
}

func notFoundReport(err error, id string) error {
	if os.IsNotExist(err) {
		return live.Errorf(live.CodeNotFound, "report %q does not exist", id)
	}
	return err
}

type reportInfo struct {
	ID       string  `json:"id"`
	Scenario string  `json:"scenario"`
	Verdict  string  `json:"verdict"`
	Started  string  `json:"started"`
	PassRate float64 `json:"passRate"`
	HTML     string  `json:"html"`
}

// reports lists the newest reports first.
func (f *feature) reports(limit int) ([]reportInfo, error) {
	probe, err := f.env.Artifact("reports", "probe")
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(probe)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	ids := newestFirst(entries)
	var infos []reportInfo
	for _, id := range ids[:min(len(ids), limit)] {
		data, html, err := f.readReport(id)
		if err != nil {
			continue
		}
		var report Report
		if json.Unmarshal(data, &report) == nil {
			infos = append(infos, reportInfo{id, report.Scenario, report.Verdict, report.Started.Format(time.RFC3339), report.PassRate, html})
		}
	}
	return infos, nil
}
