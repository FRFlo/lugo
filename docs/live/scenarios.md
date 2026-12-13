# Waiting, scenarios and change verification

Package `live/scenario` gives an agent the means to act, wait, assert, prove and
replay. A scenario is a JSON file that can be run again after every change.

| Action | Purpose |
| --- | --- |
| `wait.entry` | Wait for a timeline entry, or prove that none appears. |
| `wait.until` | Poll a read-only action until conditions on its result hold. |
| `scenario.run` | Run a scenario given inline or by name. |
| `scenario.save`, `scenario.list`, `scenario.read`, `scenario.delete` | Manage saved scenarios. |
| `scenario.report`, `scenario.reports` | Read past reports. |
| `change.plan` | Say which resources and scenarios a change concerns, and in which order to restart. |
| `change.verify` | Do it: refresh, restart in order, fail on new script errors, run the scenarios. |

## wait.entry

Waits for the first timeline entry after a cursor. The fields of `live.Match`
select the entry: `source`, `kind`, `client`, `resource`, `name`, `contains`,
`pattern` (RE2, applied to the text). `dataMatch` adds a partial JSON match on
the entry data: every key given must match, an array matches when each of its
elements is found in the actual array, scalars are compared for equality.

* `cursor`: only entries after this sequence number count. Default: now.
  Take the cursor of a previous result before acting so that a fast reaction
  is never missed.
* `timeoutSec`: at most 300. Default 30.
* `absent: true`: succeed only if no matching entry appears during `timeoutSec`
  (default 3). An entry that appears fails with `failed` and quotes the entry.

The result is `{"entry": {...}, "cursor": 42}`, or `{"absent": true, "cursor": 42}`.
A missing entry is the error `timeout`.

## wait.until

`{"action": "live.status", "with": {...}, "conditions": [...], "timeoutSec": 30, "intervalMs": 500}`

Only read-only actions can be polled. Transient failures such as `unavailable`
are retried until the deadline; `invalid_argument`, `not_found`, `not_allowed`
and `stopped` end the wait at once. On timeout the error message holds the first
failing condition and the last value, so that the agent sees why.

## Conditions

`{"path": "pos.x", "op": "near", "value": 12.5, "tolerance": 0.5}`

`path` is a dotted path with array indexes (`list[0].name`, `list.0.name`, a
negative index counts from the end: `entries[-1]`) or a JSON pointer
(`/pos/x`). An empty path is the whole value.

| Operator | Holds when |
| --- | --- |
| `equals`, `not_equals` | JSON equality (numbers compare by value). A missing path is never equal. |
| `contains` | a string contains the substring, an array has the element, an object has the key |
| `matches` | the RE2 pattern matches the string (other values are matched as their JSON text) |
| `exists` | the path resolves to a value other than `null` |
| `absent` | the path is missing or `null` |
| `gt`, `gte`, `lt`, `lte` | both are numbers and the comparison holds |
| `near` | a number within `tolerance`, or a vector within `tolerance` of `{x, y, z}` (the axes given in `value` count; the actual value is an object or an `[x, y, z]` array). `tolerance` is required. |

## Scenario format

The JSON Schema is `live/scenario/schema.json`; it is also what the MCP input
schema of `scenario.run` and `scenario.save` uses.

```json
{
  "name": "garage-enter",
  "description": "Entering the garage spawns the player's cars",
  "resources": ["garage"],
  "client": "tester",
  "timeoutSec": 120,
  "allowErrors": false,
  "variables": {"plate": "LUGO001"},
  "setup": [],
  "steps": [],
  "teardown": []
}
```

* `resources`: script errors (`kind: error` entries) of these resources that
  appear during the run fail it, unless `allowErrors` is true. `change.verify`
  also uses the list to pick the scenarios worth running.
* `client`: given to every step whose action accepts a `client` argument and
  does not set it.
* `timeoutSec`: deadline of setup and steps together, default 300, at most 1800.
* `setup` runs first. If it fails, the steps are skipped.
* `teardown` always runs, even after a failure, a timeout or a cancellation,
  with its own time limit of one minute. It does not run after an emergency
  stop of live control: nothing may act then. Every teardown step runs even if
  an earlier one fails. A failing teardown fails the run.
* A scenario holds at most 200 steps and its file at most 256 KiB.

### Steps

| Field | Meaning |
| --- | --- |
| `name` | Label in the report. |
| `do` | Action name. `scenario.*` and `change.*` are refused: no recursion. |
| `with` | Arguments of the action. |
| `save` | Variable receiving the result. In a step without `do` it receives the matched entry; with `do` and `waitFor` the entry is saved as `<save>_entry`. |
| `expect` | Conditions on the result. In a step without `do` they apply to the variables. |
| `waitFor` | An entry that must appear: the fields of `wait.entry` plus `withinSec` (default 10, at most 300). |
| `expectNo` | No such entry may appear: the same fields plus `forSec` (default 3, at most 300). After a `waitFor`, only entries after the awaited one count. |
| `expectError` | The action must fail with this error code. The error `{code, message}` becomes the result. |
| `retry` | `{"times": 2, "delayMs": 500}`: repeat the whole step after a failure. |
| `capture` | `true`: screenshot after the step. `false`: never. Default: only when it fails. |
| `continueOnFailure` | Run the next steps anyway. The run still fails. |

A step without `do` may only wait or assert: it needs `waitFor`, `expectNo` or
`expect`.

