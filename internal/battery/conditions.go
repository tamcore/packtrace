package battery

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// Context holds what the export says about the moment of a reading. A nil field is missing in the export.
type Context struct {
	Captured        string   `json:",omitempty"` // time.DateTime as in the export, without a known time zone
	Current, Second *Current `json:",omitempty"`
	High, Low       *float64 `json:",omitempty"` // cell voltages in V as the vehicle states them
}

// Current is a reading as the export states it. Sign is Same (positive leaves the pack) or Opposite only if a
// recording had confirmed it at the time of the analysis. Otherwise it is empty and the direction is unknown.
type Current struct {
	Value float64 // A, with the sign of the export
	Sign  Sign    `json:",omitempty"`
}

func (s readings) context() *Context {
	c := Context{Current: s.current(PackCurrent), Second: s.current(SecondCurrent),
		High: s.value(CellHigh), Low: s.value(CellLow)}
	if !s.stamp.IsZero() {
		c.Captured = s.stamp.Format(time.DateTime)
	}
	return &c
}

func (s readings) value(key Signal) *float64 {
	if v, ok := s.values[key]; ok {
		return &v
	}
	return nil
}

func (s readings) current(key Signal) *Current {
	v := s.value(key)
	if v == nil {
		return nil
	}
	c := Current{Value: *v}
	if s.signs[key] == Opposite {
		c.Value = 0 - c.Value // unlike -v, never yields a negative zero
	}
	if slices.Contains(s.directions, key) {
		c.Sign = s.signs[key]
	}
	return &c
}

// rounded removes floating-point noise of the export. It keeps at most 2 decimals and adds none.
func (c Current) rounded() float64 { return math.Round(c.Value*100) / 100 }

func (c Current) text() string {
	value := c.rounded()
	out := value
	switch {
	case value == 0:
		return "0 A"
	case c.Sign == Opposite:
		out = -out
	case c.Sign != Same:
		return number(value, -1) + " A in the export, direction unknown"
	}
	if out < 0 {
		return number(-out, -1) + " A, charging"
	}
	return number(out, -1) + " A, discharging"
}

// Condition is one circumstance of the measurement. Origin says who states the value.
type Condition struct {
	Line
	Origin string
}

// Conditions lists only what the export contains. Notes explain what is missing.
type Conditions struct {
	Rows  []Condition
	Notes []string
}

const (
	byVehicle  = "reported by the vehicle"
	calculated = "calculated by Packtrace"
	fromExport = "time in the export, time zone unknown"

	noConditions = "No test conditions are available for this report."
	noDisplay    = "The displayed charge is missing. Packtrace uses no other charge level in its place."
	olderReport  = "An older version of Packtrace saved this report without some values, for example the pack " +
		"current. A recalculation reads them if the original files are still stored."
	// directionLimit fits every entry of Shipped.Directions.
	directionLimit = "Recordings of an external charge and of a discharge while parked confirmed the direction of the " +
		"current. One short drive showed signals consistent with regeneration. The amount recovered has not been " +
		"independently verified."
)

// Conditions describes the readings, at both ends of an interval. A sanitized list has no time and no mileage.
func (r Report) Conditions(sanitized bool) Conditions {
	var c Conditions
	add := func(label, origin string, f func(Point) string) {
		if s := r.ends(f); s != "" {
			c.Rows = append(c.Rows, Condition{Line{label, s}, origin})
		}
	}
	if !sanitized {
		add("Capture time", fromExport, func(p Point) string { return p.context().Captured })
	}
	add("Displayed charge", byVehicle, func(p Point) string { return percent(p.displayed()) })
	add("BMS charge", byVehicle, func(p Point) string { return percent(p.SoC.BMS) })
	add("Normalized charge", byVehicle, func(p Point) string { return percent(p.SoC.Normalized) })
	add("Temperature range", calculated, Point.warmth)
	opposed := r.Check.opposed() || r.ChargeCheck.opposed()
	add("Pack current", byVehicle, func(p Point) string { return p.load(opposed) })
	add("Second current channel", byVehicle, func(p Point) string { return p.second(opposed) })
	add("Highest cell voltage", byVehicle, func(p Point) string {
		return p.limit(p.context().High, p.CellSpread().High, r.CSV)
	})
	add("Lowest cell voltage", byVehicle, func(p Point) string {
		return p.limit(p.context().Low, p.CellSpread().Low, r.CSV)
	})
	if !sanitized {
		add("Odometer", byVehicle, Point.mileage)
	}
	c.Notes = r.conditionNotes(len(c.Rows) == 0)
	if slices.ContainsFunc(c.Rows, func(o Condition) bool { return strings.Contains(o.Text, "charging") }) {
		c.Notes = append(c.Notes, directionLimit)
	}
	return c
}

