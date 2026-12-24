package report

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

// pack has no declared temperature count and the given cell readings. Zero marks a missing group.
func pack(vs ...float64) store.Entry {
	g := battery.Grid{Values: vs, Present: make([]bool, len(vs)), Min: 5}
	for i, v := range vs {
		if v > 0 {
			g.Present[i], g.Count, g.Min, g.Max = true, g.Count+1, min(g.Min, v), max(g.Max, v)
		}
	}
	e := entry(battery.Report{Kind: "Snapshot", End: battery.Point{Cells: g, Temps: battery.Grid{
		Values: []float64{0, 1.5, 4}, Present: []bool{true, true, true}, Count: 3, Max: 4}}})
	e.Profile.Variant = battery.Shipped.Default // a total needs a profile that declares it
	return e
}

func squeeze(s string) string { return strings.ReplaceAll(s, " ", "") }

func bodyText(t *testing.T, e store.Entry, sanitized bool) string {
	t.Helper()
	b, err := PDF(e, sanitized)
	if err != nil {
		t.Fatal(err)
	}
	var drawn []string
	for _, page := range boxes(t, b) {
		body, _ := split(page)
		drawn = append(drawn, body...)
	}
	return squeeze(strings.Join(drawn, ""))
}

func TestPDFStatistics(t *testing.T) {
	low := slices.Repeat([]float64{3.781}, 96)
	low[16] = 3.702
	for tile, e := range map[string]store.Entry{
		"17 3.702 V -78": pack(low...),
		"04 3.780 V +53": pack(3.7, 3.7, 0, 3.78),
		"60 3.703 V 0":   unknownEntry(t),
	} {
		p, cells, temps := newPage(e, false), e.End.CellSpread(), e.End.TempSpread()
		want := slices.Concat([]string{tile}, cells.Notes(), temps.Notes())
		for _, l := range slices.Concat(cells.Lines(), temps.Lines()) {
			want = append(want, l.Label+": "+l.Text)
		}
		for _, l := range slices.Concat(cells.Legend(), temps.Legend()) {
			want = append(want, l.Text)
		}
		for _, sanitized := range []bool{false, true} {
			all := bodyText(t, e, sanitized)
			for _, s := range want {
				if !strings.Contains(all, squeeze(p.encode(ascii.Replace(s)))) {
					t.Errorf("sanitized=%v: missing %q", sanitized, s)
				}
			}
		}
	}
}

func TestPDFShowsTemperatureDifferencesInCelsius(t *testing.T) {
	e := pack(slices.Repeat([]float64{3.78}, 96)...)
	sensors := slices.Repeat([]float64{20, 22, 24}, 120)
	e.End.Temps = battery.Grid{Values: sensors, Present: slices.Repeat([]bool{true}, len(sensors)), Count: len(sensors),
		Min: 20, Max: 24}
	for _, sanitized := range []bool{false, true} {
		text := bodyText(t, e, sanitized)
		for _, want := range []string{"24.00 \xb0C / 4.00 \xb0C spread", "2.0 \xb0C below the average",
			"2.0 \xb0C above the average", "Temperature sensors / continued", "from the average in \xb0C:",
			"rounded to 1 \xb0C.", "The spread is 4.00 \xb0C."} {
			if !strings.Contains(text, squeeze(want)) {
				t.Errorf("sanitized=%v: missing %q", sanitized, want)
			}
		}
		if s := regexp.MustCompile(`(\.\d+|roundedto1|averagein)K`).FindString(text); s != "" {
			t.Errorf("sanitized=%v: temperature difference in kelvin: %q", sanitized, s)
		}
	}
}

func TestPDFKeepsNotesWithTheirGrid(t *testing.T) {
	for n := 60; n <= 240; n += 6 {
		readings := slices.Repeat([]float64{3.78}, n)
		readings[3] = 0
		e := pack(readings...)
		b, err := PDF(e, false)
		if err != nil {
			t.Fatal(err)
		}
		notes := slices.Concat(e.End.CellSpread().Notes(), e.End.TempSpread().Notes())
		for i, page := range boxes(t, b) {
			if body, _ := split(page); slices.Contains(notes, body[0]) {
				t.Errorf("%d groups: page %d starts with the note %q", n, i+1, body[0])
			}
			checkPage(t, page)
		}
	}
}

