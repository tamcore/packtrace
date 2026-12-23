package battery

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// epochs writes one complete group per row: seconds, display, charge, discharge and an optional odometer.
func epochs(rows ...[]float64) string {
	var b strings.Builder
	b.WriteString("SECONDS;PID;VALUE;UNITS\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "%v;%s;%v;%%\n%v;%s;%v;kWh\n%v;%s;%v;kWh\n", r[0], display, r[1], r[0], charged, r[2],
			r[0], discharged, r[3])
		if len(r) > 4 {
			fmt.Fprintf(&b, "%v;%s;%v;km\n", r[0], distance, r[4])
		}
	}
	return b.String()
}

var sparseDrive = epochs([]float64{0, 100, 1100, -1010, 6000}, []float64{3600, 55, 1102, -1045, 6150},
	[]float64{7200, 10, 1105, -1079, 6300})

func analyzeShape(t *testing.T, src string) Report {
	t.Helper()
	r, err := Analyze([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTrailingFlagsKept(t *testing.T) {
	drive := epochs([]float64{0, 80, 2000, -3000, 1000}, []float64{30, 70, 2000, -3008, 1001},
		[]float64{60, 60, 2000, -3016, 1002})
	for name, tail := range map[string]string{
		"conflicting": fmt.Sprintf("90;%s;60;%%\n90;%s;61;%%\n", display, display),
		"range":       fmt.Sprintf("90;%s;9999;V\n", voltage),
	} {
		t.Run(name, func(t *testing.T) {
			r := analyzeShape(t, drive+tail)
			got := shape(r)
			last := r.Intervals[len(r.Intervals)-1]
			if fmt.Sprint(got) != fmt.Sprint([]want{{kindDischarge, Accepted}, {partial, Excluded}}) ||
				!strings.Contains(strings.ToLower(fmt.Sprint(last.Reasons)), name) {
				t.Fatalf("%v %+v", got, r.Intervals)
			}
			reconcile(t, drive+tail, r.Intervals)
		})
	}
}

func TestGapWithoutOdometer(t *testing.T) {
	r := analyzeShape(t, epochs([]float64{0, 80, 2000, -3000}, []float64{60, 75, 2000, -3004},
		[]float64{120, 70, 2000, -3008}, []float64{2000, 69, 2000, -3008.5}, []float64{2060, 64, 2000, -3012.5},
		[]float64{2120, 59, 2000, -3016.5}))
	want := []want{{kindDischarge, Accepted}, {kindGap, Excluded}, {kindDischarge, Accepted}}
	if got := shape(r); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%v", got)
	}
}

func TestSparseIntervalAmbiguous(t *testing.T) {
	r := analyzeShape(t, epochs([]float64{0, 80, 2000, -3000, 1000}, []float64{300, 70, 2000, -3008, 1010},
		[]float64{600, 60, 2000, -3016, 1020}))
	if got := shape(r); fmt.Sprint(got) != fmt.Sprint([]want{{kindDischarge, Ambiguous}}) ||
		!strings.Contains(fmt.Sprint(r.Intervals[0].Reasons), "Sparse") {
		t.Fatalf("%v %+v", got, r.Intervals)
	}
}

func TestElapsedSecondsBounded(t *testing.T) {
	src := epochs([]float64{0, 80, 2000, -3000, 1000}, []float64{1e300, 60, 2000, -3016, 1020})
	if _, err := Analyze([]string{src}); err == nil {
		t.Fatal("accepted an elapsed time beyond the limit")
	}
}

func TestStartsParked(t *testing.T) {
	var rows [][]float64
	for s := 0.0; s <= 2700; s += 30 {
		if s <= 900 {
			rows = append(rows, []float64{s, 80, 2000, -3000 - s/3000, 1000})
		} else {
			k := (s - 900) / 1800
			rows = append(rows, []float64{s, 80 - 20*k, 2000, -3000.3 - 15*k, 1000 + 30*k})
		}
	}
	r := analyzeShape(t, epochs(rows...))
	if len(r.Intervals) != 2 || r.Intervals[0].From != 0 || r.Intervals[0].To != 900 ||
		!strings.Contains(fmt.Sprint(r.Intervals[0].Reasons), "No recorded motion") {
		t.Fatalf("%+v", r.Intervals)
	}
}

func TestOdometerReversalFlagged(t *testing.T) {
	r := analyzeShape(t, epochs([]float64{0, 80, 2000, -3000, 1000}, []float64{30, 75, 2000, -3004, 1001},
		[]float64{60, 70, 2000, -3008, 1000.5}, []float64{90, 65, 2000, -3012, 1002},
		[]float64{120, 60, 2000, -3016, 1003}))
	if got := shape(r); fmt.Sprint(got) != fmt.Sprint([]want{{kindDischarge, Ambiguous}}) ||
		!strings.Contains(fmt.Sprint(r.Intervals[0].Reasons), "backwards") {
		t.Fatalf("%v %+v", got, r.Intervals)
	}
}

type group struct {
	at   float64
	rows [][]string
}

func groups(src string) []group {
	var out []group
	for _, line := range strings.Split(strings.TrimSpace(src), "\n")[1:] {
		f := strings.Split(line, ";")
		at, _ := decimal(f[0])
		if n := len(out); n == 0 || out[n-1].at != at {
			out = append(out, group{at: at})
		}
		out[len(out)-1].rows = append(out[len(out)-1].rows, f)
	}
	return out
}

func (g group) value(pid string) (float64, bool) {
	for _, f := range g.rows {
		if f[1] == pid {
			return decimal(f[2])
		}
	}
	return 0, false
}

// bridgeable is false across counter resets and parked gaps, which must stay single steps.
func bridgeable(a, b group) bool {
	ca, _ := a.value(charged)
	cb, _ := b.value(charged)
	da, _ := a.value(discharged)
	db, _ := b.value(discharged)
	oa, x := a.value(distance)
	ob, y := b.value(distance)
	return cb >= ca && db <= da && (b.at-a.at <= gapLimit || !x || !y || oa != ob)
}

// densify adds linearly interpolated groups every 60 s, as a 1 Hz logger would record more often.
func densify(src string) string {
	gs := groups(src)
	var b strings.Builder
	b.WriteString("SECONDS;PID;VALUE;UNITS\n")
	for i, g := range gs {
		for _, f := range g.rows {
			b.WriteString(strings.Join(f, ";") + "\n")
		}
		if i+1 == len(gs) || !bridgeable(g, gs[i+1]) {
			continue
		}
		next := gs[i+1]
		for at := g.at + freshLimit; at < next.at; at += freshLimit {
			k, seen := (at-g.at)/(next.at-g.at), map[string]bool{}
			for _, f := range g.rows {
				a, _ := g.value(f[1])
				z, ok := next.value(f[1])
				if ok && !seen[f[1]] {
					seen[f[1]] = true
					fmt.Fprintf(&b, "%v;%s;%v;%s\n", at, f[1], math.Round((a+k*(z-a))*1e4)/1e4, f[3])
				}
			}
		}
	}
	return b.String()
}
