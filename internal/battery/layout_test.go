package battery

import (
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const longHeader = "SECONDS;PID;VALUE;UNITS\n"

// spell writes seconds as the clock time of a wide recording.
func spell(at float64) string {
	ms := int(math.Round(at * 1000))
	return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

// widen rewrites a long recording as one row per time. A repeated signal at one time gets another row.
func widen(src, sep string) string {
	head := func(f []string) string { return f[1] + " (" + f[3] + ")" }
	var heads []string
	for _, g := range groups(src) {
		for _, f := range g.rows {
			if !slices.Contains(heads, head(f)) {
				heads = append(heads, head(f))
			}
		}
	}
	quote, end := `"`, sep+"\n"
	if sep == ";" {
		quote, end = "", "\r\n"
	}
	var b strings.Builder
	b.WriteString("time" + sep + quote + strings.Join(heads, quote+sep+quote) + quote + end)
	for _, g := range groups(src) {
		for rows := g.rows; len(rows) > 0; {
			cells := make([]string, len(heads))
			var rest [][]string
			for _, f := range rows {
				i := slices.Index(heads, head(f))
				if cells[i] != "" {
					rest = append(rest, f)
					continue
				}
				cells[i] = f[2]
			}
			b.WriteString(spell(g.at) + sep + strings.Join(cells, sep) + end)
			rows = rest
		}
	}
	return b.String()
}

// shift moves every time by a number of seconds and wraps it at midnight on request.
func shift(src string, by float64, wrap bool) string {
	var b strings.Builder
	b.WriteString(longHeader)
	for _, g := range groups(src) {
		at := g.at + by
		if wrap {
			at = math.Mod(at, daySeconds)
		}
		for _, f := range g.rows {
			b.WriteString(strconv.FormatFloat(at, 'f', -1, 64) + ";" + strings.Join(f[1:], ";") + "\n")
		}
	}
	return b.String()
}

func same(t *testing.T, got, want Report) {
	t.Helper()
	if !reflect.DeepEqual(got, want) || !slices.Equal(got.Warnings(), want.Warnings()) ||
		!slices.Equal(got.Validation(Profile{}), want.Validation(Profile{})) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestLayoutsAgree(t *testing.T) {
	paths, err := filepath.Glob("../../testdata/*.csv")
	if err != nil || len(paths) == 0 {
		t.Fatal(paths, err)
	}
	sources := map[string]string{
		"sparse, milliseconds and bad range": longHeader + "0.001;" + display + ";80;%\n0.25;" + charged + ";2000;kWh\n" +
			"0.25;" + cellPrefix + "007;3.851;V\n1.333;" + discharged + ";-3000;kWh\n1.333;" + voltage + ";9999;V\n" +
			"60.007;" + display + ";70;%\n60.1;" + charged + ";2000;kWh\n61.9;" + discharged + ";-3008;kWh\n" +
			"61.9;" + tempPrefix + "3;0;℃\n62;Unknown (x);5;\n62;LONGTITUDE;1;\n",
	}
	for _, p := range paths {
		sources[filepath.Base(p)] = sample(t, filepath.Base(p))
	}
	for name, src := range sources {
		for _, sep := range []string{",", ";"} {
			t.Run(name+sep, func(t *testing.T) {
				same(t, analyzeShape(t, widen(src, sep)), analyzeShape(t, src))
			})
		}
	}
}

func TestLayoutsRejectAlike(t *testing.T) {
	for name, src := range map[string]string{
		"step back":       strings.ReplaceAll(sparseDrive, "7200;", "3000;"),
		"invalid counter": strings.Replace(sparseDrive, "-1079", "NaN", 1),
		"wrong unit":      strings.ReplaceAll(sparseDrive, "kWh\n", "Wh\n"),
		"nothing known":   longHeader + "0;Unknown;5;%\n",
	} {
		_, long := Analyze([]string{src})
		_, wide := Analyze([]string{widen(src, ",")})
		if long == nil || wide == nil || long.Error() != wide.Error() {
			t.Errorf("%s: long %v, wide %v", name, long, wide)
		}
	}
}

func TestWideCells(t *testing.T) {
	const head = "TIME;" + display + " (%);" + charged + " (kWh);" + discharged + " (kWh);" + tempPrefix +
		"1 (℃);LATITUDE;LONGTITUDE ()\r\n"
	r := analyzeShape(t, head+"23:59:30;80,5;2000;-3000;;91;181\r\n23:59:45; ;;;;x;y\r\n00:00:30.5;70,5;2000;-3008;;;\r\n")
	if r.End.Temps.Count != 0 || r.End.Bad || r.End.Display != "70.5" || r.Energy != "8.00" ||
		r.Intervals[0].To-r.Intervals[0].From != 60.5 {
		t.Fatalf("%+v", r)
	}
}

func TestHeaderUnit(t *testing.T) {
	for head, want := range map[string][2]string{
		charged + " (kWh)":              {charged, unitKWh},
		charged:                         {strings.TrimSuffix(charged, " (kWh)"), unitKWh},
		display + "  (%) ":              {display, unitPercent},
		"[BMS] Fan ()":                  {"[BMS] Fan", ""},
		"[VCS] Speed (high res.) (mph)": {"[VCS] Speed (high res.)", "mph"},
		"LONGTITUDE":                    {"LONGTITUDE", ""},
		"Broken )":                      {"Broken )", ""},
		"":                              {"", ""},
	} {
		if label, unit := splitUnit(head); label != want[0] || unit != want[1] {
			t.Errorf("%q: %q %q", head, label, unit)
		}
	}
}

func TestLayoutErrors(t *testing.T) {
	const secret, badTime, badRow, tooMany = "48.137", "HH:MM:SS", "malformed", "columns"
	wide := "time," + display + " (%),LATITUDE\n"
	for name, c := range map[string]struct{ src, want string }{
		"bad time":        {wide + secret + ",80," + secret, badTime},
		"hour 24":         {wide + "24:00:00,80,", badTime},
		"negative":        {wide + "-1:00:00,80,", badTime},
		"short row":       {wide + "10:00:00,80", badRow},
		"long row":        {wide + "10:00:00,80," + secret + ",", badRow},
		"bare quote":      {wide + "10:00:00,80," + secret + `"`, badRow},
		"wide columns":    {"time" + strings.Repeat(",", maxColumns), tooMany},
		"long columns":    {longHeader + strings.Repeat(";", maxColumns), tooMany},
		"multi-line row":  {wide + strings.Repeat("\"\n\""+strings.Repeat(",", 99), 30), tooMany},
		"column limit ok": {"time" + strings.Repeat(",", maxColumns-1), "fewer than two complete sets"},
		"quoted commas":   {"time,\"" + strings.Repeat(",", maxColumns) + "\"", "fewer than two complete sets"},
	} {
		_, err := Analyze([]string{c.src})
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), secret) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Analyze([]string{wide, wide}); err == nil || !strings.Contains(err.Error(), "one recording") {
		t.Error(err)
	}
}

func TestMidnight(t *testing.T) {
	pause := epochs([]float64{0, 80, 2000, -3000, 1000}, []float64{60, 75, 2000, -3004, 1005},
		[]float64{120, 70, 2000, -3008, 1010}, []float64{1920, 70, 2000, -3008, 1010},
		[]float64{1980, 65, 2000, -3012, 1015}, []float64{2040, 60, 2000, -3016, 1020})
	for name, c := range map[string]struct {
		src string
		at  float64
	}{
		"drive":        {sample(t, constantFile), 3630},
		"sample at 0h": {sample(t, constantFile), 3600},
		"epoch split":  {sample(t, "async.csv"), 615},
		"pause":        {pause, 900},
	} {
		t.Run(name, func(t *testing.T) {
			by := daySeconds - c.at
			straight, wrapped := shift(c.src, by, false), shift(c.src, by, true)
			want := analyzeShape(t, straight)
			same(t, analyzeShape(t, wrapped), want)
			same(t, analyzeShape(t, widen(wrapped, ",")), want)
			same(t, analyzeShape(t, widen(wrapped, ";")), want)
			if got, plain := shape(want), shape(analyzeShape(t, c.src)); !slices.Equal(got, plain) {
				t.Fatalf("%v, unshifted %v", got, plain)
			}
		})
	}
}

func TestDayClock(t *testing.T) {
	for name, c := range map[string]struct {
		times []float64
		want  float64 // elapsed seconds of the last time, negative when it is rejected
	}{
		"ordinary":                     {[]float64{0, 5, 5, 9}, 9},
		"starts late":                  {[]float64{80000, 80001}, 80001},
		"longer than a day":            {[]float64{0, 86399, 86400, 90000, 200000}, 200000},
		"midnight":                     {[]float64{86399.5, 0.5}, 86400.5},
		"after midnight":               {[]float64{86399, 1, 40000}, 126400},
		"window edges":                 {[]float64{84600, 1799.9}, 88199.9},
		"too early before midnight":    {[]float64{84599.9, 0}, -1},
		"too late after midnight":      {[]float64{86399, 1800}, -1},
		"clock reset":                  {[]float64{40000, 0}, -1},
		"small step back":              {[]float64{86399, 86398}, -1},
		"elapsed time past a day":      {[]float64{0, 86400, 0}, -1},
		"negative start":               {[]float64{-1}, -1},
		"negative after midnight":      {[]float64{86399, -1}, -1},
		"step back after midnight":     {[]float64{86399, 5, 4}, -1},
		"out of order around midnight": {[]float64{86399, 1, 86399.5}, -1},
		"second midnight":              {[]float64{86399, 1, 40000, 86399, 1}, -1},
		"no time of day":               {[]float64{86399, 1, 40000, 86400}, -1},
	} {
		var d dayClock
		for i, at := range c.times {
			got, ok := d.elapsed(at)
			last := i == len(c.times)-1
			if ok != (!last || c.want >= 0) || last && ok && math.Abs(got-c.want) > 1e-6 {
				t.Errorf("%s: %v gives %v %v", name, at, got, ok)
			}
		}
	}
}

// layouts returns one recording in the long and both wide forms.
func layouts(src string) map[string]string {
	return map[string]string{"long": src, "wide comma": widen(src, ","), "wide semicolon": widen(src, ";")}
}

// The first epoch at 30 s cuts the power step from 0 to 60 s. Cell 98 has a column but no value.
func TestLayoutsAgreeOnExcess(t *testing.T) {
	rows := "0;" + cellPrefix + "001;3.801;V\n0;" + cellPrefix + "002;3.805;V\n0;" + tempPrefix + "1;20;℃\n"
	stray := "0;" + cellPrefix + "097;4.9;V\n0;" + cellPrefix + "098;;V\n0;" + tempPrefix + "25;90;℃\n"
	drive := strings.TrimPrefix(trace(600, 60, steady, epochsFrom(30, 600), always), longHeader)
	clean := analyzeShape(t, longHeader+rows+drive)
	long := analyzeShape(t, longHeader+rows+stray+drive)
	for name, src := range layouts(longHeader + rows + stray + drive) {
		r := analyzeShape(t, src)
		if len(r.Excess) != 2 || !slices.Equal(r.Warnings(), long.Warnings()) {
			t.Errorf("%s: warnings %q", name, r.Warnings())
			continue
		}
		has(t, strings.Join(r.Warnings(), " "), "1 more, up to number 97", "1 more, up to number 25")
		if c, d := r.End.Cells, r.End.Temps; c.Min != 3.801 || c.Max != 3.805 || c.Count != 2 || d.Max != 20 {
			t.Errorf("%s: %+v %+v", name, c, d)
		}
		near(t, name+" coverage", r.Check.Coverage, 100)
		near(t, name+" energy", r.Check.Output.Integrated, 40*570/3600.0)
		same(t, r, long)
		r.Excess = nil
		same(t, r, clean)
	}
}

// The drive ends 20 s before midnight, so a counted stray time would roll over or step back.
func TestExcludedChannelKeepsClock(t *testing.T) {
	drive := shift(sample(t, constantFile), daySeconds-6500, false)
	middle := strings.Index(drive, "\n86320;") + 1
	if middle == 0 {
		t.Fatal("no row near midnight")
	}
	want := analyzeShape(t, drive)
	for _, label := range []string{cellPrefix + "097;3.8;V\n", tempPrefix + "25;20;℃\n"} {
		for name, src := range map[string]string{
			"start of day":      drive[:middle] + "5;" + label + drive[middle:],
			"end of day":        drive[:middle] + "86399.5;" + label + drive[middle:],
			"start of day last": drive + "5;" + label,
			"end of day last":   drive + "86399.5;" + label,
		} {
			sources := layouts(src)
			sources["long, no time"] = strings.Replace(src, "\n5;", "\nx;", 1)
			sources["wide, no time"] = strings.Replace(widen(src, ","), "\n00:00:05.000", "\nx", 1)
			for form, in := range sources {
				r, err := Analyze([]string{in})
				if err != nil || len(r.Excess) != 1 {
					t.Errorf("%s, %s: %v %q", name, form, err, r.Excess)
					continue
				}
				r.Excess = nil
				same(t, r, want)
			}
		}
	}
}

func TestClockResetRejected(t *testing.T) {
	src := epochs([]float64{0, 80, 2000, -3000, 1000}, []float64{3600, 60, 2000, -3016, 1020},
		[]float64{0, 50, 2000, -3024, 1030})
	for _, in := range []string{src, widen(src, ","), widen(src, ";")} {
		if _, err := Analyze([]string{in}); err == nil || !strings.Contains(err.Error(), "increasing") {
			t.Error(err)
		}
	}
}
