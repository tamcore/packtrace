// Package battery reduces Car Scanner exports to canonical signals and analyzes them.
package battery

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

var errNoReadings = errors.New("no supported battery readings found. Check the Car Scanner profile and use English " +
	"sensor labels")

// readings holds canonical values. A missing signal has no key.
type readings struct {
	*profile
	values   map[Signal]float64 // without the numbered channels
	channels channels
	excess   map[Signal]bool // channels beyond the declared count, never part of values
	stamp    time.Time
	bad      bool
	over     bool // a displayed charge was slightly above its maximum
	// lag and energyLag are the seconds from the older Ah or kWh counter sample to the epoch of a recording.
	lag, energyLag float64
	apart          []Signal // cell limits of the vehicle that a recording sampled too long before or after the groups
}

func fresh(p *profile) readings {
	return readings{profile: p, values: make(map[Signal]float64), excess: make(map[Signal]bool)}
}

// exceeds reports a channel beyond the declared count, which the caller must drop. Only a valid reading is
// recorded, because placeholders say nothing about the pack.
func (s readings) exceeds(r rule, raw, unit string) bool {
	if !s.beyond(r.signal) {
		return false
	}
	if _, valid := r.decode(raw, unit); valid {
		s.excess[r.signal] = true
	}
	return true
}

func (s *readings) clone() readings {
	c := *s
	c.values, c.channels = maps.Clone(s.values), s.channels.share()
	return c
}

func decimal(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(s), ",", ".", 1), 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

var degrees = strings.NewReplacer("℃", unitC, "℉", unitF)

func unitName(s string) string { return degrees.Replace(strings.TrimSpace(s)) }

// decode returns a value in canonical unit and sign. Less than one step above the maximum counts as the maximum.
func (r rule) decode(raw, name string) (float64, bool) {
	v, valid := r.convert(raw, name)
	if r.above(v) {
		v = r.max
	}
	return v, valid && v >= r.min && v <= r.max
}

func (r rule) above(v float64) bool { return v > r.max && v < r.max+r.over }

// lowers reports a reading that decode changed to the maximum.
func (r rule) lowers(raw, name string) bool {
	v, valid := r.convert(raw, name)
	return valid && r.above(v)
}

func (r rule) convert(raw, name string) (float64, bool) {
	v, valid := decimal(raw)
	name = unitName(name)
	if !valid || !slices.Contains(r.units, name) {
		return 0, false
	}
	v = (v - units[name].offset) * units[name].scale
	if r.flip {
		v = 0 - v // unlike -v, never yields a negative zero
	}
	return v, true
}

// refusal says why decode rejected a key reading. It names the signal and what is allowed, but not the value.
func (e entry) refusal() error {
	low, high := e.rule.min, e.rule.max
	if e.rule.flip {
		low, high = 0-high, 0-low
	}
	reason := fmt.Sprintf("is not between %.0f and %.0f %s", low, high, quantities[e.rule.signal].unit)
	if _, numeric := decimal(e.value); !numeric {
		reason = "has a value that is not a number"
	} else if !slices.Contains(e.rule.units, unitName(e.unit)) {
		reason = "needs the unit " + strings.Join(e.rule.units, " or ")
	}
	return fmt.Errorf("%w: “%s” %s", errKeyValue, e.name, reason)
}

func snapshot(src string, p *profile) (readings, error) {
	s := fresh(p)
	for line := range strings.SplitSeq(src, "\n") {
		line = strings.TrimSpace(line)
		if stamp, ok := strings.CutPrefix(line, "All sensors "); ok {
			s.stamp, _ = time.Parse("02.01.2006 15:04:05", stamp)
		}
		key, val, ok := strings.Cut(line, ": ")
		if !ok {
			continue
		}
		r, known := p.rules[squash(key)]
		raw, unit, _ := strings.Cut(squash(val), " ")
		if !known || s.exceeds(r, raw, unit) {
			continue
		}
		parts := strings.Fields(val)
		if len(parts) != 2 {
			s.bad = true
			continue
		}
		v, valid := r.decode(parts[0], parts[1])
		if !valid {
			s.bad = true
			continue
		}
		if _, exists := s.at(r.signal); exists {
			return s, errors.New("duplicate sensor in snapshot")
		}
		s.set(r.signal, v)
		s.over = s.over || r.lowers(parts[0], parts[1])
	}
	if s.empty() {
		return s, errNoReadings
	}
	return s, nil
}

func (s readings) field(key Signal, format string) string {
	if v, ok := s.values[key]; ok {
		return fmt.Sprintf(format, v)
	}
	return ""
}

func (s readings) conflict() bool {
	d, ok := s.values[SoCDisplay]
	for _, k := range []Signal{SoCBMS, SoCNormalized} {
		if other, present := s.values[k]; ok && present && math.Abs(d-other) > 10 {
			return true
		}
	}
	return false
}
