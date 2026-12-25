package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"uuid"

	"github.com/tamcore/packtrace/internal/store"
)

const (
	tripName      = "Road trip 21.12.26"
	fieldName     = "name"
	fieldCaptured = "captured"
)

func rename(c *http.Cookie, path, name string) *http.Request {
	return confirmForm(c, path+"/name", url.Values{fieldName: {name}})
}

func TestNamedImport(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	snapshot := fixture(t, "snapshot.txt")
	named := check(t, h, uploadNamed(t, c, "  "+tripName+" ", snapshot), 303).Header().Get("Location")
	check(t, h, upload(t, c, snapshot), 303)
	check(t, h, uploadNamed(t, c, strings.Repeat("x", 81), snapshot), 422)
	home := check(t, h, visit("/", c), 200).Body.String()
	if !strings.Contains(home, "<b>"+tripName+"</b>") || !strings.Contains(home, "<b>Snapshot</b>") ||
		!strings.Contains(home, "Saved reports <em>2</em>") {
		t.Fatal(home)
	}
	for _, p := range []string{named, named + "/latest"} {
		if b := check(t, h, visit(p, c), 200).Body.String(); !strings.Contains(b, "<h1>"+tripName+"</h1>") {
			t.Fatal(p, b)
		}
		check(t, h, visit(p+"/pdf", c), 200)
	}
}

func TestRenameReport(t *testing.T) {
	var logs bytes.Buffer
	h, db := app(t)
	h = AccessLog(slog.New(slog.NewJSONHandler(&logs, nil)), h)
	c := login(t, h, testVIN)
	input := fixture(t, "snapshot.txt")
	path := check(t, h, uploadNamed(t, c, "Imported alias", input), 303).Header().Get("Location")
	check(t, h, uploadNamed(t, c, "Rejected 東京", input), 422)
	if loc := check(t, h, rename(c, path, "Trip <x> & co"), 303).Header().Get("Location"); loc != path {
		t.Fatal(loc)
	}
	for _, p := range []string{"/", path} {
		b := check(t, h, visit(p, c), 200).Body.String()
		if !strings.Contains(b, "Trip &lt;x&gt; &amp; co") || strings.Contains(b, "<x>") {
			t.Fatal(p, b)
		}
	}
	other := login(t, h, "TEST0000000010001")
	check(t, h, rename(other, path, "Stolen"), 404)
	stale := rename(c, path, "Stolen")
	stale.Header.Del("Cookie")
	stale.AddCookie(other)
	check(t, h, stale, 409)
	check(t, h, httptest.NewRequest("POST", path+"/name", nil), 401)
	check(t, h, rename(c, path, strings.Repeat("x", 81)), 422)
	check(t, h, rename(c, path, "東京"), 422)
	check(t, h, rename(c, "/reports/missing", tripName), 404)
	check(t, h, rename(c, path, tripName), 303)
	if b := check(t, h, visit(path+"/latest", c), 200).Body.String(); !strings.Contains(b, "<h1>"+tripName+"</h1>") {
		t.Fatal("recalculated view lost the name", b)
	}
	check(t, h, rename(c, path, "   "), 303)
	if b := check(t, h, visit(path, c), 200).Body.String(); !strings.Contains(b, "<h1>Snapshot</h1>") {
		t.Fatal("cleared name did not fall back", b)
	}
	v, _ := store.VehicleFor(testVIN)
	if _, files, err := db.Get(t.Context(), v, strings.TrimPrefix(path, "/reports/"), true); err != nil ||
		files[0] != input {
		t.Fatal("rename changed the archived input", err)
	}
	if !strings.Contains(logs.String(), `"path":"/reports"`) || !strings.Contains(logs.String(), path+"/name") {
		t.Fatal("import or rename not logged", logs.String())
	}
	for _, leak := range []string{"Trip", "Road trip", "Stolen", "Imported alias", "Rejected"} {
		if strings.Contains(logs.String(), leak) {
			t.Fatalf("log leaks the name %q", leak)
		}
	}
}

