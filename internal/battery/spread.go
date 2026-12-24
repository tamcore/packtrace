package battery

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

const (
	// MaxShade is the number of color steps on each side of the average.
	MaxShade = 3
	maxNamed = 5    // larger ties state their count first and list the channels as ranges
	tiny     = 1e-6 // absorbs floating-point error from sums and unit conversion
)

// scale gives the shades a fixed meaning. One step is the coarsest rounding expected in an export, so rounding
// alone never changes a shade. It is not a health threshold.
type scale struct {
	Noun      string
	Unit      string // of the readings
	decimals  int
	Diff      string  // unit of the deviations
	factor    float64 // deviation units per reading unit
	step      float64 // in deviation units
	precision int     // decimals of a deviation
}

var (
	cellScale = scale{Noun: "group", Unit: unitV, decimals: 3, Diff: unitMV, factor: 1000, step: 10}
	tempScale = scale{Noun: "sensor", Unit: unitC, decimals: 2, Diff: unitC, factor: 1, step: 1, precision: 1}
)

// Extreme names every channel that shares the lowest or highest reading.
type Extreme struct {
	Value     float64
	Channels  []int
	Deviation float64 // from the average, in mV or °C, rounded as shown
}

// Tile is one channel as both reports show it. Shade runs from -MaxShade (below the average) to MaxShade.
type Tile struct {
	ID               int
	Present          bool
	Value, Deviation string
	Shade            int
	Extreme          string // "lowest" or "highest", also for ties, or empty
}

// Band is one entry of the color legend.
type Band struct {
	Shade int
	Text  string
}

// Spread compares the channels of a grid with their average. Only channels with a reading count.
type Spread struct {
	scale
	Count     int
	Average   float64
	Low, High Extreme
	Tiles     []Tile
	Open      bool // the profile declares no count
	coarse    bool
}

func (p Point) CellSpread() Spread { return p.Cells.spread(cellScale) }
func (p Point) TempSpread() Spread { return p.Temps.spread(tempScale) }

// Under returns the readings as a report with this stored profile shows them. Without a variant, nothing declares a
// count. A report from before profiles has a grid of fixed size, which proves none.
func (p Point) Under(stored Profile) Point {
	if stored.Variant == (Ref{}) {
		p.Cells.Open, p.Temps.Open = true, true
	}
	return p
}

func (g Grid) has(i int) bool { return i < len(g.Present) && g.Present[i] }

func (g Grid) spread(c scale) Spread {
	s := Spread{scale: c, Tiles: make([]Tile, len(g.Values)), Open: g.Open, coarse: true}
	var read []float64
	sum := 0.0
	for i, v := range g.Values {
		if g.has(i) {
			read = append(read, v)
			sum += v
		}
	}
	if s.Count = len(read); s.Count > 0 {
		s.Average = sum / float64(s.Count)
		s.Low, s.High = s.extreme(g, slices.Min(read)), s.extreme(g, slices.Max(read))
	}
	for i, v := range g.Values {
		s.Tiles[i] = Tile{ID: i + 1, Value: "–"}
		if !g.has(i) {
			continue
		}
		d := s.deviation(v)
		s.Tiles[i] = Tile{i + 1, true, s.reading(v), s.signed(d), s.shade(d), s.mark(i + 1)}
		steps := v * s.factor / s.step
		s.coarse = s.coarse && math.Abs(steps-math.Round(steps)) < tiny
	}
	return s
}

// mark is empty if all readings are equal, because then none stands out.
func (s Spread) mark(id int) string {
	switch {
	case len(s.Low.Channels) == s.Count:
	case slices.Contains(s.Low.Channels, id):
		return "lowest"
	case slices.Contains(s.High.Channels, id):
		return "highest"
	}
	return ""
}

// Missing names the channels without a reading. It is empty if there are none.
func (s Spread) Missing() string {
	var ids []int
	for _, t := range s.Tiles {
		if !t.Present {
			ids = append(ids, t.ID)
		}
	}
	switch len(ids) {
	case 0:
		return ""
	case 1:
		return s.names(ids)
	}
	return strings.ToUpper(s.Noun[:1]) + s.Noun[1:] + "s " + ranges(ids)
}

func (s Spread) extreme(g Grid, v float64) Extreme {
	e := Extreme{Value: v, Deviation: s.deviation(v)}
	for i, o := range g.Values {
		if g.has(i) && math.Abs(o-v) < tiny {
			e.Channels = append(e.Channels, i+1)
		}
	}
	return e
}

// deviation is rounded first, so that the shade always agrees with the number in the tile.
func (s Spread) deviation(v float64) float64 {
	p := math.Pow10(s.precision)
	return math.Round((v-s.Average)*s.factor*p) / p
}

func (c scale) shade(d float64) int {
	n := min(max(int(math.Ceil(math.Abs(d)/c.step-tiny))-1, 0), MaxShade)
	if d < 0 {
		return -n
	}
	return n
}

