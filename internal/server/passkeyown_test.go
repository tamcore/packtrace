package server

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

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

func TestOnlyTheOwnerRevokesAPasskey(t *testing.T) {
	s := keySite(t)
	c, other := signIn(t, s.h, ownLogin), signIn(t, s.h, otherLogin)
	d := s.enroll(t, c)
	owner, err := s.db.PasskeyUser(t.Context(), d.id)
	if err != nil {
		t.Fatal(err)
	}
	id := owner.Passkeys[0].ID
	check(t, s.h, revokeReq(other, id, password), http.StatusNotFound) // an admin has no right to it
	lacks(t, page(t, s.h, other, accountPath), keyName)
	for _, bad := range []string{"", "x", raw64.EncodeToString(d.id), strings.Repeat("0", 48)} {
		check(t, s.h, revokeReq(c, bad, password), http.StatusNotFound)
	}
	r := revokeReq(c, id, password)
	check(t, s.h, post("/sign-out", nil, c), http.StatusSeeOther)
	check(t, s.h, r, http.StatusUnauthorized)
	s.with(t, d, http.StatusSeeOther)
}

func TestStoredPasskeyHasNoModel(t *testing.T) {
	s := keySite(t)
	d := newDevice(t)
	d.model = []byte("synthetic model!")
	c := signIn(t, s.h, ownLogin)
	options, ceremony := s.offered(t, c)
	check(t, s.h, added(c, ceremony, d.create(t, options)), http.StatusSeeOther)
	owner, err := s.db.PasskeyUser(t.Context(), d.id)
	if err != nil {
		t.Fatal(err)
	}
	lacks(t, owner.Passkeys[0].Credential, base64.StdEncoding.EncodeToString(d.model), "clientData")
	s.with(t, d, http.StatusSeeOther)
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

func TestPasskeyNames(t *testing.T) {
	s := keySite(t)
	c := signIn(t, s.h, ownLogin)
	for name, fits := range map[string]bool{"Pracovný kľúč": true, "Телефон": true, "手机 📱": true, "  Phone ": true,
		strings.Repeat("ž", 80): true, strings.Repeat("ž", 81): false, "": false, " \t ": false, "\x00": false,
		"a\nb": false, "a\u202eb": false, "a\xffb": false} {
		form := keyForm(c)
		form.Set(fieldName, name)
		if !fits {
			w := check(t, s.h, ownReq(c, keyNew, form), http.StatusUnprocessableEntity)
			contains(t, w.Body.String(), "passkey")
			lacks(t, w.Body.String(), "report")
			continue
		}
		w := check(t, s.h, ownReq(c, keyNew, form), http.StatusOK)
		answer := newDevice(t).create(t, w.Body.Bytes())
		check(t, s.h, added(c, cookieOf(t, w, passkeyCookie), answer), http.StatusSeeOther)
		contains(t, page(t, s.h, c, accountPath), "<summary>"+strings.TrimSpace(name)+"</summary>")
	}
}

// Another browser of the account starts later, so the first one must repeat the step.
func TestOneEnrollmentForEachAccount(t *testing.T) {
	s := keySite(t)
	first, second := signIn(t, s.h, ownLogin), signIn(t, s.h, ownLogin)
	options, ceremony := s.offered(t, first)
	next, last := s.offered(t, second)
	if n := len(s.a.ceremonies.enrolling); n != 1 {
		t.Error("enrollments of one account", n)
	}
	check(t, s.h, added(first, ceremony, newDevice(t).create(t, options)), http.StatusConflict)
	check(t, s.h, added(second, last, newDevice(t).create(t, next)), http.StatusSeeOther)
}
