package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

const (
	choosePath  = "/import/vehicle"
	chooseTitle = "Which vehicle is this?"
)

// choose answers which vehicle an upload belongs to.
func choose(c *http.Cookie, id, vehicle, vin string) *http.Request {
	return confirmForm(c, choosePath, url.Values{"id": {id}, "vehicle": {vehicle}, fieldVIN: {vin},
		fieldAction: {saveAction}})
}

// unplaced drops a file without a VIN and returns the ID and the page of the question.
func unplaced(t *testing.T, h http.Handler, c *http.Cookie, src string) (string, string) {
	t.Helper()
	if to := check(t, h, dropped(t, src, c), 303).Header().Get("Location"); to != reviewPath {
		t.Fatal("no question", to)
	}
	body := page(t, h, c, reviewPath)
	contains(t, body, chooseTitle, `action="`+choosePath+`"`)
	return importID.FindStringSubmatch(body)[1], body
}

// placed is the answer for an upload to the only vehicle in a garage.
func placed(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
	c := login(t, h, testVIN)
	id, _ := unplaced(t, h, c, fixture(t, startFile))
	g, _ := h.(*garage)
	return choose(c, id, g.cars[c.Value].Key, "")
}

func TestFileWithoutAVINNeedsAVehicle(t *testing.T) {
	for name, src := range map[string]string{"snapshot": fixture(t, startFile), "CSV": fixture(t, "constant.csv"),
		"CSV in a ZIP": csvZIP(t), "recording": nativeFor(t, "").BRC()} {
		t.Run(name, func(t *testing.T) {
			h, db, _ := openApp(t)
			a, b := newcomer(t, db, loginA), newcomer(t, db, "bert")
			one, two, foreign := a.add(t, db, testVIN), a.add(t, db, siblingVIN), b.add(t, db, testVIN)
			id, body := unplaced(t, h, a.cookie, src)
			contains(t, body, one.Label(), two.Label())
			lacks(t, body, " checked", foreign.Key, "secret-vin")
			contains(t, page(t, h, a.cookie, "/"), `href="`+reviewPath+`"`)
			lacks(t, page(t, h, a.cookie, home(one)), `href="`+reviewPath+`"`)
			for _, c := range []struct {
				vehicle, vin string
				status       int
			}{{"", "", 422}, {foreign.Key, "", 422}, {"x", "", 422}, {one.Key, siblingVIN, 422}, {"", siblingVIN, 422},
				{addCar, "", 422}, {addCar, "TEST", 422}} {
				body = check(t, h, choose(a.cookie, id, c.vehicle, c.vin), c.status).Body.String()
				contains(t, body, chooseTitle, `role="alert"`, one.Label())
			}
			if count(t, db, one)+count(t, db, two)+count(t, db, foreign) != 0 || len(cars(t, db, a)) != 2 {
				t.Fatal("something was saved without a vehicle")
			}
			to := check(t, h, choose(a.cookie, id, two.Key, ""), 303).Header().Get("Location")
			contains(t, page(t, h, a.cookie, to), two.Label())
			if count(t, db, one) != 0 || count(t, db, two) != 1 {
				t.Error("the report is not in the selected vehicle")
			}
			check(t, h, choose(a.cookie, id, two.Key, ""), http.StatusGone)
			check(t, h, visit(reviewPath, a.cookie), http.StatusGone)
		})
	}
}

