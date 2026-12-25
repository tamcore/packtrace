package battery

import "slices"

// A counter moves in steps. If a recording has more sets than steps, a charge is a series of short runs with input and
// runs without a change. The rules below must not depend on that.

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

func (u run) short() bool { return u.mode == modeIdle && u.to-u.from < idleSplit }

// still reports a closed run in which no counter and no odometer moved. Shortly after a drive it counts as motion.
func (u run) still() bool {
	return u.mode == modeDrive && u.change(ChargedEnergy) == 0 && u.change(DischargedEnergy) == 0 &&
		u.change(Odometer) == 0
}

// joinCharges joins input across short rests, before a rule for the size of a charge applies.
func joinCharges(runs []run) []run {
	out := make([]run, 0, len(runs))
	for _, u := range runs {
		i := len(out) - 1
		if u.mode == modeCharge {
			for i >= 0 && (out[i].short() || out[i].still()) {
				i--
			}
		}
		if i < 0 || u.mode != modeCharge || out[i].mode != modeCharge {
			out = append(out, u)
			continue
		}
		for _, rest := range out[i+1:] {
			out[i] = out[i].join(rest)
		}
		out[i] = out[i].join(u)
		out = out[:i+1]
	}
	return out
}

// settle applies hysteresis: brief input joins the drive and short stops join a neighbour.
func settle(runs []run) []run {
	runs = joinCharges(runs)
	for i, u := range runs {
		if u.mode != modeCharge || u.settled || u.change(SoCDisplay) >= hysteresis {
			continue
		}
		runs[i].mode = modeDrive
		if u.change(ChargedEnergy)+u.change(DischargedEnergy) >= briefInput {
			runs[i].flags |= flagBrief
		} else if u.flags&flagStill != 0 {
			runs[i].flags |= flagMinor
		}
	}
	runs = collapse(runs)
	for i, u := range runs {
		if !u.short() {
			continue
		}
		if i > 0 && mergeable(runs[i-1].mode) {
			runs[i].mode = runs[i-1].mode
		} else if i+1 < len(runs) && mergeable(runs[i+1].mode) {
			runs[i].mode = runs[i+1].mode
		}
	}
	runs = collapse(runs)
	for i := range runs {
		runs[i].settled = true
	}
	return runs
}

// final reports a closed run that a later run cannot make part of a charge.
func (u run) final() bool {
	switch u.mode {
	case modeDrive:
		return !u.still()
	case modeIdle:
		return !u.short()
	}
	return u.mode != modeCharge
}

// settleClosed settles all runs up to the last final one, so that they need less space while the recording goes on. A
// later settle gives the same runs as without this call. It uses the memory of runs.
func settleClosed(runs []run) []run {
	start := 0
	for i := range runs {
		if runs[i].first = i; runs[i].settled {
			start = i
		}
	}
	tail := joinCharges(runs[start:])
	end := len(tail)
	for end > 0 && !tail[end-1].final() {
		end--
	}
	return append(append(runs[:start], settle(tail[:end])...), tail[end:]...)
}

// renumber follows the runs to their place after settleClosed.
func (m *meter) renumber(runs []run) {
	for i, c := range m.cuts {
		if c.run < 0 {
			continue
		}
		at, exact := slices.BinarySearchFunc(runs, c.run, func(u run, old int) int { return u.first - old })
		if !exact {
			at--
		}
		m.cuts[i].run = at
	}
}

// makeRoom settles the closed runs at the limit. It reports false if all of them are real changes of the direction.
func (r *recorder) makeRoom() bool {
	r.runs = settleClosed(r.runs)
	r.meter.renumber(r.runs)
	r.amps.renumber(r.runs)
	return len(r.runs) < maxRuns
}
