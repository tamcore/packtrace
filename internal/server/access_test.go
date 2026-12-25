package server

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func reportPages(report string) []string {
	return []string{report, report + "/pdf", report + "/latest", report + "/latest/pdf"}
}

// The addresses for the access by VIN of earlier versions.
const formerRoutes = `
POST /open
POST /close
POST /enroll
POST /password
POST /profile
POST /reports
GET /drop
POST /drop/open
GET /trend
GET /tests/new
POST /tests
`

func TestFormerRoutesDoNotExist(t *testing.T) {
	g, dir, req := parkedCar(t, webWrites["POST /reports/{id}/name"])
	before, found := contents(t, dir), routes(t)
	for route := range strings.Lines(formerRoutes[1:]) {
		route = strings.TrimSpace(route)
		if _, ok := found[route]; ok {
			t.Error(route, "exists")
		}
		method, path, _ := strings.Cut(route, " ")
		for _, session := range req.Cookies() {
			r := post(path, named17(testVIN), session)
			r.Method = method
			w := httptest.NewRecorder()
			if status := serveTo(g.Handler, w, r); status != http.StatusNotFound && status != http.StatusMethodNotAllowed {
				t.Error(route, status)
			}
		}
	}
	if !reflect.DeepEqual(contents(t, dir), before) {
		t.Error("a former route changed something")
	}
}

// Earlier versions saved reports under a VIN. Neither the VIN nor the ID gives them to anybody but an admin.
func TestFormerHistoryOfAVINIsOnlyForAdmins(t *testing.T) {
	h, db, dir := openApp(t)
	old := oldReport(t, db, canaryName)
	user, admin := newcomer(t, db, loginA), chief(t, db)
	v := user.add(t, db, testVIN)
	check(t, h, dropped(t, native(t).BRC(), user.cookie), http.StatusSeeOther)
	check(t, h, public(t, native(t).BRC()), http.StatusSeeOther)
	before := contents(t, dir)
	for _, c := range []*http.Cookie{{Name: "x", Value: "x"}, user.cookie, admin.cookie} {
		for _, path := range reportPages(old) {
			check(t, h, visit(path, c), http.StatusNotFound)
		}
		check(t, h, visit(linkPath+reportID(old), c), http.StatusNotFound)
		lacks(t, page(t, h, c, "/"), canaryName)
	}
	for _, path := range []string{home(v), home(v) + trendPath} {
		lacks(t, page(t, h, user.cookie, path), canaryName)
	}
	check(t, h, visit("/admin"+old, user.cookie), http.StatusNotFound)
	for _, r := range []*http.Request{rename(user.cookie, old, tripName), remove(user.cookie, old)} {
		check(t, h, r, http.StatusNotFound)
	}
	if !reflect.DeepEqual(contents(t, dir), before) {
		t.Error("something changed")
	}
	for _, path := range slices.Concat(reportPages("/admin"+old), []string{adminReports + "?owner=none"}) {
		body := page(t, h, admin.cookie, path)
		if strings.HasSuffix(path, "/pdf") {
			body = printed(t, body)
		}
		contains(t, body, canaryName)
	}
}

func TestStartPageOfAnAccount(t *testing.T) {
	s := accountSite(t)
	contains(t, page(t, s.h, &http.Cookie{Name: cookieName, Value: "x"}, "/"), `action="/sign-in"`,
		`name="remember"`, `action="/upload"`)
	contains(t, page(t, s.h, signIn(t, s.h, ownLogin), "/"), "signed in as "+ownLogin)
}

func TestDropOfAVisitorSavesNothing(t *testing.T) {
	h, db, dir := openApp(t)
	before := contents(t, dir)
	for _, src := range []string{native(t).BRC(), zipped(threeTrips(t)...), nativeFor(t, "").BRC()} {
		req := dropped(t, src)
		sent := req.Body
		w := check(t, h, req, http.StatusUnauthorized)
		if n, _ := sent.Read(make([]byte, 1)); n != 0 {
			t.Error("the server must read the whole file, or a browser shows an error of the connection")
		}
		contains(t, w.Body.String(), "Nothing was saved", `action="/sign-in"`)
		if len(given(w)) != 0 {
			t.Error("a visitor got a cookie", given(w))
		}
	}
	if filed(t, db) != 0 || !reflect.DeepEqual(contents(t, dir), before) {
		t.Error("changed something")
	}
}
