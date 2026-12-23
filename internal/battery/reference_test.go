package battery

import (
	"strings"
	"testing"
)

func example(usable, gross float64) *Reference {
	return &Reference{Name: "Example pack", Source: "Example datasheet", Usable: usable, Gross: gross}
}

func lines(ls []Line) string {
	var b strings.Builder
	for _, l := range ls {
		b.WriteString(l.Label + ": " + l.Text + "\n")
	}
	return b.String()
}

func TestNewReference(t *testing.T) {
	if ref, err := NewReference("", "", 0, 0); ref != nil || err != nil {
		t.Fatal("empty configuration must mean no reference", ref, err)
	}
	ok, err := NewReference(" Example pack ", " Datasheet rev. 2 ", 80, 86)
	if err != nil || ok.Name != "Example pack" || ok.Source != "Datasheet rev. 2" {
		t.Fatal(ok, err)
	}
	for _, bad := range []Reference{{"", "s", 80, 0}, {"n", "", 80, 0}, {"n", "s", 0, 0}, {"n", "s", 5, 0},
		{"n", "s", 80, 70}, {"n", "s", 300, 0}, {"n", "s", 80, 400}} {
		if _, err := NewReference(bad.Name, bad.Source, bad.Usable, bad.Gross); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestMissingBenchmark(t *testing.T) {
	r, _ := Analyze([]string{sample(t, "rounded.txt")})
	b := r.Benchmark(nil)
	if b.Ratio != 0 || !strings.Contains(b.Reason, "No new-pack reference") {
		t.Fatalf("%+v", b)
	}
	text := lines(r.Validation(nil))
	if !strings.Contains(text, "No benchmark") || !strings.Contains(text, "not a certified state of health") {
		t.Fatal(text)
	}
}

func TestGatewayBenchmark(t *testing.T) {
	r, _ := Analyze([]string{sample(t, "rounded.txt")})
	ref := example(77, 0)
	b := r.Benchmark(ref)
	if b.Percent() != "94.8%" || !strings.Contains(b.Basis, "gateway") {
		t.Fatalf("%+v", b)
	}
	if b := r.Benchmark(&Reference{Name: "Big", Source: "s", Usable: 200}); b.Ratio != 0 || b.Reason == "" {
		t.Fatalf("incompatible reference used: %+v", b)
	}
	if !r.End.Coarse || !strings.Contains(strings.Join(r.Warnings(), " "), "10 mV") {
		t.Fatal("10 mV rounding not flagged")
	}
}

func TestHiddenReserveBenchmark(t *testing.T) {
	r, _ := Analyze([]string{sample(t, "constant.csv")})
	ref := example(80, 86)
	b := r.Benchmark(ref)
	if b.Percent() != "100.0%" || !strings.Contains(b.Basis, "projection") {
		t.Fatalf("%+v", b)
	}
	text := lines(r.Validation(ref))
	for _, want := range []string{"100.0 → 10.0%", "6.0 kWh", "Example datasheet", "not a certified state of health",
		"V·I 72.00 kWh ± 1.495 kWh", "Consistent", "Charger and wall losses"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	short, _ := Analyze([]string{sample(t, "start.txt"), sample(t, "end.txt")})
	short.Projected = ""
	if b := short.Benchmark(ref); b.Ratio != 0 || !strings.Contains(b.Reason, "projection") {
		t.Fatalf("%+v", b)
	}
}

func TestManualBenchmarkAndLines(t *testing.T) {
	r := conflictPair(t)
	ref := example(77, 0)
	if b := r.Benchmark(ref); b.Ratio != 0 {
		t.Fatalf("unresolved window benchmarked: %+v", b)
	}
	m, _ := r.WithDashboard(Dashboard{Start: 100, End: 12})
	if b := m.Benchmark(ref); b.Percent() != "94.4%" || !strings.Contains(b.Basis, "dashboard") {
		t.Fatalf("%+v", m.Benchmark(ref))
	}
	text := lines(m.Validation(ref))
	for _, want := range []string{"BMS 96.0%", "BMS 24.0%", "100.0 → 12.0%", "72.7 kWh", "continuous recording"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
}
