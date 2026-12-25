package server

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

const carReport = "Report of the account"

func TestAccessForKnowsThreeSettings(t *testing.T) {
	for name, want := range map[string]bool{"vin": true, "both": true, "accounts": true, "": false, "VIN": false,
		"account": false, "vin,accounts": false} {
		if got, ok := AccessFor(name); ok != want || string(got) != name {
			t.Errorf("%q: %q %v", name, got, ok)
		}
	}
}

// street has a VIN history with a password, and an account with the same VIN. Both have a report.
type street struct {
	db      *store.Store
	vin     *http.Cookie // of a vehicle session
	history string       // the report of the VIN
	owner   driver
	car     store.Vehicle
	report  string // the report of the account
}

func newStreet(t *testing.T) street {
	t.Helper()
	_, db, _ := openApp(t)
	h := NewFor(ByBoth, db, false)
	s := street{db: db, vin: enroll(t, h, testVIN, setupCode(t, db, testVIN), password, http.StatusSeeOther),
		owner: newcomer(t, db, loginA)}
	s.history = check(t, h, uploadNamed(t, s.vin, canaryName, fixture(t, startFile)), 303).Header().Get("Location")
	s.car = s.owner.add(t, db, testVIN)
	req := uploadNamed(t, s.owner.cookie, carReport, fixture(t, startFile))
	req.URL.Path = home(s.car) + "/reports"
	s.report = check(t, h, req, http.StatusSeeOther).Header().Get("Location")
	return s
}

// answers returns the pages of the paths for a cookie, one after the other.
func answers(h http.Handler, c *http.Cookie, paths ...string) string {
	var out strings.Builder
	for _, path := range paths {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, visit(path, c))
		out.WriteString(w.Body.String())
	}
	return out.String()
}

func reportPages(report string) []string {
	return []string{report, report + "/pdf", report + "/latest", report + "/latest/pdf"}
}

func TestProtectedHistoryInEachAccessMode(t *testing.T) {
	s := newStreet(t)
	paths := slices.Concat([]string{"/", trendPath, home(s.car), home(s.car) + trendPath}, reportPages(s.history),
		reportPages(s.report))
	for _, access := range []Access{ByVIN, ByBoth, ByAccount} {
		t.Run(string(access), func(t *testing.T) {
			h := NewFor(access, s.db, false)
			opens, refused := access != ByAccount, http.StatusUnauthorized
			if !opens {
				refused = http.StatusNotFound
				check(t, h, openReq(testVIN, password), refused)
			} else {
				contains(t, page(t, h, openWith(t, h, testVIN, password, http.StatusSeeOther), "/"), canaryName)
			}
			for _, pw := range []string{"", wrong} {
				check(t, h, openReq(testVIN, pw), refused)
			}
			if got := answers(h, s.vin, paths...); strings.Contains(got, canaryName) != opens ||
				strings.Contains(got, "%PDF") != opens || strings.Contains(got, carReport) {
				t.Error("the vehicle session gets the wrong reports")
			}
			if got := answers(h, s.owner.cookie, paths...); strings.Contains(got, carReport) != (access != ByVIN) ||
				strings.Contains(got, canaryName) {
				t.Error("the account session gets the wrong reports")
			}
			if got := answers(h, &http.Cookie{Name: "x", Value: "x"}, paths...); strings.Contains(got, canaryName) ||
				strings.Contains(got, carReport) || strings.Contains(got, "%PDF") {
				t.Error("a visitor gets a report")
			}
		})
	}
}

// The default is the access of every earlier release.
func TestAccessByVINIgnoresAccounts(t *testing.T) {
	s := newStreet(t)
	h := NewFor(ByVIN, s.db, false)
	for _, req := range []*http.Request{visit(signInAddress, s.owner.cookie), signInReq(loginA, password),
		post("/sign-out", nil, s.owner.cookie), visit(home(s.car), s.owner.cookie)} {
		check(t, h, req, http.StatusNotFound)
	}
	body := page(t, h, s.owner.cookie, "/")
	contains(t, body, "Open a vehicle")
	lacks(t, body, signInAddress, loginA)
}