func TestFirstUploadAddsAVehicle(t *testing.T) {
	h, db, _ := openApp(t)
	a, b := newcomer(t, db, loginA), newcomer(t, db, "bert")
	b.add(t, db, testVIN)
	src := fixture(t, startFile)
	id, body := unplaced(t, h, a.cookie, src)
	lacks(t, body, `type="radio"`)
	check(t, h, choose(a.cookie, id, addCar, " "+strings.ToLower(testVIN)), 303)
	list := cars(t, db, a)
	if len(list) != 1 || list[0].Suffix != "0001" || count(t, db, list[0]) != 1 {
		t.Fatalf("vehicles %+v", list)
	}
	// The only vehicle is selected. A VIN that the account has already gives this vehicle again.
	id, body = unplaced(t, h, a.cookie, src)
	contains(t, body, `value="`+list[0].Key+`" checked`)
	check(t, h, choose(a.cookie, id, addCar, testVIN), 303)
	if again := cars(t, db, a); !reflect.DeepEqual(again, list) || count(t, db, list[0]) != 2 {
		t.Errorf("vehicles %+v", again)
	}
	id, _ = unplaced(t, h, a.cookie, src)
	check(t, h, choose(a.cookie, id, addCar, siblingVIN), 303)
	if again := cars(t, db, a); len(again) != 2 || again[1].Number != 2 {
		t.Errorf("vehicles %+v", again)
	}
}

func TestQuestionForTheVehicleBelongsToTheSession(t *testing.T) {
	h, db, dir := openApp(t)
	a, b := newcomer(t, db, loginA), newcomer(t, db, "bert")
	v, other := a.add(t, db, testVIN), b.add(t, db, testVIN)
	open := login(t, h, siblingVIN)
	before := contents(t, dir)
	id, _ := unplaced(t, h, a.cookie, fixture(t, startFile))
	unbound := choose(b.cookie, id, v.Key, "")
	unbound.Header.Set("Cookie", a.cookie.String())
	for want, reqs := range map[int][]*http.Request{
		http.StatusGone: {choose(b.cookie, id, other.Key, ""), choose(a.cookie, "stale", v.Key, ""),
			answer(b.cookie, id, saveAction, defaultProfile)},
		http.StatusConflict:     {unbound},
		http.StatusUnauthorized: {choose(open, id, v.Key, "")},
	} {
		for _, r := range reqs {
			check(t, h, r, want)
		}
	}
	// The form for the profile cannot answer the question for the vehicle.
	contains(t, check(t, h, answer(a.cookie, id, saveAction, defaultProfile), 422).Body.String(), chooseTitle)
	cancel := confirmForm(a.cookie, choosePath, url.Values{"id": {id}, fieldAction: {cancelAction}})
	if to := check(t, h, cancel, 303).Header().Get("Location"); to != "/" {
		t.Error("the cancel leads to", to)
	}
	check(t, h, visit(reviewPath, a.cookie), http.StatusGone)
	if got := contents(t, dir); !reflect.DeepEqual(got, before) {
		t.Errorf("got %v\nwant %v", got, before)
	}
}

// The questions for the vehicle and for the profile share the time limit of the upload.
func TestProfileQuestionFollowsTheVehicle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, db, _ := openApp(t)
		app := newApp(db, false, twoPacks())
		app.accounts = true
		h := app.routes()
		a := newcomer(t, db, loginA)
		v := a.add(t, db, testVIN)
		// ask answers the first question late and returns the ID of the second one.
		ask := func(late time.Duration, first, second string) string {
			t.Helper()
			id, body := unplaced(t, h, a.cookie, fixture(t, startFile))
			contains(t, body, first)
			time.Sleep(late)
			if to := check(t, h, choose(a.cookie, id, v.Key, ""), 303).Header().Get("Location"); to != reviewPath {
				t.Fatal("no question for the profile", to)
			}
			body = page(t, h, a.cookie, reviewPath)
			contains(t, body, "Choose the vehicle profile", v.Label(), second)
			return importID.FindStringSubmatch(body)[1]
		}
		const whole = "at most 10 minutes"
		id := ask(6*time.Minute, whole, "at most 4 minutes")
		time.Sleep(4*time.Minute + time.Second)
		synctest.Wait()
		check(t, h, answer(a.cookie, id, saveAction, otherProfile), http.StatusGone)
		if count(t, db, v) != 0 {
			t.Error("an expired answer saved a report")
		}
		id = ask(9*time.Minute, whole, "at most 1 minute and")
		check(t, h, answer(a.cookie, id, saveAction, otherProfile), 303)
		if count(t, db, v) != 1 {
			t.Error("the report is missing")
		}
	})
}

