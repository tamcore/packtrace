package server

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/brctest"
)

const (
	newTag   = `<b class="tag">New</b>`
	knownTag = `<b class="tag">Already saved</b>`
)

// tripAt is a recording that started some minutes later than the others.
func tripAt(t *testing.T, vin string, minute int) brctest.Recording {
	t.Helper()
	rec := nativeFor(t, vin)
	rec.Start = rec.Start.Add(time.Duration(minute) * time.Minute)
	return rec
}

// zipped packs recordings under names that no page may show.
func zipped(files ...string) string {
	list := make([]brctest.File, len(files))
	for i, f := range files {
		list[i] = brctest.Named("canary/"+strings.Repeat("a", i+1)+".brc", f)
	}
	return brctest.ZIP(list...)
}

func threeTrips(t *testing.T) []string {
	t.Helper()
	return []string{tripAt(t, testVIN, 0).BRC(), tripAt(t, testVIN, 1).BRC(), tripAt(t, testVIN, 2).BRC()}
}

// listed expects that a request opens the history with the result of a batch.
func listed(t *testing.T, h http.Handler, req *http.Request) string {
	t.Helper()
	to := check(t, h, req, http.StatusSeeOther).Header().Get("Location")
	if at, _, _ := strings.Cut(to, "?batch="); at == to || at != "/" && !strings.HasPrefix(at, "/vehicles/") {
		t.Fatal("no result page", to)
	}
	return to
}

func tags(t *testing.T, body string, fresh, known int) {
	t.Helper()
	if a, b := strings.Count(body, newTag), strings.Count(body, knownTag); a != fresh || b != known {
		t.Fatalf("%d new and %d known reports, want %d and %d", a, b, fresh, known)
	}
}

func TestArchiveWithOneRecordingOpensReport(t *testing.T) {
	h, db := app(t)
	src := native(t).BRC()
	path, c := saved(t, h, dropped(t, zipped(src)))
	if _, raw := entry(t, db, path); len(raw) != 1 || raw[0] != src {
		t.Fatal("must keep only the recording, byte for byte")
	}
	if again := reportPath(imported(t, h, c, src)); again != path || len(reports(t, db, testVIN)) != 1 {
		t.Fatal("the same recording without the archive is another report", again)
	}
	repeat := check(t, h, dropped(t, zipped(src), c), http.StatusSeeOther).Header().Get("Location")
	if !strings.HasPrefix(repeat, path+"?batch=") {
		t.Fatal(repeat)
	}
	contains(t, page(t, h, c, repeat), "already in the history")
	extra := brctest.ZIP(brctest.Named("a.brc", src), brctest.Named("canary.csv", "canary;1"))
	other := check(t, h, dropped(t, extra, c), http.StatusSeeOther).Header().Get("Location")
	body := page(t, h, c, other)
	contains(t, body, "1 text file", "already in the history")
	noCanary(t, "report", body)
	for _, p := range []string{path, path + "?batch=x"} {
		if strings.Contains(page(t, h, c, p), "already in the history") {
			t.Error("the result belongs only to its own address")
		}
	}
}

func TestArchiveOpensHistoryAndSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	h := New(db, false)
	old := imported(t, h, login(t, h, testVIN), fixture(t, "snapshot.txt"))
	other := imported(t, h, login(t, h, siblingVIN), fixture(t, "snapshot.txt"))
	trips := threeTrips(t)
	src := brctest.ZIP(brctest.Named("canary/a.brc", trips[2]), brctest.Named("canary/b.brc", trips[0]),
		brctest.Named("canary/c.brc", trips[2]), brctest.Named("canary/d.brc", trips[1]),
		brctest.Named("canary.csv", "canary;1"), brctest.Named("__MACOSX/._canary", "\x00"))
	w := check(t, h, dropped(t, src), http.StatusSeeOther)
	to, c := w.Header().Get("Location"), cookieOf(t, w, cookieName)
	for range 2 {
		body := page(t, h, c, to)
		tags(t, body, 3, 0)
		contains(t, body, old, "3 new reports", `href="#saved"`, `id="saved"`,
			"1 recording is in the archive more than once", "1 text file", "1 system file", "Capture time: 2026-02-03 10:02:00")
		if strings.Index(body, "10:02:00") > strings.Index(body, "10:01:00") {
			t.Error("the latest recording must be on top")
		}
		noCanary(t, "result", body)
	}
	tags(t, page(t, h, c, "/"), 0, 0)
	tags(t, page(t, h, login(t, h, testVIN), to), 0, 0)
	body := page(t, h, c, listed(t, h, dropped(t, src, c)))
	tags(t, body, 0, 3)
	contains(t, body, "No new report", "3 reports were already in the history")
	before := reports(t, db, testVIN)
	if len(before) != 4 {
		t.Fatal("saved twice", len(before))
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if db, err = openStore(t, dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	h = New(db, false)
	c = login(t, h, testVIN)
	for i, e := range before[:3] {
		path := "/reports/" + e.ID
		for _, p := range []string{path, path + "/pdf", path + "/latest", path + "/latest/pdf"} {
			check(t, h, visit(p, c), http.StatusOK)
			check(t, h, visit(p, login(t, h, siblingVIN)), http.StatusNotFound)
		}
		if _, raw := entry(t, db, path); len(raw) != 1 || raw[0] != trips[2-i] {
			t.Error("the original bytes changed", i)
		}
	}
	if left := reports(t, db, siblingVIN); len(left) != 1 || "/reports/"+left[0].ID != other {
		t.Fatal("changed another history")
	}
}

// The history keeps the marks and the link to the trend, and the trend has every recording at its own time.
func TestBatchOnTrend(t *testing.T) {
	h, db := app(t)
	sibling := login(t, h, siblingVIN)
	neighbour := reportID(imported(t, h, sibling, fixture(t, "midtrip.csv")))
	c := login(t, h, testVIN)
	const threeDays = 3 * 24 * 60 // equal readings within two days count as one recording
	src := zipped(tripAt(t, testVIN, 0).BRC(), tripAt(t, testVIN, 2*threeDays).BRC(), tripAt(t, testVIN, threeDays).BRC())
	to := listed(t, h, dropped(t, src, c))
	body := page(t, h, c, to)
	tags(t, body, 3, 0)
	split := regexp.MustCompile(`(?s)<section class="card batch".*?href="#saved".*?href="/trend".*?` +
		`<div class="split">\s*<section class="history">\s*<h2 id="saved">.*?(<a class="row".*?</a>\s*){3}.*?</section>`)
	if !split.MatchString(body) || strings.Count(body, `href="/trend"`) != 1 {
		t.Error("the result, the link to the trend and the reports must follow each other")
	}
	trend := page(t, h, c, trendPath)
	noCanary(t, "trend", trend)
	other := page(t, h, sibling, trendPath)
	contains(t, other, neighbour)
	lacks(t, body+trend, neighbour)
	list := reports(t, db, testVIN)
	for i, e := range list {
		day := fmt.Sprintf("2026-02-%02d", 9-3*i)
		contains(t, body, "Capture time: "+day+" 10:00:00")
		contains(t, trend, `href="?report=`+e.ID+`#selected"`, day+" 10:00:00 to "+day+" 11:48:00")
		lacks(t, other, e.ID, day)
		check(t, h, visit(trendPath+"?report="+e.ID, sibling), http.StatusNotFound)
	}
	contains(t, trend, `class="chart"`)
	lacks(t, trend, ">Unknown<", "Same recording as")
	check(t, h, capture(c, "/reports/"+list[0].ID, "2026-02-01"), http.StatusSeeOther)
	body = page(t, h, c, to)
	tags(t, body, 3, 0)
	contains(t, body, "Capture time: 2026-02-01, entered by the user. The export says 2026-02-09 10:00:00")
	lacks(t, body, "Capture time: 2026-02-09")
}

func TestArchiveForProtectedVehicleAsksOnce(t *testing.T) {
	h, db := app(t)
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, http.StatusSeeOther)
	c, id := parked(t, h, zipped(threeTrips(t)...))
	body := page(t, h, c, dropPath)
	contains(t, body, "The 3 recordings belong", "···· 0001")
	noCanary(t, "password page", body)
	check(t, h, claim(c, id, secret(wrong)), http.StatusUnauthorized)
	if len(reports(t, db, testVIN)) != 0 {
		t.Fatal("saved before the password")
	}
	w := check(t, h, claim(c, id, secret(password)), http.StatusSeeOther)
	tags(t, page(t, h, cookieOf(t, w, cookieName), w.Header().Get("Location")), 3, 0)
	check(t, h, claim(c, id, secret(password)), http.StatusGone)
	if len(reports(t, db, testVIN)) != 3 {
		t.Fatal("one report per recording")
	}
}

