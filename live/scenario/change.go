package scenario

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/FRFlo/lugo/live"
)

const maxScenariosPerVerify = 10

// Impact says why a resource or scenario is concerned by a change.
type Impact struct {
	Name    string   `json:"name"`
	Reasons []string `json:"reasons"`
}

// Plan is what a change touches and what to do about it.
type Plan struct {
	Source        string   `json:"source"`
	Changed       []string `json:"changed"`
	Unmapped      []string `json:"unmapped,omitempty"`
	Touched       []Impact `json:"touched"`
	Dependents    []Impact `json:"dependents,omitempty"`
	RestartOrder  []string `json:"restartOrder"`
	Refresh       bool     `json:"refresh"`
	RefreshReason string   `json:"refreshReason,omitempty"`
	Scenarios     []Impact `json:"scenarios,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
}

type pathsArgs struct {
	Paths []string `json:"paths,omitempty"`
}

func (f *feature) changePlan(ctx context.Context, raw json.RawMessage) (any, error) {
	var args pathsArgs
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	return f.plan(ctx, args.Paths)
}

// cleanPaths normalises workspace-relative paths and refuses anything outside.
func cleanPaths(paths []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, p := range paths {
		clean := path.Clean(filepath.ToSlash(p))
		if !filepath.IsLocal(filepath.FromSlash(clean)) {
			return nil, live.Errorf(live.CodeInvalid, "path %q must be relative to the workspace", p)
		}
		if !seen[clean] {
			seen[clean] = true
			out = append(out, clean)
		}
	}
	sort.Strings(out)
	return out, nil
}

// gitChanges lists changed paths relative to the workspace with their porcelain
// status, or ok=false when there is no git or no repository.
func gitChanges(ctx context.Context, root string) (status map[string]string, ok bool) {
	prefix, err := git(ctx, root, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, false
	}
	prefix = strings.TrimSpace(prefix)
	out, err := git(ctx, root, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, false
	}
	status = map[string]string{}
	fields := strings.Split(out, "\x00")
	add := func(p, code string) {
		if rel, inside := strings.CutPrefix(p, prefix); inside && rel != "" {
			status[rel] = code
		}
	}
	for i := 0; i < len(fields); i++ {
		if len(fields[i]) < 4 {
			continue
		}
		code, file := strings.TrimSpace(fields[i][:2]), fields[i][3:]
		add(file, code)
		if strings.ContainsAny(code, "RC") && i+1 < len(fields) {
			i++
			if strings.Contains(code, "R") {
				add(fields[i], "D")
			}
		}
	}
	return status, true
}

func isManifest(file string) bool {
	base := path.Base(file)
	return base == "fxmanifest.lua" || base == "__resource.lua"
}

// plan works out the consequences of a change on the indexed workspace.
func (f *feature) plan(ctx context.Context, paths []string) (*Plan, error) {
	ws := f.env.Workspace
	plan := &Plan{Source: "paths"}
	status, hasGit := gitChanges(ctx, ws.Root())
	changed, err := cleanPaths(paths)
	if err != nil {
		return nil, err
	}
	if len(changed) == 0 {
		plan.Source = "git"
		if !hasGit {
			plan.Source = "none"
			plan.Warnings = append(plan.Warnings, "no path was given and git is not available to detect changes")
		}
		for p := range status {
			changed = append(changed, p)
		}
		sort.Strings(changed)
	}
	plan.Changed = changed

	touched := map[string][]string{}
	var refreshFor []string
	for _, p := range changed {
		name := ws.ResourceOf(p)
		if name == "" {
			plan.Unmapped = append(plan.Unmapped, p)
		} else {
			touched[name] = append(touched[name], p)
		}
		_, statErr := os.Stat(filepath.Join(ws.Root(), filepath.FromSlash(p)))
		code := status[p]
		switch {
		case name == "":
		case isManifest(p):
			refreshFor = append(refreshFor, p+" (manifest)")
		case code == "??" || strings.ContainsAny(code, "AD") || statErr != nil:
			refreshFor = append(refreshFor, p+" (new or removed file)")
		}
	}
	plan.Unmapped = plan.Unmapped[:min(len(plan.Unmapped), 20)]
	if len(refreshFor) > 0 {
		plan.Refresh = true
		plan.RefreshReason = "resource list may have changed: " + strings.Join(refreshFor[:min(len(refreshFor), 5)], ", ")
	}

	graph := f.dependencyGraph(changed, touched)
	for _, name := range sortedKeys(touched) {
		files := touched[name]
		plan.Touched = append(plan.Touched, Impact{name, []string{fmt.Sprintf("%d changed file(s): %s", len(files), strings.Join(files[:min(len(files), 5)], ", "))}})
	}
	for _, name := range sortedKeys(graph.reasons) {
		plan.Dependents = append(plan.Dependents, Impact{name, graph.reasons[name]})
	}
	affected := map[string]bool{}
	for name := range touched {
		affected[name] = true
	}
	for name := range graph.reasons {
		affected[name] = true
	}
	var cycle []string
	plan.RestartOrder, cycle = restartOrder(affected, touched, graph.before)
	if len(cycle) > 0 {
		plan.Warnings = append(plan.Warnings, "dependency cycle among "+strings.Join(cycle, ", ")+": they are restarted in name order")
	}
	plan.Scenarios = f.relevantScenarios(affected)
	return plan, nil
}

type depGraph struct {
	reasons map[string][]string // dependents only
	before  map[string][]string // resource -> resources that must restart before it
}

// dependencyGraph finds the resources that depend on the touched ones. A
// resource depends on another through its manifest, directly or transitively,
// or by using an event or export found in a changed file.
func (f *feature) dependencyGraph(changed []string, touched map[string][]string) depGraph {
	ws := f.env.Workspace
	graph := depGraph{reasons: map[string][]string{}, before: map[string][]string{}}
	dependents := map[string][]string{}
	for _, resource := range ws.Resources() {
		for _, dep := range resource.Dependencies {
			dependents[dep] = append(dependents[dep], resource.Name)
		}
	}
	changedSet := map[string]bool{}
	for _, p := range changed {
		changedSet[p] = true
	}
	type queued struct{ name, why string }
	var queue []queued
	type origin struct{ resource, file string }
	defined := map[[2]string]origin{}
	symbols := ws.Symbols()
	for _, symbol := range symbols {
		if (symbol.Kind == "event" || symbol.Kind == "export") && changedSet[symbol.File] {
			defined[[2]string{symbol.Kind, symbol.Name}] = origin{symbol.Resource, symbol.File}
		}
	}
	for _, symbol := range symbols {
		from, shared := defined[[2]string{symbol.Kind, symbol.Name}]
		if _, owned := touched[symbol.Resource]; !shared || owned || symbol.Resource == "" || symbol.Resource == from.resource {
			continue
		}
		queue = append(queue, queued{symbol.Resource, fmt.Sprintf("uses %s %q found in %s (%s)", symbol.Kind, symbol.Name, from.resource, from.file)})
		if from.resource != "" {
			graph.before[symbol.Resource] = append(graph.before[symbol.Resource], from.resource)
		}
	}
	for name := range touched {
		for _, dependent := range dependents[name] {
			queue = append(queue, queued{dependent, fmt.Sprintf("depends on %s in its manifest", name)})
			graph.before[dependent] = append(graph.before[dependent], name)
		}
	}
	for len(queue) > 0 {
		item := queue[0]
		queue = queue[1:]
		if _, isTouched := touched[item.name]; isTouched {
			continue
		}
		_, known := graph.reasons[item.name]
		if !has(graph.reasons[item.name], item.why) {
			graph.reasons[item.name] = append(graph.reasons[item.name], item.why)
		}
		if known {
			continue
		}
		for _, dependent := range dependents[item.name] {
			queue = append(queue, queued{dependent, fmt.Sprintf("depends on %s in its manifest, which is affected", item.name)})
			graph.before[dependent] = append(graph.before[dependent], item.name)
		}
	}
	return graph
}

func has[T comparable](list []T, value T) bool {
	for _, v := range list {
		if v == value {
			return true
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// restartOrder sorts the affected resources so that dependencies come first.
// Touched resources win ties. Members of a cycle come last, by name.
func restartOrder(affected map[string]bool, touched map[string][]string, before map[string][]string) (order, cycle []string) {
	pending := map[string]int{}
	after := map[string][]string{}
	for name := range affected {
		pending[name] += 0
		seen := map[string]bool{}
		for _, dep := range before[name] {
			if affected[dep] && dep != name && !seen[dep] {
				seen[dep] = true
				pending[name]++
				after[dep] = append(after[dep], name)
			}
		}
	}
	for len(pending) > 0 {
		var ready []string
		for name, count := range pending {
			if count == 0 {
				ready = append(ready, name)
			}
		}
		if len(ready) == 0 {
			cycle = sortedKeys(pending)
			return append(order, cycle...), cycle
		}
		sort.Slice(ready, func(i, j int) bool {
			_, ti := touched[ready[i]]
			_, tj := touched[ready[j]]
			if ti != tj {
				return ti
			}
			return ready[i] < ready[j]
		})
		next := ready[0]
		delete(pending, next)
		order = append(order, next)
		for _, name := range after[next] {
			pending[name]--
		}
	}
	return order, nil
}

// relevantScenarios picks the saved scenarios that name an affected resource or
// one of its events and exports.
func (f *feature) relevantScenarios(affected map[string]bool) []Impact {
	_, scenarios, err := f.list()
	if err != nil || len(scenarios) == 0 {
		return nil
	}
	names := map[string]string{}
	for _, symbol := range f.env.Workspace.Symbols() {
		if (symbol.Kind == "event" || symbol.Kind == "export") && affected[symbol.Resource] {
			names[symbol.Name] = fmt.Sprintf("%s %q of %s", symbol.Kind, symbol.Name, symbol.Resource)
		}
	}
	var out []Impact
	for _, sc := range scenarios {
		var reasons []string
		for _, resource := range sc.Resources {
			if affected[resource] {
				reasons = append(reasons, "lists resource "+resource)
			}
		}
		data, _ := json.Marshal([]any{sc.Setup, sc.Steps, sc.Teardown})
		var generic any
		_ = json.Unmarshal(data, &generic)
		for _, leaf := range stringLeaves(generic, nil) {
			if affected[leaf] && !has(reasons, "mentions resource "+leaf) {
				reasons = append(reasons, "mentions resource "+leaf)
			}
			for name, what := range names {
				if (leaf == name || len(name) >= 6 && strings.Contains(leaf, name)) && !has(reasons, "mentions "+what) {
					reasons = append(reasons, "mentions "+what)
				}
			}
		}
		if len(reasons) > 0 {
			sort.Strings(reasons)
			out = append(out, Impact{sc.Name, reasons[:min(len(reasons), 5)]})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func stringLeaves(value any, into []string) []string {
	switch node := value.(type) {
	case string:
		return append(into, node)
	case []any:
		for _, element := range node {
			into = stringLeaves(element, into)
		}
	case map[string]any:
		for _, element := range node {
			into = stringLeaves(element, into)
		}
	}
	return into
}

type verifyArgs struct {
	pathsArgs
	SyncWaitSec int   `json:"syncWaitSec,omitempty"`
	SettleSec   int   `json:"settleSec,omitempty"`
	Scenarios   *bool `json:"scenarios,omitempty"`
}

// Verdict is the compact answer of change.verify.
type Verdict struct {
	Verdict   string            `json:"verdict"`
	Reason    string            `json:"reason,omitempty"`
	Plan      *Plan             `json:"plan"`
	Refreshed bool              `json:"refreshed,omitempty"`
	Restarted []string          `json:"restarted,omitempty"`
	Errors    []ScriptError     `json:"scriptErrors,omitempty"`
	Scenarios []scenarioVerdict `json:"scenarios,omitempty"`
}

type scenarioVerdict struct {
	Name    string   `json:"name"`
	Verdict string   `json:"verdict"`
	Failure *Failure `json:"failure,omitempty"`
	Report  string   `json:"report,omitempty"`
	HTML    string   `json:"html,omitempty"`
}

func (f *feature) changeVerify(ctx context.Context, raw json.RawMessage) (any, error) {
	var args verifyArgs
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	if args.SyncWaitSec < 0 || args.SyncWaitSec > 120 || args.SettleSec < 0 || args.SettleSec > 60 {
		return nil, live.Errorf(live.CodeInvalid, "syncWaitSec is at most 120 and settleSec at most 60")
	}
	if !f.busy.TryLock() {
		return nil, live.Errorf(live.CodeUnavailable, "another scenario is running")
	}
	defer f.busy.Unlock()
	plan, err := f.plan(ctx, args.Paths)
	if err != nil {
		return nil, err
	}
	verdict := &Verdict{Plan: plan}
	if len(plan.RestartOrder) == 0 {
		verdict.Verdict, verdict.Reason = "no_change", "no change touches an indexed resource"
		return verdict, nil
	}
	if !sleep(ctx, time.Duration(args.SyncWaitSec)*time.Second) {
		return nil, ctx.Err()
	}
	cursor := f.env.Timeline.Cursor()
	fail := func(format string, a ...any) (any, error) {
		verdict.Verdict, verdict.Reason = Failed, fmt.Sprintf(format, a...)
		return verdict, nil
	}
	if plan.Refresh {
		if err := f.env.CallAs(ctx, "resource.refresh", map[string]any{}, nil); err != nil {
			return fail("refresh failed: %v", err)
		}
		verdict.Refreshed = true
	}
	for _, name := range plan.RestartOrder {
		if err := f.env.CallAs(ctx, "resource.restart", map[string]any{"name": name}, nil); err != nil {
			return fail("restart of %s failed: %v", name, err)
		}
		verdict.Restarted = append(verdict.Restarted, name)
	}
	settle := time.Duration(args.SettleSec) * time.Second
	if args.SettleSec == 0 {
		settle = 3 * time.Second
	}
	if !sleep(ctx, settle) {
		return nil, ctx.Err()
	}
	if verdict.Errors = f.scriptErrors(cursor, plan.RestartOrder); len(verdict.Errors) > 0 {
		first := verdict.Errors[0]
		return fail("new script error in %s: %s%s", first.Resource, first.Text, first.location())
	}
	verdict.Verdict = Passed
	if args.Scenarios != nil && !*args.Scenarios {
		return verdict, nil
	}
	for _, impact := range plan.Scenarios[:min(len(plan.Scenarios), maxScenariosPerVerify)] {
		sc, _, err := f.read(impact.Name)
		if err == nil {
			err = sc.validate(f.actions())
		}
		if err != nil {
			verdict.Scenarios = append(verdict.Scenarios, scenarioVerdict{Name: impact.Name, Verdict: Failed, Failure: &Failure{Message: live.AsError(err).Message}})
			verdict.Verdict, verdict.Reason = Failed, fmt.Sprintf("scenario %s is unusable", impact.Name)
			continue
		}
		summary := f.runScenario(ctx, sc, nil, 1)
		verdict.Scenarios = append(verdict.Scenarios, scenarioVerdict{impact.Name, summary.Verdict, summary.Failure, summary.Report, summary.HTML})
		if summary.Verdict != Passed {
			verdict.Verdict, verdict.Reason = Failed, fmt.Sprintf("scenario %s %s", impact.Name, summary.Verdict)
		}
	}
	return verdict, nil
}

func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	select {
	case <-time.After(d):
		return true
	case <-ctx.Done():
		return false
	}
}
