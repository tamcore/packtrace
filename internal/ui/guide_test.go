package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
)

// drives returns one discharge per charge window, without a capture time and odometer.
func drives(t *testing.T, windows ...[2]float64) []battery.Sample {
	t.Helper()
	out := scans(t, make([]string, len(windows))...)
	for i, w := range windows {
		energy := (w[0] - w[1]) * 0.7
		out[i].Label = fmt.Sprintf("Drive %d", i)
		out[i].Report = battery.Report{Kind: "Discharge", Energy: fmt.Sprintf("%.2f", energy),
			Start: &battery.Point{Display: fmt.Sprintf("%.1f", w[0]), Charge: fmt.Sprint(i), Discharge: "-100"},
			End: battery.Point{Display: fmt.Sprintf("%.1f", w[1]), Charge: fmt.Sprint(i),
				Discharge: fmt.Sprint(-100 - energy)}}
	}
	return out
}

func flat(g Guide) string {
	var out strings.Builder
	for _, l := range g.Gaps {
		fmt.Fprintf(&out, "%s: %s\n", l.Label, l.Text)
	}
	for _, s := range g.Steps {
		fmt.Fprintf(&out, "%s > %s\n", s.Text, s.Href)
	}
	return out.String()
}

const (
	openScan   = "Enter the capture date of “Scan 0” (import 2026-05-01) > /reports/id0#captured\n"
	toOdometer = "Show the odometer axis > /trend?axis=odometer\n"
	toTime     = "Show the capture time axis > /trend\n"
	oneGateway = "Gateway maximum: Only 1 independent report has a value"
	reimport   = "Import an original file again"
	dateLink   = "capture date"
)

func TestGuideFollowsAxisAndReason(t *testing.T) {
	full, part := [2]float64{100, 10}, [2]float64{80, 40}
	copied, doubtful, open, unread := scans(t, firstDay, firstDay), drives(t, full), drives(t, full), scans(t, "", "")
	copied[0].File, copied[1].File = "x", "x"
	doubtful[0].Report = battery.Report{CSV: true, Selected: -1,
		Intervals: []battery.Interval{{Status: battery.Ambiguous}}}
	open[0].Unresolved = true
	unread[0].End.Distance, unread[1].End.Distance = "", ""
	legacy := scans(t, "")
	legacy[0].Profile = battery.Profile{Provenance: battery.Legacy}
	unknown := scans(t, firstDay, firstDay)
	for i := range unknown {
		unknown[i].Profile = battery.Profile{Provenance: battery.Unidentified}
	}
	for name, c := range map[string]struct {
		samples    []battery.Sample
		distance   bool
		want, lack []string
	}{
		"one report": {scans(t, ""), true, []string{oneGateway,
			"Measured energy: No report has a value. Not counted: ", "gateway maximum > /\n"},
			[]string{dateLink, "/trend"}},
		"missing dates": {scans(t, "", firstDay), false, []string{
			"Gateway maximum: 2 reports, 1 with a capture time", openScan, toOdometer}, []string{"odometer reading"}},
		"complete odometer": {scans(t, "", ""), true, nil, []string{"Gateway maximum:", dateLink}},
		"missing distances": {unread, true, []string{"2 reports, 0 with an odometer reading",
			"contains the odometer. You cannot enter a missing reading > /\n"}, []string{dateLink, toTime}},
		"distances but dates": {func() []battery.Sample {
			s := scans(t, firstDay, "2026-01-02")
			s[0].End.Distance = ""
			return s
		}(), true, []string{"2 reports, 1 with an odometer reading", toTime}, []string{dateLink}},
		"copies": {copied, false, []string{oneGateway + ". Not counted: Same recording as another report (1 report)"},
			[]string{dateLink}},
		"other windows": {drives(t, full, part), false, []string{
			"Measured energy: 2 reports have different charge windows", "same charge window as one of these reports",
			"Full pack projection: No report has a value. Not counted: ", "at least 70 points"},
			[]string{dateLink, "the odometer"}},
		"one window": {drives(t, full), false, []string{"charge window of 100.0 → 10.0%. Each end can differ by 2 points"},
			nil},
		"unconfirmed": {doubtful, false, []string{"Measured energy: No report has a value. Not counted: Ambiguous interval",
			"Check and confirm an interval of “Drive 0” (import 2026-05-01) > /reports/id0"}, nil},
		"unresolved": {open, false, []string{"Enter the dashboard readings of “Drive 0”"}, nil},
		"legacy":     {legacy, true, []string{oneGateway, reimport}, []string{"gateway maximum > /", dateLink}},
		"no snapshots": {scans(t, firstDay, firstDay), false, []string{
			"Lowest cell groups: No two reports can be compared. Not counted: No cell-group voltages (2 reports)"}, nil},
		"unknown": {unknown, false, []string{reimport}, []string{"Gateway maximum:", dateLink}},
	} {
		g := NewTrend(battery.Trend(c.samples), c.distance).Groups[0].Guide
		got := flat(g)
		for _, s := range c.want {
			if !strings.Contains(got, s) {
				t.Errorf("%s: missing %q in\n%s", name, s, got)
			}
		}
		for _, s := range c.lack {
			if strings.Contains(got, s) {
				t.Errorf("%s: wrong %q in\n%s", name, s, got)
			}
		}
	}
}

