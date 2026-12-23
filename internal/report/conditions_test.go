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
