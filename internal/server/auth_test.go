package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

func post(path string, form url.Values, c *http.Cookie) *http.Request {
	r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if c != nil {
		r.AddCookie(c)
	}
	return r
}

func setupCode(t *testing.T, db *store.Store, vin string) string {
	t.Helper()
	v, _ := store.VehicleFor(vin)
	code, err := db.IssueSetupCode(t.Context(), v, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func enrollReq(vin, code, pw string) *http.Request {
	return post("/enroll", url.Values{fieldVIN: {vin}, fieldCode: {code}, fieldNew: {pw}, fieldRepeat: {pw}}, nil)
}

func openReq(vin, pw string) *http.Request {
	return post("/open", url.Values{fieldVIN: {vin}, fieldPassword: {pw}}, nil)
}

func enroll(t *testing.T, h http.Handler, vin, code, pw string, status int) *http.Cookie {
	t.Helper()
	w := check(t, h, enrollReq(vin, code, pw), status)
	if status != 303 {
		return nil
	}
	return given(w)[0]
}

func openWith(t *testing.T, h http.Handler, vin, pw string, status int) *http.Cookie {
	t.Helper()
	w := check(t, h, openReq(vin, pw), status)
	if status != 303 {
		return nil
	}
	return given(w)[0]
}

const (
	password     = "synthetic passphrase 1"
	wrong        = "wrong password"
	fieldNew     = "new"
	fieldVIN     = "vin"
	fieldCode    = "code"
	fieldCurrent = "current"
	fieldRepeat  = "repeat"
	fieldAction  = "action"
	fieldProfile = "profile"
	removeAction = "remove"
)

func TestProtectedVehicle(t *testing.T) {
	h, db := app(t)
	old := login(t, h, testVIN)
	raw, err := os.ReadFile("../../testdata/snapshot.txt")
	if err != nil {
		t.Fatal(err)
	}
	path := check(t, h, upload(t, old, string(raw)), 303).Header().Get("Location")
	sibling := "TEST0000000010001"
	neighbour := login(t, h, sibling)
	enroll(t, h, testVIN, "AAAA-BBBB-CCCC-DDDD", password, 401)
	enroll(t, h, testVIN, setupCode(t, db, sibling), password, 401)
	owner := enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	for _, p := range []string{"/", path, path + "/pdf", path + "/latest", path + "/latest/pdf"} {
		resp := check(t, h, visit(p, old), map[bool]int{true: 200, false: 404}[p == "/"])
		if p == "/" && strings.Contains(resp.Body.String(), "Saved reports") {
			t.Fatal("revoked session still shows history")
		}
		check(t, h, visit(p, owner), 200)
	}
	check(t, h, upload(t, old, string(raw)), 401)
	check(t, h, visit("/", neighbour), 200)
	check(t, h, visit(path, neighbour), 404)
	openWith(t, h, sibling, "", 303)
	openWith(t, h, testVIN, "", 401)
	body := check(t, h, openReq(testVIN, wrong), 401).Body
	if strings.Contains(body.String(), password) || !strings.Contains(body.String(), "role=\"alert\"") {
		t.Fatal("expected generic accessible failure")
	}
	check(t, h, visit(path, openWith(t, h, testVIN, password, 303)), 200)
}

func TestThrottle(t *testing.T) {
	h, db := app(t)
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	for range maxFailures {
		openWith(t, h, testVIN, wrong, 401)
	}
	openWith(t, h, testVIN, password, 429)
	openWith(t, h, "TEST0000000010001", "", 303)
	for range maxFailures {
		enroll(t, h, testVIN, "AAAA-BBBB-CCCC-DDDD", password, 401)
	}
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 429)
}

func TestChangePassword(t *testing.T) {
	h, db := app(t)
	unprotected := login(t, h, testVIN)
	check(t, h, confirmForm(unprotected, "/password", url.Values{fieldCurrent: {"x"}}), 409)
	check(t, h, post("/password", url.Values{}, nil), 401)
	owner := enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	other := openWith(t, h, testVIN, password, 303)
	if !strings.Contains(check(t, h, visit("/", owner), 200).Body.String(), "Change password") {
		t.Fatal("missing change form")
	}
	next := "another synthetic passphrase"
	change := url.Values{fieldCurrent: {wrong}, fieldNew: {next}, fieldRepeat: {next}}
	check(t, h, confirmForm(owner, "/password", change), 401)
	change.Set(fieldCurrent, password)
	change.Set("repeat", "typo")
	check(t, h, confirmForm(owner, "/password", change), 400)
	change.Set(fieldNew, "short")
	change.Set("repeat", "short")
	check(t, h, confirmForm(owner, "/password", change), 400)
	change.Set(fieldNew, next)
	change.Set("repeat", next)
	owner = given(check(t, h, confirmForm(owner, "/password", change), 303))[0]
	check(t, h, visit("/", owner), 200)
	if strings.Contains(check(t, h, visit("/", other), 200).Body.String(), "Saved reports") {
		t.Fatal("prior session survived password change")
	}
	openWith(t, h, testVIN, password, 401)
	remove := url.Values{fieldCurrent: {next}, fieldAction: {removeAction}}
	owner = given(check(t, h, confirmForm(owner, "/password", remove), 303))[0]
	check(t, h, visit("/", owner), 200)
	openWith(t, h, testVIN, "", 303)
}

// Two vehicles can have the same password, so the password alone does not show which one the form belongs to.
func TestPasswordFormOfAnotherVehicleChangesNothing(t *testing.T) {
	h, db := app(t)
	first := enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	second := enroll(t, h, siblingVIN, setupCode(t, db, siblingVIN), password, 303)
	forms := passwords.FindAllString(page(t, h, first, "/"), -1)
	if len(forms) != 2 {
		t.Fatal("password forms", len(forms))
	}
	for _, form := range forms {
		contains(t, form, `name="binding" value="`+binding(visit("/", first))+`"`)
	}
	for name, form := range map[string]url.Values{"change": change("another synthetic passphrase"),
		"remove": {fieldCurrent: {password}, fieldAction: {removeAction}}} {
		for _, bound := range []string{binding(visit("/", first)), ""} {
			form.Set("binding", bound)
			w := check(t, h, post("/password", form, second), http.StatusConflict)
			if !strings.Contains(w.Body.String(), "Vehicle changed") || len(given(w)) != 0 {
				t.Errorf("%s with %q: %s", name, bound, w.Body)
			}
		}
	}
	for _, vin := range []string{testVIN, siblingVIN} {
		openWith(t, h, vin, "", 401)
		openWith(t, h, vin, password, 303)
	}
	for _, c := range []*http.Cookie{first, second} {
		contains(t, page(t, h, c, "/"), "Password protected")
	}
}

func TestSecureCookie(t *testing.T) {
	db, err := openStore(t, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	c := login(t, New(db, true), testVIN)
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatal("cookie attributes", c)
	}
	if login(t, New(db, false), testVIN).Secure {
		t.Fatal("plain HTTP cookie marked Secure")
	}
}

func TestEnrollValidation(t *testing.T) {
	h, db := app(t)
	code := setupCode(t, db, testVIN)
	enroll(t, h, "bad", code, password, 400)
	enroll(t, h, testVIN, code, "short", 400)
	check(t, h, post("/enroll", url.Values{fieldVIN: {testVIN}, fieldCode: {code}, fieldNew: {password}}, nil), 400)
	enroll(t, h, testVIN, code, password, 303)
}

func TestEnrollRejectsWrongCodeBeforeHashing(t *testing.T) {
	h, db := app(t)
	setupCode(t, db, testVIN)
	calls := 0
	orig := hashPassword
	hashPassword = func(pw string) string { calls++; return orig(pw) }
	t.Cleanup(func() { hashPassword = orig })
	enroll(t, h, testVIN, "AAAA-BBBB-CCCC-DDDD", password, 401)
	enroll(t, h, "TEST0000000020002", "AAAA-BBBB-CCCC-DDDD", password, 401)
	if calls != 0 {
		t.Fatalf("hashed %d passwords for invalid setup codes", calls)
	}
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	if calls != 1 {
		t.Fatalf("want one hash for a valid code, got %d", calls)
	}
}

func TestSuccessResetsFailures(t *testing.T) {
	h, db := app(t)
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	for range maxFailures - 1 {
		openWith(t, h, testVIN, wrong, 401)
	}
	openWith(t, h, testVIN, password, 303)
	openWith(t, h, testVIN, wrong, 401)
	openWith(t, h, testVIN, password, 303)
}

func TestPasswordLengthCountsCharacters(t *testing.T) {
	h, db := app(t)
	long := strings.Repeat("密", store.MaxPassword)
	enroll(t, h, testVIN, setupCode(t, db, testVIN), long, 303)
	enroll(t, h, "TEST0000000030003", setupCode(t, db, "TEST0000000030003"), long+"密", 400)
}