func TestGuideIsBounded(t *testing.T) {
	g := NewTrend(battery.Trend(scans(t, make([]string, 9)...)), false).Groups[0].Guide
	if n := strings.Count(flat(g), "Enter the capture date"); n != maxSteps {
		t.Errorf("%d links to reports", n)
	}
}

func TestGuideLimitsReportLinksOfAFigure(t *testing.T) {
	full, part := [2]float64{100, 10}, [2]float64{80, 40}
	g := NewTrend(battery.Trend(drives(t, full, full, full, part, part, part)), false).Groups[0].Guide
	got := flat(g)
	contains(t, got, "Measured energy, Discharge 100 → 10%: 3 reports, 0 with a capture time",
		"Measured energy, Discharge 80 → 40%: 3 reports, 0 with a capture time")
	if n := strings.Count(got, "#captured"); n != maxSteps {
		t.Errorf("%d links to reports in\n%s", n, got)
	}
}

func TestGuideLimitsLinksToTests(t *testing.T) {
	rows := make([]battery.TestRow, 0, 6)
	for _, provider := range []string{"A", "B"} {
		for i := range 3 {
			rows = append(rows, battery.TestRow{ID: fmt.Sprint(provider, i), Date: firstDay, Provider: provider,
				Method: bench, Window: benchWindow, Health: new(93.0), Net: battery.Pair{Current: new(70.0)}})
		}
	}
	p := TrendPage{Distance: true}
	p.AddTests(rows)
	if n := strings.Count(flat(p.TestGuide), "/edit"); n != maxSteps || len(p.TestGuide.Gaps) != 4 {
		t.Errorf("%d links in\n%s", n, flat(p.TestGuide))
	}
}

