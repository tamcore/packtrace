package battery

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// WindowTolerance is the largest difference in displayed charge between two reports of one energy series, at the
	// start and at the end.
	WindowTolerance = 2.0 // percentage points

	noteVersion = "Other profile version than the first series."
	noteVariant = "Other vehicle variant than the first series."
	noteMapping = "Other signal mapping than the first series."
	noteLegacy  = "No profile is stored with these reports, so their vehicle model is unknown."
	noteUnknown = "Nobody verified the signals of an unknown vehicle, so these reports are in no series."

	noteFixed = " Saved reports keep their profile. A remembered profile affects future imports only."
)

// Sample is one report of a history with the figures that its page shows first.
type Sample struct {
	ID, Label, Engine string
	Imported          time.Time
	Corrected         string // capture date entered by the user as time.DateOnly, or empty
	File              string // equal for reports of the same source files, or empty
	Profile           Profile
	Report
	measured []stretch // of all intervals, set by Trend
}

// Row is a report with its place in the trend. Twins names the other reports of the same recording.
type Row struct {
	Sample
	Cells [figureCount]Cell
	Twins []string
}

// SeriesPoint is a report in a series with its value.
type SeriesPoint struct {
	Row
	Cell
}

// Series holds comparable values of one figure, the newest first.
type Series struct {
	Figure          Figure
	Window, Methods string
	Points          []SeriesPoint
	unit            string
}

// Unit is that of all values.
func (s Series) Unit() string { return cmp.Or(s.unit, unitKWh) }

// Group holds the reports that one profile version read. Reports of two groups are never comparable.
type Group struct {
	Name, Note string
	Unknown    bool
	Rows       []Row
	Series     []Series
	Lows       []LowSet
}

type basis struct {
	variant, mapping Ref
	how              Provenance // only legacy or unknown
}

func (p Profile) basis() basis {
	b := basis{p.Variant, p.Mapping, ""}
	if p.Provenance == Legacy || p.unknown() {
		b.how = p.Provenance
	}
	return b
}

func (b basis) name() string {
	switch b.how {
	case Legacy:
		return "Reports without a stored profile"
	case Unidentified:
		return "Unknown vehicle, read with " + b.mapping.String()
	}
	return b.variant.String() + " with " + b.mapping.String()
}

func (b basis) explain(first basis) string {
	if n := b.note(first); n != "" {
		return n + noteFixed
	}
	return ""
}

func (b basis) note(first basis) string {
	switch {
	case b.how == Unidentified:
		return noteUnknown
	case b.how == Legacy:
		return noteLegacy
	case b == first:
		return ""
	case b.variant.ID != first.variant.ID:
		return noteVariant
	case b.variant != first.variant:
		return noteVersion
	}
	return noteMapping
}

// Moment returns the wall clock of the readings. The time zone is unknown. It is false if only the import is known.
func (s Sample) Moment() (time.Time, bool) {
	if t, err := time.Parse(time.DateOnly, s.Corrected); err == nil {
		return t, true
	}
	t, err := time.Parse(time.DateTime, s.captured())
	return t, err == nil
}

func (s Sample) captured() string {
	if c := s.End.context().Captured; c != "" || s.Start == nil {
		return c
	}
	return s.Start.context().Captured
}

// When describes the capture time and who states it.
func (s Sample) When() string {
	exported := s.captured()
	if s.Start != nil {
		if from := s.Start.context().Captured; from != "" && from != exported {
			exported = from + " to " + exported
		}
	}
	switch {
	case s.Corrected != "" && exported != "":
		return s.Corrected + ", entered by the user. The export says " + exported
	case s.Corrected != "":
		return s.Corrected + ", entered by the user"
	case exported != "":
		return exported + ", time zone unknown"
	}
	return notKnown
}

// Mileage is the odometer in km at the end.
func (s Sample) Mileage() (float64, bool) {
	v, err := strconv.ParseFloat(s.End.Distance, 64)
	return v, err == nil && !math.IsInf(v, 0) && !math.IsNaN(v)
}

