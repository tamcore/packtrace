package battery

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/brctest"
)

const (
	noReading    = "No usable odometer reading in this interval."
	lateReading  = "The first odometer reading comes after the start of this interval."
	anyOdometer  = "dometer"
	stationary   = "without recorded motion"
	whileMoving  = "while moving"
	summaryText  = "The BMS voltage summary differs from the individual group readings."
	otherTimes   = "reads them at different times"
	tooSmallText = "too small for a measurement"
	longerDrive  = "Record a longer drive or charge, or export a snapshot of all sensors"
	oneSession   = "Use one uninterrupted session"
	mismatched   = "inconsistent energy or charge change"
)

// forms returns one recording in every CSV layout and in the native format.
func forms(src string) map[string]string {
	out := layouts(src)
	out["native"] = brctest.FromLong(src, midnight).BRC()
	return out
}

// wantReasons checks the reasons of one interval in every form.
func wantReasons(t *testing.T, src string, interval int, want, bad []string) {
	t.Helper()
	for form, in := range forms(src) {
		r := analyzeShape(t, in)
		if interval >= len(r.Intervals) {
			t.Errorf("%s: %+v", form, r.Intervals)
			continue
		}
		text := strings.Join(r.Intervals[interval].Reasons, " ")
		has(t, text, want...)
		for _, s := range bad {
			if strings.Contains(text, s) {
				t.Errorf("%s: claims %q in %q", form, s, text)
			}
		}
	}
}

// chronological joins the rows of several long recordings without headers in time order.
func chronological(rows ...string) string {
	at := func(row string) float64 {
		v, _ := decimal(strings.Split(row, ";")[0])
		return v
	}
	rows = strings.FieldsFunc(strings.Join(rows, "\n"), func(r rune) bool { return r == '\n' })
	slices.SortStableFunc(rows, func(a, b string) int { return cmp.Compare(at(a), at(b)) })
	return longHeader + strings.Join(rows, "\n") + "\n"
}

// rounds returns epochs without the header.
func rounds(rows ...[]float64) string {
	return strings.TrimSpace(strings.TrimPrefix(epochs(rows...), longHeader))
}

// odometerFrom is a drive from 80 to 60% with an input of 0.3 kWh at 60 s. The odometer starts at a given round.
func odometerFrom(first int) string {
	rows := [][]float64{{0, 80, 2000, -3000}, {30, 75, 2000, -3004}, {60, 75, 2000.3, -3004}, {90, 70, 2000.3, -3008},
		{120, 65, 2000.3, -3012}, {150, 60, 2000.3, -3016}}
	for i := first; i < len(rows); i++ {
		rows[i] = append(rows[i], 1000+float64(i))
	}
	return epochs(rows...)
}

func TestOdometerReasons(t *testing.T) {
	flat := func(first int) string { return strings.ReplaceAll(odometerFrom(first), ";2000.3;", ";2000;") }
	wrongUnit := strings.ReplaceAll(odometerFrom(0), ";km", ";mi")
	for name, c := range map[string]struct {
		src       string
		want, bad []string
	}{
		"from the start":         {odometerFrom(0), nil, []string{anyOdometer}},
		"never":                  {odometerFrom(9), []string{noReading, "Direction follows"}, []string{lateReading}},
		"wrong unit":             {wrongUnit, []string{noReading, "failed range or unit checks"}, []string{lateReading}},
		"late, after the input":  {odometerFrom(3), []string{lateReading, "regeneration or external"}, []string{noReading}},
		"late, at the end":       {odometerFrom(5), []string{lateReading}, []string{noReading}},
		"late, during the input": {odometerFrom(2), []string{lateReading}, []string{noReading}},
		"late, before the input": {odometerFrom(1), nil, []string{anyOdometer}},
		"late, without input":    {flat(4), nil, []string{anyOdometer}},
		"never, without input":   {flat(9), []string{noReading}, []string{lateReading}},
	} {
		t.Run(name, func(t *testing.T) { wantReasons(t, c.src, 0, c.want, c.bad) })
	}
}

// The odometer starts in the second drive, so only the first one lacks it.
func TestOdometerReasonsPerInterval(t *testing.T) {
	src := epochs([]float64{0, 80, 2000, -3000}, []float64{30, 75, 2000, -3004}, []float64{60, 70, 2000, -3008},
		[]float64{2000, 70, 2000, -3008, 1000}, []float64{2030, 65, 2000, -3012, 1001},
		[]float64{2060, 60, 2000, -3016, 1002})
	wantReasons(t, src, 0, []string{noReading}, nil)
	wantReasons(t, src, 1, []string{"more than 10 min", stationary}, nil)
	wantReasons(t, src, 2, nil, []string{anyOdometer})
}

