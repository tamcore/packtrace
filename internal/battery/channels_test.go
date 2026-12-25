package battery

import (
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/brctest"
)

func everyChannel(s readings) map[Signal]float64 {
	out := maps.Clone(s.values)
	for key := Signal(1); key <= Temperature+maxChannels+1; key++ {
		if v, ok := s.at(key); ok {
			out[key] = v
		}
	}
	return out
}

// Copies share their pages. A write must never change an earlier copy, and a copy must have all channels.
func TestCopiesOfReadingsAreIndependent(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	keys := []Signal{SoCDisplay, Odometer, CellVoltage + 1, CellVoltage + 64, CellVoltage + 65, CellVoltage + maxChannels,
		Temperature + 1, Temperature + 25, Temperature + 26, Temperature + maxChannels}
	for range 200 {
		live := fresh(nil)
		want := map[Signal]float64{}
		var copies []readings
		var wanted []map[Signal]float64
		for range 300 {
			switch rng.IntN(5) {
			case 0:
				copies, wanted = append(copies, live.clone()), append(wanted, maps.Clone(want))
			case 1: // a write to a copy, as the edges of a recording do
				if len(copies) > 0 {
					i, key, v := rng.IntN(len(copies)), keys[rng.IntN(len(keys))], rng.Float64()
					copies[i].set(key, v)
					wanted[i][key] = v
				}
			default:
				key, v := keys[rng.IntN(len(keys))], rng.Float64()
				live.set(key, v)
				want[key] = v
			}
		}
		copies, wanted = append(copies, live), append(wanted, want)
		for i := range copies {
			if got := everyChannel(copies[i]); !maps.Equal(got, wanted[i]) {
				t.Fatalf("copy %d: %v want %v", i, got, wanted[i])
			}
		}
	}
}

func TestReadingsKnowIfTheyAreEmpty(t *testing.T) {
	for _, key := range []Signal{SoCDisplay, CellVoltage + 7, Temperature + 999} {
		s := fresh(nil)
		if !s.empty() || s.highest(CellVoltage) != 0 {
			t.Error("new readings are not empty")
		}
		if s.set(key, 0); s.empty() || s.highest(key.kind()) != int(key-key.kind()) && key != SoCDisplay {
			t.Error(key, s.empty(), s.highest(key.kind()))
		}
	}
}

// apart compares each cell limit with the latest sample of every group.
func TestApartFollowsTheOldestAndTheNewestGroup(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	for range 2000 {
		r := &recorder{cur: fresh(nil), stamps: map[Signal]float64{}, misreads: misreads{}}
		now := 0.0
		for range rng.IntN(12) {
			now += float64(rng.IntN(5))
			key := []Signal{CellHigh, CellLow, CellVoltage + 1, CellVoltage + 3, CellVoltage + 40, Temperature + 2}[rng.IntN(6)]
			r.store(key, now, rng.Float64())
		}
		var want []Signal
		for _, limit := range []Signal{CellHigh, CellLow} {
			at, ok := r.stamps[limit]
			far := false
			for key, t := range r.stamps {
				far = far || ok && key > CellVoltage && key < Temperature && math.Abs(t-at) > holdLimit
			}
			if far {
				want = append(want, limit)
			}
		}
		if got := r.apart(); !slices.Equal(got, want) {
			t.Fatalf("%v: got %v want %v", r.stamps, got, want)
		}
	}
}

// Every set has a sample of another cell group, so a copy of all channels for each set would dominate the time.
func BenchmarkUnknownVehicleWithAllChannels(b *testing.B) {
	rec := brctest.Zigzag(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), brctest.VIN, maxChannels, maxChannels, 1)
	for i := range 20000 {
		at := float64(i+1) / 100
		cell := rec.Channels[i%maxChannels]
		rec.Add(at, cell, 3.7)
		rec.Add(at, brctest.Channel{Label: "[8C.BMS] State of charge Display", Unit: "%"}, 80)
		rec.Add(at, brctest.Channel{Label: "[8C.BMS] Total accumulated charge (kWh)", Unit: unitKWh}, 1000+float64(i/2)/100)
		rec.Add(at, brctest.Channel{Label: "[8C.BMS] Total accumulated discharge (kWh)", Unit: unitKWh}, -2000)
	}
	src := rec.BRC()
	p, err := Shipped.Unidentified(Shipped.Mappings[0].Ref)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for b.Loop() {
		_, _ = Shipped.Analyze([]string{src}, p)
	}
}

// The time for one set must not depend on the number of cell groups without a new sample.
func BenchmarkSetsWithoutANewCell(b *testing.B) {
	for _, cells := range []int{8, maxChannels} {
		b.Run(strconv.Itoa(cells), func(b *testing.B) {
			r := &recorder{cur: fresh(&profile{}), prev: fresh(&profile{}), stamps: map[Signal]float64{}}
			for n := range cells {
				r.store(CellVoltage+Signal(n+1), 0, 3.7)
			}
			r.store(CellHigh, 0, 3.7)
			r.store(CellLow, 0, 3.7)
			for b.Loop() {
				r.group++
				for _, key := range keySignals {
					r.store(key, r.group, 1)
				}
				if err := r.flush(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// An interval ends at the last complete set. A later sample must not change it.
func TestLaterSamplesDoNotChangeTheLastSet(t *testing.T) {
	r := &recorder{cur: fresh(&profile{}), prev: fresh(&profile{}), stamps: map[Signal]float64{}}
	for _, key := range keySignals {
		r.store(key, 0, 1)
	}
	r.store(CellVoltage+1, 0, 3.7)
	if err := r.flush(); err != nil {
		t.Fatal(err)
	}
	r.store(CellVoltage+1, 5, 3.9)
	last, _ := r.prev.at(CellVoltage + 1)
	if now, _ := r.cur.at(CellVoltage + 1); last != 3.7 || now != 3.9 {
		t.Errorf("last set %v, now %v", last, now)
	}
}
