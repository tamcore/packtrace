package ui

import (
	"fmt"
	"html"
	"math"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

func grid(vs ...float64) battery.Grid {
	g := battery.Grid{Values: vs, Present: make([]bool, len(vs)), Min: vs[0], Max: vs[0]}
	for i, v := range vs {
		if v != 0 {
			g.Present[i] = true
			g.Count++
			g.Min, g.Max = min(g.Min, v), max(g.Max, v)
		}
	}
	return g
}

func render(t *testing.T, p battery.Point) string {
	t.Helper()
	w := httptest.NewRecorder()
	known := battery.Profile{Variant: battery.Shipped.Default} // a total needs a profile that declares it
	v := View{Suffix: "0001", Entry: &store.Entry{Kind: "Snapshot", End: p, Profile: known}}
	if err := Render(w, New(), v, 200); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	return html.UnescapeString(w.Body.String())
}

func TestChannelStatistics(t *testing.T) {
	p := battery.Point{Cells: grid(3.8, 3.72, 0, 3.8), Temps: grid(21.5, 25)}
	body := render(t, p)
	for _, s := range []battery.Spread{p.CellSpread(), p.TempSpread()} {
		for _, l := range s.Lines() {
			if !strings.Contains(body, "<dt>"+l.Label+"</dt><dd>"+l.Text+"</dd>") {
				t.Errorf("missing %+v", l)
			}
		}
		for _, n := range s.Notes() {
			if !strings.Contains(body, n) {
				t.Errorf("missing %q", n)
			}
		}
		for _, b := range s.Legend() {
			if !strings.Contains(body, fmt.Sprintf(`<li class="s%d">%s</li>`, b.Shade+3, b.Text)) {
				t.Errorf("legend lacks %+v", b)
			}
		}
	}
	for _, want := range []string{
		`<div class="s0"><span>02 ▼</span>3.720<span>−53</span></div>`,
		`<div class="s5"><span>01 ▲</span>3.800<span>+27</span></div>`,
		`<div class="missing"><span>03</span>–<span></span></div>`,
		`<div class="s4"><span>02 ▲</span>25.00<span>+1.8</span></div>`,
		"3 of 4", "2 of 2",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, bad := range []string{"style=", "Darker", "of 96", "of 24"} {
		if strings.Contains(body, bad) {
			t.Errorf("page contains %q", bad)
		}
	}
}

func TestReadingsHaveATable(t *testing.T) {
	cells := make([]float64, 101)
	cells[1], cells[4], cells[100] = 3.7, 3.7, 3.8
	body := render(t, battery.Point{Cells: grid(cells...), Temps: grid(-1.5, 0.5, 0)})
	for _, want := range []string{
		"<summary>All group readings as a table</summary>", "<summary>All sensor readings as a table</summary>",
		`<tr><th scope="row">1</th><td colspan="2">No reading</td></tr>`,
		`<tr><th scope="row">5</th><td>3.700 V</td><td>−33 mV, lowest</td></tr>`,
		`<tr><th scope="row">101</th><td>3.800 V</td><td>+67 mV, highest</td></tr>`,
		`<tr><th scope="row">1</th><td>−1.50 °C</td><td>−1.0 °C, lowest</td></tr>`,
		`<tr><th scope="row">2</th><td>0.50 °C</td><td>+1.0 °C, highest</td></tr>`, "-1.50 – 0.50 °C · 2.00 °C spread",
		"<dt>No reading</dt><dd>Groups 1, 3, 4, 6–100</dd>", "<dt>No reading</dt><dd>Sensor 3</dd>",
		"from the average of the available groups in mV", "from the average of the available sensors in °C",
		`<div class="grid" aria-hidden="true">`, "<span>05 ▼</span>3.700", "<span>101 ▲</span>3.800",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	if n := strings.Count(body, `<th scope="row">`); n != 104 {
		t.Errorf("%d rows", n)
	}
	if s := regexp.MustCompile(`(\d|in) K\b`).FindString(body); s != "" {
		t.Errorf("temperature difference in kelvin: %q", s)
	}
	if strings.Contains(body, "0.000 V") {
		t.Error("a missing reading became zero")
	}
}

func TestEveryTiedGroupIsNamed(t *testing.T) {
	low := battery.Point{Cells: grid(3.7, 3.7, 3.7, 0, 3.7, 3.78, 3.7, 3.7)}
	want := "6 groups at 3.700 V, 11 mV below the average: 1–3, 5, 7, 8</dd>"
	if !strings.Contains(render(t, low), want) {
		t.Errorf("missing %q", want)
	}
}

func TestUndeclaredCountIsNotStated(t *testing.T) {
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
	body := render(t, r.End)
	for _, want := range []string{"<em>93</em>", "<em>24</em>", "no declared number of groups",
		"no declared number of sensors", "across 93 groups", "A dash marks a number",
		`<div class="missing"><span>18</span>`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(body, "93 of") || strings.Contains(body, "of the positions") {
		t.Error("states an expected count")
	}
}

func TestNoStatisticsWithoutReadings(t *testing.T) {
	body := render(t, battery.Point{Cells: battery.Grid{Values: []float64{3.7}, Count: 1, Min: 3.7, Max: 3.7}})
	if strings.Contains(body, "Lowest") || strings.Contains(body, `class="legend"`) {
		t.Error("statistics without a present channel")
	}
}

var (
	tileRule  = regexp.MustCompile(`\.s(\d)\{color:(#\w{6});background:(#\w{6})\}`)
	hexDigits = regexp.MustCompile(`\w\w`)
)

func luminance(t *testing.T, color string) float64 {
	t.Helper()
	sum := 0.0
	for i, part := range hexDigits.FindAllString(color[1:], -1) {
		n, err := strconv.ParseUint(part, 16, 8)
		if err != nil {
			t.Fatal(err)
		}
		c := float64(n) / 255
		if c <= 0.04045 {
			c /= 12.92
		} else {
			c = math.Pow((c+0.055)/1.055, 2.4)
		}
		sum += c * []float64{0.2126, 0.7152, 0.0722}[i]
	}
	return sum
}

// A browser skips broken CSS without an error, so a leftover of a merge would show only on the page.
func TestAssetsHaveNoConflictMarkers(t *testing.T) {
	marker := regexp.MustCompile(`(?m)^(<{7}|>{7}) .*`)
	for _, kind := range []string{"*.css", "*.js", "*.html"} {
		files, err := filepath.Glob(kind)
		if err != nil || len(files) == 0 {
			t.Fatal(kind, files, err)
		}
		for _, name := range files {
			b, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if found := marker.Find(b); found != nil {
				t.Errorf("%s: %s", name, found)
			}
		}
	}
}

// The tile colors are the same in both themes, so one check covers both.
func TestTileContrast(t *testing.T) {
	rules := tileRule.FindAllStringSubmatch(stylesheet, -1)
	if len(rules) != 2*battery.MaxShade+1 {
		t.Fatalf("%d tile rules", len(rules))
	}
	for _, r := range rules {
		a, b := luminance(t, r[2]), luminance(t, r[3])
		if ratio := (max(a, b) + 0.05) / (min(a, b) + 0.05); ratio < 4.5 {
			t.Errorf("shade %s has a contrast of %.2f", r[1], ratio)
		}
	}
}
