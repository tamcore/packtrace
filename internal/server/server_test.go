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
	return w.Result().Cookies()[0]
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
		"/static/theme.js": "text/javascript; charset=utf-8", "/static/app.css": "text/css; charset=utf-8"} {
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

func TestHistoryLayoutKeepsReportsBesideForms(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	body := check(t, h, visit("/", c), 200).Body.String()
	split := regexp.MustCompile(`(?s)<div class="split">\s*<div class="side">.*?Vehicle password.*?</div>\s*` +
		`<section class="history">`)
	if !split.MatchString(body) {
		t.Fatal("history page grid must have two columns: forms, then saved reports")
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
