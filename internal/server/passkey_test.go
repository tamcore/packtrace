package server

import (
	"bytes"
	"crypto/rand"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

const (
	keyStart, keySignIn = "/sign-in/passkey/options", "/sign-in/passkey"
	keyNew, keyAdd      = "/passkeys/options", "/passkeys"
	keyName             = "Synthetic phone"
	fieldResponse       = "response"
)

func keySite(t *testing.T) site {
	t.Helper()
	s := accountSite(t)
	keys, err := Passkeys(keyOrigin)
	if err != nil {
		t.Fatal(err)
	}
	s.a.keys = keys
	s.h = s.a.routes()
	return s
}

func keyForm(c *http.Cookie) url.Values {
	return url.Values{fieldName: {keyName}, fieldCurrent: {password}, fieldBinding: {binding(visit("/", c))}}
}

// offered starts an enrollment and returns the options and the cookie of the ceremony.
func (s site) offered(t *testing.T, c *http.Cookie) ([]byte, *http.Cookie) {
	t.Helper()
	w := check(t, s.h, ownReq(c, keyNew, keyForm(c)), http.StatusOK)
	return w.Body.Bytes(), cookieOf(t, w, passkeyCookie)
}

func added(c, ceremony *http.Cookie, answer string) *http.Request {
	r := ownReq(c, keyAdd, url.Values{fieldResponse: {answer}})
	r.AddCookie(ceremony)
	return r
}

func (s site) enroll(t *testing.T, c *http.Cookie) *device {
	t.Helper()
	d := newDevice(t)
	options, ceremony := s.offered(t, c)
	check(t, s.h, added(c, ceremony, d.create(t, options)), http.StatusSeeOther)
	return d
}

// challenged starts a sign-in with a passkey.
func (s site) challenged(t *testing.T) ([]byte, *http.Cookie) {
	t.Helper()
	w := check(t, s.h, post(keyStart, nil, nil), http.StatusOK)
	return w.Body.Bytes(), cookieOf(t, w, passkeyCookie)
}

func keyReq(ceremony *http.Cookie, answer string, more ...string) *http.Request {
	form := url.Values{fieldResponse: {answer}}
	for _, field := range more {
		form.Set(field, "yes")
	}
	return post(keySignIn, form, ceremony)
}

func (s site) with(t *testing.T, d *device, status int, more ...string) *http.Cookie {
	t.Helper()
	options, ceremony := s.challenged(t)
	w := check(t, s.h, keyReq(ceremony, d.get(t, options), more...), status)
	for _, c := range given(w) {
		if c.Name == cookieName {
			return c
		}
	}
	return nil
}

func TestTwoPasskeysSignInWithoutAUsername(t *testing.T) {
	s := keySite(t)
	c := signIn(t, s.h, ownLogin)
	first, second := s.enroll(t, c), s.enroll(t, c)
	if !slices.Equal(first.handle, second.handle) {
		t.Error("the handle of an account changed")
	}
	for field, want := range map[string]time.Duration{"": store.AccountTTL, rememberMe: store.RememberTTL} {
		for _, d := range []*device{first, second} {
			session := s.with(t, d, http.StatusSeeOther, field)
			contains(t, page(t, s.h, session, "/"), "signed in as "+ownLogin, "My reports")
			end, err := s.db.SessionEnd(t.Context(), session.Value, time.Now())
			if left := time.Until(end); err != nil || left > want || left < want-time.Minute {
				t.Errorf("%q: %v %v", field, left, err)
			}
		}
	}
	body := page(t, s.h, c, accountPath)
	contains(t, body, keyName, "Last used", "Passkeys <em>2</em>")
	lacks(t, body, raw64.EncodeToString(first.id), raw64.EncodeToString(first.handle))
	owner, err := s.db.PasskeyUser(t.Context(), first.id)
	if err != nil {
		t.Fatal(err)
	}
	revoke := "/passkeys/" + owner.Passkeys[0].ID + "/revoke"
	check(t, s.h, ownReq(c, revoke, url.Values{fieldCurrent: {wrong}}), http.StatusUnauthorized)
	s.with(t, first, http.StatusSeeOther)
	check(t, s.h, ownReq(c, revoke, url.Values{fieldCurrent: {password}}), http.StatusSeeOther)
	s.with(t, first, http.StatusUnauthorized)
	s.with(t, second, http.StatusSeeOther)
	signIn(t, s.h, ownLogin)
}

// Each case has one mistake, and all of them get the same answer.
func TestRefusedPasskeySignIns(t *testing.T) {
	s := keySite(t)
	c, other := signIn(t, s.h, ownLogin), signIn(t, s.h, otherLogin)
	stranger, second := newDevice(t), s.enroll(t, other)
	stranger.handle = make([]byte, handleLength)
	answers := make([]string, 0, 16)
	for name, spoil := range map[string]func(*device){
		"another port":       func(d *device) { d.origin = "https://" + keyHost },
		"another scheme":     func(d *device) { d.origin = "http://" + keyHost + ":8443" },
		"another site":       func(d *device) { d.origin = "https://example.test:8443" },
		"another key host":   func(d *device) { d.host = "example.test" },
		"another challenge":  func(d *device) { d.challenge = raw64.EncodeToString(make([]byte, 32)) },
		"another operation":  func(d *device) { d.kind = "webauthn.create" },
		"no presence":        func(d *device) { d.flags = userVerified },
		"no verification":    func(d *device) { d.flags = userPresent },
		"wrong signature":    func(d *device) { d.wrongSignature = true },
		"handle of another":  func(d *device) { d.handle = second.handle },
		"no handle":          func(d *device) { d.handle = nil },
		"key of another":     func(d *device) { d.id = second.id },
		"copied key":         func(d *device) { d.counter = 0 },
		"unknown credential": func(d *device) { *d = *stranger },
	} {
		d := s.enroll(t, c)
		s.with(t, d, http.StatusSeeOther)
		spoil(d)
		options, ceremony := s.challenged(t)
		w := check(t, s.h, keyReq(ceremony, d.get(t, options)), http.StatusUnauthorized)
		if len(given(w)) != 1 || given(w)[0].MaxAge >= 0 {
			t.Error(name, "got a session", given(w))
		}
		answers = append(answers, w.Body.String())
	}
	_, ceremony := s.challenged(t)
	answers = append(answers, check(t, s.h, keyReq(ceremony, "{}"), http.StatusUnauthorized).Body.String())
	contains(t, answers[0], "use your username and password", `action="/sign-in"`)
	if len(slices.Compact(slices.Sorted(slices.Values(answers)))) != 1 {
		t.Error("the answers differ")
	}
}

func TestAChallengeWorksOnce(t *testing.T) {
	s := keySite(t)
	d := s.enroll(t, signIn(t, s.h, ownLogin))
	options, ceremony := s.challenged(t)
	answer := d.get(t, options)
	codes, wait := make(chan int, 8), sync.WaitGroup{}
	for range cap(codes) {
		wait.Go(func() { codes <- serveTo(s.h, httptest.NewRecorder(), keyReq(ceremony, answer)) })
	}
	wait.Wait()
	close(codes)
	n := 0
	for code := range codes {
		if code == http.StatusSeeOther {
			n++
		}
	}
	if n != 1 {
		t.Error(n, "of the simultaneous answers got a session")
	}
	options, first := s.challenged(t)
	r := post(keyStart, nil, first) // the same browser starts again
	check(t, s.h, r, http.StatusOK)
	check(t, s.h, keyReq(first, d.get(t, options)), http.StatusUnauthorized)
	options, _ = s.challenged(t)
	_, foreign := s.challenged(t)
	check(t, s.h, keyReq(foreign, d.get(t, options)), http.StatusUnauthorized)
	check(t, s.h, post(keySignIn, url.Values{fieldResponse: {d.get(t, options)}}, nil), http.StatusUnauthorized)
}

func TestCeremoniesAreBounded(t *testing.T) {
	s, now := newCeremonies(), time.Now()
	for range maxCeremonies {
		if !s.put("", rand.Text(), ceremony{}, now) {
			t.Fatal("refused too early")
		}
	}
	if s.put("", rand.Text(), ceremony{}, now) || !s.put("", "own", ceremony{own: &enrollment{}}, now) {
		t.Error("sign-ins must leave places for accounts")
	}
	if _, ok := s.take("own", false, now); ok {
		t.Error("an enrollment answered a sign-in")
	}
	later := now.Add(passkeyTime)
	if !s.put("", "new", ceremony{}, later) || len(s.items) != 1 {
		t.Error("old ceremonies stay", len(s.items))
	}
	if _, ok := s.take("new", false, later.Add(passkeyTime)); ok {
		t.Error("an old ceremony works")
	}
}

func TestNoEnrollmentWithoutTheSamePassword(t *testing.T) {
	s := keySite(t)
	c := signIn(t, s.h, ownLogin)
	for status, form := range map[int]url.Values{http.StatusUnauthorized: {fieldCurrent: {wrong}, fieldName: {keyName}},
		http.StatusUnprocessableEntity: {fieldCurrent: {password}, fieldName: {" "}}} {
		if w := check(t, s.h, ownReq(c, keyNew, form), status); len(given(w)) != 0 {
			t.Error("started an enrollment", status)
		}
	}
	form := keyForm(c)
	form.Set(fieldBinding, "x")
	check(t, s.h, post(accountPath+keyNew, form, c), http.StatusConflict)
	check(t, s.h, post(accountPath+keyNew, form, nil), http.StatusUnauthorized)
	for name, spoil := range map[string]func(*device){
		"another site":    func(d *device) { d.origin = "https://example.test:8443" },
		"no verification": func(d *device) { d.flags = userPresent },
		"no presence":     func(d *device) { d.flags = userVerified },
		"a sign-in":       func(d *device) { d.kind = "webauthn.get" },
		"old challenge":   func(d *device) { d.challenge = raw64.EncodeToString(make([]byte, 32)) },
	} {
		d := newDevice(t)
		options, ceremony := s.offered(t, c)
		spoil(d)
		if code := serveTo(s.h, httptest.NewRecorder(), added(c, ceremony, d.create(t, options))); code != 422 {
			t.Error(name, code)
		}
	}
	contains(t, page(t, s.h, c, accountPath), "You have no passkey yet")
}

func TestDefaultPasswordCannotAddAPasskey(t *testing.T) {
	s := keySite(t)
	s.exec(t, "UPDATE accounts SET hash='"+store.HashPassword("admin")+"' WHERE id='"+idB+"'")
	c := &http.Cookie{Name: cookieName, Value: s.token(t, otherLogin)}
	form := keyForm(c)
	form.Set(fieldCurrent, "admin")
	contains(t, check(t, s.h, ownReq(c, keyNew, form), http.StatusForbidden).Body.String(), "default password")
}

// Something ends the access between the options and the answer of the device.
func TestStaleEnrollment(t *testing.T) {
	for name, end := range map[string]func(*testing.T, site, *http.Cookie) *http.Cookie{
		"signed out": func(t *testing.T, s site, c *http.Cookie) *http.Cookie {
			check(t, s.h, post("/sign-out", nil, c), http.StatusSeeOther)
			return c
		},
		"password changed": func(t *testing.T, s site, c *http.Cookie) *http.Cookie {
			return given(check(t, s.h, passwordReq(c, password), http.StatusSeeOther))[0]
		},
		"another account": func(t *testing.T, s site, _ *http.Cookie) *http.Cookie { return signIn(t, s.h, otherLogin) },
		"password behind the back": func(t *testing.T, s site, c *http.Cookie) *http.Cookie {
			s.exec(t, "UPDATE accounts SET hash='x' WHERE id='"+idA+"'")
			return c
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := keySite(t)
			c, d := signIn(t, s.h, ownLogin), newDevice(t)
			options, ceremony := s.offered(t, c)
			now := end(t, s, c)
			code := serveTo(s.h, httptest.NewRecorder(), added(now, ceremony, d.create(t, options)))
			if code != http.StatusUnauthorized && code != http.StatusConflict {
				t.Error(code)
			}
			s.with(t, d, http.StatusUnauthorized)
		})
	}
}

