package ui

import (
	"fmt"
	"html"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

// scans returns one snapshot per capture day. An empty day is unknown.
func scans(t *testing.T, days ...string) []battery.Sample {
	t.Helper()
	p, err := battery.Shipped.Apply(battery.Shipped.Default, battery.ByDefault)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]battery.Sample, len(days))
	for i, d := range days {
		out[i] = battery.Sample{ID: fmt.Sprintf("id%d", i), Label: fmt.Sprintf("Scan %d", i), Profile: p, Corrected: d,
			Imported: time.Date(2026, 5, 1, i, 0, 0, 0, time.UTC),
			End: battery.Point{Maximum: fmt.Sprintf("7%d.00", i),
				Distance: fmt.Sprint(1000 * i)}}
	}
	return out
}

func trendPage(t *testing.T, p TrendPage) string {
	t.Helper()
	w := httptest.NewRecorder()
	if err := Render(w, New(), View{Suffix: "0001", Trend: &p}, 200); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	body := html.UnescapeString(w.Body.String())
	for _, bad := range []string{"style=", "<style", "<polyline", "onclick", "ZgotmplZ"} {
		if strings.Contains(body, bad) {
			t.Errorf("page contains %q", bad)
		}
	}
	return body
}

func contains(t *testing.T, body string, want ...string) {
	t.Helper()
	for _, s := range want {
		if !strings.Contains(body, s) {
			t.Errorf("missing %q", s)
		}
	}
}

func TestChartPlacesKnownDatesOnly(t *testing.T) {
	p := NewTrend(battery.Trend(scans(t, firstDay, "2026-01-11", "", "2026-01-06")), false)
	c := p.Groups[0].Charts
	if len(c) != 1 || len(c[0].Dots) != 3 || c[0].Missing != 1 {
		t.Fatalf("%+v", c)
	}
	want := map[string]string{"id0": "14.00%", "id3": "54.00%", "id1": "94.00%"}
	for _, d := range c[0].Dots {
		if d.X != want[d.ID] {
			t.Errorf("%s at %s", d.ID, d.X)
		}
	}
	body := trendPage(t, p)
	contains(t, body, "4 reports, 3 with a capture time", "1 is not in the chart, because its capture time is unknown",
		"Import 01 May 2026", firstDay, "2026-01-11", `href="?report=id1#selected"`, "70.00 kWh")
}

func TestChartUsesTheOdometer(t *testing.T) {
	samples := scans(t, "", "", "")
	samples[1].End.Distance = ""
	p := NewTrend(battery.Trend(samples), true)
	if c := p.Groups[0].Charts; len(c) != 1 || len(c[0].Dots) != 2 || c[0].Missing != 1 {
		t.Fatalf("%+v", c)
	}
	contains(t, trendPage(t, p), "3 reports, 2 with an odometer reading", "2000 km",
		`href="?axis=odometer&report=id0#selected"`)
}

func TestNoChartFromOnePoint(t *testing.T) {
	for _, days := range [][]string{{firstDay}, {firstDay, ""}} {
		p := NewTrend(battery.Trend(scans(t, days...)), false)
		if len(p.Groups[0].Charts) != 0 {
			t.Error("one dated report became a chart")
		}
		contains(t, trendPage(t, p), "A chart needs at least two", "70.00 kWh")
	}
}

func TestChartAxisStaysCalm(t *testing.T) {
	for _, c := range []struct {
		values []float64
		want   string
	}{{[]float64{73, 73.1}, "70 75 80"}, {[]float64{0.4, 0.5}, "0 5 10"}, {[]float64{20, 64}, "20 30 40 50 60 70"},
		{[]float64{75, 75}, "70 75 80"}} {
		got := ""
		for _, k := range newScale(c.values).ticks() {
			got += " " + k.Label
		}
		if got != " "+c.want {
			t.Errorf("%v: %v", c.values, got)
		}
	}
}

func TestChartsAreBounded(t *testing.T) {
	var g battery.Group
	for range maxCharts + 3 {
		ps := battery.Trend(scans(t, firstDay, "2026-01-02"))[0].Series[0].Points
		g.Series = append(g.Series, battery.Series{Figure: battery.Energy, Points: ps})
	}
	last := battery.Series{Figure: battery.Projection, Points: g.Series[0].Points}
	single := battery.Series{Figure: battery.Energy, Points: last.Points[:1]}
	g.Series = append(g.Series, last, single, single)
	g.Lows = make([]battery.LowSet, maxCharts+2)
	p := NewTrend([]battery.Group{g}, false)
	charts := p.Groups[0].Charts
	if len(charts) != maxCharts+1 || charts[maxCharts].Figure != battery.Projection || p.Groups[0].Hidden != 3 {
		t.Error("charts of windows must not displace the projection", len(charts), p.Groups[0].Hidden)
	}
	body := trendPage(t, p)
	contains(t, body, "3 more charge windows", "2 charge windows have only one report", "2 more sets")
	if n := strings.Count(body, "<b>Set "); n != maxCharts {
		t.Error(n, "sets")
	}
}

func TestSelectionShowsDetails(t *testing.T) {
	samples := scans(t, firstDay, "")
	samples[1].Corrected, samples[1].End.Bad = "2026-02-02", true
	p := NewTrend(battery.Trend(samples), false)
	if p.Select("other") {
		t.Fatal("selected an unknown report")
	}
	if !p.Select("id1") {
		t.Fatal("not selected")
	}
	body := trendPage(t, p)
	if n := strings.Count(body, "<dt>Capture time</dt>"); n != 1 {
		t.Error(n, "capture times")
	}
	contains(t, body, `id="selected"`, "2026-02-02, entered by the user", "failed range or unit checks",
		"Automatic default", "<dt>Odometer reading</dt><dd>1000 km", `href="/reports/id1"`, "one reading", "71.00 kWh")
}

