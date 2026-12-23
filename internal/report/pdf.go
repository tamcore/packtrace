// Package report generates self-contained A4 reports without a browser or external assets.
package report

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

// page omits vehicle identifiers, dates and mileage when sanitized is set.
type page struct {
	*fpdf.Fpdf
	sanitized bool
}

func (p page) label(x, y, size float64, s string) {
	p.SetFont("Helvetica", "", size)
	p.Text(x, y, s)
}

func (p page) title(x, y, size float64, s string) {
	p.SetFont("Helvetica", "B", size)
	p.Text(x, y, s)
}

func (p page) metric(x float64, name, val string) {
	p.label(x, 48, 8, name)
	p.title(x, 58, 14, val)
}

func metricText(s, unit string) string {
	if s == "" {
		return "Unavailable"
	}
	return s + unit
}

func (p page) header(e store.Entry, ref *battery.Reference) {
	p.SetTextColor(10, 55, 61)
	p.title(14, 15, 10, "PACKTRACE    /    BATTERY REPORT")
	heading, note := latin1(e.Label()+"   /   "+e.Alias), "Owner report  /  Import time shown"
	if p.sanitized {
		// The user-given name can hold a date or a person, so only the kind stays.
		heading, note = e.Kind, "Sanitized copy  /  Name, vehicle identifiers, dates and mileage omitted"
	} else {
		p.label(140, 15, 9, e.Date())
	}
	size := 21.0
	for p.GetStringWidth(heading)*size/9 > 182 {
		size--
	}
	p.title(14, 28, size, heading)
	p.label(14, 35, 9, note+"  /  No independent certification or verified state of health")
	p.SetFillColor(16, 65, 68)
	p.Rect(14, 40, 182, 24, "F")
	p.SetTextColor(255, 255, 255)
	if e.Start == nil {
		p.metric(18, "GATEWAY MAXIMUM", metricText(e.End.Maximum, " kWh"))
		p.metric(82, "RELATIVE TO REFERENCE", or(e.Benchmark(ref).Percent(), "No benchmark"))
		p.metric(143, "PACK VOLTAGE", metricText(e.End.Voltage, " V"))
	} else {
		p.metric(18, "NET PACK ENERGY", e.Energy+" kWh")
		p.metric(82, "DISPLAYED CHARGE", charge(*e.Start, e.End))
		p.metric(143, "PROJECTION", metricText(e.Projected, " kWh"))
	}
	p.SetTextColor(10, 55, 61)
}

func (p page) details(e store.Entry) {
	if e.Start == nil {
		p.label(14, 72, 10, "Relative figures need an attributed new-pack reference. Page 2 explains the limits.")
		charge := "Displayed charge: " + metricText(e.End.Display, "%")
		if !p.sanitized {
			charge = "Odometer: " + metricText(e.End.Distance, " km") + "     /     " + charge
		}
		p.label(14, 79, 10, charge)
	} else {
		p.label(14, 72, 10, fmt.Sprintf("Pack output %.2f kWh    /    Pack input %.2f kWh    /    Net %s kWh (%s)",
			e.Drawn, e.Returned, e.Energy, e.Kind))
		p.label(14, 79, 10, "Projection assumes equal energy per displayed percentage point. It excludes any hidden reserve.")
	}
	p.grid(e.End.Cells, 88, true)
	p.grid(e.End.Temps, 185, false)
	p.title(14, 221, 12, "Data quality")
	w := e.Warnings()
	if len(w) == 0 {
		w = []string{"No automated flags. Verify the readings and test conditions before drawing conclusions."}
	}
	for i, s := range w {
		p.label(14, 228+float64(i)*6, 9, s)
	}
	p.label(14, 277, 8, "Final readings. Darker cells indicate higher values within the scan. Dashes mark missing data.")
	p.label(14, 283, 8, "Compare similar temperatures and charge intervals. Check original readings for sensor errors.")
}

func (p page) grid(g battery.Grid, y float64, cells bool) {
	name, unit := "Temperature sensors", " C"
	if cells {
		name, unit = "Cell groups", " V"
	}
	p.title(14, y, 12, fmt.Sprintf("%s    /    %d of %d", name, g.Count, len(g.Values)))
	if g.Count == 0 {
		p.label(14, y+9, 10, "No individual channels in this export.")
		return
	}
	bounds := fmt.Sprintf("%.2f to %.2f C    /    %.2f C spread", g.Min, g.Max, g.Span())
	if cells {
		bounds = fmt.Sprintf("%.3f to %.3f V    /    %.0f mV spread", g.Min, g.Max, 1000*g.Span())
	}
	p.label(116, y, 9, bounds)
	for i, v := range g.Values {
		x, top := 14+float64(i%12)*15.2, y+4+float64(i/12)*10.7
		p.SetFillColor(239, 239, 235)
		value := "-"
		if i < len(g.Present) && g.Present[i] {
			intensity := int(100 * (v - g.Min) / max(0.001, g.Span()))
			p.SetFillColor(217-intensity, 244-intensity/3, 237-intensity/2)
			value = fmt.Sprintf("%.2f%s", v, unit)
			if cells {
				value = fmt.Sprintf("%.3f V", v)
			}
		}
		p.Rect(x, top, 14.7, 10, "F")
		p.label(x+1.2, top+3.4, 6.6, fmt.Sprintf("%02d", i+1))
		p.title(x+1.2, top+8, 8.2, value)
	}
}

// PDF renders the report. A sanitized copy also replaces the document dates with a fixed epoch.
func PDF(e store.Entry, sanitized bool, ref *battery.Reference) ([]byte, error) {
	p := page{fpdf.New("P", "mm", "A4", ""), sanitized}
	p.SetTitle("Packtrace battery report", false)
	if sanitized {
		p.SetCreationDate(time.Unix(0, 0).UTC())
		p.SetModificationDate(time.Unix(0, 0).UTC())
	}
	p.AddPage()
	p.header(e, ref)
	p.details(e)
	p.limits(e.Validation(ref))
	var b bytes.Buffer
	err := p.Output(&b)
	return b.Bytes(), err
}

func or(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func charge(start, end battery.Point) string {
	if start.Display == "" || end.Display == "" {
		return "Unresolved"
	}
	return start.Display + " - " + end.Display + "%"
}

var ascii = strings.NewReplacer("→", "->", "−", "-", "–", "-", "—", "-")

// limits prints the validation statements on their own page in the same wording as the HTML report.
func (p page) limits(ls []battery.Line) {
	tr := p.UnicodeTranslatorFromDescriptor("")
	p.AddPage()
	p.title(14, 20, 14, "Validation and limits")
	p.SetXY(14, 28)
	for _, l := range ls {
		p.SetFont("Helvetica", "B", 10)
		p.MultiCell(182, 6, tr(l.Label), "", "L", false)
		p.SetFont("Helvetica", "", 9)
		p.MultiCell(182, 5, tr(ascii.Replace(l.Text)), "", "L", false)
		p.Ln(3)
	}
}
