package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

const signedOut = "signed out"

// accountEnds are all ways to end every session of account A, and the end of one session.
func accountEnds(t *testing.T, s site, c *http.Cookie) map[string]func() {
	ctx, now := t.Context(), time.Now()
	own := store.Account{ID: idA, Login: ownLogin}
	do := func(end func() error) func() {
		return func() {
			if err := end(); err != nil {
				t.Error(err)
			}
		}
	}
	return map[string]func(){
		signedOut:    do(func() error { return s.db.SignOut(ctx, c.Value) }),
		"everywhere": do(func() error { return s.db.SignOutEverywhere(ctx, s.token(t, ownLogin), own, now) }),
		"changed password": do(func() error {
			hash, err := s.db.AccountHash(ctx, own)
			if err == nil {
				_, err = s.db.SetAccountPassword(ctx, s.token(t, ownLogin), own, hash, "new hash", now)
			}
			return err
		}),
		"code used": do(func() error {
			_, err := s.db.UseAccountCode(ctx, own, s.code(t, idA), "new hash", now)
			return err
		}),
		"new role": do(func() error { return s.db.SetRole(ctx, s.acting(t, otherLogin), idA, store.RoleAdmin, now) }),
		"deleted":  do(func() error { return s.db.DeleteAccount(ctx, s.token(t, otherLogin), idA, now) }),
		"expired":  func() { s.exec(t, "UPDATE account_sessions SET expires=1 WHERE account='"+idA+"'") },
	}
}

func TestEndedAccountSessionGetsNoData(t *testing.T) {
	t.Parallel()
	for how := range accountEnds(t, site{}, nil) {
		for _, remember := range []string{"", rememberMe} {
			t.Run(how+"/"+remember, func(t *testing.T) {
				s := accountSite(t)
				c, second, other := signIn(t, s.h, ownLogin, remember), signIn(t, s.h, ownLogin), signIn(t, s.h, otherLogin)
				ended := false
				req := visit("/", c)
				req = req.WithContext(&afterCheck{req.Context(), func() {
					accountEnds(t, s, c)[how]()
					ended = true
				}})
				if w := check(t, s.h, req, http.StatusUnauthorized); w.Body.String() != signInAgain+"\n" || !ended {
					t.Errorf("ended %v, got %q", ended, w.Body)
				}
				// The browser can still send the cookie of a session that has ended.
				lacks(t, page(t, s.h, c, "/"), ownLogin)
				contains(t, page(t, s.h, other, "/"), otherLogin)
				if body := page(t, s.h, second, "/"); strings.Contains(body, ownLogin) != (how == signedOut) {
					t.Error("the second session of the account:", body)
				}
			})
		}
	}
}

