package battery

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
)

const (
	jumpLimit   = 10.0 // percentage points between a wrong charge reading and both neighbors
	leastEnergy = 0.15 // kWh per point for limitsPack, the lower limit of the projection check
	rounding    = 1.0  // percentage points, the coarsest step of a displayed or BMS charge
	maxListed   = 10   // excluded readings listed per channel
)

// watched are the charge channels searched for single wrong readings.
var watched = [...]Signal{SoCDisplay, SoCBMS}

// reading is one charge sample with the counters known at its time.
type reading struct {
	at, value, in, out float64
	known              bool    // both counters had a sample
	since              float64 // from here on, a counter break makes the evidence unclear
}

// suspect is a reading that leaves the line of its neighbors and returns.
type suspect struct {
	before, at, after reading
	index             int
	wrong             bool
}

// watch holds the last two readings of one charge channel. Suspects before judged are decided.
type watch struct {
	older, last   reading
	count, judged int
	suspects      []suspect
}

// misreads lists the wrong readings of each watched channel in time order.
type misreads [len(watched)][]reading

func (m misreads) holds(key Signal, at float64) bool {
	i := slices.Index(watched[:], key)
	if i < 0 {
		return false
	}
	_, found := slices.BinarySearchFunc(m[i], at, func(r reading, at float64) int { return cmp.Compare(r.at, at) })
	return found
}

func (m misreads) lines() []string {
	var out []string
	for i, name := range [len(watched)]string{"displayed", "BMS"} {
		if len(m[i]) > 0 {
			out = append(out, describe(name, m[i]))
		}
	}
	return out
}

func describe(name string, list []reading) string {
	n := len(list)
	shown := list[:min(n, maxListed)]
	each := make([]string, len(shown))
	for i, r := range shown {
		each[i] = fmt.Sprintf("%.1f%% at %s", r.value, clock(r.at))
	}
	noun, rest := "reading was", ""
	if n > 1 {
		noun = "readings were"
	}
	if n > maxListed {
		rest = fmt.Sprintf(" and %d more", n-maxListed)
	}
	return fmt.Sprintf("%d %s charge %s excluded as wrongly decoded: %s%s. A single reading jumped by %.0f points or "+
		"more and returned, and the energy counters rule out this change. No estimate replaces it.",
		n, name, noun, strings.Join(each, ", "), rest, jumpLimit)
}

// observe adds a charge sample to its watch.
func (r *recorder) observe(key Signal, when, v float64) {
	i := slices.Index(watched[:], key)
	if i < 0 {
		return
	}
	w := &r.watches[i]
	next := r.counters(reading{at: when, value: v})
	if w.count >= 2 && jumps(w.older, w.last, next) {
		w.suspects = append(w.suspects, suspect{before: w.older, at: w.last, after: next, index: w.count - 1})
	}
	w.older, w.last, w.count = w.last, next, w.count+1
}

// counters adds the latest energy counters to a reading. Both count upwards here.
func (r *recorder) counters(s reading) reading {
	in, a := r.cur.values[ChargedEnergy]
	out, b := r.cur.values[DischargedEnergy]
	s.in, s.out, s.known, s.since = in, -out, a && b, min(s.at-holdLimit, r.polled())
	return s
}

// polled is the time up to which both energy counters are known.
func (r *recorder) polled() float64 { return min(r.stamps[ChargedEnergy], r.stamps[DischargedEnergy]) }

func jumps(a, b, c reading) bool {
	away, back := b.value-a.value, b.value-c.value
	return away*back > 0 && min(math.Abs(away), math.Abs(back)) >= jumpLimit &&
		b.at-a.at <= gapLimit && c.at-b.at <= gapLimit
}

// judge decides each suspect once both counters have a sample at or after its later neighbor. Only the end of the
// recording allows a slack in s for held counters, because no later sample can follow.
func (r *recorder) judge(slack float64) {
	for i := range r.watches {
		w := &r.watches[i]
		if w.count == 1 && !w.last.known && r.group-w.last.at <= holdLimit {
			w.last = r.counters(w.last)
		}
		for ; w.judged < len(w.suspects) && r.polled() >= w.suspects[w.judged].after.at-slack; w.judged++ {
			s := &w.suspects[w.judged]
			now := r.counters(reading{})
			s.wrong = s.before.known && r.broken < s.before.since &&
				s.ruledOut(now.in-s.before.in, now.out-s.before.out, r.lsb[ChargedEnergy], r.lsb[DischargedEnergy],
					r.cur.size)
		}
	}
}

// leastFor is the least energy in kWh that a change in charge of a pack with the given size needs after rounding.
// It is zero for an unknown size. Every change then fits, so nothing proves a reading wrong.
func leastFor(change, size float64) float64 {
	return leastEnergy * size / limitsPack * max(math.Abs(change)-rounding, 0)
}

// ruledOut needs a change between the neighbors that follows the net energy and one leg of the jump that has too
// little energy in its own direction.
func (s suspect) ruledOut(in, out, inStep, outStep, size float64) bool {
	fits := func(change float64) bool {
		if change > 0 {
			return in+inStep >= leastFor(change, size)
		}
		return out+outStep >= leastFor(change, size)
	}
	drift, net := s.after.value-s.before.value, in-out
	follows := math.Abs(drift) < rounding || math.Copysign(1, drift)*net+inStep+outStep >= leastFor(drift, size)
	return follows && !tooMuch(net, drift, size) &&
		(!fits(s.at.value-s.before.value) || !fits(s.after.value-s.at.value))
}

// wrong lists the readings to exclude. Adjacent suspects are not single, so all of them stay.
func (r *recorder) wrong() misreads {
	var m misreads
	for i, w := range r.watches {
		for j, s := range w.suspects {
			alone := (j == 0 || w.suspects[j-1].index < s.index-1) &&
				(j+1 == len(w.suspects) || w.suspects[j+1].index > s.index+1)
			if s.wrong && alone {
				m[i] = append(m[i], s.at)
			}
		}
	}
	return m
}
