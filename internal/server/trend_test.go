package server

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/brctest"
	"github.com/tamcore/packtrace/internal/store"
)

const trendPath = "/trend"

func capture(c *http.Cookie, path, day string) *http.Request {
	return confirmForm(c, path+"/captured", url.Values{"captured": {day}})
}

func lacks(t *testing.T, body string, bad ...string) {
	t.Helper()
	for _, s := range bad {
		if strings.Contains(body, s) {
			t.Errorf("page contains %q", s)
		}
	}
}

func reportID(path string) string { return strings.TrimPrefix(path, "/reports/") }

func TestTrendNeedsASession(t *testing.T) {
	h, _ := app(t)
	if to := check(t, h, visit(trendPath, &http.Cookie{Name: cookieName, Value: "x"}), 303).Header(); to.Get(
		"Location") != "/" {
		t.Error(to)
	}
	c := login(t, h, testVIN)
	contains(t, page(t, h, c, trendPath), "No reports yet")
	lacks(t, page(t, h, c, "/"), `href="/trend"`)
}

func TestTrendShowsEveryReport(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	scan, ride := imported(t, h, c, fixture(t, "snapshot.txt")), imported(t, h, c, fixture(t, "drive.csv"))
	pair := check(t, h, upload(t, c, fixture(t, "start.txt"), fixture(t, "end.txt")), 303).Header().Get("Location")
	contains(t, page(t, h, c, "/"), `href="/trend"`)
	w := check(t, h, visit(trendPath, c), 200)
	body := w.Body.String()
	contains(t, body, "One snapshot measures no energy", "2000-01-01 12:00:00, time zone unknown",
		"1 charge window has only one report", "64.00 kWh", "73.00 kWh", "71.1 kWh", "Same recording as “", defaultProfile)
	lacks(t, body, "style=", "<style", "http://", testVIN)
	if !strings.HasPrefix(w.Header().Get("Content-Security-Policy"), "default-src 'none'; script-src 'self'; ") {
		t.Error("policy changed")
	}
	for _, path := range []string{scan, ride, pair} {
		contains(t, body, `href="?report=`+reportID(path)+`#selected"`)
		contains(t, page(t, h, c, "/trend?report="+reportID(path)), `id="selected"`, `href="`+path, "Import time")
	}
	contains(t, page(t, h, c, "/trend?axis=odometer"), `aria-current="true">Odometer`)
}

func TestTrendIsIsolated(t *testing.T) {
	h, _ := app(t)
	mine, other := login(t, h, testVIN), login(t, h, siblingVIN)
	path := imported(t, h, mine, fixture(t, "drive.csv"))
	contains(t, page(t, h, other, trendPath), "No reports yet")
	check(t, h, visit("/trend?report="+reportID(path), other), 404)
	check(t, h, capture(other, path, "2026-01-02"), 404)
	check(t, h, capture(other, path, ""), 404)
	crossed := capture(mine, path, "2026-01-02")
	crossed.Header.Del("Cookie")
	crossed.AddCookie(other)
	check(t, h, crossed, 409)
	contains(t, page(t, h, mine, trendPath+"?report="+reportID(path)), "Unknown")
	lacks(t, page(t, h, mine, trendPath), "2026-01-02")
}

func TestCaptureDateMovesTheReport(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	first, second := imported(t, h, c, fixture(t, "drive.csv")), imported(t, h, c, fixture(t, "midtrip.csv"))
	contains(t, page(t, h, c, trendPath), "Unknown", "Missing series", `#captured">Enter the capture date of “`)
	before, _ := entry(t, db, first)
	later := time.Now().Add(72 * time.Hour).Format(time.DateOnly)
	for _, day := range []string{"1999-12-31", "2026-02-30", "soon", later} {
		check(t, h, capture(c, first, day), 422)
	}
	if to := check(t, h, capture(c, first, "2025-03-04"), 303).Header().Get("Location"); to != first {
		t.Error(to)
	}
	check(t, h, capture(c, second, "2025-01-04"), 303)
	body := page(t, h, c, trendPath)
	contains(t, body, "2025-03-04, entered by the user", `class="chart"`, ", 2025-01-04, ")
	contains(t, page(t, h, c, first), "2025-03-04, entered by the user", `value="2025-03-04"`)
	after, _ := entry(t, db, first)
	if after.Corrected = ""; !reflect.DeepEqual(before, after) {
		t.Error("the original changed")
	}
	check(t, h, capture(c, first, ""), 303)
	lacks(t, page(t, h, c, trendPath), "2025-03-04")
}