func TestServerWithoutAnOriginHasNoPasskeys(t *testing.T) {
	s := accountSite(t)
	c := signIn(t, s.h, ownLogin)
	for _, path := range []string{keyStart, keySignIn, accountPath + keyNew, accountPath + keyAdd,
		accountPath + keyAdd + "/x/revoke"} {
		check(t, s.h, post(path, nil, c), http.StatusNotFound)
	}
	lacks(t, page(t, s.h, c, accountPath)+page(t, s.h, &http.Cookie{Name: "x", Value: "x"}, "/"), "assk")
}

func TestPasskeyOrigins(t *testing.T) {
	for origin, want := range map[string]string{keyOrigin: keyHost, "https://a.example.test": "a.example.test",
		"https://localhost:8443": "localhost", "http://a.example.test": "", "https://a.example.test/": "",
		"https://A.example.test": "", "https://a.example.test:443": "", "https://192.0.2.1": "", "https://[::1]:8": "",
		"https://u@a.example.test": "", "https://a.example.test?x": "", "https://a.example.test.": "", "https://": "",
		"a.example.test": "", "https://a.example.test:": "", " https://a.example.test": ""} {
		keys, err := Passkeys(origin)
		if want == "" && err == nil || want != "" && (err != nil || keys.Config.RPID != want) {
			t.Errorf("%q: %v", origin, err)
		}
	}
}

