package scenario

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/FRFlo/lugo/live"
)

const (
	maxSteps         = 200
	defaultTimeout   = 300
	maxTimeout       = 1800
	defaultWithinSec = 10
	defaultForSec    = 3
	maxWaitSec       = 300
)

// Scenario is a replayable test of a resource, stored as JSON.
type Scenario struct {
	Name        string         `json:"name,omitempty"`
	Description string         `json:"description,omitempty"`
	Resources   []string       `json:"resources,omitempty"`
	Client      string         `json:"client,omitempty"`
	TimeoutSec  int            `json:"timeoutSec,omitempty"`
	AllowErrors bool           `json:"allowErrors,omitempty"`
	Variables   map[string]any `json:"variables,omitempty"`
	Setup       []Step         `json:"setup,omitempty"`
	Steps       []Step         `json:"steps"`
	Teardown    []Step         `json:"teardown,omitempty"`
}

// Step is one action, wait or assertion.
type Step struct {
	Name              string         `json:"name,omitempty"`
	Do                string         `json:"do,omitempty"`
	With              map[string]any `json:"with,omitempty"`
	Save              string         `json:"save,omitempty"`
	Expect            []Condition    `json:"expect,omitempty"`
	WaitFor           *WaitFor       `json:"waitFor,omitempty"`
	ExpectNo          *ExpectNo      `json:"expectNo,omitempty"`
	ExpectError       string         `json:"expectError,omitempty"`
	Retry             *Retry         `json:"retry,omitempty"`
	Capture           *bool          `json:"capture,omitempty"`
	ContinueOnFailure bool           `json:"continueOnFailure,omitempty"`
}

// EntryMatch selects timeline entries by field and, partially, by data.
type EntryMatch struct {
	live.Match
	DataMatch json.RawMessage `json:"dataMatch,omitempty"`
}

type WaitFor struct {
	EntryMatch
	WithinSec int `json:"withinSec,omitempty"`
}

type ExpectNo struct {
	EntryMatch
	ForSec int `json:"forSec,omitempty"`
}

type Retry struct {
	Times   int `json:"times"`
	DelayMs int `json:"delayMs,omitempty"`
}

var (
	namePattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	variablePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// compile returns the predicate of the match, data included.
func (m EntryMatch) compile() (func(live.Entry) bool, error) {
	fields, err := m.Match.Compile()
	if err != nil {
		return nil, err
	}
	if len(m.DataMatch) == 0 {
		return fields, nil
	}
	var expected any
	if err := json.Unmarshal(m.DataMatch, &expected); err != nil {
		return nil, live.Errorf(live.CodeInvalid, "invalid dataMatch: %v", err)
	}
	return func(e live.Entry) bool {
		if !fields(e) {
			return false
		}
		var actual any
		return len(e.Data) > 0 && json.Unmarshal(e.Data, &actual) == nil && partialMatch(expected, actual)
	}, nil
}

func (m EntryMatch) String() string {
	data, _ := json.Marshal(m)
	return string(data)
}

// parseScenario decodes strictly.
func parseScenario(data []byte) (*Scenario, error) {
	var sc Scenario
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&sc); err != nil {
		return nil, live.Errorf(live.CodeInvalid, "invalid scenario: %v", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, live.Errorf(live.CodeInvalid, "a scenario file must contain a single JSON object")
	}
	return &sc, nil
}

// validate checks everything that can be known before running. actions are the registered ones.
func (sc *Scenario) validate(actions map[string]live.Action) error {
	if sc.Name != "" && !namePattern.MatchString(sc.Name) {
		return live.Errorf(live.CodeInvalid, "invalid scenario name %q: use letters, digits, dash and underscore", sc.Name)
	}
	if len(sc.Steps) == 0 {
		return live.Errorf(live.CodeInvalid, "a scenario needs at least one step")
	}
	if len(sc.Setup)+len(sc.Steps)+len(sc.Teardown) > maxSteps {
		return live.Errorf(live.CodeInvalid, "a scenario holds at most %d steps", maxSteps)
	}
	if sc.TimeoutSec < 0 || sc.TimeoutSec > maxTimeout {
		return live.Errorf(live.CodeInvalid, "timeoutSec must be between 1 and %d", maxTimeout)
	}
	for name := range sc.Variables {
		if !variablePattern.MatchString(name) {
			return live.Errorf(live.CodeInvalid, "invalid variable name %q", name)
		}
	}
	for phase, steps := range map[string][]Step{"setup": sc.Setup, "steps": sc.Steps, "teardown": sc.Teardown} {
		for i, step := range steps {
			if err := step.validate(actions); err != nil {
				return live.Errorf(live.CodeInvalid, "%s[%d]: %s", phase, i, live.AsError(err).Message)
			}
		}
	}
	return nil
}

func (s Step) validate(actions map[string]live.Action) error {
	if s.Do == "" {
		if s.WaitFor == nil && s.ExpectNo == nil && len(s.Expect) == 0 {
			return errors.New("a step without do must wait or assert")
		}
		if s.With != nil || s.ExpectError != "" {
			return errors.New("a step without do cannot set with or expectError")
		}
	} else {
		if strings.HasPrefix(s.Do, "scenario.") || strings.HasPrefix(s.Do, "change.") {
			return fmt.Errorf("a scenario cannot call %s", s.Do)
		}
		if _, known := actions[s.Do]; !known {
			return fmt.Errorf("unknown action %q", s.Do)
		}
	}
	if s.Save != "" && !variablePattern.MatchString(s.Save) {
		return fmt.Errorf("invalid save name %q", s.Save)
	}
	for _, c := range s.Expect {
		if !operators[c.Op] {
			return fmt.Errorf("unknown operator %q", c.Op)
		}
		if _, err := splitPath(c.Path); err != nil {
			return err
		}
		if c.Op == "near" && c.Tolerance == nil {
			return errors.New("near needs a tolerance")
		}
		if pattern, ok := c.Value.(string); ok && c.Op == "matches" && !strings.Contains(pattern, "${") {
			if _, err := regexp.Compile(pattern); err != nil {
				return fmt.Errorf("invalid pattern: %v", err)
			}
		}
	}
	if s.WaitFor != nil {
		if _, err := s.WaitFor.compile(); err != nil {
			return err
		}
		if s.WaitFor.WithinSec < 0 || s.WaitFor.WithinSec > maxWaitSec {
			return fmt.Errorf("waitFor.withinSec must be at most %d", maxWaitSec)
		}
	}
	if s.ExpectNo != nil {
		if _, err := s.ExpectNo.compile(); err != nil {
			return err
		}
		if s.ExpectNo.ForSec < 0 || s.ExpectNo.ForSec > maxWaitSec {
			return fmt.Errorf("expectNo.forSec must be at most %d", maxWaitSec)
		}
	}
	if s.Retry != nil && (s.Retry.Times < 1 || s.Retry.Times > 10 || s.Retry.DelayMs < 0 || s.Retry.DelayMs > 30000) {
		return errors.New("retry.times must be 1 to 10 and retry.delayMs at most 30000")
	}
	return nil
}
