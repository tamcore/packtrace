package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

const (
	unknownMapping = "unknown:skoda-enyaq-en@3"
	group108       = "\n[8C.BMS] HV Battery cell voltage #108: 3.70 V"
	saveAction     = "save"
	assumedPack    = "77 kWh"
	startFile      = "start.txt"
	waitingNote    = "waits for your decision"
)

var importID = regexp.MustCompile(`name="id" value="([^"]+)"`)

// asked uploads files that need a decision and returns the ID in the review form.
func asked(t *testing.T, h http.Handler, c *http.Cookie, files ...string) string {
	t.Helper()
	if to := check(t, h, upload(t, c, files...), 303).Header().Get("Location"); to != reviewPath {
		t.Fatal("no confirmation requested", to)
	}
	id := importID.FindStringSubmatch(page(t, h, c, reviewPath))
	if id == nil {
		t.Fatal("review form has no ID")
	}
	return id[1]
}

func answer(c *http.Cookie, id, action, profile string) *http.Request {
	return confirmForm(c, reviewPath, url.Values{"id": {id}, fieldAction: {action}, fieldProfile: {profile}})
}

func reports(t *testing.T, db *store.Store, vin string) []store.Entry {
	t.Helper()
	v, _ := store.VehicleFor(vin)
	list, err := db.List(t.Context(), v)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func uploadAs(t *testing.T, c *http.Cookie, profile string, files ...string) *http.Request {
	t.Helper()
	return uploadForm(t, c, map[string]string{"profile": profile}, files...)
}

func TestTieNeedsConfirmation(t *testing.T) {
	h, db := appWith(t, twoPacks())
	c := login(t, h, testVIN)
	src := strings.Replace(fixture(t, startFile), "Selected connection profile:Skoda Enyaq", "", 1)
	id := asked(t, h, c, src)
	body := page(t, h, c, reviewPath)
	contains(t, body, "Nothing is saved yet", "Škoda Enyaq, 77 kWh", "Synthetic B", "Unknown vehicle",
		`value="`+defaultProfile+`"`, `value="`+otherProfile+`"`, "Reads 4 battery signals", "do not confirm this pack")
	if strings.Contains(body, "checked") || strings.Contains(body, "Suggested") {
		t.Error("preselected a profile in a tie")
	}
	contains(t, page(t, h, c, "/"), waitingNote)
	if len(reports(t, db, testVIN)) != 0 {
		t.Fatal("stored a report before the confirmation")
	}
	contains(t, check(t, h, answer(c, id, saveAction, ""), 422).Body.String(), "Select a profile")
	check(t, h, answer(c, id, saveAction, "synthetic-z@1"), 422)
	check(t, h, answer(c, id, "", otherProfile), 400)
	check(t, h, answer(c, "stale", saveAction, otherProfile), 410)
	path := check(t, h, answer(c, id, saveAction, otherProfile), 303).Header().Get("Location")
	e, raw := entry(t, db, path)
	if e.Profile.Variant.String() != otherProfile || e.Profile.Provenance != battery.ByHand || raw[0] != src {
		t.Fatalf("%+v", e.Profile)
	}
	check(t, h, answer(c, id, saveAction, otherProfile), 410)
	check(t, h, visit(reviewPath, c), 410)
	if len(reports(t, db, testVIN)) != 1 || strings.Contains(page(t, h, c, "/"), waitingNote) {
		t.Fatal("one upload must give one report")
	}
}

func TestConflictWithRememberedProfile(t *testing.T) {
	h, db := appWith(t, twoPacks())
	c := login(t, h, testVIN)
	check(t, h, prefer(c, "remember", defaultProfile), 303)
	imported(t, h, c, fixture(t, startFile))
	id := asked(t, h, c, fixture(t, "rounded.txt")+group108)
	contains(t, page(t, h, c, reviewPath), "Remembered", "Suggested", "up to 108. This pack has 96")
	path := check(t, h, answer(c, id, saveAction, otherProfile), 303).Header().Get("Location")
	if e, _ := entry(t, db, path); e.Profile.Provenance != battery.Confirmed {
		t.Fatal("accepting the suggestion is a confirmation", e.Profile)
	}
	contains(t, page(t, h, c, "/"), "Clear remembered profile", defaultProfile)
}

func TestDetectedPackConflictsWithEqualRememberedPack(t *testing.T) {
	g := twoPacks()
	other := &g.Variants[len(g.Variants)-1]
	other.CellGroups, other.TempSensors = new(96), new(24)
	h, db := appWith(t, g)
	c := login(t, h, testVIN)
	check(t, h, prefer(c, "remember", otherProfile), 303)
	id := asked(t, h, c, fixture(t, "snapshot.txt"))
	contains(t, page(t, h, c, reviewPath), "Suggested", "Remembered")
	if len(reports(t, db, testVIN)) != 0 {
		t.Fatal("stored a report before the confirmation")
	}
	path := check(t, h, answer(c, id, saveAction, defaultProfile), 303).Header().Get("Location")
	e, _ := entry(t, db, path)
	if e.Profile.Variant.String() != defaultProfile || e.Profile.Provenance != battery.Confirmed {
		t.Fatalf("%+v", e.Profile)
	}
	v, _ := store.VehicleFor(testVIN)
	if ref, err := db.Preference(t.Context(), v); err != nil || ref == nil || ref.String() != otherProfile {
		t.Fatal("the import changed the preference", ref, err)
	}
}

func TestChooseBeforeUpload(t *testing.T) {
	h, db := appWith(t, twoPacks())
	c := login(t, h, testVIN)
	contains(t, page(t, h, c, "/"), `<option value="`+otherProfile+`">`, `<option value="review">`,
		`<option value="unknown">`)
	src := fixture(t, "snapshot.txt")
	for want, how := range map[string]battery.Provenance{"": battery.Detected, defaultProfile: battery.ByHand,
		otherProfile: battery.ByHand, "unknown": battery.Unidentified} {
		path := check(t, h, uploadAs(t, c, want, src), 303).Header().Get("Location")
		if e, _ := entry(t, db, path); e.Profile.Provenance != how {
			t.Errorf("%q: %+v", want, e.Profile)
		}
	}
	if to := check(t, h, uploadAs(t, c, "review", src), 303).Header().Get("Location"); to != reviewPath {
		t.Fatal(to)
	}
	contains(t, page(t, h, c, reviewPath), "Suggested")
	check(t, h, uploadAs(t, c, "synthetic-z@1", src), 422)
}

func TestUnknownProfileShowsReadingsOnly(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	id := asked(t, h, c, fixture(t, "rounded.txt")+group108+"\n[8C.BMS] DC Battery Current: 12.5 A")
	path := check(t, h, answer(c, id, saveAction, unknownMapping), 303).Header().Get("Location")
	e, _ := entry(t, db, path)
	if e.Profile.Capacity != nil || e.Profile.Variant != (battery.Ref{}) || len(e.End.Cells.Values) != 108 {
		t.Fatalf("%+v", e)
	}
	for _, p := range []string{path, path + "/latest"} {
		body := page(t, h, c, p)
		contains(t, body, "Imported without a vehicle profile", "<em>97</em>", "3.70",
			"12.5 A in the export, direction unknown")
		for _, wrong := range []string{"of 96", "of 24", assumedPack, "of 108", "Škoda", "charging"} {
			if strings.Contains(body, wrong) {
				t.Errorf("%s assumes %q", p, wrong)
			}
		}
		check(t, h, visit(p+"/pdf", c), 200)
	}
}

func TestUnknownVehicleWithPairOrRecording(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	check(t, h, uploadAs(t, c, "review", fixture(t, startFile), fixture(t, "end.txt")), 303)
	contains(t, page(t, h, c, reviewPath), `value="`+unknownMapping+`"`)
	for _, files := range [][]string{{fixture(t, startFile), fixture(t, "end.txt")}, {fixture(t, "drive.csv")}} {
		path := check(t, h, uploadAs(t, c, "unknown", files...), 303).Header().Get("Location")
		e, _ := entry(t, db, path)
		if e.Profile.Provenance != battery.Unidentified || e.Energy != "64.00" || e.Projected != "" {
			t.Fatalf("%+v", e)
		}
		for _, p := range []string{path, path + "/latest"} {
			body := page(t, h, c, p)
			contains(t, body, "Net counter change", "64.00 kWh", "Nobody verified", "No benchmark")
			for _, wrong := range []string{"71.1", assumedPack, "Net pack energy", "Škoda"} {
				if strings.Contains(body, wrong) {
					t.Errorf("%s assumes %q", p, wrong)
				}
			}
			check(t, h, visit(p+"/pdf?sanitized=1", c), 200)
		}
		form, _ := url.ParseQuery("start=100&end=12")
		if len(e.Intervals) == 0 {
			check(t, h, confirmForm(c, path+"/dashboard", form), 303)
			contains(t, page(t, h, c, path), "100.0 → 12.0%, projection with this window: none")
		}
	}
	bad := strings.Replace(fixture(t, "end.txt"), "Total accumulated charge", "Other", 1)
	path := check(t, h, uploadAs(t, c, "unknown", fixture(t, startFile), bad), 303).Header().Get("Location")
	contains(t, page(t, h, c, path), "Two snapshots", "Not measured. Both endpoints need")
	check(t, h, confirmForm(c, path+"/dashboard", url.Values{"start": {"100"}}), 400)
}

// Newer rules can withdraw the energy that stored dashboard readings belong to. The readings then apply to nothing.
func TestDashboardReadingsWithoutEnergy(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	bad := strings.Replace(fixture(t, "end.txt"), "Total accumulated charge", "Other", 1)
	path := check(t, h, uploadAs(t, c, "unknown", fixture(t, startFile), bad), 303).Header().Get("Location")
	e, _ := entry(t, db, path)
	v, _ := store.VehicleFor(testVIN)
	d := battery.Dashboard{Start: 100, End: 12}
	if err := db.SetDashboard(t.Context(), c.Value, v, time.Now(), e.ID, store.Bounds{}, d); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + "/latest"} {
		if body := page(t, h, c, p); !strings.Contains(body, "Not measured") || strings.Contains(body, "12.0%") {
			t.Errorf("%s applies readings without energy", p)
		}
	}
}