func TestGuideTellsMissingFromIncompatibleValues(t *testing.T) {
	entry := func(id, method, window string, health *float64) battery.TestRow {
		return battery.TestRow{ID: id, Date: firstDay, Provider: "Lab", Method: method, Window: window, Health: health}
	}
	health := new(93.0)
	const incompatible, edit, editB, add = "No two tests have the same", "/edit", "/tests/b/edit", "/tests/new"
	newOnly := entry("b", bench, benchWindow, nil)
	newOnly.Net.New = new(77.0)
	for name, c := range map[string]struct {
		rows       []battery.TestRow
		want, lack []string
	}{
		"no measurement": {[]battery.TestRow{entry("a", bench, benchWindow, nil), newOnly}, []string{
			"No test can be compared. Not counted: No state of health or capacity (2 tests)",
			"Enter the state of health or capacity of the test of 2026-01-01 by “Lab”, " +
				"if the certificate has this information > /tests/a/edit",
			editB}, []string{incompatible, "the method", add}},
		"one measurement": {[]battery.TestRow{entry("a", bench, benchWindow, health), newOnly}, []string{
			"Only 1 test can be compared. Not counted: No state of health or capacity (1 test)", editB, add},
			[]string{incompatible, "/tests/a/edit"}},
		"date and provider only": {[]battery.TestRow{entry("a", "", "", nil)}, []string{"Only 1 test is entered",
			"Enter the method and the charge window and the state of health or capacity of", "/tests/a/edit"}, nil},
		"no window": {[]battery.TestRow{entry("a", bench, "", health), entry("b", bench, benchWindow, health)},
			[]string{"No charge window (1 test)", "Enter the charge window of the test"},
			[]string{incompatible, "the method and", editB}},
		"incompatible": {[]battery.TestRow{entry("a", bench, benchWindow, health), entry("b", "Other", benchWindow, health)},
			[]string{incompatible, add}, []string{edit, "Not counted"}},
	} {
		p := TrendPage{}
		p.AddTests(c.rows)
		got := flat(p.TestGuide)
		for _, s := range c.want {
			if !strings.Contains(got, s) {
				t.Errorf("%s: missing %q in\n%s", name, s, got)
			}
		}
		for _, s := range c.lack {
			if strings.Contains(got, s) {
				t.Errorf("%s: wrong %q in\n%s", name, s, got)
			}
		}
	}
}

func TestGuideForIndependentTests(t *testing.T) {
	entry := func(id, method string, km *int) battery.TestRow {
		return battery.TestRow{ID: id, Date: firstDay, Provider: "Workshop", Method: method, Window: benchWindow,
			Odometer: km, Health: new(93.0)}
	}
	km := new(1000)
	for name, c := range map[string]struct {
		rows     []battery.TestRow
		distance bool
		want     string
	}{
		"none":      {nil, true, ""},
		"charted":   {[]battery.TestRow{entry("a", bench, km), entry("b", bench, km)}, true, ""},
		"only one":  {[]battery.TestRow{entry("a", bench, km)}, false, "Only 1 test is entered"},
		"different": {[]battery.TestRow{entry("a", bench, km), entry("b", "Other", km)}, false, "No two tests have the same"},
		"no method": {[]battery.TestRow{entry("a", "", km), entry("b", bench, km)}, false,
			"Enter the method of the test of 2026-01-01 by “Workshop”, if the certificate has this information > /tests/a/edit"},
		"no odometer": {[]battery.TestRow{entry("a", bench, km), entry("b", bench, nil)}, true,
			"2 tests, 1 with an odometer reading\n" +
				"Enter the odometer reading of the test of 2026-01-01 by “Workshop” > /tests/b/edit\n" + toTime},
	} {
		p := TrendPage{Distance: c.distance}
		p.AddTests(c.rows)
		got := flat(p.TestGuide)
		if !strings.Contains(got, c.want) || c.want == "" && got != "" {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestAxisHelpFollowsTheAxis(t *testing.T) {
	for _, c := range []struct {
		days     []string
		distance bool
		want     string
		lack     string
	}{
		{[]string{""}, true, "A capture date does not replace a missing reading.", "To enter a date"},
		{[]string{"", firstDay}, false, "1 of 2 reports has no capture time. To enter a date, open the report", "odometer"},
		{[]string{firstDay}, false, "The import time never replaces a missing capture time.", "To enter a date"},
	} {
		body := trendPage(t, NewTrend(battery.Trend(scans(t, c.days...)), c.distance))
		if !strings.Contains(body, c.want) || strings.Contains(body, c.lack) && c.lack != "odometer" {
			t.Errorf("%v: %s", c, body)
		}
	}
	body := trendPage(t, NewTrend(battery.Trend(scans(t, "", "")), false))
	contains(t, body, "<h3>Missing series</h3>", "<h3>What you can do</h3>",
		`<a href="/reports/id0#captured">Enter the capture date of “Scan 0”`, `<a href="/trend?axis=odometer">Show`)
}
