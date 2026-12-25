package server

import (
	"database/sql"
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestNewSessionEndsTheEarlierOneOfTheBrowser(t *testing.T) {
	s := accountSite(t)
	now := time.Now()
	uploader := signIn(t, s.h, otherLogin)
	unplaced(t, s.h, uploader, fixture(t, startFile))
	for name, c := range map[string]struct {
		req     *http.Request
		earlier *http.Cookie
	}{
		"sign-in after a sign-in": {signInReq(ownLogin, password), uploader},
		"code after a sign-in":    {codeReq(noPassword, s.code(t, idC), nextPassword), signIn(t, s.h, ownLogin)},
		signedOut:                 {post("/sign-out", nil, nil), signIn(t, s.h, ownLogin)},
	} {
		c.req.AddCookie(c.earlier)
		check(t, s.h, c.req, http.StatusSeeOther)
		if end, err := s.db.SessionEnd(t.Context(), c.earlier.Value, now); !errors.Is(err, sql.ErrNoRows) {
			t.Error(name, "leaves the earlier session open until", end, err)
		}
	}
	if len(s.a.waiting.items) != 0 {
		t.Error("the upload of the ended session still waits")
	}
}

func TestRefusedUploadKeepsTheSession(t *testing.T) {
	s := accountSite(t)
	person := signIn(t, s.h, ownLogin, rememberMe)
	good := native(t).BRC()
	mixed := zipped(good, tripAt(t, siblingVIN, 1).BRC())
	open := public(t, mixed)
	open.AddCookie(person)
	for name, req := range map[string]*http.Request{"mixed": dropped(t, mixed, person),
		"no recording": dropped(t, "x", person), publicUpload: open} {
		if w := check(t, s.h, req, http.StatusUnprocessableEntity); len(given(w)) != 0 {
			t.Errorf("%s: cookies %v", name, given(w))
		}
		if who, err := s.db.SignedIn(t.Context(), person.Value, time.Now()); err != nil || who.ID != idA {
			t.Errorf("%s: the session ended: %v", name, err)
		}
	}
	if reports := rowsOf(t, s.raw, "reports"); len(reports) != 0 {
		t.Error("a refused upload saved", len(reports), "reports")
	}
}
