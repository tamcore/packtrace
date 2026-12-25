package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

func public(t *testing.T, src string) *http.Request {
	t.Helper()
	r := dropped(t, src)
	r.URL.Path = publicPath
	return r
}

// published uploads a file of a visitor and returns the address of its report.
func published(t *testing.T, h http.Handler, src string) string {
	t.Helper()
	w := check(t, h, public(t, src), http.StatusSeeOther)
	to := w.Header().Get("Location")
	if !strings.HasPrefix(to, linkPath) || len(given(w)) != 0 {
		t.Fatal("no link, or a cookie that nobody needs", to, given(w))
	}
	return to
}

func anyone(path string) *http.Request { return httptest.NewRequest(http.MethodGet, path, nil) }

func TestVisitorGetsALinkForEachFormat(t *testing.T) {
	_, db := app(t)
	h := New(db, false)
	for name, src := range map[string]string{"brc": native(t).BRC(), "snapshot": fixture(t, startFile),
		"csv": fixture(t, "constant.csv"), "zip": zipped(native(t).BRC())} {
		to := published(t, h, src)
		for _, path := range reportPages(to) {
			w := check(t, h, anyone(path), http.StatusOK)
			if w.Header().Get("X-Robots-Tag") != "noindex" {
				t.Error(name, path, "search engines can list it")
			}
			body := w.Body.String()
			if strings.HasSuffix(path, "/pdf") {
				body = printed(t, body)
			} else {
				contains(t, body, "Save the address of this page", path+"/pdf")
				lacks(t, body, `method="post"`, "/reports/", trendPath, "Close vehicle")
			}
			noCanary(t, name+path, body)
			lacks(t, body, "ending "+testVIN[13:], "···· "+testVIN[13:])
		}
	}
}

func TestLinkIsTheOnlyWayToAPublicReport(t *testing.T) {
	_, db := app(t)
	h := New(db, false)
	src := native(t).BRC()
	to, again := published(t, h, src), published(t, h, src)
	if to == again {
		t.Error("two visitors with one file must not share a report")
	}
	link := strings.TrimPrefix(to, linkPath)
	id, err := db.Linked(t.Context(), link)
	if err != nil {
		t.Fatal(err)
	}
	owner := newcomer(t, db, loginA)
	owner.add(t, db, testVIN)
	for _, path := range []string{linkPath + id, linkPath + link[1:], linkPath + store.LinkFor(link).Key} {
		check(t, h, anyone(path), http.StatusNotFound)
	}
	for _, path := range reportPages("/reports/" + id) {
		check(t, h, anyone(path), http.StatusNotFound)
		check(t, h, visit(path, owner.cookie), http.StatusNotFound)
	}
	lacks(t, page(t, h, owner.cookie, "/"), id, link)
	for _, action := range []string{"/name", "/intervals", "/dashboard", "/captured", "/delete"} {
		check(t, h, post(to+action, nil, owner.cookie), http.StatusNotFound)
	}
}