func TestTrendUsesConfirmationsAndDashboardReadings(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	doubtful := imported(t, h, c, fixture(t, "duplicates.csv"))
	pair := check(t, h, upload(t, c, fixture(t, "conflict-start.txt"), fixture(t, "conflict-end.txt")), 303).
		Header().Get("Location")
	contains(t, page(t, h, c, trendPath), "Ambiguous interval without a confirmation", "Unresolved charge")
	check(t, h, confirmForm(c, doubtful+"/intervals", bounds(t, "false")), 303)
	check(t, h, confirmForm(c, pair+"/dashboard", dashboardForm("100", "12")), 303)
	body := page(t, h, c, trendPath)
	contains(t, body, "72.7 kWh", "100.0 → 12.0%, dashboard readings entered by the user")
	lacks(t, body, "Ambiguous interval", "Unresolved charge")
	contains(t, page(t, h, c, trendPath+"?report="+reportID(doubtful)), `href="`+doubtful+`?interval=0"`,
		"Confirmed by the user despite")
}

func TestTrendUsesDashboardReadingsOfOneInterval(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := imported(t, h, c, fixture(t, "conflict.csv"))
	shown := regexp.MustCompile(`Interval</dt><dd>1 of \d`)
	if !shown.MatchString(page(t, h, c, trendPath+"?report="+reportID(path))) {
		t.Error("not the interval that the report shows first")
	}
	check(t, h, confirmForm(c, path+"/dashboard", conflictForm(t, 2, "12")), 303)
	if !shown.MatchString(page(t, h, c, trendPath+"?report="+reportID(path))) {
		t.Error("readings of another interval changed the shown one")
	}
}

func TestTrendShowsIndependentTestsApart(t *testing.T) {
	h, _ := app(t)
	c, other := login(t, h, testVIN), login(t, h, siblingVIN)
	first := entered(t, h, c, matchingForm())
	later := matchingForm()
	later.Set(fieldDate, "2001-01-30")
	entered(t, h, c, later)
	contains(t, page(t, h, c, "/"), `href="/trend"`)
	body := page(t, h, c, trendPath)
	contains(t, body, "No reports yet", battery.EnteredLabel, testCompany, `href="`+first+`"`, "2 tests, 2 with a date",
		"87.5%")
	lacks(t, page(t, h, other, trendPath), testCompany, battery.EnteredLabel)
	imported(t, h, c, fixture(t, "drive.csv"))
	contains(t, page(t, h, c, trendPath), "71.1 kWh", "2 tests, 2 with a date")
}

// sameDrive returns one drive with a gateway maximum as the native file and as both CSV exports. As in
// real files, the long CSV has a few more samples than the others.
func sameDrive(t *testing.T) (brc, long, wide string) {
	t.Helper()
	whole := native(t)
	end := whole.Samples[len(whole.Samples)-1].At
	export := func(until float64) brctest.Recording {
		r := whole
		r.Channels, r.Samples = slices.Clone(whole.Channels), nil
		at := 0.0
		for _, s := range whole.Samples {
			if s.At <= until {
				r.Samples, at = append(r.Samples, s), s.At
			}
		}
		r.Add(at, brctest.Channel{Label: "[19.Gate] Maximum energy content of the traction battery", Unit: "Wh"}, 73000)
		return r
	}
	short := export(end - 100)
	return short.BRC(), export(end).Long(), short.Wide(";")
}

