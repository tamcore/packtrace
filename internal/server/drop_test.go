package server

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

const (
	dropPath      = "/drop"
	claimPath     = "/drop/open"
	fieldPassword = "password"
	fieldConfirm  = "confirm"
	confirmed     = "yes"
)

// dropped posts a file to the landing page form, as a drop and the file picker do.
func dropped(t *testing.T, src string, cookies ...*http.Cookie) *http.Request {
	t.Helper()
	var b bytes.Buffer
	form := multipart.NewWriter(&b)
	p, err := form.CreateFormFile("start", "secret-vin.brc")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(p, src); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", dropPath, nil)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	if err = errors.Join(form.WriteField("binding", binding(r)), form.Close()); err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", form.FormDataContentType())
	r.Body, r.ContentLength = io.NopCloser(&b), int64(b.Len())
	return r
}

// given returns the cookies of an answer without the ID for the log, which every new client gets.
func given(w *httptest.ResponseRecorder) []*http.Cookie {
	return slices.DeleteFunc(w.Result().Cookies(), func(c *http.Cookie) bool { return c.Name == traceCookie })
}

func cookieOf(t *testing.T, w *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, c := range given(w) {
		if c.Name == name && c.MaxAge > 0 {
			return c
		}
	}
	t.Fatal("no cookie", name)
	return nil
}

// saved expects that a request opened the vehicle and its new report.
func saved(t *testing.T, h http.Handler, req *http.Request) (string, *http.Cookie) {
	t.Helper()
	w := check(t, h, req, http.StatusSeeOther)
	path := w.Header().Get("Location")
	if !strings.HasPrefix(path, "/reports/") {
		t.Fatal("no report", path)
	}
	return path, cookieOf(t, w, cookieName)
}

// parked drops a file that needs an answer and returns the cookie of the browser and the ID in the form.
func parked(t *testing.T, h http.Handler, src string) (*http.Cookie, string) {
	t.Helper()
	w := check(t, h, dropped(t, src), http.StatusSeeOther)
	if to := w.Header().Get("Location"); to != dropPath {
		t.Fatal("the drop did not ask", to)
	}
	c := cookieOf(t, w, dropCookie)
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Error("cookie attributes", c)
	}
	id := importID.FindStringSubmatch(page(t, h, c, dropPath))
	if id == nil {
		t.Fatal("form has no ID")
	}
	return c, id[1]
}

func claim(c *http.Cookie, id string, more url.Values) *http.Request {
	form := url.Values{"id": {id}, fieldAction: {"open"}}
	maps.Copy(form, more)
	return post(claimPath, form, c)
}

func secret(pw string) url.Values { return url.Values{fieldPassword: {pw}} }

func TestDropReopensAfterRestart(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	h := New(db, false)
	src := native(t).BRC()
	path, c := saved(t, h, dropped(t, src))
	contains(t, page(t, h, c, path), "72.00", "Vehicle history", "2026-02-03 10:00:00")
	check(t, h, post("/close", nil, c), http.StatusSeeOther)
	check(t, h, visit(path, c), http.StatusNotFound)
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if db, err = openStore(t, dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	h = New(db, false)
	c = login(t, h, testVIN)
	contains(t, page(t, h, c, "/"), path)
	for _, p := range []string{path, path + "/pdf", path + "/latest", path + "/latest/pdf"} {
		check(t, h, visit(p, c), http.StatusOK)
	}
	if _, raw := entry(t, db, path); len(raw) != 1 || raw[0] != src {
		t.Fatal("the original bytes changed")
	}
}

func TestDropJoinsExistingHistory(t *testing.T) {
	h, db := app(t)
	old := imported(t, h, login(t, h, testVIN), fixture(t, "snapshot.txt"))
	before, _ := entry(t, db, old)
	path, c := saved(t, h, dropped(t, nativeFor(t, " "+strings.ToLower(testVIN)+" ").BRC()))
	if after, _ := entry(t, db, old); after.Created != before.Created || after.Kind != before.Kind || path == old {
		t.Fatal("the earlier report changed")
	}
	contains(t, page(t, h, c, "/"), old, path)
	check(t, h, visit(path, login(t, h, siblingVIN)), http.StatusNotFound)
	if len(reports(t, db, siblingVIN)) != 0 {
		t.Fatal("a VIN with the same last characters got the report")
	}
}

func TestRepeatedDropSavesOnce(t *testing.T) {
	h, db := roomy(t)
	src := native(t).BRC()
	path, c := saved(t, h, dropped(t, src))
	var wait sync.WaitGroup
	for _, req := range []*http.Request{dropped(t, src), dropped(t, src), dropped(t, src, c), dropped(t, src, c)} {
		wait.Go(func() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if to := reportPath(w.Header().Get("Location")); to != path {
				t.Errorf("a repeated drop opens %q", to)
			}
		})
	}
	wait.Wait()
	if again := reportPath(imported(t, h, c, src)); again != path || len(reports(t, db, testVIN)) != 1 {
		t.Fatal("a repeated upload was saved twice")
	}
	if other := check(t, h, uploadNamed(t, c, "Trip", src), 303).Header().Get("Location"); other == path {
		t.Fatal("an upload with another name is a new report")
	}
}

