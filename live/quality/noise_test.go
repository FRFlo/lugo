package quality

import "testing"

func TestJudge(t *testing.T) {
	th := thresholds{RelativePercent: 20, Absolute: 0.05}
	tests := []struct {
		name      string
		base, now []float64
		want      string
	}{
		{"clear regression", []float64{1.0, 1.02, 0.98}, []float64{2.0, 2.05, 1.95}, verdictRegression},
		{"clear improvement", []float64{2.0, 2.05, 1.95}, []float64{1.0, 1.02, 0.98}, verdictImprovement},
		{"difference inside the noise", []float64{1.0, 2.0, 1.5}, []float64{1.6, 2.2, 1.4}, verdictUnchanged},
		{"significant but noisy", []float64{1.0, 1.9, 1.0}, []float64{2.0, 1.2, 2.4}, verdictInconclusive},
		{"tiny absolute change", []float64{0.001, 0.001}, []float64{0.004, 0.004}, verdictUnchanged},
		{"small relative change", []float64{10, 10.01}, []float64{11, 11.01}, verdictUnchanged},
		{"single run cannot estimate noise", []float64{1}, []float64{5}, verdictInconclusive},
		{"new resource", []float64{0, 0, 0}, []float64{0.5, 0.52, 0.48}, verdictRegression},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := judge("r", "ms", tt.base, tt.now, th)
			if got.Verdict != tt.want {
				t.Errorf("verdict = %s (%s), want %s", got.Verdict, got.Reason, tt.want)
			}
		})
	}
}

func TestJudgeRefusesWhenNoiseExceedsDifference(t *testing.T) {
	m := judge("r", "ms", []float64{1, 3}, []float64{3, 5}, thresholds{20, 0.05})
	if m.Verdict != verdictInconclusive || m.Noise != 2 || m.Delta != 2 {
		t.Errorf("%+v", m)
	}
}

func TestOverall(t *testing.T) {
	m := func(v string) Metric { return Metric{Verdict: v} }
	for want, metrics := range map[string][]Metric{
		verdictRegression:   {m(verdictUnchanged), m(verdictInconclusive), m(verdictRegression)},
		verdictInconclusive: {m(verdictUnchanged), m(verdictImprovement), m(verdictInconclusive)},
		verdictImprovement:  {m(verdictUnchanged), m(verdictImprovement)},
		verdictUnchanged:    {m(verdictUnchanged)},
	} {
		if got := overall(metrics); got != want {
			t.Errorf("overall = %s, want %s", got, want)
		}
	}
}

func TestMedianAndSpread(t *testing.T) {
	if median([]float64{3, 1, 2}) != 2 || median([]float64{4, 1, 2, 3}) != 2.5 || median(nil) != 0 {
		t.Error("median")
	}
	if spread([]float64{2, 5, 3}) != 3 || spread(nil) != 0 {
		t.Error("spread")
	}
}
