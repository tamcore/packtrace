package battery

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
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
	// Open says that the profile declares no count. The grid then ends at the highest channel in the export.
	Open bool `json:",omitzero"`
}

func (g Grid) Span() float64 { return g.Max - g.Min }

// grid has one place per declared channel. Only an unknown count follows the highest channel read.
func (s readings) grid(base Signal, declared *int) Grid {
	size := 0
	if declared != nil {
		size = *declared
	} else {
		for k := range s.values {
			if k > base && k <= base+maxChannels {
				size = max(size, int(k-base))
			}
		}
	}
	g := Grid{Values: make([]float64, size), Present: make([]bool, size), Open: declared == nil}
	for i := range size {
		v, ok := s.values[base+Signal(i+1)]
		if !ok {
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
	// Context is nil in reports from before Packtrace stored it.
	Context *Context `json:",omitempty"`
	// Health is the state of health in % as the vehicle states it.
	Health string `json:",omitempty"`
}

func (s readings) point() Point {
	p := Point{
		Cells: s.grid(CellVoltage, s.cells), Temps: s.grid(Temperature, s.temps),
		Display: s.field(SoCDisplay, "%.1f"), Voltage: s.field(PackVoltage, "%.2f"),
		Maximum: s.field(MaxEnergy, "%.2f"), Stored: s.field(StoredEnergy, "%.2f"),
		Distance: s.field(Odometer, "%.0f"), Charge: s.field(ChargedEnergy, "%.2f"),
		Discharge: s.field(DischargedEnergy, "%.2f"), Bad: s.bad, Conflict: s.conflict(),
		SoC:     Channels{s.field(SoCDisplay, "%.1f"), s.field(SoCBMS, "%.1f"), s.field(SoCNormalized, "%.1f")},
		Context: s.context(), Health: s.field(HealthBMS, "%.1f"),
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
	p.Mismatch = p.Cells.Count > 0 && (s.differs(CellHigh, p.Cells.Max) || s.differs(CellLow, p.Cells.Min))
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
	ChargeCheck       *CrossCheck `json:",omitempty"` // Ah counters, nil without them
	Manual            *Manual     `json:",omitempty"`
	Excess            []string    `json:",omitempty"`
	Unmeasured        string      `json:",omitempty"` // why a partial report has no energy figures
	Misread           []string    `json:",omitempty"` // excluded wrong charge readings of a recording, or uncheckedNote
	Native            *Native     `json:",omitempty"` // set only for a native .brc recording
	Over              bool        `json:",omitempty"` // a displayed charge slightly above 100 % counts as 100 %
}

func (r Report) Warnings() []string {
	var w []string
	p := r.End
	if p.Bad || (r.Start != nil && r.Start.Bad) {
		w = append(w, "Some readings failed range or unit checks and were excluded.")
	}
	w = append(append(w, r.Excess...), r.Misread...)
	if r.Over {
		w = append(w, overNote)
	}
	if p.Conflict {
		w = append(w, "Charge readings disagree. Check the dashboard before comparing scans.")
	}
	if p.Cells.Count > 0 && p.Cells.Count < len(p.Cells.Values) {
		w = append(w, "The voltage grid has gaps. Its spread covers available groups only.")
	}
	if p.Coarse {
		w = append(w, "Cell readings appear rounded to 10 mV. Smaller differences are unresolved.")
	}
	if p.Mismatch {
		w = append(w, r.summaryWarning())
	}
	if r.Native != nil {
		w = append(w, r.Native.warnings()...)
	} else if r.CSV {
		w = append(w, "CSV channels are polled at different times. The final readings may be asynchronous.")
	}
	return append(append(w, r.manualWarnings()...), r.intervalWarnings()...)
}

// summaryWarning qualifies recordings, because older reports compared samples of any age.
func (r Report) summaryWarning() string {
	const text = "The BMS voltage summary differs from the individual group readings."
	if r.CSV {
		return text + " A recording reads them at different times, so this alone does not show an error."
	}
	return text
}

func (r Report) intervalWarnings() []string {
	if r.Selected < 0 {
		has := func(status string) bool {
			return slices.ContainsFunc(r.Intervals, func(iv Interval) bool { return iv.Status == status })
		}
		w := []string{"No interval passed every check."}
		switch {
		case slices.ContainsFunc(r.Intervals, func(iv Interval) bool { return iv.Confirmed }):
			w[0] += " You confirmed an interval. Select it to see its figures."
		case has(Ambiguous):
			w[0] += " Review and confirm one before using any figures."
		}
		if has(Unresolved) {
			w = append(w, "Select an unresolved interval to see its counters and enter dashboard readings.")
		}
		return w
	}
	if len(r.Intervals) < 2 && (len(r.Intervals) == 0 || r.Intervals[0].Status != Ambiguous) {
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

var (
	errCount  = errors.New("select one export or two ordered snapshots")
	errOneCSV = errors.New("a recording needs no second file. Upload one recording alone")
	// errSequence marks files that do not belong together in this order, for any vehicle.
	errSequence = errors.New("chronological order")

	errInconsistent = errors.New("inconsistent energy or charge change")
	errSmall        = errors.New("the charge and energy changes show no contradiction, but are too small for a " +
		"measurement")
)

// Analyze accepts one snapshot, two ordered snapshots or one recording.
func Analyze(files []string) (Report, error) {
	p, err := standard()
	if err != nil {
		return Report{}, err
	}
	return analyze(files, p)
}

func analyze(files []string, p *profile) (Report, error) {
	if len(files) < 1 || len(files) > 2 {
		return Report{}, errCount
	}
	files = slices.Clone(files)
	for i, f := range files {
		var err error
		if files[i], err = prepare(f); err != nil {
			return Report{}, err
		}
	}
	recorded := func(f string) bool {
		header, _, _ := strings.Cut(f, "\n")
		return isRecording(header)
	}
	if slices.ContainsFunc(files, recorded) {
		if len(files) != 1 {
			return Report{}, errOneCSV
		}
		return recording(files[0], p)
	}
	first, err := snapshot(files[0], p)
	if err != nil {
		return Report{}, err
	}
	if len(files) == 1 {
		return Report{Kind: "Snapshot", End: first.point(), Excess: excess(first), Over: first.over}, nil
	}
	last, err := snapshot(files[1], p)
	if err != nil {
		return Report{}, err
	}
	r, err := between(first, last)
	err = pairAdvice(err)
	if err != nil && p.unknown && !errors.Is(err, errSequence) {
		r, err = readingsOnly(first, last, err), nil
	}
	r.Excess, r.Over = excess(first, last), first.over || last.over
	return r, err
}

// pairAdvice adds what to do with two snapshots that give no measurement.
func pairAdvice(err error) error {
	switch {
	case errors.Is(err, errSmall):
		return fmt.Errorf("%w. Take the end snapshot after a longer drive or charge", err)
	case errors.Is(err, errInconsistent):
		return fmt.Errorf("%w. Use one uninterrupted session", err)
	}
	return err
}

const overNote = "The export has a displayed charge slightly above 100%. The app calculates this value in steps, and " +
	"the excess is less than one step. Packtrace uses 100%."

// excess describes the channels of all files that do not fit the declared counts.
func excess(files ...readings) []string {
	found := map[Signal]bool{}
	for _, f := range files {
		maps.Copy(found, f.excess)
	}
	var out []string
	for _, n := range files[0].spans() {
		more, highest := 0, Signal(0)
		for k := range found {
			if k > n.base && k <= n.base+maxChannels {
				more, highest = more+1, max(highest, k-n.base)
			}
		}
		if more > 0 {
			out = append(out, fmt.Sprintf("The profile expects %d %s. The export has %d more, up to number %d. "+
				"They are excluded.", *n.count, n.name, more, highest))
		}
	}
	return out
}

// between measures two readings. Contradictory charge channels at either end leave the window unresolved.
func between(a, b readings) (Report, error) {
	if a.conflict() || b.conflict() {
		return unresolved(a, b)
	}
	return interval(a, b)
}

func ordered(a, b readings, keys ...Signal) error {
	if !a.stamp.IsZero() && !b.stamp.IsZero() && !a.stamp.Before(b.stamp) {
		return fmt.Errorf("choose start and end snapshots in %w", errSequence)
	}
	da, x := a.values[Odometer]
	db, y := b.values[Odometer]
	if x && y && da > db {
		return fmt.Errorf("odometer moved backwards. Choose the snapshots in %w", errSequence)
	}
	for _, key := range keys {
		_, start := a.values[key]
		_, end := b.values[key]
		if !start || !end {
			return errors.New("both endpoints need displayed charge and both signed kWh counters")
		}
	}
	return nil
}

func interval(a, b readings) (Report, error) {
	if err := ordered(a, b, ChargedEnergy, DischargedEnergy, SoCDisplay); err != nil {
		return Report{}, err
	}
	r, err := measured(a, b)
	if err != nil {
		return Report{}, err
	}
	r.Kind, r.Projected, err = window(r.Drawn, r.Returned, a.values[SoCDisplay]-b.values[SoCDisplay], a.size)
	if err != nil {
		return Report{}, err
	}
	r.Energy = fmt.Sprintf("%.2f", math.Abs(r.Drawn-r.Returned))
	return r, nil
}

func measured(a, b readings) (Report, error) {
	start := a.point()
	r := Report{Start: &start, End: b.point(),
		Drawn:    a.values[DischargedEnergy] - b.values[DischargedEnergy],
		Returned: b.values[ChargedEnergy] - a.values[ChargedEnergy]}
	if r.Drawn < 0 || r.Returned < 0 {
		return Report{}, errors.New("cumulative counter reversed or reset")
	}
	return r, nil
}

const (
	// limitsPack is the net kWh of the pack for which the plausibility limits were chosen. They scale with the pack.
	limitsPack = 77.0
	mostEnergy = 1.1 // kWh per point for limitsPack
)

// excessive reports more net energy than a pack of the given size holds. An unknown size has no limit.
func excessive(net, size float64) bool { return size > 0 && math.Abs(net) > 95*size/limitsPack }

// tooMuch reports more net energy than a pack of the given size needs for a change in charge.
func tooMuch(net, change, size float64) bool {
	return math.Abs(net) > (mostEnergy*math.Abs(change)+3)*size/limitsPack
}

// trivial reports a drop in charge of at most 1 point whose net energy fits after rounding. An unknown size proves no
// contradiction, so it gets the limit of limitsPack.
func trivial(net, drop, size float64) bool {
	perPoint := mostEnergy * cmp.Or(size, limitsPack) / limitsPack
	return math.Abs(drop) <= rounding && net <= perPoint*(rounding+drop) && -net <= perPoint*(rounding-drop)
}

// window applies the charge and projection checks to one pair of charge readings. A pack of unknown size gets no
// projection, because nothing can show that the result is plausible.
func window(drawn, returned, drop, size float64) (string, string, error) {
	net := drawn - returned
	if math.Abs(drop) < 1 || net*drop <= 0 || excessive(net, size) || size > 0 && tooMuch(net, drop, size) {
		if trivial(net, drop, size) {
			return "", "", errSmall
		}
		return "", "", errInconsistent
	}
	kind := kindDischarge
	if drop < 0 {
		kind = kindRecharge
	}
	if math.Abs(drop) < 70 || size <= 0 {
		return kind, "", nil
	}
	v := 100 * net / drop
	if v < 15*size/limitsPack || v > 90*size/limitsPack {
		return "", "", errors.New("implausible projection for this pack. Verify counters")
	}
	if drop < 0 {
		return kind, "", nil
	}
	return kind, fmt.Sprintf("%.1f", v), nil
}