func TestOlderReportKeepsItsValues(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	raw := fixture(t, "snapshot.txt")
	r, err := battery.Analyze([]string{raw})
	if err != nil {
		t.Fatal(err)
	}
	r.End.Context = nil
	p, err := battery.Shipped.Apply(battery.Shipped.Default, battery.ByDefault)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := store.VehicleFor(testVIN)
	id, err := db.Save(t.Context(), v, time.Now(), r, p, []string{raw}, "")
	if err != nil {
		t.Fatal(err)
	}
	const later, note = "2000-01-01 12:00:00", "An older version of Packtrace saved this report"
	path := "/reports/" + id
	for _, url := range []string{path, path + "/latest", path} {
		body, recalculated := page(t, h, c, url), url != path
		contains(t, body, "<dt>BMS charge</dt><dd>11.0%")
		if strings.Contains(body, later) != recalculated || strings.Contains(body, note) == recalculated {
			t.Errorf("%s: wrong conditions", url)
		}
		check(t, h, visit(url+"/pdf", c), 200)
	}
	if e, _ := entry(t, db, path); e.End.Context != nil {
		t.Error("stored report changed")
	}
}

func TestRejectedImportsLeaveNothing(t *testing.T) {
	h, db := appWith(t, twoPacks())
	c := login(t, h, testVIN)
	small := fixture(t, "rounded.txt")
	for want, files := range map[string][]string{
		"different packs":               {small, small + group108},
		"no supported battery readings": {"Speed: 30 km"},
		"needs %":                       {"[8C.BMS] State of charge Display: 60 V"},
	} {
		contains(t, check(t, h, upload(t, c, files...), 422).Body.String(), want)
		check(t, h, visit(reviewPath, c), 410)
	}
	if len(reports(t, db, testVIN)) != 0 {
		t.Fatal("stored a rejected import")
	}
}

