package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/store"
)

const (
	canaryName     = "Canary trip"
	canaryProvider = "Canary battery laboratory"
	neighbourName  = "Neighbour trip"
)

// vehicleAnswer is a request whose answer tells something about a vehicle. shows is a part of that answer.
type vehicleAnswer struct {
	shows   string
	request func(t *testing.T, h http.Handler, db *store.Store, c *http.Cookie, report, entry string) *http.Request
}

func get(suffix string) func(*testing.T, http.Handler, *store.Store, *http.Cookie, string, string) *http.Request {
	return func(_ *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie, report, _ string) *http.Request {
		return visit(report+suffix, c)
	}
}

func getTest(suffix string) func(*testing.T, http.Handler, *store.Store, *http.Cookie, string, string) *http.Request {
	return func(_ *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie, _, entry string) *http.Request {
		return visit(entry+suffix, c)
	}
}

func waits(t *testing.T, h http.Handler, c *http.Cookie) string {
	t.Helper()
	check(t, h, uploadAs(t, c, askFirst, fixture(t, startFile)), 303)
	return importID.FindStringSubmatch(page(t, h, c, reviewPath))[1]
}

// vehicleAnswers has a request for every route that can show data of a vehicle. A name after "#" is a second
// case of the same route. Most POST routes show data only when they reject a form.
var vehicleAnswers = map[string]vehicleAnswer{
	"GET /{$}": {canaryName, func(_ *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie, _,
		_ string) *http.Request {
		return visit("/", c)
	}},
	"GET /reports/{id}":            {canaryName, get("")},
	"GET /reports/{id}/latest":     {canaryName, get("/latest")},
	"GET /reports/{id}/pdf":        {"%PDF", get("/pdf")},
	"GET /reports/{id}/latest/pdf": {"%PDF", get("/latest/pdf")},
	"GET /trend": {canaryName, func(_ *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie, _,
		_ string) *http.Request {
		return visit(trendPath, c)
	}},
	"GET /trend#tests": {canaryProvider, func(_ *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie, _,
		_ string) *http.Request {
		return visit(trendPath, c)
	}},
	"GET /trend#details": {canaryName, func(_ *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie, report,
		_ string) *http.Request {
		return visit(trendPath+"?report="+reportID(report), c)
	}},
	"POST /reports/{id}/captured": {"valid capture date", func(_ *testing.T, _ http.Handler, _ *store.Store,
		c *http.Cookie, report, _ string) *http.Request {
		return capture(c, report, "soon")
	}},
	"GET /tests/{id}":        {canaryProvider, getTest("")},
	"GET /tests/{id}/edit":   {canaryProvider, getTest("/edit")},
	"GET /tests/{id}/delete": {canaryProvider, getTest("/delete")},
	"GET /tests/new": {firstCar, func(_ *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie, _,
		_ string) *http.Request {
		return visit("/tests/new", c)
	}},
	"GET /import": {"Škoda Enyaq", func(t *testing.T, h http.Handler, _ *store.Store, c *http.Cookie, _,
		_ string) *http.Request {
		waits(t, h, c)
		return visit(reviewPath, c)
	}},
	"GET /{$}#archive": {newTag, func(t *testing.T, h http.Handler, _ *store.Store, c *http.Cookie, _,
		_ string) *http.Request {
		return visit(listed(t, h, dropped(t, zipped(threeTrips(t)...), c)), c)
	}},
	"GET /reports/{id}#archive": {"already in the history", func(t *testing.T, h http.Handler, _ *store.Store,
		c *http.Cookie, _, _ string) *http.Request {
		src := zipped(native(t).BRC())
		check(t, h, dropped(t, src, c), 303)
		return visit(check(t, h, dropped(t, src, c), 303).Header().Get("Location"), c)
	}},
	"GET /import#archive": {"started 2026-02-03 10:09:00", func(t *testing.T, h http.Handler, _ *store.Store,
		c *http.Cookie, _, _ string) *http.Request {
		check(t, h, dropped(t, zipped(native(t).BRC(), atRest(t, 9)), c), 303)
		return visit(reviewPath, c)
	}},
	"POST /import#archive": {"started 2026-02-03 10:09:00", func(t *testing.T, h http.Handler, _ *store.Store,
		c *http.Cookie, _, _ string) *http.Request {
		check(t, h, dropped(t, zipped(native(t).BRC(), atRest(t, 9)), c), 303)
		return leave(c, importID.FindStringSubmatch(page(t, h, c, reviewPath))[1], "")
	}},
	"POST /import": {"Škoda Enyaq", func(t *testing.T, h http.Handler, _ *store.Store, c *http.Cookie, _,
		_ string) *http.Request {
		return answer(c, waits(t, h, c), saveAction, "")
	}},
	"POST /import#gone": {canaryName, func(_ *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie, _,
		_ string) *http.Request {
		return answer(c, "stale", saveAction, "")
	}},
	"POST /reports": {canaryName, func(t *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie, _,
		_ string) *http.Request {
		return upload(t, c, "Unknown sensor: 30 V")
	}},
	"POST /drop": {canaryName, func(t *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie, _,
		_ string) *http.Request {
		return dropped(t, "x", c)
	}},
	"POST /reports/{id}/name": {"report name", func(_ *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie, report,
		_ string) *http.Request {
		return rename(c, report, strings.Repeat("x", 81))
	}},
	"POST /reports/{id}/intervals": {"Only ambiguous", func(_ *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie,
		report, _ string) *http.Request {
		return confirmReq(c, report+"/intervals", "0", "false")
	}},
	"POST /reports/{id}/dashboard": {"rejected", func(t *testing.T, h http.Handler, _ *store.Store, c *http.Cookie, _,
		_ string) *http.Request {
		pair := upload(t, c, fixture(t, "conflict-start.txt"), fixture(t, "conflict-end.txt"))
		return confirmForm(c, check(t, h, pair, 303).Header().Get("Location")+"/dashboard", dashboardForm("20", "90"))
	}},
	"POST /profile": {canaryName, func(_ *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie, _,
		_ string) *http.Request {
		return prefer(c, "remember", "synthetic-z@1")
	}},
	"POST /tests": {"not state it", func(_ *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie, _,
		_ string) *http.Request {
		return confirmForm(c, testsPath, url.Values{})
	}},
	"POST /tests/{id}": {"Edit battery test", func(_ *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie, _,
		entry string) *http.Request {
		return confirmForm(c, entry, revised(url.Values{}, "1"))
	}},
	"POST /tests/{id}/delete": {"The entry changed", func(_ *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie, _,
		entry string) *http.Request {
		return confirmForm(c, entry+"/delete", revised(url.Values{}, "7"))
	}},
}

