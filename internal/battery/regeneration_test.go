package battery

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/brctest"
)

// braking discharges, puts energy back for four minutes, discharges again and ends with regeneration.
func braking(at int) float64 {
	if at >= 180 && at <= 420 || at == 600 {
		return -50
	}
	return 100
}

// recounted rewrites the values of some counters.
func recounted(src string, change func(float64) string, labels ...string) string {
	return edited(src, func(at int, label, line string) string {
		f := strings.Split(strings.TrimSpace(line), ";")
		v, err := strconv.ParseFloat(f[2], 64)
		if err != nil || !slices.Contains(labels, label) {
			return line
		}
		return fmt.Sprintf("%d;%s;%s;%s\n", at, label, change(v), f[3])
	})
}

func TestShippedRegeneration(t *testing.T) {
	coarse := func(v float64) string { return fmt.Sprintf("%.1f", v) }
	src := enyaqRide(braking)
	for name, in := range map[string]string{
		"exact counters": src,
		"coarse steps":   recounted(src, coarse, charged, discharged, vehicleAhIn, vehicleAhOut),
	} {
		for _, ref := range []Ref{enyaqTwo, enyaqThree} {
			want := released(t, ref, in)
			if want.Kind != kindDischarge || want.Check.Status != Consistent || want.ChargeCheck.Status != Consistent ||
				want.ChargeCheck.Input.Counter < 3 || want.ChargeCheck.Input.Integrated < 3 {
				t.Fatalf("%s, %s: %+v %+v", name, ref, want.Check, want.ChargeCheck)
			}
			c := want.Conditions(false)
			for _, label := range []string{currentLabel, secondLabel} {
				wantText(t, c, label, "Start 100 A, discharging; end 50 A, charging"+vehicle)
			}
			if !slices.Contains(c.Notes, directionLimit) {
				t.Errorf("%s: no limit of the evidence in %q", name, c.Notes)
			}
			for _, form := range layouts(in) {
				same(t, released(t, ref, form), want)
			}
			rec := brctest.FromLong(in, midnight)
			same(t, bare(released(t, ref, rec.BRC())), released(t, ref, rec.Long()))
		}
	}
}

func TestRegenerationWithoutCounterChangeIsInconsistent(t *testing.T) {
	still := func(v float64) func(float64) string { return func(float64) string { return fmt.Sprintf("%.4f", v) } }
	src := recounted(enyaqRide(braking), still(500), charged)
	r := released(t, enyaqThree, recounted(src, still(70), vehicleAhIn))
	for name, c := range map[string]*CrossCheck{"kWh": r.Check, "Ah": r.ChargeCheck} {
		if c.Status != Inconsistent || !strings.Contains(strings.Join(c.Reasons, " "), "charge counter") {
			t.Errorf("%s: %+v", name, c)
		}
	}
}

// The note belongs to the display. A saved report does not contain it, so its text can follow the evidence.
func TestDirectionLimitIsNotStored(t *testing.T) {
	r := released(t, enyaqThree, enyaqRide(braking))
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var saved Report
	if err = json.Unmarshal(data, &saved); err != nil || strings.Contains(string(data), "regeneration") {
		t.Fatal("a saved report contains the note", err)
	}
	if notes := saved.Conditions(true).Notes; !slices.Contains(notes, directionLimit) {
		t.Errorf("%q", notes)
	}
}
