package battery

import (
	"slices"
	"strings"
	"testing"
)

func bench(id, day string, health float64) TestRow {
	return TestRow{ID: id, Date: day, Provider: "Example", Method: "Bench",
		Window: "100 to 5%", Health: &health, Net: Pair{Current: new(70.0)}}
}

func TestIndependentTestsHaveTheirOwnSeries(t *testing.T) {
	other, silent := bench("other", "2026-03-01", 88), bench("silent", "2026-04-01", 87)
	other.Provider, silent.Window = "Another", ""
	capacity := bench("capacity", "2025-06-01", 0)
	capacity.Health, capacity.Odometer = nil, new(42000)
	rows, series := TestTrend([]TestRow{bench("old", "2024-01-01", 95), capacity, other, silent,
		bench("new", "2026-02-01", 90)})
	got := make([]string, len(series))
	for i, s := range series {
		got[i] = members(s) + "|" + s.Window + "|" + s.Unit()
		if s.Figure != Entered || s.Figure.Origin() != EnteredLabel {
			t.Error(s.Figure, s.Figure.Origin())
		}
	}
	want := []string{"other|State of health, Another, Bench, 100 to 5%|%",
		"other|Net capacity at the test, Another, Bench, 100 to 5%|kWh",
		"new old|State of health, Example, Bench, 100 to 5%|%",
		"new capacity old|Net capacity at the test, Example, Bench, 100 to 5%|kWh"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if len(rows) != 5 || rows[0].ID != "silent" {
		t.Fatalf("%+v", rows)
	}
	notes := map[string]string{"silent": "not entered", "other": "No other test", "new": "In a series"}
	for _, r := range rows {
		if !strings.Contains(r.Note, notes[r.ID]) {
			t.Errorf("%s: %q", r.ID, r.Note)
		}
	}
	p := series[3].Points[1]
	if km, ok := p.Mileage(); !ok || km != 42000 || p.Value != 70 {
		t.Errorf("%+v", p)
	}
	if _, ok := series[2].Points[0].Mileage(); ok {
		t.Error("a missing odometer became a number")
	}
}

func TestIndependentTestStatesMissingValues(t *testing.T) {
	rows, series := TestTrend([]TestRow{{ID: "a", Date: "2026-01-01", Provider: "Example"}})
	if len(series) != 0 {
		t.Error(series)
	}
	for _, l := range rows[0].Values() {
		if l.Label != "Test date" && l.Label != "Series" && l.Text != notStated {
			t.Errorf("%+v", l)
		}
	}
}

func TestTrendSaysThatATestHasNoMeasurement(t *testing.T) {
	unmeasured := bench("a", "2026-01-02", 0)
	unmeasured.Health, unmeasured.Net = nil, Pair{New: new(77.0)}
	rows, series := TestTrend([]TestRow{unmeasured, unmeasured})
	if len(series) != 0 || !strings.Contains(rows[0].Note, "No state of health or capacity") {
		t.Error(rows[0].Note, series)
	}
}
