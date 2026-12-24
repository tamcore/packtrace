package battery

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// leg is one measured interval: both energy counters and the odometer at its ends.
type leg struct{ in, out, km [2]float64 }

func (l leg) point(end int) Point {
	return Point{Charge: fmt.Sprintf("%.2f", l.in[end]), Discharge: fmt.Sprintf("%.2f", -l.out[end]),
		Distance: fmt.Sprintf("%.0f", l.km[end]), Maximum: "73.50", Display: []string{"90.0", "40.0"}[end]}
}

// drain discharges from one sum of the counters to another. The charge counter stays at 40 kWh.
func drain(from, to float64) leg {
	return leg{[2]float64{40, 40}, [2]float64{from - 40, to - 40}, [2]float64{from * 5, to * 5}}
}

// logged is a recording that shows the leg with the number shown, or none for -1. Excluded gaps separate the legs.
func logged(shown int, legs ...leg) Report {
	r := Report{CSV: true, Selected: -1, End: legs[len(legs)-1].point(1)}
	for _, l := range legs {
		start := l.point(0)
		result := Report{Start: &start, End: l.point(1), Kind: kindDischarge,
			Energy: fmt.Sprintf("%.2f", l.out[1]-l.out[0]-l.in[1]+l.in[0])}
		r.Intervals = append(r.Intervals, Interval{Direction: kindGap, Status: Excluded},
			Interval{Status: Accepted, Result: &result})
	}
	if shown < 0 {
		return r
	}
	out, err := r.Select(2*shown + 1)
	if err != nil {
		panic(err)
	}
	return out
}

func at(r Report, captured string) Report {
	r.End.Context = &Context{Captured: captured}
	return r
}

func undriven(l leg) leg {
	l.km = [2]float64{}
	return l
}

func TestRecordingsMatchOnlyByMeasuredIntervals(t *testing.T) {
	noKm := func(r Report) Report {
		r.Start.Distance, r.End.Distance = "", ""
		return r
	}
	stopAndGo := func(shown int) Report { return logged(shown, drain(100, 110), drain(120, 172)) }
	reset := leg{[2]float64{0, 0}, [2]float64{60, 132}, [2]float64{90000, 90360}}
	for name, c := range map[string]struct {
		a, b Report
		want int
	}{
		"same export":              {logged(0, drain(100, 172)), logged(0, drain(100, 172)), 1},
		"3 % fewer samples":        {logged(0, drain(100, 172)), logged(0, drain(100, 170)), 1},
		"one without odometer":     {logged(0, drain(100, 172)), noKm(logged(0, drain(100, 172))), 1},
		"one shows no interval":    {stopAndGo(1), stopAndGo(-1), 1},
		"disjoint around a gap":    {logged(0, drain(100, 110), drain(190, 200)), logged(0, drain(115, 180)), 2},
		"fills most of the gap":    {logged(1, drain(100, 110), drain(190, 200)), logged(0, drain(105, 195)), 2},
		"short inside long":        {logged(0, drain(100, 172)), logged(0, drain(130, 140)), 2},
		"most of the longer one":   {logged(0, drain(100, 172)), logged(0, drain(100, 150)), 2},
		"next recording":           {logged(0, drain(100, 172)), logged(0, drain(172, 240)), 2},
		"equal sums after a reset": {logged(0, drain(100, 172)), logged(0, undriven(reset)), 2},
		"reset inside": {logged(0, drain(100, 172), leg{[2]float64{0, 0}, [2]float64{0, 30}, [2]float64{860, 1010}}),
			logged(0, drain(40, 70)), 2},
		"equal counters after a reset, other odometer": {logged(0, drain(100, 172)),
			logged(0, leg{[2]float64{40, 40}, [2]float64{60, 132}, [2]float64{90000, 90360}}), 2},
		"equal counters after a reset, other day": {at(noKm(logged(0, drain(100, 172))), "2024-01-01 10:00:00"),
			at(noKm(logged(0, drain(100, 172))), "2026-01-01 10:00:00"), 2},
		"parked without a change": {logged(-1, drain(100, 100)), logged(-1, drain(100, 100)), 2},
		"snapshots on two days": {at(Report{End: drain(100, 100).point(1)}, "2026-01-01 10:00:00"),
			at(Report{End: drain(100, 100).point(1)}, "2026-01-02 10:00:00"), 2},
		"snapshots without a time": {Report{End: drain(100, 100).point(1)}, Report{End: drain(100, 100).point(1)}, 2},
	} {
		for order, pair := range [][2]Report{{c.a, c.b}, {c.b, c.a}} {
			gs := Trend([]Sample{past(t, "a", 1, pair[0]), past(t, "b", 2, pair[1])})
			if got := len(gs[0].Series[0].Points); gs[0].Series[0].Figure != Gateway || got != c.want {
				t.Errorf("%s, order %d: %d gateway readings, want %d", name, order, got, c.want)
			}
		}
	}
}

