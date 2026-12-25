package ui

import (
	"cmp"
	_ "embed"
	"fmt"
	"iter"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

//go:embed trend.html
var trend string

// maxCharts limits the charge windows and the sets of comparable cell readings of one group. The table holds all.
const maxCharts = 6

const maxTests = 200

// TrendPage compares the reports of one vehicle. Shown and Total count its reports.
type TrendPage struct {
	Distance     bool // the axis is the odometer instead of the capture time
	Groups       []TrendGroup
	Selected     *battery.Row
	Shown, Total int
	// Tests are the entries of the user. Tested holds their charts, apart from those of the reports.
	Tests     []battery.TestRow
	Tested    []Chart
	TestTotal int
	// TestHidden counts the charts beyond the limit.
	TestHidden int
	TestGuide  Guide
}

// TrendGroup is a group with the charts that have at least two points on the axis.
type TrendGroup struct {
	battery.Group
	Charts []Chart
	Sparse []Chart // series with too few points for a chart
	Single int     // charge windows with one report
	Hidden int     // charge windows beyond the limit
	Guide  Guide
}

// Sets returns the sets of comparable cell readings within the limit.
func (g TrendGroup) Sets() []battery.LowSet { return g.Lows[:min(maxCharts, len(g.Lows))] }

func (g TrendGroup) HiddenSets() int { return len(g.Lows) - len(g.Sets()) }

func (g *TrendGroup) add(c Chart) {
	isWindow := c.Figure == battery.Energy
	windows := 0
	for _, o := range slices.Concat(g.Charts, g.Sparse) {
		if o.Figure == battery.Energy {
			windows++
		}
	}
	switch {
	case isWindow && len(c.Points) == 1:
		g.Single++
	case isWindow && windows == maxCharts:
		g.Hidden++
	case len(c.Dots) < 2:
		g.Sparse = append(g.Sparse, c)
	default:
		g.Charts = append(g.Charts, c)
	}
}

// Chart is a series on an axis. Dots are never joined.
type Chart struct {
	battery.Series
	Dots    []Dot
	X, Y    []Tick
	Missing int // points without a place on the axis
	// Distance says which axis is used.
	Distance bool
}

// Dot is a value in the chart. X is a percentage of the width, so that text and marks keep their size.
type Dot struct {
	ID, Href, X, Title string
	Y                  float64
	On                 bool
}

type Tick struct {
	Label, X, Anchor string
	Y                float64
}

// The plot area in pixels and in percent of the width.
const (
	plotTop, plotBottom = 18.0, 160.0
	plotLeft, plotRight = 14.0, 94.0
)

var marks = map[battery.Figure]string{
	battery.Gateway:    "M-6 0a6 6 0 1 0 12 0a6 6 0 1 0-12 0z",
	battery.Energy:     "M-5.5-5.5h11v11h-11z",
	battery.Projection: "M0-7L7 5.5H-7z",
	battery.Entered:    "M0-7.5L7 0 0 7.5-7 0z",
}

// Figures names the columns of the table.
func (TrendPage) Figures() []battery.Figure {
	return []battery.Figure{battery.Gateway, battery.Energy, battery.Projection, battery.Lowest}
}

// FromZero reports whether the vertical axis starts at zero.
func (c Chart) FromZero() bool { return len(c.Y) > 0 && c.Y[0].Label == "0" }

// Mark is the shape of the figure.
func (c Chart) Mark() string { return marks[c.Figure] }

// Named states the number of points and how many of them have a place on the axis.
func (c Chart) Named() string {
	n, noun, what := len(c.Points), "report", "a capture time"
	if c.Figure == battery.Entered {
		noun, what = "test", "a date"
	}
	if c.Distance {
		what = "an odometer reading"
	}
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss, %d with %s", n, noun, n-c.Missing, what)
}

func NewTrend(groups []battery.Group, distance bool) TrendPage {
	p := TrendPage{Distance: distance, Groups: make([]TrendGroup, len(groups))}
	for i, g := range groups {
		out := TrendGroup{Group: g}
		low, high := p.reach(slices.Values(g.Rows))
		for _, s := range g.Series {
			out.add(p.chart(s, low, high))
		}
		out.Guide = out.guide(distance)
		p.Groups[i] = out
	}
	return p
}

// AddTests shows the independent tests of the vehicle beside the reports.
func (p *TrendPage) AddTests(rows []battery.TestRow) {
	p.TestTotal = len(rows)
	p.Tests = slices.Clone(rows)
	slices.SortStableFunc(p.Tests, func(a, b battery.TestRow) int { return cmp.Compare(b.Date, a.Date) })
	var series []battery.Series
	p.Tests, series = battery.TestTrend(p.Tests[:min(maxTests, len(rows))])
	low, high := p.reach(func(yield func(battery.Row) bool) {
		for _, s := range series {
			for _, r := range s.Points {
				if !yield(r.Row) {
					return
				}
			}
		}
	})
	var sparse []Chart
	for _, s := range series {
		switch c := p.chart(s, low, high); {
		case len(c.Points) < 2:
		case len(c.Dots) < 2:
			sparse = append(sparse, c)
		case len(p.Tested) == maxCharts:
			p.TestHidden++
		default:
			p.Tested = append(p.Tested, c)
		}
	}
	p.guideTests(sparse)
}

// reach is the range of the horizontal axis that covers all rows.
func (p TrendPage) reach(rows iter.Seq[battery.Row]) (low, high float64) {
	low, high = math.Inf(1), math.Inf(-1)
	for r := range rows {
		if x, ok := place(r, p.Distance); ok {
			low, high = min(low, x), max(high, x)
		}
	}
	return low, high
}

// Href opens the details of a report without a script.
func (p TrendPage) Href(id string) string {
	if p.Distance {
		return "?axis=odometer&report=" + id + "#selected"
	}
	return "?report=" + id + "#selected"
}

// Select shows the details of a report. It is false if the page does not have it.
func (p *TrendPage) Select(id string) bool {
	for _, g := range p.Groups {
		for i := range g.Rows {
			if g.Rows[i].ID == id {
				p.Selected = &g.Rows[i]
			}
		}
		for _, c := range g.Charts {
			for i := range c.Dots {
				c.Dots[i].On = c.Dots[i].ID == id
			}
		}
	}
	return p.Selected != nil
}

func place(r battery.Row, distance bool) (float64, bool) {
	if distance {
		return r.Mileage()
	}
	t, ok := r.Moment()
	return float64(t.Unix()), ok
}

func (p TrendPage) chart(s battery.Series, low, high float64) Chart {
	c := Chart{Series: s, Distance: p.Distance}
	values := make([]float64, len(s.Points))
	for i, r := range s.Points {
		values[i] = r.Value
	}
	y := newScale(values)
	for _, r := range s.Points {
		x, ok := place(r.Row, p.Distance)
		if !ok {
			c.Missing++
			continue
		}
		href := p.Href(r.ID)
		if s.Figure == battery.Entered {
			href = "/tests/" + r.ID
		}
		c.Dots = append(c.Dots, Dot{ID: r.ID, Href: href, X: across(x, low, high), Y: y.height(r.Value),
			Title: strings.Join([]string{r.Label, p.position(x), r.Text + " " + s.Unit()}, ", ")})
	}
	if len(c.Dots) < 2 {
		return c
	}
	c.Y, c.X = y.ticks(), []Tick{{Label: p.position(low), X: across(low, low, high), Anchor: "middle"}}
	if high > low {
		c.X = append(c.X, Tick{Label: p.position(high), X: "100%", Anchor: "end"})
	}
	if mid := (low + high) / 2; p.position(mid) != p.position(low) && p.position(mid) != p.position(high) {
		c.X = append(c.X, Tick{Label: p.position(mid), X: across(mid, low, high), Anchor: "middle"})
	}
	return c
}

func (p TrendPage) position(x float64) string {
	if p.Distance {
		return fmt.Sprintf("%.0f km", x)
	}
	return time.Unix(int64(x), 0).UTC().Format(time.DateOnly)
}

func across(x, low, high float64) string {
	part := 0.5
	if high > low {
		part = (x - low) / (high - low)
	}
	return fmt.Sprintf("%.2f%%", plotLeft+part*(plotRight-plotLeft))
}

// scale covers at least 10 units, so that small differences do not look large.
type scale struct{ low, high, step float64 }

func newScale(values []float64) scale {
	const least, fine, most = 10.0, 5.0, 5.0
	low, high := math.Inf(1), math.Inf(-1)
	for _, v := range values {
		low, high = min(low, v), max(high, v)
	}
	s := scale{step: fine * math.Max(1, math.Ceil((high-low)/fine/most))}
	s.low, s.high = math.Floor(low/s.step)*s.step, math.Ceil(high/s.step)*s.step
	for up := true; s.high-s.low < least; up = !up {
		if up || s.low <= 0 {
			s.high += s.step
		} else {
			s.low -= s.step
		}
	}
	return s
}

func (s scale) height(v float64) float64 {
	return math.Round(10*(plotBottom-(v-s.low)/(s.high-s.low)*(plotBottom-plotTop))) / 10
}

func (s scale) ticks() []Tick {
	var out []Tick
	for v := s.low; v <= s.high; v += s.step {
		out = append(out, Tick{Label: fmt.Sprintf("%.0f", v), Y: s.height(v)})
	}
	return out
}
