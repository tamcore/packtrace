package report

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/brctest"
	"github.com/tamcore/packtrace/internal/store"
)

const summaryWarning = "The BMS voltage summary differs from the individual group readings."

// round has the displayed charge, both kWh counters, the odometer, two cell groups and the highest cell voltage.
// An empty value is missing. Rounds are 30 s apart.
type round [7]string

// recorded writes the same recording in the long and the wide layout and in the native format.
func recorded(rounds ...round) map[string]string {
	columns := [len(round{})][2]string{{"[8C.BMS] State of charge Display", "%"},
		{"[8C.BMS] Total accumulated charge (kWh)", "kWh"}, {"[8C.BMS] Total accumulated discharge (kWh)", "kWh"},
		{"[8C.BMS] Odometer", "km"}, {"[8C.BMS] HV Battery cell voltage #001", "V"},
		{"[8C.BMS] HV Battery cell voltage #002", "V"}, {"[8C.BMS] HV Battery cell with highest voltage", "V"}}
	long, wide := "SECONDS;PID;VALUE;UNITS\n", "time"
	for _, c := range columns {
		wide += ";" + c[0] + " (" + c[1] + ")"
	}
	for i, r := range rounds {
		wide += fmt.Sprintf("\n10:%02d:%02d;%s", i/2, i%2*30, strings.Join(r[:], ";"))
		for k, v := range r {
			if v != "" {
				long += fmt.Sprintf("%d;%s;%s;%s\n", 30*i, columns[k][0], v, columns[k][1])
			}
		}
	}
	start := time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC)
	return map[string]string{"long layout": long, "wide layout": wide, "native": brctest.FromLong(long, start).BRC()}
}

func wantText(t *testing.T, name string, e store.Entry, want string, shown bool) {
	t.Helper()
	for format, text := range formats(t, e) {
		s := squeeze(want)
		if format != "HTML" {
			s = printed(e, want)
		}
		if strings.Contains(text, s) != shown {
			t.Errorf("%s, %s: %q shown is %v", name, format, want, !shown)
		}
	}
}

func TestVoltageSummaryWarningInHTMLAndPDF(t *testing.T) {
	const hint = "A recording reads them at different times"
	late := recorded(round{"80", "50", "-100", "", "3.9", "3.7"}, round{"75", "50", "-104"},
		round{"70", "50", "-108", "", "", "", "3.812"})
	near := recorded(round{"80", "50", "-100"}, round{"75", "50", "-104"},
		round{"70", "50", "-108", "", "3.9", "3.7", "3.812"})
	for name, src := range late {
		wantText(t, name, entry(analyzeText(t, src)), summaryWarning, false)
	}
	for name, src := range near {
		wantText(t, name+", one time", entry(analyzeText(t, src)), summaryWarning, true)
		wantText(t, name+", one time", entry(analyzeText(t, src)), hint, true)
	}
	snapshot := entry(analyzeText(t, "[8C.BMS] HV Battery cell voltage #001: 3.9 V\n"+
		"[8C.BMS] HV Battery cell with highest voltage: 3.812 V"))
	wantText(t, "snapshot", snapshot, summaryWarning, true)
	wantText(t, "snapshot", snapshot, hint, false)
	stored := entry(battery.Report{Kind: "Recharge", CSV: true, End: battery.Point{Mismatch: true}})
	wantText(t, "stored recording", stored, summaryWarning, true)
	wantText(t, "stored recording", stored, hint, true)
}

func TestShortRestInHTMLAndPDF(t *testing.T) {
	for name, src := range recorded(round{"80", "2000", "-3000"}, round{"80", "2000", "-3000.01"},
		round{"80", "2000", "-3000.02", "1000"}) {
		e := unidentified(t, src)
		wantText(t, name, e, "Not measured. The charge and energy changes show no contradiction, but are too small for a "+
			"measurement. Record a longer drive or charge, or export a snapshot of all sensors.", true)
		wantText(t, name, e, "uninterrupted session", false)
	}
}

func TestUncheckedChargeInHTMLAndPDF(t *testing.T) {
	const note = "more than 10,000 possible wrong charge readings"
	for n, crowded := range map[int]bool{1000: false, 10_001: true} {
		e := entry(analyzeText(t, brctest.Jumps(n).BRC()))
		wantText(t, "unchecked", e, note, crowded)
		wantText(t, "unchecked", e, "excluded as wrongly decoded", !crowded)
		wantText(t, "unchecked", e, "Wrong single charge readings", !crowded)
	}
}

const input = "2001.5" // kWh, 1.5 kWh above the start

// The brief input needs a confirmation, so the reasons of the interval appear in both formats.
func TestLateOdometerInHTMLAndPDF(t *testing.T) {
	for name, src := range recorded(round{"80", "2000", "-3000"}, round{"75", "2000", "-3004"},
		round{"75", input, "-3004"}, round{"70", input, "-3008", "1000"},
		round{"65", input, "-3012", "1001"}) {
		r := analyzeText(t, src)
		if len(r.Intervals) != 1 || r.Intervals[0].Status != battery.Ambiguous {
			t.Fatalf("%s: %+v", name, r.Intervals)
		}
		r.Intervals[0].Confirmed = true
		r, err := r.Select(0)
		if err != nil {
			t.Fatal(err)
		}
		wantText(t, name, entry(r), "The first odometer reading comes after the start of this interval. Input before "+
			"it can be regeneration or external charging.", true)
		wantText(t, name, entry(r), "No usable odometer", false)
	}
}