const bench, benchWindow, firstDay = "Bench", "100 to 5%", "2026-01-01"

func TestIndependentTestsStayApart(t *testing.T) {
	entry := func(id, day string, health float64) battery.TestRow {
		return battery.TestRow{ID: id, Date: day, Provider: "Example",
			Method: bench, Window: benchWindow, Health: &health}
	}
	p := NewTrend(battery.Trend(scans(t, firstDay, "2026-01-02")), false)
	p.AddTests([]battery.TestRow{entry("t1", firstDay, 93), entry("t2", "2026-02-01", 92.5)})
	if len(p.Tested) != 1 || len(p.Tested[0].Dots) != 2 || len(p.Groups[0].Charts) != 1 ||
		len(p.Groups[0].Charts[0].Dots) != 2 {
		t.Fatalf("%+v", p.Tested)
	}
	body := trendPage(t, p)
	contains(t, body, battery.EnteredLabel, "Independent test in %", `href="/tests/t2"`, "2 tests, 2 with a date",
		"State of health, Example, Bench, 100 to 5%", ", 92.5 %", `class="f5"`)
	none := TrendPage{}
	none.AddTests([]battery.TestRow{entry("t1", firstDay, 93)})
	body = trendPage(t, none)
	contains(t, body, "No reports yet", "93%", "No other test")
	if strings.Contains(body, `class="chart"`) {
		t.Error("one test became a chart")
	}
}

func TestEveryPlottedTestIsInTheTable(t *testing.T) {
	first := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, n := range []int{maxTests, maxTests + 1} {
		rows := make([]battery.TestRow, n)
		for i := range rows {
			rows[i] = battery.TestRow{ID: fmt.Sprintf("t%d.", i), Date: first.AddDate(0, 0, i).Format(time.DateOnly),
				Provider: "Example", Method: bench, Window: benchWindow, Health: new(90.0)}
		}
		p := TrendPage{}
		p.AddTests(rows)
		if len(p.Tests) != maxTests || len(p.Tested) != 1 || len(p.Tested[0].Dots) != maxTests || p.TestTotal != n {
			t.Fatalf("%d entries: %d rows, %d charts", n, len(p.Tests), len(p.Tested))
		}
		body := trendPage(t, p)
		for _, r := range p.Tests {
			if links := strings.Count(body, `href="/tests/`+r.ID+`"`); links != 2 {
				t.Fatalf("%s has %d links, want one in the chart and one in the table", r.ID, links)
			}
		}
		left := fmt.Sprintf("The %d newest of %d tests", maxTests, n)
		if strings.Contains(body, left) != (n > maxTests) || strings.Contains(body, "/tests/t0.") != (n == maxTests) {
			t.Error(n, "wrong statement about the oldest test")
		}
	}
}

func TestTestChartsAreBounded(t *testing.T) {
	rows := make([]battery.TestRow, 2*(maxCharts+2))
	for i := range rows {
		rows[i] = battery.TestRow{ID: fmt.Sprint(i), Date: firstDay, Provider: fmt.Sprint("P", i/2),
			Method: bench, Window: benchWindow, Health: new(90.0)}
	}
	p := TrendPage{}
	p.AddTests(rows)
	if len(p.Tested) != maxCharts {
		t.Error(len(p.Tested))
	}
	contains(t, trendPage(t, p), "2 more series are only in the table")
}

var figureRule = regexp.MustCompile(`\.f(\d)\{fill:light-dark\((#\w{6}),(#\w{6})\)\}`)

// The chart surface is white in the light theme and #172a2c in the dark theme.
func TestMarkContrast(t *testing.T) {
	rules := figureRule.FindAllStringSubmatch(stylesheet, -1)
	if len(rules) != 4 {
		t.Fatalf("%d rules", len(rules))
	}
	for _, r := range rules {
		for i, surface := range []string{"#ffffff", "#172a2c"} {
			a, b := luminance(t, r[i+2]), luminance(t, surface)
			if ratio := (max(a, b) + 0.05) / (min(a, b) + 0.05); ratio < 3 {
				t.Errorf("figure %s on %s: %.2f", r[1], surface, ratio)
			}
		}
	}
}

func TestCaptionNamesTheStartOfTheAxis(t *testing.T) {
	const note = "The vertical axis does not start at zero."
	for from, shown := range map[float64]bool{10: true, 76: false} {
		samples := drives(t, [2]float64{80, from}, [2]float64{80, from})
		samples[0].Corrected, samples[1].Corrected = firstDay, "2026-02-02"
		p := NewTrend(battery.Trend(samples), false)
		if len(p.Groups[0].Charts) != 1 {
			t.Fatal(from, len(p.Groups[0].Charts), "charts")
		}
		if got := strings.Contains(trendPage(t, p), note); got != shown {
			t.Errorf("80 to %v %%: %t", from, got)
		}
	}
}

func TestValuesOfOneCellAreApart(t *testing.T) {
	samples := drives(t, [2]float64{100, 10})
	body := trendPage(t, NewTrend(battery.Trend(samples), false))
	contains(t, body, "<b>63.00 kWh</b> <span>100.0 → 10.0%</span>", "</a> <span>Import ")
}

// CI has no browser. A long name or address without a space must wrap everywhere on the page.
func TestLongTextOfTheTrendCanWrap(t *testing.T) {
	contains(t, stylesheet, ".trend{overflow-wrap:anywhere}")
}
