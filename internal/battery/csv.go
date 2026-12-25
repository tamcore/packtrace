package battery

import (
	"errors"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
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
	errEndpoints = errors.New("fewer than two complete sets of displayed charge and both kWh counters. " +
		"Record all three signals together")
)

const allKeys = 1<<len(keySignals) - 1

type flags uint16

const (
	flagConflict flags = 1 << iota
	flagStale
	flagRegen
	flagBrief
	flagStill      // input without recent motion
	flagMinor      // brief input without motion, too small for flagBrief
	flagNoOdometer // a step without odometer
	flagUnproven   // input in such a step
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
	cellAt    []float64 // the latest sample of each cell group, NaN without one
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
	peakPower float64 // kW
	lsb       map[Signal]float64
	refused   bool    // a key reading of an unknown vehicle was invalid
	heard     float64 // time of the last set of counters, also beside an excluded displayed charge
	pause     float64 // s, the longest wait for such a set since the last epoch
	covered   float64 // s within freshLimit of such a set since the last epoch
	missed    uint8   // key signals excluded since the last set
	broken    float64 // time of the last counter reversal or conflicting duplicate
	watches   [len(watched)]watch
	crowded   bool // a watch had too many suspects, so nothing is excluded
	misreads  misreads
	day       time.Time // midnight before the start, zero for a CSV
	native    *Native
}

func recording(src string, p *profile) (Report, error) {
	rec, err := record(src, p)
	incomplete := p.unknown && errors.Is(err, errEndpoints) && !rec.cur.empty()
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
	report.Excess, report.Misread = excess(rec.cur), rec.misreads.lines()
	if rec.crowded {
		report.Misread, report.Algorithm = []string{uncheckedNote}, Algorithm+unchecked
	}
	report.Native, report.Over = rec.native, rec.cur.over
	if err != nil && p.unknown {
		report.Unmeasured, err = sentence(err), nil
	}
	return report, err
}

// record reads a recording a second time without its wrong charge readings, if it has any.
func record(src string, p *profile) (*recorder, error) {
	rec, err := replay(src, p, misreads{})
	if err != nil {
		return rec, err
	}
	wrong := rec.wrong()
	if len(wrong.lines()) == 0 {
		return rec, nil
	}
	rec, err = replay(src, p, wrong)
	if rec != nil {
		rec.crowded = false // the first reading completed the check
	}
	return rec, err
}

// replay streams a CSV recording into runs. It keeps only the latest values, run boundaries and suspects.
func replay(src string, p *profile, wrong misreads) (*recorder, error) {
	header, _, _ := strings.Cut(src, "\n")
	reader, samples, err := layout(src, header, p)
	if err != nil {
		return nil, err
	}
	rec := &recorder{cur: fresh(p), prev: fresh(p), stamps: map[Signal]float64{}, names: map[Signal]string{},
		lastMove: math.Inf(-1), originAt: math.Inf(1), lsb: map[Signal]float64{},
		broken: math.Inf(-1), misreads: wrong}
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
			return e.refusal()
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
	r.cur.over = r.cur.over || e.rule.lowers(e.value, e.unit)
	return nil
}

// store keeps the first of two samples with the same timestamp and flags a disagreement.
func (r *recorder) store(key Signal, when, v float64) {
	if r.misreads.holds(key, when) {
		if i := slices.Index(keySignals[:], key); i >= 0 {
			r.missed |= 1 << i
		}
		return
	}
	t, seen := r.stamps[key]
	if seen && t == when {
		if old, _ := r.cur.at(key); old != v {
			r.flags |= flagConflict
			r.broken = when
		}
		return
	}
	if seen && against(key, r.cur.values[key], v) {
		r.broken = when
		if slices.Contains(keySignals[:], key) {
			r.reversal = true
		} else {
			r.flags |= flagChargeReset
		}
	}
	r.observe(key, when, v)
	r.keep(key, when, v)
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
	r.cur.stamp = r.moment()
	r.judge(0)
	if p, q, ok := r.power(); ok {
		r.peakPower = max(r.peakPower, math.Abs(p))
		r.sample(r.group, p, q)
	}
	// A held value is no new sample. Joining it would bridge gaps and move zero crossings.
	if at, ok := r.stamps[PackCurrent]; ok && at == r.group {
		amps := r.cur.values[PackCurrent]
		r.peak = max(r.peak, math.Abs(amps))
		r.amps.sample(r.runs, chargeOf, r.group, amps, r.lsb[PackCurrent]/2)
	}
	if r.pending|r.missed != allKeys {
		return nil
	}
	r.hear()
	if r.pending != allKeys {
		r.pending, r.missed = 0, 0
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
	r.missed, r.pause, r.covered = 0, 0, 0
	clear(r.prev.values)
	maps.Copy(r.prev.values, r.cur.values)
	r.prev.channels = r.cur.channels.share()
	r.dropStale(&r.prev)
	r.prev.bad, r.prev.stamp = r.cur.bad, r.cur.stamp
	r.prev.lag = r.group - min(r.stamps[ChargedCharge], r.stamps[DischargedCharge])
	r.prev.energyLag = r.group - min(r.stamps[ChargedEnergy], r.stamps[DischargedEnergy])
	return nil
}

// dropStale removes currents from s that are too old to describe the present load. It also marks the cell limits of
// the vehicle that are too far in time from the group readings.
func (r *recorder) dropStale(s *readings) {
	s.apart = r.apart()
	for _, k := range []Signal{PackCurrent, SecondCurrent} {
		if !r.recent(k) {
			delete(s.values, k)
		}
	}
}

// hear divides the time between two epochs at every set of counters.
func (r *recorder) hear() {
	wait := r.group - r.heard
	r.pause, r.covered, r.heard = max(r.pause, wait), r.covered+min(wait, freshLimit), r.group
}

// moment is the wall clock of the current group. A CSV states no date.
func (r *recorder) moment() time.Time {
	if r.day.IsZero() {
		return time.Time{}
	}
	return r.day.Add(time.Duration(math.Round(r.group * 1e9)))
}

func (r *recorder) snapshot() readings {
	return r.prev.clone()
}

func (r *recorder) step(m mark) error {
	d := delta{dt: r.pause, covered: r.covered, charge: m.charge - r.last.charge,
		drawn: r.last.discharge - m.discharge, hasOdo: m.hasOdo && r.last.hasOdo}
	tick := d.hasOdo && m.odo > r.last.odo
	if tick {
		r.lastMove = m.at
	}
	d.recent = d.hasOdo && m.at-r.lastMove <= motionWindow
	d.moved = tick || d.recent && d.drawn >= d.charge
	mode, f := classify(d), r.flags|stepFlags(d, m.odo < r.last.odo)
	if r.reversal {
		mode = modeReset
	}
	r.flags = 0
	n := len(r.runs)
	if n == 0 || r.runs[n-1].mode != mode || mode == modeReset {
		snap := r.snapshot()
		if n > 0 {
			r.runs[n-1].end = snap
		}
		if n == maxRuns && !r.makeRoom() {
			return errors.New("too many direction changes. Split the recording")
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

func (r *recorder) finish() ([]run, error) {
	if err := r.flush(); err != nil {
		return nil, err
	}
	r.judge(holdLimit)
	if len(r.runs) == 0 {
		return nil, errEndpoints
	}
	r.runs[len(r.runs)-1].end = r.snapshot()
	r.edges()
	return r.runs, nil
}