func TestInputReasons(t *testing.T) {
	moving := epochs([]float64{0, 80, 2000, -3000, 1000}, []float64{30, 75, 2000, -3004, 1001},
		[]float64{60, 75, 2000.3, -3004, 1001}, []float64{90, 70, 2000.3, -3008, 1002})
	standing := func(in float64) string {
		return epochs([]float64{0, 80, 2000, -3000, 1000}, []float64{30, 75, 2000, -3004, 1001},
			[]float64{60, 75, 2000, -3004.1, 1001}, []float64{90, 75, 2000, -3004.2, 1001},
			[]float64{120, 75, 2000, -3004.3, 1001}, []float64{160, 75, 2000 + in, -3004.3, 1001},
			[]float64{190, 70, 2000 + in, -3008.3, 1002})
	}
	wantReasons(t, moving, 0, []string{"regenerative input " + whileMoving}, []string{stationary})
	wantReasons(t, standing(0.3), 0, []string{"brief input " + stationary, "counts as regeneration"},
		[]string{whileMoving, "external charge"})
	noOdometer := strings.ReplaceAll(odometerFrom(9), ";2000.3;", ";2001.5;")
	for _, src := range []string{standing(1.5), noOdometer} {
		wantReasons(t, src, 0, []string{"Brief input " + stationary + " may be an external charge"},
			[]string{whileMoving, "counts as regeneration"})
	}
}

func volts(at float64, name string, v float64) string { return fmt.Sprintf("%v;%s;%v;V", at, name, v) }

// groupsAt samples two cell groups between 3.7 and 3.9 V. The samples follow.
func groupsAt(a, b float64, samples ...string) string {
	return strings.Join(append([]string{volts(a, cellPrefix+"001", 3.9), volts(b, cellPrefix+"002", 3.7)},
		samples...), "\n")
}

func TestVoltageSummaryComparedAtOneTime(t *testing.T) {
	charge := make([][]float64, 7)
	for i := range charge {
		k := float64(i)
		charge[i] = []float64{10 * k, 40 + k, 2000 + k, -3000, 1000}
	}
	for name, c := range map[string]struct {
		samples string
		want    bool
	}{
		"same time":            {groupsAt(60, 60, volts(60, high, 3.8)), true},
		"5 s after the groups": {groupsAt(55, 55, volts(60, high, 3.8)), true},
		"5 s before":           {groupsAt(60, 60, volts(55, high, 3.8)), true},
		"low, 5 s":             {groupsAt(55, 60, volts(60, low, 3.8)), true},
		"same values":          {groupsAt(60, 60, volts(60, high, 3.9), volts(60, low, 3.7)), false},
		"5.1 s after":          {groupsAt(54.9, 54.9, volts(60, high, 3.8), volts(60, low, 3.6)), false},
		"5.1 s before":         {groupsAt(60, 60, volts(54.9, high, 3.8)), false},
		"one older group":      {groupsAt(60, 20, volts(60, high, 3.8), volts(60, low, 3.6)), false},
		"only the low is old":  {groupsAt(60, 60, volts(60, high, 3.9), volts(20, low, 3.6)), false},
	} {
		t.Run(name, func(t *testing.T) {
			for form, in := range forms(chronological(rounds(charge...), c.samples)) {
				if got := strings.Contains(strings.Join(analyzeShape(t, in).Warnings(), " "), summaryText); got != c.want {
					t.Errorf("%s: warned %v", form, got)
				}
			}
			for form, in := range forms(chronological(c.samples)) {
				if r := ofUnknown(t, in); r.End.Cells.Count != 2 || r.End.Mismatch != c.want {
					t.Errorf("%s without key signals: %+v", form, r.End)
				}
			}
		})
	}
}

func TestStoredVoltageSummaryWarning(t *testing.T) {
	for _, recorded := range []bool{false, true} {
		saved := fmt.Sprintf(`{"Kind":"Recharge","End":{"Mismatch":true},"CSV":%v}`, recorded)
		var r Report
		if err := json.Unmarshal([]byte(saved), &r); err != nil {
			t.Fatal(err)
		}
		text := strings.Join(r.Warnings(), " ")
		if has(t, text, summaryText); strings.Contains(text, otherTimes) != recorded {
			t.Errorf("recorded %v: %q", recorded, text)
		}
		if out, err := json.Marshal(r); err != nil || !strings.Contains(string(out), `"Mismatch":true`) {
			t.Errorf("%s %v", out, err)
		}
	}
}

