package battery

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

// Grid retains missing channels separately because zero Celsius is a real reading.
type Grid struct {
	Values   []float64
	Present  []bool
	Count    int
	Min, Max float64
}

func (g Grid) Span() float64 { return g.Max - g.Min }

func (s readings) grid(prefix string, count int) Grid {
	g := Grid{Values: make([]float64, count), Present: make([]bool, count)}
	for k, v := range s.values {
		i := channel(k, prefix, count) - 1
		if i < 0 {
			continue
		}
		if g.Count == 0 {
			g.Min, g.Max = v, v
		}
		g.Min, g.Max = math.Min(g.Min, v), math.Max(g.Max, v)
		g.Values[i], g.Present[i] = v, true
		g.Count++
	}
	return g
}

type Point struct {
	Cells, Temps                                                   Grid
	Display, Voltage, Maximum, Stored, Distance, Charge, Discharge string
	Bad, Conflict, Coarse, Mismatch                                bool
	SoC                                                            Channels
}

func (s readings) point() Point {
	p := Point{
		Cells: s.grid(cellPrefix, 96), Temps: s.grid(tempPrefix, 24),
		Display: s.field(display, "%.1f", 1), Voltage: s.field(voltage, "%.2f", 1),
		Maximum: s.field(maximum, "%.2f", 0.001), Stored: s.field(stored, "%.2f", 0.001),
		Distance: s.field(distance, "%.0f", 1), Charge: s.field(charged, "%.2f", 1),
		Discharge: s.field(discharged, "%.2f", 1), Bad: s.bad, Conflict: s.conflict(),
		SoC: Channels{s.field(display, "%.1f", 1), s.field(soc, "%.1f", 1), s.field(normal, "%.1f", 1)},
	}
	if p.Conflict {
		p.Display = ""
	}
	p.Coarse = p.Cells.Count > 0
	for _, v := range p.Cells.Values {
		if math.Abs(math.Round(v*100)-v*100) > 1e-6 {
			p.Coarse = false
		}
	}
	hi, h := s.values[high]
	lo, l := s.values[low]
	p.Mismatch = p.Cells.Count > 0 && ((h && math.Abs(hi-p.Cells.Max) > 0.011) || (l && math.Abs(lo-p.Cells.Min) > 0.011))
	return p
}

type Report struct {
	Kind              string
	Start             *Point
	End               Point
	Energy, Projected string
	Drawn, Returned   float64
	CSV               bool
	Algorithm         string      `json:",omitempty"`
	Intervals         []Interval  `json:",omitempty"`
	Selected          int         `json:",omitempty"`
	Unresolved        bool        `json:",omitempty"`
	Check             *CrossCheck `json:",omitempty"`
	Manual            *Manual     `json:",omitempty"`
}

func (r Report) Warnings() []string {
	var w []string
	p := r.End
	if p.Bad || (r.Start != nil && r.Start.Bad) {
		w = append(w, "Some readings failed range or unit checks and were excluded.")
	}
	if p.Conflict {
		w = append(w, "Charge readings disagree. Check the dashboard before comparing scans.")
	}
	if p.Cells.Count > 0 && p.Cells.Count < 96 {
		w = append(w, "The voltage grid has gaps. Its spread covers available groups only.")
	}
	if p.Coarse {
		w = append(w, "Cell readings appear rounded to 10 mV. Smaller differences are unresolved.")
	}
	if p.Mismatch {
		w = append(w, "The BMS voltage summary differs from the individual group readings.")
	}
	if r.CSV {
		w = append(w, "CSV channels are polled at different times. The final readings may be asynchronous.")
	}
	if r.Kind == kindDischarge && r.Projected == "" && !r.Unresolved {
		w = append(w, "Projection requires a discharge of at least 70 percentage points.")
	}
	return append(append(w, r.manualWarnings()...), r.intervalWarnings()...)
}

