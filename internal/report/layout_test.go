package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

const (
	pointsPerMM = 72 / 25.4
	a4Height    = 297.0
	leftEdge    = 14.0
	rightEdge   = 196.0
	tolerance   = 0.05
)

// box is a drawn text or a filled rectangle in mm from the top left corner. Rectangles have no text.
type box struct {
	left, top, right, bottom float64
	text                     string
	baseline                 float64
}

var (
	drawing = regexp.MustCompile(`BT /F(\w+) ([\d.]+) Tf ET` +
		`|BT ([\d.-]+) ([\d.-]+) Td \(((?:\\.|[^\\)])*)\) ?Tj ET` +
		`|([\d.-]+) ([\d.-]+) ([\d.-]+) ([\d.-]+) re f`)
	fontName   = regexp.MustCompile(`/F(\w{8,}) (\d+) 0 R`)
	unescape   = strings.NewReplacer(`\\`, `\`, `\(`, `(`, `\)`, `)`)
	pageNumber = regexp.MustCompile(`^Page (\d+) of (\d+)$`)
)

func number(t *testing.T, s []byte) float64 {
	t.Helper()
	v, err := strconv.ParseFloat(string(s), 64)
	if err != nil {
		t.Fatal(err)
	}
	return v / pointsPerMM
}

// boxes reads the positions of all texts and rectangles from the content stream of each page.
func boxes(t *testing.T, pdf []byte) (pages [][]box) {
	t.Helper()
	bold := map[string]string{}
	for _, m := range fontName.FindAllSubmatch(pdf, -1) {
		if bytes.Contains(pdf, fmt.Appendf(nil, "\n%s 0 obj\n<</Type /Font\n/BaseFont /Helvetica-Bold", m[2])) {
			bold[string(m[1])] = "B"
		}
	}
	ruler := fpdf.New("P", "mm", "A4", "")
	for _, stream := range streamPattern.FindAll(pdf, -1) {
		var page []box
		size := 0.0
		for _, d := range drawing.FindAllSubmatch(text(t, stream), -1) {
			switch {
			case d[1] != nil:
				size = number(t, d[2])
				ruler.SetFont("Helvetica", bold[string(d[1])], size*pointsPerMM)
			case d[3] != nil:
				s := unescape.Replace(string(d[5]))
				x, y := number(t, d[3]), a4Height-number(t, d[4])
				page = append(page, box{x, y - 0.72*size, x + ruler.GetStringWidth(s), y + 0.21*size, s, y})
			default:
				x, y := number(t, d[6]), a4Height-number(t, d[7])
				page = append(page, box{x, y, x + number(t, d[8]), y - number(t, d[9]), "", 0})
			}
		}
		if page != nil {
			pages = append(pages, page)
		}
	}
	return pages
}

// encloses reports whether b is a rectangle around the text o.
func (b box) encloses(o box) bool {
	return b.text == "" && o.text != "" && o.left >= b.left-tolerance && o.right <= b.right+tolerance &&
		o.top >= b.top-tolerance && o.bottom <= b.bottom+tolerance
}

func (b box) overlaps(o box) bool {
	return min(b.right, o.right)-max(b.left, o.left) > tolerance &&
		min(b.bottom, o.bottom)-max(b.top, o.top) > tolerance
}

// checkPage finds text beyond the margins, colliding content and lines that miss the common left edge.
func checkPage(t *testing.T, page []box) {
	t.Helper()
	for i, b := range page {
		if b.left < leftEdge-tolerance || b.right > rightEdge+tolerance || b.top < 10 || b.bottom > a4Height-8 {
			t.Errorf("outside the margins: %+v", b)
		}
		for _, o := range page[i+1:] {
			if b.overlaps(o) && !b.encloses(o) && !o.encloses(b) {
				t.Errorf("overlap: %+v and %+v", b, o)
			}
		}
	}
	checkLeftEdge(t, page)
}

// checkLeftEdge compares the first text of every line. Text in a filled rectangle has its own inset.
func checkLeftEdge(t *testing.T, page []box) {
	t.Helper()
	starts := map[int]box{}
	for _, b := range page {
		if b.text == "" || slices.ContainsFunc(page, func(o box) bool { return o.encloses(b) }) {
			continue
		}
		line := int(math.Round(100 * b.baseline))
		if first, ok := starts[line]; !ok || b.left < first.left {
			starts[line] = b
		}
	}
	for _, b := range starts {
		if math.Abs(b.left-leftEdge) > tolerance {
			t.Errorf("line starts at %.2f mm instead of %.2f mm: %q", b.left, leftEdge, b.text)
		}
	}
}

// split separates the texts of a page into its content and its footer, which starts with the page number.
func split(page []box) (body, footer []string) {
	for _, b := range page {
		switch {
		case b.text == "":
		case footer != nil || pageNumber.MatchString(b.text):
			footer = append(footer, b.text)
		default:
			body = append(body, b.text)
		}
	}
	return body, footer
}

func filled(n int) battery.Grid {
	g := battery.Grid{Values: make([]float64, n), Present: make([]bool, n), Count: n, Min: 3.7, Max: 3.7}
	for i := range n {
		g.Values[i], g.Present[i] = 3.7+float64(i%7)/1000, true
		g.Max = max(g.Max, g.Values[i])
	}
	return g
}

func entry(r battery.Report) store.Entry {
	return store.Entry{Alias: "VIN ending 7K9W", Name: "Weekend Anna", Report: r,
		Created: time.Date(2031, 5, 4, 3, 2, 1, 0, time.UTC)}
}

// longEntry has the longest name, many warnings and a validation text that needs more than one page.
func longEntry(t *testing.T) store.Entry {
	t.Helper()
	e := entry(analyze(t, "drive.csv"))
	e.Name = strings.Repeat("W", maxName)
	for i := range 40 {
		e.Excess = append(e.Excess, fmt.Sprintf("Warning %d %s", i, strings.Repeat("has a long (synthetic) text ", 9)))
	}
	e.Check = &battery.CrossCheck{Status: battery.Withheld}
	for i := range 60 {
		e.Check.Reasons = append(e.Check.Reasons, fmt.Sprintf("Reason %d %s", i, strings.Repeat("is long as well ", 14)))
	}
	return e
}

func legacyEntry(t *testing.T) store.Entry {
	t.Helper()
	const saved = `{"Kind":"Discharge","Start":{"Display":"90.0"},"End":{"Cells":{"Values":[3.8,3.9],"Count":2,` +
		`"Min":3.8,"Max":3.9},"Display":"10.0"},"Energy":"60.00","Drawn":61,"Returned":1}`
	var r battery.Report
	if err := json.Unmarshal([]byte(saved), &r); err != nil {
		t.Fatal(err)
	}
	return entry(r)
}

func largeEntry(t *testing.T) store.Entry {
	t.Helper()
	e := entry(analyze(t, "snapshot.txt"))
	e.Name, e.End.Cells = strings.Repeat("W", maxName), filled(192)
	return e
}

func TestPDFLayout(t *testing.T) {
	for name, c := range map[string]struct {
		e              store.Entry
		fewest, atMost int
	}{
		"snapshot":          {entry(analyze(t, "snapshot.txt")), 2, 2},
		"pair":              {entry(pair(t, "start.txt", "end.txt")), 1, 2},
		"recording":         {entry(analyze(t, "constant.csv")), 1, 1},
		"legacy":            {legacyEntry(t), 1, 2},
		"empty":             {store.Entry{}, 1, 1},
		"long":              {longEntry(t), 4, 12},
		"large":             {largeEntry(t), 2, 3},
		"unknown":           {unknownEntry(t), 3, 5},
		"all":               {fullEntry(t), 2, 2},
		"conflict":          {entry(pair(t, "conflict-start.txt", "conflict-end.txt")), 1, 2},
		unknownPair:         {unidentified(t, fixtures(t, "start.txt", "end.txt")...), 1, 1},
		"unknown recording": {unidentified(t, fixtures(t, "constant.csv")...), 1, 1},
		"readings only":     {noCounters(t), 1, 1},
		"few signals":       {fewSignals(t), 1, 1},
		"gaps":              {pack(slices.Repeat([]float64{3.7, 0, 3.78, 3.78}, 27)...), 1, 2},
	} {
		for _, sanitized := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/sanitized=%v", name, sanitized), func(t *testing.T) {
				b, err := PDF(c.e, sanitized)
				if err != nil {
					t.Fatal(err)
				}
				pages := boxes(t, b)
				if n := len(pages); n < c.fewest || n > c.atMost {
					t.Errorf("%d pages, want %d to %d", n, c.fewest, c.atMost)
				}
				for i, page := range pages {
					checkPage(t, page)
					if body, footer := split(page); len(body) == 0 || len(footer) == 0 ||
						footer[0] != fmt.Sprintf("Page %d of %d", i+1, len(pages)) {
						t.Errorf("page %d has no content or a wrong number: %q", i+1, footer)
					}
					if lowest := lowestLine(page); i+1 < len(pages) && lowest < a4Height*0.6 {
						t.Errorf("page %d ends at %.0f mm", i+1, lowest)
					}
				}
			})
		}
	}
}

func TestPDFFooter(t *testing.T) {
	e := entry(analyze(t, "snapshot.txt"))
	for _, name := range []string{e.Name, strings.Repeat("W", maxName)} {
		e.Name = name
		b, err := PDF(e, false)
		if err != nil {
			t.Fatal(err)
		}
		for i, page := range boxes(t, b) {
			_, footer := split(page)
			got := strings.ReplaceAll(strings.Join(footer, ""), " ", "")
			for _, want := range []string{name, e.Alias, "Imported " + e.Date()} {
				if !strings.Contains(got, strings.ReplaceAll(want, " ", "")) {
					t.Errorf("page %d: footer %q lacks %q", i+1, footer, want)
				}
			}
		}
	}
}

func TestPDFKeepsLongTexts(t *testing.T) {
	e := longEntry(t)
	b, err := PDF(e, false)
	if err != nil {
		t.Fatal(err)
	}
	var drawn []string
	for _, page := range boxes(t, b) {
		body, _ := split(page)
		drawn = append(drawn, body...)
	}
	all := squeeze(strings.Join(drawn, ""))
	for _, want := range slices.Concat([]string{e.Name, e.Alias}, e.Warnings(), e.Check.Reasons) {
		if !strings.Contains(all, squeeze(want)) {
			t.Errorf("missing or cut off: %q", want)
		}
	}
}

var deviation = regexp.MustCompile(`^(0|[+-][\d.]+)$`)

// tilesUnder counts the tiles with a reading and a deviation of each channel below the headings of one grid.
func tilesUnder(pages [][]box, name, unit string) (seen map[string]int, headings []string) {
	seen = map[string]int{}
	for _, page := range pages {
		body, _ := split(page)
		inside := false
		for i, s := range body {
			if strings.HasPrefix(s, "Cell groups") || strings.HasPrefix(s, "Temperature sensors") {
				if inside = strings.HasPrefix(s, name); inside {
					headings = append(headings, s)
				}
			}
			if inside && i+2 < len(body) && strings.HasSuffix(body[i+1], unit) && deviation.MatchString(body[i+2]) {
				seen[s]++
			}
		}
	}
	return seen, headings
}

// sparse has every third channel missing and no declared count.
func sparse(n int) battery.Grid {
	g := filled(n)
	g.Open = true
	for i := 1; i < n-1; i += 3 {
		g.Values[i], g.Present[i] = 0, false
		g.Count--
	}
	return g
}

func unknownEntry(t *testing.T) store.Entry {
	t.Helper()
	e := entry(analyze(t, "snapshot.txt"))
	e.Profile = battery.Profile{Mapping: battery.Shipped.Mappings[0].Ref, Provenance: battery.Unidentified}
	e.End.Cells, e.End.Temps = sparse(400), sparse(290)
	return e
}

func TestPDFUnknownVehicleGrid(t *testing.T) {
	e := unknownEntry(t)
	for _, sanitized := range []bool{false, true} {
		b, err := PDF(e, sanitized)
		if err != nil {
			t.Fatal(err)
		}
		pages := boxes(t, b)
		checkOpenGrid(t, pages, "Cell groups", " V", e.End.Cells)
		checkOpenGrid(t, pages, "Temperature sensors", " \xb0C", e.End.Temps)
	}
}

func checkOpenGrid(t *testing.T, pages [][]box, name, unit string, g battery.Grid) {
	t.Helper()
	seen, headings := tilesUnder(pages, name, unit)
	for i, present := range g.Present {
		if n := seen[fmt.Sprintf("%02d", i+1)]; n > 1 || (n == 1) != present {
			t.Errorf("%s: channel %d drawn %d times", name, i+1, n)
		}
	}
	first := fmt.Sprintf("%s    /    %d in the export", name, g.Count)
	if len(headings) < 2 || headings[0] != first {
		t.Fatalf("headings %q, want %q and a continuation", headings, first)
	}
	for _, h := range headings[1:] {
		if h != name+"    /    continued" {
			t.Errorf("continuation %q", h)
		}
	}
}

func TestPDFGridAcrossPages(t *testing.T) {
	b, err := PDF(largeEntry(t), false)
	if err != nil {
		t.Fatal(err)
	}
	seen, headings := tilesUnder(boxes(t, b), "Cell groups", " V")
	if len(headings) != 2 || !strings.HasSuffix(headings[1], "continued") {
		t.Errorf("headings of the cell grid: %q", headings)
	}
	for i := range 192 {
		if n := seen[fmt.Sprintf("%02d", i+1)]; n != 1 {
			t.Errorf("group %d drawn %d times under a cell heading", i+1, n)
		}
	}
}

func TestPDFMissingChannels(t *testing.T) {
	s := render(t, analyze(t, "constant.csv"))
	for _, want := range []string{"This export has no usable cell-group channels.",
		"This export has no usable temperature channels."} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, bad := range []string{"0 of 96", "0 of 24", "deviation from the average"} {
		if strings.Contains(s, bad) {
			t.Errorf("shows %q without channels", bad)
		}
	}
}

func TestPDFDegreeSign(t *testing.T) {
	s := render(t, analyze(t, "snapshot.txt"))
	if !strings.Contains(s, "22.00 \xb0C)") || !strings.Contains(s, "24.20 \xb0C    /    2.20 \xb0C spread") {
		t.Error("temperatures lack the degree sign")
	}
	if regexp.MustCompile(`\d C\b`).MatchString(s) {
		t.Error("temperature unit without degree sign")
	}
}
