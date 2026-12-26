package server

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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
	passkeyForm    = 16 << 10
	maxPasskeyName = 80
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

// NewWithPasskeys is New for a server with an origin for passkeys. The origin has HTTPS, so all cookies are Secure,
// also behind a TLS terminator. Without keys, both are the same.
func NewWithPasskeys(db *store.Store, secure bool, keys *webauthn.WebAuthn) http.Handler {
	a := newApp(db, secure || keys != nil, battery.Shipped)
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

// begin gives the browser its cookie for the ceremony and sends the options to the script.
func (a appServer) begin(w http.ResponseWriter, r *http.Request, cookie string, options any, err error) {
	var data []byte
	if err == nil {
		data, err = json.Marshal(options)
	}
	if err != nil {
		fail(w, r, passkeyOptions, "Cannot start with a passkey", err)
		return
	}
	a.setCookie(w, r, passkeyCookie, cookie, int(passkeyTime.Seconds()))
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

// answered returns the cookie of the ceremony and removes it from the browser.
func (a appServer) answered(w http.ResponseWriter, r *http.Request) string {
	c, err := r.Cookie(passkeyCookie)
	if err != nil {
		return ""
	}
	a.setCookie(w, r, passkeyCookie, "", -1)
	return c.Value
}

// passkeyName trims the name of a passkey. The message says what is wrong with it. No PDF shows it, so it can have the
// letters of every language.
func passkeyName(s string) (name, msg string) {
	name = strings.TrimSpace(s)
	switch hidden := func(r rune) bool { return !unicode.IsPrint(r) }; {
	case name == "":
		return "", "Enter a name for the passkey, for example the device."
	case utf8.RuneCountInString(name) > maxPasskeyName:
		return "", "Use at most 80 characters for the name of the passkey."
	case !utf8.ValidString(name) || strings.ContainsFunc(name, hidden):
		return "", "Use only visible characters in the name of the passkey."
	}
	return name, ""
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
