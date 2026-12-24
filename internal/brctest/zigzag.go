package brctest

import (
	"fmt"
	"time"
)

const (
	block     = "[8C.BMS] "
	pointKWh  = 0.77 // of one percentage point
	zigPoints = 5.0
	zigTime   = 60.0 // s
)

// Zigzag is a recording with many real intervals. A drive and an external charge follow each other, so that every set
// of key signals after the first one ends an interval. The other channels have one reading at the start.
func Zigzag(start time.Time, vin string, groups, sensors, sets int) Recording {
	r := Recording{Start: start, VIN: vin, Model: Model}
	for i := range groups {
		r.Add(0, Channel{fmt.Sprintf("%sHV Battery cell voltage #%03d", block, i+1), "V"}, 3.7+float64(i%50)/1000)
	}
	for i := range sensors {
		r.Add(0, Channel{fmt.Sprintf("%sHV Battery temp point %d", block, i+1), "℃"}, 20+float64(i%8)/4)
	}
	counter := func(of string) Channel { return Channel{block + "Total accumulated " + of + " (kWh)", "kWh"} }
	soc, in, out, km := 80.0, 1000.0, 2000.0, 6000.0
	for i := range sets {
		at := zigTime * float64(i)
		switch {
		case i%2 == 1:
			soc, out, km = soc-zigPoints, out+zigPoints*pointKWh, km+30
			r.Add(at, Channel{block + "Odometer", "km"}, km)
		case i > 0:
			soc, in = soc+zigPoints, in+zigPoints*pointKWh
		default:
			r.Add(at, Channel{block + "Odometer", "km"}, km)
		}
		r.Add(at, Channel{block + "State of charge Display", "%"}, soc)
		r.Add(at, counter("charge"), in)
		r.Add(at, counter("discharge"), -out)
	}
	return r
}