func TestDropOnProtectedVehicle(t *testing.T) {
	var log bytes.Buffer
	h, db := app(t)
	h = AccessLog(slog.New(slog.NewJSONHandler(&log, nil)), h)
	owner := login(t, h, testVIN)
	old := imported(t, h, owner, fixture(t, "snapshot.txt"))
	check(t, h, prefer(owner, "remember", defaultProfile), http.StatusSeeOther)
	owner = enroll(t, h, testVIN, setupCode(t, db, testVIN), password, http.StatusSeeOther)
	log.Reset()
	src := native(t).BRC()
	c, id := parked(t, h, src)
	body := page(t, h, c, dropPath)
	contains(t, body, "···· 0001", `type="password"`, "Nothing is saved yet")
	noCanary(t, "password page", body)
	for _, private := range []string{old, defaultProfile, "Saved reports", "Remembered", assumedPack} {
		if strings.Contains(body, private) {
			t.Errorf("discloses %q before the password", private)
		}
	}
	check(t, h, claim(c, id, secret(wrong)), http.StatusUnauthorized)
	check(t, h, claim(c, id, nil), http.StatusUnauthorized)
	if len(reports(t, db, testVIN)) != 1 || strings.Contains(log.String(), testVIN) {
		t.Fatal("an unauthorized drop left a report or a VIN in the log")
	}
	path, session := saved(t, h, claim(c, id, secret(password)))
	contains(t, page(t, h, session, "/"), old, path)
	check(t, h, claim(c, id, secret(password)), http.StatusGone)
	again := check(t, h, dropped(t, src, owner), http.StatusSeeOther)
	if reportPath(again.Header().Get("Location")) != path || len(given(again)) != 0 {
		t.Fatal("a valid session needs no password and stays the same")
	}
	if len(reports(t, db, testVIN)) != 2 {
		t.Fatal("one file gives one report")
	}
}

func TestDropUsesPasswordLimit(t *testing.T) {
	h, db := app(t)
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, http.StatusSeeOther)
	c, id := parked(t, h, native(t).BRC())
	for i := range maxFailures {
		if i%2 == 0 {
			openWith(t, h, testVIN, wrong, http.StatusUnauthorized)
			continue
		}
		check(t, h, claim(c, id, secret(wrong)), http.StatusUnauthorized)
	}
	check(t, h, claim(c, id, secret(password)), http.StatusTooManyRequests)
	if len(reports(t, db, testVIN)) != 0 {
		t.Fatal("saved without the password")
	}
}

