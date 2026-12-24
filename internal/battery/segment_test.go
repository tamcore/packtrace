package battery

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

type want struct {
	direction, status string
}

func shape(r Report) []want {
	out := make([]want, len(r.Intervals))
	for i, iv := range r.Intervals {
		out[i] = want{iv.Direction, iv.Status}
	}
	return out
}

func TestSegmentFixtures(t *testing.T) {
	cases := map[string]struct {
		intervals []want
		kind      string
		reason    string
	}{
		"regen.csv": {[]want{{kindDischarge, Accepted}}, kindDischarge, "regenerative"},
		"midtrip.csv": {[]want{{kindDischarge, Accepted}, {kindRecharge, Accepted}, {kindDischarge, Accepted}},
			kindDischarge, ""},
		"reset.csv": {[]want{{kindDischarge, Accepted}, {kindReset, Excluded}, {kindDischarge, Accepted}},
			kindDischarge, "reset"},
		"plateau.csv": {[]want{{kindDischarge, Accepted}, {kindDischarge, Excluded}, {kindDischarge, Accepted}},
			kindDischarge, "no recorded motion"},
		"parking.csv": {[]want{{kindDischarge, Accepted}, {kindGap, Excluded}, {kindDischarge, Accepted}},
			kindDischarge, "paused"},
		"async.csv": {[]want{{kindDischarge, Accepted}, {kindReset, Excluded}, {kindDischarge, Accepted}},
			kindDischarge, "reset"},
		"duplicates.csv": {[]want{{kindDischarge, Ambiguous}}, "Recording", "duplicate"},
		"edges.csv": {[]want{{partial, Excluded}, {kindDischarge, Accepted}, {partial, Excluded}},
			kindDischarge, "incomplete"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			raw := sample(t, name)
			r, err := Analyze([]string{raw})
			if err != nil {
				t.Fatal(err)
			}
			if got := shape(r); fmt.Sprint(got) != fmt.Sprint(c.intervals) || r.Kind != c.kind {
				t.Fatalf("%s %v", r.Kind, got)
			}
			if r.Algorithm != Algorithm || !strings.Contains(strings.ToLower(fmt.Sprint(r.Intervals)), c.reason) {
				t.Fatalf("missing %q in %+v", c.reason, r.Intervals)
			}
			reconcile(t, raw, r.Intervals)
		})
	}
}

// reconcile proves that all disclosed intervals sum to the first-to-last raw change of each source counter.
// Of several samples sharing a timestamp, the first counts.
func reconcile(t *testing.T, raw string, ivs []Interval) {
	t.Helper()
	first, last, stamp := map[string]float64{}, map[string]float64{}, map[string]string{}
	for line := range strings.SplitSeq(strings.TrimSpace(raw), "\n") {
		f := strings.Split(line, ";")
		v, ok := decimal(f[2])
		if !ok || stamp[f[1]] == f[0] {
			continue
		}
		if _, seen := first[f[1]]; !seen {
			first[f[1]] = v
		}
		last[f[1]], stamp[f[1]] = v, f[0]
	}
	var drawn, returned, soc float64
	for i, iv := range ivs {
		drawn += iv.Drawn
		returned += iv.Returned
		soc += iv.SOCTo - iv.SOCFrom
		if i > 0 && ivs[i-1].To != iv.From {
			t.Errorf("interval %d does not start where %d ends", i, i-1)
		}
	}
	for _, c := range []struct{ got, want float64 }{
		{drawn, first[discharged] - last[discharged]},
		{returned, last[charged] - first[charged]},
		{soc, last[display] - first[display]},
	} {
		if math.Abs(c.got-c.want) > 1e-9 {
			t.Errorf("reconciled %v want %v", c.got, c.want)
		}
	}
}

// A counter reversal between two complete epochs, recovered before the next one, still splits the drive.
func TestAsyncReversalSplits(t *testing.T) {
	const reversedAt = 640.0
	r, err := Analyze([]string{sample(t, "async.csv")})
	if err != nil {
		t.Fatal(err)
	}
	for _, iv := range r.Intervals {
		if iv.Status != Excluded && iv.From <= reversedAt && reversedAt <= iv.To {
			t.Fatalf("%s interval %s crosses the reversal", iv.Status, iv.Span())
		}
	}
}

func TestMidTripSelection(t *testing.T) {
	r, err := Analyze([]string{sample(t, "midtrip.csv")})
	if err != nil {
		t.Fatal(err)
	}
	if r.Selected != 0 || r.Projected != "77.1" || r.Energy != "54.00" || len(r.Intervals) != 3 {
		t.Fatalf("%+v", r)
	}
	charge, err := r.Select(1)
	if err != nil || charge.Kind != kindRecharge || charge.Energy != "45.60" || charge.Selected != 1 ||
		len(charge.Intervals) != 3 || !strings.Contains(strings.Join(charge.Warnings(), " "), "Interval 2 of 3") {
		t.Fatalf("%v %+v", err, charge)
	}
	if iv := r.Intervals[2]; iv.Span() != "1:20:00 – 1:50:00" || iv.Net() < 15 || iv.Coverage <= 0 {
		t.Fatalf("%+v %s", iv, iv.Span())
	}
}

func TestSelectMissing(t *testing.T) {
	r, err := Analyze([]string{sample(t, "midtrip.csv")})
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{-1, 3} {
		if _, err := r.Select(i); err == nil {
			t.Error("selected missing interval")
		}
	}
}

