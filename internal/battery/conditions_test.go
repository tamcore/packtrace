package battery

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

const (
	vehicle       = " | reported by the vehicle"
	bmsLabel      = "BMS charge"
	currentLabel  = "Pack current"
	tempLabel     = "Temperature range"
	highLabel     = "Highest cell voltage"
	odometerLabel = "Odometer"
	constantFile  = "constant.csv"
)

func lookup(c Conditions, label string) string {
	i := slices.IndexFunc(c.Rows, func(r Condition) bool { return r.Label == label })
	if i < 0 {
		return ""
	}
	return c.Rows[i].Text + " | " + c.Rows[i].Origin
}

func wantRows(t *testing.T, c Conditions, want map[string]string) {
	t.Helper()
	for label, text := range want {
		if got := lookup(c, label); got != text {
			t.Errorf("%s: got %q, want %q", label, got, text)
		}
	}
	for _, r := range c.Rows {
		if _, ok := want[r.Label]; !ok {
			t.Errorf("unexpected %+v", r)
		}
	}
}

func TestConditionsOfSnapshot(t *testing.T) {
	r := analyzed(t, defaults(t), "All sensors 03.02.2000 10:20:30\n"+
		display+": 7 %\n"+soc+": 11 %\n"+normal+": 65 %\n"+current+": -25.5 A\n"+current2+": -3 A\n"+
		distance+": 20000 km\n"+high+": 3.804 V\n"+low+": 3.7 V\n"+
		cellPrefix+"001: 3.8 V\n"+cellPrefix+"002: 3.7 V\n"+tempPrefix+"1: -2.5 ℃\n"+tempPrefix+"3: 4 ℃")
	want := map[string]string{
		"Capture time":           "2000-02-03 10:20:30 | time in the export, time zone unknown",
		aliasDisplay:             "7.0%" + vehicle,
		bmsLabel:                 "11.0%" + vehicle,
		"Normalized charge":      "65.0%" + vehicle,
		tempLabel:                "−2.50 to 4.00 °C across 2 sensors | calculated by Packtrace",
		currentLabel:             "−25.5 A in the export, direction unknown" + vehicle,
		"Second current channel": "−3 A in the export, direction unknown" + vehicle,
		highLabel:                "3.804 V, 4 mV above the 3.800 V calculated from the groups" + vehicle,
		"Lowest cell voltage":    "3.700 V, equal to the value calculated from the groups" + vehicle,
		odometerLabel:            "20000 km" + vehicle,
	}
	wantRows(t, r.Conditions(false), want)
	if n := r.Conditions(false).Notes; len(n) != 0 {
		t.Error(n)
	}
	delete(want, "Capture time")
	delete(want, odometerLabel)
	wantRows(t, r.Conditions(true), want)
}

// Exports contain values with floating-point noise. No row may print more decimals than it can support.
func TestConditionsRoundNoise(t *testing.T) {
	r := analyzed(t, defaults(t), display+": 41.23456789012345 %\n"+soc+": 40.10000000000001 %\n"+
		normal+": 39.99999999999999 %\n"+current+": -12.340000000000002 A\n"+current2+": 7.499999999999999 A\n"+
		distance+": 1234.0000000000002 km\n"+high+": 3.8120000000000003 V\n"+low+": 3.7009999999999996 V\n"+
		cellPrefix+"001: 3.8100000000000001 V\n"+cellPrefix+"002: 3.7010000000000001 V\n"+
		tempPrefix+"1: 20.299999999999997 ℃\n"+tempPrefix+"2: 21.700000000000003 ℃")
	wantRows(t, r.Conditions(false), map[string]string{
		aliasDisplay:             "41.2%" + vehicle,
		bmsLabel:                 "40.1%" + vehicle,
		"Normalized charge":      "40.0%" + vehicle,
		tempLabel:                "20.30 to 21.70 °C across 2 sensors | calculated by Packtrace",
		currentLabel:             "−12.34 A in the export, direction unknown" + vehicle,
		"Second current channel": "7.5 A in the export, direction unknown" + vehicle,
		highLabel:                "3.812 V, 2 mV above the 3.810 V calculated from the groups" + vehicle,
		"Lowest cell voltage":    "3.701 V, equal to the value calculated from the groups" + vehicle,
		odometerLabel:            "1234 km" + vehicle,
	})
	for _, c := range []struct {
		current Current
		want    string
	}{
		{Current{Value: 12.340000000000002, Sign: Same}, "12.34 A, discharging"},
		{Current{Value: 12.340000000000002, Sign: Opposite}, "12.34 A, charging"},
		{Current{Value: -0.0000000000000004, Sign: Same}, "0 A, at rest"},
		{Current{Value: 0.0000000000000004}, "0 A, at rest"},
	} {
		if got := (Point{Context: &Context{Current: &c.current}}).load(false); got != c.want {
			t.Errorf("%+v: %q", c.current, got)
		}
	}
}