func TestNativeRecordingCountsOnceWithItsExports(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	brc, long, wide := sameDrive(t)
	path := check(t, h, uploadNamed(t, c, "Native", brc), 303).Header().Get("Location")
	imported(t, h, c, long)
	imported(t, h, c, wide)
	body := page(t, h, c, trendPath)
	contains(t, body, "2026-02-03 10:00:00 to 2026-02-03 11:4",
		"1 charge window has only one report", "<b>Gateway maximum:</b> Only 1 independent report",
		"<b>Full pack projection:</b> Only 1 independent report")
	if n := strings.Count(body, "Same recording as “Native”"); n != 6 {
		t.Error(n, "figures of the two exports name the native recording")
	}
	contains(t, page(t, h, c, trendPath+"?report="+reportID(path)), "<dt>Same recording</dt>")
	imported(t, h, c, fixture(t, "snapshot.txt"))
	contains(t, page(t, h, c, trendPath), "2 reports, 2 with a capture time")
	contains(t, page(t, h, c, trendPath+"?axis=odometer"), "2 reports, 2 with an odometer reading",
		"Native, 101", "Snapshot, 20000 km, 73.00 kWh")
}

func TestNativeRecordingOnTheDateAxis(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	brc, _, _ := sameDrive(t)
	path, other := imported(t, h, c, brc), imported(t, h, c, fixture(t, "drive.csv"))
	check(t, h, capture(c, other, "2026-01-01"), 303)
	contains(t, page(t, h, c, trendPath), `class="chart"`, ", 2026-02-03, ", ", 2026-01-01, ")
	check(t, h, capture(c, path, "2026-03-05"), 303)
	body := page(t, h, c, trendPath)
	contains(t, body, ", 2026-03-05, ", "2026-03-05, entered by the user. The export says 2026-02-03 10:00:00 to")
	lacks(t, body, ", 2026-02-03, ")
	contains(t, page(t, h, c, path), "Start 2026-02-03 10:00:00; end 2026-02-03 11:4", `value="2026-03-05"`)
	check(t, h, capture(c, path, ""), 303)
	contains(t, page(t, h, c, trendPath), ", 2026-02-03, ")
}

func TestTrendNavigationKeepsTheAxisAndStoresNothing(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	path := imported(t, h, c, fixture(t, "drive.csv"))
	before, _ := entry(t, db, path)
	for _, query := range []string{"", "?axis=odometer", "?report=" + reportID(path)} {
		page(t, h, c, trendPath+query)
	}
	body := page(t, h, c, trendPath+"?axis=odometer&report="+reportID(path))
	contains(t, body, `href="?axis=odometer&amp;report=`+reportID(path)+`#selected"`, `aria-current="true">Odometer`,
		"A capture date does not replace a missing reading", "Only 1 independent report has a value")
	lacks(t, body, "Enter the capture date", "To enter a date")
	if after, _ := entry(t, db, path); !reflect.DeepEqual(before, after) {
		t.Error("a GET request changed the report")
	}
}

func TestTrendIsBounded(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	v, _ := store.VehicleFor(testVIN)
	p, err := battery.Shipped.Apply(battery.Shipped.Default, battery.ByDefault)
	if err != nil {
		t.Fatal(err)
	}
	for i := range trendReports + 2 {
		r := battery.Report{End: battery.Point{Maximum: "70.00", Distance: fmt.Sprint(i)}}
		if _, err = db.Save(t.Context(), v, time.Unix(int64(i), 0), r, p, []string{fmt.Sprint(i)}, ""); err != nil {
			t.Fatal(err)
		}
	}
	body := page(t, h, c, trendPath+"?axis=odometer")
	contains(t, body, fmt.Sprintf("%d newest imports of %d", trendReports, trendReports+2))
	if n := strings.Count(body, `<tr role="row">`); n != trendReports+1 {
		t.Error(n, "rows")
	}
}

func TestTrendRulesAreDocumented(t *testing.T) {
	raw, err := os.ReadFile("../../docs/trend.md")
	if err != nil {
		t.Fatal(err)
	}
	contains(t, string(raw), fmt.Sprintf("%d newest", trendReports), fmt.Sprintf("%g points", battery.WindowTolerance),
		fmt.Sprintf("%g points of displayed charge", battery.LowCharge), fmt.Sprintf("%g A", battery.LowCurrent),
		fmt.Sprintf("%g °C", battery.LowTemperature))
}
