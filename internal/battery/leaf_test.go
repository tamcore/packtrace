package battery

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/brctest"
)

const (
	z1Name = "Nissan Leaf ZE1 (2017-2025)"
	z0Name = "Nissan Leaf ZE0/AZE0 (2010-2017)"
	z1Volt = "Total Battery Voltage"
	z0Volt = "Battery voltage"
	z1Cell = "Cell Voltage "
	z0Cell = "Cell #"
)

func TestLeafRecordings(t *testing.T) {
	for _, c := range []struct {
		name, id, cells, temps, volts, amps string
		sensors                             int
	}{
		{z1Name, "nissan-leaf-ze1-en", z1Cell, "Battery Temperature ", z1Volt, "HV Battery Current", 3},
		{z0Name, "nissan-leaf-ze0-en", z0Cell, "Battery temperature #", z0Volt, "Battery current", 4},
	} {
		t.Run(c.id, func(t *testing.T) {
			rec := brctest.Recording{Start: midnight, Model: c.name}
			add := func(label, unit string, v float64) {
				rec.Add(1, brctest.Channel{Label: label, Unit: unit}, v)
			}
			for i := 1; i <= 96; i++ {
				add(fmt.Sprint(c.cells, i), unitMV, 4000+float64(i%2))
			}
			for i := 1; i <= c.sensors; i++ {
				add(fmt.Sprint(c.temps, i), "℃", float64(i-1))
			}
			add(c.volts, unitV, 384.05)
			add(c.amps, unitA, -8)
			add("Cell #97 shunt", unitMV, 4200)
			add("State of charge", unitPercent, 55)
			add("Battery health", unitPercent, 110)
			add("Battery capacity", unitAh, 150)
			add("Energy used", unitKWh, 15)
			if c.name == z1Name {
				add(z0Volt, unitV, 330)
				add("Odometer", unitKm, 12345)
			}
			checkLeaf(t, rec.BRC(), Ref{c.id, 1}, c.sensors)
		})
	}
}

func checkLeaf(t *testing.T, src string, want Ref, sensors int) {
	t.Helper()
	m := matched(t, Shipped, src)
	if len(m.Fits) != 0 || !slices.Equal(m.Mappings, []Ref{want}) {
		t.Fatalf("unexpected matches: %v, %v", m.Fits, m.Mappings)
	}
	if _, _, ok := Shipped.Decide(m, &defaultVariant); ok {
		t.Fatal("accepted a remembered Enyaq")
	}
	p, err := Shipped.Unidentified(want)
	if err != nil || p.Capacity != nil || p.Variant != (Ref{}) {
		t.Fatal(p, err)
	}
	r, err := Shipped.Analyze([]string{src}, p)
	if err != nil {
		t.Fatal(err)
	}
	distance := ""
	if want.ID == "nissan-leaf-ze1-en" {
		distance = "12345"
	}
	checkLeafReadings(t, r.End, sensors, distance)
	e := r.End
	if r.Native == nil || r.Start != nil || e.SoC != (Channels{}) || e.Health+e.Display+e.Maximum+e.Stored+
		r.Energy+r.Projected+e.Charge+e.Discharge != "" || r.Check != nil || r.ChargeCheck != nil {
		t.Fatal("unexpected charge, health or energy result")
	}
	has(t, everything(r, p), "Nissan Leaf", "1 mV", "health", "capacity")
}

func checkLeafReadings(t *testing.T, e Point, sensors int, distance string) {
	t.Helper()
	if e.Cells.Count != 96 || !e.Cells.Open || e.Temps.Count != sensors || !e.Temps.Open ||
		e.Temps.Min != 0 || e.Voltage != "384.05" || e.Bad {
		t.Fatalf("unexpected readings: %+v", e)
	}
	near(t, "cell voltage", e.Cells.Min, 4)
	near(t, "cell spread", e.Cells.Span(), 0.001)
	if e.Distance != distance || e.Context.Second == nil ||
		e.Context.Second.Sign != "" || e.Context.Second.Value != -8 {
		t.Fatal("wrong distance or current")
	}
}

func TestLeafNeedsTheMatchingNativeLayout(t *testing.T) {
	rec := brctest.Recording{Start: midnight}
	rec.Add(0, brctest.Channel{Label: z0Volt, Unit: unitV}, 375)
	p := Profile{Provenance: Unidentified, Mapping: Ref{"nissan-leaf-ze0-en", 1}}
	for _, name := range []string{"", "Nissan Leaf", "Other car", z1Name, z0Name + " extra"} {
		rec.Model = name
		snapshot := profileLine + " " + z0Name + "\n" + z0Volt + ": 375 V"
		for _, src := range []string{rec.BRC(), rec.Long(), rec.Wide(","), snapshot} {
			if _, err := Shipped.Match([]string{src}); err == nil {
				t.Errorf("matched generic label for %q", name)
			}
			if _, err := Shipped.Analyze([]string{src}, p); err == nil {
				t.Errorf("recalculated different layout for %q", name)
			}
		}
	}
	rec.Model = z1Name
	rec.Add(1, brctest.Channel{Label: voltage, Unit: unitV}, 375)
	if _, err := Shipped.Match([]string{rec.BRC()}); err == nil {
		t.Error("fell back to Enyaq on a Leaf recording")
	}
}

func TestLeafPartialRecording(t *testing.T) {
	rec := brctest.Recording{Start: midnight, Model: z1Name}
	rec.Add(0, brctest.Channel{Label: z1Cell + "1", Unit: unitV}, 4)
	rec.Add(1, brctest.Channel{Label: z1Cell + "2", Unit: unitMV}, 9000)
	rec.Add(2, brctest.Channel{Label: z1Cell + "3", Unit: unitMV}, math.NaN())
	if _, err := Shipped.Match([]string{rec.BRC()}); err == nil {
		t.Fatal("only invalid readings")
	}
	rec.Add(3, brctest.Channel{Label: z1Cell + "4", Unit: unitMV}, 4012)
	m := matched(t, Shipped, rec.BRC())
	p, err := Shipped.Unidentified(m.Mappings[0])
	if err != nil {
		t.Fatal(err)
	}
	r, err := Shipped.Analyze([]string{rec.BRC()}, p)
	if err != nil || !r.End.Bad || r.End.Cells.Count != 1 ||
		!slices.Equal(r.End.Cells.Present, []bool{false, false, false, true}) {
		t.Fatal(err, r.End)
	}
	if strings.Contains(lines(r.Headline(p)), "0 mV") || r.End.Temps.Count != 0 || r.End.Voltage != "" {
		t.Error("missing values should stay missing")
	}
}

func TestLeafNeedsBatteryReadings(t *testing.T) {
	rec := brctest.Recording{Start: midnight, Model: z1Name}
	rec.Add(0, brctest.Channel{Label: "Odometer", Unit: unitKm}, 12345)
	rec.Add(1, brctest.Channel{Label: z1Volt, Unit: unitV}, 0)
	if _, err := Shipped.Match([]string{rec.BRC()}); err == nil {
		t.Fatal("matched on mileage alone")
	}
	p, err := Shipped.Unidentified(leafZE1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Shipped.Analyze([]string{rec.BRC()}, p); err == nil {
		t.Fatal("recalculated on mileage alone")
	}
}