func TestLinkIsNotInTheLog(t *testing.T) {
	_, db, dir := openApp(t)
	var log bytes.Buffer
	h := AccessLog(slog.New(slog.NewJSONHandler(&log, nil)), New(db, false))
	to := published(t, h, native(t).BRC())
	link := strings.TrimPrefix(to, linkPath)
	for _, path := range append(reportPages(to), "/"+to, to+"/unknown") {
		r := anyone("/")
		r.URL.Path = path
		r.Header.Set("Referer", "https://example.test"+to)
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	hide(t, dir, "reports")
	check(t, h, anyone(to), http.StatusInternalServerError)
	contains(t, log.String(), `"path":"/r/…/latest/pdf"`, `"msg":"server error"`)
	lacks(t, log.String(), link, testVIN)
}

func TestAdminDeletesAPublicReport(t *testing.T) {
	_, db := app(t)
	h := New(db, false)
	to := published(t, h, native(t).BRC())
	id, err := db.Linked(t.Context(), strings.TrimPrefix(to, linkPath))
	if err != nil {
		t.Fatal(err)
	}
	admin := chief(t, db)
	path := "/admin/reports/" + id
	contains(t, page(t, h, admin.cookie, "/admin/reports?owner=none"), id, "Public link ")
	contains(t, page(t, h, admin.cookie, path), "Delete this report")
	body := page(t, h, admin.cookie, path+"/assign")
	contains(t, body, "Delete a public report", `value="delete"`)
	lacks(t, body, `value="assign"`, `name="vin"`)
	f, err := db.ReportOf(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{fieldReport: {id}, "place": {placeKey(f.Vehicle)}, fieldConfirm: {confirmed}, fieldVIN: {testVIN},
		fieldAccount: {newcomer(t, db, loginA).ID}}
	form.Set(fieldAction, "assign")
	check(t, h, confirmForm(admin.cookie, path+"/assign", form), http.StatusBadRequest)
	check(t, h, anyone(to), http.StatusOK)
	form.Set(fieldAction, "delete")
	check(t, h, confirmForm(admin.cookie, path+"/assign", form), http.StatusSeeOther)
	check(t, h, anyone(to), http.StatusNotFound)
}

func TestRefusedPublicUploadSavesNothing(t *testing.T) {
	_, db, dir := openApp(t)
	h := New(db, false)
	before := contents(t, dir)
	for text, src := range map[string]string{"exactly one recording": zipped(threeTrips(t)...),
		"battery": "x", "": zipped()} {
		w := check(t, h, public(t, src), http.StatusUnprocessableEntity)
		contains(t, w.Body.String(), text, `role="alert"`, `action="/upload"`, `action="/sign-in"`)
	}
	if !reflect.DeepEqual(contents(t, dir), before) {
		t.Error("changed something")
	}
}

// askedPublic uploads a file that needs an answer. It returns the cookie of the browser and the ID in the form.
func askedPublic(t *testing.T, h http.Handler, src string) (*http.Cookie, string) {
	t.Helper()
	w := check(t, h, public(t, src), http.StatusSeeOther)
	if to := w.Header().Get("Location"); to != publicPath {
		t.Fatal("no question", to)
	}
	c := cookieOf(t, w, dropCookie)
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Error("cookie attributes", c)
	}
	body := page(t, h, c, publicPath)
	contains(t, body, "Unknown vehicle", `action="/upload/answer"`)
	lacks(t, body, "vehicle that is open", "sign out", "close the vehicle")
	return c, importID.FindStringSubmatch(body)[1]
}

func publicAnswer(c *http.Cookie, id, action, profile string) *http.Request {
	return confirmForm(c, publicPath+"/answer", url.Values{"id": {id}, fieldAction: {action}, fieldProfile: {profile}})
}

// filed counts the reports without an account.
func filed(t *testing.T, db *store.Store) int {
	t.Helper()
	_, total, err := db.AllEntries(t.Context(), true, 1)
	if err != nil {
		t.Fatal(err)
	}
	return total
}

func TestVisitorAnswersTheProfileQuestion(t *testing.T) {
	_, db := app(t)
	h := newApp(db, false, twoPacks()).routes()
	src := strings.Replace(fixture(t, startFile), "Selected connection profile:Skoda Enyaq", "", 1)
	reply := func(c *http.Cookie, id, action, profile string, status int) string {
		return check(t, h, publicAnswer(c, id, action, profile), status).Header().Get("Location")
	}
	c, id := askedPublic(t, h, src)
	check(t, h, anyone(publicPath), http.StatusGone)
	reply(c, "stale", saveAction, otherProfile, http.StatusGone)
	reply(c, id, saveAction, "", http.StatusUnprocessableEntity)
	reply(c, id, saveAction, "synthetic-z@1", http.StatusUnprocessableEntity)
	to := reply(c, id, saveAction, otherProfile, http.StatusSeeOther)
	contains(t, page(t, h, c, to), "Synthetic B")
	reply(c, id, saveAction, otherProfile, http.StatusGone)
	c, id = askedPublic(t, h, src)
	if to = reply(c, id, cancelAction, "", http.StatusSeeOther); to != "/" {
		t.Error("cancel leads to", to)
	}
	check(t, h, visit(publicPath, c), http.StatusGone)
	if filed(t, db) != 1 {
		t.Error("one answer must give one report")
	}
}

func TestPublicQuestionBelongsToOneBrowser(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, battery.Shipped)
	h, src := garageOf(t, db, a.routes()), otherModel(t)
	c, id := askedPublic(t, h, src)
	stranger, _ := askedPublic(t, h, src)
	check(t, h, publicAnswer(stranger, id, saveAction, defaultProfile), http.StatusGone)
	check(t, h, publicAnswer(&http.Cookie{Name: "x"}, id, saveAction, defaultProfile), http.StatusGone)
	foreign := publicAnswer(c, id, saveAction, defaultProfile)
	foreign.Header.Set("Origin", "https://elsewhere.test")
	check(t, h, foreign, http.StatusForbidden)
	for name, end := range map[string]*http.Request{"new upload": public(t, src),
		signedOut: post("/sign-out", nil, nil)} {
		end.AddCookie(stranger)
		check(t, h, end, http.StatusSeeOther)
		if _, ok := a.waiting.get(dropKey(stranger.Value)); ok {
			t.Error(name, "leaves the earlier upload")
		}
	}
	check(t, h, publicAnswer(c, id, saveAction, defaultProfile), http.StatusSeeOther)
	if filed(t, db) != 1 {
		t.Error("only one answer was given")
	}
}

func TestVisitorsLeaveASlotForAccounts(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, battery.Shipped)
	h := a.routes()
	to := published(t, h, native(t).BRC())
	if !a.uploads.join(visitor) {
		t.Fatal("no slot")
	}
	refusedUpload(t, h, public(t, native(t).BRC()), "other uploads")
	pages := reportPages(to) // two of the saved report, then two of the new analysis
	for _, path := range pages[:2] {
		check(t, h, anyone(path), http.StatusOK)
	}
	for _, path := range pages[2:] {
		refusedUpload(t, h, anyone(path), "saved report still opens")
	}
	owner := newcomer(t, db, loginA)
	check(t, h, dropped(t, native(t).BRC(), owner.cookie), http.StatusSeeOther)
	a.uploads.leave(visitor)
	for _, path := range pages {
		check(t, h, anyone(path), http.StatusOK)
	}
	check(t, h, anyone(linkPath+"unknown/latest"), http.StatusNotFound)
	noUploads(t, a, "at the end")
}