// CI has no browser, so this pins the markup and the rule that keep an unbreakable name inside its flex row.
func TestLongNameCanWrap(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	name := strings.Repeat("W", 80)
	path := check(t, h, uploadNamed(t, c, name, fixture(t, "snapshot.txt")), 303).Header().Get("Location")
	for p, markup := range map[string]string{
		"/":              `(?s)<a class="row"[^>]*>\s*<div><b>` + name + `</b>`,
		path:             `(?s)<section class="heading">\s*<div>.*?<h1>` + name + `</h1>`,
		path + "/latest": `(?s)<section class="heading">\s*<div>.*?<h1>` + name + `</h1>`,
	} {
		if b := check(t, h, visit(p, c), 200).Body.String(); !regexp.MustCompile(markup).MatchString(b) {
			t.Fatal(p, b)
		}
	}
	css := check(t, h, httptest.NewRequest("GET", "/static/app.css", nil), 200).Body.String()
	for _, rule := range []string{
		".heading>:first-child,.row>:first-child{min-width:0;overflow-wrap:anywhere}",
		".heading .buttons{flex:none}",
	} {
		if !strings.Contains(css, rule) {
			t.Fatal("missing rule", rule)
		}
	}
}

// Every other form of an ID gets the same answer as an unknown one, on both databases and without a server error.
func TestAddressesNeedTheCanonicalID(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := imported(t, h, c, fixture(t, startFile))
	id := strings.TrimPrefix(path, "/reports/")
	unknown := check(t, h, visit("/reports/"+uuid.NewV7().String(), c), http.StatusNotFound).Body.String()
	for _, other := range []string{strings.ToUpper(id), "{" + id + "}", "urn:uuid:" + id, strings.ReplaceAll(id, "-", ""),
		" " + id, id + "0", strings.Repeat("a", 48), "other", "'"} {
		at := "/reports/" + url.PathEscape(other)
		for _, page := range []string{"", "/pdf", "/latest", "/latest/pdf"} {
			if body := check(t, h, visit(at+page, c), http.StatusNotFound).Body.String(); body != unknown {
				t.Errorf("%s%s has another answer than an unknown report: %s", at, page, body)
			}
		}
		for _, write := range []*http.Request{rename(c, at, tripName), capture(c, at, "2026-01-02"),
			confirmForm(c, at+"/intervals", bounds(t, "false")), confirmForm(c, at+"/dashboard", dashboardForm("100", "12"))} {
			check(t, h, write, http.StatusNotFound)
		}
	}
	if body := page(t, h, c, path); strings.Contains(body, tripName) {
		t.Error("a wrong address changed the report")
	}
}

// The name and the capture date belong to the report. Their forms must not change the shown interval.
func TestSavingAnEditKeepsTheInterval(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := imported(t, h, c, fixture(t, "conflict.csv"))
	hidden := regexp.MustCompile(`name="was" value="([^"]+)"`)
	for _, view := range []string{path + "?interval=2", path + "/latest?interval=2"} {
		was := hidden.FindAllStringSubmatch(page(t, h, c, view), -1)
		if len(was) != 2 {
			t.Fatalf("%s: %d forms keep the interval", view, len(was))
		}
		for field, value := range map[string]string{fieldName: tripName, fieldCaptured: "2026-01-02"} {
			form := url.Values{field: {value}, "was": {was[0][1]}}
			to := check(t, h, confirmForm(c, path+"/"+field, form), 303).Header().Get("Location")
			body := page(t, h, c, to)
			contains(t, body, "55.67 kWh", path+"/pdf?interval=2")
			lacks(t, body, "Another interval")
		}
	}
	strange := url.Values{fieldName: {tripName}, "was": {"x&interval=9#\"><b>"}}
	to := check(t, h, confirmForm(c, path+"/name", strange), 303).Header().Get("Location")
	contains(t, page(t, h, c, to), "7.00 kWh")
	scan := imported(t, h, c, fixture(t, startFile))
	lacks(t, page(t, h, c, scan), `name="was"`)
	if to = check(t, h, rename(c, scan, tripName), 303).Header().Get("Location"); to != scan {
		t.Error("leads to", to)
	}
}
