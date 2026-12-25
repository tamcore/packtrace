package server

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

func TestDashboardOnExpiredReport(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	path := check(t, h, upload(t, c, fixture(t, "conflict-start.txt"), fixture(t, "conflict-end.txt")), 303).
		Header().Get("Location")
	v := ownedCar(t, db, testVIN)
	if _, err := db.Remove(t.Context(), v, strings.TrimPrefix(path, "/reports/"), store.ScopeSources, true); err != nil {
		t.Fatal(err)
	}
	latest := dashboardForm("100", "12")
	latest.Set("latest", "true")
	check(t, h, confirmForm(c, path+"/dashboard", latest), 410)
	check(t, h, visit(path+"/latest", c), 410)
	check(t, h, confirmForm(c, path+"/dashboard", dashboardForm("100", "12")), 303)
	contains(t, check(t, h, visit(path, c), 200).Body.String(), "72.7 kWh", "No benchmark")
	check(t, h, visit(path+"/pdf?sanitized=1", c), 200)
}

func dashboardForm(start, end string) url.Values {
	form, _ := url.ParseQuery("latest=false&start=" + url.QueryEscape(start) + "&end=" + url.QueryEscape(end))
	return form
}

func contains(t *testing.T, body string, want ...string) {
	t.Helper()
	for _, s := range want {
		if !strings.Contains(body, s) {
			t.Errorf("missing %q", s)
		}
	}
}

func TestDashboardResolvesConflictingPair(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := check(t, h, upload(t, c, fixture(t, "conflict-start.txt"), fixture(t, "conflict-end.txt")), 303).
		Header().Get("Location")
	body := check(t, h, visit(path, c), 200).Body.String()
	contains(t, body, "Unresolved", "Validation and limits", "No benchmark", "BMS 24.0%",
		`action="`+path+`/dashboard"`, "Enter the dashboard readings")
	check(t, h, confirmForm(c, path+"/dashboard", dashboardForm("101", "12")), 400)
	check(t, h, confirmForm(c, path+"/dashboard", dashboardForm("x", "12")), 400)
	w := check(t, h, confirmForm(c, path+"/dashboard", dashboardForm("100", "99.5")), 422)
	contains(t, w.Body.String(), "inconsistent energy")
	loc := check(t, h, confirmForm(c, path+"/dashboard", dashboardForm("100", "12")), 303).Header().Get("Location")
	if loc != path {
		t.Fatal(loc)
	}
	contains(t, check(t, h, visit(path, c), 200).Body.String(), "72.7 kWh", "entered by the user", "BMS 24.0%")
	contains(t, check(t, h, visit(path+"/latest", c), 200).Body.String(), "72.7 kWh")
	check(t, h, visit(path+"/pdf", c), 200)
}

func TestDashboardIsolatesVehicles(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := check(t, h, upload(t, c, fixture(t, "conflict-start.txt"), fixture(t, "conflict-end.txt")), 303).
		Header().Get("Location")
	other := login(t, h, "TEST0000000010001")
	check(t, h, confirmForm(other, path+"/dashboard", dashboardForm("100", "12")), 404)
	stale := confirmForm(c, path+"/dashboard", dashboardForm("100", "12"))
	stale.Header.Del("Cookie")
	stale.AddCookie(login(t, h, testVIN))
	check(t, h, stale, 409)
	check(t, h, confirmForm(c, "/reports/unknown/dashboard", dashboardForm("100", "12")), 404)
	anon := confirmForm(c, path+"/dashboard", dashboardForm("100", "12"))
	anon.Header.Del("Cookie")
	check(t, h, anon, 401)
	if strings.Contains(check(t, h, visit(path, c), 200).Body.String(), "72.7 kWh") {
		t.Fatal("rejected readings were stored")
	}
}

func TestDashboardOnInterval(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := check(t, h, upload(t, c, fixture(t, "constant.csv")), 303).Header().Get("Location")
	body := check(t, h, visit(path, c), 200).Body.String()
	contains(t, body, "Integrated cross-check", "Consistent", "V·I 72.00 kWh")
	r, err := battery.Analyze([]string{fixture(t, "constant.csv")})
	if err != nil {
		t.Fatal(err)
	}
	iv := r.Intervals[0]
	exact := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	form := dashboardForm("98", "10")
	form.Set("interval", "0")
	form.Set("algorithm", r.Algorithm)
	form.Set("from", exact(iv.From))
	form.Set("to", "1")
	check(t, h, confirmForm(c, path+"/dashboard", form), 409)
	form.Set("to", exact(iv.To))
	loc := check(t, h, confirmForm(c, path+"/dashboard", form), 303).Header().Get("Location")
	contains(t, check(t, h, visit(loc, c), 200).Body.String(), "81.8 kWh", "80.0 kWh")
	form.Set("interval", "7")
	check(t, h, confirmForm(c, path+"/dashboard", form), 422)
}

// conflictForm fills the dashboard form of one interval of conflict.csv.
func conflictForm(t *testing.T, n int, end string) url.Values {
	t.Helper()
	r, err := battery.Analyze([]string{fixture(t, "conflict.csv")})
	if err != nil {
		t.Fatal(err)
	}
	form := dashboardForm("90", end)
	form.Set("interval", strconv.Itoa(n))
	form.Set("algorithm", r.Algorithm)
	form.Set("from", strconv.FormatFloat(r.Intervals[n].From, 'g', -1, 64))
	form.Set("to", strconv.FormatFloat(r.Intervals[n].To, 'g', -1, 64))
	return form
}

