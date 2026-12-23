package battery

import (
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
)

func sample(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../../testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSnapshot(t *testing.T) {
	r, err := Analyze([]string{sample(t, "snapshot.txt")})
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != "Snapshot" || r.End.Cells.Count != 93 || r.End.Temps.Count != 24 ||
		r.End.Cells.Values[17] != 0 || r.End.Maximum == "" {
		t.Fatalf("%+v", r)
	}
	if len(r.Warnings()) < 3 || r.End.Display != "" || r.Energy != "" {
		t.Fatalf("unreliable readings: %+v", r)
	}
}

func TestDrive(t *testing.T) {
	for _, in := range [][]string{{sample(t, "start.txt"), sample(t, "end.txt")}, {sample(t, "drive.csv")}} {
		r, err := Analyze(in)
		if err != nil {
			t.Fatal(err)
		}
		if r.Kind != kindDischarge || r.Energy != driveEnergy || r.Projected != driveProjection ||
			math.Abs(r.Returned-5) > 0.001 {
			t.Fatalf("%+v", r)
		}
	}
}

func TestRejectInvalid(t *testing.T) {
	drive := sparseDrive
	for _, in := range [][]string{nil, {"nonsense"}, {sample(t, "end.txt"), sample(t, "start.txt")},
		{strings.ReplaceAll(drive, "-1045", "-900")}, {strings.ReplaceAll(drive, "-1079", "NaN")},
		{strings.ReplaceAll(drive, "7200;", "-1;")}, {strings.ReplaceAll(drive, "kWh", "Wh")}} {
		if _, err := Analyze(in); err == nil {
			t.Errorf("accepted %q", in)
		}
	}
}

func TestRechargeAndShortWindow(t *testing.T) {
	a, b := sample(t, "start.txt"), sample(t, "end.txt")
	a = strings.NewReplacer("100 %", "10 %", "1100 kWh", "970 kWh").Replace(a)
	b = strings.Replace(b, "10 %", "100 %", 1)
	r, err := Analyze([]string{a, b})
	if err != nil || r.Kind != kindRecharge || r.Projected != "" || r.Energy != "66.00" {
		t.Fatalf("%v %+v", err, r)
	}
}

func TestMixedCSVAndReset(t *testing.T) {
	raw := sparseDrive
	for in, want := range map[string]string{
		strings.Replace(raw, "55;%", "5;%", 1):       "[{Discharge ambiguous}]",
		strings.Replace(raw, "1102", "1099", 1):      "[{Reset excluded} {Discharge accepted}]",
		strings.Replace(raw, "-1079", "-900", 1):     "[{Discharge accepted} {Reset excluded}]",
		strings.Replace(raw, "6150", "6000", 1):      "[{Gap excluded} {Discharge accepted}]",
		strings.ReplaceAll(raw, "[8C.BMS] Odo", "x"): "[{Discharge accepted}]",
	} {
		r, err := Analyze([]string{densify(in)})
		if err != nil || fmt.Sprint(shape(r)) != want {
			t.Errorf("%v %v want %s", err, shape(r), want)
		}
	}
}

func TestFormats(t *testing.T) {
	r, err := Analyze([]string{"\ufeff" + bms + "HV Battery temp point 1: 0 ℃\r\n" + cellPrefix + "001: 3,854 V"})
	if err != nil || r.End.Cells.Max != 3.854 || r.End.Temps.Count != 1 || r.End.Coarse {
		t.Fatal(r, err)
	}
	if r.End.Cells.Span() != 0 || r.End.Maximum != "" {
		t.Error("unexpected single reading")
	}
}

func FuzzAnalyze(f *testing.F) {
	f.Add("SECONDS;PID;VALUE;UNITS")
	f.Add(display + ": 58 %")
	night := shift(epochs([]float64{0, 80, 2000, -3000, 1000}, []float64{60, 70, 2000, -3008, 1010}), daySeconds-30, true)
	f.Add(night)
	f.Add(widen(night, ","))
	f.Add(widen(night, ";"))
	f.Fuzz(func(t *testing.T, s string) {
		r, err := Analyze([]string{s})
		if err == nil && (r.End.Cells.Count > 96 || r.End.Temps.Count > 24) {
			t.Error("invalid channel count")
		}
		p, _ := standard()
		text, _ := prepare(s)
		if _, matchErr := gather(text, []map[string]rule{p.rules}); err == nil && matchErr != nil {
			t.Error("a readable export has no match", matchErr)
		}
	})
}