The cursor is taken before the action, so an entry produced while the action
runs is seen by `waitFor` and `expectNo`.

### Variables

`"${plate}"`, `"${player.pos.x}"`, `"${list[0]}"`. When the string is exactly one
reference, the JSON type of the variable is kept (a number stays a number, an
object stays an object); inside a longer string the value is written as text.
`"$${"` writes a literal `${`. An unknown variable fails the step. Variables come
from `variables`, from the `variables` argument of `scenario.run` (which wins)
and from `save`. Every string of a step is interpolated just before it runs,
including `with`, `expect` values and the fields of `waitFor` and `expectNo`.

### Example: a garage

```json
{
  "name": "garage-enter",
  "description": "Entering the garage lists the player's cars and takes one out",
  "resources": ["garage"],
  "client": "tester",
  "setup": [
    {"name": "player is outside", "do": "player.teleport", "with": {"x": 215.8, "y": -810.1, "z": 30.7}}
  ],
  "steps": [
    {
      "name": "walk into the garage zone",
      "do": "player.teleport",
      "with": {"x": 228.4, "y": -993.5, "z": -99.0},
      "waitFor": {"kind": "event", "name": "garage:entered", "dataMatch": {"cars": [{"plate": "LUGO001"}]}, "withinSec": 10},
      "save": "enter"
    },
    {
      "name": "the garage lists the car",
      "do": "export.call",
      "with": {"resource": "garage", "export": "listCars"},
      "save": "cars",
      "expect": [
        {"path": "[0].plate", "op": "equals", "value": "LUGO001"},
        {"path": "[1]", "op": "absent"}
      ]
    },
    {
      "name": "take the car out",
      "do": "event.trigger",
      "with": {"name": "garage:takeOut", "args": ["${cars[0].plate}"]},
      "waitFor": {"kind": "event", "name": "garage:spawned"},
      "expectNo": {"kind": "error", "resource": "garage", "forSec": 3}
    },
    {
      "name": "the player is next to the garage",
      "do": "player.state",
      "expect": [{"path": "coords", "op": "near", "value": {"x": 228.4, "y": -993.5, "z": -99.0}, "tolerance": 15}]
    }
  ],
  "teardown": [
    {"name": "back outside", "do": "player.teleport", "with": {"x": 215.8, "y": -810.1, "z": 30.7}}
  ]
}
```

Actions used here belong to other packages; any registered action can be a step.

## scenario.run

`{"name": "garage-enter"}` or `{"scenario": {...}}`, with optional `variables`
and `repeat` (1 to 20). Only one scenario runs at a time. The scenario counts
against the task limits: the run is one action and each step calls its action
through the registry, so `maxActions`, `maxRestarts` and the emergency stop
apply. Each step also writes an `agent` entry named `scenario.step` in the
timeline.

With `repeat`, the whole scenario runs N times. The verdict is `flaky` when some
runs pass and some fail, and the report gives the pass rate.

The answer is compact: verdict (`passed`, `failed`, `flaky`, `cancelled`), step
counts, the first failure with `expected` and `actual`, script errors with
`file:line`, the report identifier and the paths of the JSON and HTML reports.

## Saved scenarios

`scenario.save` writes `<workspace>/<scenarioDir>/<name>.json` (default
`.lugo/scenarios`). Names are letters, digits, dash and underscore, 64
characters at most. The write is atomic and an existing scenario is never
replaced unless `replace` is true. Links are never followed: a scenario
directory or file that is a symlink is refused.

## Reports

Reports live in the live data directory under `reports/`, as
`<date>-<name>-<id>.json` and `.html`, plus one PNG per capture. The newest 30
are kept. The HTML page is self-contained: no script, no external resource,
a restrictive content security policy, light and dark themes, captures embedded.
Its labels follow `LUGO_MCP_LOCALE` (`en`, `fr`) through the messages
`live.report.*`. Everything that came from the game is escaped.

A report holds the verdict, each step with its duration, expected versus actual,
the timeline entries around a failure, the script errors, captures taken before
the steps, after them and when a step fails (through `game.capture` when it is
registered; a missing capture is noted, never fatal), the `git diff --stat` of
the workspace, and the task usage before and after.

## change.plan and change.verify

`change.plan {"paths": ["garage/server/main.lua"]}`. Without paths, the changes
are detected with `git status` (no shell; no git is tolerated and reported).

The plan lists:

* the resources **touched** by the paths;
* the resources that **depend** on them: through `dependencies` of their
  manifest, transitively, or because they use an event or export that appears
  in a changed file. Each comes with its reason;
* the **restart order**: dependencies first, touched resources before others
  when free. A dependency cycle is reported and its members are restarted in
  name order;
* whether a **refresh** is needed: a manifest changed, or a file is new or gone;
* the **saved scenarios** worth running: those listing an affected resource in
  `resources`, or whose steps mention an affected resource, or one of the
  events or exports of the affected resources.

`change.verify` accepts the same `paths` plus `syncWaitSec` (pause before acting,
for files that reach the server by a sync), `settleSec` (watch for script errors
after the restarts, default 3) and `scenarios` (default true). It refreshes if
needed, restarts the resources in order with `resource.refresh` and
`resource.restart`, fails on new script errors of the affected resources,
then runs the relevant scenarios (at most 10) and answers with one verdict:
`passed`, `failed` (with the reason) or `no_change`. It counts as a restart
against `maxRestarts` in addition to the restarts it performs.