// vinOnly and everywhere are the routes that need no account. Every other route is one of the accounts.
const vinOnly = `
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

// publicOnly are the routes for a visitor of a server where only accounts have a history.
const publicOnly = `
POST /upload
GET /upload
POST /upload/answer
GET /r/{link}
GET /r/{link}/pdf
GET /r/{link}/latest
GET /r/{link}/latest/pdf
`

const everywhere = `
GET /{$}
GET /healthz
GET /readyz
GET /static/app.css
GET /static/theme.js
GET /static/drop.js
GET /static/password.js
GET /static/paste.js
POST /drop
GET /import
POST /import
GET /reports/{id}
GET /reports/{id}/pdf
GET /reports/{id}/latest
GET /reports/{id}/latest/pdf
POST /reports/{id}/intervals
POST /reports/{id}/name
POST /reports/{id}/dashboard
POST /reports/{id}/captured
GET /tests/{id}
GET /tests/{id}/edit
GET /tests/{id}/delete
POST /tests/{id}
POST /tests/{id}/delete
`

// A new route is one of the accounts, unless somebody adds it to a list above.
func TestRoutesOfEachAccessMode(t *testing.T) {
	found := routes(t)
	for route := range strings.Lines(vinOnly[1:] + publicOnly[1:] + everywhere[1:]) {
		route = strings.TrimSpace(route)
		if _, ok := found[route]; !ok {
			t.Error(route, "does not exist")
		}
	}
	address := strings.NewReplacer("{$}", "", "{id}", "x", "{vehicle}", "x", "{link}", "x")
	for access, mux := range map[Access]*http.ServeMux{
		ByVIN: appFor(ByVIN, nil, false).pages(), ByBoth: appFor(ByBoth, nil, false).pages(),
		ByAccount: appFor(ByAccount, nil, false).pages()} {
		for route := range found {
			method, path, _ := strings.Cut(address.Replace(route), " ")
			_, got := mux.Handler(httptest.NewRequest(method, path, nil))
			want := strings.Contains(everywhere, "\n"+route+"\n") || access != ByVIN
			if strings.Contains(vinOnly, "\n"+route+"\n") {
				want = access != ByAccount
			}
			if strings.Contains(publicOnly, "\n"+route+"\n") {
				want = access == ByAccount
			}
			if (got == route) != want {
				t.Errorf("%s with %s: %q", route, access, got)
			}
		}
	}
}

func TestAccessByAccountIgnoresVehicleSessions(t *testing.T) {
	t.Parallel()
	for name, prepare := range webWrites {
		t.Run(name, func(t *testing.T) {
			old, db, dir := openApp(t)
			req := prepare(t, old, db)
			before := contents(t, dir)
			w := httptest.NewRecorder()
			switch serveTo(NewFor(ByAccount, db, false), w, req) {
			case http.StatusUnauthorized, http.StatusNotFound, http.StatusMethodNotAllowed:
			default:
				t.Error(w.Code, w.Body)
			}
			if !reflect.DeepEqual(contents(t, dir), before) {
				t.Error("changed something")
			}
		})
	}
}

func TestStartPageForAccountsIsTheSignIn(t *testing.T) {
	s := newStreet(t)
	h := NewFor(ByAccount, s.db, false)
	for _, c := range []*http.Cookie{{Name: "x", Value: "x"}, s.vin} {
		body := page(t, h, c, "/")
		contains(t, body, `action="/sign-in"`, `name="remember"`)
		lacks(t, body, `action="/open"`, `action="/enroll"`, `action="/drop"`)
	}
	contains(t, page(t, h, s.owner.cookie, "/"), "signed in as "+loginA)
	if _, err := s.db.Lookup(t.Context(), s.vin.Value, time.Now()); err != nil {
		t.Error("the setting must not end the vehicle session, so that the way back stays", err)
	}
	contains(t, check(t, h, rename(s.vin, s.history, tripName), http.StatusUnauthorized).Body.String(), "Sign in again")
}

func TestDropOfAVisitorOpensNoHistoryForAccounts(t *testing.T) {
	_, db, dir := openApp(t)
	before := contents(t, dir)
	for _, src := range []string{native(t).BRC(), zipped(threeTrips(t)...), nativeFor(t, "").BRC()} {
		req := dropped(t, src)
		sent := req.Body
		w := check(t, NewFor(ByAccount, db, false), req, http.StatusUnauthorized)
		if n, _ := sent.Read(make([]byte, 1)); n != 0 {
			t.Error("the server must read the whole file, or a browser shows an error of the connection")
		}
		contains(t, w.Body.String(), "Nothing was saved", `action="/sign-in"`)
		if len(given(w)) != 0 {
			t.Error("a visitor got a cookie", given(w))
		}
	}
	if !reflect.DeepEqual(contents(t, dir), before) {
		t.Error("changed something")
	}
}