// number formats v with a true minus sign and never as negative zero.
func number(v float64, decimals int) string {
	s := strconv.FormatFloat(math.Abs(v), 'f', decimals, 64)
	if v < 0 && strings.Trim(s, "0.") != "" {
		return "−" + s
	}
	return s
}

func (c scale) reading(v float64) string { return number(v, c.decimals) }

func (c scale) signed(d float64) string {
	switch {
	case d == 0:
		return "0"
	case d > 0:
		return "+" + number(d, c.precision)
	}
	return number(d, c.precision)
}

// Legend lists the shades from the lowest to the highest deviation.
func (c scale) Legend() []Band {
	out := make([]Band, 2*MaxShade+1)
	out[MaxShade] = Band{0, c.signed(-c.step) + " to " + c.signed(c.step)}
	for n := 1; n <= MaxShade; n++ {
		inner, outer := float64(n)*c.step+math.Pow10(-c.precision), float64(n+1)*c.step
		below, above := c.signed(-outer)+" to "+c.signed(-inner), c.signed(inner)+" to "+c.signed(outer)
		if n == MaxShade {
			below, above = c.signed(-inner)+" or less", c.signed(inner)+" or more"
		}
		out[MaxShade-n], out[MaxShade+n] = Band{-n, below}, Band{n, above}
	}
	return out
}

// Lines states the lowest and highest channels and the average in the same words for HTML and PDF.
func (s Spread) Lines() []Line {
	if s.Count == 0 {
		return nil
	}
	average := Line{"Average", fmt.Sprintf("%s %s across %s", s.reading(s.Average), s.Unit, s.counted(s.Count))}
	if len(s.Low.Channels) == s.Count {
		return []Line{{"Lowest and highest", s.describe(s.Low)}, average}
	}
	return []Line{{"Lowest", s.describe(s.Low)}, {"Highest", s.describe(s.High)}, average}
}

func (s Spread) describe(e Extreme) string {
	relation := "equal to the average"
	if len(e.Channels) < s.Count {
		side := "above"
		if e.Value < s.Average {
			side = "below"
		}
		relation = fmt.Sprintf("%s %s %s the average", number(math.Abs(e.Deviation), s.precision), s.Diff, side)
	}
	who, list := s.names(e.Channels), ""
	if len(e.Channels) > maxNamed {
		who, list = s.counted(len(e.Channels)), ": "+ranges(e.Channels)
	}
	return fmt.Sprintf("%s at %s %s, %s%s", who, s.reading(e.Value), s.Unit, relation, list)
}

func (c scale) counted(n int) string {
	if n == 1 {
		return "1 " + c.Noun
	}
	return fmt.Sprintf("%d %ss", n, c.Noun)
}

func (c scale) names(ids []int) string {
	noun := strings.ToUpper(c.Noun[:1]) + c.Noun[1:]
	last := len(ids) - 1
	if last == 0 {
		return fmt.Sprintf("%s %d", noun, ids[0])
	}
	list := strings.ReplaceAll(strings.Trim(fmt.Sprint(ids[:last]), "[]"), " ", ", ")
	return fmt.Sprintf("%ss %s and %d", noun, list, ids[last])
}

// ranges joins three or more consecutive numbers, for example "1–3, 5, 6, 8".
func ranges(ids []int) string {
	var parts []string
	for i := 0; i < len(ids); {
		end := i
		for end+1 < len(ids) && ids[end+1] == ids[end]+1 {
			end++
		}
		if end < i+2 {
			end = i
			parts = append(parts, strconv.Itoa(ids[i]))
		} else {
			parts = append(parts, fmt.Sprintf("%d–%d", ids[i], ids[end]))
		}
		i = end + 1
	}
	return strings.Join(parts, ", ")
}

// Notes states what limits the figures. It gives no verdict.
func (s Spread) Notes() []string {
	if s.Count == 0 {
		return nil
	}
	var out []string
	if s.Open {
		out = append(out, fmt.Sprintf("This report has no declared number of %ss. "+
			"The figures cover the %ss in the export only.", s.Noun, s.Noun))
	}
	switch n := len(s.Tiles) - s.Count; {
	case n > 0 && s.Open:
		out = append(out, "A dash marks a number that the export skips or that has no usable reading.")
	case n > 0:
		verb := "have"
		if n == 1 {
			verb = "has"
		}
		out = append(out, fmt.Sprintf("%d of the positions 1 to %d %s no reading, marked with a dash. "+
			"The figures cover the available %ss only.", n, len(s.Tiles), verb, s.Noun))
	}
	if s.coarse {
		out = append(out, fmt.Sprintf("The readings appear rounded to %g %s. Finer differences are not resolved.",
			s.step, s.Diff))
	}
	return append(out, "Charge level, load, temperature and rounding affect the spread. "+
		"The color steps are not a health threshold.")
}
