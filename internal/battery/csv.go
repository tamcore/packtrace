package battery

import (
	"errors"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
)

const (
	keySpread    = 30.0  // s between the three key signals of one epoch
	gapLimit     = 600.0 // s without samples while parked
	freshLimit   = 60.0  // s a sample counts as current
	motionWindow = 120.0 // s after the last odometer tick
	maxRuns      = 512
	maxElapsed   = 365 * 24 * 3600.0
)

// keySignals form one epoch once each has a fresh sample.
var keySignals = [...]Signal{SoCDisplay, ChargedEnergy, DischargedEnergy}

var (
	errOrder     = errors.New("expected increasing elapsed seconds")
	errMalformed = errors.New("malformed CSV row")
	errKeyValue  = errors.New("invalid charge or counter reading")
	errEndpoints = errors.New("missing or stale endpoint readings. Record all three signals together")
)

const allKeys = 1<<len(keySignals) - 1

type flags uint8

const (
	flagConflict flags = 1 << iota
	flagStale
	flagRegen
	flagBrief
	flagNoOdometer
	flagReversed
	flagChargeReset
)

type mark struct {
	at, soc, charge, discharge, odo float64
	hasOdo                          bool
}

// recorder keeps only the latest values, one epoch copy and run boundaries.
type recorder struct {
	cur, prev readings
	stamps    map[Signal]float64
	names     map[Signal]string
	keyAt     [len(keySignals)]float64
	origin    [len(keySignals)]float64
	originAt  float64
	pending   uint8
	clock     dayClock
	group     float64
	started   bool
	last      mark
	lastMove  float64
	flags     flags
	reversal  bool
	runs      []run
	meter     meter   // pack power
	amps      meter   // pack current
	peak      float64 // A
	lsb       map[Signal]float64
	refused   bool // a key reading of an unknown vehicle was invalid
}

func recording(src string, p *profile) (Report, error) {
	rec, err := record(src, p)
	incomplete := p.unknown && errors.Is(err, errEndpoints) && len(rec.cur.values) > 0
	if err != nil && !incomplete {
		return Report{}, err
	}
	if rec.refused {
		err = errKeyValue
	}
	if err != nil {
		return rec.readingsOnly(err), nil
	}
	report, err := summarize(rec.runs, rec.gauges())
	report.Excess = excess(rec.cur)
	if err != nil && p.unknown {
		report.Unmeasured, err = sentence(err), nil
	}
	return report, err
}

// record streams a CSV recording into runs. It keeps only the latest values and run boundaries.
func record(src string, p *profile) (*recorder, error) {
	header, _, _ := strings.Cut(src, "\n")
	reader, samples, err := layout(src, header, p)
	if err != nil {
		return nil, err
	}
	rec := &recorder{cur: fresh(p), prev: fresh(p), stamps: map[Signal]float64{}, names: map[Signal]string{},
		lastMove: math.Inf(-1), originAt: math.Inf(1), lsb: map[Signal]float64{}}
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errMalformed
		}
		if err = samples(rec, row); err != nil {
			return nil, err
		}
	}
	_, err = rec.finish()
	return rec, err
}

// ingest drops channels beyond the declared count before it reads their time, so they never move the clock.
func (r *recorder) ingest(e entry, parse func(string) (float64, error)) error {
	if r.cur.exceeds(e.rule, e.value, e.unit) {
		return nil
	}
	key := e.rule.signal
	at, err := parse(e.time)
	if err != nil {
		return err
	}
	when, valid := r.clock.elapsed(at)
	if !valid {
		return errOrder
	}
	if when > maxElapsed {
		return errors.New("elapsed seconds exceed one year. Split the recording")
	}
	if when > r.group {
		if err := r.flush(); err != nil {
			return err
		}
		r.group = when
	}
	v, valid := e.rule.decode(e.value, e.unit)
	if !valid {
		isKey := slices.Contains(keySignals[:], key)
		if isKey && !r.cur.unknown {
			return errKeyValue
		}
		r.refused = r.refused || isKey
		r.cur.bad = true
		return nil
	}
	if old, seen := r.names[key]; seen && old != e.name {
		return errors.New("two source names for one signal. Export only one of them")
	}
	r.names[key] = e.name
	r.note(key, resolution(e.value)*units[unitName(e.unit)].scale)
	r.store(key, when, v)
	return nil
}

// store keeps the first of two samples with the same timestamp and flags a disagreement.
func (r *recorder) store(key Signal, when, v float64) {
	t, seen := r.stamps[key]
	if seen && t == when {
		if r.cur.values[key] != v {
			r.flags |= flagConflict
		}
		return
	}
	if seen && against(key, r.cur.values[key], v) {
		if slices.Contains(keySignals[:], key) {
			r.reversal = true
		} else {
			r.flags |= flagChargeReset
		}
	}
	r.stamps[key] = when
	r.cur.values[key] = v
	i := slices.Index(keySignals[:], key)
	if i < 0 {
		return
	}
	if !seen {
		r.origin[i] = v
		r.originAt = min(r.originAt, when)
	}
	r.keyAt[i] = when
	r.pending |= 1 << i
}

