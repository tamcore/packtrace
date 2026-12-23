package battery

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

// Algorithm versions the segmentation rules. Change it whenever boundaries or statuses can change.
const Algorithm = "segments/5"

const (
	hysteresis = 3.0   // percentage points of sustained displayed change
	briefInput = 1.0   // kWh of stationary input that cannot pass as regeneration
	idleSplit  = 600.0 // s of stationary recording that forms its own interval
	parkedLoad = 1.0   // kWh that make a parked interval with conflicting charge channels measurable
	minCover   = 50.0  // % of an interval within freshLimit of a key sample
)

const (
	kindDischarge = "Discharge"
	kindRecharge  = "Recharge"
	partial       = "Partial"
	kindRecording = "Recording"
	kindIdle      = "Idle"
	kindReset     = "Reset"
	kindGap       = "Gap"
)

const (
	Accepted  = "accepted"
	Ambiguous = "ambiguous"
	Excluded  = "excluded"
	// Unresolved intervals have measured counters but contradictory charge channels.
	Unresolved = "unresolved"
)

type mode uint8

const (
	modeDrive mode = iota
	modeCharge
	modeIdle
	modeGap
	modeReset
	modeEdge
)

type delta struct {
	dt, covered, charge, drawn float64
	hasOdo, moved              bool
}

func classify(d delta) mode {
	switch {
	case d.charge < 0 || d.drawn < 0:
		return modeReset
	case d.dt > gapLimit && !d.moved:
		return modeGap
	case d.moved:
		return modeDrive
	case d.charge > d.drawn:
		return modeCharge
	case !d.hasOdo && d.drawn > d.charge:
		return modeDrive
	}
	return modeIdle
}

// run is a contiguous stretch between two epochs. Neighbouring runs share a boundary.
type run struct {
	mode           mode
	start, end     readings
	from, to       float64
	covered        float64
	low, high      float64
	rebound, slump float64
	moved          bool
	flags          flags
	tally          tally // kWh of pack power
	charge         tally // Ah of pack current
}

func (u *run) extend(m mark, d delta, f flags) {
	u.to = m.at
	u.covered += d.covered
	u.flags |= f
	u.moved = u.moved || d.moved
	u.rebound = max(u.rebound, m.soc-u.low)
	u.slump = max(u.slump, u.high-m.soc)
	u.low, u.high = min(u.low, m.soc), max(u.high, m.soc)
}

func (u run) join(b run) run {
	u.rebound = max(u.rebound, b.rebound, b.high-u.low)
	u.slump = max(u.slump, b.slump, u.high-b.low)
	u.low, u.high = min(u.low, b.low), max(u.high, b.high)
	u.end, u.to = b.end, b.to
	u.covered += b.covered
	u.flags |= b.flags
	u.tally, u.charge = u.tally.add(b.tally), u.charge.add(b.charge)
	u.moved = u.moved || b.moved
	return u
}

func (u run) change(key Signal) float64 { return u.end.values[key] - u.start.values[key] }

func collapse(runs []run) []run {
	out := make([]run, 0, len(runs))
	for _, u := range runs {
		if n := len(out); n > 0 && out[n-1].mode == u.mode && u.mode != modeReset {
			out[n-1] = out[n-1].join(u)
			continue
		}
		out = append(out, u)
	}
	return out
}

func mergeable(m mode) bool { return m == modeDrive || m == modeCharge }

// settle applies hysteresis: brief input joins the drive and short stops join a neighbour.
func settle(runs []run) []run {
	for i, u := range runs {
		if u.mode != modeCharge || u.change(SoCDisplay) >= hysteresis {
			continue
		}
		runs[i].mode, runs[i].flags = modeDrive, u.flags|flagRegen
		if !u.moved && u.change(ChargedEnergy)+u.change(DischargedEnergy) >= briefInput {
			runs[i].flags |= flagBrief
		}
	}
	runs = collapse(runs)
	for i, u := range runs {
		if u.mode != modeIdle || u.to-u.from >= idleSplit {
			continue
		}
		if i > 0 && mergeable(runs[i-1].mode) {
			runs[i].mode = runs[i-1].mode
		} else if i+1 < len(runs) && mergeable(runs[i+1].mode) {
			runs[i].mode = runs[i+1].mode
		}
	}
	return collapse(runs)
}

// Interval is one disclosed stretch of a recording. Counter deltas are measured, not estimated.
type Interval struct {
	From, To        float64
	Direction       string
	Status          string
	Reasons         []string
	Drawn, Returned float64
	SOCFrom, SOCTo  float64
	Coverage        float64
	Confirmed       bool    `json:",omitempty"`
	Result          *Report `json:",omitempty"`
}

func (iv Interval) Net() float64 { return iv.Drawn - iv.Returned }

// Shown returns the direction and the net kWh for the interval table. The counters of an unknown vehicle count only
// in an interval that passed the checks.
func (iv Interval) Shown(p Profile) Line {
	unproven := p.unknown() && iv.Result == nil
	switch {
	case unproven && slices.Contains([]string{kindDischarge, kindRecharge, kindIdle}, iv.Direction):
		return Line{"Unknown", "—"}
	case unproven || iv.Direction == kindReset:
		return Line{iv.Direction, "—"}
	}
	return Line{iv.Direction, fmt.Sprintf("%.2f", iv.Net())}
}

func clock(s float64) string {
	t := int(math.Round(s))
	return fmt.Sprintf("%d:%02d:%02d", t/3600, t/60%60, t%60)
}

func (iv Interval) Span() string { return clock(iv.From) + " – " + clock(iv.To) }

