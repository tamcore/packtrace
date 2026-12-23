// Package report generates self-contained A4 reports without a browser or external assets.
package report

import (
	"bytes"
	"fmt"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

func (p *page) metric(x float64, name, val string) {
	p.put(x, p.y+8, "", 8, name)
	p.put(x, p.y+18, "B", 14, val)
}

func metricText(s, unit string) string {
	if s == "" {
		return "Unavailable"
	}
	return s + unit
}

func (p *page) header(e store.Entry) {
	p.SetTextColor(10, 55, 61)
	p.y++
	p.put(left, p.y, "B", 10, "PACKTRACE    /    BATTERY REPORT")
	name, note := e.Label()+"   /   "+e.Alias, "Owner report  /  Import time shown"
	if p.sanitized {
		name, note = e.Kind, "Sanitized copy  /  Name, vehicle identifiers, dates and mileage omitted"
	} else {
		p.put(140, p.y, "", 9, e.Date())
	}
	size := 21.0
	for size > 14 && len(p.lines("B", size, width, name)) > 1 {
		size--
	}
	p.y += 5
	p.text("B", size, 8, name)
	p.y += 2
	p.text("", 9, 5, note+"  /  No independent certification or verified state of health")
	p.metrics(e)
}

func (p *page) metrics(e store.Entry) {
	const height = 24.0
	p.y += 5
	p.SetFillColor(16, 65, 68)
	p.Rect(left, p.y, width, height, "F")
	p.SetTextColor(255, 255, 255)
	if e.Start == nil {
		p.metric(18, "GATEWAY MAXIMUM", metricText(e.End.Maximum, " kWh"))
		p.metric(82, "RELATIVE TO REFERENCE", "No benchmark")
		p.metric(143, "PACK VOLTAGE", metricText(e.End.Voltage, " V"))
	} else {
		p.metric(18, "NET PACK ENERGY", e.Energy+" kWh")
		p.metric(82, "DISPLAYED CHARGE", charge(*e.Start, e.End))
		p.metric(143, "PROJECTION", metricText(e.Projected, " kWh"))
	}
	p.SetTextColor(10, 55, 61)
	p.y += height
}

func (p *page) summary(e store.Entry) {
	first := fmt.Sprintf("Pack output %.2f kWh    /    Pack input %.2f kWh    /    Net %s kWh (%s)",
		e.Drawn, e.Returned, e.Energy, e.Kind)
	second := "Projection assumes equal energy per displayed percentage point. It excludes any hidden reserve."
	if e.Start == nil {
		first = "Packtrace does not compare this report with a new-pack capacity. See Validation and limits."
		second = ""
	}
	p.y += 2
	for _, s := range []string{first, second} {
		if s != "" {
			p.y++
			p.text("", 10, 5.5, s)
		}
	}
}

func (p *page) conditions(c battery.Conditions) {
	lines := make([]string, 0, len(c.Rows)+len(c.Notes))
	for _, r := range c.Rows {
		lines = append(lines, r.Label+": "+r.Text+" ("+r.Origin+")")
	}
	lines = append(lines, c.Notes...)
	total := 0
	for _, s := range lines {
		total += len(p.lines("", 9, width, s))
	}
	p.heading("Test conditions", statLead*float64(total))
	for _, s := range lines {
		p.text("", 9, statLead, s)
	}
}

func (p *page) quality(e store.Entry) {
	w := e.Warnings()
	if len(w) == 0 {
		w = []string{"No automated flags. Verify the readings and test conditions before drawing conclusions."}
	}
	p.heading("Data quality", 12)
	for _, s := range w {
		p.y++
		p.text("", 9, 5, s)
	}
	p.y += 4
	if e.End.Cells.Count+e.End.Temps.Count > 0 {
		p.text("", 8, 5, "The maps show the final readings.")
	}
	p.text("", 8, 5, "Compare similar temperatures and charge intervals. Check original readings for sensor errors.")
}

// limits prints the validation statements in the same wording as the HTML report.
// The section stays on one page if it fits on one.
func (p *page) limits(ls []battery.Line) {
	const labelLead, lead, gap, few = 6.0, 5.0, 3.0, 20.0
	total := 0.0
	for _, l := range ls {
		total += gap + labelLead + lead*float64(len(p.lines("", 9, width, l.Text)))
	}
	if total > p.bottom-top-few {
		total = few
	}
	p.heading("Validation and limits", total)
	for _, l := range ls {
		p.y += gap
		p.room(labelLead + 2*lead)
		p.text("B", 10, labelLead, l.Label)
		p.text("", 9, lead, l.Text)
	}
}

func charge(start, end battery.Point) string {
	if start.Display == "" || end.Display == "" {
		return "Unresolved"
	}
	return start.Display + " - " + end.Display + "%"
}

// PDF renders the report. A sanitized copy also replaces the document dates with a fixed epoch.
func PDF(e store.Entry, sanitized bool) ([]byte, error) {
	p := newPage(e, sanitized)
	p.SetTitle("Packtrace battery report", false)
	if sanitized {
		p.SetCreationDate(time.Unix(0, 0).UTC())
		p.SetModificationDate(time.Unix(0, 0).UTC())
	}
	p.header(e)
	p.summary(e)
	p.conditions(e.Conditions(sanitized))
	c, t := e.End.Cells, e.End.Temps
	p.grid(e.End.CellSpread(), title{"Cell groups", "cell-group", c.Count,
		fmt.Sprintf("%.3f to %.3f V    /    %.0f mV spread", c.Min, c.Max, 1000*c.Span())})
	p.grid(e.End.TempSpread(), title{"Temperature sensors", "temperature", t.Count,
		fmt.Sprintf("%.2f to %.2f °C    /    %.2f K spread", t.Min, t.Max, t.Span())})
	p.quality(e)
	p.limits(e.Validation())
	p.number()
	var b bytes.Buffer
	err := p.Output(&b)
	return b.Bytes(), err
}
