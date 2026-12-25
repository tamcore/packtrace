package server

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/brctest"
	"github.com/tamcore/packtrace/internal/store"
)

func cars(t *testing.T, db *store.Store, p driver) []store.Vehicle {
	t.Helper()
	list, err := db.Vehicles(t.Context(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func count(t *testing.T, db *store.Store, v store.Vehicle) int {
	t.Helper()
	list, err := db.List(t.Context(), v)
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

// into sends an upload form to a vehicle of an account.
func into(r *http.Request, v store.Vehicle) *http.Request {
	r.URL.Path = home(v) + "/reports"
	return r
}

// The VIN selects or adds a vehicle of the own account. The history of the VIN and its password have no part in it.
func TestDropOfAnAccount(t *testing.T) {
	h, db, _ := openApp(t)
	open := enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	check(t, h, dropped(t, native(t).BRC(), open), 303)
	a, b := newcomer(t, db, loginA), newcomer(t, db, "bert")
	at := map[string]string{}
	for _, p := range []driver{a, b} {
		first := check(t, h, dropped(t, native(t).BRC(), p.cookie), 303).Header().Get("Location")
		check(t, h, visit(first, p.cookie), http.StatusOK)
		again := check(t, h, dropped(t, native(t).BRC(), p.cookie), 303).Header().Get("Location")
		if !strings.HasPrefix(again, first+"?batch=") {
			t.Errorf("the same recording gave %s and %s", first, again)
		}
		list := cars(t, db, p)
		if len(list) != 1 || list[0].Number != 1 || count(t, db, list[0]) != 1 {
			t.Errorf("vehicles %+v", list)
		}
		at[p.ID] = first
	}
	check(t, h, visit(at[a.ID], b.cookie), http.StatusNotFound)
	check(t, h, dropped(t, nativeFor(t, siblingVIN).BRC(), a.cookie), 303)
	if list := cars(t, db, a); len(list) != 2 || list[0].Suffix != list[1].Suffix || count(t, db, list[1]) != 1 {
		t.Errorf("vehicles %+v", list)
	}
	if len(cars(t, db, b)) != 1 || len(reports(t, db, testVIN)) != 1 {
		t.Error("the drop changed the reports of others")
	}
}

func TestArchiveOfAnAccount(t *testing.T) {
	h, db, _ := openApp(t)
	a := newcomer(t, db, loginA)
	first := listed(t, h, dropped(t, zipped(threeTrips(t)...), a.cookie))
	v := cars(t, db, a)[0]
	if !strings.HasPrefix(first, home(v)+"?batch=") {
		t.Error("the result is at", first)
	}
	tags(t, page(t, h, a.cookie, first), 3, 0)
	tags(t, page(t, h, a.cookie, listed(t, h, into(upload(t, a.cookie, zipped(threeTrips(t)...)), v))), 0, 3)
	b := newcomer(t, db, "bert")
	tags(t, page(t, h, b.cookie, listed(t, h, dropped(t, zipped(threeTrips(t)...), b.cookie))), 3, 0)
	if count(t, db, v) != 3 {
		t.Error("the history has", count(t, db, v))
	}
}

func TestRefusedUploadOfAnAccountSavesNothing(t *testing.T) {
	h, db, dir := openApp(t)
	a, b := newcomer(t, db, loginA), newcomer(t, db, "bert")
	v := a.add(t, db, siblingVIN)
	swapped, incomplete := dropped(t, native(t).BRC(), a.cookie), dropped(t, native(t).BRC(), a.cookie)
	swapped.Header.Set("Cookie", b.cookie.String())
	incomplete.Header.Set("Content-Type", "text/plain")
	before := contents(t, dir)
	const unsaved, start, car, without = "Nothing was saved", "<h1>My reports</h1>", "Vehicle 1", "no valid VIN"
	for name, c := range map[string]struct {
		req    *http.Request
		status int
		shows  []string
	}{
		"no VIN":            {dropped(t, nativeFor(t, "").BRC(), a.cookie), 422, []string{start, without, unsaved}},
		"snapshot":          {dropped(t, fixture(t, startFile), a.cookie), 422, []string{start, without, unsaved}},
		"CSV in a ZIP":      {dropped(t, csvZIP(t), a.cookie), 422, []string{start, without, unsaved}},
		"unknown file":      {dropped(t, zipped("x"), a.cookie), 422, []string{start}},
		"two vehicles":      {dropped(t, mixed(t), a.cookie), 422, []string{start, "different vehicles", unsaved}},
		"two in a vehicle":  {into(upload(t, a.cookie, mixed(t)), v), 422, []string{car, unsaved}},
		"no result":         {dropped(t, atRest(t, 9), a.cookie), 422, []string{start}},
		"another vehicle":   {into(upload(t, a.cookie, native(t).BRC()), v), 409, []string{car, unsaved}},
		"archive elsewhere": {into(upload(t, a.cookie, zipped(threeTrips(t)...)), v), 409, []string{car, unsaved}},
		"signed in again":   {swapped, 409, []string{start, "session ended or changed", unsaved}},
		"incomplete":        {incomplete, 400, []string{start, unsaved}},
	} {
		t.Run(name, func(t *testing.T) {
			body := check(t, h, c.req, c.status).Body.String()
			contains(t, body, append(c.shows, `role="alert"`)...)
			noCanary(t, name, body)
		})
		if got := contents(t, dir); !reflect.DeepEqual(got, before) {
			t.Fatalf("%s: got %v\nwant %v", name, got, before)
		}
	}
	check(t, h, dropped(t, native(t).BRC(), a.cookie), 303)
	body := check(t, h, into(upload(t, a.cookie, native(t).BRC()), v), 409).Body.String()
	contains(t, body, car, "another vehicle")
	lacks(t, body, "Vehicle 2")
}

func mixed(t *testing.T) string {
	t.Helper()
	return zipped(tripAt(t, testVIN, 0).BRC(), tripAt(t, siblingVIN, 1).BRC())
}

func csvZIP(t *testing.T) string {
	t.Helper()
	return brctest.ZIP(brctest.Named("trip.csv", fixture(t, "constant.csv")))
}

// An upload that waits belongs to one session and one vehicle.
func TestHeldUploadOfAnAccount(t *testing.T) {
	_, db, _ := openApp(t)
	app := newApp(db, false, battery.Shipped)
	app.accounts = true
	h := app.routes()
	a, b := newcomer(t, db, loginA), newcomer(t, db, "bert")
	one, two := a.add(t, db, testVIN), a.add(t, db, siblingVIN)
	b.add(t, db, testVIN)
	hold := func() string {
		t.Helper()
		r := into(upload(t, a.cookie, nativeFor(t, "").BRC()), one)
		if to := check(t, h, r, 303).Header().Get("Location"); to != reviewPath {
			t.Fatal("no question", to)
		}
		body := page(t, h, a.cookie, reviewPath)
		contains(t, body, one.Label(), `href="`+home(one)+`"`, "sign out")
		return importID.FindStringSubmatch(body)[1]
	}
	const link = `href="/import"`
	id := hold()
	contains(t, page(t, h, a.cookie, "/"), link)
	contains(t, page(t, h, a.cookie, home(one)), link)
	lacks(t, page(t, h, a.cookie, home(two)), link)
	for _, r := range []*http.Request{visit(reviewPath, b.cookie), answer(b.cookie, id, saveAction, defaultProfile)} {
		contains(t, check(t, h, r, http.StatusGone).Body.String(), nothingWaits, "<h1>My reports</h1>")
	}
	lacks(t, page(t, h, b.cookie, "/"), link)
	if to := check(t, h, answer(a.cookie, id, "cancel", ""), 303).Header().Get("Location"); to != home(one) {
		t.Error("the cancel leads to", to)
	}
	check(t, h, visit(reviewPath, a.cookie), http.StatusGone)

	check(t, h, answer(a.cookie, hold(), saveAction, defaultProfile), 303)
	if count(t, db, one) != 1 || count(t, db, two) != 0 {
		t.Error("the answer saved", count(t, db, one), count(t, db, two))
	}
	hold()
	check(t, h, post("/sign-out", nil, a.cookie), 303)
	check(t, h, visit(reviewPath, a.cookie), http.StatusUnauthorized)
	if n := len(app.waiting.items); n != 0 {
		t.Error("uploads after the sign-out:", n)
	}
}

// The questions for a visitor, who names or unlocks a VIN, are not for an account.
func TestAccountDoesNotUnlockAVIN(t *testing.T) {
	h, db, _ := openApp(t)
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	browser, id := parked(t, h, native(t).BRC())
	a := newcomer(t, db, loginA)
	for _, r := range []*http.Request{claim(browser, id, secret(password)), visit(dropPath, browser)} {
		r.AddCookie(a.cookie)
		w := check(t, h, r, http.StatusGone)
		contains(t, w.Body.String(), nothingWaits, "<h1>My reports</h1>")
		if got := given(w); len(got) != 0 {
			t.Error("cookies", got)
		}
	}
	check(t, h, visit("/", a.cookie), http.StatusOK)
}

// The page of an account stays open in a tab while another tab ends or replaces its session. Its form must not go on as
// the form of a visitor or of a vehicle.
func TestFormOfAnEndedAccountSessionSavesNothing(t *testing.T) {
	for name, src := range map[string]string{"recording": native(t).BRC(), "archive": zipped(threeTrips(t)...),
		"without a VIN": nativeFor(t, "").BRC(), "needs an answer": zipped(native(t).BRC(), atRest(t, 9))} {
		t.Run(name, func(t *testing.T) {
			s := accountSite(t)
			person := signIn(t, s.h, ownLogin)
			stale := func(cookies ...*http.Cookie) *http.Request {
				r := dropped(t, src, person)
				r.Header.Del("Cookie")
				for _, c := range cookies {
					r.AddCookie(c)
				}
				return r
			}
			forms := map[string]*http.Request{"no cookie": stale(), "ended cookie": stale(person),
				"vehicle":            stale(login(t, s.h, siblingVIN)),
				"vehicle of the VIN": stale(login(t, s.h, testVIN))}
			check(t, s.h, post("/sign-out", nil, person), 303)
			before := contents(t, s.dir)
			for now, r := range forms {
				w := httptest.NewRecorder()
				if status := serveTo(s.h, w, r); status != http.StatusConflict {
					t.Errorf("%s: status %d", now, status)
				}
				contains(t, w.Body.String(), "Nothing was saved", `role="alert"`)
				lacks(t, w.Body.String(), ownLogin, "VIN ····", "Vehicle history")
				if got := given(w); len(got) != 0 {
					t.Errorf("%s: cookies %v", now, got)
				}
				if n := len(s.a.waiting.items); n != 0 {
					t.Errorf("%s: %d uploads wait", now, n)
				}
			}
			if got := contents(t, s.dir); !reflect.DeepEqual(got, before) {
				t.Error("the database changed")
			}
			noUploads(t, s.a, name)
		})
	}
}

func TestLogOfADropNamesNoCar(t *testing.T) {
	h, db, _ := openApp(t)
	a := newcomer(t, db, loginA)
	c := newClient(t, h)
	for status, src := range map[int]string{303: native(t).BRC(), 422: nativeFor(t, "").BRC()} {
		_, lines := c.send(dropped(t, src, a.cookie), status)
		if len(lines) != 1 || lines[0]["account"] != a.ID || lines[0]["vin"] != nil {
			t.Error(lines)
		}
		lacks(t, c.log.String(), testVIN, "secret-vin", "Vehicle 1")
		noCanary(t, "the log", c.log.String())
	}
}
