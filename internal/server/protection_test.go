package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

const (
	isProtected = "<b>Password protected.</b>"
	isOpen      = "<b>Not protected.</b>"
	openAccess  = "anyone with the VIN and access to this server can see and add reports"
)

var (
	links     = regexp.MustCompile(`href="([^"]*)"`)
	safeLink  = regexp.MustCompile(`^(/|/trend|/tests/new|#[a-z-]+|/static/app\.css|https://[a-z./]+)$`)
	passwords = regexp.MustCompile(`(?s)<form action="/password".*?</form>`)
	secrets   = regexp.MustCompile(`<input[^>]* name="(?:password|current|new|repeat|code)"[^>]*>`)
)

// Two vehicles share the last four characters, so the status must follow the full VIN.
func TestHistoryShowsProtection(t *testing.T) {
	h, db := app(t)
	code := setupCode(t, db, testVIN)
	owner := enroll(t, h, testVIN, code, password, http.StatusSeeOther)
	guarded, unguarded := page(t, h, owner, "/"), page(t, h, login(t, h, siblingVIN), "/")
	const settings = `<a href="#vehicle-password">Vehicle password</a>`
	contains(t, guarded, isProtected, settings, `id="vehicle-password"`, openAccess, "setup code", "Close vehicle")
	contains(t, unguarded, isOpen, settings, `id="vehicle-password"`, openAccess, "setup code", "Close vehicle")
	lacks(t, guarded, isOpen)
	lacks(t, unguarded, isProtected, `action="/password"`)
	start := check(t, h, httptest.NewRequest("GET", "/", nil), http.StatusOK).Body.String()
	contains(t, start, openAccess, "setup code", "<details><summary>Set or reset a password</summary>")
	if n := len(secrets.FindAllString(start, -1)); n != 4 {
		t.Errorf("%d secret fields on the start page, want password, code, new and repeat", n)
	}
	for _, body := range []string{guarded, unguarded} {
		before, _, _ := strings.Cut(body, `id="saved"`)
		lacks(t, before, isProtected, isOpen, "setup code")
	}
	for name, body := range map[string]string{"guarded": guarded, "unguarded": unguarded, "public": start} {
		for _, m := range links.FindAllStringSubmatch(body, -1) {
			if !safeLink.MatchString(m[1]) {
				t.Errorf("%s: unexpected link %q", name, m[1])
			}
		}
		for _, s := range secrets.FindAllString(body, -1) {
			if !strings.Contains(s, `type="password"`) || strings.Contains(s, "value=") {
				t.Errorf("%s: %s is not masked and empty", name, s)
			}
		}
		lacks(t, body, code, password, testVIN, siblingVIN)
	}
}

func TestChangeAndRemovalAreSeparateForms(t *testing.T) {
	h, db := app(t)
	owner := enroll(t, h, testVIN, setupCode(t, db, testVIN), password, http.StatusSeeOther)
	forms := passwords.FindAllString(page(t, h, owner, "/"), -1)
	if len(forms) != 2 {
		t.Fatalf("%d password forms", len(forms))
	}
	contains(t, forms[0], `value="change"`, `name="current"`, `name="new"`, `name="repeat"`, `minlength="12"`)
	contains(t, forms[1], `value="remove"`, `name="current"`)
	lacks(t, forms[0], `value="remove"`)
	lacks(t, forms[1], `name="new"`, `name="repeat"`)
}

// The start page never states whether a vehicle has a password.
func TestStartPageKeepsStatusSecret(t *testing.T) {
	h, db := app(t)
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, http.StatusSeeOther)
	wrongCode := func(vin string) string {
		return check(t, h, enrollReq(vin, "AAAA-BBBB-CCCC-DDDD", password), http.StatusUnauthorized).Body.String()
	}
	guarded := wrongCode(testVIN)
	if guarded != wrongCode(siblingVIN) {
		t.Error("a wrong setup code discloses the status")
	}
	refused := check(t, h, openReq(testVIN, wrong), http.StatusUnauthorized).Body.String()
	if refused != guarded {
		t.Error("a wrong password and a wrong setup code must get the same page")
	}
	lacks(t, refused, isProtected, isOpen, testVIN, wrong)
}

func TestRejectedSetupEchoesNothing(t *testing.T) {
	h, db := app(t)
	issued := setupCode(t, db, testVIN)
	const guess = "QQQQ-RRRR-SSSS-TTTT"
	refuse := func(vin, code, repeat string, status int) {
		t.Helper()
		form := url.Values{fieldVIN: {vin}, fieldCode: {code}, fieldNew: {password}, fieldRepeat: {repeat}}
		body := check(t, h, post("/enroll", form, nil), status).Body.String()
		contains(t, body, `role="alert"`)
		for _, s := range []string{code, strings.ReplaceAll(code, "-", ""), password, wrong} {
			if strings.Contains(strings.ToUpper(body), strings.ToUpper(s)) {
				t.Errorf("the page for status %d repeats a submitted secret", status)
			}
		}
	}
	refuse("bad", issued, password, http.StatusBadRequest)
	refuse(testVIN, issued, wrong, http.StatusBadRequest)
	refuse(siblingVIN, issued, password, http.StatusUnauthorized)
	for range maxFailures {
		refuse(testVIN, guess, password, http.StatusUnauthorized)
	}
	refuse(testVIN, issued, password, http.StatusTooManyRequests)
}

func TestFailedPasswordFormEchoesNothing(t *testing.T) {
	h, db := app(t)
	owner := enroll(t, h, testVIN, setupCode(t, db, testVIN), password, http.StatusSeeOther)
	const typed = "synthetic canary value"
	form := url.Values{fieldCurrent: {password}, fieldNew: {typed}, fieldRepeat: {typed + "2"}}
	body := check(t, h, confirmForm(owner, "/password", form), http.StatusBadRequest).Body.String()
	contains(t, body, isProtected, `role="alert"`, "The new passwords do not match.")
	lacks(t, body, typed, password)
}