func TestPasskeysAreNotInTheLog(t *testing.T) {
	s := keySite(t)
	var log bytes.Buffer
	s.h = AccessLog(slog.New(slog.NewJSONHandler(&log, nil)), s.h)
	d := s.enroll(t, signIn(t, s.h, ownLogin))
	options, ceremony := s.challenged(t)
	answer := d.get(t, options)
	check(t, s.h, keyReq(ceremony, answer), http.StatusSeeOther)
	s.with(t, d, http.StatusSeeOther)
	d.origin = "https://example.test"
	s.with(t, d, http.StatusUnauthorized)
	contains(t, log.String(), `"path":"/sign-in/passkey"`, `"username":"`+ownLogin+`"`)
	lacks(t, log.String(), raw64.EncodeToString(d.id), raw64.EncodeToString(d.handle), keyName, ceremony.Value,
		"clientData")
	if strings.Count(log.String(), `"username"`) != 5 {
		t.Error("a line has a wrong account", log.String())
	}
}

func TestRecoveryCodeRevokesPasskeysOnlyWhenUsed(t *testing.T) {
	s := keySite(t)
	d := s.enroll(t, signIn(t, s.h, ownLogin))
	code, err := s.db.IssueAccountCode(t.Context(), store.Acting{Token: s.token(t, otherLogin)}, idA, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s.with(t, d, http.StatusSeeOther)
	options, ceremony := s.challenged(t)
	answer := d.get(t, options)
	form := url.Values{fieldLogin: {ownLogin}, "code": {code}, fieldNew: {nextPassword}, fieldRepeat: {nextPassword}}
	check(t, s.h, post("/code", form, nil), http.StatusSeeOther)
	check(t, s.h, keyReq(ceremony, answer), http.StatusUnauthorized)
	s.with(t, d, http.StatusUnauthorized)
}

func TestPasskeyFollowsTheAccountAndNotTheName(t *testing.T) {
	s := keySite(t)
	c := signIn(t, s.h, ownLogin)
	d := s.enroll(t, c)
	check(t, s.h, usernameReq(c, password, newName), http.StatusSeeOther)
	contains(t, page(t, s.h, s.with(t, d, http.StatusSeeOther), "/"), "signed in as "+newName)
	admin := store.Acting{Token: s.token(t, otherLogin)}
	if err := s.db.DeleteAccount(t.Context(), admin.Token, idA, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.db.AddAccount(t.Context(), admin, newName, store.RoleUser, time.Now()); err != nil {
		t.Fatal(err)
	}
	before := contents(t, s.dir)
	s.with(t, d, http.StatusUnauthorized)
	if !reflect.DeepEqual(contents(t, s.dir), before) {
		t.Error("a refused passkey changed something")
	}
}

func TestOnlyTheOwnerRevokesAPasskey(t *testing.T) {
	s := keySite(t)
	c, other := signIn(t, s.h, ownLogin), signIn(t, s.h, otherLogin)
	d := s.enroll(t, c)
	owner, err := s.db.PasskeyUser(t.Context(), d.id)
	if err != nil {
		t.Fatal(err)
	}
	revoke, form := "/passkeys/"+owner.Passkeys[0].ID+"/revoke", url.Values{fieldCurrent: {password}}
	check(t, s.h, ownReq(other, revoke, form), http.StatusNotFound) // an admin has no right to it
	lacks(t, page(t, s.h, other, accountPath), keyName)
	for _, id := range []string{"x", raw64.EncodeToString(d.id), strings.Repeat("0", 48)} {
		check(t, s.h, ownReq(c, "/passkeys/"+id+"/revoke", form), http.StatusNotFound)
	}
	r := ownReq(c, revoke, form)
	check(t, s.h, post("/sign-out", nil, c), http.StatusSeeOther)
	check(t, s.h, r, http.StatusUnauthorized)
	s.with(t, d, http.StatusSeeOther)
}
