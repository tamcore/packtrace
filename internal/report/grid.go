package report

import (
	"fmt"
	"strconv"

	"github.com/tamcore/packtrace/internal/battery"
)

const (
	columns   = 12
	tilePitch = 15.2
	rowHeight = 10.7
	statLead  = 4.8
	bandWidth = 26.0
	bandLead  = 7.0
	noteLead  = 4.0
)

const ink = "#142f32"

type shade struct{ text, fill string }

// palette holds the tile colors s0 to s6 of app.css.
var palette = [2*battery.MaxShade + 1]shade{
	{"#ffffff", "#1d5c94"}, {ink, "#7fb2dc"}, {ink, "#c4ddf0"}, {ink, "#e3e7e6"},
	{ink, "#f8d9b0"}, {ink, "#eea04f"}, {"#ffffff", "#94460f"},
}

var missing = shade{ink, "#f7f7f4"}

func rgb(hex string) (r, g, b int) {
	n, _ := strconv.ParseUint(hex[1:], 16, 32) // only the constants above
	return int(n >> 16), int(n >> 8 & 255), int(n & 255)
}

func (p *page) shaded(c shade, x, y, w, h float64) {
	p.SetFillColor(rgb(c.fill))
	p.SetTextColor(rgb(c.text))
	p.Rect(x, y, w, h, "F")
}

type title struct {
	name, kind string
	count      int
	bounds     string
}

func (p *page) grid(s battery.Spread, t title) {
	if t.count == 0 {
		p.y++
		p.text("", 10, 5.5, "This export has no usable "+t.kind+" channels.")
		return
	}
	tail := 0.0
	for _, n := range s.Notes() {
		tail += noteLead * float64(len(p.lines("", 8, width, n)))
	}
	p.stats(s, t, statLead+bandLead+4+2*rowHeight+tail)
	p.y += 4
	for i, c := range s.Tiles {
		if i%columns == 0 && i > 0 {
			p.y += rowHeight
			need := rowHeight
			if len(s.Tiles)-i <= columns {
				need += tail
			}
			if p.room(need) {
				p.heading(t.name+"    /    continued", need)
				p.y += 4
			}
		}
		p.tile(c, s.Unit, left+float64(i%columns)*tilePitch)
	}
	p.y += rowHeight
	for _, n := range s.Notes() {
		p.text("", 8, noteLead, n)
	}
}

// stats writes the heading, the statistics and the legend and keeps them with the next keep mm.
// Only long lists of tied channels may continue on the next page.
func (p *page) stats(s battery.Spread, t title, keep float64) {
	const fewLines = 8
	count := fmt.Sprintf("%d of %d", t.count, len(s.Tiles))
	if s.Open {
		count = fmt.Sprintf("%d in the export", t.count)
	}
	total := 0
	for _, l := range s.Lines() {
		total += len(p.lines("", 9, width, l.Label+": "+l.Text))
	}
	p.heading(t.name+"    /    "+count, statLead*float64(min(total, fewLines))+keep)
	p.put(116, p.y, "", 9, t.bounds)
	first := p.PageNo()
	for _, l := range s.Lines() {
		p.text("", 9, statLead, l.Label+": "+l.Text)
	}
	if p.room(keep) || p.PageNo() != first {
		p.heading(t.name+"    /    continued", keep)
	}
	if s.Count > 0 {
		p.legend(s)
	}
}

func (p *page) legend(s battery.Spread) {
	p.text("", 9, statLead, "Colors and signed numbers show the deviation from the average in "+s.Diff+":")
	for i, b := range s.Legend() {
		x := left + float64(i)*bandWidth
		p.shaded(palette[b.Shade+battery.MaxShade], x, p.y+2, bandWidth-0.5, bandLead-2)
		p.put(x+1.2, p.y+5.5, "", 8, b.Text)
	}
	p.SetTextColor(10, 55, 61)
	p.y += bandLead
}

func (p *page) tile(c battery.Tile, unit string, x float64) {
	const w, inset = 14.7, 1.2
	color, value := missing, "-"
	if c.Present {
		color, value = palette[c.Shade+battery.MaxShade], c.Value+" "+unit
	}
	p.shaded(color, x, p.y, w, 10)
	p.put(x+inset, p.y+3.4, "", 6.6, fmt.Sprintf("%02d", c.ID))
	p.put(x+inset, p.y+8, "B", 8.2, value)
	if c.Present {
		p.SetFont("Helvetica", "", 6.6)
		p.put(x+w-inset-p.GetStringWidth(ascii.Replace(c.Deviation)), p.y+3.4, "", 6.6, c.Deviation)
	}
	p.SetTextColor(10, 55, 61)
}
