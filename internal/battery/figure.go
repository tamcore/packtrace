package battery

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Figure is one kind of value in a trend. Figures of different kinds are never joined.
type Figure int

const (
	Gateway Figure = iota
	Energy
	Projection
	Lowest
	figureCount
	// Entered marks the values of an independent test. A report has no cell for it.
	Entered
)

func (f Figure) String() string {
	if f == Entered {
		return "Independent test"
	}
	return [...]string{"Gateway maximum", "Measured energy", fullPack, "Lowest cell groups"}[f]
}

// Origin says who states the value.
func (f Figure) Origin() string {
	if f == Entered {
		return EnteredLabel
	}
	return [...]string{"Estimate " + byVehicle, "Measured with the counters of the vehicle",
		"Estimate " + calculated, "Lowest readings, " + calculated}[f]
}

// Cell is a figure of one report, or the reason why the report is in no series of this figure.
type Cell struct {
	Value          float64 // kWh
	Text           string
	Window, Reason string
	from, to       float64 // displayed charge in %
}

const (
	noMaximum      = "No gateway maximum"
	noCharge       = "No displayed charge"
	unknownVehicle = "Unknown vehicle: nobody verified the signals"
	unresolvedEnds = "Unresolved charge: the channels disagree"
	unconfirmed    = "Ambiguous interval without a confirmation"
	sameRecording  = "Same recording"
)

// Why is the reason without the details of one report.
func (c Cell) Why() string {
	if strings.HasPrefix(c.Reason, sameRecording) {
		return sameRecording + " as another report"
	}
	why, _, _ := strings.Cut(c.Reason, ". ")
	return strings.TrimSuffix(why, ".")
}

// Fix is what the user can do in the report to give it a value, or empty.
func (c Cell) Fix() string {
	switch c.Reason {
	case unconfirmed:
		return "Check and confirm an interval of"
	case unresolvedEnds:
		return "Enter the dashboard readings of"
	}
	return ""
}

func excused(reason string) Cell { return Cell{Reason: reason} }

func parsed(text, missing string) Cell {
	v, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return excused(missing)
	}
	return Cell{Value: v, Text: text}
}

func (s Sample) cells() [figureCount]Cell {
	var out [figureCount]Cell
	if s.Profile.unknown() {
		for i := range out {
			out[i] = excused(unknownVehicle)
		}
		return out
	}
	out[Gateway] = parsed(s.End.Maximum, noMaximum)
	out[Energy], out[Projection] = s.measurement(s.Profile)
	out[Lowest] = excused(s.incomparable())
	return out
}

// measurement returns the net energy and the projection of the shown interval, both with their charge window.
func (r Report) measurement(p Profile) (energy, projection Cell) {
	if why := r.unmeasured(); why != "" {
		return excused(why), excused(why)
	}
	from, to, source := r.Start.Display, r.End.Display, ""
	if r.Unresolved {
		from, to = fmt.Sprintf("%.1f", r.Manual.Start), fmt.Sprintf("%.1f", r.Manual.End)
		source = ", dashboard readings entered by the user"
		r.Unresolved, r.Kind, r.Projected = false, r.Manual.Kind, r.Manual.Projected
	}
	a, errFrom := strconv.ParseFloat(from, 64)
	b, errTo := strconv.ParseFloat(to, 64)
	if errFrom != nil || errTo != nil {
		return excused(noCharge), excused(noCharge)
	}
	energy, projection = parsed(r.Energy, "No measured energy"), parsed(r.Projected, r.whyNoProjection(p))
	for _, c := range []*Cell{&energy, &projection} {
		if c.Reason == "" {
			c.Window, c.from, c.to = from+" → "+to+"%"+source, a, b
		}
	}
	return energy, projection
}

// unmeasured explains why the figures that the report shows first contain no usable energy.
func (r Report) unmeasured() string {
	hidden := func(open func(Interval) bool) bool { return r.Selected < 0 && slices.ContainsFunc(r.Intervals, open) }
	switch {
	case hidden(func(iv Interval) bool { return iv.Status == Ambiguous && !iv.Confirmed }):
		return unconfirmed
	case hidden(func(iv Interval) bool { return iv.Status == Unresolved || iv.Confirmed }),
		r.Unresolved && (r.Manual == nil || r.Manual.Reason != ""):
		return unresolvedEnds
	case r.Start == nil && r.End.Maximum != "" && !r.CSV:
		return "One snapshot measures no energy"
	case r.Start == nil || r.Energy == "":
		return "Readings only"
	case r.Check != nil && r.Check.Status == Inconsistent:
		return "The integrated cross-check is inconsistent"
	}
	return ""
}

// Method names the rules that produced the figures. An older version stays, because a trend never recalculates.
func (r Report) Method() string {
	switch {
	case r.Algorithm != "":
		return r.Algorithm
	case r.Start != nil:
		return "two snapshots"
	}
	return "one reading"
}

