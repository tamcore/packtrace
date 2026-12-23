package battery

import (
	"math"
	"strings"
	"testing"
)

func near(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Errorf("%s = %.6f, want %.6f", name, got, want)
	}
}

func checked(t *testing.T, name string) *CrossCheck {
	t.Helper()
	r, err := Analyze([]string{sample(t, name)})
	if err != nil {
		t.Fatal(err)
	}
	if r.Check == nil {
		t.Fatalf("%s: no cross-check", name)
	}
	return r.Check
}

// The worked example in docs/analysis.md: 400.0 V × 100.0 A for 6480 s sampled every 60 s.
func TestConstantPowerWorkedExample(t *testing.T) {
	r, err := Analyze([]string{sample(t, "constant.csv")})
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != kindDischarge || r.Energy != "72.00" || r.Projected != "80.0" {
		t.Fatalf("%+v", r)
	}
	c, out := r.Check, r.Check.Output
	if c.Status != Consistent || c.Coverage != 100 {
		t.Fatalf("%+v", c)
	}
	near(t, "integrated", out.Integrated, 72)
	near(t, "counter", out.Counter, 72)
	near(t, "quantization", out.Quantization, 0.045+0.01)
	near(t, "sampling", out.Sampling, 0)
	near(t, "extrapolation", out.Extrapolation, 0)
	near(t, "calibration", out.Calibration, 1.44)
	near(t, "bound", out.Bound(), 1.495)
	near(t, "input", c.Input.Integrated, 0)
	near(t, "input bound", c.Input.Bound(), 0.01)
}

func TestMissingSamplesWidenBound(t *testing.T) {
	c := checked(t, "gaps.csv")
	covered := 6480.0 - 1860
	near(t, "coverage", c.Coverage, 100*covered/6480)
	near(t, "integrated", c.Output.Integrated, 72)
	near(t, "extrapolation", c.Output.Extrapolation, 72.0*1860/6480)
	near(t, "quantization", c.Output.Quantization, 0.055)
	if c.Status != Consistent || !strings.Contains(strings.Join(c.Reasons, " "), "extrapolated") {
		t.Fatalf("%+v", c)
	}
}

func TestSparseVoltageWithholds(t *testing.T) {
	src := sample(t, "gaps.csv")
	var kept []string
	for line := range strings.SplitSeq(src, "\n") {
		if !strings.Contains(line, "Battery voltage") || strings.HasPrefix(line, "60;") ||
			strings.HasPrefix(line, "120;") || strings.HasPrefix(line, "180;") {
			kept = append(kept, line)
		}
	}
	r, err := Analyze([]string{strings.Join(kept, "\n")})
	if err != nil || r.Check == nil || r.Check.Status != Withheld {
		t.Fatalf("%v %+v", err, r.Check)
	}
}

func TestReversedCurrentWithholds(t *testing.T) {
	c := checked(t, "reversed.csv")
	if c.Status != Withheld || !strings.Contains(c.Reasons[0], "sign") {
		t.Fatalf("%+v", c)
	}
}

func TestNoCurrentChannel(t *testing.T) {
	c := checked(t, "drive.csv")
	if c.Status != Unavailable || len(c.Reasons) == 0 {
		t.Fatalf("%+v", c)
	}
	r, _ := Analyze([]string{sample(t, "start.txt"), sample(t, "end.txt")})
	if r.Check != nil {
		t.Fatal("snapshot pairs cannot be integrated")
	}
}

func TestCounterDisagreement(t *testing.T) {
	src := strings.ReplaceAll(sample(t, "constant.csv"), "Current;100.0", "Current;90.0")
	r, err := Analyze([]string{src})
	if err != nil || r.Check.Status != Inconsistent {
		t.Fatalf("%v %+v", err, r.Check)
	}
}

func TestVoltageResolution(t *testing.T) {
	src := strings.ReplaceAll(sample(t, "constant.csv"), "voltage;400.0", "voltage;400.00")
	r, err := Analyze([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	// 10 mV voltage steps: (0.5·0.01 V·100 A + 0.5·0.1 A·400 V) · 1.8 h + 0.01 kWh counter step.
	near(t, "quantization", r.Check.Output.Quantization, 0.0205*1.8+0.01)
}

func TestResolution(t *testing.T) {
	for in, want := range map[string]float64{"400": 1, "400.0": 0.1, " 3,85 ": 0.01, "-0.125": 0.001} {
		if got := resolution(in); math.Abs(got-want) > 1e-12 {
			t.Errorf("%q: %g", in, got)
		}
	}
}