// An account has own routes for its vehicles. The routes of a VIN stay closed for it, and a report of a VIN is unknown.
func TestAccountSessionOpensNoVINHistory(t *testing.T) {
	t.Parallel()
	s := accountSite(t)
	person := signIn(t, s.h, ownLogin)
	swap := func(req *http.Request) *http.Request {
		req.Header.Del("Cookie")
		req.AddCookie(person)
		return req
	}
	for name, prepare := range webWrites {
		if strings.HasPrefix(name, "POST /password") {
			continue // needs a new password each time, and has the same check
		}
		req := swap(prepare(t, s.h, s.db))
		before := contents(t, s.dir)
		want := http.StatusNotFound
		if strings.HasPrefix(name, "POST /import") {
			want = http.StatusGone
		}
		if w := httptest.NewRecorder(); serveTo(s.h, w, req) != want {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
		if !reflect.DeepEqual(contents(t, s.dir), before) {
			t.Errorf("%s: changed something", name)
		}
	}
	c := login(t, s.h, testVIN)
	report := check(t, s.h, uploadNamed(t, c, canaryName, fixture(t, startFile)), 303).Header().Get("Location")
	for _, path := range []string{report, report + "/pdf", report + "/latest", report + "/latest/pdf", trendPath,
		testsPath, testsPath + "/new", reviewPath, "/"} {
		w := httptest.NewRecorder()
		s.h.ServeHTTP(w, visit(path, person))
		if body := w.Body.String(); strings.Contains(body, canaryName) || strings.Contains(body, "%PDF") ||
			w.Code == http.StatusOK && path != "/" {
			t.Errorf("%s: %d %s", path, w.Code, body)
		}
	}
}

func serveTo(h http.Handler, w *httptest.ResponseRecorder, req *http.Request) int {
	h.ServeHTTP(w, req)
	return w.Code
}

// person returns the account fields of the only request line.
func person(t *testing.T, lines []map[string]any) [2]any {
	t.Helper()
	if len(lines) != 1 {
		t.Fatal(lines)
	}
	return [2]any{lines[0]["account"], lines[0]["username"]}
}

func TestAccessLogNamesTheAccountOfTheSession(t *testing.T) {
	s := accountSite(t)
	c := newClient(t, s.h)
	own, nobody := [2]any{idA, ownLogin}, [2]any{}
	expect := func(what string, req *http.Request, status int, want [2]any) {
		t.Helper()
		token := ""
		if k := c.cookies[cookieName]; k != nil {
			token = k.Value
		}
		req.RemoteAddr = "203.0.113.7:4242"
		req.Header.Set("X-Forwarded-For", "198.51.100.1")
		req.Header.Set("X-Real-IP", "198.51.100.2")
		_, lines := c.send(req, status)
		if got := person(t, lines); got != want {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
		m := lines[0]
		if m["remote_ip"] != "203.0.113.7" || m["x_forwarded_for"] != "198.51.100.1" || m["x_real_ip"] != "198.51.100.2" {
			t.Errorf("%s: addresses %v", what, m)
		}
		if (m["vin"] != nil) != strings.Contains(what, "VIN") {
			t.Errorf("%s: vin %v", what, m["vin"])
		}
		log := c.log.String()
		for _, secret := range []string{password, wrong, token, "typed"} {
			if secret != "" && strings.Contains(log, secret) {
				t.Errorf("%s: the log has %q: %s", what, secret, log)
			}
		}
		if want == nobody && (strings.Contains(log, ownLogin) || strings.Contains(log, idA)) {
			t.Errorf("%s: the log names the account: %s", what, log)
		}
	}
	expect("no session", fetch("/"), 200, nobody)
	id := c.id()
	expect("wrong password", signInReq(ownLogin, wrong), 401, nobody)
	expect("password as the login", signInReq(password, "typed"), 401, nobody)
	expect("unknown login", signInReq("typed", wrong), 401, nobody)
	expect("sign-in", signInReq(ownLogin, password, rememberMe), 303, own)
	expect("page", fetch("/?typed"), 200, own)
	expect("page that does not exist", fetch("/nope"), 404, nobody)
	if c.id() != id {
		t.Error("the sign-in changed the trace ID")
	}
	s.exec(t, "UPDATE accounts SET login='renamed' WHERE id='"+idA+"'")
	expect("after a rename", fetch("/"), 200, [2]any{idA, "renamed"})
	expect("sign-out", post("/sign-out", nil, nil), 303, [2]any{idA, "renamed"})
	expect("after the sign-out", fetch("/"), 200, nobody)
	if c.id() == id {
		t.Error("the sign-out keeps the trace ID")
	}
	expect("opened VIN", openReq(testVIN, ""), 303, nobody)
	expect("page of a VIN", fetch("/"), 200, nobody)
}

func TestFailuresOfASignInNameTheirCause(t *testing.T) {
	s := accountSite(t)
	person := signIn(t, s.h, ownLogin)
	for table, c := range map[string]struct {
		req   func() *http.Request
		cause cause
		text  string
	}{
		"account_sessions": {func() *http.Request { return signInReq(ownLogin, password) }, storeSignIn, "Cannot sign in"},
		tableAccounts:      {func() *http.Request { return visit("/", person) }, storeSession, "Could not check the session"},
	} {
		s.exec(t, "ALTER TABLE "+table+" RENAME TO away")
		client := newClient(t, s.h)
		w, lines := client.send(c.req(), http.StatusInternalServerError)
		if got := failed(t, client, w, lines, levelError); !strings.HasPrefix(got, string(c.cause)+" (") {
			t.Errorf("%s: cause %q", table, got)
		}
		contains(t, w.Body.String(), c.text, client.id())
		lacks(t, client.log.String(), ownLogin, password)
		s.exec(t, "ALTER TABLE away RENAME TO "+table)
	}
	if _, err := s.db.SignedIn(t.Context(), person.Value, time.Now()); err != nil && !errors.Is(err, store.ErrDenied) {
		t.Error(err)
	}
}
