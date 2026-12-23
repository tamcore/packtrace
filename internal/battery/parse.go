// Package battery reduces Car Scanner exports to a fixed set of Enyaq signals.
package battery

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	bms        = "[8C.BMS] "
	display    = bms + "State of charge Display"
	soc        = bms + "State of charge BMS"
	normal     = "[01.ENG] Battery SoC (normalized)"
	voltage    = bms + "DC Battery voltage"
	current    = bms + "DC Battery Current"
	current2   = current + " #2"
	charged    = bms + "Total accumulated charge (kWh)"
	discharged = bms + "Total accumulated discharge (kWh)"
	distance   = bms + "Odometer"
	maximum    = "[19.Gate] Maximum energy content of the traction battery"
	stored     = "[19.Gate] HV Battery energy content"
	high       = bms + "HV Battery cell with highest voltage"
	low        = bms + "HV Battery cell with lowest voltage"
	cellPrefix = bms + "HV Battery cell voltage #"
	tempPrefix = bms + "HV Battery temp point "
)

type series struct {
	unit     string
	min, max float64
}

func spec(name string) (series, bool) {
	switch name {
	case display, soc, normal:
		return series{"%", 0, 100}, true
	case charged:
		return series{"kWh", 0, 1e7}, true
	case discharged:
		return series{"kWh", -1e7, 0}, true
	case maximum:
		return series{"Wh", 1000, 100000}, true
	case stored:
		return series{"Wh", 0, 100000}, true
	case distance:
		return series{"km", 0, 1e7}, true
	case voltage:
		return series{"V", 150, 500}, true
	case current, current2:
		return series{"A", -1500, 1500}, true
	case high, low:
		return series{"V", 1.5, 5}, true
	}
	if channel(name, cellPrefix, 96) > 0 {
		return series{"V", 1.5, 5}, true
	}
	if channel(name, tempPrefix, 24) > 0 {
		return series{"°C", -60, 100}, true
	}
	return series{}, false
}

func channel(name, prefix string, count int) int {
	v, ok := strings.CutPrefix(name, prefix)
	if !ok || len(v) > 3 {
		return 0
	}
	i, err := strconv.Atoi(v)
	if err != nil || i < 1 || i > count ||
		(prefix == cellPrefix && (len(v) != 3 || v[0] != '0')) || (prefix == tempPrefix && strconv.Itoa(i) != v) {
		return 0
	}
	return i
}

type readings struct {
	values map[string]float64
	stamp  time.Time
	bad    bool
}

func fresh() readings { return readings{values: make(map[string]float64)} }

func decimal(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(s), ",", ".", 1), 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func decode(key, n, u string) (float64, bool) {
	rule, ok := spec(key)
	v, valid := decimal(n)
	unit := strings.ReplaceAll(strings.TrimSpace(u), "℃", "°C")
	return v, ok && valid && unit == rule.unit && v >= rule.min && v <= rule.max
}

func snapshot(src string) (readings, error) {
	s := fresh()
	for line := range strings.SplitSeq(src, "\n") {
		line = strings.TrimSpace(line)
		if stamp, ok := strings.CutPrefix(line, "All sensors "); ok {
			s.stamp, _ = time.Parse("02.01.2006 15:04:05", stamp)
		}
		key, val, ok := strings.Cut(line, ": ")
		if !ok {
			continue
		}
		key = strings.Join(strings.Fields(key), " ")
		if _, known := spec(key); !known {
			continue
		}
		parts := strings.Fields(val)
		if len(parts) != 2 {
			s.bad = true
			continue
		}
		v, valid := decode(key, parts[0], parts[1])
		if !valid {
			s.bad = true
			continue
		}
		if _, exists := s.values[key]; exists {
			return s, errors.New("duplicate sensor in snapshot")
		}
		s.values[key] = v
	}
	if len(s.values) == 0 {
		return s, errors.New("no supported battery readings found. Check the Car Scanner profile and use English sensor labels")
	}
	return s, nil
}

func (s readings) field(key, format string, factor float64) string {
	if v, ok := s.values[key]; ok {
		return fmt.Sprintf(format, v*factor)
	}
	return ""
}

func (s readings) conflict() bool {
	d, ok := s.values[display]
	for _, k := range []string{soc, normal} {
		if other, present := s.values[k]; ok && present && math.Abs(d-other) > 10 {
			return true
		}
	}
	return false
}
