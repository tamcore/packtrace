package server

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A browser has one cookie, so a new session of either kind ends the one before.
func TestNewSessionEndsTheEarlierOneOfTheBrowser(t *testing.T) {
	s := accountSite(t)
	now := time.Now()
	vehicle, person := login(t, s.h, testVIN), signIn(t, s.h, ownLogin)
	waits(t, s.h, vehicle)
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
		"password of the VIN":     {asked(secret(password)), 410},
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
