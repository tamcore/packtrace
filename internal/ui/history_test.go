package ui

import (
	"html"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

const (
	shown      = "64.00"
	kindDrive  = "Discharge"
	kindPair   = "Two snapshots"
	kindSingle = "Snapshot"
)

var (
	rowLink = regexp.MustCompile(`(?s)<a class="row".*?</a>`)
	silent  = regexp.MustCompile(`<[^>]* aria-hidden="true">[^<]*</[^>]*>`)
	tags    = regexp.MustCompile(`<[^>]*>`)
)

func historyPage(t *testing.T, v View) string {
	t.Helper()
	v.Suffix = "0001"
	w := httptest.NewRecorder()
	if err := Render(w, New(), v, 200); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	return w.Body.String()
}

// linkName returns the text of the only report row without its decoration.
func linkName(t *testing.T, e store.Entry) string {
	t.Helper()
	e.ID, e.Created = "id", time.Date(2026, 2, 5, 9, 30, 0, 0, time.UTC)
	rows := rowLink.FindAllString(historyPage(t, View{History: []store.Entry{e}}), -1)
	if len(rows) != 1 {
		t.Fatalf("%d rows", len(rows))
	}
	text := tags.ReplaceAllString(silent.ReplaceAllString(rows[0], ""), " ")
	return strings.Join(strings.Fields(html.UnescapeString(text)), " ")
}

func pair(kind, energy string) battery.Report {
	return battery.Report{Kind: kind, Start: &battery.Point{}, End: battery.Point{Maximum: shown}, Energy: energy}
}

func TestHistoryRowNamesItsFigure(t *testing.T) {
	const net, maximum = "Net pack energy ", "Gateway maximum (vehicle estimate) "
	end := battery.Point{Maximum: shown}
	for name, c := range map[string]struct {
		report battery.Report
		how    battery.Provenance
		want   string
	}{
		"discharge":       {pair(kindDrive, shown), battery.Confirmed, net + "64.00 kWh"},
		"recharge":        {pair("Recharge", shown), battery.Confirmed, net + "64.00 kWh"},
		"legacy":          {pair(kindDrive, shown), battery.Legacy, net + "64.00 kWh"},
		"unknown vehicle": {pair(kindDrive, shown), battery.Unidentified, "Net counter change 64.00 kWh"},
		"snapshot":        {battery.Report{Kind: kindSingle, End: end}, battery.Confirmed, maximum + "64.00 kWh"},
		"unknown scan":    {battery.Report{Kind: kindSingle, End: end}, battery.Unidentified, maximum + "64.00 kWh"},
		"stated zero": {battery.Report{Kind: kindSingle, End: battery.Point{Maximum: "0.00"}}, battery.Confirmed,
			maximum + "0.00 kWh"},
		"no interval selected": {battery.Report{Kind: "Recording", End: end, Selected: -1}, battery.Confirmed,
			maximum + "64.00 kWh"},
		"withheld energy": {pair(kindPair, ""), battery.Confirmed, net + "Not available"},
		"measured zero":   {pair(kindPair, "0.00"), battery.Confirmed, net + "0.00 kWh"},
		"no maximum":      {battery.Report{Kind: kindSingle}, battery.Confirmed, maximum + "Not available"},
	} {
		e := store.Entry{Report: c.report, Profile: battery.Profile{Provenance: c.how}}
		if got := linkName(t, e); !strings.HasSuffix(got, " "+c.want) {
			t.Errorf("%s: %q lacks %q", name, got, c.want)
		} else if n := strings.Count(got, "estimate"); n != strings.Count(c.want, "estimate") {
			t.Errorf("%s: %q says %d times that the vehicle estimates the value", name, got, n)
		}
		e.Name = "Road trip"
		if got := linkName(t, e); !strings.HasPrefix(got, "Road trip "+e.Kind+" · ") {
			t.Errorf("%s: the named row %q hides the kind", name, got)
		}
	}
}

func TestHistoryRowNamesItsDates(t *testing.T) {
	at := func(captured string) battery.Point {
		return battery.Point{Context: &battery.Context{Captured: captured}}
	}
	const day, noon = "2026-02-01", "2026-02-03 12:00:00"
	start, single := at("2026-02-03 10:00:00"), battery.Report{Kind: kindSingle, End: at(noon)}
	for name, c := range map[string]struct {
		report          battery.Report
		corrected, want string
	}{
		"export": {single, "", "Capture time: " + noon + ", time zone unknown"},
		"interval": {battery.Report{Kind: kindDrive, Start: &start, End: at(noon)}, "",
			"Capture time: 2026-02-03 10:00:00 to " + noon + ", time zone unknown"},
		"unknown": {battery.Report{Kind: kindSingle}, "", "Capture time: Unknown"},
		"entered": {battery.Report{Kind: kindSingle}, day, "Capture time: " + day + ", entered by the user"},
		"corrected": {single, day,
			"Capture time: " + day + ", entered by the user. The export says " + noon},
	} {
		got := linkName(t, store.Entry{Report: c.report, Corrected: c.corrected})
		for _, want := range []string{"Imported 05 Feb 2026 09:30 UTC", c.want} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: %q lacks %q", name, got, want)
			}
		}
	}
}
