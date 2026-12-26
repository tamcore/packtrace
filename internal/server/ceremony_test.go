package server

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/tamcore/packtrace/internal/battery"
)

// No number of other sign-ins may end one that waits for its device, or keep memory.
func TestStartedSignInsDoNotBlockEachOther(t *testing.T) {
	s := keySite(t)
	d := s.enroll(t, signIn(t, s.h, ownLogin))
	options, ceremony := s.challenged(t)
	answer := d.get(t, options)
	for range 3000 {
		serveTo(s.h, httptest.NewRecorder(), post(keyStart, nil, nil))
	}
	if n := len(s.a.ceremonies.used) + len(s.a.ceremonies.enrolling); n != 0 {
		t.Error("started sign-ins keep memory", n)
	}
	stranger := newDevice(t)
	stranger.handle = d.handle
	s.with(t, stranger, http.StatusUnauthorized)
	if n := len(s.a.ceremonies.used); n != 0 {
		t.Error("an invented passkey keeps memory", n)
	}
	check(t, s.h, keyReq(ceremony, answer), http.StatusSeeOther)
}

func TestCookieOfASignIn(t *testing.T) {
	s, now := newCeremonies(), time.Now()
	data := webauthn.SessionData{Challenge: "synthetic", Expires: now.Add(passkeyTime)}
	cookie, err := s.seal(data)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := s.open(cookie, now); !ok || got.Challenge != data.Challenge {
		t.Error("refused the own cookie")
	}
	for name, open := range map[string]func() (webauthn.SessionData, bool){
		"too old":               func() (webauthn.SessionData, bool) { return s.open(cookie, data.Expires) },
		"after a restart":       func() (webauthn.SessionData, bool) { return newCeremonies().open(cookie, now) },
		"changed":               func() (webauthn.SessionData, bool) { return s.open("A"+cookie, now) },
		"without its signature": func() (webauthn.SessionData, bool) { return s.open(strings.Split(cookie, ".")[0], now) },
		"no text":               func() (webauthn.SessionData, bool) { return s.open("", now) },
	} {
		if _, ok := open(); ok {
			t.Error("accepted a cookie", name)
		}
	}
	if !s.use(data, now) || s.use(data, now) || s.use(data, data.Expires) {
		t.Error("a challenge works once and until its end")
	}
	next := webauthn.SessionData{Challenge: "next", Expires: now.Add(2 * passkeyTime)}
	if !s.use(next, data.Expires) || len(s.used) != 1 {
		t.Error("an old challenge keeps memory", len(s.used))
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
	for range maxFailures {
		s.with(t, other, http.StatusSeeOther)
	}
	s.with(t, other, http.StatusUnauthorized) // a success does not start the counter again
	if n := len(s.a.ceremonies.used); n != 2*maxFailures {
		t.Error("used challenges", n)
	}
	s.a.tries.fails[passkeyOf(t, s, other)] = window{maxFailures, time.Now().Add(-time.Second)}
	s.with(t, other, http.StatusSeeOther)
}

func passkeyOf(t *testing.T, s site, d *device) string {
	t.Helper()
	owner, err := s.db.PasskeyUser(t.Context(), d.id)
	if err != nil {
		t.Fatal(err)
	}
	return owner.Passkeys[0].ID
}

// Two people sign in without a pause for an hour. A replay stays refused until the end of its challenge.
func TestUsedChallengesAreBounded(t *testing.T) {
	const windows = int(passkeyTime/failureWindow) + 1
	a, start := newApp(nil, true, battery.Shipped), time.Now()
	accepted, most := 0, 0
	for at := time.Duration(0); at < time.Hour; at += time.Second {
		now := start.Add(at)
		for _, passkey := range []string{"a", "b"} {
			c := webauthn.SessionData{Challenge: passkey + at.String(), Expires: now.Add(passkeyTime)}
			if !a.spend(passkey, c, now) {
				continue
			}
			accepted++
			if a.ceremonies.use(c, now) || a.ceremonies.use(c, c.Expires.Add(-1)) {
				t.Fatal("a replay works")
			}
		}
		most = max(most, len(a.ceremonies.used))
	}
	if accepted < 2*59*maxFailures || accepted > 2*60*maxFailures || most > 2*windows*maxFailures {
		t.Error("accepted", accepted, "kept", most)
	}
}

func TestPasskeysThatCountAreBounded(t *testing.T) {
	a, now := newApp(nil, true, battery.Shipped), time.Now()
	for i := range maxCounted + 50 {
		c := webauthn.SessionData{Challenge: strconv.Itoa(i), Expires: now.Add(passkeyTime)}
		if a.spend(strconv.Itoa(i), c, now) != (i < maxCounted) {
			t.Fatal("limit at", i)
		}
	}
	if len(a.ceremonies.used) != maxCounted {
		t.Error("a refused attempt keeps memory", len(a.ceremonies.used))
	}
}
