package battery

import (
	"errors"
	"fmt"
	"math"
)

// Channels keeps every vehicle-reported charge signal as read, also when they disagree.
type Channels struct{ Display, BMS, Normalized string }

// Dashboard holds the charge percentages the user read from the instrument cluster.
type Dashboard struct{ Start, End float64 }

// Manual is the result of applying dashboard readings. Vehicle figures stay unchanged beside it.
type Manual struct {
	Dashboard
	Kind, Projected, Reason string
}

// unresolved measures counters for a pair whose charge channels disagree. It picks no charge channel. The counters
// of an unknown vehicle still need a displayed charge that moves with them, as in interval.
func unresolved(a, b readings) (Report, error) {
	if a.unknown {
		if _, err := interval(a, b); err != nil {
			return Report{}, err
		}
	}
	if err := ordered(a, b, ChargedEnergy, DischargedEnergy); err != nil {
		return Report{}, err
	}
	r, err := measured(a, b)
	if err != nil {
		return Report{}, err
	}
	net := r.Drawn - r.Returned
	if net == 0 || excessive(net, a.size) {
		return Report{}, errors.New("inconsistent energy change. Use one uninterrupted session")
	}
	r.Kind, r.Unresolved, r.Energy = direction(net), true, fmt.Sprintf("%.2f", math.Abs(net))
	return r, nil
}

// WithDashboard applies manual readings to the measured counters. A failed charge check becomes Manual.Reason.
// The stored profile p sets the limits.
func (r Report) WithDashboard(d Dashboard, p Profile) (Report, error) {
	if r.Start == nil || r.Energy == "" {
		return Report{}, errors.New("dashboard readings need measured energy between a start and an end")
	}
	for _, v := range []float64{d.Start, d.End} {
		if !(v >= 0 && v <= 100) {
			return Report{}, errors.New("dashboard readings must be between 0 and 100 %")
		}
	}
	m := Manual{Dashboard: d}
	var err error
	if m.Kind, m.Projected, err = window(r.Drawn, r.Returned, d.Start-d.End, p.size()); err != nil {
		m.Reason = err.Error()
	}
	r.Manual = &m
	return r, nil
}

func (r Report) manualWarnings() []string {
	switch {
	case r.Manual != nil && r.Manual.Reason != "":
		return []string{"Dashboard readings entered by the user fail the charge checks: " + r.Manual.Reason + "."}
	case r.Manual != nil:
		return []string{"The dashboard window uses readings entered by the user. Vehicle channels stay unchanged."}
	case r.Unresolved:
		return []string{"Displayed and BMS charge disagree. Enter the dashboard readings to compute a charge window. " +
			"Packtrace does not pick a channel."}
	}
	return nil
}