func TestDropForAnotherOpenVehicle(t *testing.T) {
	h, db := app(t)
	c := login(t, h, siblingVIN)
	src := native(t).BRC()
	for _, req := range []*http.Request{dropped(t, src, c), upload(t, c, src), uploadAs(t, c, "unknown", src)} {
		w := check(t, h, req, http.StatusConflict)
		contains(t, w.Body.String(), "belongs to another vehicle", "Nothing was saved")
		noCanary(t, "conflict", w.Body.String())
		if len(given(w)) != 0 {
			t.Error("the session changed")
		}
	}
	if len(reports(t, db, siblingVIN))+len(reports(t, db, testVIN)) != 0 {
		t.Fatal("saved a recording of another vehicle")
	}
	contains(t, page(t, h, c, "/"), "Vehicle history")
}

func TestDropWithoutVIN(t *testing.T) {
	h, db := app(t)
	for _, vin := range []string{"", "0", "TESTI0000000O0001"} {
		c, id := parked(t, h, nativeFor(t, vin).BRC())
		contains(t, page(t, h, c, dropPath), "no valid VIN", `name="vin"`, `name="confirm"`)
		check(t, h, claim(c, id, url.Values{fieldVIN: {siblingVIN}}), http.StatusBadRequest)
		check(t, h, claim(c, id, url.Values{fieldVIN: {"bad"}, fieldConfirm: {confirmed}}), http.StatusBadRequest)
		manual := url.Values{fieldVIN: {siblingVIN}, fieldConfirm: {confirmed}}
		foreign := claim(c, id, manual)
		foreign.AddCookie(login(t, h, testVIN))
		check(t, h, foreign, http.StatusConflict)
		if len(reports(t, db, siblingVIN))+len(reports(t, db, testVIN)) != 0 {
			t.Fatal("saved without a confirmed vehicle")
		}
		path, _ := saved(t, h, claim(c, id, manual))
		v, _ := store.VehicleFor(siblingVIN)
		if _, err := db.Remove(t.Context(), v, strings.TrimPrefix(path, "/reports/"), store.ScopeReport, true); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOpenVehicleConfirmsFileWithoutVIN(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	for _, req := range []*http.Request{upload(t, c, nativeFor(t, "").BRC()),
		uploadAs(t, c, defaultProfile, nativeFor(t, "").BRC()), dropped(t, nativeFor(t, "").BRC(), c)} {
		if to := check(t, h, req, http.StatusSeeOther).Header().Get("Location"); to != reviewPath {
			t.Fatal("no confirmation requested", to)
		}
		contains(t, page(t, h, c, reviewPath), "no valid VIN")
	}
	if len(reports(t, db, testVIN)) != 0 {
		t.Fatal("saved without a confirmation")
	}
	id := importID.FindStringSubmatch(page(t, h, c, reviewPath))[1]
	check(t, h, answer(c, id, saveAction, defaultProfile), http.StatusSeeOther)
}

func TestDropAsksForProfileAfterOpening(t *testing.T) {
	h, db := app(t)
	rec := native(t)
	rec.Model = "Other car"
	w := check(t, h, dropped(t, rec.BRC()), http.StatusSeeOther)
	c := cookieOf(t, w, cookieName)
	if to := w.Header().Get("Location"); to != reviewPath || len(reports(t, db, testVIN)) != 0 {
		t.Fatal("a profile conflict needs a decision", to)
	}
	id := importID.FindStringSubmatch(page(t, h, c, reviewPath))[1]
	check(t, h, answer(c, id, saveAction, defaultProfile), http.StatusSeeOther)
	if len(reports(t, db, testVIN)) != 1 {
		t.Fatal("the decision was not saved")
	}
}

func TestFailedDropLeavesNothing(t *testing.T) {
	h, db := app(t)
	src := native(t).BRC()
	const manual = "Enter the VIN"
	for name, c := range map[string]struct {
		src, want string
		status    int
	}{
		"damaged": {src[:200] + src[210:], "as CSV", http.StatusUnprocessableEntity},
		"csv":     {fixture(t, "drive.csv"), manual, http.StatusUnprocessableEntity},
		"text":    {"VIN: " + testVIN, manual, http.StatusUnprocessableEntity},
		"empty":   {"", manual, http.StatusUnprocessableEntity},
		"large":   {src + strings.Repeat("\x00", limit), "16 MiB", http.StatusRequestEntityTooLarge},
	} {
		w := check(t, h, dropped(t, c.src), c.status)
		contains(t, w.Body.String(), c.want)
		noCanary(t, name, w.Body.String())
		if len(given(w)) != 0 {
			t.Error(name, "opened a vehicle")
		}
	}
	foreign := dropped(t, src)
	foreign.Header.Set("Origin", "https://elsewhere.test")
	check(t, h, foreign, http.StatusForbidden)
	check(t, h, httptest.NewRequest("POST", dropPath, nil), http.StatusBadRequest)
	check(t, h, httptest.NewRequest("GET", dropPath, nil), http.StatusGone)
	if len(reports(t, db, testVIN)) != 0 {
		t.Fatal("a failed drop left a report")
	}
}

func TestLandingPageOffersDrop(t *testing.T) {
	h, _ := app(t)
	body := check(t, h, httptest.NewRequest("GET", "/", nil), http.StatusOK).Body.String()
	contains(t, body, `action="/drop" method="post" enctype="multipart/form-data"`, `<label for="recording">`,
		`aria-describedby="drop-hint"`, "keeps the original file", ".zip", "history", "location", "fault codes",
		`src="/static/drop.js"`, `role="status"`, `name="vin"`, "uploads immediately", "CSV", "TXT", "New report",
		"access log", "until the operator removes it", "one vehicle")
	if strings.Contains(body, "onclick") || strings.Contains(body, "style=") {
		t.Error("the policy forbids inline code")
	}
	script := check(t, h, httptest.NewRequest("GET", "/static/drop.js", nil), http.StatusOK)
	if script.Header().Get("Content-Type") != javascript {
		t.Error(script.Header())
	}
}

func TestParkedDropIsCleared(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, battery.Shipped)
	h := a.routes()
	owner := enroll(t, h, testVIN, setupCode(t, db, testVIN), password, http.StatusSeeOther)
	src := native(t).BRC()
	for name, end := range map[string]func(c *http.Cookie, id string){
		"cancel": func(c *http.Cookie, id string) {
			check(t, h, claim(c, id, url.Values{fieldAction: {cancelAction}}), http.StatusSeeOther)
		},
		"other vehicle opened": func(c *http.Cookie, _ string) {
			check(t, h, post("/open", url.Values{fieldVIN: {siblingVIN}}, c), http.StatusSeeOther)
		},
		"new drop": func(c *http.Cookie, _ string) {
			check(t, h, dropped(t, nativeFor(t, siblingVIN).BRC(), c), http.StatusSeeOther)
		},
		"password change": func(*http.Cookie, string) {
			owner = given(check(t, h, post("/password", url.Values{fieldCurrent: {password}, fieldNew: {password},
				fieldRepeat: {password}}, owner), http.StatusSeeOther))[0]
		},
		"setup code": func(*http.Cookie, string) {
			owner = enroll(t, h, testVIN, setupCode(t, db, testVIN), password, http.StatusSeeOther)
		},
	} {
		c, id := parked(t, h, src)
		end(c, id)
		if n := len(a.waiting.items); n != 0 {
			t.Fatal(name, n)
		}
		check(t, h, claim(c, id, secret(password)), http.StatusGone)
	}
	if len(reports(t, db, testVIN)) != 0 {
		t.Fatal("a cleared drop was saved")
	}
}

func TestParkedDropBelongsToOneBrowser(t *testing.T) {
	h, db := app(t)
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, http.StatusSeeOther)
	c, id := parked(t, h, native(t).BRC())
	stranger, _ := parked(t, h, native(t).BRC())
	check(t, h, claim(stranger, id, secret(password)), http.StatusGone)
	check(t, h, claim(nil, id, secret(password)), http.StatusGone)
	foreign := claim(c, id, secret(password))
	foreign.Header.Set("Origin", "https://elsewhere.test")
	check(t, h, foreign, http.StatusForbidden)
	saved(t, h, claim(c, id, secret(password)))
}
