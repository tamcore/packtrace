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

func shippedCurrent(t *testing.T, value string) store.Entry {
	t.Helper()
	r, err := battery.Analyze([]string{"[8C.BMS] DC Battery Current: " + value + " A"})
	if err != nil {
		t.Fatal(err)
	}
	return entry(r)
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
		ui.Render(w, ui.New(), ui.View{Suffix: "0001", Entry: &c.e}, 200)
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
		ui.Render(w, ui.New(), ui.View{Suffix: "0001", Entry: &e}, 200)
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
