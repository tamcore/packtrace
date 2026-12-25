package battery

import (
	"strings"
	"testing"
	"time"
)

const (
	testProvider  = "Example Battery Test"
	testDay       = "2026-12-20"
	fieldDate     = "date"
	fieldMethod   = "method"
	fieldProvider = "provider"
	christmasEve  = "2026-12-24"
	noEstimate    = "no capacity estimate"
)

func fullTest() IndependentTest {
	return IndependentTest{Date: testDay, Provider: testProvider, Method: "Bench discharge", Window: "100 to 5%",
		Odometer: new(12000), Health: new(90.0), Gross: Pair{new(73.8), new(82.0)}, Net: Pair{new(69.3), new(77.0)},
		Usable: Pair{new(66.6), new(74.0)}}
}

func projected() Report {
	return Report{Kind: "Drive", Start: &Point{}, Projected: "71.1",
		End: Point{Distance: "12500.4", Context: &Context{Captured: "2026-12-23 23:30:00"}}}
}

func TestIndependentTestCheck(t *testing.T) {
	if err := fullTest().Check(); err != nil {
		t.Fatal(err)
	}
	if err := (IndependentTest{Date: testDay, Provider: testProvider}).Check(); err != nil {
		t.Fatal("minimal entry rejected", err)
	}
	for name, c := range map[string]struct {
		change func(*IndependentTest)
		want   string
	}{
		"no date":          {func(e *IndependentTest) { e.Date = "" }, fieldDate},
		"impossible date":  {func(e *IndependentTest) { e.Date = "2026-02-30" }, fieldDate},
		"early date":       {func(e *IndependentTest) { e.Date = "1999-12-31" }, fieldDate},
		"no provider":      {func(e *IndependentTest) { e.Provider = "" }, fieldProvider},
		"untrimmed":        {func(e *IndependentTest) { e.Provider = " x" }, fieldProvider},
		"long provider":    {func(e *IndependentTest) { e.Provider = strings.Repeat("ä", 81) }, fieldProvider},
		"line break":       {func(e *IndependentTest) { e.Provider = "a\nb" }, fieldProvider},
		"direction marker": {func(e *IndependentTest) { e.Method = "a\u202eb" }, fieldMethod},
		"invalid text":     {func(e *IndependentTest) { e.Method = "a\xffb" }, fieldMethod},
		"long method":      {func(e *IndependentTest) { e.Method = strings.Repeat("m", 161) }, fieldMethod},
		"long window":      {func(e *IndependentTest) { e.Window = strings.Repeat("w", 81) }, "window"},
		"odometer below 0": {func(e *IndependentTest) { e.Odometer = new(-1) }, "odometer"},
		"huge odometer":    {func(e *IndependentTest) { e.Odometer = new(2_000_001) }, "odometer"},
		"zero health":      {func(e *IndependentTest) { e.Health = new(0.0) }, "health"},
		"high health":      {func(e *IndependentTest) { e.Health = new(120.1) }, "health"},
		"zero capacity":    {func(e *IndependentTest) { e.Gross.Current = new(0.0) }, "gross capacity"},
		"huge capacity":    {func(e *IndependentTest) { e.Usable.New = new(1000.1) }, "usable capacity"},
	} {
		e := fullTest()
		c.change(&e)
		if err := e.Check(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	e := fullTest()
	e.Provider = strings.Repeat("ä", 80)
	if err := e.Check(); err != nil {
		t.Error("the limit counts characters", err)
	}
}

func TestLatestTestDateAllowsEveryTimeZone(t *testing.T) {
	for now, want := range map[string]string{"2026-12-23T09:59:00Z": "2026-12-23", "2026-12-23T10:00:00Z": christmasEve,
		"2026-12-23T23:30:00-05:00": christmasEve} {
		at, err := time.Parse(time.RFC3339, now)
		if err != nil {
			t.Fatal(err)
		}
		if got := LatestTestDate(at); got != want {
			t.Errorf("%s: %s", now, got)
		}
	}
}

func TestContradictionsAreNamedAndNeverCorrected(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*IndependentTest)
		want   []string
	}{
		"consistent": {func(*IndependentTest) {}, nil},
		"minimal":    {func(e *IndependentTest) { *e = IndependentTest{Date: e.Date, Provider: e.Provider} }, nil},
		"rounded":    {func(e *IndependentTest) { e.Health = new(89.5) }, nil},
		"percentage": {func(e *IndependentTest) { e.Health = new(97.0) },
			[]string{"net capacities 69.3 kWh and 77 kWh", "gross capacities", "usable capacities"}},
		"no new value": {func(e *IndependentTest) {
			e.Health, e.Gross, e.Net.New, e.Usable = new(50.0), Pair{}, nil, Pair{}
		}, nil},
		"gross below net": {func(e *IndependentTest) { e.Health, e.Gross.Current = nil, new(60.0) },
			[]string{"At the test, gross 60 kWh is below net 69.3 kWh", "At the test, gross 60 kWh is below usable"}},
		"net below usable when new": {func(e *IndependentTest) { e.Health, e.Net.New = nil, new(70.0) },
			[]string{"When new, net 70 kWh is below usable 74 kWh"}},
	} {
		e := fullTest()
		c.change(&e)
		before := e
		got := strings.Join(e.Notices(), "\n")
		if len(e.Notices()) != len(c.want) || e != before {
			t.Errorf("%s: %q", name, got)
		}
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q lacks %q", name, got, w)
			}
		}
	}
}

