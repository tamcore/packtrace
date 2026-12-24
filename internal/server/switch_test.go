package server

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A browser has one cookie, so a new session of either kind ends the one before.
func TestNewSessionEndsTheEarlierOneOfTheBrowser(t *testing.T) {
	s := accountSite(t)
	now := time.Now()
	vehicle, person := login(t, s.h, testVIN), signIn(t, s.h, ownLogin)
	waits(t, s.h, vehicle)
	enroll(t, s.h, "TEST0000000030003", setupCode(t, s.db, "TEST0000000030003"), password, http.StatusSeeOther)
	protected := nativeFor(t, "TEST0000000030003").BRC()
	browser, id := parked(t, s.h, protected)
	claimed := claim(browser, id, secret(password))
	for name, c := range map[string]struct {
		req     *http.Request
		earlier *http.Cookie
	}{
		"sign-in after a vehicle": {signInReq(ownLogin, password), vehicle},
		"vehicle after a sign-in": {openReq(testVIN, ""), person},
		"sign-in after a sign-in": {signInReq(otherLogin, password), signIn(t, s.h, ownLogin)},
		"close after a sign-in":   {post("/close", nil, nil), signIn(t, s.h, ownLogin)},
		"new password with a code": {enrollReq(siblingVIN, setupCode(t, s.db, siblingVIN), password),
			signIn(t, s.h, ownLogin)},
		"drop after a sign-in":     {dropped(t, native(t).BRC()), signIn(t, s.h, ownLogin, rememberMe)},
		"drop with a password":     {claimed, signIn(t, s.h, ownLogin, rememberMe)},
		"sign-out after a vehicle": {post("/sign-out", nil, nil), login(t, s.h, siblingVIN)},
	} {
		c.req.AddCookie(c.earlier)
		check(t, s.h, c.req, http.StatusSeeOther)
		if end, err := s.db.SessionEnd(t.Context(), c.earlier.Value, now); !errors.Is(err, sql.ErrNoRows) {
			t.Error(name, "leaves the earlier session open until", end, err)
		}
	}
	if len(s.a.waiting.items) != 0 {
		t.Error("the upload of the closed vehicle still waits")
	}
}

// A recording opens the history of its VIN also for a signed-in browser, as POST /open does.
func TestDropOfASignedInBrowserReachesOnlyTheVINHistory(t *testing.T) {
	s := accountSite(t)
	s.exec(t, "INSERT INTO vehicles VALUES('vehicle-a','"+idA+"','digest','0001',1,NULL,1)")
	person, second, other := signIn(t, s.h, ownLogin, rememberMe), signIn(t, s.h, ownLogin), signIn(t, s.h, otherLogin)
	neighbour := login(t, s.h, siblingVIN)
	theirs := check(t, s.h, uploadNamed(t, neighbour, neighbourName, fixture(t, startFile)), 303).Header().Get("Location")
	before := contents(t, s.dir)

	w := check(t, s.h, dropped(t, native(t).BRC(), person), http.StatusSeeOther)
	c := cookieOf(t, w, cookieName)
	contains(t, page(t, s.h, c, w.Header().Get("Location")), "VIN ···· 0001")
	check(t, s.h, visit(theirs, c), http.StatusNotFound)
	lacks(t, page(t, s.h, c, "/"), neighbourName, ownLogin)
	for name, open := range map[string]struct{ c, shows string }{"second session of the account": {second.Value, ownLogin},
		"other account": {other.Value, otherLogin}, "other vehicle": {neighbour.Value, neighbourName}} {
		if body := page(t, s.h, &http.Cookie{Name: cookieName, Value: open.c}, "/"); !strings.Contains(body, open.shows) {
			t.Error(name, "ended")
		}
	}
	after := contents(t, s.dir)
	for _, table := range []string{tableAccounts, "vehicles"} {
		if strings.Join(after[table], "") != strings.Join(before[table], "") {
			t.Error("the drop changed", table)
		}
	}
	if len(after["reports"]) != len(before["reports"])+1 || strings.Contains(strings.Join(after["reports"], ""), idA) {
		t.Error("the report must have no owner", len(after["reports"]))
	}
}

func TestRefusedDropKeepsTheAccountSession(t *testing.T) {
	s := accountSite(t)
	enroll(t, s.h, testVIN, setupCode(t, s.db, testVIN), password, http.StatusSeeOther)
	person := signIn(t, s.h, ownLogin, rememberMe)
	good := native(t).BRC()
	browser, id := parked(t, s.h, good)
	asked := func(answer map[string][]string) *http.Request {
		req := claim(browser, id, answer)
		req.AddCookie(person)
		return req
	}
	for name, c := range map[string]struct {
		req    *http.Request
		status int
	}{
		"mixed":                   {dropped(t, zipped(good, tripAt(t, siblingVIN, 1).BRC()), person), 422},
		"no recording":            {dropped(t, fixture(t, startFile), person), 422},
		"waits for the password":  {dropped(t, good, person), 303},
		"wrong password":          {asked(secret(wrong)), 401},
		"question without answer": {httptest.NewRequest("GET", "/drop", nil), 410},
	} {
		w := check(t, s.h, c.req, c.status)
		for _, k := range given(w) {
			if k.Name == cookieName {
				t.Errorf("%s: another session", name)
			}
		}
		if who, err := s.db.SignedIn(t.Context(), person.Value, time.Now()); err != nil || who.ID != idA {
			t.Errorf("%s: the account session ended: %v", name, err)
		}
	}
	if reports := rowsOf(t, s.raw, "reports"); len(reports) != 0 {
		t.Error("a refused drop saved", len(reports), "reports")
	}
}
