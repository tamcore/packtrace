package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/tamcore/packtrace/internal/battery"
)

// maxSteps limits the links to single reports for each figure. The table lists all reports.
const maxSteps = 3

const importPage = "/"

// Guide says why series are missing on the selected axis, and what the user can do.
type Guide struct {
	Gaps  []battery.Line
	Steps []Step
}

type Step struct{ Text, Href string }

func (g *Guide) step(text, href string) {
	if s := (Step{text, href}); !slices.Contains(g.Steps, s) {
		g.Steps = append(g.Steps, s)
	}
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// Help explains the selected axis.
func (p TrendPage) Help() string {
	text, missing := "The time zone of a capture time is unknown. The import time never replaces a missing capture time.",
		"no capture time. To enter a date, open the report and use “Capture date”."
	if p.Distance {
		text, missing = "The odometer reading comes from the end of a report. "+
			"A capture date does not replace a missing reading.", "no odometer reading, and you cannot enter one."
	}
	lost, total := 0, 0
	for _, g := range p.Groups {
		for _, r := range g.Rows {
			total++
			if _, ok := place(r, p.Distance); !ok {
				lost++
			}
		}
	}
	verb := "have"
	switch lost {
	case 0:
		return text
	case 1:
		verb = "has"
	}
	return fmt.Sprintf("%s %d of %s %s %s", text, lost, count(total, "report"), verb, missing)
}

func (g TrendGroup) guide(distance bool) Guide {
	var out Guide
	if !g.Unknown {
		for _, f := range (TrendPage{}).Figures() {
			out.figure(g, f, distance)
		}
	}
	if g.Note != "" {
		out.step("Import an original file again, if you still have it, and select its vehicle profile",
			importPage)
	}
	return out
}

func (g *Guide) figure(group TrendGroup, f battery.Figure, distance bool) {
	found := f == battery.Lowest && len(group.Lows) > 0 ||
		slices.ContainsFunc(group.Charts, func(c Chart) bool { return c.Figure == f })
	for _, c := range group.Sparse {
		if c.Figure != f || len(c.Points) < 2 {
			continue
		}
		found = true
		g.unplaced(c)
		if distance && group.Note == "" {
			g.step("Add a snapshot or recording that contains the odometer. You cannot enter a missing reading", importPage)
		}
	}
	if !found {
		g.scarce(group, f)
	}
}

// unplaced explains a series that has enough reports, but too few of them on the axis.
func (g *Guide) unplaced(c Chart) {
	label := c.Figure.String()
	if c.Window != "" {
		label += ", " + c.Window
	}
	g.Gaps = append(g.Gaps, battery.Line{Label: label, Text: c.Named()})
	links, other := 0, 0
	for _, p := range c.Points {
		if _, ok := place(p.Row, !c.Distance); ok {
			other++
		}
		if _, ok := place(p.Row, c.Distance); ok || links == maxSteps {
			continue
		}
		links++
		switch {
		case c.Figure == battery.Entered:
			g.step("Enter the odometer reading of "+testName(p.Corrected, p.Label), "/tests/"+p.ID+"/edit")
		case !c.Distance:
			g.step("Enter the capture date of "+p.Name(), p.Path()+"#captured")
		}
	}
	switch {
	case other < 2:
	case c.Distance:
		g.step("Show the capture time axis", "/trend")
	default:
		g.step("Show the odometer axis", "/trend?axis=odometer")
	}
}

// scarce explains a figure without two comparable values. The axis does not matter here.
func (g *Guide) scarce(group TrendGroup, f battery.Figure) {
	var reasons []string
	times := map[string]int{}
	n, links, window := 0, 0, ""
	for _, r := range group.Rows {
		c := r.Cells[f]
		if c.Reason == "" {
			n++
			window, _, _ = strings.Cut(c.Window, ",")
			continue
		}
		why := c.Why()
		if times[why]++; times[why] == 1 {
			reasons = append(reasons, why)
		}
		if fix := c.Fix(); fix != "" && links < maxSteps {
			g.step(fix+" "+r.Name(), r.Path())
			links++
		}
	}
	text := "No report has a value"
	switch {
	case f == battery.Lowest:
		text = "No two reports can be compared"
	case n == 1:
		text = "Only 1 independent report has a value"
	case n > 1:
		text = fmt.Sprintf("%d reports have different charge windows", n)
	}
	for i, why := range reasons {
		reasons[i] = why + " (" + count(times[why], "report") + ")"
	}
	if len(reasons) > 0 {
		text += ". Not counted: " + strings.Join(reasons, "; ")
	}
	g.Gaps = append(g.Gaps, battery.Line{Label: f.String(), Text: text})
	if group.Note == "" {
		g.step(wanted(f, n, window), importPage)
	}
}

// wanted describes the report that would complete a series of which n values exist.
func wanted(f battery.Figure, n int, window string) string {
	near := fmt.Sprintf(". Each end can differ by %g points", battery.WindowTolerance)
	switch {
	case f == battery.Gateway:
		return "Add a snapshot or recording that contains the gateway maximum"
	case f == battery.Projection:
		return "Add a recording whose displayed charge falls by at least 70 points"
	case f == battery.Lowest:
		return "Add a snapshot of all sensors at a similar charge, load and temperature"
	case n == 0:
		return "Add a recording of a drive or a charge, or two snapshots"
	case n == 1:
		return "Add a recording with a charge window of " + window + near
	}
	return "Add a recording with the same charge window as one of these reports" + near
}

// guideTests explains missing series of independent tests. Sparse holds those with too few places on the axis.
func (p *TrendPage) guideTests(sparse []Chart) {
	g := &p.TestGuide
	for _, c := range sparse[:min(maxCharts, len(sparse))] {
		g.unplaced(c)
	}
	if len(p.Tests) == 0 || len(p.Tested)+len(sparse) > 0 {
		return
	}
	text := "No two tests have the same provider, method, charge window and kind of value"
	if len(p.Tests) == 1 {
		text = "Only 1 test is entered"
	}
	g.Gaps = append(g.Gaps, battery.Line{Label: battery.Entered.String(), Text: text})
	for _, t := range p.Tests {
		if (t.Method == "" || t.Window == "") && len(g.Steps) < maxSteps {
			g.step("Enter the method and the charge window of "+testName(t.Date, t.Provider)+
				", if the certificate states them", "/tests/"+t.ID+"/edit")
		}
	}
	g.step("Enter another battery test with the same provider, method and charge window", "/tests/new")
}

func testName(date, provider string) string {
	return "the test of " + date + " by “" + provider + "”"
}
