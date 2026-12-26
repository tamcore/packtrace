package server

import (
	"net/http"
	"net/http/httptest"
	"slices"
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

// spent is a use that the server accepted.
type spent struct {
	webauthn.SessionData
	at time.Time
}

// Two people sign in without a pause for an hour. The time only moves forward, so that the server forgets a used
// challenge at its end and not before.
func TestUsedChallengesAreBounded(t *testing.T) {
	const windows = int(passkeyTime / failureWindow)
	a, start := newApp(nil, true, battery.Shipped), time.Now()
	var kept []spent // those before their end
	accepted, most := 0, 0
	for at := time.Duration(0); at < time.Hour; at += time.Second {
		now := start.Add(at)
		kept = slices.DeleteFunc(kept, func(o spent) bool { return !now.Before(o.Expires) })
		for _, passkey := range []string{"a", "b"} {
			c := webauthn.SessionData{Challenge: passkey + at.String(), Expires: now.Add(passkeyTime)}
			if a.spend(passkey, c, now) {
				kept, accepted = append(kept, spent{c, now}), accepted+1
			}
		}
		for _, o := range kept { // also the oldest one in its last second
			if a.ceremonies.use(o.SessionData, now) {
				t.Fatalf("a replay works %v after the use", now.Sub(o.at))
			}
		}
		most = max(most, len(a.ceremonies.used))
	}
	if accepted < 2*59*maxFailures || accepted > 2*60*maxFailures {
		t.Error("accepted", accepted)
	}
	if most < 2*(windows-1)*maxFailures || most > 2*(windows+1)*maxFailures {
		t.Error("kept", most)
	}
}

func TestUsedChallengeStaysUntilItsEnd(t *testing.T) {
	c, start := newCeremonies(), time.Now()
	first := webauthn.SessionData{Challenge: "first", Expires: start.Add(passkeyTime)}
	next := webauthn.SessionData{Challenge: "next", Expires: start.Add(2 * passkeyTime)}
	if !c.use(first, start) || !c.use(next, start.Add(time.Minute)) {
		t.Fatal("refused a new challenge")
	}
	if c.use(first, first.Expires.Add(-1)) || len(c.used) != 2 {
		t.Error("forgot a challenge before its end", len(c.used))
	}
	if c.use(first, first.Expires) || c.use(next, first.Expires.Add(time.Second)) || len(c.used) != 1 {
		t.Error("only the first one has ended", len(c.used))
	}
	last := webauthn.SessionData{Challenge: "last", Expires: start.Add(3 * passkeyTime)}
	if !c.use(last, next.Expires) || len(c.used) != 1 {
		t.Error("an ended challenge keeps memory", len(c.used))
	}
}

// Other passkeys sign in during each minute, as many as the counter allows and as often as possible.
func TestUsedChallengesOfChangingPasskeysAreBounded(t *testing.T) {
	const windows = int(passkeyTime / failureWindow)
	a, start := newApp(nil, true, battery.Shipped), time.Now()
	most := 0
	for minute := range 2 * windows {
		now := start.Add(time.Duration(minute) * (failureWindow + time.Second))
		accepted := 0
		for i := range (maxCounted + 10) * (maxFailures + 1) {
			passkey := strconv.Itoa(minute) + "-" + strconv.Itoa(i%(maxCounted+10))
			if a.spend(passkey, webauthn.SessionData{Challenge: passkey + "-" + strconv.Itoa(i),
				Expires: now.Add(passkeyTime)}, now) {
				accepted++
			}
		}
		if accepted != maxCounted*maxFailures {
			t.Fatal("accepted", accepted)
		}
		most = max(most, len(a.ceremonies.used))
	}
	if most != windows*maxCounted*maxFailures {
		t.Error("kept", most)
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