const (
	staticScript = "static script"
	newSession   = "answers with the form or opens a new session"
	ownUpload    = "only about the file that this browser sent"
	byLink       = "a public report needs no session"
)

// withoutVehicleData lists the routes whose answers say nothing about a vehicle.
var withoutVehicleData = map[string]string{
	"GET /static/app.css":     "stylesheet",
	"GET /static/theme.js":    staticScript,
	"GET /static/drop.js":     staticScript,
	"GET /static/password.js": staticScript,
	"GET /static/paste.js":    staticScript,
	"GET /static/passkey.js":  staticScript,
	"GET /healthz":            "health of the server",
	"GET /readyz":             "health of the server",
	"GET /sign-in":            "form without data",
	"POST /sign-in":           newSession,
	"POST /sign-out":          "answers with a redirect",
	"GET /code":               "form without data",
	"POST /code":              newSession,
	"GET /account":            ownAccount,
	"GET /admin/accounts":     adminOnly,

	"POST /upload":         ownUpload,
	"GET /upload":          ownUpload,
	"POST /upload/answer":  ownUpload,
	"GET /r/{link}":        byLink,
	"GET /r/{link}/pdf":    byLink,
	"GET /r/{link}/latest": byLink,

	"GET /r/{link}/latest/pdf":           byLink,
	"GET /admin/accounts/{id}":           adminOnly,
	"GET /admin/accounts/{id}/delete":    adminOnly,
	"POST /admin/accounts":               adminOnly,
	"POST /admin/accounts/{id}/code":     adminOnly,
	"POST /admin/accounts/{id}/username": adminOnly,
	"POST /admin/accounts/{id}/role":     adminOnly,
	"POST /admin/accounts/{id}/delete":   adminOnly,
	"POST /account/username":             ownAccount,
	"POST /account/passkeys/options":     ownAccount,
	"POST /account/passkeys":             ownAccount,
	"POST /account/passkeys/{id}/revoke": ownAccount,
	"POST /sign-in/passkey/options":      "a challenge without data",
	"POST /sign-in/passkey":              newSession,
	"POST /account/password":             ownAccount,
	"POST /account/sign-out":             ownAccount,
}

// A new route fails here until it has a case in vehicleAnswers or a reason in withoutVehicleData.
func TestEveryAnswerIsKnown(t *testing.T) {
	known := map[string]bool{}
	for name := range vehicleAnswers {
		route, _, _ := strings.Cut(name, "#")
		known[route] = true
	}
	for name := range accountAnswers() {
		route, _, _ := strings.Cut(name, "#")
		known[route] = true
	}
	addVehicleRoutes(known)
	for route := range adminAnswers(noArchive) {
		known[route] = true
	}
	for route := range withoutVehicleData {
		known[route] = true
	}
	found := routes(t)
	for route := range found {
		if !known[route] {
			t.Errorf("%s can show vehicle data, but no test ends its session before the answer", route)
		}
	}
	for route := range known {
		if _, ok := found[route]; !ok {
			t.Errorf("%s does not exist", route)
		}
	}
}

// afterCheck runs f right after the first successful session check of a request, when the log gets the account.
type afterCheck struct {
	context.Context
	f func()
}

func (c *afterCheck) Value(key any) any {
	if key == (logAttrsKey{}) && c.f != nil {
		f := c.f
		c.f = nil
		f()
	}
	return c.Context.Value(key)
}

func (a vehicleAnswer) prepare(t *testing.T, h http.Handler, db *store.Store) *http.Request {
	c := login(t, h, testVIN)
	report := check(t, h, uploadNamed(t, c, canaryName, fixture(t, startFile)), 303).Header().Get("Location")
	form := minimal()
	form.Set(fieldProvider, canaryProvider)
	return a.request(t, h, db, c, report, entered(t, h, c, form))
}

func TestGateStaysShutWhenTheCheckFails(t *testing.T) {
	w := httptest.NewRecorder()
	g := &sessionGate{ResponseWriter: w, r: fetch("/"), check: func() error { return errors.New("database is closed") }}
	for range 2 {
		if n, err := g.Write([]byte(canaryName)); n != len(canaryName) || err != nil {
			t.Fatal(n, err)
		}
		g.WriteHeader(http.StatusOK)
	}
	if w.Code != 500 || !strings.HasPrefix(w.Body.String(), "Could not check the session\n") {
		t.Fatal(w.Code, w.Body)
	}
}