func (r *recorder) mark() mark {
	v := r.cur.values
	odo, ok := v[Odometer]
	if slices.Max(r.keyAt[:])-slices.Min(r.keyAt[:]) > keySpread {
		r.flags |= flagStale
	}
	return mark{at: r.group, soc: v[SoCDisplay], charge: v[ChargedEnergy], discharge: v[DischargedEnergy],
		odo: odo, hasOdo: ok}
}

func (r *recorder) flush() error {
	if p, q, ok := r.power(); ok {
		r.sample(r.group, p, q)
	}
	// A held value is no new sample. Joining it would bridge gaps and move zero crossings.
	if at, ok := r.stamps[PackCurrent]; ok && at == r.group {
		amps := r.cur.values[PackCurrent]
		r.peak = max(r.peak, math.Abs(amps))
		r.amps.sample(r.runs, chargeOf, r.group, amps, r.lsb[PackCurrent]/2)
	}
	if r.pending != allKeys {
		return nil
	}
	m, run := r.mark(), -1
	if r.started {
		if err := r.step(m); err != nil {
			return err
		}
		run = len(r.runs) - 1
	} else {
		r.flags &^= flagChargeReset
	}
	r.attribute(m.at, run)
	r.started, r.last, r.pending, r.reversal = true, m, 0, false
	clear(r.prev.values)
	maps.Copy(r.prev.values, r.cur.values)
	r.dropStale(r.prev)
	r.prev.bad = r.cur.bad
	r.prev.lag = r.group - min(r.stamps[ChargedCharge], r.stamps[DischargedCharge])
	return nil
}

// dropStale removes currents from s that are too old to describe the present load.
func (r *recorder) dropStale(s readings) {
	for _, k := range []Signal{PackCurrent, SecondCurrent} {
		if !r.recent(k) {
			delete(s.values, k)
		}
	}
}

func (r *recorder) snapshot() readings {
	return r.prev.clone()
}

func (r *recorder) step(m mark) error {
	d := delta{dt: m.at - r.last.at, charge: m.charge - r.last.charge, drawn: r.last.discharge - m.discharge,
		hasOdo: m.hasOdo && r.last.hasOdo}
	tick := d.hasOdo && m.odo > r.last.odo
	if tick {
		r.lastMove = m.at
	}
	d.moved = tick || (d.hasOdo && m.at-r.lastMove <= motionWindow && d.drawn >= d.charge)
	mode, f := classify(d), r.flags|stepFlags(d, m.odo < r.last.odo)
	if r.reversal {
		mode = modeReset
	}
	r.flags = 0
	n := len(r.runs)
	if n == 0 || r.runs[n-1].mode != mode || mode == modeReset {
		if n == maxRuns {
			return errors.New("too many direction changes. Split the recording")
		}
		snap := r.snapshot()
		if n > 0 {
			r.runs[n-1].end = snap
		}
		r.runs = append(r.runs, run{mode: mode, start: snap, from: r.last.at, low: r.last.soc, high: r.last.soc})
	}
	r.runs[len(r.runs)-1].extend(m, d, f)
	return nil
}

// note keeps the finest step written for the channels that bound a cross-check.
func (r *recorder) note(key Signal, step float64) {
	switch key {
	case PackVoltage, PackCurrent, ChargedEnergy, DischargedEnergy, ChargedCharge, DischargedCharge:
	default:
		return
	}
	if old, ok := r.lsb[key]; !ok || step < old {
		r.lsb[key] = step
	}
}

// recent reports a signal whose latest sample is still usable.
func (r *recorder) recent(key Signal) bool {
	at, ok := r.stamps[key]
	return ok && r.group-at <= holdLimit
}

// power returns pack power and its quantization bound in kW while voltage and current are both fresh.
func (r *recorder) power() (float64, float64, bool) {
	if !r.recent(PackVoltage) || !r.recent(PackCurrent) {
		return 0, 0, false
	}
	v, i := r.cur.values[PackVoltage], r.cur.values[PackCurrent]
	return v * i / 1000, (r.lsb[PackVoltage]*math.Abs(i) + r.lsb[PackCurrent]*v) / 2000, true
}

// against reports a cumulative counter sample that moves opposite to its counting direction.
func against(key Signal, prev, v float64) bool {
	switch key {
	case ChargedEnergy, ChargedCharge:
		return v < prev
	case DischargedEnergy, DischargedCharge:
		return v > prev
	}
	return false
}

func stepFlags(d delta, reversed bool) flags {
	var f flags
	if d.moved && d.charge > 0 {
		f |= flagRegen
	}
	if !d.hasOdo {
		f |= flagNoOdometer
	} else if reversed {
		f |= flagReversed
	}
	return f
}

func (r *recorder) finish() ([]run, error) {
	if err := r.flush(); err != nil {
		return nil, err
	}
	if len(r.runs) == 0 {
		return nil, errEndpoints
	}
	r.runs[len(r.runs)-1].end = r.snapshot()
	r.edges()
	return r.runs, nil
}