func (r Report) intervalWarnings() []string {
	if r.Selected < 0 {
		return []string{"No interval passed every check. Review and confirm one before using any figures."}
	}
	if len(r.Intervals) < 2 && (len(r.Intervals) == 0 || r.Intervals[0].Status == Accepted) {
		return nil
	}
	iv := r.Intervals[r.Selected]
	w := []string{fmt.Sprintf("Interval %d of %d (%s). Figures exclude the other intervals.",
		r.Selected+1, len(r.Intervals), iv.Span())}
	if iv.Status == Ambiguous {
		w = append(w, "Confirmed by the user despite: "+strings.Join(iv.Reasons, " "))
	}
	return w
}

// Analyze accepts one snapshot, two ordered snapshots or one single-session CSV.
func Analyze(files []string) (Report, error) {
	if len(files) < 1 || len(files) > 2 {
		return Report{}, errors.New("select one export or two ordered snapshots")
	}
	files = slices.Clone(files)
	for i := range files {
		files[i] = strings.TrimPrefix(strings.TrimSpace(files[i]), "\ufeff")
	}
	header, _, _ := strings.Cut(files[0], "\n")
	if strings.Contains(strings.ToUpper(header), "PID") && strings.Contains(strings.ToUpper(header), "VALUE") {
		if len(files) != 1 {
			return Report{}, errors.New("upload one CSV at a time")
		}
		return recording(files[0], header)
	}
	first, err := snapshot(files[0])
	if err != nil {
		return Report{}, err
	}
	if len(files) == 1 {
		return Report{Kind: "Snapshot", End: first.point()}, nil
	}
	last, err := snapshot(files[1])
	if err != nil {
		return Report{}, err
	}
	if first.conflict() || last.conflict() {
		return unresolved(first, last)
	}
	return interval(first, last)
}

func endpoints(a, b readings) error {
	if a.conflict() || b.conflict() {
		return errors.New("conflicting charge readings prevent a reliable comparison")
	}
	return ordered(a, b, charged, discharged, display)
}

func ordered(a, b readings, keys ...string) error {
	if !a.stamp.IsZero() && !b.stamp.IsZero() && !a.stamp.Before(b.stamp) {
		return errors.New("choose start and end snapshots in chronological order")
	}
	for _, key := range keys {
		_, start := a.values[key]
		_, end := b.values[key]
		if !start || !end {
			return errors.New("both endpoints need displayed charge and both signed kWh counters")
		}
	}
	da, x := a.values[distance]
	db, y := b.values[distance]
	if x && y && da > db {
		return errors.New("odometer moved backwards")
	}
	return nil
}

func interval(a, b readings) (Report, error) {
	if err := endpoints(a, b); err != nil {
		return Report{}, err
	}
	r, err := measured(a, b)
	if err != nil {
		return Report{}, err
	}
	r.Kind, r.Projected, err = window(r.Drawn, r.Returned, a.values[display]-b.values[display])
	if err != nil {
		return Report{}, err
	}
	r.Energy = fmt.Sprintf("%.2f", math.Abs(r.Drawn-r.Returned))
	return r, nil
}

func measured(a, b readings) (Report, error) {
	start := a.point()
	r := Report{Start: &start, End: b.point(),
		Drawn: a.values[discharged] - b.values[discharged], Returned: b.values[charged] - a.values[charged]}
	if r.Drawn < 0 || r.Returned < 0 {
		return Report{}, errors.New("cumulative counter reversed or reset")
	}
	return r, nil
}

// window applies the charge and projection checks to one pair of charge readings.
func window(drawn, returned, drop float64) (string, string, error) {
	net := drawn - returned
	if math.Abs(drop) < 1 || net*drop <= 0 || math.Abs(net) > 95 || math.Abs(net) > 1.1*math.Abs(drop)+3 {
		return "", "", errors.New("inconsistent energy or charge change. Use one uninterrupted session")
	}
	kind := kindDischarge
	if drop < 0 {
		kind = kindRecharge
	}
	if math.Abs(drop) < 70 {
		return kind, "", nil
	}
	v := 100 * net / drop
	if v < 15 || v > 90 {
		return "", "", errors.New("implausible projection for this pack. Verify counters")
	}
	if drop < 0 {
		return kind, "", nil
	}
	return kind, fmt.Sprintf("%.1f", v), nil
}