func TestUploadFormOfMyReports(t *testing.T) {
	h, db, _ := openApp(t)
	a := newcomer(t, db, loginA)
	for range 2 {
		body := page(t, h, a.cookie, "/")
		contains(t, body, `action="/drop"`, `id="drop"`, `value="`+binding(visit("/", a.cookie))+`"`, "data-once", ".txt")
		lacks(t, body, "full VIN", "open the vehicle</a>")
		a.add(t, db, testVIN)
	}
}

func TestAnswerAfterTheSessionSavesNothing(t *testing.T) {
	s := accountSite(t)
	person := signIn(t, s.h, ownLogin)
	id, _ := unplaced(t, s.h, person, fixture(t, startFile))
	answers := map[string]*http.Request{}
	for now, c := range map[string]*http.Cookie{"no cookie": {Name: "x"}, "ended cookie": person,
		"history of the VIN": login(t, s.h, testVIN)} {
		answers[now] = choose(person, id, addCar, testVIN)
		answers[now].Header.Set("Cookie", c.String())
	}
	check(t, s.h, post("/sign-out", nil, person), 303)
	before := contents(t, s.dir)
	for now, r := range answers {
		w := httptest.NewRecorder()
		if status := serveTo(s.h, w, r); status != http.StatusUnauthorized || len(given(w)) != 0 {
			t.Errorf("%s: status %d, cookies %v", now, status, given(w))
		}
	}
	if n := len(s.a.waiting.items); n != 0 || !reflect.DeepEqual(contents(t, s.dir), before) {
		t.Errorf("%d uploads wait, or the database changed", n)
	}
}

// The analysis after the answer needs a slot. Without one, the upload must keep waiting.
func TestAnswerForTheVehicleWaitsForASlot(t *testing.T) {
	s := accountSite(t)
	person := signIn(t, s.h, ownLogin)
	id, _ := unplaced(t, s.h, person, fixture(t, startFile))
	s.a.uploads.total = uploadSlots
	refusedUpload(t, s.h, choose(person, id, addCar, testVIN), chooseTitle, "still waits", `action="`+choosePath+`"`)
	if len(s.a.waiting.items) != 1 || s.a.uploads.total != uploadSlots {
		t.Fatal("lost the upload or a slot", len(s.a.waiting.items), s.a.uploads.total)
	}
	s.a.uploads.total = 0
	check(t, s.h, choose(person, id, addCar, testVIN), http.StatusSeeOther)
	noUploads(t, s.a, "at the end")
}

func TestUploadOfAnAccountWaitsAgainAfterAFailure(t *testing.T) {
	s := accountSite(t)
	person := signIn(t, s.h, ownLogin)
	id, _ := unplaced(t, s.h, person, fixture(t, startFile))
	for _, table := range []string{"vehicles", "summaries"} { // the second save fails after the vehicle was added
		hide(t, s.dir, table)
		check(t, s.h, choose(person, id, addCar, testVIN), http.StatusInternalServerError)
		reveal(t, s.dir, table)
	}
	check(t, s.h, choose(person, id, addCar, testVIN), http.StatusSeeOther)
	contains(t, page(t, s.h, person, "/"), "Vehicle 1")
	lacks(t, page(t, s.h, person, "/"), "Vehicle 2")
	noUploads(t, s.a, "after the save")
	id, _ = unplaced(t, s.h, person, fixture(t, startFile))
	cancel := confirmForm(person, choosePath, url.Values{"id": {id}, fieldAction: {cancelAction}})
	check(t, s.h, cancel, http.StatusSeeOther)
	if n := len(s.a.waiting.items); n != 0 {
		t.Error(n, "uploads wait after the cancellation")
	}
}