func TestDashboardOnConflictingInterval(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	src := fixture(t, "conflict.csv")
	path := check(t, h, upload(t, c, src), 303).Header().Get("Location")
	contains(t, check(t, h, visit(path, c), 200).Body.String(), "7.00 kWh", "<b>unresolved</b>", `href="?interval=2"`)
	form := conflictForm(t, 2, "12")
	body := check(t, h, visit(path+"?interval=2", c), 200).Body.String()
	contains(t, body, "<strong>Unresolved</strong>", "55.67 kWh", "display 90.0%, BMS 87.0%", "display 10.0%, BMS 24.0%",
		`name="algorithm" value="`+battery.Algorithm+`"`, `name="from" value="`+form.Get("from")+`"`)
	rejectStale := func(field, old string) {
		stale := conflictForm(t, 2, "12")
		stale.Set(field, old)
		check(t, h, confirmForm(c, path+"/dashboard", stale), 409)
	}
	rejectStale("algorithm", "segments/3")
	rejectStale("from", "1")
	rejectStale("to", "1")
	check(t, h, confirmForm(c, path+"/dashboard", conflictForm(t, 1, "12")), 422)
	check(t, h, confirmForm(c, path+"/dashboard", conflictForm(t, 2, "89.5")), 422)
	check(t, h, confirmReq(c, path+"/intervals", "2", "false"), 400)
	loc := check(t, h, confirmForm(c, path+"/dashboard", form), 303).Header().Get("Location")
	for _, p := range []string{loc, path + "/latest?interval=2"} {
		contains(t, check(t, h, visit(p, c), 200).Body.String(), "71.4 kWh", "entered by the user", "BMS 24.0%",
			"<strong>Unresolved</strong>")
	}
	if strings.Contains(check(t, h, visit(path, c), 200).Body.String(), "entered by the user") {
		t.Fatal("readings leaked into another interval")
	}
	check(t, h, visit(path+"/pdf?interval=2", c), 200)
}

// A report from before segments/4 keeps its confirmation and readings. The recalculated view asks again.
func TestOlderAlgorithmKeepsUserInput(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	src := fixture(t, "duplicates.csv")
	r, err := battery.Analyze([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	r.Algorithm = "segments/3"
	p, err := battery.Shipped.Apply(battery.Shipped.Default, battery.ByDefault)
	if err != nil {
		t.Fatal(err)
	}
	v := ownedCar(t, db, testVIN)
	id, err := db.Save(t.Context(), v, time.Now(), r, p, []string{src}, "")
	if err != nil {
		t.Fatal(err)
	}
	old := store.Bounds{Algorithm: r.Algorithm, From: r.Intervals[0].From, To: r.Intervals[0].To}
	if err = db.Confirm(t.Context(), c.Value, v, time.Now(), id, old); err != nil {
		t.Fatal(err)
	}
	reading := battery.Dashboard{Start: 80, End: 64.5}
	if err = db.SetDashboard(t.Context(), c.Value, v, time.Now(), id, old, reading); err != nil {
		t.Fatal(err)
	}
	contains(t, check(t, h, visit("/reports/"+id+"?interval=0", c), 200).Body.String(), "Confirmed by the user",
		"80.0 → 64.5%")
	check(t, h, visit("/reports/"+id+"/latest?interval=0", c), 422)
	contains(t, check(t, h, visit("/reports/"+id+"/latest", c), 200).Body.String(), "Confirm and select")
}

// Two vehicles whose gateway estimates both look plausible for a 77 kWh pack get neither a percentage nor a reserve.
func TestNoBenchmarkShown(t *testing.T) {
	h, _ := app(t)
	small := strings.Replace(fixture(t, "rounded.txt"), "73000 Wh", "50000 Wh", 1)
	for vin, src := range map[string]string{testVIN: fixture(t, "rounded.txt"), "TEST0000000010001": small} {
		c := login(t, h, vin)
		path := check(t, h, upload(t, c, src), 303).Header().Get("Location")
		for _, p := range []string{path, path + "/latest"} {
			body := check(t, h, visit(p, c), 200).Body.String()
			contains(t, body, "No benchmark", "does not compare it with a new-pack capacity",
				"not a certified state of health")
			for _, bad := range []string{assumedPack, "94.8%", "64.9%", "reserves of", "dashboard\""} {
				if strings.Contains(body, bad) {
					t.Fatalf("%s shows %q", vin, bad)
				}
			}
		}
		check(t, h, visit(path+"/pdf", c), 200)
	}
}

func TestLargerPackWarning(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	src := fixture(t, "rounded.txt") + "\n[8C.BMS] HV Battery cell voltage #108: 4.90 V" +
		"\n[8C.BMS] HV Battery temp point 1: 20 ℃\n[8C.BMS] HV Battery temp point 25: 90 ℃"
	path := check(t, h, uploadAs(t, c, defaultProfile, src), 303).Header().Get("Location")
	for _, p := range []string{path, path + "/latest"} {
		body := check(t, h, visit(p, c), 200).Body.String()
		contains(t, body, "expects 96 cell groups. The export has 1 more, up to number 108",
			"expects 24 temperature sensors. The export has 1 more, up to number 25")
		if strings.Contains(body, "4.900") || strings.Contains(body, "90.00") {
			t.Fatal("extra channel shown as a reading")
		}
	}
}
