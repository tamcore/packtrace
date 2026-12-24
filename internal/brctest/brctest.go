// Package brctest writes synthetic Car Scanner recordings for tests. The binary does not contain it.
package brctest

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The format is spelled out here again, so that tests share no constants with the decoder.
const (
	ChannelTag  uint32 = 0x00d56190
	SampleTag   uint32 = 0x01274350
	FaultTag    uint32 = 0x16e13228
	PositionTag uint32 = 0x1f76fb5c

	Magic       = "CARSCANNERRECORD"
	unknownUnit = 999

	longHeader = "SECONDS;PID;VALUE;UNITS\n"
	day        = 24 * 3600.0
)

var unitCodes = map[string]int32{"": 0, "km": 3, "°": 7, "V": 10, "%": 14, "℃": 15, "m": 20, "mV": 49, "A": 59,
	"kWh": 60, "Wh": 61, "Ah": 62}

// Metadata that must never leave the raw input. The port and the position are not valid, so nothing else in a page or a
// log looks like them.
const (
	VIN      = "CANARYVNX00000001"
	Vehicle  = "canary-vehicle"
	Model    = "Skoda Enyaq canary-profile"
	Adapter  = "canary-adapter 192.0.2.77:canary-port"
	Fault    = `{"code":"canary-fault"}`
	Short    = "canary-short"
	Position = 912345.678901
)

// Canaries lists text of every metadata field in lower case. "canary" also covers the port.
var Canaries = []string{"canary", "192.0.2.77", "912345."}

// Channel is one recorded signal. Unit is written as in the CSV export.
type Channel struct{ Label, Unit string }

// Sample belongs to the channel with the index Channel. At counts seconds from the start.
type Sample struct {
	At      float64
	Channel int
	Value   float64
}

// Recording is one synthetic session that every format can hold. Samples are in the order of the native file.
type Recording struct {
	Start      time.Time
	VIN, Model string
	Channels   []Channel
	Samples    []Sample
	Places     []Place
}

// FromLong reads a synthetic long CSV with times from zero. A value that is no number becomes NaN.
func FromLong(src string, start time.Time) Recording {
	r := Recording{Start: start, VIN: VIN, Model: Model}
	for line := range strings.Lines(strings.TrimPrefix(src, longHeader)) {
		f := strings.Split(strings.TrimSpace(line), ";")
		at, err := strconv.ParseFloat(f[0], 64)
		if err != nil || len(f) != 4 {
			panic("not a long CSV row")
		}
		v, err := strconv.ParseFloat(f[2], 64)
		if err != nil {
			v = math.NaN()
		}
		r.Add(at, Channel{f[1], f[3]}, v)
	}
	return r
}

// Add appends a sample and defines its channel when it is new.
func (r *Recording) Add(at float64, c Channel, v float64) {
	i := slices.Index(r.Channels, c)
	if i < 0 {
		i = len(r.Channels)
		r.Channels = append(r.Channels, c)
	}
	r.Samples = append(r.Samples, Sample{at, i, v})
}

// Jumps is a discharge from 90 to 20 % for a pack of 77 kWh with n single readings of 5 % between good ones.
func Jumps(n int) Recording {
	const energy = "kWh"
	r := Recording{Start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), VIN: VIN, Model: Model}
	for i := range 4*n + 1 {
		at, share := float64(i), float64(i)/float64(4*n)
		charge := math.Round(90 - 70*share)
		if i%4 == 2 {
			charge = 5
		}
		r.Add(at, Channel{"[8C.BMS] State of charge Display", "%"}, charge)
		if i%40 == 0 || i%40 == 22 { // beside a good and beside a wrong reading
			r.Add(at, Channel{"[8C.BMS] Total accumulated charge (kWh)", energy}, 2000)
			r.Add(at, Channel{"[8C.BMS] Total accumulated discharge (kWh)", energy}, -3000-math.Round(5390*share)/100)
			r.Add(at, Channel{"[8C.BMS] Odometer", "km"}, float64(1000+i/40))
		}
	}
	return r
}

