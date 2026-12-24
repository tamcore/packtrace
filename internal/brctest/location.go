package brctest

import (
	"cmp"
	"slices"
)

// Position is the latitude. Like it, these values are impossible, and the search for "912345." finds each of them.
const (
	Longitude = 5912345.25
	Altitude  = 7912345.5
)

// Place is one recorded position.
type Place struct{ At, Latitude, Longitude float64 }

// WithLocation adds position channels, position records before, between and after the samples, and a late altitude.
func (r Recording) WithLocation() Recording {
	r.Channels, r.Samples = slices.Clone(r.Channels), slices.Clone(r.Samples)
	end := r.Samples[len(r.Samples)-1].At
	altitude := Channel{"Altitude (GPS)", "m"}
	for i := range 5 {
		r.Add(end*float64(i)/4, altitude, Altitude)
	}
	r.Add(end, Channel{"LATITUDE", "°"}, Position)
	r.Add(end, Channel{"LONGTITUDE", "°"}, Longitude)
	r.Places = []Place{{0, Position, Longitude}, {end / 2, Position, -Longitude}, {end + 1, -Position, Longitude}}
	return r.Late(altitude.Label, 45)
}

// Late moves the samples of one channel to the place that they would have the given number of seconds later.
func (r Recording) Late(label string, by float64) Recording {
	arrival := func(s Sample) float64 {
		if r.Channels[s.Channel].Label == label {
			return s.At + by
		}
		return s.At
	}
	r.Samples = slices.SortedStableFunc(slices.Values(r.Samples), func(a, b Sample) int {
		return cmp.Compare(arrival(a), arrival(b))
	})
	return r
}

// timed returns the finite samples in time order, as the CSV exports have them.
func (r Recording) timed() []Sample {
	s := slices.DeleteFunc(slices.Clone(r.Samples), func(s Sample) bool { return !finite(s.Value) })
	slices.SortStableFunc(s, func(a, b Sample) int { return cmp.Compare(a.At, b.At) })
	return s
}

// place returns the CSV cells of the last position up to a time. Without positions there are no such columns.
func (r Recording) place(at float64, sep string) string {
	cells := ""
	for i, p := range r.Places {
		if i == 0 || p.At <= at {
			cells = sep + number(p.Latitude) + sep + number(p.Longitude)
		}
	}
	return cells
}

func (r Recording) placeHeader(sep string) string {
	if len(r.Places) == 0 {
		return "\n"
	}
	return sep + "LATITUDE" + sep + "LONGTITUDE\n"
}

// Position writes a position record.
func (w Raw) Position(p Place) Raw {
	return w.U32(PositionTag).F64(p.At).F64(p.Latitude).F64(p.Longitude)
}
