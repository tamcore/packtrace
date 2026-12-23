package battery

import (
	"encoding/csv"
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

const allKeys = 1<<len(keySignals) - 1

type flags uint8

const (
	flagConflict flags = 1 << iota
	flagStale
	flagRegen
	flagBrief
	flagNoOdometer
	flagReversed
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
	group     float64
	started   bool
	last      mark
	lastMove  float64
	flags     flags
	reversal  bool
	runs      []run
	meter     meter
	cuts      []cut
	lsb       map[Signal]float64
}

func longForm(src, header string) (*csv.Reader, error) {
	reader := csv.NewReader(strings.NewReader(src))
	if strings.Count(header, ";") > strings.Count(header, ",") {
		reader.Comma = ';'
	}
	reader.ReuseRecord = true
	cols, err := reader.Read()
	if err != nil || len(cols) < 4 {
		return nil, errors.New("invalid CSV header")
	}
	for i, want := range []string{"SECONDS", "PID", "VALUE", "UNITS"} {
		if !strings.EqualFold(strings.TrimSpace(cols[i]), want) {
			return nil, errors.New("expected SECONDS, PID, VALUE, UNITS")
		}
	}
	return reader, nil
}

func recording(src string, p *profile) (Report, error) {
	rec, err := record(src, p)
	if err != nil {
		return Report{}, err
	}
	report, err := summarize(rec.runs, steps{rec.lsb[ChargedEnergy], rec.lsb[DischargedEnergy]})
	report.Excess = excess(rec.cur)
	return report, err
}

// record streams a long-form CSV into runs. It keeps only the latest values and run boundaries.
func record(src string, p *profile) (*recorder, error) {
	header, _, _ := strings.Cut(src, "\n")
	reader, err := longForm(src, header)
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
			return nil, errors.New("malformed CSV row")
		}
		if err = rec.ingest(row); err != nil {
			return nil, err
		}
	}
	if _, err = rec.finish(); err != nil {
		return nil, err
	}
	return rec, nil
}

func (r *recorder) ingest(row []string) error {
	name := squash(row[1])
	rule, ok := r.cur.rules[name]
	if !ok || r.cur.exceeds(rule, row[2], row[3]) {
		return nil
	}
	key := rule.signal
	when, valid := decimal(row[0])
	if !valid || when < r.group {
		return errors.New("expected increasing elapsed seconds")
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
	v, valid := rule.decode(row[2], row[3])
	if !valid {
		if slices.Contains(keySignals[:], key) {
			return errors.New("invalid charge or counter reading")
		}
		r.cur.bad = true
		return nil
	}
	if old, seen := r.names[key]; seen && old != name {
		return errors.New("two source names for one signal. Export only one of them")
	}
	r.names[key] = name
	r.note(key, resolution(row[2])*units[unitName(row[3])].scale)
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
	r.reversal = r.reversal || seen && against(key, r.cur.values[key], v)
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
	if r.pending != allKeys {
		return nil
	}
	m, run := r.mark(), -1
	if r.started {
		if err := r.step(m); err != nil {
			return err
		}
		run = len(r.runs) - 1
	}
	r.attribute(m.at, run)
	r.started, r.last, r.pending, r.reversal = true, m, 0, false
	clear(r.prev.values)
	maps.Copy(r.prev.values, r.cur.values)
	r.prev.bad = r.cur.bad
	return nil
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

// note keeps the finest step written for the channels that bound the cross-check.
func (r *recorder) note(key Signal, step float64) {
	if key != PackVoltage && key != PackCurrent && key != ChargedEnergy && key != DischargedEnergy {
		return
	}
	if old, ok := r.lsb[key]; !ok || step < old {
		r.lsb[key] = step
	}
}

// power returns pack power and its quantization bound in kW while voltage and current are both fresh.
func (r *recorder) power() (float64, float64, bool) {
	v, okV := r.cur.values[PackVoltage]
	i, okI := r.cur.values[PackCurrent]
	if !okV || !okI || r.group-r.stamps[PackVoltage] > holdLimit || r.group-r.stamps[PackCurrent] > holdLimit {
		return 0, 0, false
	}
	return v * i / 1000, (r.lsb[PackVoltage]*math.Abs(i) + r.lsb[PackCurrent]*v) / 2000, true
}

// against reports a cumulative counter sample that moves opposite to its counting direction.
func against(key Signal, prev, v float64) bool {
	return key == ChargedEnergy && v < prev || key == DischargedEnergy && v > prev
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
		return nil, errors.New("missing or stale endpoint readings. Record all three signals together")
	}
	r.runs[len(r.runs)-1].end = r.snapshot()
	r.edges()
	return r.runs, nil
}
