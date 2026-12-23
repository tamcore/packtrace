package battery

import "maps"

// edges discloses changes before the first and after the last complete epoch, so all intervals add up to the raw file.
func (r *recorder) edges() {
	if lead, ok := r.lead(); ok {
		r.runs = append([]run{lead}, r.runs...)
	}
	if tail, ok := r.tail(); ok {
		r.runs = append(r.runs, tail)
	}
}

func (r *recorder) lead() (run, bool) {
	first := r.runs[0]
	values, changed := maps.Clone(first.start.values), false
	for i, k := range keySignals {
		changed = changed || values[k] != r.origin[i]
		values[k] = r.origin[i]
	}
	return edge(readings{values: values, bad: first.start.bad}, first.start, r.originAt, first.from, 0), changed
}

func (r *recorder) tail() (run, bool) {
	start, end := r.snapshot(), readings{values: maps.Clone(r.cur.values), bad: r.cur.bad}
	changed := r.flags != 0 || start.bad != end.bad
	for _, k := range keySignals {
		changed = changed || start.values[k] != end.values[k]
	}
	return edge(start, end, r.runs[len(r.runs)-1].to, r.group, r.flags), changed
}

func edge(start, end readings, from, to float64, f flags) run {
	return run{mode: modeEdge, start: start, end: end, from: from, to: to, covered: min(to-from, freshLimit), flags: f}
}
