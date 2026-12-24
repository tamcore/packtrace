package server

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/pgtest"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/version"
)

func upload(t *testing.T, cookie *http.Cookie, files ...string) *http.Request {
	t.Helper()
	return uploadForm(t, cookie, nil, files...)
}

func uploadNamed(t *testing.T, cookie *http.Cookie, name string, files ...string) *http.Request {
	t.Helper()
	return uploadForm(t, cookie, map[string]string{"name": name}, files...)
}

func uploadForm(t *testing.T, cookie *http.Cookie, fields map[string]string, files ...string) *http.Request {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	req := httptest.NewRequest("POST", "/reports", nil)
	req.AddCookie(cookie)
	if err := w.WriteField("binding", binding(req)); err != nil {
		t.Fatal(err)
	}
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	for i, f := range files {
		name := []string{"start", "end"}[i]
		p, err := w.CreateFormFile(name, "secret-vin.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(p, f); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest("POST", "/reports", &b)
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", w.FormDataContentType())
	return req
}

// openStore opens the backend under test: PostgreSQL if the environment names a server, else SQLite.
func openStore(t *testing.T, dir string) (*store.Store, error) {
	t.Helper()
	if dsn := pgtest.DSN(t, dir); dsn != "" {
		return store.OpenPostgres(t.Context(), dsn)
	}
	return store.Open(dir)
}

func app(t *testing.T) (http.Handler, *store.Store) {
	t.Helper()
	db, err := openStore(t, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return New(db, false), db
}

func check(t *testing.T, h http.Handler, req *http.Request, status int) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != status {
		t.Fatalf("%s: %d want %d %s", req.URL, w.Code, status, w.Body.String())
	}
	return w
}

const testVIN = "TEST0000000000001"

func login(t *testing.T, h http.Handler, vin string) *http.Cookie {
	t.Helper()
	req := httptest.NewRequest("POST", "/open", strings.NewReader("vin="+vin))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := check(t, h, req, 303)
	return given(w)[0]
}

func visit(path string, c *http.Cookie) *http.Request {
	r := httptest.NewRequest("GET", path, nil)
	r.AddCookie(c)
	return r
}

func TestUpload(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	raw, err := os.ReadFile("../../testdata/snapshot.txt")
	if err != nil {
		t.Fatal(err)
	}
	input := "\ufeff" + string(raw) + "\nVIN: PRIVATE\r\n"
	w := check(t, h, upload(t, c, input), 303)
	path := w.Header().Get("Location")
	for _, url := range []string{"/", path, path + "/pdf", path + "/latest", path + "/latest/pdf",
		"/static/app.css", "/healthz", "/readyz"} {
		resp := check(t, h, visit(url, c), 200)
		for _, key := range []string{"PRIVATE", "secret-vin", testVIN} {
			if strings.Contains(resp.Body.String(), key) {
				t.Fatal("leak")
			}
		}
		if url == path && !strings.Contains(resp.Body.String(), "No benchmark") {
			t.Fatal("missing benchmark notice")
		}
	}
	v, _ := store.VehicleFor(testVIN)
	_, files, err := db.Get(t.Context(), v, strings.TrimPrefix(path, "/reports/"), true)
	if err != nil || files[0] != input {
		t.Fatal("lost original bytes")
	}
	other := login(t, h, "TEST0000000000002")
	check(t, h, visit(path, other), 404)
	check(t, h, visit(path+"/latest/pdf", other), 404)
	check(t, h, visit(path, login(t, h, strings.ToLower(testVIN))), 200)
	logout := httptest.NewRequest("POST", "/close", nil)
	logout.AddCookie(c)
	check(t, h, logout, 303)
	check(t, h, visit(path, c), 404)
}

func TestWideUpload(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	const label = "[8C.BMS] State of charge Display (%);[8C.BMS] Total accumulated charge (kWh) (kWh);" +
		"[8C.BMS] Total accumulated discharge (kWh) (kWh)"
	const input = "\ufefftime;" + label + ";LATITUDE;LONGTITUDE;\r\n" +
		"23:59:30.000;80;2000;-3000;91.2345;181.2345;\r\n00:00:30.000;70;2000;-3008;91.2345;181.2345;\r\n"
	path := check(t, h, upload(t, c, input), 303).Header().Get("Location")
	for _, url := range []string{"/", path, path + "/pdf", path + "/latest"} {
		if strings.Contains(check(t, h, visit(url, c), 200).Body.String(), "1.2345") {
			t.Fatal("location leaked")
		}
	}
	v, _ := store.VehicleFor(testVIN)
	r, files, err := db.Get(t.Context(), v, strings.TrimPrefix(path, "/reports/"), true)
	if err != nil || files[0] != input || r.Energy != "8.00" {
		t.Fatalf("%v %+v", err, r)
	}
	bad := strings.Replace(input, "00:00:30.000", "12:00:00.000", 1)
	if strings.Contains(check(t, h, upload(t, c, bad), 422).Body.String(), "1.2345") {
		t.Fatal("location leaked in error")
	}
}

func TestErrors(t *testing.T) {
	h, _ := app(t)
	check(t, h, httptest.NewRequest("GET", "/", nil), 200)
	check(t, h, httptest.NewRequest("POST", "/open", nil), 400)
	check(t, h, httptest.NewRequest("POST", "/reports", nil), 401)
	c := login(t, h, testVIN)
	check(t, h, upload(t, c), 400)
	check(t, h, upload(t, c, "bad"), 422)
	r := upload(t, c, "bad")
	r.Header.Set("Origin", "https://elsewhere.test")
	check(t, h, r, 403)
	stale := upload(t, c, "bad")
	stale.Header.Del("Cookie")
	stale.AddCookie(login(t, h, "TEST0000000010001"))
	check(t, h, stale, 409)
}

const javascript = "text/javascript; charset=utf-8"

func TestTheme(t *testing.T) {
	h, _ := app(t)
	page := check(t, h, httptest.NewRequest("GET", "/", nil), 200)
	want := "default-src 'none'; script-src 'self'; style-src 'self'; form-action 'self'; frame-ancestors 'none'"
	if got := page.Header().Get("Content-Security-Policy"); got != want {
		t.Fatalf("CSP %q", got)
	}
	for _, s := range []string{`<meta name="color-scheme" content="light dark">`,
		`<script src="/static/theme.js"></script>`, `<select id="theme"`, `value="dark"`} {
		if !strings.Contains(page.Body.String(), s) {
			t.Fatalf("page lacks %s", s)
		}
	}
	for path, ctype := range map[string]string{
		"/static/theme.js": javascript, "/static/password.js": javascript, "/static/paste.js": javascript,
		"/static/app.css": "text/css; charset=utf-8"} {
		w := check(t, h, httptest.NewRequest("GET", path, nil), 200)
		if w.Header().Get("Content-Type") != ctype || w.Body.Len() == 0 {
			t.Fatalf("%s: %q", path, w.Header().Get("Content-Type"))
		}
	}
	css := check(t, h, httptest.NewRequest("GET", "/static/app.css", nil), 200).Body.String()
	if !strings.Contains(css, "color-scheme:light dark") || !strings.Contains(css, "[data-theme=dark]") {
		t.Fatal("css lacks theme rules")
	}
}

// The columns stand in the order of the source, so the focus and a narrow screen follow the same order.
func TestHistoryLayoutKeepsReportsBesideForms(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	const saved, forms = `(?s)<div class="split">\s*<section class="history">\s*<h2 id="saved">.*`,
		`</section>\s*<div class="side">.*?id="new-report".*id="settings".*id="vehicle-password".*`
	links := func(name, columns, want string) {
		body := page(t, h, c, "/")
		if !regexp.MustCompile(columns).MatchString(body) || strings.Count(body, `id="tests"`) != 1 {
			t.Fatal(name, ": the grid must have two columns: saved content, then the forms")
		}
		shortcuts, _, _ := strings.Cut(body, `<div class="split">`)
		_, shortcuts, _ = strings.Cut(shortcuts, `<nav class="jump"`)
		got := strings.Join(regexp.MustCompile(`[#/][a-z-]+"`).FindAllString(shortcuts, -1), "")
		if got != want {
			t.Errorf("%s: shortcuts %q, want %q", name, got, want)
		}
	}
	links("empty", saved+"Start with a parked scan.*Measure a drive.*"+forms+`id="tests"`,
		`#new-report"#settings"#vehicle-password"#tests"`)
	entered(t, h, c, minimal())
	links("tests only", saved+`Start with a parked scan.*id="tests".*`+forms,
		`/trend"#tests"#new-report"#settings"#vehicle-password"`)
	imported(t, h, c, fixture(t, "snapshot.txt"))
	links("reports", saved+`class="row".*id="tests".*`+forms,
		`#saved"/trend"#tests"#new-report"#settings"#vehicle-password"`)
	lacks(t, page(t, h, c, "/"), "Start with a parked scan")
}

// The size of the page needs a browser. This keeps everything above the VIN form short.
func TestStartPageOpensWithVINForm(t *testing.T) {
	h, _ := app(t)
	body := check(t, h, httptest.NewRequest("GET", "/", nil), 200).Body.String()
	order := regexp.MustCompile(`(?s)<h1>[^<]*</h1>\s*<p>[^<]*<a href="#drop">[^<]*</a>[^<]*</p>\s*</section>\s*` +
		`<div class="split even">\s*<section [^>]*id="open">.*?action="/open".*?name="vin".*?name="password".*?` +
		`<button>Open vehicle.*?<details><summary>Set or reset.*?</details>\s*</section>\s*` +
		`<form [^>]*id="drop".*?id="drop-hint">.*?<button>`)
	if !order.MatchString(body) {
		t.Error("the start page must show the VIN form first, then the import with its privacy notice")
	}
	refused := check(t, h, openReq("bad", ""), 400).Body.String()
	if a, b := strings.Index(refused, `role="alert"`), strings.Index(refused, `id="open"`); a < 0 || a > b {
		t.Error("an error must stand above the form")
	}
}

func TestReadinessFollowsDatabase(t *testing.T) {
	h, db := app(t)
	check(t, h, httptest.NewRequest("GET", "/readyz", nil), 200)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if b := check(t, h, httptest.NewRequest("GET", "/readyz", nil), 503).Body.String(); b != "not ready\n" {
		t.Fatal("readiness must not expose details", b)
	}
	check(t, h, httptest.NewRequest("GET", "/healthz", nil), 200)
}

func TestFooterLinksToRunningVersion(t *testing.T) {
	previous := version.Version
	t.Cleanup(func() { version.Version = previous })
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := check(t, h, upload(t, c, fixture(t, "snapshot.txt")), 303).Header().Get("Location")
	for _, v := range []string{"dev", "v1.2.3"} {
		version.Version = v
		want := `<footer><a href="https://github.com/tamcore/packtrace" referrerpolicy="no-referrer">Packtrace ` + v +
			`</a></footer>`
		for name, req := range map[string]*http.Request{
			"landing page": httptest.NewRequest("GET", "/", nil),
			"history":      visit("/", c),
			"report":       visit(path, c),
			"new analysis": visit(path+"/latest", c),
		} {
			b := check(t, h, req, 200).Body.String()
			if !strings.Contains(b, want) {
				t.Errorf("%s %s: footer link missing", v, name)
			}
			if strings.Contains(b, "Owner measurements only") {
				t.Errorf("%s %s: old footer text", v, name)
			}
		}
	}
}
