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

// meter integrates V·I with the trapezoid rule. Positive current leaves the pack.
type meter struct {
	at, power, rate float64
	valid           bool
	acc             tally
}

func (m *meter) sample(t, power, rate float64) {
	if m.valid && t > m.at && t-m.at <= stepLimit {
		m.add((t-m.at)/3600, m.power, power, (rate+m.rate)/2)
		m.acc.time += t - m.at
	}
	m.at, m.power, m.rate, m.valid = t, power, rate, true
}

// add integrates one linear step of h hours. A sign change splits it at zero, and each side
// takes its share of the step's sampling and quantization bounds by time.
func (m *meter) add(h, p0, p1, rate float64) {
	spread, quant := math.Abs(p1-p0)/2*h, rate*h
	if p0*p1 >= 0 {
		f := flow{math.Abs(p0+p1) / 2 * h, spread, quant}
		if p0+p1 >= 0 {
			m.acc.out = m.acc.out.plus(f)
		} else {
			m.acc.in = m.acc.in.plus(f)
		}
		return
	}
	x := p0 / (p0 - p1)
	first := flow{math.Abs(p0) / 2 * h * x, spread * x, quant * x}
	second := flow{math.Abs(p1) / 2 * h * (1 - x), spread * (1 - x), quant * (1 - x)}
	if p0 > 0 {
		m.acc.out, m.acc.in = m.acc.out.plus(first), m.acc.in.plus(second)
	} else {
		m.acc.in, m.acc.out = m.acc.in.plus(first), m.acc.out.plus(second)
	}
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
	c := &CrossCheck{Coverage: min(100, 100*u.tally.time/span)}
	scale := max(1, span/u.tally.time)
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