func TestFailedChoiceKeepsUpload(t *testing.T) {
	h, _ := appWith(t, twoPacks())
	c := login(t, h, testVIN)
	id := asked(t, h, c, fixture(t, "end.txt"), fixture(t, startFile))
	contains(t, check(t, h, answer(c, id, saveAction, defaultProfile), 422).Body.String(), "chronological order", id)
	check(t, h, answer(c, id, cancelAction, ""), 303)
	check(t, h, visit(reviewPath, c), 410)
}

// Nothing in the browser prevents a double click on the button of the form.
func TestSimultaneousAnswersSaveOnce(t *testing.T) {
	h, db := appWith(t, twoPacks())
	c := login(t, h, testVIN)
	for round := range 10 {
		id := asked(t, h, c, fixture(t, startFile))
		codes := make([]int, uploadSlots) // more would only get no slot
		var wait sync.WaitGroup
		for i := range codes {
			req := answer(c, id, saveAction, otherProfile)
			wait.Go(func() {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				codes[i] = w.Code
			})
		}
		wait.Wait()
		slices.Sort(codes)
		if codes[0] != http.StatusSeeOther || codes[1] != http.StatusGone || len(reports(t, db, testVIN)) != round+1 {
			t.Fatal("one request must save, the other must find nothing", codes)
		}
	}
}

func TestPendingUploadAccess(t *testing.T) {
	var logs bytes.Buffer
	h, db := appWith(t, twoPacks())
	h = AccessLog(slog.New(slog.NewJSONHandler(&logs, nil)), h)
	c, second, sibling := login(t, h, testVIN), login(t, h, testVIN), login(t, h, siblingVIN)
	id := asked(t, h, c, fixture(t, startFile))
	for _, other := range []*http.Cookie{second, sibling} {
		check(t, h, visit(reviewPath, other), 410)
		check(t, h, answer(other, id, saveAction, otherProfile), 410)
		check(t, h, answer(other, id, cancelAction, ""), 410)
	}
	crossed := answer(c, id, saveAction, otherProfile)
	crossed.Header.Del("Cookie")
	crossed.AddCookie(sibling)
	check(t, h, crossed, 409)
	foreign := answer(c, id, saveAction, otherProfile)
	foreign.Header.Set("Origin", "https://elsewhere.test")
	check(t, h, foreign, 403)
	check(t, h, httptest.NewRequest("GET", reviewPath, nil), 401)
	check(t, h, httptest.NewRequest("POST", reviewPath, nil), 401)
	contains(t, page(t, h, c, reviewPath), id)
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	check(t, h, answer(c, id, saveAction, otherProfile), 401)
	if len(reports(t, db, testVIN))+len(reports(t, db, siblingVIN)) != 0 {
		t.Fatal("a rejected request stored a report")
	}
	for _, private := range []string{"synthetic-b", "skoda", "secret-vin", "State of charge", id} {
		if strings.Contains(logs.String(), private) {
			t.Errorf("log contains %q", private)
		}
	}
}