func TestAmbiguousNeedsConfirmation(t *testing.T) {
	r, err := Analyze([]string{sample(t, "duplicates.csv")})
	if err != nil {
		t.Fatal(err)
	}
	if r.Selected != -1 || r.Start != nil || !strings.Contains(strings.Join(r.Warnings(), " "), "confirm") {
		t.Fatalf("%+v", r)
	}
	if _, err = r.Select(0); err == nil {
		t.Fatal("ambiguous interval selected without confirmation")
	}
	r.Intervals[0].Confirmed = true
	got, err := r.Select(0)
	if err != nil || got.Energy != "11.40" || !strings.Contains(strings.Join(got.Warnings(), " "), "Confirmed") {
		t.Fatalf("%v %+v", err, got)
	}
	clean := strings.Replace(sample(t, "duplicates.csv"), "600;[8C.BMS] State of charge Display;69;%\n", "", 1)
	if r, err = Analyze([]string{clean}); err != nil || r.Selected != 0 || r.Intervals[0].Status != Accepted {
		t.Fatalf("identical duplicates must be ignored: %v %+v", err, r)
	}
}

func TestExcludedNotSelectable(t *testing.T) {
	r, err := Analyze([]string{sample(t, "parking.csv")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Select(1); err == nil {
		t.Fatal("selected a gap")
	}
}

func TestBriefStationaryInput(t *testing.T) {
	src := "SECONDS;PID;VALUE;UNITS\n"
	for _, row := range [][]float64{{0, 80, 2000, -3000}, {300, 75, 2000, -3004}, {600, 76, 2001.5, -3004},
		{900, 70, 2001.5, -3009}} {
		src += fmt.Sprintf("%v;%s;%v;%%\n%v;%s;%v;kWh\n%v;%s;%v;kWh\n",
			row[0], display, row[1], row[0], charged, row[2], row[0], discharged, row[3])
	}
	r, err := Analyze([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	if got := shape(r); len(got) != 1 || got[0].status != Ambiguous ||
		!strings.Contains(fmt.Sprint(r.Intervals[0].Reasons), "odometer") {
		t.Fatalf("%+v", r.Intervals)
	}
}

func TestStaleEndpoint(t *testing.T) {
	r, err := Analyze([]string{strings.Replace(sparseDrive, "7200;", "7100;", 1)})
	if err != nil || r.Selected != -1 || !strings.Contains(fmt.Sprint(r.Intervals[0].Reasons), "apart") {
		t.Fatalf("%v %+v", err, r)
	}
}

// longRecording alternates one-hour drives and stationary charges, sampled at 1 Hz like Car Scanner.
func longRecording(hours int) string {
	var b strings.Builder
	b.WriteString("SECONDS;PID;VALUE;UNITS\n")
	soc, ch, dis, odo := 95.0, 2000.0, -3000.0, 1000.0
	for s := range hours * 3600 {
		if s/3600%2 == 1 {
			soc, ch = soc+0.006, ch+0.0045
		} else {
			soc, dis, odo = soc-0.007, dis-0.0055, odo+0.025
		}
		fmt.Fprintf(&b, "%d;%s;%.1f;%%\n%d;%s;%.3f;kWh\n%d;%s;%.3f;kWh\n%d;%s;%.0f;km\n",
			s, display, soc, s, charged, ch, s, discharged, dis, s, distance, odo)
	}
	return b.String()
}

func TestLongRecording(t *testing.T) {
	r, err := Analyze([]string{longRecording(4)})
	if err != nil {
		t.Fatal(err)
	}
	drive, charge := want{kindDischarge, Accepted}, want{kindRecharge, Accepted}
	want := []want{drive, charge, drive, charge}
	if got := shape(r); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%v", got)
	}
}

func BenchmarkAnalyzeLongRecording(b *testing.B) {
	src := longRecording(6)
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Analyze([]string{src}); err != nil {
			b.Fatal(err)
		}
	}
}

func TestNetEnergyHasNoNegativeZero(t *testing.T) {
	const zero = "0.00"
	for _, name := range []string{"conflict", "edges"} {
		for _, iv := range analyzeShape(t, sample(t, name+".csv")).Intervals {
			if text := iv.Shown(Profile{}).Text; text == "-0.00" {
				t.Errorf("%s: %s of %s", name, text, iv.Span())
			}
		}
	}
	for text, iv := range map[string]Interval{zero: {Drawn: math.Copysign(0, -1)}, "0.01": {Drawn: 0.01},
		"-24.00": {Drawn: math.Copysign(0, -1), Returned: 24}} {
		if got := iv.Shown(Profile{}).Text; got != text {
			t.Errorf("got %s, want %s", got, text)
		}
	}
	if got := (Interval{Drawn: 1.001, Returned: 1.002}).Shown(Profile{}).Text; got != zero {
		t.Error("a rounded value", got)
	}
}

func TestConfirmedIntervalIsNotAskedForAgain(t *testing.T) {
	const ask, stored = "Review and confirm one", "You confirmed an interval. Select it to see its figures."
	for name, c := range map[string]struct {
		first, second Interval
		want, lack    string
	}{
		"open":         {Interval{Status: Ambiguous}, Interval{Status: Excluded}, ask, stored},
		"the only one": {Interval{Status: Ambiguous, Confirmed: true}, Interval{Status: Excluded}, stored, ask},
		"one of two":   {Interval{Status: Ambiguous}, Interval{Status: Ambiguous, Confirmed: true}, stored, ask},
	} {
		text := strings.Join(Report{CSV: true, Selected: -1, Intervals: []Interval{c.first, c.second}}.Warnings(), " ")
		if !strings.Contains(text, c.want) || strings.Contains(text, c.lack) {
			t.Errorf("%s: %s", name, text)
		}
	}
}
