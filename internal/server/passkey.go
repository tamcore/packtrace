package server

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

const (
	// passkeyCookie binds a ceremony to the browser that started it. It gives access to nothing else.
	passkeyCookie = "packtrace_passkey"
	passkeyTime   = 5 * time.Minute
	// passkeyForm fits the answer of an authenticator without an attestation.
	passkeyForm = 16 << 10
	// Ceremonies that wait at the same time.
	maxSignIns     = 1000
	maxEnrollments = 100

	fullCeremonies = "Too many people add a passkey now. Try again in a few minutes."
)

// ErrPasskeyOrigin refuses an origin that no browser sends, or that cannot have passkeys.
var ErrPasskeyOrigin = errors.New("the origin for passkeys needs the form https://name or https://name:port, with " +
	"the host name in lower case and without a path. It cannot be an IP address")

// Passkeys checks the passkeys of one origin. It does not use the host of a request.
func Passkeys(origin string) (*webauthn.WebAuthn, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || origin != "https://"+u.Host ||
		origin != strings.ToLower(origin) || u.Port() == "443" || strings.HasSuffix(u.Host, ":") ||
		strings.HasSuffix(u.Hostname(), ".") || net.ParseIP(u.Hostname()) != nil {
		return nil, ErrPasskeyOrigin
	}
	limit := webauthn.TimeoutConfig{Enforce: true, Timeout: passkeyTime, TimeoutUVD: passkeyTime}
	required := protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired,
		RequireResidentKey: new(true), UserVerification: protocol.VerificationRequired}
	return webauthn.New(&webauthn.Config{RPID: u.Hostname(), RPDisplayName: "Packtrace", RPOrigins: []string{origin},
		AttestationPreference: protocol.PreferNoAttestation, AuthenticatorSelection: required,
		Timeouts: webauthn.TimeoutsConfig{Login: limit, Registration: limit}})
}

// NewWithPasskeys is New for a server with an origin for passkeys. Without keys, both are the same.
func NewWithPasskeys(db *store.Store, secure bool, keys *webauthn.WebAuthn) http.Handler {
	a := newApp(db, secure, battery.Shipped)
	a.keys = keys
	return a.routes()
}

func (a appServer) passkeyRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /sign-in/passkey/options", a.passkeyChallenge)
	m.HandleFunc("POST /sign-in/passkey", a.passkeySignIn)
	m.HandleFunc("POST /account/passkeys/options", a.newPasskey)
	m.HandleFunc("POST /account/passkeys", a.addPasskey)
	m.HandleFunc("POST /account/passkeys/revoke", a.revokePasskey)
}

// ceremony is a challenge that waits for the answer of an authenticator.
type ceremony struct {
	webauthn.SessionData
	own   *enrollment // empty for a sign-in
	until time.Time
}

// ceremonies holds at most one ceremony for each browser. Each one can be used once.
// ponytail: in-memory state fits the documented single replica, like waiting. A restart discards it.
type ceremonies struct {
	mu    sync.Mutex
	items map[string]ceremony
}

func newCeremonies() *ceremonies { return &ceremonies{items: map[string]ceremony{}} }

// put replaces the ceremony old. Everybody can start a sign-in, so a new one takes the place of the oldest sign-in if
// too many wait. It reports false if too many accounts add a passkey.
func (s *ceremonies) put(old, key string, c ceremony, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, old)
	n, oldest := 0, ""
	for k, o := range s.items {
		switch {
		case !now.Before(o.until):
			delete(s.items, k)
		case (o.own != nil) == (c.own != nil):
			if n++; oldest == "" || o.until.Before(s.items[oldest].until) {
				oldest = k
			}
		}
	}
	switch {
	case c.own != nil && n >= maxEnrollments:
		return false
	case c.own == nil && n >= maxSignIns:
		delete(s.items, oldest)
	}
	c.until = now.Add(passkeyTime)
	s.items[key] = c
	return true
}

// take returns the ceremony and removes it, also if it is too old or of the other kind.
func (s *ceremonies) take(key string, own bool, now time.Time) (ceremony, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.items[key]
	delete(s.items, key)
	return c, ok && now.Before(c.until) && (c.own != nil) == own
}

// begin remembers the ceremony for this browser and sends the options to its script.
func (a appServer) begin(w http.ResponseWriter, r *http.Request, c ceremony, options any) {
	old, key := "", rand.Text()
	if o, err := r.Cookie(passkeyCookie); err == nil {
		old = o.Value
	}
	if !a.ceremonies.put(old, key, c, time.Now()) {
		note(r.Context(), overloadPasskeys, "")
		http.Error(w, fullCeremonies, http.StatusServiceUnavailable)
		return
	}
	data, err := json.Marshal(options)
	if err != nil {
		fail(w, r, passkeyOptions, "Cannot start with a passkey", err)
		return
	}
	a.setCookie(w, r, passkeyCookie, key, int(passkeyTime.Seconds()))
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

// answered returns the ceremony of this browser, which nobody can use again.
func (a appServer) answered(w http.ResponseWriter, r *http.Request, own bool) (ceremony, bool) {
	o, err := r.Cookie(passkeyCookie)
	if err != nil {
		return ceremony{}, false
	}
	a.setCookie(w, r, passkeyCookie, "", -1)
	return a.ceremonies.take(o.Value, own, time.Now())
}

// keyUser is an account for the package webauthn.
type keyUser struct {
	store.PasskeyOwner
	list webauthn.Credentials
}

func keyUserOf(o store.PasskeyOwner) (keyUser, error) {
	u := keyUser{o, make(webauthn.Credentials, len(o.Passkeys))}
	for i, p := range o.Passkeys {
		if err := json.Unmarshal([]byte(p.Credential), &u.list[i]); err != nil {
			return u, errors.New("unreadable passkey")
		}
	}
	return u, nil
}

func (u keyUser) WebAuthnID() []byte                         { return u.Handle }
func (u keyUser) WebAuthnName() string                       { return u.Login }
func (u keyUser) WebAuthnDisplayName() string                { return u.Login }
func (u keyUser) WebAuthnCredentials() []webauthn.Credential { return u.list }

// kept returns what a later sign-in needs. The attestation and the AAGUID can identify the model of the device.
func kept(c *webauthn.Credential) (string, error) {
	k := *c
	k.Attestation, k.Authenticator.AAGUID = webauthn.CredentialAttestation{}, nil
	data, err := json.Marshal(k)
	return string(data), err
}