// listed expands the numbers and ranges that follow the deviation in a statistics line.
func listed(t *testing.T, text, label string) (ids []int) {
	t.Helper()
	m := regexp.MustCompile(label + `:\d+groups[^:]*average:([\d,–]+)`).FindStringSubmatch(
		strings.ReplaceAll(text, "\x96", "–"))
	if m == nil {
		t.Fatalf("no list after %q", label)
	}
	for part := range strings.SplitSeq(m[1], ",") {
		from, to, ranged := strings.Cut(part, "–")
		if !ranged {
			to = from
		}
		first, err := strconv.Atoi(from)
		last, err2 := strconv.Atoi(to)
		if err != nil || err2 != nil {
			t.Fatal(part, err, err2)
		}
		for ; first <= last; first++ {
			ids = append(ids, first)
		}
	}
	return ids
}

func TestPDFNamesEveryTiedGroup(t *testing.T) {
	for name, c := range map[string]struct {
		pattern []float64
		repeat  int
	}{
		"six apart": {[]float64{3.7, 3.71, 3.78}, 6}, "gaps": {[]float64{3.7, 3.7, 3.7, 0, 3.78, 3.78}, 24},
		"beyond a page": {[]float64{3.7, 3.78}, 499},
	} {
		e := pack(slices.Repeat(c.pattern, c.repeat)...)
		for _, sanitized := range []bool{false, true} {
			b, err := PDF(e, sanitized)
			if err != nil {
				t.Fatal(err)
			}
			for _, page := range boxes(t, b) {
				checkPage(t, page)
			}
			text, s := bodyText(t, e, sanitized), e.End.CellSpread()
			for label, want := range map[string][]int{"Lowest": s.Low.Channels, "Highest": s.High.Channels} {
				if got := listed(t, text, label); !slices.Equal(got, want) {
					t.Errorf("%s sanitized=%v: %s names %v, want %v", name, sanitized, label, got, want)
				}
			}
		}
	}
	all := bodyText(t, pack(slices.Repeat([]float64{3.78}, 96)...), true)
	if got := listed(t, all, "Lowestandhighest"); len(got) != 96 {
		t.Errorf("all equal: %v", got)
	}
}

// A known vehicle can lack a declared count too. Group 18 is missing in the export.
func TestPDFVariantWithoutDeclaredCount(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/snapshot.txt")
	if err != nil {
		t.Fatal(err)
	}
	g := battery.Shipped
	g.Variants = slices.Clone(g.Variants)
	g.Variants[0].CellGroups, g.Variants[0].TempSensors = nil, nil
	p, err := g.Apply(g.Variants[0].Ref, battery.ByDefault)
	if err != nil {
		t.Fatal(err)
	}
	r, err := g.Analyze([]string{string(raw)}, p)
	if err != nil {
		t.Fatal(err)
	}
	for _, sanitized := range []bool{false, true} {
		text := bodyText(t, store.Entry{Report: r, Profile: p}, sanitized)
		for _, want := range []string{"Cell groups / 93 in the export", "Temperature sensors / 24 in the export",
			"no declared number of groups", "93 groups", "A dash marks a number"} {
			if !strings.Contains(text, squeeze(want)) {
				t.Errorf("sanitized=%v: missing %q", sanitized, want)
			}
		}
		if strings.Contains(text, "93of") || strings.Contains(text, "ofthepositions") {
			t.Error("states an expected count")
		}
	}
}

func TestPDFUsesHTMLColors(t *testing.T) {
	css, err := os.ReadFile("../ui/app.css")
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range palette {
		if rule := fmt.Sprintf(".s%d{color:%s;background:%s}", i, c.text, c.fill); !strings.Contains(string(css), rule) {
			t.Errorf("app.css lacks %s", rule)
		}
	}
}