func matching() IndependentTest {
	e := fullTest()
	e.Method, e.Window = counterProjection, displayedWindow
	return e
}

func TestCompareNeedsTheSameQuantity(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*IndependentTest, *Report)
		want   string
		ok     bool
	}{
		"same": {func(*IndependentTest, *Report) {}, "The Packtrace figure is 4.5 kWh higher.", true},
		"equal": {func(e *IndependentTest, _ *Report) { e.Usable.Current = new(71.1) },
			"Both figures are equal.", true},
		"slightly lower": {func(e *IndependentTest, _ *Report) { e.Usable.Current = new(71.104) },
			"The Packtrace figure is 0.004 kWh lower.", true},
		"slightly higher": {func(e *IndependentTest, _ *Report) { e.Usable.Current = new(71.099) },
			"The Packtrace figure is 0.001 kWh higher.", true},
		"other method": {func(e *IndependentTest, _ *Report) { e.Method = "bench" },
			"not determined with the same method", false},
		"no method":    {func(e *IndependentTest, _ *Report) { e.Method = "" }, "does not state the method", false},
		"no window":    {func(e *IndependentTest, _ *Report) { e.Window = "" }, "does not state the charge window", false},
		"other window": {func(e *IndependentTest, _ *Report) { e.Window = "95 to 5%" }, "same charge window", false},
		"other kind": {func(e *IndependentTest, _ *Report) { e.Usable = Pair{New: new(74.0)} },
			"no usable capacity at the test", false},
		"gateway maximum": {func(_ *IndependentTest, r *Report) { r.Start, r.End.Maximum = nil, "70.00" },
			"covers is undocumented", false},
		"no estimate": {func(_ *IndependentTest, r *Report) { r.Projected = "" }, noEstimate, false},
	} {
		e, r := matching(), projected()
		c.change(&e, &r)
		got, ok := e.Compare(Sample{Report: r})
		if ok != c.ok || !strings.Contains(got, c.want) || strings.Contains(got, "new-pack value") {
			t.Errorf("%s: %v %q", name, ok, got)
		}
	}
}

