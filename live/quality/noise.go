package quality

import (
	"fmt"
	"math"
	"sort"
)

// Verdicts of a comparison.
const (
	verdictRegression   = "regression"
	verdictImprovement  = "improvement"
	verdictUnchanged    = "unchanged"
	verdictInconclusive = "inconclusive"
)

// thresholds decide when a difference is worth reporting. A change must exceed
// both, so a large percentage of a tiny value and a tiny percentage of a large
// one are not flagged.
type thresholds struct {
	RelativePercent float64
	Absolute        float64
}

// Metric is one compared quantity: its median over the repeated runs and the
// run-to-run noise that bounds what can be concluded.
type Metric struct {
	Name         string    `json:"name"`
	Unit         string    `json:"unit"`
	Baseline     float64   `json:"baseline"`
	Now          float64   `json:"now"`
	Delta        float64   `json:"delta"`
	DeltaPercent float64   `json:"deltaPercent"`
	Noise        float64   `json:"noise"`
	Verdict      string    `json:"verdict"`
	Reason       string    `json:"reason"`
	BaselineRuns []float64 `json:"baselineRuns"`
	NowRuns      []float64 `json:"nowRuns"`
}

func median(values []float64) float64 {
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

// spread is the range of the runs: with only a handful of runs it is the
// honest estimate of what a repeated measurement can differ by.
func spread(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	lo, hi := values[0], values[0]
	for _, v := range values {
		lo, hi = math.Min(lo, v), math.Max(hi, v)
	}
	return hi - lo
}

// judge refuses to conclude when the difference is not larger than the noise
// observed between the repeated runs on either side.
func judge(name, unit string, base, now []float64, t thresholds) Metric {
	m := Metric{Name: name, Unit: unit, BaselineRuns: base, NowRuns: now}
	m.Baseline, m.Now = median(base), median(now)
	m.Delta = m.Now - m.Baseline
	if m.Baseline > 0 {
		m.DeltaPercent = m.Delta / m.Baseline * 100
	}
	m.Noise = math.Max(spread(base), spread(now))
	significant := math.Abs(m.Delta) >= t.Absolute &&
		math.Abs(m.Delta) >= t.RelativePercent/100*math.Max(m.Baseline, 1e-9)
	switch {
	case len(base) < 2 || len(now) < 2:
		m.Verdict, m.Reason = verdictInconclusive, "at least two runs on each side are needed to estimate the noise"
	case !significant:
		m.Verdict, m.Reason = verdictUnchanged, "the difference is below the relative and absolute thresholds"
	case math.Abs(m.Delta) <= m.Noise:
		m.Verdict = verdictInconclusive
		m.Reason = fmt.Sprintf("the difference of %.3f %s is not larger than the run-to-run noise of %.3f %s", math.Abs(m.Delta), unit, m.Noise, unit)
	case m.Delta > 0:
		m.Verdict, m.Reason = verdictRegression, fmt.Sprintf("%.3f %s above the baseline, beyond the noise of %.3f %s", m.Delta, unit, m.Noise, unit)
	default:
		m.Verdict, m.Reason = verdictImprovement, fmt.Sprintf("%.3f %s below the baseline, beyond the noise of %.3f %s", -m.Delta, unit, m.Noise, unit)
	}
	return m
}

// overall summarizes metrics without hiding doubt: one regression is a
// regression, otherwise any inconclusive metric keeps the whole inconclusive.
func overall(metrics []Metric) string {
	counts := map[string]int{}
	for _, m := range metrics {
		counts[m.Verdict]++
	}
	switch {
	case counts[verdictRegression] > 0:
		return verdictRegression
	case counts[verdictInconclusive] > 0:
		return verdictInconclusive
	case counts[verdictImprovement] > 0:
		return verdictImprovement
	}
	return verdictUnchanged
}
