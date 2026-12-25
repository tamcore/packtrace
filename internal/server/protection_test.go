package server

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

var secrets = regexp.MustCompile(`<input[^>]* name="(?:password|current|new|repeat|code)"[^>]*>`)

func TestSecretFieldsAreMaskedAndEmpty(t *testing.T) {
	s := accountSite(t)
	c, visitor := signIn(t, s.h, ownLogin), &http.Cookie{Name: "x", Value: "x"}
	for path, want := range map[string]int{"/": 1, signInAddress: 1, "/code": 3, accountPath: 4} {
		who := visitor
		if path == accountPath {
			who = c
		}
		fields := secrets.FindAllString(page(t, s.h, who, path), -1)
		if len(fields) != want {
			t.Errorf("%s: %d secret fields, want %d", path, len(fields), want)
		}
		for _, field := range fields {
			if !strings.Contains(field, `type="password"`) || strings.Contains(field, "value=") {
				t.Errorf("%s: %s is not masked and empty", path, field)
			}
		}
	}
}

func TestRefusedFormRepeatsNoSecret(t *testing.T) {
	const typed = "synthetic canary value"
	s := accountSite(t)
	c, code := signIn(t, s.h, ownLogin), s.code(t, idA)
	form := url.Values{fieldCurrent: {password}, fieldNew: {typed}, fieldRepeat: {typed + "2"}}
	with := codeReq(ownLogin, code, typed+"3")
	with.Body = post("/code", url.Values{fieldLogin: {ownLogin}, fieldCode: {code}, fieldNew: {typed},
		fieldRepeat: {typed + "2"}}, nil).Body
	for status, reqs := range map[int][]*http.Request{
		http.StatusBadRequest:   {ownReq(c, "/password", form), with},
		http.StatusUnauthorized: {signInReq(ownLogin, typed), codeReq(ownLogin, "QQQQ-RRRR-SSSS-TTTT", typed)},
	} {
		for _, r := range reqs {
			body := check(t, s.h, r, status).Body.String()
			contains(t, body, `role="alert"`)
			lacks(t, body, typed, password, code, "QQQQ")
		}
	}
}
