package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
)

func post(path string, form url.Values, c *http.Cookie) *http.Request {
	r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if c != nil {
		r.AddCookie(c)
	}
	return r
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
)