func TestCompareNamesTimeDistanceAndUncertainty(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*IndependentTest, *Report)
		want   []string
	}{
		"later": {func(*IndependentTest, *Report) {}, []string{"3 days after the test", "500.4 km more",
			"No uncertainty is known for either figure"}},
		"earlier": {func(e *IndependentTest, _ *Report) { e.Date, e.Odometer = christmasEve, new(13000) },
			[]string{"1 day before the test", "499.6 km less"}},
		"same": {func(e *IndependentTest, r *Report) {
			e.Date, e.Odometer, r.End.Distance = "2026-12-23", new(12500), "12500.0"
		}, []string{"on the day of the test", "the same odometer reading"}},
		"slightly farther": {func(e *IndependentTest, _ *Report) { e.Odometer = new(12500) },
			[]string{"showed 0.4 km more"}},
		"slightly nearer": {func(e *IndependentTest, _ *Report) { e.Odometer = new(12501) },
			[]string{"showed 0.6 km less"}},
		"no context": {func(_ *IndependentTest, r *Report) { r.End = Point{} },
			[]string{"difference in time is unknown", "difference in distance is unknown"}},
		"no odometer": {func(e *IndependentTest, _ *Report) { e.Odometer = nil }, []string{"distance is unknown"}},
	} {
		e, r := matching(), projected()
		c.change(&e, &r)
		got, ok := e.Compare(Sample{Report: r})
		for _, w := range c.want {
			if !ok || !strings.Contains(got, w) {
				t.Errorf("%s: %q lacks %q", name, got, w)
			}
		}
	}
}

func TestMissingValuesAreNotZero(t *testing.T) {
	e := IndependentTest{Date: testDay, Provider: testProvider}
	for _, l := range e.Details() {
		if l.Label != "Test date" && l.Label != "Provider" && l.Text != notStated {
			t.Errorf("%+v", l)
		}
	}
	if len(e.Capacities()) != 0 {
		t.Error("capacities without a value", e.Capacities())
	}
	e.Net.New, e.Odometer = new(77.0), new(0)
	want := CapacityRow{"Net", notStated, "77 kWh"}
	if got := e.Capacities(); len(got) != 1 || got[0] != want {
		t.Error(got)
	}
	if lineOf(e.Details(), "Odometer") != "0 km" {
		t.Error("an entered zero must stay")
	}
}

func TestCompareUsesTheEntriesOfTheUser(t *testing.T) {
	const byUser = "The user entered the capture date"
	disputed := projected()
	disputed.Projected, disputed.Unresolved = "", true
	entered := disputed
	entered.Manual = &Manual{Dashboard: Dashboard{100, 12}, Kind: kindDischarge, Projected: "72.4"}
	rejected := disputed
	rejected.Manual = &Manual{Reason: "too high"}
	undated, contradictory, confirmed := projected(), projected(), projected()
	undated.End.Context = nil
	contradictory.Check = &CrossCheck{Status: Inconsistent}
	confirmed.Intervals = []Interval{{Status: Ambiguous, Confirmed: true}}
	for name, c := range map[string]struct {
		s          Sample
		ok         bool
		want, lack string
	}{
		"export only": {Sample{Report: projected()}, true, "3 days after the test", byUser},
		"wrong clock": {Sample{Report: projected(), Corrected: "2026-12-22"}, true,
			"2 days after the test. " + byUser, "3 days"},
		"no time in the CSV": {Sample{Report: undated, Corrected: "2026-12-19"}, true,
			"1 day before the test. " + byUser, "unknown, so"},
		"dashboard readings": {Sample{Report: entered}, true, "Packtrace: 72.4 kWh usable capacity", "71.1"},
		"rejected readings":  {Sample{Report: rejected}, false, noEstimate, unitKWh},
		"no readings":        {Sample{Report: disputed}, false, noEstimate, unitKWh},
		"cross-check": {Sample{Report: contradictory}, false,
			"integrated cross-check of the report is inconsistent", unitKWh},
		"confirmed interval": {Sample{Report: confirmed}, true, "The user confirmed the interval", "inconsistent"},
	} {
		got, ok := matching().Compare(c.s)
		if ok != c.ok || !strings.Contains(got, c.want) || strings.Contains(got, c.lack) {
			t.Errorf("%s: %v %q", name, ok, got)
		}
	}
	if got, _ := matching().Compare(Sample{Report: entered}); !strings.Contains(got, "dashboard readings of the user") {
		t.Error(got)
	}
}
