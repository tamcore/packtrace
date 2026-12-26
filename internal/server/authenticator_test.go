package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"testing"

	"github.com/go-webauthn/webauthn/protocol"
)

const (
	keyHost   = "packtrace.example.test"
	keyOrigin = "https://" + keyHost + ":8443"

	userPresent, userVerified, attested = 0x01, 0x04, 0x40
)

var raw64 = base64.RawURLEncoding

// device is a synthetic authenticator with one passkey. A test changes a field to break its next answer.
type device struct {
	key            *ecdsa.PrivateKey
	id, handle     []byte
	model          []byte // the AAGUID, or empty
	origin, host   string
	kind           string // of the client data, or empty for the right one
	flags          byte
	counter        uint32
	challenge      string // instead of the one in the options
	wrongSignature bool
}

func newDevice(t *testing.T) *device {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &device{key: key, id: []byte(rand.Text()), origin: keyOrigin, host: keyHost, flags: userPresent | userVerified}
}

func (d *device) client(kind, challenge string) []byte {
	if d.kind != "" {
		kind = d.kind
	}
	if d.challenge != "" {
		challenge = d.challenge
	}
	out, _ := json.Marshal(map[string]any{"type": kind, "challenge": challenge, "origin": d.origin, "crossOrigin": false})
	return out
}

func (d *device) data(more ...byte) []byte {
	sum := sha256.Sum256([]byte(d.host))
	flags := d.flags
	if len(more) > 0 {
		flags |= attested
	}
	return append(binary.BigEndian.AppendUint32(append(sum[:], flags), d.counter), more...)
}

// cborBytes and cborText encode a string of less than 65536 bytes.
func cborBytes(b []byte) []byte {
	return append(binary.BigEndian.AppendUint16([]byte{0x59}, uint16(len(b))), b...)
}

func cborText(s string) []byte { return append([]byte{0x60 + byte(len(s))}, s...) }

// create answers the options of an enrollment, like navigator.credentials.create.
func (d *device) create(t *testing.T, options []byte) string {
	t.Helper()
	var o protocol.CredentialCreation
	if err := json.Unmarshal(options, &o); err != nil {
		t.Fatal(err, string(options))
	}
	handle, _ := o.Response.User.ID.(string)
	var err error
	if d.handle, err = raw64.DecodeString(handle); err != nil || len(d.handle) != handleLength {
		t.Fatal("handle", handle, err)
	}
	public, err := d.key.PublicKey.Bytes() // 4, then the two coordinates
	if err != nil {
		t.Fatal(err)
	}
	cose := append([]byte{0xa5, 0x01, 0x02, 0x03, 0x26, 0x20, 0x01, 0x21}, cborBytes(public[1:33])...)
	cose = append(append(cose, 0x22), cborBytes(public[33:])...)
	var model [16]byte
	copy(model[:], d.model)
	more := append(model[:], 0, byte(len(d.id)))
	data := d.data(append(append(more, d.id...), cose...)...)
	object := append([]byte{0xa3}, append(cborText("fmt"), cborText("none")...)...)
	object = append(append(object, cborText("attStmt")...), 0xa0)
	object = append(append(object, cborText("authData")...), cborBytes(data)...)
	return d.answer(map[string]any{"attestationObject": raw64.EncodeToString(object),
		"clientDataJSON": raw64.EncodeToString(d.client("webauthn.create", o.Response.Challenge.String()))})
}

// get answers the options of a sign-in, like navigator.credentials.get.
func (d *device) get(t *testing.T, options []byte) string {
	t.Helper()
	var o protocol.CredentialAssertion
	if err := json.Unmarshal(options, &o); err != nil {
		t.Fatal(err, string(options))
	}
	if len(o.Response.AllowedCredentials) != 0 || o.Response.UserVerification != protocol.VerificationRequired ||
		o.Response.RelyingPartyID != keyHost {
		t.Errorf("options %+v", o.Response)
	}
	d.counter++
	client, data := d.client("webauthn.get", o.Response.Challenge.String()), d.data()
	hash := sha256.Sum256(client)
	signed := sha256.Sum256(append(data[:len(data):len(data)], hash[:]...))
	if d.wrongSignature {
		signed[0] ^= 1
	}
	signature, err := ecdsa.SignASN1(rand.Reader, d.key, signed[:])
	if err != nil {
		t.Fatal(err)
	}
	return d.answer(map[string]any{"authenticatorData": raw64.EncodeToString(data),
		"clientDataJSON": raw64.EncodeToString(client), "signature": raw64.EncodeToString(signature),
		"userHandle": raw64.EncodeToString(d.handle)})
}

func (d *device) answer(response map[string]any) string {
	id := raw64.EncodeToString(d.id)
	out, _ := json.Marshal(map[string]any{"id": id, "rawId": id, "type": "public-key", "response": response,
		"clientExtensionResults": map[string]any{}})
	return string(out)
}
