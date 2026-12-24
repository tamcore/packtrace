package battery

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const (
	noEnergy    = "No interval passed every check. This report shows no measured energy."
	disagreeing = "Charge readings: The charge channels of the vehicle disagree. Packtrace picks none of them."
)

func quality(r Report, p Profile) string {
	var b strings.Builder
	for _, f := range r.Quality(p) {
		fmt.Fprintf(&b, "[%s] %s: %s\n", f.Section, f.Label, f.Text)
	}
	return b.String()
}

func TestQualityStatesCoverage(t *testing.T) {
	known, r := shipped(t, ByDefault), analyzed(t, defaults(t), sample(t, "snapshot.txt"))
	has(t, quality(r, known), "[readings] Cell voltages: Readings from 93 of 96 groups. The spread of ",
		"mV covers only these.", "[readings] Temperatures: Readings from 24 of 24 sensors. The spread is 2.20 °C.")
	for _, p := range []Profile{{Provenance: Legacy}, unidentified(t)} {
		got := quality(r, p)
		has(t, got, "Readings from 93 groups. Positions without a reading: 3. The expected number is unknown.",
			"Readings from 24 sensors. The expected number is unknown.")
		if strings.Contains(got, " of 96") || strings.Contains(got, " of 24") {
			t.Errorf("%s: total without a profile in %s", p.Provenance, got)
		}
	}
	has(t, quality(ofUnknown(t, sample(t, constantFile)), unidentified(t)),
		"[] Cell voltages: This export has no usable cell-group channels.")
}

func TestQualityPutsLimitsFirst(t *testing.T) {
	p := shipped(t, ByDefault)
	r := analyzeShape(t, sample(t, "conflict.csv"))
	has(t, quality(r, p),
		"[intervals] Intervals: The figures cover interval 1 of 3 only. Others: 1 unresolved, 1 excluded.")
	other, err := r.Select(2)
	if err != nil {
		t.Fatal(err)
	}
	other.End.Bad, other.Misread, other.Excess = true, []string{"one"}, []string{"two"}
	other.Check = &CrossCheck{Status: Inconsistent}
	got := quality(other, p)
	order := []string{"interval 3 of 3 only. Others: 1 excluded, 1 accepted.", "[limits] " + disagreeing,
		"[limits] Energy: The integrated pack power contradicts the energy counters.",
		"[checks] Excluded data: Readings that failed range or unit checks, wrong single charge readings, " +
			"channels beyond the number in the profile.", "Cell voltages", "Temperatures"}
	has(t, got, order...)
	if !slices.IsSortedFunc(order, func(a, b string) int { return strings.Index(got, a) - strings.Index(got, b) }) {
		t.Errorf("wrong order in %s", got)
	}
	manual, err := other.WithDashboard(Dashboard{Start: 90, End: 12}, p)
	if err != nil {
		t.Fatal(err)
	}
	has(t, quality(manual, p), "A second result uses the dashboard readings of the user.")
}

func TestQualityWithoutFigures(t *testing.T) {
	p := shipped(t, ByDefault)
	r := analyzeShape(t, sample(t, "duplicates.csv"))
	has(t, quality(r, p), "[intervals] Intervals: "+noEnergy+" Found: 1 ambiguous.")
	r.Intervals[0].Confirmed = true
	r, err := r.Select(0)
	if err != nil {
		t.Fatal(err)
	}
	has(t, quality(r, p), "[checks] Intervals: The user confirmed this interval in spite of open questions.")
	has(t, quality(analyzeShape(t, sample(t, constantFile)+fmt.Sprintf(bmsRow, 6480, 24)), p),
		noEnergy+" Found: 1 unresolved.", "[conditions] "+disagreeing)
	broken := strings.Replace(sample(t, endFile), "Total accumulated charge", "Other", 1)
	has(t, quality(ofUnknown(t, sample(t, startFile), broken), unidentified(t)),
		"[limits] Energy: Not measured. Both endpoints need")
}

// A report without a warning must not read like a verdict.
func TestQualityGivesNoAllClear(t *testing.T) {
	p := shipped(t, Confirmed)
	for _, name := range []string{"rounded.txt", constantFile, midtrip} {
		r := analyzeShape(t, sample(t, name))
		got := strings.ToLower(quality(r, p) + QualityNote)
		for _, bad := range []string{"no problem", "no issue", "good", "healthy", "passed all", "77", "% of"} {
			if strings.Contains(got, bad) {
				t.Errorf("%s: %q in %s", name, bad, got)
			}
		}
		if len(r.Quality(p)) == 0 {
			t.Errorf("%s: empty summary", name)
		}
	}
	has(t, QualityNote, "say nothing about the health")
}
