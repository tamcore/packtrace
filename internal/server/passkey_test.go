package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

const (
	keyStart, keySignIn = "/sign-in/passkey/options", "/sign-in/passkey"
	keyNew, keyAdd      = "/passkeys/options", "/passkeys"
	keyRevoke           = "/passkeys/revoke"
	keyName             = "Synthetic phone"
	fieldResponse       = "response"
)

var reportLink = regexp.MustCompile(`href="/reports/[0-9a-f-]{36}"`)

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

func revokeReq(c *http.Cookie, id, current string) *http.Request {
	return ownReq(c, keyRevoke, url.Values{"id": {id}, fieldCurrent: {current}})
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
	id := owner.Passkeys[0].ID
	check(t, s.h, revokeReq(c, id, wrong), http.StatusUnauthorized)
	s.with(t, first, http.StatusSeeOther)
	check(t, s.h, revokeReq(c, id, password), http.StatusSeeOther)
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
	for i := range maxSignIns + 5 {
		if !s.put("", strconv.Itoa(i), ceremony{}, now.Add(time.Duration(i))) {
			t.Fatal("refused a sign-in")
		}
	}
	for i := range maxEnrollments {
		if !s.put("", "own"+strconv.Itoa(i), ceremony{own: &enrollment{}}, now) {
			t.Fatal("refused an account")
		}
	}
	if s.put("", "one more", ceremony{own: &enrollment{}}, now) || len(s.items) != maxSignIns+maxEnrollments {
		t.Error("no limit", len(s.items))
	}
	_, first := s.items["4"]
	if _, next := s.items["5"]; first || !next {
		t.Error("a new sign-in must replace the oldest one")
	}
	if _, ok := s.take("own0", false, now); ok {
		t.Error("an enrollment answered a sign-in")
	}
	later := now.Add(2 * passkeyTime)
	if !s.put("", "new", ceremony{}, later) || len(s.items) != 1 {
		t.Error("old ceremonies stay", len(s.items))
	}
	if _, ok := s.take("new", false, later.Add(passkeyTime)); ok {
		t.Error("an old ceremony works")
	}
}

func TestAttemptsWithOnePasskeyAreLimited(t *testing.T) {
	s := keySite(t)
	c := signIn(t, s.h, ownLogin)
	d, other, unknown := s.enroll(t, c), s.enroll(t, c), newDevice(t)
	unknown.handle = d.handle
	d.wrongSignature = true
	for range maxFailures {
		s.with(t, d, http.StatusUnauthorized)
		s.with(t, unknown, http.StatusUnauthorized)
	}
	if n := len(s.a.tries.fails); n != 1 {
		t.Error("an invented passkey counts", n)
	}
	d.wrongSignature = false
	s.with(t, d, http.StatusUnauthorized) // the same answer as before
	s.with(t, other, http.StatusSeeOther)
}

func TestServerWithoutAnOriginHasNoPasskeys(t *testing.T) {
	s := accountSite(t)
	c := signIn(t, s.h, ownLogin)
	for _, path := range []string{keyStart, keySignIn, accountPath + keyNew, accountPath + keyAdd,
		accountPath + keyRevoke} {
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
	c := signIn(t, s.h, ownLogin)
	d := s.enroll(t, c)
	options, ceremony := s.challenged(t)
	check(t, s.h, keyReq(ceremony, d.get(t, options)), http.StatusSeeOther)
	owner, err := s.db.PasskeyUser(t.Context(), d.id)
	if err != nil {
		t.Fatal(err)
	}
	const canary = "canary"
	id := owner.Passkeys[0].ID
	for _, r := range []*http.Request{revokeReq(c, canary, password), revokeReq(c, id, wrong), revokeReq(c, id, password),
		revokeReq(c, id, password)} {
		r.Header.Set("Referer", "https://"+keyHost+accountPath)
		serveTo(s.h, httptest.NewRecorder(), r)
	}
	s.with(t, d, http.StatusUnauthorized)
	contains(t, log.String(), `"path":"/sign-in/passkey"`, `"path":"/account/passkeys/revoke"`,
		`"username":"`+ownLogin+`"`)
	lacks(t, log.String(), raw64.EncodeToString(d.id), raw64.EncodeToString(d.handle), id, canary, keyName,
		ceremony.Value, "clientData")
	text := log.String()
	if strings.Count(text, `"username"`) != 8 || strings.Contains(text[strings.LastIndex(text, "{"):], "username") {
		t.Error("a line has a wrong account", text)
	}
}

// The session of a passkey sees what every session of its account sees.
func TestPasskeySessionIsIsolated(t *testing.T) {
	s := keySite(t)
	a, b := signIn(t, s.h, ownLogin), signIn(t, s.h, otherLogin)
	d := s.enroll(t, b)
	s.exec(t, "UPDATE accounts SET role='user'")
	reports := map[*http.Cookie]string{a: "", b: ""}
	for c := range reports {
		check(t, s.h, dropped(t, nativeFor(t, testVIN).BRC(), c), http.StatusSeeOther)
		found := reportLink.FindString(page(t, s.h, c, "/"))
		reports[c] = strings.TrimSuffix(strings.TrimPrefix(found, `href="`), `"`)
	}
	guest := published(t, s.h, native(t).BRC())
	id, err := s.db.Linked(t.Context(), strings.TrimPrefix(guest, linkPath))
	if err != nil {
		t.Fatal(err)
	}
	c := s.with(t, d, http.StatusSeeOther)
	check(t, s.h, visit(reports[b], c), http.StatusOK)
	for _, path := range []string{reports[a], "/reports/" + id, "/admin/reports", "/admin/reports/" + id} {
		check(t, s.h, visit(path, c), http.StatusNotFound)
	}
	lacks(t, page(t, s.h, c, "/"), reports[a], id)
}
