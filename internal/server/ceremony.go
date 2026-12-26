package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

// ceremonies keeps the challenges for passkeys. Everybody can start a sign-in, so the browser keeps its challenge in a
// signed cookie, and the server only knows the used ones. No number of started sign-ins can block another one.
// ponytail: in-memory state fits the documented single replica, like waiting. A restart ends all ceremonies.
type ceremonies struct {
	key       [32]byte
	mu        sync.Mutex
	used      map[string]time.Time  // challenges of sign-ins until their end
	swept     time.Time             // the last search for ended ones in used
	enrolling map[string]enrollment // at most one for each account, by its ID
}

// enrollment is what the session proved before the device made a key.
type enrollment struct {
	webauthn.SessionData
	user                          keyUser
	token, binding, checked, name string
}

func newCeremonies() *ceremonies {
	c := &ceremonies{used: map[string]time.Time{}, enrolling: map[string]enrollment{}}
	rand.Read(c.key[:])
	return c
}

func (c *ceremonies) sign(text string) string {
	mac := hmac.New(sha256.New, c.key[:])
	mac.Write([]byte("passkey sign-in:" + text))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// seal returns the challenge of a sign-in for the cookie of its browser.
func (c *ceremonies) seal(s webauthn.SessionData) (string, error) {
	data, err := json.Marshal(s)
	text := base64.RawURLEncoding.EncodeToString(data)
	return text + "." + c.sign(text), err
}

// open returns the challenge in a cookie from seal while it is valid. The package webauthn checks its end again.
func (c *ceremonies) open(cookie string, now time.Time) (webauthn.SessionData, bool) {
	var s webauthn.SessionData
	text, mac, _ := strings.Cut(cookie, ".")
	if !hmac.Equal([]byte(mac), []byte(c.sign(text))) {
		return s, false
	}
	data, err := base64.RawURLEncoding.DecodeString(text)
	return s, err == nil && json.Unmarshal(data, &s) == nil && now.Before(s.Expires)
}

// use reports true only for the first use of the challenge.
func (c *ceremonies) use(s webauthn.SessionData, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now.Sub(c.swept) >= time.Second { // a search for each use would cost too much with many
		maps.DeleteFunc(c.used, func(_ string, end time.Time) bool { return !now.Before(end) })
		c.swept = now
	}
	if _, used := c.used[s.Challenge]; used || !now.Before(s.Expires) {
		return false
	}
	c.used[s.Challenge] = s.Expires
	return true
}

// enroll replaces the earlier enrollment of the account.
func (c *ceremonies) enroll(e enrollment, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for account, o := range c.enrolling {
		if !now.Before(o.Expires) {
			delete(c.enrolling, account)
		}
	}
	c.enrolling[e.user.ID] = e
}

// enrolled returns the enrollment with this token and removes it.
func (c *ceremonies) enrolled(account, token string, now time.Time) (enrollment, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.enrolling[account]
	if !ok || e.token != token {
		return enrollment{}, false
	}
	delete(c.enrolling, account)
	return e, now.Before(e.Expires)
}