// Path opens the report with the interval that the trend uses.
func (s Sample) Path() string {
	path := "/reports/" + s.ID
	if len(s.Intervals) > 0 && s.Selected >= 0 {
		path += "?interval=" + strconv.Itoa(s.Selected)
	}
	return path
}

// Details says where the figures of a report come from.
func (r Row) Details() []Line {
	out := []Line{{"Capture time", r.When()}, {"Import time", r.Imported.UTC().Format("2006-01-02 15:04 UTC")},
		{"Odometer reading", cmp.Or(r.End.mileage(), notKnown)}}
	for f, c := range r.Cells {
		text := c.Reason
		switch {
		case text != "":
		case Figure(f) == Lowest:
			text = c.Text
		default:
			text = strings.TrimSuffix(c.Text+" "+unitKWh+", "+c.Window, ", ")
		}
		out = append(out, Line{Figure(f).String(), text})
	}
	if len(r.Intervals) > 0 && r.Selected >= 0 {
		text := fmt.Sprintf("%d of %d, %s", r.Selected+1, len(r.Intervals), r.Intervals[r.Selected].Span())
		if len(r.Intervals) > 1 {
			text += ". The other intervals are in no series"
		}
		out = append(out, Line{"Interval", text})
	}
	method := r.Method() + ", Packtrace " + r.Engine
	if r.Algorithm != "" && strings.TrimSuffix(r.Algorithm, unchecked) != Algorithm {
		method += ". Newer rules exist (" + Algorithm + "). The saved figures stay"
	}
	out = append(out, Line{"Method", method}, r.Profile.Line())
	if len(r.Twins) > 0 {
		out = append(out, Line{"Same recording", strings.Join(r.Twins, ", ")})
	}
	return out
}

const notKnown = "Unknown"

// CheckDay validates a capture date that a user enters.
func CheckDay(day string, now time.Time) error {
	if _, err := time.Parse(time.DateOnly, day); err != nil || day < FirstTestDate ||
		day > LatestTestDate(now) {
		return errors.New("enter a valid capture date from the year 2000 up to today")
	}
	return nil
}

// Trend compares the reports of one vehicle. The first group is the one of the newest import, and unknown vehicles
// come last. Independent tests stay beside the groups, see TestTrend.
func Trend(samples []Sample) []Group {
	samples = slices.Clone(samples)
	for i, s := range samples {
		samples[i].measured = s.stretches()
	}
	slices.SortStableFunc(samples, func(a, b Sample) int {
		return cmp.Or(b.Imported.Compare(a.Imported), cmp.Compare(a.ID, b.ID))
	})
	var keys []basis
	found := map[basis][]Row{}
	for _, s := range samples {
		k := s.Profile.basis()
		if _, ok := found[k]; !ok {
			keys = append(keys, k)
		}
		found[k] = append(found[k], Row{Sample: s, Cells: s.cells(), Twins: s.twins(samples)})
	}
	slices.SortStableFunc(keys, func(a, b basis) int { return unknownLast(a) - unknownLast(b) })
	out := make([]Group, 0, len(keys))
	for _, k := range keys {
		g := Group{Name: k.name(), Note: k.explain(keys[0]), Unknown: k.how == Unidentified, Rows: found[k]}
		g.compare()
		out = append(out, g)
	}
	return out
}

func unknownLast(b basis) int {
	if b.how == Unidentified {
		return 1
	}
	return 0
}

// sameTime is the largest difference between two capture times of one recording. A date without a time is midnight.
const sameTime = 48 * time.Hour

// same reports whether two reports read a figure from the same recording: with the interval that they show, or with
// every interval of two recordings. It never joins intervals across a gap, an excluded part or a reset. Without clear
// evidence, both stay.
func (s Sample) same(o Sample, f Figure) bool {
	if s.File != "" && s.File == o.File {
		return true
	}
	if s.otherTime(o) {
		return false
	}
	single := (f == Gateway || f == Lowest) && s.moment() != "" && s.moment() == o.moment()
	slack := s.slack(o.Report)
	return single || s.sameInterval(o.Report) || s.CSV && o.CSV && allIn(s.measured, o.measured, slack) &&
		allIn(o.measured, s.measured, slack)
}