func TestConditionsNeverInventValues(t *testing.T) {
	c := analyzed(t, defaults(t), voltage+": 370 V\nAll sensors yesterday").Conditions(false)
	if wantRows(t, c, nil); !slices.Equal(c.Notes, []string{noConditions}) {
		t.Errorf("%q", c.Notes)
	}
	c = analyzed(t, defaults(t), soc+": 0 %\n"+current+": 0 A\n"+tempPrefix+"1: 0 ℃\n"+high+": 4 V").Conditions(false)
	wantRows(t, c, map[string]string{
		bmsLabel:     "0.0%" + vehicle,
		currentLabel: "0 A, at rest" + vehicle,
		tempLabel:    "0.00 °C across 1 sensor | calculated by Packtrace",
		highLabel:    "4.000 V" + vehicle,
	})
	if !slices.Equal(c.Notes, []string{noDisplay}) {
		t.Errorf("%q", c.Notes)
	}
}

func TestConditionsOfPair(t *testing.T) {
	r := analyzed(t, defaults(t), sample(t, "conflict-start.txt")+"\n"+current+": 10 A", sample(t, "conflict-end.txt"))
	wantRows(t, r.Conditions(false), map[string]string{
		"Capture time": "Start 2000-02-01 10:00:00; end 2000-02-01 14:00:00 | " +
			"time in the export, time zone unknown",
		aliasDisplay:  "Start 100.0%; end 10.0%" + vehicle,
		bmsLabel:      "Start 96.0%; end 24.0%" + vehicle,
		currentLabel:  "Start 10 A in the export, direction unknown; end not available" + vehicle,
		odometerLabel: "Start 6000 km; end 6420 km" + vehicle,
	})
}

// Recordings confirmed the pack current of the shipped mapping, whoever selected the profile.
func TestShippedMappingShowsDirection(t *testing.T) {
	for _, how := range []Provenance{ByDefault, Detected, Confirmed, ByHand} {
		p, err := Shipped.Apply(Shipped.Default, how)
		if err != nil {
			t.Fatal(err)
		}
		for value, want := range map[string]string{"25.5": "25.5 A, discharging", "-25.5": "25.5 A, charging"} {
			r, err := Shipped.Analyze([]string{current + ": " + value + " A"}, p)
			if err != nil {
				t.Fatal(err)
			}
			if got := lookup(r.Conditions(false), currentLabel); got != want+vehicle {
				t.Errorf("%s: %q", how, got)
			}
		}
	}
}

func signed(sign Sign) Registry {
	m := shared()
	m.Sources[1].Sign = sign
	return Registry{Mappings: []Mapping{m}, Variants: []Variant{variant(packA, m)},
		Directions: map[Ref][]Signal{m.Ref: {PackCurrent}}}
}

func TestVerifiedDirection(t *testing.T) {
	for sign, words := range map[Sign][2]string{Same: {outward, inward}, Opposite: {inward, outward}} {
		g := signed(sign)
		p := applied(t, g, packA, ByHand)
		unknown, err := g.Unidentified(p.Mapping)
		if err != nil {
			t.Fatal(err)
		}
		other := signed(sign)
		other.Directions = map[Ref][]Signal{{p.Mapping.ID, p.Mapping.Version + 1}: {PackCurrent}, p.Mapping: {SecondCurrent}}
		for i, value := range []string{"12", "-12"} {
			none := strings.Replace(value, "-", "−", 1) + " A in the export, direction unknown"
			for _, c := range []struct {
				name string
				g    Registry
				p    Profile
				want string
			}{
				{"verified", g, p, "12 A, " + words[i]},
				{"unknown vehicle", g, unknown, none},
				{"evidence for another version and channel", other, p, none},
			} {
				r, err := c.g.Analyze([]string{"Current: " + value + " A"}, c.p)
				if err != nil {
					t.Fatal(err)
				}
				if got := lookup(r.Conditions(false), currentLabel); got != c.want+vehicle {
					t.Errorf("%s, %s, %s: %q", sign, value, c.name, got)
				}
			}
		}
	}
}

