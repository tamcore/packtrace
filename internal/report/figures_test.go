package report

import (
	"fmt"
	"html"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/brctest"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

const unknownPair = "unknown pair"

func fixtures(t *testing.T, names ...string) []string {
	t.Helper()
	out := make([]string, len(names))
	for i, n := range names {
		raw, err := os.ReadFile("../../testdata/" + n)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = string(raw)
	}
	return out
}

// unidentified imports files without a vehicle profile.
func unidentified(t *testing.T, files ...string) store.Entry {
	t.Helper()
	p, err := battery.Shipped.Unidentified(battery.Shipped.Mappings[0].Ref)
	if err != nil {
		t.Fatal(err)
	}
	return profiled(t, p, files...)
}

func profiled(t *testing.T, p battery.Profile, files ...string) store.Entry {
	t.Helper()
	r, err := battery.Shipped.Analyze(files, p)
	if err != nil {
		t.Fatal(err)
	}
	e := entry(r)
	e.Profile = p
	return e
}

func fewSignals(t *testing.T) store.Entry {
	t.Helper()
	return unidentified(t, "[8C.BMS] DC Battery voltage: 366.5 V")
}

// noCounters is a pair of an unknown vehicle without one counter at the end.
func noCounters(t *testing.T) store.Entry {
	t.Helper()
	files := fixtures(t, "start.txt", "end.txt")
	files[1] = strings.Replace(files[1], "Total accumulated charge", "Other", 1)
	return unidentified(t, files...)
}

// confirmed has a net reference and a user who confirmed it, so only the evidence for the figure is missing.
func confirmed(t *testing.T, names ...string) store.Entry {
	t.Helper()
	p, err := battery.Shipped.Apply(battery.Shipped.Default, battery.Confirmed)
	if err != nil || p.Capacity == nil {
		t.Fatal(p, err)
	}
	return profiled(t, p, fixtures(t, names...)...)
}

func htmlOf(e store.Entry) string {
	w := httptest.NewRecorder()
	if err := ui.Render(w, ui.New(), ui.View{Suffix: "0001", Entry: &e}, 200); err != nil {
		panic(err)
	}
	return html.UnescapeString(w.Body.String())
}

func printed(e store.Entry, s string) string {
	return squeeze(newPage(e, false).encode(ascii.Replace(s)))
}

func checkHTML(t *testing.T, name string, e store.Entry) {
	t.Helper()
	page := htmlOf(e)
	want := e.Summary()
	for _, l := range e.Headline() {
		want = append(want, "<small>"+l.Label+"</small><strong>"+l.Text+"</strong>")
	}
	for _, l := range e.Validation() {
		want = append(want, "<dt>"+l.Label+"</dt><dd>"+l.Text+"</dd>")
	}
	for _, s := range want {
		if !strings.Contains(page, s) {
			t.Errorf("%s: HTML lacks %q", name, s)
		}
	}
}

func TestFiguresMatchInHTMLAndPDF(t *testing.T) {
	healthy := confirmed(t, "rounded.txt")
	healthy.End.Health = "91.5"
	for name, e := range map[string]store.Entry{
		"gateway": confirmed(t, "rounded.txt"), "drive": confirmed(t, "constant.csv"), "health": healthy,
		unknownPair: unidentified(t, fixtures(t, "start.txt", "end.txt")...), "readings": noCounters(t),
		"unknown drive": unidentified(t, fixtures(t, "constant.csv")...), "few": fewSignals(t), "older": legacyEntry(t),
	} {
		checkHTML(t, name, e)
		var want []string
		for _, l := range e.Headline() {
			want = append(want, strings.ToUpper(l.Label)+l.Text)
		}
		for _, l := range e.Validation() {
			want = append(want, l.Label+l.Text)
		}
		for _, sanitized := range []bool{false, true} {
			all := bodyText(t, e, sanitized)
			for _, s := range slices.Concat(want, e.Summary()) {
				if !strings.Contains(all, printed(e, s)) {
					t.Errorf("%s sanitized=%v: PDF lacks %q", name, sanitized, s)
				}
			}
		}
	}
}

func formats(t *testing.T, e store.Entry) map[string]string {
	t.Helper()
	return map[string]string{"HTML": squeeze(htmlOf(e)), "PDF": bodyText(t, e, false),
		"sanitized PDF": bodyText(t, e, true)}
}

// The net reference is confirmed. The gateway maximum still gets no ratio, because nobody knows what it covers.
func TestConfirmedGatewayMaximumHasNoRatio(t *testing.T) {
	for format, text := range formats(t, confirmed(t, "rounded.txt")) {
		for _, want := range []string{"73.00 kWh", "No benchmark", "undocumented", "estimate by the vehicle",
			"not a certified state of health"} {
			if !strings.Contains(text, squeeze(want)) {
				t.Errorf("%s lacks %q", format, want)
			}
		}
		for _, bad := range []string{"94.8", "77kWh", "77.0", "% of", "State of health reported"} {
			if strings.Contains(text, squeeze(bad)) {
				t.Errorf("%s shows %q", format, bad)
			}
		}
	}
}

func TestUnknownVehicleClaimsNothing(t *testing.T) {
	for name, e := range map[string]store.Entry{
		unknownPair: unidentified(t, fixtures(t, "start.txt", "end.txt")...), "readings": noCounters(t),
		"unknown drive": unidentified(t, fixtures(t, "constant.csv")...), "few": fewSignals(t),
	} {
		bad := []string{"77", "71.1 kWh", "80.0 kWh", "of 96", "of 24", "skoda-enyaq-77", "Net pack energy",
			"NET PACK ENERGY", "<strong> kWh", "discharging"}
		if e.Energy == "" {
			bad = append(bad, ">0.00 kWh", "CHANGE0.00 kWh", "counter 0.00 kWh")
		}
		for format, text := range formats(t, e) {
			for _, s := range bad {
				if strings.Contains(text, squeeze(s)) {
					t.Errorf("%s %s shows %q", name, format, s)
				}
			}
		}
		if form := strings.Contains(htmlOf(e), `name="start" type="number"`); form != (e.Energy != "") {
			t.Errorf("%s: dashboard form shown: %v", name, form)
		}
	}
}

// conflicting has a net discharge of 8 kWh. The BMS charge contradicts the displayed charge at the end.
func conflicting(t *testing.T, from, to string) store.Entry {
	t.Helper()
	const in, out = "[8C.BMS] Total accumulated charge (kWh): ", "[8C.BMS] Total accumulated discharge (kWh): "
	return unidentified(t, from+"\n"+in+"100 kWh\n"+out+"-100 kWh",
		to+"\n[8C.BMS] State of charge BMS: 80 %\n"+in+"101 kWh\n"+out+"-109 kWh")
}

// rising is a recording with a discharge of 10 kWh while the displayed charge rises.
func rising(t *testing.T) store.Entry {
	t.Helper()
	var b strings.Builder
	b.WriteString("SECONDS;PID;VALUE;UNITS\n")
	for i := range 11 {
		fmt.Fprintf(&b, "%d;[8C.BMS] State of charge Display;%d;%%\n%[1]d;[8C.BMS] State of charge BMS;95;%%\n"+
			"%[1]d;[8C.BMS] Total accumulated charge (kWh);100;kWh\n"+
			"%[1]d;[8C.BMS] Total accumulated discharge (kWh);%[3]d;kWh\n", i*60, 60+2*i, -100-i)
	}
	return unidentified(t, b.String())
}

func TestContradictoryChargeShowsNoEnergyOfUnknownVehicle(t *testing.T) {
	const shown = "[8C.BMS] State of charge Display: "
	for name, e := range map[string]store.Entry{
		"reversed": conflicting(t, shown+"40 %", shown+"60 %"), "missing": conflicting(t, "", shown+"60 %"),
		"rising": rising(t),
	} {
		for format, text := range formats(t, e) {
			if !strings.Contains(text, squeeze("Not measured. ")) {
				t.Errorf("%s: %s gives no reason", name, format)
			}
			for _, bad := range []string{"8.00 kWh", "<td>10.00", "<strong>10.00", "CHANGE10.00",
				"Discharge counter", "<td>Discharge</td>"} {
				if strings.Contains(text, squeeze(bad)) {
					t.Errorf("%s: %s shows %q", name, format, bad)
				}
			}
		}
	}
	for format, text := range formats(t, conflicting(t, shown+"70 %", shown+"60 %")) {
		if !strings.Contains(text, "8.00kWh") || !strings.Contains(text, "Unresolved") {
			t.Errorf("%s lost the unresolved interval", format)
		}
	}
}

func TestNativeRecordingHidesMetadata(t *testing.T) {
	start := time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC)
	src := brctest.FromLong(fixtures(t, "constant.csv")[0], start).WithLocation().BRC()
	for format, text := range formats(t, unidentified(t, src[:len(src)-1])) {
		if !strings.Contains(text, squeeze("ends with an incomplete record")) {
			t.Errorf("%s hides the incomplete record", format)
		}
		if strings.Contains(text, "2026-02-03") == (format == "sanitized PDF") {
			t.Errorf("%s: wrong handling of the capture time", format)
		}
		for _, c := range brctest.Canaries {
			if strings.Contains(strings.ToLower(text), c) {
				t.Errorf("%s contains the metadata %q", format, c)
			}
		}
	}
}