// otherTime reports that the capture times are too far apart for one recording. It compares two entries of the user or
// two exports. An entry beside an export proves nothing, because a user enters a date if the export states a wrong one.
func (s Sample) otherTime(o Sample) bool {
	layout, a, b := time.DateTime, s.captured(), o.captured()
	if s.Corrected != "" && o.Corrected != "" {
		layout, a, b = time.DateOnly, s.Corrected, o.Corrected
	}
	x, errA := time.Parse(layout, a)
	y, errB := time.Parse(layout, b)
	return errA == nil && errB == nil && x.Sub(y).Abs() > sameTime
}

// Name tells reports with the same label apart.
func (s Sample) Name() string {
	return "“" + s.Label + "” (import " + s.Imported.UTC().Format(time.DateOnly) + ")"
}

func (s Sample) twins(all []Sample) []string {
	var out []string
	for _, o := range all {
		if o.ID != s.ID && (s.same(o, Energy) || s.Start == nil && o.Start == nil && s.same(o, Gateway)) {
			out = append(out, o.Name())
		}
	}
	return out
}

func (g *Group) compare() {
	slices.SortStableFunc(g.Rows, func(a, b Row) int {
		return cmp.Or(first(a.Corrected != "", b.Corrected != ""), datedFirst(a, b))
	})
	for f := range figureCount {
		g.once(f)
	}
	g.lowest()
	slices.SortStableFunc(g.Rows, func(a, b Row) int {
		x, _ := a.Moment()
		y, _ := b.Moment()
		return cmp.Or(datedFirst(a, b), y.Compare(x))
	})
	g.add(Gateway, g.points(Gateway))
	for _, ps := range bundle(g.points(Energy), SeriesPoint.ends, 0, WindowTolerance, WindowTolerance) {
		g.add(Energy, ps)
	}
	g.add(Projection, g.points(Projection))
}

func datedFirst(a, b Row) int {
	_, known := a.Moment()
	_, other := b.Moment()
	return first(known, other)
}

// first sorts the one that is true before the other.
func first(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

// once keeps a recording that was imported more than once as one value: the first row. That is a copy with a date from
// the user, or else one with a capture time, and the newest import among equal ones.
func (g *Group) once(f Figure) {
	for i := range g.Rows {
		c := &g.Rows[i].Cells[f]
		for _, kept := range g.Rows[:i] {
			if c.Reason == "" && kept.Cells[f].Reason == "" && g.Rows[i].same(kept.Sample, f) {
				*c = excused(sameRecording + " as " + kept.Name() + ", which is counted")
			}
		}
	}
}

func (g *Group) points(f Figure) []SeriesPoint {
	var out []SeriesPoint
	for _, r := range g.Rows {
		if r.Cells[f].Reason == "" {
			out = append(out, SeriesPoint{r, r.Cells[f]})
		}
	}
	return out
}

func (g *Group) add(f Figure, ps []SeriesPoint) {
	if len(ps) == 0 {
		return
	}
	s := Series{Figure: f, Points: ps}
	if f == Energy {
		s.Window = windowRange(ps)
	}
	if f != Gateway {
		var methods []string
		for _, p := range ps {
			methods = append(methods, p.Method())
		}
		slices.Sort(methods)
		s.Methods = strings.Join(slices.Compact(methods), ", ")
	}
	g.Series = append(g.Series, s)
}

// ends keeps discharges apart from recharges and gives both ends of the charge window.
func (p SeriesPoint) ends() []float64 {
	if p.to > p.from {
		return []float64{-1, p.from, p.to}
	}
	return []float64{1, p.from, p.to}
}

func windowRange(ps []SeriesPoint) string {
	from, to := make([]float64, len(ps)), make([]float64, len(ps))
	for i, p := range ps {
		from[i], to[i] = p.from, p.to
	}
	kind, high, low := kindDischarge, reach(from, "–"), reach(to, "–")
	if to[0] > from[0] {
		kind = kindRecharge
	} else if a, b, ok := strings.Cut(high, "–"); ok {
		high = b + "–" + a
	}
	return kind + " " + high + " → " + low + "%"
}
