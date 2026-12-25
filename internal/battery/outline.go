package battery

// Counters is what the outline of a report keeps of the result of an interval.
type Counters struct {
	stretch
	Counted, Unresolved bool
}

// Reduced returns the outline of r for a history. Its intervals have no result and no text, except for the reasons of
// the shown one. A recording can have hundreds of intervals, each with hundreds of readings.
func (r Report) Reduced() Report {
	if len(r.Intervals) == 0 {
		return r
	}
	short := make([]Interval, len(r.Intervals))
	for i, iv := range r.Intervals {
		short[i] = Interval{From: iv.From, To: iv.To, SOCFrom: iv.SOCFrom, SOCTo: iv.SOCTo, Status: iv.Status,
			Confirmed: iv.Confirmed, Counters: iv.Counters}
		if iv.Result != nil {
			short[i].Counters = &Counters{Unresolved: iv.Result.Unresolved}
			if s, ok := iv.Result.stretch(); ok {
				short[i].Counters.stretch, short[i].Counters.Counted = s, true
			}
		}
		if i == r.Selected {
			short[i].Reasons = iv.Reasons
		}
	}
	r.Intervals = short
	return r
}

// measured returns the counters of an interval, also from an outline.
func (iv Interval) measured() (stretch, bool) {
	switch {
	case iv.Result != nil:
		return iv.Result.stretch()
	case iv.Counters != nil:
		return iv.Counters.stretch, iv.Counters.Counted
	}
	return stretch{}, false
}

// Contradictory reports that the charge channels of a measured interval disagree.
func (iv Interval) Contradictory() bool {
	return iv.Result != nil && iv.Result.Unresolved || iv.Counters != nil && iv.Counters.Unresolved
}