func TestCurrentAgainstCountersHasNoDirection(t *testing.T) {
	for name, want := range map[string]string{
		constantFile: "Start 100 A, discharging; end 100 A, discharging" + vehicle,
		"reversed.csv": "Start −100 A in the export, direction unknown; " +
			"end −100 A in the export, direction unknown" + vehicle,
	} {
		if got := lookup(released(t, enyaqTwo, sample(t, name)).Conditions(false), currentLabel); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// The Ah counters can contradict the current when a recording has no voltage.
func TestCurrentAgainstChargeCountersHasNoDirection(t *testing.T) {
	p := Point{Context: &Context{Current: &Current{Value: 8, Sign: Same}}}
	r := Report{End: p, ChargeCheck: &CrossCheck{Output: Comparison{Counter: 5}, Input: Comparison{Integrated: 5}}}
	if got := lookup(r.Conditions(false), currentLabel); got != "8 A in the export, direction unknown"+vehicle {
		t.Error(got)
	}
}

func TestConditionsOfUnresolvedInterval(t *testing.T) {
	r := analyzed(t, defaults(t), sample(t, "conflict.csv"))
	i := slices.IndexFunc(r.Intervals, func(iv Interval) bool { return iv.Status == Unresolved })
	if i < 0 {
		t.Fatal("no unresolved interval")
	}
	r, err := r.Select(i)
	if err != nil {
		t.Fatal(err)
	}
	c := r.Conditions(false)
	if a, b := r.Start.SoC, r.End.SoC; lookup(c, aliasDisplay) !=
		"Start "+a.Display+"%; end "+b.Display+"%"+vehicle ||
		lookup(c, bmsLabel) != "Start "+a.BMS+"%; end "+b.BMS+"%"+vehicle || a.BMS == "" {
		t.Errorf("%+v", c)
	}
}

func TestStaleCurrentIsNotAvailable(t *testing.T) {
	var kept []string
	for i, line := range strings.Split(sample(t, constantFile), "\n") {
		if i < 20 || !strings.Contains(line, current) {
			kept = append(kept, line)
		}
	}
	want := "Start 100 A, discharging; end not available" + vehicle
	r := released(t, enyaqTwo, strings.Join(kept, "\n"))
	if got := lookup(r.Conditions(false), currentLabel); got != want {
		t.Errorf("%q", got)
	}
}

func TestOlderReportSaysWhatItLacks(t *testing.T) {
	const saved = `{"Kind":"Snapshot","Start":null,"End":{"Display":"80.0","Distance":"500"}}`
	var r Report
	if err := json.Unmarshal([]byte(saved), &r); err != nil {
		t.Fatal(err)
	}
	c := r.Conditions(false)
	wantRows(t, c, map[string]string{aliasDisplay: "80.0%" + vehicle, odometerLabel: "500 km" + vehicle})
	if !slices.Equal(c.Notes, []string{olderReport}) {
		t.Errorf("%q", c.Notes)
	}
	if out, err := json.Marshal(r); err != nil || strings.Contains(string(out), "Context") {
		t.Errorf("%s, %v", out, err)
	}
}

// driveThenCharge drives from 60 to 40% until round 14 and then charges to 61%. Round n has a current of n A.
func driveThenCharge(change func([]block)) string {
	blocks := line(60, 40, 1)
	end := blocks[14]
	for _, k := range line(40, 61, 0)[1:] {
		k.at, k.out, k.odo = k.at+end.at, end.out, end.odo
		blocks = append(blocks, k)
	}
	change(blocks)
	src := write(blocks)
	for i, k := range blocks {
		row := fmt.Sprintf("%.1f;%s;", k.at+0.2, charged)
		src = strings.Replace(src, row, fmt.Sprintf("%.1f;%s;%d;A\n%s", k.at+0.2, current, i, row), 1)
	}
	return src
}

// Without the wrong readings, all rows of an end come from the round that then forms the boundary. The odometer
// follows the counters in each round, so its latest value there is from the round before.
func TestConditionsSkipMisreadCharge(t *testing.T) {
	const unknown = " A in the export, direction unknown"
	drive := map[string]string{
		aliasDisplay:  "Start 60.0%; end 41.5%" + vehicle,
		bmsLabel:      "Start 62.0%; end 43.5%" + vehicle,
		currentLabel:  "Start 0 A, at rest; end 15" + unknown + vehicle,
		odometerLabel: "Start not available; end 1014 km" + vehicle,
	}
	charge := map[string]string{
		aliasDisplay:  "Start 41.5%; end 61.0%" + vehicle,
		bmsLabel:      "Start 43.5%; end 63.0%" + vehicle,
		currentLabel:  "Start 15" + unknown + "; end 28" + unknown + vehicle,
		odometerLabel: "Start 1014 km; end 1014 km" + vehicle,
	}
	held := maps.Clone(drive)
	held[bmsLabel] = "Start 62.0%; end 42.0%" + vehicle
	for name, c := range map[string]struct {
		change   func([]block)
		interval int
		want     map[string]string
	}{
		"inside the drive":    {func(b []block) { misread(b, 7) }, 0, drive},
		"end of the drive":    {func(b []block) { misread(b, 14) }, 0, drive},
		"start of the charge": {func(b []block) { misread(b, 14) }, 1, charge},
		"only BMS at the end": {func(b []block) { b[15].bms = 9 }, 0, held},
	} {
		t.Run(name, func(t *testing.T) {
			src := driveThenCharge(c.change)
			for _, form := range []string{src, widen(src, ","), widen(src, ";")} {
				r, err := analyzeShape(t, form).Select(c.interval)
				if err != nil || len(r.Misread) == 0 {
					t.Fatalf("%v %q", err, r.Misread)
				}
				wantRows(t, r.Conditions(false), c.want)
			}
		})
	}
}
