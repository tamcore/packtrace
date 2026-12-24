package server

import (
	"net/http"
	"testing"
)

// adminRequests has a valid request for every route of an admin.
var adminRequests = map[string]func(*http.Cookie) *http.Request{
	"list": func(c *http.Cookie) *http.Request { return visit("/admin/accounts", c) },
}

func TestAdminRoutesNeedAnAdmin(t *testing.T) {
	s := accountSite(t)
	admin, user := signIn(t, s.h, otherLogin), signIn(t, s.h, ownLogin)
	missing := check(t, s.h, visit("/admin/nothing", user), http.StatusNotFound).Body.String()
	for name, prepare := range adminRequests {
		if got := check(t, s.h, prepare(user), http.StatusNotFound).Body.String(); got != missing {
			t.Errorf("%s: a user gets %q", name, got)
		}
		for _, c := range []*http.Cookie{login(t, s.h, testVIN), {Name: cookieName, Value: "x"}} {
			if got := check(t, s.h, prepare(c), http.StatusUnauthorized).Body.String(); got != signInAgain+"\n" {
				t.Errorf("%s without an account session: %q", name, got)
			}
		}
		if got := serve(s.h, prepare(admin)); got >= http.StatusBadRequest {
			t.Errorf("%s: an admin gets %d", name, got)
		}
	}
}