// rest is a parked minute with a total input and output in kWh and a step of the displayed charge at its end.
func rest(in, out, step float64, odometer ...float64) string {
	rows := make([][]float64, 7)
	for i := range rows {
		k := float64(i) / 6
		rows[i] = append([]float64{float64(i * 10), 80, 2000 + in*k, -3000 - out*k}, odometer...)
	}
	rows[6][1] += step
	return epochs(rows...)
}

func TestShortRestHasItsOwnMessage(t *testing.T) {
	late := chronological(strings.TrimPrefix(rest(0.01, 0.03, 0), longHeader), "45;"+distance+";1000;km")
	for name, src := range map[string]string{
		"nothing": rest(0, 0, 0), "nothing, odometer": rest(0, 0, 0, 1000), "load": rest(0, 0.02, 0),
		"load, odometer": rest(0, 0.02, 0, 1000), "late odometer": late, "input": rest(0.02, 0, 0, 1000),
		"input, no odometer": rest(0.02, 0, 0), "display step": rest(0, 0, -1, 1000),
		"display against the load": rest(0, 0.02, 0.5),
	} {
		for form, in := range forms(src) {
			_, err := Analyze([]string{in})
			if err == nil {
				t.Errorf("%s, %s: accepted", name, form)
				continue
			}
			has(t, err.Error(), "charge and energy changes show no contradiction", tooSmallText, longerDrive)
			if strings.Contains(err.Error(), oneSession) || strings.Contains(err.Error(), "nconsistent") {
				t.Errorf("%s, %s: %v", name, form, err)
			}
			r := ofUnknown(t, in)
			has(t, lineOf(r.Validation(unidentified(t)), windowLabel), "Not measured. The charge and", longerDrive+".")
		}
	}
}

func TestRestWithContradictionKeepsItsError(t *testing.T) {
	for name, src := range map[string]string{
		"energy without charge":           rest(0, 5, 0),
		"energy without charge, odometer": rest(0, 5, 0, 1000),
		"charge without energy":           rest(0, 0, -5, 1000),
		"charge against energy":           rest(0, 0.5, 4),
	} {
		for form, in := range forms(src) {
			_, err := Analyze([]string{in})
			if err == nil {
				t.Errorf("%s, %s: accepted", name, form)
				continue
			}
			has(t, err.Error(), mismatched, "Compare the displayed charge with the dashboard")
			if strings.Contains(err.Error(), oneSession) || strings.Contains(err.Error(), "too small") {
				t.Errorf("%s, %s: %v", name, form, err)
			}
		}
	}
}

// A small first interval must not hide why the main one failed.
func TestSmallChangeNeverHidesAnotherReason(t *testing.T) {
	src := epochs([]float64{0, 80, 2000, -3000}, []float64{30, 80, 2000, -3000.02},
		[]float64{1000, 80, 2000, -3000.02}, []float64{1030, 85, 2000, -3005})
	for form, in := range forms(src) {
		if _, err := Analyze([]string{in}); err == nil || strings.Contains(err.Error(), "too small") {
			t.Errorf("%s: %v", form, err)
		}
	}
}

