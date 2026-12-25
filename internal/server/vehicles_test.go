package server

import (
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

const (
	familyCar = "Family car"
	loginA    = "anna"
)

type request = func(*testing.T, http.Handler, *store.Store) *http.Request

const carName = "POST /vehicles/{vehicle}/name"

// notForAccounts matches the cases that only a vehicle session has, or that show no vehicle of an account.
var notForAccounts = regexp.MustCompile("^[A-Z]+ /(password|drop)|#gone$")

func renameCar(name string) request {
	return func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		c := login(t, h, testVIN)
		g, _ := h.(*garage)
		return rename(c, home(g.cars[c.Value]), name)
	}
}

// accountWrites has the requests of webWrites that an account can send, and those that only an account has.
func accountWrites() map[string]request {
	out := maps.Clone(removalWrites)
	out[carName] = renameCar(familyCar)
	out["POST "+choosePath] = placed
	for name, prepare := range webWrites {
		if !notForAccounts.MatchString(name) {
			out[name] = prepare
		}
	}
	return out
}

func accountAnswers() map[string]vehicleAnswer {
	out := map[string]vehicleAnswer{carName: {"report name", func(_ *testing.T, h http.Handler,
		_ *store.Store, c *http.Cookie, _, _ string) *http.Request {
		g, _ := h.(*garage)
		return rename(c, home(g.cars[c.Value]), strings.Repeat("x", 81))
	}}, "GET /{$}#mine": {"Reports and battery tests", func(_ *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie,
		_, _ string) *http.Request {
		return visit("/?page=1", c)
	}}, "POST " + choosePath: {"Vehicle 1 · VIN ending 0001", func(t *testing.T, h http.Handler, _ *store.Store,
		c *http.Cookie, _, _ string) *http.Request {
		id, _ := unplaced(t, h, c, fixture(t, startFile))
		return choose(c, id, "", "")
	}}, "GET /import#vehicle": {"Vehicle 1 · VIN ending 0001", func(t *testing.T, h http.Handler, _ *store.Store,
		c *http.Cookie, _, _ string) *http.Request {
		unplaced(t, h, c, fixture(t, startFile))
		return visit(reviewPath, c)
	}}}
	maps.Copy(out, removalAnswers)
	for name, a := range vehicleAnswers {
		if !notForAccounts.MatchString(name) {
			a.shows = strings.Replace(a.shows, "VIN ···· 0001", "Vehicle 1 · VIN ending 0001", 1)
			out[name] = a
		}
	}
	return out
}

