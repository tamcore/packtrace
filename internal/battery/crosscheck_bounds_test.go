package battery

import (
	"fmt"
	"strings"
	"testing"
)

// staggered is a trace with exact counters, voltage and current. The displayed charge completes a set some seconds
// after both energy counters. Voltage and current start later if from is above 0.
type staggered struct {
	seconds, every, delay, from int
	soc, kmh                    float64
	kw                          func(second int) float64
	gain                        float64 // of the counters, 1 if they are correct
	second                      int     // seconds from the charge counter to the discharge counter
	late                        int     // the delays apply from this second on
}

func (m staggered) source() string {
	var b strings.Builder
	b.WriteString(longHeader)
	in, out := 0.0, 0.0
	for s := 0; s <= m.seconds; s++ {
		delay, second := m.delay, m.second
		if s < m.late {
			delay, second = 0, 0
		}
		if s%m.every == 0 {
			fmt.Fprintf(&b, "%d;%s;%.4f;kWh\n", s, charged, 500+in*m.gain)
		}
		if s%m.every == second {
			fmt.Fprintf(&b, "%d;%s;%.4f;kWh\n", s, discharged, -1000-out*m.gain)
		}
		if s%m.every == delay {
			fmt.Fprintf(&b, "%d;%s;%.1f;%%\n%d;%s;%.0f;km\n", s, display, m.soc+(in-out)/packKWh*100, s, distance,
				10000+float64(s)*m.kmh/3600)
		}
		if s%5 == 0 && s >= m.from {
			fmt.Fprintf(&b, "%d;%s;400.0;V\n%d;%s;%.1f;A\n", s, voltage, s, current, m.kw(s)*2.5)
		}
		in, out = in+max(-m.kw(s), 0)/3600, out+max(m.kw(s), 0)/3600
	}
	return b.String()
}

// during has the power kw from one second to another and 0 outside.
func during(from, to int, kw float64) func(int) float64 {
	return func(s int) float64 {
		if s < from || s >= to {
			return 0
		}
		return kw
	}
}

// The counter at the end of an interval can be older than its end. The integral then has energy that the counter does
// not have yet.
func TestAgeOfTheCountersIsNoContradiction(t *testing.T) {
	for name, m := range map[string]staggered{
		"DC charge with 150 kW": {seconds: 800, soc: 30, kw: during(500, 801, -150)},
		"charge with 11 kW":     {seconds: 1075, soc: 30, kw: during(300, 1076, -11)},
		"drive with 80 kW":      {seconds: 700, soc: 80, kmh: 120, kw: during(300, 701, 80)},
	} {
		m.every, m.gain = 25, 1
		for _, delays := range [][3]int{{0, 0, 0}, {10, 0, 0}, {23, 0, 0}, {23, 20, 0}, {23, 0, m.seconds - 100}} {
			m.delay, m.second, m.late = delays[0], delays[1], delays[2]
			r, err := Analyze([]string{m.source()})
			if err != nil || r.Check == nil {
				t.Fatal(name, delays, err)
			}
			if c := r.Check; c.Status != Consistent {
				t.Errorf("%s, %v s: %s %v, output %.3f of %.3f, input %.3f of %.3f", name, delays, c.Status, c.Reasons,
					c.Output.Integrated, c.Output.Counter, c.Input.Integrated, c.Input.Counter)
			}
		}
	}
}

// The allowance must not hide a real error of the counters.
func TestAgeOfTheCountersHidesNoRealError(t *testing.T) {
	m := staggered{seconds: 3600, every: 25, delay: 23, soc: 20, kw: during(300, 3301, -50), gain: 0.9}
	r, err := Analyze([]string{m.source()})
	if err != nil || r.Check == nil || r.Check.Status != Inconsistent {
		t.Fatalf("%v %+v", err, r.Check)
	}
}

// climb uses 30 kW for 20 min and then gets a little energy back on the way down.
func climb(second int) float64 {
	if second < 1200 {
		return 30
	}
	return -4.3
}

func TestPartOfADriveSaysNothingAboutTheSign(t *testing.T) {
	for name, c := range map[string]struct {
		from   int
		status string
		reason string
	}{
		"all samples":              {0, Consistent, ""},
		"samples of the way down":  {1200, Withheld, "cover only 60% of the interval"},
		"samples of the last part": {2880, Withheld, "cover only 4% of the interval"},
	} {
		m := staggered{seconds: 3000, every: 10, from: c.from, soc: 80, kmh: 60, kw: climb, gain: 1}
		r, err := Shipped.Analyze([]string{m.source()}, known(t))
		if err != nil || r.Check == nil {
			t.Fatal(name, err)
		}
		if got := fmt.Sprint(r.Check.Reasons); r.Check.Status != c.status || !strings.Contains(got, c.reason) ||
			strings.Contains(got, "sign") {
			t.Errorf("%s: %s %s", name, r.Check.Status, got)
		}
		if got := lookup(r.Conditions(false), "Pack current"); !strings.Contains(got, "charging") {
			t.Errorf("%s: pack current %q", name, got)
		}
	}
}

// A channel with the other sign is still recognized, also with a part of the samples.
func TestOppositeSignIsStillRecognized(t *testing.T) {
	for _, from := range []int{0, 600, 900} {
		src := staggered{seconds: 3000, every: 10, from: from, soc: 80, kmh: 60, kw: climb, gain: 1}.source()
		flipped := edited(src, func(_ int, label, line string) string {
			if label != current {
				return line
			}
			f := strings.Split(line, ";")
			if v, found := strings.CutPrefix(f[2], "-"); found {
				f[2] = v
			} else {
				f[2] = "-" + f[2]
			}
			return strings.Join(f, ";")
		})
		r, err := Shipped.Analyze([]string{flipped}, known(t))
		if err != nil || r.Check == nil || r.Check.Status != Withheld ||
			!strings.Contains(fmt.Sprint(r.Check.Reasons), "The current sign is opposite") {
			t.Fatalf("from %d s: %v %+v", from, err, r.Check)
		}
		if got := lookup(r.Conditions(false), "Pack current"); !strings.Contains(got, "direction unknown") {
			t.Errorf("from %d s: pack current %q", from, got)
		}
	}
}

// Nearly equal output and input can have another net direction within the bounds of both.
func TestTinyNetFlowSaysNothingAboutTheSign(t *testing.T) {
	for _, span := range []float64{3600, 4000} {
		c := tally{out: flow{energy: 5.01}, in: flow{energy: 5.03}, time: 3600}.check(span, 5.03, 5.01, 0,
			steps{0.01, 0.01}, powerSource)
		if c.Status != Consistent || c.opposed() {
			t.Errorf("%+v", c)
		}
	}
}