func (r Report) conditionNotes(empty bool) []string {
	var out []string
	if r.End.undisplayed() || r.Start != nil && r.Start.undisplayed() {
		out = append(out, noDisplay)
	}
	if r.End.Context == nil {
		return append(out, olderReport)
	}
	if empty {
		out = append(out, noConditions)
	}
	return out
}

// ends joins the texts of both ends and never hides that one of them is missing.
func (r Report) ends(f func(Point) string) string {
	end := f(r.End)
	if r.Start == nil {
		return end
	}
	start := f(*r.Start)
	if start == "" && end == "" {
		return ""
	}
	const none = "not available"
	return "Start " + cmp.Or(start, none) + "; end " + cmp.Or(end, none)
}

func percent(s string) string {
	if s == "" {
		return ""
	}
	return s + "%"
}

// context is empty for a report from before Packtrace stored it.
func (p Point) context() Context {
	if p.Context == nil {
		return Context{}
	}
	return *p.Context
}

// displayed also returns a value that disagrees with other channels, which Display leaves out.
func (p Point) displayed() string { return cmp.Or(p.SoC.Display, p.Display) }

func (p Point) undisplayed() bool { return p.displayed() == "" && p.SoC != (Channels{}) }

func (p Point) mileage() string {
	if p.Distance == "" {
		return ""
	}
	return p.Distance + " km"
}

func (p Point) warmth() string {
	s := p.TempSpread()
	if s.Count == 0 {
		return ""
	}
	low, high := s.reading(s.Low.Value), s.reading(s.High.Value)
	if low != high {
		low += " to " + high
	}
	return fmt.Sprintf("%s %s across %s", low, s.Unit, s.counted(s.Count))
}

// load describes the pack current. Counters that contradict the sign convention leave the direction open.
func (p Point) load(opposed bool) string {
	c := p.context().Current
	switch {
	case c == nil:
		return ""
	case c.rounded() == 0:
		return c.text() + ", at rest"
	}
	return c.directed(opposed)
}

func (p Point) second(opposed bool) string {
	if c := p.context().Second; c != nil {
		return c.directed(opposed)
	}
	return ""
}

func (c Current) directed(opposed bool) string {
	if opposed {
		c.Sign = ""
	}
	return c.text()
}

// apart lists the cell limits of the vehicle with more than holdLimit to the latest sample of any cell group.
func (r *recorder) apart() []Signal {
	oldest, newest, ok := r.cells.ends()
	if !ok {
		return nil
	}
	var out []Signal
	for _, limit := range []Signal{CellHigh, CellLow} {
		at, ok := r.stamps[limit]
		if !ok {
			continue
		}
		if max(math.Abs(r.stamps[oldest]-at), math.Abs(r.stamps[newest]-at)) > holdLimit {
			out = append(out, limit)
		}
	}
	return out
}

// differs compares a cell limit of the vehicle with the same limit of the groups.
func (s readings) differs(limit Signal, found float64) bool {
	v, ok := s.values[limit]
	return ok && !slices.Contains(s.apart, limit) && math.Abs(v-found) > 0.011
}

// limit shows a cell voltage stated by the vehicle beside the same limit of the group readings. It compares them
// as shown, except in a recording, which polls them at different times and stores no sample times.
func (p Point) limit(stated *float64, found Extreme, recording bool) string {
	if stated == nil {
		return ""
	}
	text := cellScale.reading(*stated) + " V"
	if len(found.Channels) == 0 {
		return text
	}
	if recording {
		return fmt.Sprintf("%s, %s V calculated from the groups, possibly sampled at another time", text,
			cellScale.reading(found.Value))
	}
	diff := math.Round(*stated*cellScale.factor) - math.Round(found.Value*cellScale.factor)
	if diff == 0 {
		return text + ", equal to the value calculated from the groups"
	}
	side := "above"
	if diff < 0 {
		side = "below"
	}
	return fmt.Sprintf("%s, %s mV %s the %s V calculated from the groups", text, number(math.Abs(diff), 0), side,
		cellScale.reading(found.Value))
}
