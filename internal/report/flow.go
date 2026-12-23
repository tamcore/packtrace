package report

import (
	"fmt"
	"strings"

	"github.com/go-pdf/fpdf"
	"github.com/tamcore/packtrace/internal/store"
)

// Page geometry in mm.
const (
	left       = 14.0
	width      = 182.0
	top        = 14.0
	footerY    = 287.0 // baseline of the last footer line
	footerLead = 4.0
	footerSize = 8.0
	footerText = 150.0 // leaves room for the page number on the right
)

// ascii replaces the characters that the built-in fonts lack.
var ascii = strings.NewReplacer("→", "->", "−", "-")

// page is a document with a cursor. Content moves y down and continues on a new page at bottom.
// It omits vehicle identifiers, dates and mileage when sanitized is set.
type page struct {
	*fpdf.Fpdf
	sanitized bool
	encode    func(string) string
	footer    string
	y, bottom float64 // y is the last baseline or the lower edge of the last box
}

func newPage(e store.Entry, sanitized bool) *page {
	p := &page{Fpdf: fpdf.New("P", "mm", "A4", ""), sanitized: sanitized}
	p.encode = p.UnicodeTranslatorFromDescriptor("")
	p.SetCellMargin(0)
	p.footer = e.Label() + "   /   " + e.Alias + "   /   Imported " + e.Date()
	if sanitized {
		// The user-given name can hold a date or a person, so only the kind stays.
		p.footer = e.Kind + "   /   Sanitized copy"
	}
	p.bottom = footerY - footerLead*float64(len(p.lines("", footerSize, footerText, p.footer))) - 2
	p.next()
	return p
}

func (p *page) next() {
	p.AddPage()
	p.y = top
}

// room starts a new page unless h mm are free. It reports whether it did.
func (p *page) room(h float64) bool {
	if p.y <= top || p.y+h <= p.bottom {
		return false
	}
	p.next()
	return true
}

func (p *page) put(x, y float64, style string, size float64, s string) {
	p.SetFont("Helvetica", style, size)
	p.Text(x, y, p.encode(ascii.Replace(s)))
}

// lines wraps s to w mm. The result is encoded for the built-in fonts.
func (p *page) lines(style string, size, w float64, s string) []string {
	p.SetFont("Helvetica", style, size)
	split := p.SplitLines([]byte(p.encode(ascii.Replace(s))), w)
	out := make([]string, len(split))
	for i, l := range split {
		out[i] = strings.TrimSpace(string(l))
	}
	return out
}

// text writes a paragraph from the left edge with lead mm between its lines.
func (p *page) text(style string, size, lead float64, s string) {
	for _, l := range p.lines(style, size, width, s) {
		p.room(lead)
		p.y += lead
		p.Text(left, p.y, l)
	}
}

// heading starts a section and keeps it together with the next keep mm.
func (p *page) heading(s string, keep float64) {
	const gap, lead = 4.0, 6.0
	if !p.room(gap+lead+keep) && p.y > top {
		p.y += gap
	}
	p.text("B", 12, lead, s)
}

// number draws the footer of every page once the total is known.
func (p *page) number() {
	info, total := p.lines("", footerSize, footerText, p.footer), p.PageCount()
	first := footerY - footerLead*float64(len(info)-1)
	for i := range total {
		p.SetPage(i + 1)
		p.SetFont("Helvetica", "", footerSize)
		s := fmt.Sprintf("Page %d of %d", i+1, total)
		p.Text(left+width-p.GetStringWidth(s), first, s)
		for j, l := range info {
			p.Text(left, first+footerLead*float64(j), l)
		}
	}
}