const (
	// exportSlack is the share of an interval by which two exports of one recording can differ at each end. The long
	// CSV can have about 3 % more samples than the others.
	exportSlack = 0.05
	kmStep      = 1.0
)

// stretch holds both energy counters and the odometer at the start and at the end of one measured interval.
type stretch struct {
	in, out, km [2]float64
	driven      bool // the odometer is known at both ends
}

func (r Report) stretch() (stretch, bool) {
	if r.Start == nil {
		return stretch{}, false
	}
	var s stretch
	s.driven = true
	for i, p := range []Point{*r.Start, r.End} {
		var errs [3]error
		s.in[i], errs[0] = strconv.ParseFloat(p.Charge, 64)
		s.out[i], errs[1] = strconv.ParseFloat(p.Discharge, 64)
		s.km[i], errs[2] = strconv.ParseFloat(p.Distance, 64)
		if errs[0] != nil || errs[1] != nil {
			return stretch{}, false
		}
		s.driven = s.driven && errs[2] == nil
	}
	return s, s.energy() > 0
}

// energy is what both counters added. Discharged energy counts down from zero.
func (s stretch) energy() float64 { return s.in[1] - s.in[0] + s.out[0] - s.out[1] }

// equals compares every counter at both ends. Each counter only counts up until a reset, so the same values belong to
// the same time. The odometer tells recordings apart that repeat the counters after a reset.
func (s stretch) equals(o stretch, slack float64) bool {
	energy, way := slack*max(s.energy(), o.energy()), slack*max(s.km[1]-s.km[0], o.km[1]-o.km[0])
	near := func(a, b [2]float64, limit float64) bool {
		return math.Abs(a[0]-b[0]) <= limit+tiny && math.Abs(a[1]-b[1]) <= limit+tiny
	}
	return near(s.in, o.in, energy) && near(s.out, o.out, energy) &&
		(!s.driven || !o.driven || near(s.km, o.km, way+kmStep))
}

// same reports whether two reports measured the same time: with the interval that they show, or with every interval of
// two recordings. It never joins intervals across a gap, an excluded part or a reset.
func (r Report) same(o Report) bool {
	slack := 0.0
	if r.CSV && o.CSV {
		slack = exportSlack
	}
	if a, ok := r.stretch(); ok {
		if b, ok := o.stretch(); ok && a.equals(b, slack) {
			return true
		}
	}
	a, b := r.stretches(), o.stretches()
	return r.CSV && o.CSV && allIn(a, b, slack) && allIn(b, a, slack)
}

func (r Report) stretches() []stretch {
	var out []stretch
	for _, iv := range r.Intervals {
		if iv.Result == nil {
			continue
		}
		if s, ok := iv.Result.stretch(); ok {
			out = append(out, s)
		}
	}
	return out
}

// allIn reports whether each of the intervals, at least one, has an equal one in others.
func allIn(some, others []stretch, slack float64) bool {
	return len(some) > 0 && !slices.ContainsFunc(some, func(s stretch) bool {
		return !slices.ContainsFunc(others, func(o stretch) bool { return s.equals(o, slack) })
	})
}

// moment identifies one reading with a capture time, or is empty without it.
func (r Report) moment() string {
	if t := r.End.context().Captured; t != "" {
		return t + "|" + r.End.values()
	}
	return ""
}

func (p Point) values() string {
	return strings.Join([]string{p.Charge, p.Discharge, p.Maximum, p.Distance, p.displayed()}, "|")
}

// bundle groups items whose values differ by at most limits within a group. The result does not depend on the order
// of the items. Every group lists its items in their given order, and the largest group comes first.
func bundle[T any](items []T, values func(T) []float64, limits ...float64) [][]T {
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return slices.Compare(values(items[b]), values(items[a])) })
	var found [][]int
	for _, i := range order {
		n := slices.IndexFunc(found, func(g []int) bool {
			return !slices.ContainsFunc(g, func(j int) bool { return apart(values(items[i]), values(items[j]), limits) })
		})
		if n < 0 {
			found = append(found, []int{i})
			continue
		}
		found[n] = append(found[n], i)
	}
	slices.SortStableFunc(found, func(a, b []int) int { return cmp.Compare(len(b), len(a)) })
	out := make([][]T, len(found))
	for n, g := range found {
		slices.Sort(g)
		for _, i := range g {
			out[n] = append(out[n], items[i])
		}
	}
	return out
}

func apart(a, b, limits []float64) bool {
	for i, limit := range limits {
		if math.Abs(a[i]-b[i]) > limit+tiny {
			return true
		}
	}
	return false
}

// reach writes the lowest and highest value with the given word between them.
func reach(vs []float64, between string) string {
	low, high := number(slices.Min(vs), -1), number(slices.Max(vs), -1)
	if low == high {
		return low
	}
	return low + between + high
}
