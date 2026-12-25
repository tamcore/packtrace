package server

import (
	"bytes"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

const (
	dropPath      = "/drop"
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

// saved expects that a drop of the owner of a vehicle leads to its new report.
func saved(t *testing.T, h http.Handler, src string) (string, *http.Cookie) {
	t.Helper()
	c := login(t, h, testVIN)
	path := check(t, h, dropped(t, src, c), http.StatusSeeOther).Header().Get("Location")
	if !strings.HasPrefix(path, "/reports/") {
		t.Fatal("no report", path)
	}
	return path, c
}

func TestDropReopensAfterRestart(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	h := newGarage(t, db)
	src := native(t).BRC()
	path, c := saved(t, h, src)
	contains(t, page(t, h, c, path), "72.00", firstCar, "2026-02-03 10:00:00")
	check(t, h, post("/sign-out", nil, c), http.StatusSeeOther)
	check(t, h, visit(path, c), http.StatusNotFound)
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if db, err = openStore(t, dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	h = newGarage(t, db)
	c = login(t, h, testVIN)
	contains(t, page(t, h, c, "/"), path)
	for _, p := range reportPages(path) {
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
	path, c := saved(t, h, nativeFor(t, " "+strings.ToLower(testVIN)+" ").BRC())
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
	path, c := saved(t, h, src)
	second := login(t, h, testVIN)
	var wait sync.WaitGroup
	for _, req := range []*http.Request{dropped(t, src, second), dropped(t, src, second), dropped(t, src, c),
		dropped(t, src, c)} {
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

func TestVehicleConfirmsFileWithoutVIN(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	for _, req := range []*http.Request{upload(t, c, nativeFor(t, "").BRC()),
		uploadAs(t, c, defaultProfile, nativeFor(t, "").BRC())} {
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

// otherModel is a recording whose vehicle contradicts the default profile.
func otherModel(t *testing.T) string {
	t.Helper()
	rec := native(t)
	rec.Model = "Other car"
	return rec.BRC()
}

func TestDropAsksForProfile(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	w := check(t, h, dropped(t, otherModel(t), c), http.StatusSeeOther)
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
	src, c := native(t).BRC(), login(t, h, testVIN)
	send := map[string]func(string) *http.Request{
		"drop":       func(src string) *http.Request { return dropped(t, src, c) },
		publicUpload: func(src string) *http.Request { return public(t, src) },
	}
	for name, bad := range map[string]struct {
		src, want string
		status    int
	}{
		"damaged": {src[:200] + src[210:], "as CSV", http.StatusUnprocessableEntity},
		"text":    {"VIN: " + testVIN, "", http.StatusUnprocessableEntity},
		"empty":   {"", "", http.StatusUnprocessableEntity},
		"large":   {src + strings.Repeat("\x00", limit), "16 MiB", http.StatusRequestEntityTooLarge},
	} {
		for how, req := range send {
			w := check(t, h, req(bad.src), bad.status)
			contains(t, w.Body.String(), bad.want, `role="alert"`)
			noCanary(t, name+how, w.Body.String())
			if len(given(w)) != 0 {
				t.Error(name, how, "changed the session")
			}
		}
	}
	for how, req := range send {
		foreign := req(src)
		foreign.Header.Set("Origin", "https://elsewhere.test")
		check(t, h, foreign, http.StatusForbidden)
		if how == publicUpload {
			check(t, h, httptest.NewRequest("POST", publicPath, nil), http.StatusBadRequest)
		}
	}
	nothingKept(t, h, db, c)
}

func TestStartPageOffersAPublicUpload(t *testing.T) {
	h, _ := app(t)
	body := check(t, h, httptest.NewRequest("GET", "/", nil), http.StatusOK).Body.String()
	contains(t, body, `action="/upload" method="post" enctype="multipart/form-data"`, `<label for="recording">`,
		`aria-describedby="drop-hint"`, "keeps the original file", ".zip", "location", "fault codes",
		`src="/static/drop.js"`, `role="status"`, "uploads immediately", ".csv", ".txt", "until the operator removes it",
		"Everyone with the link", `action="/sign-in"`)
	lacks(t, body, "onclick", "style=", `name="vin"`)
	script := check(t, h, httptest.NewRequest("GET", "/static/drop.js", nil), http.StatusOK)
	if script.Header().Get("Content-Type") != javascript {
		t.Error(script.Header())
	}
}
