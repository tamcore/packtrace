package server

import (
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

const (
	nextPassword = "another synthetic passphrase"
	fieldLogin   = "login"
	fieldBinding = "binding"
	newName      = "synthetic.renamed"

	pointBefore   = "before the request"
	pointReading  = "while reading the form"
	pointChecking = "during the slow check"
)

func ownReq(c *http.Cookie, path string, form url.Values) *http.Request {
	form.Set(fieldBinding, binding(visit("/", c)))
	return post(accountPath+path, form, c)
}

func passwordReq(c *http.Cookie, current string) *http.Request {
	return ownReq(c, "/password",
		url.Values{fieldCurrent: {current}, fieldNew: {nextPassword}, fieldRepeat: {nextPassword}})
}

func usernameReq(c *http.Cookie, current, login string) *http.Request {
	return ownReq(c, "/username", url.Values{fieldCurrent: {current}, fieldLogin: {login}})
}

// ownWrites has a valid request for every route that changes the account of the session.
var ownWrites = map[string]func(*http.Cookie) *http.Request{
	fieldPassword: func(c *http.Cookie) *http.Request { return passwordReq(c, password) },
	"username":    func(c *http.Cookie) *http.Request { return usernameReq(c, password, newName) },
	"sign-out":    func(c *http.Cookie) *http.Request { return ownReq(c, "/sign-out", url.Values{}) },
}

// token opens a session past the server, so that no counter changes.
func (s site) token(t *testing.T, login string) string {
	t.Helper()
	who, hash, err := s.db.AccountCredential(t.Context(), login)
	if err != nil {
		t.Fatal(err)
	}
	token, err := s.db.SignIn(t.Context(), who, hash, false, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// acting is a session with the checked hash of the present password.
func (s site) acting(t *testing.T, login string) store.Acting {
	t.Helper()
	_, hash, err := s.db.AccountCredential(t.Context(), login)
	if err != nil {
		t.Fatal(err)
	}
	return store.Acting{Token: s.token(t, login), Checked: hash}
}

func (s site) code(t *testing.T, id string) string {
	t.Helper()
	code, err := s.db.IssueAccountCode(t.Context(), s.acting(t, otherLogin), id, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func (s site) accounts(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, table := range []string{tableAccounts, "account_codes", "account_sessions"} {
		out[table] = rowsOf(t, s.raw, table)
	}
	return out
}

func TestOwnChangesWork(t *testing.T) {
	for name, prepare := range ownWrites {
		s := accountSite(t)
		c := signIn(t, s.h, ownLogin)
		before := s.accounts(t)
		check(t, s.h, prepare(c), http.StatusSeeOther)
		if reflect.DeepEqual(s.accounts(t), before) {
			t.Errorf("%s: nothing changed", name)
		}
	}
}

// The session ends before the request, while the server reads the form, or during the slow check.
func TestEndedSessionChangesNoAccount(t *testing.T) {
	for how := range accountEnds(t, site{}, nil) {
		for name, prepare := range ownWrites {
			for _, point := range []string{pointBefore, pointReading, pointChecking} {
				if point == pointChecking && name == "sign-out" {
					continue // it needs no password
				}
				t.Run(how+"/"+name+"/"+point, func(t *testing.T) {
					s := accountSite(t)
					c := signIn(t, s.h, ownLogin, rememberMe)
					var after map[string][]string
					end, req := accountEnds(t, s, c)[how], prepare(c)
					stop := func() {
						end()
						after = s.accounts(t)
					}
					switch point {
					case pointBefore:
						stop()
					case pointReading:
						req.Body = io.NopCloser(&trigger{req.Body, stop})
					case pointChecking:
						original := verifyPassword
						t.Cleanup(func() { verifyPassword = original })
						verifyPassword = func(hash, pw string) bool {
							defer stop()
							return original(hash, pw)
						}
					}
					w := check(t, s.h, req, http.StatusUnauthorized)
					if w.Body.String() != signInAgain+"\n" || len(given(w)) != 0 {
						t.Errorf("got %q and %v", w.Body, given(w))
					}
					if got := s.accounts(t); !reflect.DeepEqual(got, after) {
						t.Errorf("changed the account: %v\nwant %v", got, after)
					}
				})
			}
		}
	}
}

func TestFormOfAnotherSessionChangesNoAccount(t *testing.T) {
	s := accountSite(t)
	c, other := signIn(t, s.h, ownLogin), signIn(t, s.h, otherLogin)
	before := s.accounts(t)
	for name, prepare := range ownWrites {
		req := prepare(other)
		req.Header.Del("Cookie")
		req.AddCookie(c)
		contains(t, check(t, s.h, req, http.StatusConflict).Body.String(), "Another session was opened")
		check(t, s.h, post(accountPath+"/"+name, url.Values{fieldCurrent: {password}}, nil), http.StatusUnauthorized)
	}
	if !reflect.DeepEqual(s.accounts(t), before) {
		t.Error("something changed")
	}
}

func TestNewPasswordEndsAllOtherSessions(t *testing.T) {
	s := accountSite(t)
	c, second := signIn(t, s.h, ownLogin, rememberMe), signIn(t, s.h, ownLogin, rememberMe)
	other := signIn(t, s.h, otherLogin)
	code := s.code(t, idA)
	contains(t, page(t, s.h, c, accountPath), "signed in as "+ownLogin, "Sign out everywhere", "Change password")
	before := s.accounts(t)
	for _, bad := range []url.Values{{fieldNew: {"short"}, fieldRepeat: {"short"}},
		{fieldNew: {nextPassword}, fieldRepeat: {"typo"}}, {}} {
		bad.Set(fieldCurrent, password)
		contains(t, check(t, s.h, ownReq(c, "/password", bad), http.StatusBadRequest).Body.String(), `role="alert"`)
	}
	contains(t, check(t, s.h, passwordReq(c, wrong), http.StatusUnauthorized).Body.String(), deniedOwn)
	if !reflect.DeepEqual(s.accounts(t), before) {
		t.Fatal("a refused form changed something")
	}
	w := check(t, s.h, passwordReq(c, password), http.StatusSeeOther)
	fresh := given(w)[0]
	if fresh.Value == c.Value || fresh.MaxAge != 0 || !fresh.HttpOnly {
		t.Error("the new cookie:", fresh)
	}
	contains(t, page(t, s.h, fresh, w.Header().Get("Location")), "The password was changed", ownLogin)
	for _, ended := range []*http.Cookie{c, second} {
		lacks(t, page(t, s.h, ended, "/"), ownLogin)
	}
	contains(t, page(t, s.h, other, "/"), otherLogin)
	check(t, s.h, codeReq(ownLogin, code, password), http.StatusUnauthorized)
	check(t, s.h, signInReq(ownLogin, password), http.StatusUnauthorized)
	check(t, s.h, signInReq(ownLogin, nextPassword), http.StatusSeeOther)
}

func TestNewUsernameKeepsTheSessions(t *testing.T) {
	s := accountSite(t)
	c, second := signIn(t, s.h, ownLogin), signIn(t, s.h, ownLogin)
	before := s.accounts(t)
	for _, form := range []struct {
		current, login, msg string
		status              int
	}{
		{password, otherLogin, "Another account has this username", http.StatusConflict},
		{password, strings.ToUpper(otherLogin), "Another account has this username", http.StatusConflict},
		{password, "no login!", "Use 3 to 32", http.StatusBadRequest},
		{password, "", "Use 3 to 32", http.StatusBadRequest},
		{wrong, otherLogin, deniedOwn, http.StatusUnauthorized},
		{wrong, newName, deniedOwn, http.StatusUnauthorized},
		{wrong, "no login!", deniedOwn, http.StatusUnauthorized},
	} {
		body := check(t, s.h, usernameReq(c, form.current, form.login), form.status).Body.String()
		contains(t, body, form.msg, ownLogin)
	}
	if !reflect.DeepEqual(s.accounts(t), before) {
		t.Fatal("a refused form changed something")
	}
	w := check(t, s.h, usernameReq(c, password, strings.ToUpper(newName)), http.StatusSeeOther)
	contains(t, page(t, s.h, c, w.Header().Get("Location")), "The username was changed", "signed in as "+newName)
	contains(t, page(t, s.h, second, "/"), newName)
	check(t, s.h, signInReq(ownLogin, password), http.StatusUnauthorized)
	check(t, s.h, signInReq(newName, password), http.StatusSeeOther)
}

func TestSignOutEverywhereEndsAllSessions(t *testing.T) {
	s := accountSite(t)
	c, second, other := newClient(t, s.h), signIn(t, s.h, ownLogin, rememberMe), signIn(t, s.h, otherLogin)
	c.send(signInReq(ownLogin, password), http.StatusSeeOther)
	id, own := c.id(), c.cookies[cookieName]
	req := ownReq(own, "/sign-out", url.Values{})
	req.Header.Del("Cookie")
	c.send(req, http.StatusSeeOther)
	if c.cookies[cookieName] != nil || c.id() == id {
		t.Error("the browser keeps its session or its trace ID", c.cookies)
	}
	for _, ended := range []*http.Cookie{own, second} {
		lacks(t, page(t, s.h, ended, "/"), ownLogin)
	}
	contains(t, page(t, s.h, other, "/"), otherLogin)
	check(t, s.h, signInReq(ownLogin, password), http.StatusSeeOther)
}

// A stolen session must not try passwords without a limit. Both forms use the same counter.
func TestPresentPasswordIsLimitedPerAccount(t *testing.T) {
	s := accountSite(t)
	c, other := signIn(t, s.h, ownLogin), signIn(t, s.h, otherLogin)
	for i := range maxFailures {
		req := passwordReq(c, wrong)
		if i%2 == 0 {
			req = usernameReq(c, wrong, newName)
		}
		check(t, s.h, req, http.StatusUnauthorized)
	}
	second := &http.Cookie{Name: cookieName, Value: s.token(t, ownLogin)}
	for _, req := range []*http.Request{passwordReq(c, password), usernameReq(second, password, newName)} {
		contains(t, check(t, s.h, req, http.StatusTooManyRequests).Body.String(), busy)
	}
	check(t, s.h, usernameReq(other, password, newName), http.StatusSeeOther)
	check(t, s.h, signInReq(ownLogin, password), http.StatusSeeOther)
}

func TestAccountPageNeedsASession(t *testing.T) {
	s := accountSite(t)
	for _, c := range []*http.Cookie{{Name: cookieName, Value: "x"}, login(t, s.h, testVIN)} {
		w := check(t, s.h, visit(accountPath, c), http.StatusSeeOther)
		if to := w.Header().Get("Location"); to != signInAddress {
			t.Error("leads to", to)
		}
	}
	c := signIn(t, s.h, ownLogin)
	lacks(t, page(t, s.h, c, accountPath+"?saved=canary"), "canary", `role="status"><p>`)
}

func TestAccountChangesInTheLog(t *testing.T) {
	s := accountSite(t)
	code := s.code(t, idA)
	c := newClient(t, s.h)
	typed := "typed.login"
	send := func(what string, req *http.Request, status int, want [2]any) {
		t.Helper()
		req.Header.Del("Cookie")
		_, lines := c.send(req, status)
		if got := person(t, lines); got != want {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
		lacks(t, c.log.String(), code, strings.ReplaceAll(code, "-", ""), password, nextPassword, wrong, typed)
	}
	own := [2]any{idA, ownLogin}
	send("wrong code", codeReq(ownLogin, "x", nextPassword), 401, [2]any{})
	send("typed login", codeReq(typed, code, nextPassword), 401, [2]any{})
	send("code", codeReq(ownLogin, code, nextPassword), 303, own)
	bound := func(path string, form url.Values) *http.Request { return ownReq(c.cookies[cookieName], path, form) }
	send("wrong password", bound("/username", url.Values{fieldCurrent: {wrong}, fieldLogin: {typed}}), 401, own)
	send("new login", bound("/username", url.Values{fieldCurrent: {nextPassword}, fieldLogin: {newName}}), 303, own)
	send("page", fetch(accountPath+"?saved=username"), 200, [2]any{idA, newName})
}

// With accounts, nobody knows the kind of a session that has ended.
func TestTextForAnEndedSessionFitsBothKinds(t *testing.T) {
	s := accountSite(t)
	for name, c := range map[string]struct {
		h    http.Handler
		want string
	}{"with accounts": {s.h, "Sign in or open the vehicle again\n"}, "without": {New(s.db, false), endedAnswer}} {
		req := visit(reviewPath, &http.Cookie{Name: cookieName, Value: "x"})
		if got := check(t, c.h, req, http.StatusUnauthorized).Body.String(); got != c.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}