func openApp(t *testing.T) (http.Handler, *store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := openStore(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return accountApp(db), db, dir
}

// parkedCar returns a garage where another account has the same VIN, and a request that prepare made.
func parkedCar(t *testing.T, prepare request) (*garage, string, *http.Request) {
	t.Helper()
	_, db, dir := openApp(t)
	g := newGarage(t, db)
	b := newcomer(t, db, "neighbour")
	g.cars[b.cookie.Value] = b.add(t, db, testVIN)
	check(t, g, uploadNamed(t, b.cookie, neighbourName, fixture(t, startFile)), 303)
	entered(t, g, b.cookie, minimal())
	return g, dir, prepare(t, g, db)
}

// accessEnds are the ways to end the session of a request.
var accessEnds = map[string]func(*testing.T, *store.Store, *http.Request) func() error{
	"one session": func(t *testing.T, db *store.Store, r *http.Request) func() error {
		return func() error { return db.SignOut(t.Context(), session(r)) }
	},
	"signed out everywhere": func(t *testing.T, db *store.Store, r *http.Request) func() error {
		a := accountOf(t, db, r)
		return func() error { return db.SignOutEverywhere(t.Context(), session(r), a, time.Now()) }
	},
	"new role": func(t *testing.T, db *store.Store, r *http.Request) func() error {
		by, a := chief(t, db).acting(t, db), accountOf(t, db, r)
		return func() error { return db.SetRole(t.Context(), by, a.ID, store.RoleAdmin, time.Now()) }
	},
	"deleted account": func(t *testing.T, db *store.Store, r *http.Request) func() error {
		token, a := chief(t, db).cookie.Value, accountOf(t, db, r)
		return func() error { return db.DeleteAccount(t.Context(), token, a.ID, time.Now()) }
	},
}

func accountOf(t *testing.T, db *store.Store, r *http.Request) store.Account {
	t.Helper()
	a, err := db.SignedIn(t.Context(), session(r), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestLiveAccountWrites(t *testing.T) {
	t.Parallel()
	for name, prepare := range accountWrites() {
		t.Run(name, func(t *testing.T) {
			g, dir, req := parkedCar(t, prepare)
			before := contents(t, dir)
			check(t, g, req, 303)
			if reflect.DeepEqual(contents(t, dir), before) {
				t.Error("nothing changed")
			}
		})
	}
}

func TestLiveAccountGetsItsAnswer(t *testing.T) {
	t.Parallel()
	for name, a := range accountAnswers() {
		t.Run(name, func(t *testing.T) {
			g, _, req := parkedCar(t, a.prepare)
			w := httptest.NewRecorder()
			g.ServeHTTP(w, req)
			if body := w.Body.String(); w.Code/100 == 3 || !strings.Contains(body, a.shows) ||
				strings.Contains(body, neighbourName) || strings.Contains(body, testVIN) {
				t.Fatalf("%d lacks %q: %s", w.Code, a.shows, body)
			}
		})
	}
}

func TestEndedAccountSessionChangesNothing(t *testing.T) {
	t.Parallel()
	for name, prepare := range accountWrites() {
		for how, end := range accessEnds {
			t.Run(name+"/"+how, func(t *testing.T) {
				g, dir, req := parkedCar(t, prepare)
				revoke := end(t, g.db, req)
				var before map[string][]string
				req.Body = io.NopCloser(&trigger{req.Body, func() {
					if err := revoke(); err != nil {
						t.Error(err)
					}
					before = contents(t, dir)
				}})
				check(t, g, req, 401)
				if before == nil {
					t.Fatal("the session did not end")
				}
				if got := contents(t, dir); !reflect.DeepEqual(got, before) {
					t.Errorf("got %v\nwant %v", got, before)
				}
			})
		}
	}
}

func TestEndedAccountSessionGetsNoVehicleData(t *testing.T) {
	t.Parallel()
	for name, a := range accountAnswers() {
		for how, end := range accessEnds {
			t.Run(name+"/"+how, func(t *testing.T) {
				g, _, req := parkedCar(t, a.prepare)
				revoke, ended := end(t, g.db, req), false
				req = req.WithContext(&afterCheck{req.Context(), func() {
					if err := revoke(); err != nil {
						t.Error(err)
					}
					ended = true
				}})
				w := check(t, g, req, 401)
				if !ended {
					t.Fatal("the session did not end")
				}
				if w.Body.Len() > 100 || w.Header().Get("Content-Disposition") != "" {
					t.Errorf("got %q %v", w.Body, w.Header())
				}
			})
		}
	}
}

var pathValue = regexp.MustCompile(`\{\w+}`)

// Every route with an ID gives B the answer for an unknown ID, although B owns the same VIN.
func TestIDsOfAnotherAccountAreUnknown(t *testing.T) {
	h, db, dir := openApp(t)
	a, b := newcomer(t, db, loginA), newcomer(t, db, "bert")
	v := a.add(t, db, testVIN)
	b.add(t, db, testVIN)
	report := saveFor(t, h, a.cookie, v, canaryName)
	entry := check(t, h, confirmForm(a.cookie, home(v)+testsPath, minimal()), 303).Header().Get("Location")
	visitor := login(t, h, testVIN)
	before, zeros := contents(t, dir), strings.Repeat("0", 48)
	starts := map[string][2]string{"/vehicles/{vehicle}": {home(v), "/vehicles/" + zeros},
		"/reports/{id}": {report, "/reports/" + unknownReport}, "/tests/{id}": {entry, testsPath + "/" + zeros}}
	for route := range routes(t) {
		method, path, _ := strings.Cut(route, " ")
		pair, ok := starts[strings.Join(strings.SplitN(path, "/", 4)[:min(3, strings.Count(path, "/")+1)], "/")]
		if !ok {
			if pathValue.MatchString(path) && !strings.HasPrefix(path, "/admin/") && // only for an admin
				!strings.HasPrefix(path, linkPath) { // public
				t.Errorf("%s has an unknown kind of ID", route)
			}
			continue
		}
		rest := path[strings.Index(path, "}")+1:]
		for who, c := range map[string]*http.Cookie{"another account": b.cookie, "a vehicle session": visitor} {
			var got [2]string
			for i, start := range pair {
				r := confirmForm(c, start+rest, revised(matchingForm(), "1"))
				if rest == "/reports" {
					r = upload(t, c, fixture(t, startFile))
					r.URL.Path = start + rest
				}
				r.Method = method
				got[i] = check(t, h, r, http.StatusNotFound).Body.String()
			}
			if got[0] != got[1] {
				t.Errorf("%s for %s: %q and %q", route, who, got[0], got[1])
			}
		}
	}
	if !reflect.DeepEqual(contents(t, dir), before) {
		t.Error("a request with a wrong ID changed something")
	}
	check(t, h, visit(report, a.cookie), http.StatusOK)
	check(t, h, visit(entry, a.cookie), http.StatusOK)
}

const unknownReport = "019f0000-0000-7000-8000-000000000000"

func saveFor(t *testing.T, h http.Handler, c *http.Cookie, v store.Vehicle, name string) string {
	t.Helper()
	r := uploadNamed(t, c, name, fixture(t, startFile))
	r.URL.Path = home(v) + "/reports"
	return check(t, h, r, 303).Header().Get("Location")
}

var hrefs = regexp.MustCompile(`href="(/[^"#]*|\?[^"#]*)`)

// crawl follows every link from start, except those of the page "/", and returns the addresses.
func crawl(t *testing.T, h http.Handler, c *http.Cookie, start string, test func(body string)) map[string]bool {
	t.Helper()
	todo, seen := []string{start}, map[string]bool{start: true}
	for len(todo) > 0 {
		at := todo[0]
		todo = todo[1:]
		w := check(t, h, visit(at, c), http.StatusOK)
		if at == "/" || at == "/account" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			continue
		}
		body, base := w.Body.String(), visit(at, c).URL
		test(body)
		for _, m := range hrefs.FindAllStringSubmatch(body, -1) {
			to, err := base.Parse(strings.ReplaceAll(m[1], "&amp;", "&"))
			if err != nil {
				t.Fatal(err)
			}
			if !seen[to.String()] {
				seen[to.String()] = true
				todo = append(todo, to.String())
			}
		}
	}
	return seen
}

// Every link on the pages of a vehicle leads to a page of the same account.
func TestLinksOfAnAccountWork(t *testing.T) {
	g, _, req := parkedCar(t, func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		c := login(t, h, testVIN)
		imported(t, h, c, fixture(t, "duplicates.csv"))
		imported(t, h, c, fixture(t, startFile))
		entered(t, h, c, minimal())
		return visit("/", c)
	})
	c, _ := req.Cookie(cookieName)
	start := home(g.cars[c.Value])
	seen := crawl(t, g.Handler, c, start, func(body string) {
		lacks(t, body, `action="/tests"`, `action="/profile"`, `action="/reports"`, "Close vehicle", "Vehicle password",
			neighbourName, "full VIN")
		contains(t, body, "Vehicle 1 · VIN ending 0001")
	})
	for _, want := range []string{trendPath, trendPath + "?axis=odometer", "/tests/new"} {
		if !seen[start+want] {
			t.Errorf("no link to %s in %v", want, seen)
		}
	}
}

// The password of the VIN and its history have no effect on an account, and the account has none on them.
func TestHistoryOfTheVINStaysApart(t *testing.T) {
	h, db, _ := openApp(t)
	open := enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	public := imported(t, h, open, fixture(t, startFile))
	a := newcomer(t, db, loginA)
	v := a.add(t, db, testVIN)
	own := saveFor(t, h, a.cookie, v, canaryName)
	contains(t, page(t, h, a.cookie, home(v)), canaryName, "Saved reports <em>1</em>")
	body := page(t, h, open, "/")
	contains(t, body, "Saved reports <em>1</em>", "Password protected")
	lacks(t, body, canaryName)
	check(t, h, visit(public, a.cookie), http.StatusNotFound)
	check(t, h, visit(own, open), http.StatusNotFound)
	check(t, h, visit(trendPath, a.cookie), http.StatusNotFound)
	check(t, h, confirmForm(a.cookie, testsPath, minimal()), http.StatusNotFound)
	check(t, h, prefer(a.cookie, "remember", defaultProfile), http.StatusNotFound)
}

func TestVehiclesOfOneAccountAreApart(t *testing.T) {
	h, db, _ := openApp(t)
	a := newcomer(t, db, loginA)
	one, two := a.add(t, db, testVIN), a.add(t, db, siblingVIN)
	for _, v := range []store.Vehicle{one, two} {
		check(t, h, rename(a.cookie, home(v), familyCar), 303)
	}
	report := saveFor(t, h, a.cookie, one, canaryName)
	saveFor(t, h, a.cookie, two, neighbourName)
	body := page(t, h, a.cookie, "/")
	contains(t, body, `href="`+home(one)+`"`, `href="`+home(two)+`"`, familyCar+" · Vehicle 2 · VIN ending 0001")
	body = page(t, h, newcomer(t, db, "bert").cookie, "/")
	contains(t, body, "You have no vehicle yet")
	lacks(t, body, familyCar)
	body = page(t, h, a.cookie, home(one))
	contains(t, body, canaryName, familyCar+" · Vehicle 1 · VIN ending 0001", `value="`+familyCar+`"`)
	lacks(t, body, neighbourName, "Vehicle 2")
	body = page(t, h, a.cookie, home(two))
	contains(t, body, neighbourName, familyCar+" · Vehicle 2 · VIN ending 0001")
	lacks(t, body, canaryName, "Vehicle 1")
	lacks(t, page(t, h, a.cookie, home(two)+trendPath), canaryName)
	check(t, h, visit(home(two)+trendPath+"?report="+reportID(report), a.cookie), http.StatusNotFound)

	pdf := printed(t, page(t, h, a.cookie, report+"/pdf"))
	contains(t, pdf, canaryName)
	lacks(t, pdf, familyCar, "Vehicle 1")
}

func TestNameOfAVehicle(t *testing.T) {
	h, db, _ := openApp(t)
	a := newcomer(t, db, loginA)
	v := a.add(t, db, testVIN)
	check(t, h, rename(a.cookie, home(v), " "+familyCar+" "), 303)
	for _, bad := range []string{"\x00", "\xff", strings.Repeat("x", 81)} {
		check(t, h, rename(a.cookie, home(v), bad), http.StatusUnprocessableEntity)
	}
	contains(t, page(t, h, a.cookie, home(v)), "<h1>"+familyCar+" · Vehicle 1 · VIN ending 0001</h1>")
	check(t, h, post(home(v)+"/name", url.Values{}, a.cookie), http.StatusConflict)
	check(t, h, rename(a.cookie, home(v), ""), 303)
	contains(t, page(t, h, a.cookie, home(v)), "<h1>Vehicle 1 · VIN ending 0001</h1>")
}

func TestLogOfAVehicleOfAnAccountNamesNoCar(t *testing.T) {
	h, db, _ := openApp(t)
	a := newcomer(t, db, loginA)
	v := a.add(t, db, testVIN)
	client := newClient(t, h)
	for status, r := range map[int]*http.Request{303: rename(a.cookie, home(v), familyCar),
		200: visit(home(v), a.cookie)} {
		_, lines := client.send(r, status)
		if len(lines) != 1 || lines[0]["account"] != a.ID || lines[0]["vin"] != nil || lines[0]["path"] != r.URL.Path {
			t.Error(lines)
		}
		lacks(t, client.log.String(), familyCar, testVIN, "Vehicle 1")
	}
}

func TestAccountRoutesNeedTheSwitch(t *testing.T) {
	h, db := app(t)
	a := newcomer(t, db, loginA)
	v := a.add(t, db, testVIN)
	for _, path := range []string{home(v), home(v) + trendPath} {
		check(t, h, visit(path, a.cookie), http.StatusNotFound)
	}
	lacks(t, page(t, h, a.cookie, "/"), "Vehicle 1")
}
