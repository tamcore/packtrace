package battery

import (
	"strings"
	"testing"
)

func lines(ls []Line) string {
	var b strings.Builder
	for _, l := range ls {
		b.WriteString(l.Label + ": " + l.Text + "\n")
	}
	return b.String()
}

func has(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			t.Errorf("missing %q in\n%s", p, text)
		}
	}
}

func TestNoBenchmark(t *testing.T) {
	for _, in := range [][]string{{sample(t, "rounded.txt")}, {sample(t, "snapshot.txt")}, {sample(t, constantFile)}} {
		r, err := Analyze(in)
		if err != nil {
			t.Fatal(err)
		}
		text := lines(r.Validation(Profile{}))
		has(t, text, "No benchmark. ",
			"not a certified state of health")
		if strings.Contains(text, "77") || strings.Contains(text, "% of") {
			t.Fatal("relative figure shown", text)
		}
	}
}

func TestRoundedCellsFlagged(t *testing.T) {
	r, _ := Analyze([]string{sample(t, "rounded.txt")})
	if !r.End.Coarse || !strings.Contains(strings.Join(r.Warnings(), " "), "10 mV") {
		t.Fatal("10 mV rounding not flagged")
	}
	has(t, lines(r.Validation(Profile{})), "vehicle estimate", "undocumented")
}

func TestWindowAndCrossCheckLines(t *testing.T) {
	r, _ := Analyze([]string{sample(t, constantFile)})
	has(t, lines(r.Validation(Profile{})), "100.0 → 10.0%", "Hidden reserves", "V·I 72.00 kWh ± 1.495 kWh", "Consistent",
		"Charger and wall losses")
}

func TestManualLines(t *testing.T) {
	m, _ := conflictPair(t).WithDashboard(Dashboard{Start: 100, End: 12}, Profile{Provenance: Legacy})
	has(t, lines(m.Validation(Profile{})), "BMS 96.0%", "BMS 24.0%", "100.0 → 12.0%", "72.7 kWh", "continuous recording")
	u := lines(conflictPair(t).Validation(Profile{}))
	has(t, u, "Unresolved")
}
