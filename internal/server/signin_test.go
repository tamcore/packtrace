package server

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

const (
	ownLogin   = "synthetic.owner"
	otherLogin = "synthetic.other"
	noPassword = "synthetic.new"
	stranger   = "nobody"
	signInPath = "/sign-in"
	rememberMe = "remember"
	idA        = "01900000-0000-7000-8000-00000000000a"
	idB        = "01900000-0000-7000-8000-00000000000b"
	idC        = "01900000-0000-7000-8000-00000000000c"
)

// site is an app with accounts. Two of them have the same password, and one has none yet.
type site struct {
	a   appServer
	h   http.Handler
	db  *store.Store
	raw *sql.DB
	dir string
}

func accountSite(t *testing.T) site {
	t.Helper()
	dir := t.TempDir()
	db, err := openStore(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	a := newApp(db, false, battery.Shipped)
	a.accounts = true
	raw, _ := direct(t, dir)
	s := site{a, a.routes(), db, raw, dir}
	hash := store.HashPassword(password)
	for id, row := range map[string]string{idA: "'" + ownLogin + "','user','" + hash + "'",
		idB: "'" + otherLogin + "','admin','" + hash + "'", idC: "'" + noPassword + "','user',''"} {
		s.exec(t, "INSERT INTO accounts VALUES('"+id+"',"+row+",0,1)")
	}
	return s
}

func (s site) exec(t *testing.T, query string) {
	t.Helper()
	if _, err := s.raw.ExecContext(t.Context(), query); err != nil {
		t.Fatal(query, err)
	}
}

func signInReq(login, pw string, more ...string) *http.Request {
	form := url.Values{"login": {login}, "password": {pw}}
	for _, field := range more {
		form.Set(field, "yes")
	}
	return post(signInPath, form, nil)
}

func signIn(t *testing.T, h http.Handler, login string, more ...string) *http.Cookie {
	t.Helper()
	return given(check(t, h, signInReq(login, password, more...), http.StatusSeeOther))[0]
}

func TestSignInStoresAFixedEndAndSetsTheMatchingCookie(t *testing.T) {
	const slack = time.Minute
	s := accountSite(t)
	for field, want := range map[string]struct {
		ttl    time.Duration
		maxAge int
	}{"": {store.AccountTTL, 0}, rememberMe: {store.RememberTTL, 30 * 24 * 60 * 60}} {
		start := time.Now()
		c := signIn(t, s.h, "Synthetic.OWNER", field)
		end, err := s.db.SessionEnd(t.Context(), c.Value, start)
		if got := end.Sub(start); err != nil || got > want.ttl+slack || got < want.ttl-slack {
			t.Errorf("%q: ends after %v: %v", field, got, err)
		}
		if c.MaxAge != want.maxAge || !c.Expires.IsZero() {
			t.Errorf("%q: %v", field, c)
		}
		w := check(t, s.h, visit("/", c), http.StatusOK)
		contains(t, w.Body.String(), "My reports", "signed in as "+ownLogin, "Sign out")
		if len(given(w)) != 0 {
			t.Error("a request set the cookie again", given(w))
		}
		if again, err := s.db.SessionEnd(t.Context(), c.Value, start); err != nil || !again.Equal(end) {
			t.Error("a request changed the end", again, err)
		}
		if to := check(t, s.h, visit(signInPath, c), http.StatusSeeOther).Header().Get("Location"); to != "/" {
			t.Error("the form of a signed-in browser leads to", to)
		}
	}
}

func TestAccountCookieHasTheRulesOfTheVehicleCookie(t *testing.T) {
	s := accountSite(t)
	for _, secure := range []bool{false, true} {
		s.a.secure = secure
		c := signIn(t, s.a.routes(), ownLogin)
		if c.Name != cookieName || !c.HttpOnly || c.Path != "/" || c.SameSite != http.SameSiteStrictMode ||
			c.Secure != secure {
			t.Error(secure, c)
		}
	}
}

// counted counts the slow checks and records their parameters.
func counted(t *testing.T) *[]string {
	t.Helper()
	calls, original := &[]string{}, verifyPassword
	t.Cleanup(func() { verifyPassword = original })
	verifyPassword = func(hash, pw string) bool {
		parts := strings.Split(hash, "$")
		*calls = append(*calls, strings.Join(parts[:4], "$"), strconv.Itoa(len(parts[4])), strconv.Itoa(len(parts[5])))
		return original(hash, pw)
	}
	return calls
}

// Neither the answer nor the work may show whether a login exists or has a password.
func TestFailedSignInsAreAlike(t *testing.T) {
	s := accountSite(t)
	calls := counted(t)
	var body string
	var work []string
	try := func(login, pw string) []string {
		t.Helper()
		*calls = nil
		w := check(t, s.h, signInReq(login, pw), http.StatusUnauthorized)
		if len(given(w)) != 0 {
			t.Errorf("%q: got a cookie", login)
		}
		if body == "" {
			body, work = w.Body.String(), *calls
		}
		if w.Body.String() != body {
			t.Errorf("%q: another answer: %s", login, w.Body)
		}
		return *calls
	}
	for _, c := range [][2]string{{ownLogin, wrong}, {ownLogin, ""}, {stranger, wrong}, {stranger, password},
		{noPassword, wrong}, {noPassword, ""}, {noPassword, password}} {
		if got := try(c[0], c[1]); len(got) != 3 || !reflect.DeepEqual(got, work) {
			t.Errorf("%q: work %v, want %v", c, got, work)
		}
	}
	contains(t, body, deniedAccount, `role="alert"`)
	// No account can have these logins. They must not reach the database, where PostgreSQL fails on some of them.
	for _, login := range []string{"", "ab", "a\x00b", ownLogin + "\x00", "\xff\xfe\xfd", "a b", " " + ownLogin,
		strings.Repeat("x", 33), testVIN + "/" + testVIN, "' OR 1=1 --"} {
		for range maxFailures + 1 {
			if got := try(login, password); len(got) != 0 {
				t.Errorf("%q: caused a slow check", login)
			}
		}
	}
	if sessions := rowsOf(t, s.raw, "account_sessions"); len(sessions) != 0 {
		t.Error("sessions", sessions)
	}
}

func TestSignInIsLimitedPerLogin(t *testing.T) {
	s := accountSite(t)
	enroll(t, s.h, testVIN, setupCode(t, s.db, testVIN), password, http.StatusSeeOther)
	calls := counted(t)
	bodies := map[string]string{}
	for _, login := range []string{ownLogin, stranger} {
		for i := range maxFailures {
			r := signInReq(strings.ToUpper(login), wrong)
			r.Header.Set("X-Forwarded-For", "192.0.2."+strconv.Itoa(i))
			r.RemoteAddr = "198.51.100." + strconv.Itoa(i) + ":1"
			check(t, s.h, r, http.StatusUnauthorized)
		}
		*calls = nil
		bodies[login] = check(t, s.h, signInReq(login, password), http.StatusTooManyRequests).Body.String()
		if len(*calls) != 0 {
			t.Error("a refused attempt caused a slow check")
		}
	}
	contains(t, bodies[ownLogin], busy)
	if bodies[ownLogin] != bodies[stranger] {
		t.Error("the limit shows which login exists")
	}
	openWith(t, s.h, testVIN, password, http.StatusSeeOther)
	signIn(t, s.h, otherLogin)

	for range maxFailures - 1 {
		check(t, s.h, signInReq(otherLogin, wrong), http.StatusUnauthorized)
	}
	signIn(t, s.h, otherLogin)
	check(t, s.h, signInReq(otherLogin, wrong), http.StatusUnauthorized)
	signIn(t, s.h, otherLogin)

	for i := range maxCounted {
		s.a.logins.reserve(strconv.Itoa(i), time.Now())
	}
	known := check(t, s.h, signInReq(otherLogin, password), http.StatusTooManyRequests).Body.String()
	if known != check(t, s.h, signInReq("somebody", password), http.StatusTooManyRequests).Body.String() {
		t.Error("a full counter shows which login exists")
	}
}

func TestParallelSignInsCannotExceedTheLimit(t *testing.T) {
	s := accountSite(t)
	for _, login := range []string{ownLogin, stranger} {
		var checks, refused atomic.Int32
		original := verifyPassword
		verifyPassword = func(string, string) bool { checks.Add(1); return false }
		done := make(chan int, 4*maxFailures)
		for range cap(done) {
			go func() { done <- serve(s.h, signInReq(login, wrong)) }()
		}
		for _, status := range receive(t, done, cap(done), "answers") {
			if status == http.StatusTooManyRequests {
				refused.Add(1)
			}
		}
		verifyPassword = original
		if int(checks.Load()) > maxFailures || int(refused.Load()) != cap(done)-maxFailures {
			t.Error(login, checks.Load(), "checks", refused.Load(), "refused")
		}
	}
}

func TestSignInNeedsAPlaceInTheLine(t *testing.T) {
	s := accountSite(t)
	open := signIn(t, s.h, ownLogin)
	for range argonSlots {
		s.a.argon <- struct{}{}
	}
	s.a.line.total, s.a.line.visitors = maxVisitors, maxVisitors
	for _, login := range []string{ownLogin, stranger} {
		c := newClient(t, s.h)
		w, lines := c.send(signInReq(login, password), http.StatusServiceUnavailable)
		contains(t, w.Body.String(), overloaded)
		if cause := failed(t, c, w, lines, "WARN"); cause != string(overloadPassword) {
			t.Errorf("cause %q", cause)
		}
	}
	check(t, s.h, visit("/", open), http.StatusOK)
	s.a.line.total, s.a.line.visitors = 0, 0
	for range argonSlots {
		<-s.a.argon
	}
	signIn(t, s.h, ownLogin)
}

// Another request changes the account after the slow check and before the session is stored.
func TestAccountThatChangesDuringTheSlowCheckGetsNoSession(t *testing.T) {
	rename := "UPDATE accounts SET login='renamed' WHERE id='" + idA + "'"
	for name, changes := range map[string][]string{
		"new login": {rename},
		"new login, and B gets the old one with an equal password": {rename,
			"UPDATE accounts SET login='" + ownLogin + "' WHERE id='" + idB + "'"},
		"new password": {"UPDATE accounts SET hash='x' WHERE id='" + idA + "'"},
		"deleted":      {"DELETE FROM accounts WHERE id='" + idA + "'"},
	} {
		t.Run(name, func(t *testing.T) {
			s := accountSite(t)
			original := verifyPassword
			t.Cleanup(func() { verifyPassword = original })
			verifyPassword = func(hash, pw string) bool {
				for _, change := range changes {
					s.exec(t, change)
				}
				return original(hash, pw)
			}
			w := check(t, s.h, signInReq(ownLogin, password), http.StatusUnauthorized)
			contains(t, w.Body.String(), deniedAccount)
			if sessions := rowsOf(t, s.raw, "account_sessions"); len(sessions) != 0 || len(given(w)) != 0 {
				t.Error("sessions", sessions, "cookies", given(w))
			}
		})
	}
}

func TestSignOutEndsOnlyThisSession(t *testing.T) {
	s := accountSite(t)
	closed, other := signIn(t, s.h, ownLogin, rememberMe), signIn(t, s.h, ownLogin)
	w := check(t, s.h, post("/sign-out", nil, closed), http.StatusSeeOther)
	if c := given(w)[0]; c.Name != cookieName || c.Value != "" || c.MaxAge >= 0 {
		t.Error("the cookie stays", c)
	}
	if _, err := s.db.SignedIn(t.Context(), closed.Value, time.Now()); !errors.Is(err, sql.ErrNoRows) {
		t.Error("the session is open", err)
	}
	lacks(t, page(t, s.h, closed, "/"), ownLogin, "Sign out")
	contains(t, page(t, s.h, other, "/"), ownLogin)
	check(t, s.h, post("/sign-out", nil, nil), http.StatusSeeOther)
}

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
		"sign-in after a vehicle":  {signInReq(ownLogin, password), vehicle},
		"vehicle after a sign-in":  {openReq(testVIN, ""), person},
		"sign-in after a sign-in":  {signInReq(otherLogin, password), signIn(t, s.h, ownLogin)},
		"close after a sign-in":    {post("/close", nil, nil), signIn(t, s.h, ownLogin)},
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

func TestFailedSignInKeepsTheSessionOfTheBrowser(t *testing.T) {
	s := accountSite(t)
	for _, c := range []*http.Cookie{login(t, s.h, testVIN), signIn(t, s.h, otherLogin)} {
		req := signInReq(ownLogin, wrong)
		req.AddCookie(c)
		if w := check(t, s.h, req, http.StatusUnauthorized); len(given(w)) != 0 {
			t.Error("the cookie changed", given(w))
		}
		if _, err := s.db.SessionEnd(t.Context(), c.Value, time.Now()); err != nil {
			t.Error("the session ended", err)
		}
	}
}

func TestSignInFormIsSmall(t *testing.T) {
	s := accountSite(t)
	contains(t, page(t, s.h, &http.Cookie{Name: "x", Value: "x"}, signInPath), `name="remember"`, "shared device")
	check(t, s.h, signInReq(ownLogin, strings.Repeat("x", formLimit)), http.StatusBadRequest)
	contains(t, check(t, s.h, httptest.NewRequest("GET", "/", nil), http.StatusOK).Body.String(), `href="/sign-in"`)
}

// Until number 18 of the accounts, a release has only the access by VIN.
func TestAccountsAreInactive(t *testing.T) {
	s := accountSite(t)
	c := signIn(t, s.h, ownLogin)
	h := New(s.db, false)
	for _, req := range []*http.Request{visit(signInPath, c), signInReq(ownLogin, password),
		post("/sign-out", nil, c)} {
		check(t, h, req, http.StatusNotFound)
	}
	lacks(t, page(t, h, c, "/"), signInPath, ownLogin, "Sign")
	if _, err := s.db.SignedIn(t.Context(), c.Value, time.Now()); err != nil {
		t.Error("the inactive server ended the session", err)
	}
}
