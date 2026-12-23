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
	values map[Signal]float64
	excess map[Signal]bool // channels beyond the declared count, never part of values
	stamp  time.Time
	bad    bool
	lag    float64  // s from the older Ah counter sample to the epoch of a recording
	apart  []Signal // cell limits of the vehicle that a recording sampled too long before or after the groups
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

func (s readings) clone() readings {
	s.values = maps.Clone(s.values)
	return s
}

func decimal(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(s), ",", ".", 1), 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

var degrees = strings.NewReplacer("℃", unitC, "℉", unitF)

func unitName(s string) string { return degrees.Replace(strings.TrimSpace(s)) }

// decode returns a value in canonical unit and sign.
func (r rule) decode(raw, name string) (float64, bool) {
	v, valid := decimal(raw)
	name = unitName(name)
	if !valid || !slices.Contains(r.units, name) {
		return 0, false
	}
	v = (v - units[name].offset) * units[name].scale
	if r.flip {
		v = 0 - v // unlike -v, never yields a negative zero
	}
	return v, v >= r.min && v <= r.max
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
		if _, exists := s.values[r.signal]; exists {
			return s, errors.New("duplicate sensor in snapshot")
		}
		s.values[r.signal] = v
	}
	if len(s.values) == 0 {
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
