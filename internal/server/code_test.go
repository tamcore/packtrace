package server

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

func codeReq(login, code, pw string) *http.Request {
	return post("/code", url.Values{fieldLogin: {login}, fieldCode: {code}, fieldNew: {pw}, fieldRepeat: {pw}}, nil)
}

func TestCodeSetsThePasswordOnce(t *testing.T) {
	s := accountSite(t)
	old := signIn(t, s.h, ownLogin, rememberMe)
	for id, login := range map[string]string{idC: noPassword, idA: ownLogin} {
		first, code := s.code(t, id), s.code(t, id)
		check(t, s.h, codeReq(login, first, nextPassword), http.StatusUnauthorized)
		check(t, s.h, codeReq(login, code, "short"), http.StatusBadRequest)
		w := check(t, s.h, codeReq(strings.ToUpper(login), strings.ToLower(code), nextPassword), http.StatusSeeOther)
		c := given(w)[0]
		if c.MaxAge != 0 || w.Header().Get("Location") != "/" {
			t.Error(c, w.Header())
		}
		contains(t, page(t, s.h, c, "/"), "signed in as "+login)
		check(t, s.h, codeReq(login, code, password), http.StatusUnauthorized)
		check(t, s.h, signInReq(login, nextPassword), http.StatusSeeOther)
	}
	lacks(t, page(t, s.h, old, "/"), ownLogin)
}

// A failure must not show whether the login exists or has a code, and must not cause the work of a hash.
func TestWrongCodesAreAlike(t *testing.T) {
	s := accountSite(t)
	code, hashes, original := s.code(t, idA), 0, hashPassword
	t.Cleanup(func() { hashPassword = original })
	hashPassword = func(pw string) string { hashes++; return original(pw) }
	body := check(t, s.h, codeReq(ownLogin, "AAAA-BBBB-CCCC-DDDD", nextPassword), http.StatusUnauthorized).Body.String()
	contains(t, body, deniedCode)
	for _, login := range []string{otherLogin, stranger, noPassword, "a\x00b", "\xff\xfe\xfd", ""} {
		if got := check(t, s.h, codeReq(login, code, nextPassword), http.StatusUnauthorized).Body.String(); got != body {
			t.Errorf("%q: another answer", login)
		}
	}
	if hashes != 0 {
		t.Error(hashes, "hashes for wrong codes")
	}
	for range maxFailures {
		check(t, s.h, codeReq("somebody", code, nextPassword), http.StatusUnauthorized)
	}
	for range maxFailures - 1 {
		check(t, s.h, codeReq(ownLogin, "x", nextPassword), http.StatusUnauthorized)
	}
	known := check(t, s.h, codeReq(ownLogin, code, nextPassword), http.StatusTooManyRequests).Body.String()
	if known != check(t, s.h, codeReq("somebody", code, nextPassword), http.StatusTooManyRequests).Body.String() {
		t.Error("the limit shows which login exists")
	}
	check(t, s.h, signInReq(ownLogin, password), http.StatusSeeOther)
	check(t, s.h, codeReq(noPassword, s.code(t, idC), nextPassword), http.StatusSeeOther)
}

// The code ends during the slow hash, and two requests use one code.
func TestCodeThatEndsDuringTheHashIsRefused(t *testing.T) {
	for name, change := range map[string]string{
		"used":          "DELETE FROM account_codes",
		"expired":       "UPDATE account_codes SET expires=1",
		"another login": "UPDATE accounts SET login='" + newName + "' WHERE id='" + idA + "'",
	} {
		t.Run(name, func(t *testing.T) {
			s := accountSite(t)
			code, original := s.code(t, idA), hashPassword
			t.Cleanup(func() { hashPassword = original })
			hashPassword = func(pw string) string { s.exec(t, change); return original(pw) }
			w := check(t, s.h, codeReq(ownLogin, code, nextPassword), http.StatusUnauthorized)
			contains(t, w.Body.String(), deniedCode)
			if len(given(w)) != 0 {
				t.Error("got a cookie")
			}
			login := ownLogin
			if name == "another login" {
				login = newName
			}
			check(t, s.h, signInReq(login, password), http.StatusSeeOther)
		})
	}
	s := accountSite(t)
	code := s.code(t, idA)
	var won atomic.Int32
	done := make(chan int, 4)
	for range cap(done) {
		go func() { done <- serve(s.h, codeReq(ownLogin, code, nextPassword)) }()
	}
	for _, status := range receive(t, done, cap(done), "answers") {
		if status == http.StatusSeeOther {
			won.Add(1)
		}
	}
	if won.Load() != 1 {
		t.Error(won.Load(), "requests used the code")
	}
}

func TestFullCodeCounterAnswersAlike(t *testing.T) {
	s := accountSite(t)
	code := s.code(t, idA)
	for i := range maxCounted {
		s.a.invites.reserve(strconv.Itoa(i), time.Now())
	}
	known := check(t, s.h, codeReq(ownLogin, code, nextPassword), http.StatusTooManyRequests).Body.String()
	if known != check(t, s.h, codeReq(stranger, code, nextPassword), http.StatusTooManyRequests).Body.String() {
		t.Error("a full counter shows which login exists")
	}
}

func TestPasswordLengthCountsCharacters(t *testing.T) {
	s := accountSite(t)
	long := strings.Repeat("密", store.MaxPassword)
	code := s.code(t, idA)
	check(t, s.h, codeReq(ownLogin, code, long+"密"), http.StatusBadRequest)
	check(t, s.h, codeReq(ownLogin, code, long), http.StatusSeeOther)
	check(t, s.h, signInReq(ownLogin, long), http.StatusSeeOther)
}
