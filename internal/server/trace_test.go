package server

import (
	"bytes"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

const (
	serverError = "server error"
	unlogged    = "canary"
	levelError  = "ERROR"
)

// client is a browser that keeps its cookies.
type client struct {
	t       *testing.T
	h       http.Handler
	log     *bytes.Buffer
	cookies map[string]*http.Cookie
}

func newClient(t *testing.T, h http.Handler) *client {
	log := &bytes.Buffer{}
	return &client{t, AccessLog(slog.New(slog.NewJSONHandler(log, nil)), h), log, map[string]*http.Cookie{}}
}

// send returns the answer and the log lines of the request.
func (c *client) send(req *http.Request, status int) (*httptest.ResponseRecorder, []map[string]any) {
	c.t.Helper()
	for _, k := range c.cookies {
		req.AddCookie(k)
	}
	c.log.Reset()
	w := check(c.t, c.h, req, status)
	for _, k := range w.Result().Cookies() {
		if c.cookies[k.Name] = k; k.MaxAge < 0 {
			delete(c.cookies, k.Name)
		}
	}
	return w, logged(c.t, c.log)
}

func (c *client) id() string { return c.cookies[traceCookie].Value }

func fetch(path string) *http.Request { return httptest.NewRequest("GET", path, nil) }

// sent returns the ID in the only log line of a request.
func (c *client) sent(req *http.Request, status int) string {
	c.t.Helper()
	_, lines := c.send(req, status)
	if len(lines) != 1 || lines[0]["session"] == nil {
		c.t.Fatal(lines)
	}
	return lines[0]["session"].(string)
}

func TestTraceConnectsTheRequestsOfABrowser(t *testing.T) {
	h, _ := app(t)
	c, other := newClient(t, h), newClient(t, h)
	id := c.sent(fetch("/"), 200)
	if !traceFormat.MatchString(id) || id != c.id() {
		t.Fatalf("logged %q, cookie %q", id, c.id())
	}
	if other.send(fetch("/"), 200); other.id() == id {
		t.Fatal("two browsers share an ID")
	}
	for path, status := range map[string]int{"/static/drop.js": 200, "/nope": 404, "/trend": 303} {
		if c.sent(fetch(path), status) != id {
			t.Error("another ID for", path)
		}
	}
	if c.sent(openReq(testVIN, ""), 303) != id || c.sent(fetch("/"), 200) != id || c.id() != id {
		t.Fatal("opening a vehicle changed the ID")
	}
	token := c.cookies[cookieName].Value
	bound := binding(visit("/", c.cookies[cookieName]))
	for _, secret := range []string{token, bound, testVIN} {
		if strings.Contains(secret, id) || strings.Contains(id, secret) {
			t.Error("the ID is not independent")
		}
	}
}

func TestClosingAVehicleStartsANewTrace(t *testing.T) {
	h, _ := app(t)
	c := newClient(t, h)
	id := c.sent(openReq(testVIN, ""), 303)
	if c.sent(post("/close", nil, nil), 303) != id {
		t.Error("the end of the session belongs to its own ID")
	}
	if next := c.sent(fetch("/"), 200); next == id || next != c.id() {
		t.Error("closing must start a new ID")
	}
}

func TestTraceCookieIsASessionCookie(t *testing.T) {
	for _, secure := range []bool{false, true} {
		db, err := openStore(t, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		k := check(t, New(db, secure), fetch("/"), 200).Result().Cookies()
		if len(k) != 1 || k[0].Name != traceCookie || !k[0].HttpOnly || k[0].SameSite != http.SameSiteStrictMode ||
			k[0].Path != "/" || k[0].Secure != secure || k[0].MaxAge != 0 || !k[0].Expires.IsZero() {
			t.Errorf("secure=%v: %v", secure, k)
		}
	}
}

func TestForeignTraceValueIsReplacedAndNeverLogged(t *testing.T) {
	h, _ := app(t)
	valid := strings.Repeat("A", 26)
	for _, value := range []string{"", unlogged, strings.ToLower(valid), valid + "A", valid[1:], valid[1:] + "1",
		strings.Repeat(unlogged, 600), testVIN, login(t, h, testVIN).Value} {
		c := newClient(t, h)
		c.cookies[traceCookie] = &http.Cookie{Name: traceCookie, Value: value}
		_, lines := c.send(fetch("/"), 200)
		if id := lines[0]["session"]; id != c.id() || id == value || !traceFormat.MatchString(c.id()) {
			t.Errorf("%.40q gives %v and the cookie %q", value, id, c.id())
		}
		if value != "" && strings.Contains(c.log.String(), `"`+value+`"`) || strings.Contains(c.log.String(), unlogged) {
			t.Errorf("%.40q is in the log", value)
		}
	}
}

func TestClientWithoutCookiesWorks(t *testing.T) {
	h, _ := app(t)
	seen := map[any]bool{}
	for range 3 {
		_, lines := newClient(t, h).send(fetch("/"), 200)
		seen[lines[0]["session"]] = true
	}
	if len(seen) != 3 {
		t.Error("each request needs its own ID", seen)
	}
	c := login(t, h, testVIN)
	check(t, h, visit(imported(t, h, c, fixture(t, "snapshot.txt")), c), 200)
}

// failed returns the only error line, which must have the ID of the browser and of the page.
func failed(t *testing.T, c *client, w *httptest.ResponseRecorder, lines []map[string]any, level string) string {
	t.Helper()
	i := slices.IndexFunc(lines, func(m map[string]any) bool { return m["msg"] == serverError })
	if i < 0 || len(lines) != 2 {
		t.Fatal("want one error line and one request line", lines)
	}
	m, request := lines[i], lines[1-i]
	for _, k := range []string{"session", "method", "path", "status"} {
		if m[k] == nil || m[k] != request[k] {
			t.Errorf("%s: %v in the error, %v in the request", k, m[k], request[k])
		}
	}
	cause, _ := m["cause"].(string)
	if m["session"] != c.id() || m["level"] != level || cause == "" || strings.Contains(w.Body.String(), cause) {
		t.Errorf("error line %v for %q", m, w.Body)
	}
	return cause
}

func TestStoreErrorLeavesItsCauseInTheLog(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	c := newClient(t, New(db, false))
	c.send(openReq(testVIN, ""), 303)
	raw, _ := direct(t, dir)
	if _, err = raw.ExecContext(t.Context(), "DROP TABLE profile_preferences"); err != nil {
		t.Fatal(err)
	}
	for _, req := range []*http.Request{fetch("/?batch=" + unlogged), post("/profile", url.Values{fieldAction: {"clear"},
		"binding": {binding(visit("/", c.cookies[cookieName]))}}, nil)} {
		w, lines := c.send(req, 500)
		cause := failed(t, c, w, lines, levelError)
		if got := strings.TrimPrefix(cause, string(storePreference)); got != " (sqlite 1)" && got != " (SQLSTATE 42P01)" {
			t.Errorf("useless cause %q", cause)
		}
		body := w.Body.String()
		contains(t, body, c.id())
		lacks(t, body, "no such table", "SQLSTATE", "preferences")
		lacks(t, c.log.String(), unlogged, c.cookies[cookieName].Value)
	}
}

// The write fails, and so does the last check of the session before the answer.
func TestTwoFailuresOfARequestGiveOneErrorLine(t *testing.T) {
	h, db := app(t)
	c := newClient(t, h)
	c.send(openReq(testVIN, ""), 303)
	req := rename(c.cookies[cookieName], "/reports/x", unlogged)
	req.Body = io.NopCloser(&trigger{req.Body, func() { _ = db.Close() }})
	w, lines := c.send(req, 500)
	if cause := failed(t, c, w, lines, levelError); !strings.HasPrefix(cause, string(storeName)+" (") ||
		!strings.Contains(cause, "; "+string(storeSession)+" (") {
		t.Errorf("causes %q", cause)
	}
	lacks(t, c.log.String(), unlogged)
}

func TestBrokenTemplateNamesItsPlace(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, battery.Shipped)
	a.page = template.Must(template.New("app").Parse(`{{template "place" .}}{{define "place"}}{{.Missing}}{{end}}`))
	c := newClient(t, a.routes())
	w, lines := c.send(fetch("/"), 500)
	if cause := failed(t, c, w, lines, levelError); cause != string(templateRender)+" (place)" {
		t.Errorf("useless cause %q", cause)
	}
	contains(t, w.Body.String(), "Could not render the page", c.id())
}

func TestOverloadGetsAWarningAndKeepsItsText(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, battery.Shipped)
	for i := range anonymousCount {
		a.waiting.hold(strconv.Itoa(i), pending{anonymous: true}, time.Now().Add(time.Hour))
	}
	enroll(t, a.routes(), testVIN, setupCode(t, db, testVIN), password, 303)
	c := newClient(t, a.routes())
	w, lines := c.send(dropped(t, native(t).BRC()), http.StatusServiceUnavailable)
	if cause := failed(t, c, w, lines, "WARN"); cause != string(overloadParked) {
		t.Error(cause)
	}
	contains(t, w.Body.String(), "Too many uploads wait")
	lacks(t, w.Body.String(), c.id())
}