// The example of the review: 100 to 110 and 190 to 200 around an excluded gap, and another recording from 115 to 180.
func TestDisjointRecordingsKeepTheirValues(t *testing.T) {
	const first, second = "split", "middle"
	split, middle := logged(0, drain(100, 110), drain(190, 200)), logged(0, drain(115, 180))
	middle.End.Maximum = "71.50"
	for _, ids := range [][]string{{first, second}, {second, first}} {
		reports := map[string]Report{first: split, second: middle}
		samples := make([]Sample, len(ids))
		for i, id := range ids {
			samples[i] = past(t, id, i, reports[id])
			samples[i].Corrected = fmt.Sprintf("2026-01-0%d", i+1)
		}
		gs := Trend(samples)
		for f, want := range map[Figure]map[string]float64{Gateway: {first: 73.5, second: 71.5},
			Energy: {first: 10, second: 65}} {
			for id, value := range want {
				row := find(gs, id)
				_, dated := row.Moment()
				_, driven := row.Mileage()
				if c := row.Cells[f]; c.Value != value || c.Reason != "" || !dated || !driven || len(row.Twins) != 0 {
					t.Errorf("%v %s: %+v, twins %v", ids, id, c, row.Twins)
				}
			}
		}
		if got := members(gs[0].Series[0]); got != ids[1]+" "+ids[0] {
			t.Error(got)
		}
	}
}

func TestSnapshotPairsNeedEqualCounters(t *testing.T) {
	pair := func(from, to float64) Report {
		start := drain(from, to).point(0)
		return Report{Kind: kindDischarge, Start: &start, End: drain(from, to).point(1), Energy: fmt.Sprintf("%.2f", to-from)}
	}
	for to, want := range map[float64]string{172: "ends", 171.5: "ends log"} {
		gs := Trend([]Sample{past(t, "log", 1, logged(0, drain(100, 172))), past(t, "ends", 2, pair(100, to))})
		if got := seriesOf(gs[0], Gateway); !slices.Equal(got, []string{want}) {
			t.Errorf("%g: %q", to, got)
		}
	}
}

// The user corrects a wrong clock on one copy. The copies stay one recording, and the corrected one represents it.
func TestEnteredDateDoesNotSplitARecording(t *testing.T) {
	const wrong, right = "2000-02-01 10:00:00", "2026-12-12"
	drive := func(captured string) Report {
		r := logged(0, drain(100, 172))
		if captured != "" {
			r = at(r, captured)
		}
		return r
	}
	scan := at(Report{End: drain(100, 100).point(1)}, wrong)
	for name, c := range map[string]struct {
		a, b           Report
		dayA, dayB     string
		want           int
		representative string
	}{
		"one of two equal exports":  {drive(wrong), drive(wrong), right, "", 1, "a"},
		"CSV beside a wrong clock":  {drive(""), drive(wrong), right, "", 1, "a"},
		"one snapshot":              {scan, scan, right, "", 1, "a"},
		"both with the same day":    {drive(wrong), drive("2001-05-05 10:00:00"), right, right, 1, "b"},
		"both with different days":  {drive(wrong), drive(wrong), right, "2025-01-01", 2, ""},
		"exports on different days": {drive(wrong), drive("2026-12-12 10:00:00"), "", "", 2, ""},
	} {
		for _, newestFirst := range []bool{false, true} {
			a, b := past(t, "a", 1, c.a), past(t, "b", 2, c.b)
			if newestFirst {
				a.Imported, b.Imported = b.Imported, a.Imported
			}
			a.Corrected, b.Corrected = c.dayA, c.dayB
			got := seriesOf(Trend([]Sample{a, b})[0], Gateway)[0]
			if n := len(strings.Fields(got)); n != c.want || c.dayB == "" && c.want == 1 && got != c.representative {
				t.Errorf("%s, a newest %t: %q counts", name, newestFirst, got)
			}
		}
	}
}
