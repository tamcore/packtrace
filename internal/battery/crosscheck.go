package battery

import (
	"fmt"
	"math"
	"strings"
)

const (
	holdLimit   = 5.0  // s a voltage or current sample stays usable for a power sample
	stepLimit   = 60.0 // s between two power samples that may be joined
	calibration = 0.02 // assumed current sensor allowance as a share of integrated energy
	minCoverage = 50.0 // % of an interval covered by joined power samples
)

const (
	Consistent   = "consistent"
	Inconsistent = "inconsistent"
	Withheld     = "withheld"
	Unavailable  = "unavailable"
)

// flow accumulates one direction of integrated pack power in kWh.
type flow struct{ energy, spread, quant float64 }

func (f flow) plus(g flow) flow {
	return flow{f.energy + g.energy, f.spread + g.spread, f.quant + g.quant}
}

type tally struct {
	out, in flow
	time    float64
}

func (t tally) add(o tally) tally { return tally{t.out.plus(o.out), t.in.plus(o.in), t.time + o.time} }

// meter holds the last power sample and the energy integrated since the last epoch.
// Positive current leaves the pack.
type meter struct {
	at, power, rate float64
	valid           bool
	acc             tally
}

// cut marks an epoch inside an open step. Energy before it belongs to run; -1 drops it.
type cut struct {
	at  float64
	run int
}

// integrate returns one linear step of dt seconds from p0 to p1 kW. spread and rate are the step's sampling
// and quantization bounds in kW. A sign change splits the step at zero, each side taking its share by time.
func integrate(dt, p0, p1, spread, rate float64) tally {
	h := dt / 3600
	t := tally{time: dt}
	if p0*p1 >= 0 {
		f := flow{math.Abs(p0+p1) / 2 * h, spread * h, rate * h}
		if p0+p1 >= 0 {
			t.out = f
		} else {
			t.in = f
		}
		return t
	}
	x := p0 / (p0 - p1)
	first := flow{math.Abs(p0) / 2 * h * x, spread * h * x, rate * h * x}
	second := flow{math.Abs(p1) / 2 * h * (1 - x), spread * h * (1 - x), rate * h * (1 - x)}
	if p0 > 0 {
		t.out, t.in = first, second
	} else {
		t.in, t.out = first, second
	}
	return t
}

// sample joins a power sample to the previous one. Epochs inside the step split it by linear interpolation,
// and each part goes to the run of its epoch. The rest waits for the next epoch.
func (r *recorder) sample(t, power, rate float64) {
	m := &r.meter
	if m.valid && t > m.at && t-m.at <= stepLimit {
		spread, q := math.Abs(power-m.power)/2, (rate+m.rate)/2
		from, p0 := m.at, m.power
		for _, c := range r.cuts {
			pc := m.power + (power-m.power)*(c.at-m.at)/(t-m.at)
			if part := integrate(c.at-from, p0, pc, spread, q); c.run >= 0 {
				r.runs[c.run].tally = r.runs[c.run].tally.add(part)
			}
			from, p0 = c.at, pc
		}
		m.acc = m.acc.add(integrate(t-from, p0, power, spread, q))
	}
	r.cuts = r.cuts[:0]
	m.at, m.power, m.rate, m.valid = t, power, rate, true
}

// attribute gives the energy integrated up to an epoch to its run (-1 drops it). A step still open at the
// epoch is split when its closing sample arrives. Cuts of one run merge, so at most one is kept per run.
func (r *recorder) attribute(at float64, run int) {
	if run >= 0 {
		r.runs[run].tally = r.runs[run].tally.add(r.meter.acc)
	}
	r.meter.acc = tally{}
	if m := r.meter; !m.valid || at <= m.at || at-m.at > stepLimit {
		return
	}
	if n := len(r.cuts); n > 0 && r.cuts[n-1].run == run {
		r.cuts[n-1].at = at
		return
	}
	r.cuts = append(r.cuts, cut{at, run})
}

// resolution infers the reporting step of a decimal value from its written places.
func resolution(s string) float64 {
	s = strings.TrimSpace(strings.Replace(s, ",", ".", 1))
	_, frac, ok := strings.Cut(s, ".")
	if !ok {
		return 1
	}
	return math.Pow10(-len(frac))
}

// steps holds the counter resolutions in kWh.
type steps struct{ charge, discharge float64 }

// Comparison sets one counter against integrated V·I. All values are kWh.
type Comparison struct {
	Counter, Integrated                                float64
	Quantization, Sampling, Extrapolation, Calibration float64
}

func (c Comparison) Bound() float64 {
	return c.Quantization + c.Sampling + c.Extrapolation + c.Calibration
}

func (c Comparison) Agrees() bool { return math.Abs(c.Integrated-c.Counter) <= c.Bound()+1e-9 }

func compare(f flow, counter, step, scale float64) Comparison {
	integrated := f.energy * scale
	return Comparison{Counter: counter, Integrated: integrated, Quantization: f.quant*scale + step,
		Sampling: f.spread * scale, Extrapolation: integrated - f.energy, Calibration: calibration * integrated}
}

// CrossCheck compares output and input separately, so regeneration and charging never offset each other.
type CrossCheck struct {
	Output, Input Comparison
	Coverage      float64
	Status        string
	Reasons       []string `json:",omitempty"`
}

func (u run) check(drawn, returned float64, q steps) *CrossCheck {
	span := u.to - u.from
	if u.tally.time == 0 || span <= 0 {
		return &CrossCheck{Status: Unavailable,
			Reasons: []string{"No pack voltage and current samples within 60 s of each other."}}
	}
	c := &CrossCheck{Coverage: 100 * u.tally.time / span}
	scale := span / u.tally.time
	c.Output = compare(u.tally.out, drawn, q.discharge, scale)
	c.Input = compare(u.tally.in, returned, q.charge, scale)
	c.Status, c.Reasons = c.verdict()
	return c
}

func (c CrossCheck) verdict() (string, []string) {
	if c.Coverage < minCoverage {
		return Withheld, []string{fmt.Sprintf("Voltage and current cover only %.0f%% of the interval.", c.Coverage)}
	}
	counter := c.Output.Counter - c.Input.Counter
	integrated := c.Output.Integrated - c.Input.Integrated
	if counter*integrated < 0 {
		return Withheld, []string{"The current sign is opposite to the counters. " +
			"The channel may use the other sign convention. Packtrace does not flip it."}
	}
	var why []string
	if c.Coverage < 100 {
		why = append(why, fmt.Sprintf("%.0f%% of the interval is extrapolated from the mean power.", 100-c.Coverage))
	}
	status := Consistent
	if !c.Output.Agrees() {
		status, why = Inconsistent, append(why, "Integrated output differs from the discharge counter beyond the bound.")
	}
	if !c.Input.Agrees() {
		status, why = Inconsistent, append(why, "Integrated input differs from the charge counter beyond the bound.")
	}
	return status, why
}