func TestOnlyAnOverloadIsAWarning(t *testing.T) {
	for name, c := range map[string]struct {
		status      int
		causes      []cause
		level, want string
	}{
		"overload":    {503, []cause{overloadParked}, "WARN", string(overloadParked)},
		"other cause": {503, []cause{storeReports}, levelError, string(storeReports)},
		"overload and errors": {500, []cause{overloadParked, storeReports}, levelError,
			string(overloadParked + "; " + storeReports)},
		"no cause":       {503, nil, levelError, string(notRecorded)},
		"unknown status": {502, nil, levelError, string(notRecorded)},
	} {
		var buf bytes.Buffer
		h := AccessLog(slog.New(slog.NewJSONHandler(&buf, nil)), http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {
				for _, op := range c.causes {
					note(r.Context(), op, nil)
				}
				w.WriteHeader(c.status)
			}))
		h.ServeHTTP(httptest.NewRecorder(), fetch("/x"))
		if m := logged(t, &buf); len(m) != 2 || m[0]["cause"] != c.want || m[0]["level"] != c.level {
			t.Errorf("%s: %v", name, m)
		}
	}
}

func TestHealthProbesHaveNoTrace(t *testing.T) {
	h, db := app(t)
	c := newClient(t, h)
	for _, status := range []int{200, 503} {
		for path, want := range map[string]int{"/healthz": 200, "/readyz": status} {
			if w := check(t, c.h, fetch(path), want); len(w.Result().Cookies()) != 0 || c.log.Len() != 0 {
				t.Error(path, w.Result().Cookies(), c.log)
			}
		}
		_ = db.Close()
	}
}
