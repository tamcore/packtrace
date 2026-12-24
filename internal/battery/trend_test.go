package battery

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

var trendStart = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func versioned(t *testing.T, version int) Profile {
	t.Helper()
	p, err := Shipped.Apply(Ref{enyaq, version}, ByDefault)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// past is a report imported n hours after trendStart. Its capture time is unknown.
func past(t *testing.T, id string, n int, r Report) Sample {
	t.Helper()
	return Sample{ID: id, Label: id, Imported: trendStart.Add(time.Duration(n) * time.Hour), Profile: versioned(t, 2),
		Report: r}
}

func gateway(kWh, captured string) Report {
	return Report{End: Point{Maximum: kWh, Context: &Context{Captured: captured}}}
}

// drive has counters that no other drive shares, unless its number is the same.
func drive(n int, from, to float64) Report {
	kind, sign := kindDischarge, 1.0
	if to > from {
		kind, sign = kindRecharge, -1
	}
	energy := sign * (from - to) * 0.7
	r := Report{Kind: kind, Energy: fmt.Sprintf("%.2f", energy),
		Start: &Point{Display: fmt.Sprintf("%.1f", from), Charge: fmt.Sprint(n), Discharge: "-1000"},
		End:   Point{Display: fmt.Sprintf("%.1f", to), Charge: fmt.Sprint(n), Discharge: fmt.Sprint(-1000 - energy)}}
	if from-to >= 70 {
		r.Projected = "70.0"
	}
	return r
}

func members(s Series) string {
	out := make([]string, len(s.Points))
	for i, p := range s.Points {
		out[i] = p.ID
	}
	return strings.Join(out, " ")
}

func find(gs []Group, id string) Row {
	for _, g := range gs {
		for _, r := range g.Rows {
			if r.ID == id {
				return r
			}
		}
	}
	return Row{}
}

func seriesOf(g Group, f Figure) []string {
	var out []string
	for _, s := range g.Series {
		if s.Figure == f {
			out = append(out, members(s))
		}
	}
	return out
}

func wantSeries(t *testing.T, g Group, f Figure, want ...string) {
	t.Helper()
	if got := seriesOf(g, f); !slices.Equal(got, want) {
		t.Errorf("%s: series %q, want %q", g.Name, got, want)
	}
}

func wantReason(t *testing.T, gs []Group, id string, f Figure, want string) {
	t.Helper()
	if c := find(gs, id).Cells[f]; !strings.Contains(c.Reason, want) || want == "" && c.Reason != "" {
		t.Errorf("%s: reason %q, want %q", id, c.Reason, want)
	}
}

func TestTrendOrdersByCaptureTime(t *testing.T) {
	corrected := past(t, "corrected", 1, gateway("72.00", "2026-05-05 10:00:00"))
	corrected.Corrected = "2024-01-02"
	gs := Trend([]Sample{
		past(t, "late", 2, gateway("73.50", "2026-03-01 10:00:00")),
		past(t, "undated", 5, gateway("70.00", "")),
		past(t, "early", 3, gateway("74.00", "2025-03-01 10:00:00")),
		corrected,
	})
	if len(gs) != 1 {
		t.Fatal(len(gs))
	}
	wantSeries(t, gs[0], Gateway, "late early corrected undated")
	if _, ok := find(gs, "undated").Moment(); ok {
		t.Error("the import time was used as the capture time")
	}
	for id, want := range map[string]string{
		"late":      "2026-03-01 10:00:00, time zone unknown",
		"corrected": "2024-01-02, entered by the user. The export says 2026-05-05 10:00:00",
		"undated":   notKnown,
	} {
		if got := find(gs, id).When(); got != want {
			t.Errorf("%s: %q", id, got)
		}
	}
}

func TestTrendNeverMixesProfiles(t *testing.T) {
	older, legacy, unknown, other := past(t, "older", 1, gateway("71.00", "")), past(t, "legacy", 2, gateway("72.00", "")),
		past(t, "unknown", 9, gateway("73.50", "")), past(t, "other", 3, gateway("50.00", ""))
	older.Profile, legacy.Profile = versioned(t, 1), Profile{Provenance: Legacy}
	unknown.Profile = Profile{Mapping: enyaqLabelsAh, Provenance: Unidentified}
	other.Profile.Variant = Ref{"synthetic", 1}
	manual := past(t, "manual", 5, gateway("74.00", ""))
	manual.Profile.Provenance = ByHand
	gs := Trend([]Sample{older, legacy, unknown, other, past(t, "new", 4, gateway("75.00", "")), manual})
	got := make([]string, len(gs))
	for i, g := range gs {
		got[i] = strings.Join(append(seriesOf(g, Gateway), g.Note), "|")
	}
	want := []string{"manual new|", "other|" + noteVariant + noteFixed, "legacy|" + noteLegacy + noteFixed,
		"older|" + noteVersion + noteFixed, noteUnknown + noteFixed}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	wantReason(t, gs, "unknown", Gateway, "Unknown vehicle")
}

func TestTrendMatchesChargeWindows(t *testing.T) {
	gs := Trend([]Sample{
		past(t, "a", 1, drive(1, 100, 10)), past(t, "b", 2, drive(2, 98, 12)), past(t, "c", 3, drive(3, 97.9, 12)),
		past(t, "d", 4, drive(4, 80, 40)), past(t, "e", 5, drive(5, 40, 80)), past(t, "f", 6, drive(6, 81, 39)),
	})
	wantSeries(t, gs[0], Energy, "b a", "f d", "c", "e")
	wantSeries(t, gs[0], Projection, "c b a")
	wantReason(t, gs, "d", Projection, "70 percentage points")
	wantReason(t, gs, "e", Projection, "needs a discharge")
	wantReason(t, gs, "a", Gateway, "No gateway maximum")
	for _, s := range gs[0].Series {
		if members(s) == "b a" && s.Window != "Discharge 100–98 → 10–12%" {
			t.Error(s.Window)
		}
	}
	reverse := Trend([]Sample{past(t, "c", 1, drive(3, 97.9, 12)), past(t, "b", 2, drive(2, 98, 12)),
		past(t, "a", 3, drive(1, 100, 10))})
	wantSeries(t, reverse[0], Energy, "a b", "c")
}

func TestTrendNamesReasons(t *testing.T) {
	open := drive(1, 90, 10)
	open.Unresolved, open.Start.Display, open.Projected = true, "", ""
	entered := open
	entered.Manual = &Manual{Dashboard: Dashboard{90, 12}, Kind: kindDischarge, Projected: "71.8"}
	entered.End.Charge = "77"
	failed := open
	failed.Manual = &Manual{Reason: "inconsistent"}
	doubtful := drive(2, 90, 10)
	doubtful.Check = &CrossCheck{Status: Inconsistent}
	gs := Trend([]Sample{
		past(t, "single", 1, gateway("70.00", "")), past(t, "readings", 2, Report{}),
		past(t, "open", 3, open), past(t, "entered", 4, entered), past(t, "failed", 5, failed),
		past(t, "doubtful", 6, doubtful),
		past(t, "ambiguous", 7, Report{CSV: true, Selected: -1, Intervals: []Interval{{Status: Ambiguous}}}),
		past(t, "confirmed", 9, Report{CSV: true, Selected: -1, Intervals: []Interval{{Status: Ambiguous, Confirmed: true}}}),
		past(t, "conflict", 8, Report{CSV: true, Selected: -1, Intervals: []Interval{{Status: Unresolved}}}),
	})
	for id, want := range map[string]string{
		"single": "One snapshot", "readings": "Readings only", "open": unresolvedEnds, "entered": "",
		"failed": unresolvedEnds, "doubtful": "cross-check", "ambiguous": "Ambiguous interval",
		"conflict": unresolvedEnds, "confirmed": unresolvedEnds,
	} {
		wantReason(t, gs, id, Energy, want)
		wantReason(t, gs, id, Projection, want)
	}
	if c := find(gs, "entered").Cells[Energy]; c.Window != "90.0 → 12.0%, dashboard readings entered by the user" {
		t.Error(c.Window)
	}
	if c := find(gs, "entered").Cells[Projection]; c.Text != "71.8" {
		t.Error(c.Text)
	}
}

func TestTrendCountsARecordingOnce(t *testing.T) {
	again, other := past(t, "again", 2, drive(1, 100, 10)), past(t, "other version", 3, drive(1, 100, 10))
	other.Profile = versioned(t, 1)
	first, copied := past(t, "file", 4, gateway("70.00", "")), past(t, "file again", 5, gateway("70.00", ""))
	first.File, copied.File = "x", "x"
	gs := Trend([]Sample{past(t, "first", 1, drive(1, 100, 10)), again, other, first, copied,
		past(t, "equal value", 6, gateway("70.00", "")),
		past(t, "moment", 7, gateway("71.00", "2026-01-01 10:00:00")),
		past(t, "moment again", 8, gateway("71.00", "2026-01-01 10:00:00")),
	})
	wantSeries(t, gs[0], Energy, "again")
	wantSeries(t, gs[0], Projection, "again")
	wantSeries(t, gs[0], Gateway, "moment again equal value file again")
	wantReason(t, gs, "first", Energy, "Same recording as “again”")
	wantReason(t, gs, "file", Gateway, "Same recording as “file again”")
	wantSeries(t, gs[1], Energy, "other version")
	copies := []string{"“again” (import 2026-01-01)", "“first” (import 2026-01-01)"}
	if got := find(gs, "other version").Twins; !slices.Equal(got, copies) {
		t.Error("copies in another series stay visible", got)
	}
}

func TestTrendPrefersTheCopyWithADate(t *testing.T) {
	dated := past(t, "dated", 1, drive(1, 100, 10))
	dated.Corrected = "2025-12-24"
	gs := Trend([]Sample{dated, past(t, "newer", 2, drive(1, 100, 10))})
	wantSeries(t, gs[0], Energy, "dated")
	wantReason(t, gs, "newer", Energy, "Same recording as “dated”")
}

func TestTrendDetailsNameTheInterval(t *testing.T) {
	r := drive(1, 100, 10)
	r.Algorithm, r.Intervals = "segments/1", []Interval{{To: 60}}
	line := func(label string) string {
		for _, l := range find(Trend([]Sample{past(t, "a", 1, r)}), "a").Details() {
			if l.Label == label {
				return l.Text
			}
		}
		return ""
	}
	if got := line("Interval"); got != "1 of 1, 0:00:00 – 0:01:00" {
		t.Errorf("%q", got)
	}
	if got := line("Method"); !strings.Contains(got, "segments/1") || !strings.Contains(got, Algorithm) {
		t.Errorf("%q", got)
	}
	r.Intervals = append(r.Intervals, Interval{})
	if got := line("Interval"); !strings.Contains(got, "1 of 2") || !strings.Contains(got, "other intervals") {
		t.Errorf("%q", got)
	}
}

func TestTrendNamesMethods(t *testing.T) {
	a, b := drive(1, 100, 10), drive(2, 100, 10)
	a.Algorithm, b.Algorithm = "segments/3", "segments/4"
	gs := Trend([]Sample{past(t, "a", 1, a), past(t, "b", 2, b), past(t, "c", 3, drive(3, 100, 10))})
	want := "segments/3, segments/4, two snapshots"
	if got := gs[0].Series[0].Methods; got != want {
		t.Errorf("%q", got)
	}
}

func TestOnlyOlderRulesAreOutdated(t *testing.T) {
	for algorithm, outdated := range map[string]bool{Algorithm: false, Algorithm + unchecked: false, "segments/4": true,
		"segments/4" + unchecked: true} {
		r := drive(1, 100, 10)
		r.Algorithm = algorithm
		row := find(Trend([]Sample{past(t, "a", 1, r)}), "a")
		if got := slices.ContainsFunc(row.Details(), func(l Line) bool {
			return strings.Contains(l.Text, "Newer rules exist")
		}); got != outdated {
			t.Errorf("%s: %t", algorithm, got)
		}
	}
}

func TestTrendOfNothing(t *testing.T) {
	if gs := Trend(nil); len(gs) != 0 {
		t.Error(gs)
	}
}