// The limit is the most energy for the shown change plus 1 point of rounding: 1.1 kWh per point of 77 kWh.
func TestSmallChangeLimits(t *testing.T) {
	for _, c := range []struct {
		drawn, returned, drop, size float64
		small                       bool
	}{
		{0, 0, 0, 77, true}, {1.09, 0, 0, 77, true}, {1.11, 0, 0, 77, false}, {0, 1.09, 0, 77, true},
		{0, 1.11, 0, 77, false}, {0, 0.54, 0.5, 77, true}, {0, 0.56, 0.5, 77, false}, {0.54, 0, -0.5, 77, true},
		{0, 0, 1, 77, true}, {0, 0, -1, 77, true}, {0, 0, 1.1, 77, false}, {1.64, 0, 0.5, 77, true},
		{1.66, 0, 0.5, 77, false}, {0.14, 0, 0, 10, true}, {0.15, 0, 0, 10, false}, {1.09, 0, 0, 0, true},
		{1.11, 0, 0, 0, false},
	} {
		_, _, err := window(c.drawn, c.returned, c.drop, c.size)
		if err == nil || strings.Contains(err.Error(), tooSmallText) != c.small {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

func TestPairAdviceFitsSnapshots(t *testing.T) {
	scanned := func(out float64) string {
		return fmt.Sprintf("%s: 80 %%\n%s: 100 kWh\n%s: %v kWh", display, charged, discharged, -out)
	}
	for drawn, want := range map[float64][]string{
		0.05: {tooSmallText, "Take the end snapshot after a longer drive or charge"},
		9:    {mismatched, oneSession},
	} {
		files := []string{scanned(100), scanned(100 + drawn)}
		_, err := Analyze(files)
		if err == nil {
			t.Fatal("accepted")
		}
		has(t, err.Error(), want...)
		has(t, ofUnknown(t, files...).Unmeasured, want[1])
	}
}

func TestDashboardReasonHasNoSessionAdvice(t *testing.T) {
	r, err := conflictPair(t).WithDashboard(Dashboard{12, 100}, Profile{Provenance: Legacy})
	if err != nil || r.Manual.Reason != mismatched {
		t.Fatalf("%v %+v", err, r.Manual)
	}
}

// Only an ambiguous interval can be confirmed.
func TestReviewAdviceNeedsAmbiguousInterval(t *testing.T) {
	const review = "Review and confirm one"
	unresolvedOnly := sample(t, constantFile) + fmt.Sprintf(bmsRow, 6480, 24)
	if text := strings.Join(analyzeShape(t, unresolvedOnly).Warnings(), " "); strings.Contains(text, review) {
		t.Error(text)
	}
	has(t, strings.Join(analyzeShape(t, sample(t, "duplicates.csv")).Warnings(), " "), review)
}

// The recording has voltage and current all the time, but never within 5 s of each other.
func TestUnpairedPowerSamples(t *testing.T) {
	var b strings.Builder
	for at := 0; at <= 120; at += 20 {
		fmt.Fprintf(&b, "%d;%s;400;V\n%d;%s;50;A\n", at, voltage, at+10, current)
	}
	src := chronological(rounds([]float64{0, 80, 2000, -3000}, []float64{60, 75, 2000, -3004},
		[]float64{120, 70, 2000, -3008}), b.String())
	for form, in := range forms(src) {
		c := analyzeShape(t, in).Check
		if c.Status != Unavailable || !strings.Contains(c.Reasons[0], "at most 5 s apart") {
			t.Errorf("%s: %+v", form, c)
		}
	}
}

// The odometer starts late in a drive whose cell groups are 58 s newer than the voltage summary. The charge after it
// has all of them within 5 s. Each selection must give the same guidance in every form.
func TestGuidanceAfterSelection(t *testing.T) {
	src := chronological(rounds([]float64{0, 80, 2000, -3000}, []float64{30, 75, 2000, -3004},
		[]float64{60, 75, 2000.3, -3004}, []float64{90, 70, 2000.3, -3008, 1000}, []float64{120, 65, 2000.3, -3012, 1001},
		[]float64{150, 68, 2002.6, -3012, 1001}, []float64{180, 71, 2004.9, -3012, 1001},
		[]float64{210, 74, 2007.2, -3012, 1001}),
		volts(60, high, 3.8), groupsAt(118, 118), groupsAt(206, 207, volts(208, high, 3.8)))
	rec := brctest.FromLong(src, midnight.Add(36672500*time.Millisecond))
	native, long := analyzeShape(t, rec.BRC()), analyzeShape(t, rec.Long())
	for i, late := range []bool{true, false} {
		selected, err := native.Select(i)
		if err != nil || len(native.Intervals) != 2 {
			t.Fatal(err, native.Intervals)
		}
		reasons, warnings := strings.Join(native.Intervals[i].Reasons, " "), strings.Join(selected.Warnings(), " ")
		if strings.Contains(reasons, lateReading) != late || strings.Contains(warnings, summaryText) == late {
			t.Errorf("interval %d: %q %q", i, reasons, warnings)
		}
		want, err := long.Select(i)
		if err != nil {
			t.Fatal(err)
		}
		same(t, bare(selected), want)
		for _, sep := range []string{",", ";"} {
			wide, err := analyzeShape(t, rec.Wide(sep)).Select(i)
			if err != nil {
				t.Fatal(err)
			}
			same(t, wide, want)
		}
	}
}

// A recording never belongs to a pair, also if the other file is a snapshot.
func TestRecordingIsUploadedAlone(t *testing.T) {
	txt := sample(t, startFile)
	for form, src := range forms(sample(t, constantFile)) {
		for _, files := range [][]string{{src, src}, {src, txt}, {txt, src}} {
			_, match := Shipped.Match(files)
			_, analysis := Analyze(files)
			for _, err := range []error{match, analysis} {
				if err == nil || err.Error() != "a recording needs no second file. Upload one recording alone" {
					t.Errorf("%s: %v", form, err)
				}
			}
		}
	}
}