func TestArchiveNeedsOneVehicle(t *testing.T) {
	h, db := app(t)
	a, b, none := tripAt(t, testVIN, 0).BRC(), tripAt(t, siblingVIN, 1).BRC(), tripAt(t, "", 2).BRC()
	for want, files := range map[string][]string{
		"different vehicles":            {a, b},
		"different vehicles.":           {a, tripAt(t, testVIN, 3).BRC(), b},
		"recording 2 of 2 has no valid": {a, none},
		"recording 1 of 2 has no valid": {none, tripAt(t, "", 3).BRC()},
	} {
		w := check(t, h, dropped(t, zipped(files...)), http.StatusUnprocessableEntity)
		contains(t, w.Body.String(), want, "Nothing was saved")
		noCanary(t, want, w.Body.String())
		if len(given(w)) != 0 {
			t.Error(want, "opened a vehicle")
		}
	}
	c := login(t, h, siblingVIN)
	src := zipped(a, tripAt(t, testVIN, 1).BRC())
	for _, req := range everyUpload(t, c, src) {
		contains(t, check(t, h, req, http.StatusConflict).Body.String(), "belongs to another vehicle")
	}
	nothingKept(t, h, db, c)
}

func TestArchiveWithOneNamelessRecording(t *testing.T) {
	h, db := app(t)
	c, id := parked(t, h, zipped(nativeFor(t, "").BRC()))
	contains(t, page(t, h, c, dropPath), "no valid VIN", `name="confirm"`)
	manual, _ := url.ParseQuery("vin=" + siblingVIN + "&confirm=yes")
	saved(t, h, claim(c, id, manual))
	if len(reports(t, db, siblingVIN)) != 1 {
		t.Fatal("not saved")
	}
}

func TestArchiveInFormOfOpenVehicle(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	contains(t, page(t, h, c, "/"), ".zip")
	tags(t, page(t, h, c, listed(t, h, uploadNamed(t, c, "Trip", zipped(threeTrips(t)...)))), 3, 0)
	for _, e := range reports(t, db, testVIN) {
		if e.Name != "Trip" {
			t.Error("lost the name", e.Name)
		}
	}
	two := check(t, h, upload(t, c, zipped(native(t).BRC()), fixture(t, "end.txt")), http.StatusUnprocessableEntity)
	contains(t, two.Body.String(), "without a second file")
}

// The last insert fails after the first ones succeeded.
func TestLateFailureSavesNothing(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	raw, postgres := direct(t, dir)
	exec := func(statement string) {
		t.Helper()
		if _, err := raw.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	start := `CREATE TRIGGER late BEFORE INSERT ON reports
WHEN (SELECT count(*) FROM reports)=2 BEGIN SELECT RAISE(ABORT,'canary'); END`
	end := "DROP TRIGGER late"
	if postgres {
		exec(`CREATE FUNCTION late() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
IF (SELECT count(*) FROM reports)=2 THEN RAISE 'canary'; END IF; RETURN NEW; END$$`)
		start, end = "CREATE TRIGGER late BEFORE INSERT ON reports FOR EACH ROW EXECUTE FUNCTION late()", end+" ON reports"
	}
	exec(start)
	h, src := New(db, false), zipped(threeTrips(t)...)
	noCanary(t, "error", check(t, h, dropped(t, src), http.StatusInternalServerError).Body.String())
	c := login(t, h, testVIN)
	nothingKept(t, h, db, c)
	exec(end)
	tags(t, page(t, h, c, listed(t, h, dropped(t, src, c))), 3, 0)
}

func TestRejectedArchiveStoresNothing(t *testing.T) {
	t.Parallel()
	h, db := app(t)
	c := login(t, h, testVIN)
	good := native(t).BRC()
	secret := brctest.Named("b.brc", good)
	secret.Flags = 1
	whole := zipped(threeTrips(t)...)
	for want, src := range map[string]string{
		"unsafe path":    brctest.ZIP(brctest.Named("a.brc", good), brctest.Named("../canary.brc", good)),
		"same path":      brctest.ZIP(brctest.Named("a.brc", good), brctest.Named("a.brc", good)),
		"encrypted":      brctest.ZIP(brctest.Named("a.brc", good), secret),
		"archive.":       zipped(good, whole),
		"incomplete":     whole[:len(whole)-9],
		"16 MiB after":   zipped(good, strings.Repeat("\x00", limit)),
		"no Car Scanner": brctest.ZIP(brctest.Named("canary.csv", "canary;1")),
		"2 different CSV recordings": brctest.ZIP(brctest.Named("canary.csv", native(t).Long()),
			brctest.Named("b.csv", native(t).Wide(";"))),
	} {
		for _, req := range append(everyUpload(t, c, src), dropped(t, src)) {
			w := check(t, h, req, http.StatusUnprocessableEntity)
			contains(t, w.Body.String(), want, "Nothing was saved")
			noCanary(t, want, w.Body.String())
		}
	}
	check(t, h, dropped(t, whole+strings.Repeat("x", limit)), http.StatusRequestEntityTooLarge)
	nothingKept(t, h, db, c)
}