// BRC writes the native format with metadata canaries. A channel is defined just before its first sample.
func (r Recording) BRC() string {
	w, places := header(2, r.VIN, r.Model, r.Start), r.Places
	visited := func(at float64) {
		for ; len(places) > 0 && places[0].At <= at; places = places[1:] {
			w = w.Position(places[0])
		}
	}
	visited(0)
	w = w.Fault(r.Start, Fault)
	defined := map[int]bool{}
	for _, s := range r.Samples {
		visited(s.At)
		id := int32(7*s.Channel - 3)
		if c := r.Channels[s.Channel]; !defined[s.Channel] {
			code, ok := unitCodes[c.Unit]
			if !ok {
				code = unknownUnit
			}
			w = w.Channel(id, c.Label, code)
			defined[s.Channel] = true
		}
		w = w.Sample(s.At, id, s.Value)
	}
	visited(math.Inf(1))
	return string(w)
}

func (r Recording) midnight() float64 {
	return r.Start.Sub(r.Start.Truncate(24 * time.Hour)).Seconds()
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// Long writes the long CSV export with seconds since midnight. Samples without a finite value are left out.
func (r Recording) Long() string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(longHeader) + r.placeHeader(";"))
	for _, s := range r.timed() {
		c := r.Channels[s.Channel]
		fmt.Fprintf(&b, "%s;%s;%s;%s%s\n", number(r.midnight()+s.At), c.Label, number(s.Value), c.Unit,
			r.place(s.At, ";"))
	}
	return b.String()
}

// Wide writes the wide CSV export with one row per sample. Its clock has milliseconds and restarts at midnight.
func (r Recording) Wide(sep string) string {
	var b strings.Builder
	b.WriteString("time")
	for _, c := range r.Channels {
		b.WriteString(sep + c.Label + " (" + c.Unit + ")")
	}
	b.WriteString(r.placeHeader(sep))
	for _, s := range r.timed() {
		cells := make([]string, len(r.Channels))
		cells[s.Channel] = number(s.Value)
		ms := int(math.Round(math.Mod(r.midnight()+s.At, day) * 1000))
		fmt.Fprintf(&b, "%02d:%02d:%02d.%03d%s%s%s\n", ms/3600000, ms/60000%60, ms/1000%60, ms%1000, sep,
			strings.Join(cells, sep), r.place(s.At, sep))
	}
	return b.String()
}

func number(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// Raw is the beginning of a native recording. Every method returns it with one more part.
type Raw []byte

// Header writes everything before the first record.
func Header(version uint32, model string, start time.Time) Raw {
	return header(version, VIN, model, start)
}

func header(version uint32, vin, model string, start time.Time) Raw {
	return Raw(nil).Text(Magic).U32(version).Text(vin).Text(Vehicle).Text(model).Text(Adapter).Time(start)
}

func (w Raw) U32(v uint32) Raw  { return binary.LittleEndian.AppendUint32(w, v) }
func (w Raw) U64(v uint64) Raw  { return binary.LittleEndian.AppendUint64(w, v) }
func (w Raw) F64(v float64) Raw { return w.U64(math.Float64bits(v)) }

// Text writes a length and the bytes of s.
func (w Raw) Text(s string) Raw { return append(binary.AppendUvarint(w, uint64(len(s))), s...) }

// Time writes the wall clock of t in 100 ns ticks with the kind "unspecified".
func (w Raw) Time(t time.Time) Raw {
	return w.U64(uint64(t.Unix()-time.Time{}.Unix())*1e7 + uint64(t.Nanosecond()/100))
}

// Channel writes a channel definition with a canary as its short label.
func (w Raw) Channel(id int32, label string, unit int32) Raw {
	return w.U32(ChannelTag).U32(uint32(id)).Text(label).Text(Short).U32(uint32(unit))
}

// Sample writes one value of a channel.
func (w Raw) Sample(at float64, id int32, v float64) Raw {
	return w.U32(SampleTag).F64(at).U32(uint32(id)).F64(v)
}

// Fault writes a fault code record.
func (w Raw) Fault(at time.Time, text string) Raw { return w.U32(FaultTag).Time(at).Text(text) }
