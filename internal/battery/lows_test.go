package battery

import (
	"slices"
	"strings"
	"testing"
)

// parked is a snapshot with the given cell-group voltages. A zero has no reading.
func parked(charge string, amps, degrees float64, cells ...float64) Report {
	p := Point{Display: charge, Cells: Grid{Values: cells, Present: make([]bool, len(cells))},
		Temps:   Grid{Values: []float64{degrees}, Present: []bool{true}, Count: 1},
		Context: &Context{Current: &Current{Value: amps}}}
	for i, v := range cells {
		if v > 0 {
			p.Cells.Present[i] = true
			p.Cells.Count++
		}
	}
	return Report{End: p}
}

func TestLowestGroupsNeedComparableConditions(t *testing.T) {
	gs := Trend([]Sample{
		past(t, "a", 1, parked("50.0", 1, 20, 3.70, 3.69, 3.70)),
		past(t, "b", 2, parked("60.0", 11, 25, 3.70, 3.69, 3.69)),
		past(t, "c", 3, parked("55.0", 5, 22, 0, 3.69, 3.70)),
		past(t, "level", 4, parked("55.0", 5, 22, 3.70, 3.70, 3.70)),
		past(t, "charge", 5, parked("39.9", 1, 20, 3.60, 3.69, 3.70)),
		past(t, "load", 6, parked("50.0", 80, 20, 3.60, 3.69, 3.70)),
		past(t, "cold", 7, parked("50.0", 1, 5, 3.60, 3.69, 3.70)),
	})
	sets := gs[0].Lows
	if len(sets) != 1 || sets[0].Count != 4 || sets[0].Name != "A" {
		t.Fatalf("%+v", sets)
	}
	if want := "charge 50 to 60%, current 1 to 11 A, average temperature 20 to 25 °C"; sets[0].Conditions != want {
		t.Error(sets[0].Conditions)
	}
	if want := []LowGroup{{ID: 2, Lowest: 3, Shared: 1, Read: 4}}; !slices.Equal(sets[0].Groups, want) {
		t.Errorf("%+v", sets[0].Groups)
	}
	if want := []string{"Group 2: lowest in 3 of 4 reports, 1 of them shared with other groups."}; !slices.Equal(
		sets[0].Statements(), want) {
		t.Errorf("%q", sets[0].Statements())
	}
	for id, want := range map[string]string{
		"a":     "Set A: Group 2 at 3.690 V, 7 mV below the average",
		"b":     "Set A: Groups 2 and 3 at 3.690 V, 3 mV below the average",
		"c":     "No reading for 1 group of 3: 1",
		"level": "Set A: All 3 groups are equal",
		"cold":  "No other report has similar conditions",
	} {
		if c := find(gs, id).Cells[Lowest]; !strings.Contains(c.Text+c.Reason, want) {
			t.Errorf("%s: %+v", id, c)
		}
	}
}

func TestLowestGroupsCountMissingReadings(t *testing.T) {
	gs := Trend([]Sample{
		past(t, "a", 1, parked("50.0", 1, 20, 3.69, 3.70, 3.71)),
		past(t, "b", 2, parked("50.0", 1, 20, 3.69, 3.70, 3.71)),
		past(t, "c", 3, parked("50.0", 1, 20, 0, 3.70, 3.71)),
	})
	want := []LowGroup{{ID: 1, Lowest: 2, Read: 2, Missing: 1}}
	if got := gs[0].Lows[0].Groups; !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
	text := gs[0].Lows[0].Statements()
	if want := "Group 1: lowest in 2 of 2 reports. 1 report has no reading for this group."; text[0] != want {
		t.Errorf("%q", text)
	}
}

func TestLowestGroupsAreBounded(t *testing.T) {
	if got := (LowSet{}).Statements(); !slices.Equal(got, []string{"No group was the lowest more than once."}) {
		t.Errorf("%q", got)
	}
	got := LowSet{Groups: make([]LowGroup, maxLows+3)}.Statements()
	if len(got) != maxLows+1 || got[maxLows] != "3 more groups were the lowest more than once." {
		t.Errorf("%q", got)
	}
}

func TestLowestGroupsNameWhatIsMissing(t *testing.T) {
	noCurrent, noCharge, noTemps, noCells := parked("50.0", 1, 20, 3.7, 3.6), parked("", 1, 20, 3.7, 3.6),
		parked("50.0", 1, 20, 3.7, 3.6), parked("50.0", 1, 20)
	noCurrent.End.Context, noTemps.End.Temps = nil, Grid{}
	recorded := parked("50.0", 1, 20, 3.7, 3.6)
	recorded.CSV = true
	gs := Trend([]Sample{past(t, "current", 1, noCurrent), past(t, "uncharged", 2, noCharge),
		past(t, "temperature", 3, noTemps), past(t, "cells", 4, noCells), past(t, "polled", 5, recorded)})
	for id, want := range map[string]string{"current": "No pack current", "uncharged": "No usable displayed charge",
		"temperature": "No temperature", "cells": "No cell-group voltages", "polled": "different times"} {
		wantReason(t, gs, id, Lowest, want)
	}
	if len(gs[0].Lows) != 0 {
		t.Error("compared incomplete readings")
	}
}