func (iv Interval) Selectable() bool {
	return iv.Result != nil && (iv.Status == Accepted || iv.Status == Unresolved || iv.Confirmed)
}

func direction(net float64) string {
	switch {
	case net > 0:
		return kindDischarge
	case net < 0:
		return kindRecharge
	}
	return kindIdle
}

func (u run) interval(g gauges) Interval {
	iv := Interval{From: u.from, To: u.to, Drawn: -u.change(DischargedEnergy), Returned: u.change(ChargedEnergy),
		SOCFrom: u.start.values[SoCDisplay], SOCTo: u.end.values[SoCDisplay], Coverage: 100 * u.covered / (u.to - u.from),
		Status: Excluded}
	switch u.mode {
	case modeGap:
		iv.Direction = kindGap
		iv.Reasons = []string{fmt.Sprintf("Recording paused for %.0f min without motion.", (u.to-u.from)/60)}
		return iv
	case modeEdge:
		iv.Direction = partial
		iv.Reasons = append([]string{"Key signals are incomplete at this end of the recording."},
			u.reasons(partial, iv.Coverage)...)
		return iv
	case modeReset:
		iv.Direction = kindReset
		iv.Reasons = []string{"A cumulative counter reset or reversed."}
		return iv
	}
	iv.Direction = direction(iv.Net())
	res, err := between(u.start, u.end)
	if u.mode == modeIdle && (err != nil || res.Unresolved && math.Abs(iv.Net()) < parkedLoad) {
		iv.Reasons = []string{"Parked. The change is too small to measure."}
		return iv
	}
	if err != nil {
		iv.Reasons = []string{"Failed checks: " + err.Error() + "."}
		return iv
	}
	res.Check, res.ChargeCheck = u.crossChecks(res, g)
	iv.Result, iv.Direction, iv.Status = &res, res.Kind, Accepted
	iv.Reasons = u.reasons(res.Kind, iv.Coverage)
	if res.Unresolved {
		iv.Status = Unresolved
		iv.Reasons = append(iv.Reasons, "The charge channels disagree at an end of this interval. "+
			"Select it and enter dashboard readings to compute a charge window.")
	}
	if u.doubtful(res.Kind) || iv.Coverage < minCover {
		iv.Status = Ambiguous
	}
	return iv
}

func (u run) doubtful(kind string) bool {
	return u.flags&(flagConflict|flagStale|flagBrief|flagReversed) != 0 ||
		(kind == kindDischarge && u.rebound > hysteresis) || (kind == kindRecharge && u.slump > hysteresis)
}

func (u run) reasons(kind string, coverage float64) []string {
	var out []string
	add := func(ok bool, s string) {
		if ok {
			out = append(out, s)
		}
	}
	add(u.flags&flagConflict != 0, "Conflicting duplicate samples share a timestamp.")
	add(u.flags&flagStale != 0, fmt.Sprintf("Key signals were sampled more than %.0f s apart.", keySpread))
	add(u.flags&flagBrief != 0, "Brief input without motion may be an external charge.")
	add(kind == kindDischarge && u.rebound > hysteresis, fmt.Sprintf("Displayed charge rebounded %.0f pp.", u.rebound))
	add(kind == kindRecharge && u.slump > hysteresis, fmt.Sprintf("Displayed charge fell %.0f pp.", u.slump))
	add(u.flags&flagRegen != 0 && kind == kindDischarge, "Includes regenerative input while moving.")
	add(u.flags&flagNoOdometer != 0, "No odometer channel. Direction follows the counters.")
	add(u.flags&flagReversed != 0, "Odometer moved backwards.")
	add(u.end.bad, "Some readings failed range or unit checks.")
	add(coverage < minCover, fmt.Sprintf("Sparse samples cover %.0f%% of this interval.", coverage))
	return out
}

func summarize(runs []run, g gauges) (Report, error) {
	runs = settle(runs)
	ivs := make([]Interval, len(runs))
	best, usable := -1, false
	for i, u := range runs {
		ivs[i] = u.interval(g)
		usable = usable || ivs[i].Result != nil
		if ivs[i].Status == Accepted && (best < 0 || swing(ivs[i]) > swing(ivs[best])) {
			best = i
		}
	}
	r := Report{Kind: kindRecording, End: runs[len(runs)-1].end.point(), CSV: true, Algorithm: Algorithm,
		Intervals: ivs, Selected: -1}
	if best >= 0 {
		return r.Select(best)
	}
	if !usable {
		return r, failure(ivs)
	}
	return r, nil
}

// failure reports the first measurable interval's reason, not that of a partial edge.
func failure(ivs []Interval) error {
	for _, iv := range ivs {
		if iv.Direction != partial {
			return errors.New(iv.Reasons[0])
		}
	}
	return errors.New(ivs[0].Reasons[0])
}

func swing(iv Interval) float64 { return math.Abs(iv.SOCTo - iv.SOCFrom) }

// Select returns the figures of one interval. Ambiguous intervals need a confirmation first.
func (r Report) Select(i int) (Report, error) {
	if i < 0 || i >= len(r.Intervals) {
		return Report{}, errors.New("no such interval")
	}
	iv := r.Intervals[i]
	if !iv.Selectable() {
		if iv.Status == Ambiguous {
			return Report{}, errors.New("confirm this ambiguous interval before using its figures")
		}
		return Report{}, errors.New("this interval is excluded from measurements")
	}
	out := *iv.Result
	out.CSV, out.Algorithm, out.Intervals, out.Selected = true, r.Algorithm, r.Intervals, i
	out.Excess, out.Misread, out.Native = r.Excess, r.Misread, r.Native
	return out, nil
}
