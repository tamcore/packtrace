package report

import (
	"html"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

// fullEntry has every condition, contradictory charge levels and cell limits that differ from the groups.
func fullEntry(t *testing.T) store.Entry {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/snapshot.txt")
	if err != nil {
		t.Fatal(err)
	}
	r, err := battery.Analyze([]string{strings.Replace(string(raw), "-999999 A", "25.5 A", 1) +
		"\n[8C.BMS] HV Battery cell with highest voltage: 3.999 V" +
		"\n[8C.BMS] HV Battery cell with lowest voltage: 3.001 V"})
	if err != nil {
		t.Fatal(err)
	}
	return entry(r)
}

// staleGrids holds recordings whose cell groups are 5 minutes older than the limits that the vehicle states.
func staleGrids() map[string]string {
	const high, low = "[8C.BMS] HV Battery cell with highest voltage", "[8C.BMS] HV Battery cell with lowest voltage"
	const display = "[8C.BMS] State of charge Display"
	const in, out = "[8C.BMS] Total accumulated charge (kWh)", "[8C.BMS] Total accumulated discharge (kWh)"
	const group = "[8C.BMS] HV Battery cell voltage #00"
	return map[string]string{
		"long layout": "SECONDS;PID;VALUE;UNITS\n0;" + group + "1;3.9;V\n0;" + group + "2;3.7;V\n" +
			"0;" + display + ";80;%\n0;" + in + ";50;kWh\n0;" + out + ";-100;kWh\n" +
			"100;" + display + ";73;%\n100;" + in + ";50;kWh\n100;" + out + ";-105;kWh\n" +
			"200;" + display + ";67;%\n200;" + in + ";50;kWh\n200;" + out + ";-110;kWh\n" +
			"300;" + display + ";60;%\n300;" + in + ";50;kWh\n300;" + out + ";-115;kWh\n" +
			"300;" + high + ";3.812;V\n300;" + low + ";3.7;V",
		"wide layout": "time;" + group + "1 (V);" + group + "2 (V);" + display + " (%);" + in + " (kWh);" + out + " (kWh);" +
			high + " (V);" + low + " (V)\n" +
			"12:00:00;3.9;3.7;80;50;-100;;\n12:01:40;;;73;50;-105;;\n12:03:20;;;67;50;-110;;\n12:05:00;;;60;50;-115;3.812;3.7",
	}
}

func TestCellLimitsAreComparedInSnapshotsOnly(t *testing.T) {
	const control = "one snapshot"
	const later = " calculated from the groups, possibly sampled at another time"
	entries := map[string]store.Entry{control: entry(analyzeText(t, "[8C.BMS] HV Battery cell voltage #001: 3.9 V\n"+
		"[8C.BMS] HV Battery cell voltage #002: 3.7 V\n[8C.BMS] HV Battery cell with highest voltage: 3.812 V\n"+
		"[8C.BMS] HV Battery cell with lowest voltage: 3.7 V"))}
	for name, src := range staleGrids() {
		entries[name] = entry(analyzeText(t, src))
	}
	for name, e := range entries {
		high, low := "Start not available; end 3.812 V, 3.900 V"+later, "Start not available; end 3.700 V, 3.700 V"+later
		if name == control {
			high = "3.812 V, 88 mV below the 3.900 V calculated from the groups"
			low = "3.700 V, equal to the value calculated from the groups"
		}
		w := httptest.NewRecorder()
		if err := ui.Render(w, ui.New(), ui.View{Suffix: "0001", Entry: &e}, 200); err != nil {
			t.Fatal(err)
		}
		page := html.UnescapeString(w.Body.String())
		for label, want := range map[string]string{"Highest cell voltage": high, "Lowest cell voltage": low} {
			if !strings.Contains(page, "<dt>"+label+"</dt><dd>"+want+" <span>") {
				t.Errorf("%s: HTML lacks %q", name, want)
			}
			for _, sanitized := range []bool{false, true} {
				if !strings.Contains(bodyText(t, e, sanitized), drawnAs(label+": "+want+" (")) {
					t.Errorf("%s: PDF lacks %q, sanitized=%v", name, want, sanitized)
				}
			}
		}
	}
}

// drawnAs converts a text to the form that bodyText returns.
func drawnAs(s string) string { return squeeze(strings.ReplaceAll(ascii.Replace(s), "°", "\xb0")) }

// currentEntry holds one current reading. evidence marks the sign of the synthetic mapping as confirmed.
func currentEntry(t *testing.T, sign battery.Sign, value string, evidence bool) store.Entry {
	t.Helper()
	m := battery.Mapping{ID: "synthetic", Version: 1, Sources: []battery.Source{{
		Signal: battery.PackCurrent, Labels: []string{"Current"}, Units: []string{"A"}, Sign: sign, Min: -99, Max: 99}}}
	v := battery.Variant{Ref: m.Ref, Make: "Synthetic", Model: "One", Mapping: m.Ref}
	g := battery.Registry{Mappings: []battery.Mapping{m}, Variants: []battery.Variant{v}}
	if evidence {
		g.Directions = map[battery.Ref][]battery.Signal{m.Ref: {battery.PackCurrent}}
	}
	p, err := g.Apply(v.Ref, battery.ByHand)
	if err != nil {
		t.Fatal(err)
	}
	r, err := g.Analyze([]string{"Current: " + value + " A"}, p)
	if err != nil {
		t.Fatal(err)
	}
	return entry(r)
}

func analyzeText(t *testing.T, src string) battery.Report {
	t.Helper()
	r, err := battery.Analyze([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func shippedCurrent(t *testing.T, value string) store.Entry {
	t.Helper()
	return entry(analyzeText(t, "[8C.BMS] DC Battery Current: "+value+" A"))
}

func TestCurrentDirectionInHTMLAndPDF(t *testing.T) {
	const none = " A in the export, direction unknown"
	for _, c := range []struct {
		name, want string
		e          store.Entry
	}{
		{"shipped, positive", "25.5" + none, shippedCurrent(t, "25.5")},
		{"shipped, negative", "−25.5" + none, shippedCurrent(t, "-25.5")},
		{"shipped, noisy", "−12.34" + none, shippedCurrent(t, "-12.340000000000002")},
		{"verified, noisy", "12.34 A, discharging", currentEntry(t, battery.Same, "12.340000000000002", true)},
		{"no evidence", "−12" + none, currentEntry(t, battery.Opposite, "-12", false)},
		{"same, positive", "12 A, discharging", currentEntry(t, battery.Same, "12", true)},
		{"same, negative", "12 A, charging", currentEntry(t, battery.Same, "-12", true)},
		{"opposite, positive", "12 A, charging", currentEntry(t, battery.Opposite, "12", true)},
		{"opposite, negative", "12 A, discharging", currentEntry(t, battery.Opposite, "-12", true)},
	} {
		w := httptest.NewRecorder()
		if err := ui.Render(w, ui.New(), ui.View{Suffix: "0001", Entry: &c.e}, 200); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(html.UnescapeString(w.Body.String()), "<dt>Pack current</dt><dd>"+c.want+" <span>") {
			t.Errorf("%s: HTML lacks %q", c.name, c.want)
		}
		for _, sanitized := range []bool{false, true} {
			if !strings.Contains(bodyText(t, c.e, sanitized), drawnAs("Pack current: "+c.want+" (")) {
				t.Errorf("%s: PDF lacks %q, sanitized=%v", c.name, c.want, sanitized)
			}
		}
	}
}

func TestConditionsMatchInHTMLAndPDF(t *testing.T) {
	for name, e := range map[string]store.Entry{
		"all": fullEntry(t), "some": entry(analyze(t, "rounded.txt")), "none": entry(battery.Report{}),
		"pair": entry(pair(t, "conflict-start.txt", "conflict-end.txt")), "older": legacyEntry(t),
		"recording": entry(analyze(t, "constant.csv")), "unknown": unknownEntry(t),
	} {
		w := httptest.NewRecorder()
		if err := ui.Render(w, ui.New(), ui.View{Suffix: "0001", Entry: &e}, 200); err != nil {
			t.Fatal(err)
		}
		page, full, clean := html.UnescapeString(w.Body.String()), bodyText(t, e, false), bodyText(t, e, true)
		c, public := e.Conditions(false), e.Conditions(true).Rows
		if len(c.Rows)+len(c.Notes) == 0 {
			t.Errorf("%s: no conditions", name)
		}
		for _, r := range c.Rows {
			if !strings.Contains(page, "<dt>"+r.Label+"</dt><dd>"+r.Text+" <span>"+r.Origin+"</span></dd>") {
				t.Errorf("%s: HTML lacks %+v", name, r)
			}
			line := drawnAs(r.Label + ": " + r.Text + " (" + r.Origin + ")")
			if !strings.Contains(full, line) {
				t.Errorf("%s: PDF lacks %+v", name, r)
			}
			if strings.Contains(clean, line) != slices.Contains(public, r) {
				t.Errorf("%s: sanitized PDF is wrong about %+v", name, r)
			}
		}
		for _, n := range c.Notes {
			if !strings.Contains(page, n) || !strings.Contains(full, drawnAs(n)) {
				t.Errorf("%s: missing %q", name, n)
			}
		}
	}
}
