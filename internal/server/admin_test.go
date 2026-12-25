package server

import (
	"io"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

const (
	pathA     = accountsPath + "/" + idA
	fieldRole = "role"
	addedName = "synthetic.added"

	doList   = "list the accounts"
	doShow   = "show an account"
	doAsk    = "ask before the deletion"
	doAdd    = "add an account"
	doCode   = "issue a code"
	doRename = "rename an account"
	doRole   = "change a role"
	doDelete = "delete an account"
)

var shownCode = regexp.MustCompile(`<code>([A-Z2-7]{4}(?:-[A-Z2-7]{4}){3})</code>`)

func adminReq(c *http.Cookie, path string, form url.Values) *http.Request {
	form.Set(fieldBinding, binding(visit("/", c)))
	return post(path, form, c)
}

func roleReq(c *http.Cookie, id, role string) *http.Request {
	return adminReq(c, accountsPath+"/"+id+"/role", url.Values{fieldRole: {role}, fieldCurrent: {password}})
}

// adminRequests has a valid request for every route of an admin.
var adminRequests = map[string]func(*http.Cookie) *http.Request{
	doList: func(c *http.Cookie) *http.Request { return visit(accountsPath, c) },
	doShow: func(c *http.Cookie) *http.Request { return visit(pathA, c) },
	doAsk:  func(c *http.Cookie) *http.Request { return visit(pathA+"/delete", c) },
	doAdd: func(c *http.Cookie) *http.Request {
		return adminReq(c, accountsPath, url.Values{fieldLogin: {addedName}, fieldRole: {store.RoleUser}})
	},
	doCode: func(c *http.Cookie) *http.Request { return adminReq(c, pathA+"/code", url.Values{}) },
	doRename: func(c *http.Cookie) *http.Request {
		return adminReq(c, pathA+"/username", url.Values{fieldLogin: {newName}})
	},
	doRole:   func(c *http.Cookie) *http.Request { return roleReq(c, idA, store.RoleAdmin) },
	doDelete: func(c *http.Cookie) *http.Request { return adminReq(c, pathA+"/delete", url.Values{}) },
}

func reads(name string) bool { return name == doList || name == doShow || name == doAsk }

func TestAdminRoutesNeedAnAdmin(t *testing.T) {
	t.Parallel()
	s := accountSite(t)
	user, vehicle := signIn(t, s.h, ownLogin), login(t, s.h, testVIN)
	missing := check(t, s.h, visit("/admin/nothing", user), http.StatusNotFound).Body.String()
	before := s.accounts(t)
	for name, prepare := range adminRequests {
		if got := check(t, s.h, prepare(user), http.StatusNotFound).Body.String(); got != missing {
			t.Errorf("%s: a user gets %q", name, got)
		}
		for _, c := range []*http.Cookie{vehicle, {Name: cookieName, Value: "x"}} {
			if got := check(t, s.h, prepare(c), http.StatusUnauthorized).Body.String(); got != signInAgain+"\n" {
				t.Errorf("%s without an account session: %q", name, got)
			}
		}
	}
	if !reflect.DeepEqual(s.accounts(t), before) {
		t.Error("a user changed an account")
	}
	for name, prepare := range adminRequests {
		s := accountSite(t)
		admin := signIn(t, s.h, otherLogin)
		before := s.accounts(t)
		if got := serve(s.h, prepare(admin)); got >= http.StatusBadRequest {
			t.Errorf("%s: an admin gets %d", name, got)
		}
		if reflect.DeepEqual(s.accounts(t), before) != reads(name) {
			t.Errorf("%s: the accounts changed, or nothing did", name)
		}
	}
	lacks(t, page(t, s.h, user, "/"), accountsPath)
}

// The admin loses the session or the role before the request, while the server reads the form, or before the answer.
func TestFormerAdminChangesAndSeesNothing(t *testing.T) {
	t.Parallel()
	ends := func(t *testing.T, s site, c *http.Cookie) map[string]func() error {
		return map[string]func() error{
			signedOut: func() error { return s.db.SignOut(t.Context(), c.Value) },
			"lost role": func() error {
				return s.db.SetRole(t.Context(), s.acting(t, ownLogin), idB, store.RoleUser, time.Now())
			},
			"deletion": func() error { return s.db.DeleteAccount(t.Context(), s.token(t, ownLogin), idB, time.Now()) },
		}
	}
	for how := range ends(t, site{}, nil) {
		for name, prepare := range adminRequests {
			for _, point := range []string{pointBefore, pointReading} {
				t.Run(how+"/"+name+"/"+point, func(t *testing.T) {
					s := accountSite(t)
					s.exec(t, "UPDATE accounts SET role='admin' WHERE id='"+idA+"'")
					c := signIn(t, s.h, otherLogin)
					var after map[string][]string
					end, req := ends(t, s, c)[how], prepare(c)
					stop := func() {
						if err := end(); err != nil {
							t.Error(err)
						}
						after = s.accounts(t)
					}
					switch {
					case point == pointBefore:
						stop()
					case reads(name):
						req = req.WithContext(&afterCheck{req.Context(), stop})
					default:
						req.Body = io.NopCloser(&trigger{req.Body, stop})
					}
					if w := check(t, s.h, req, http.StatusUnauthorized); w.Body.String() != signInAgain+"\n" {
						t.Errorf("got %q", w.Body)
					}
					if got := s.accounts(t); !reflect.DeepEqual(got, after) {
						t.Errorf("changed an account: %v\nwant %v", got, after)
					}
				})
			}
		}
	}
}

func TestAdminAddsAnAccount(t *testing.T) {
	s := accountSite(t)
	admin := signIn(t, s.h, otherLogin)
	add := func(login, role string, status int) string {
		t.Helper()
		form := url.Values{fieldLogin: {login}, fieldRole: {role}, fieldCurrent: {password}}
		return check(t, s.h, adminReq(admin, accountsPath, form), status).Body.String()
	}
	for login, role := range map[string]string{strings.ToUpper(addedName): store.RoleUser,
		"second.admin": store.RoleAdmin} {
		body, login := add(login, role, http.StatusOK), strings.ToLower(login)
		code := shownCode.FindStringSubmatch(body)
		if code == nil {
			t.Fatal("no code", body)
		}
		contains(t, body, "One-time code for "+login, "Code open until")
		lacks(t, page(t, s.h, admin, accountsPath), code[1])
		c := given(check(t, s.h, codeReq(login, code[1], nextPassword), http.StatusSeeOther))[0]
		if got := serve(s.h, visit(accountsPath, c)); (got == http.StatusOK) != (role == store.RoleAdmin) {
			t.Errorf("%s opens the page for admins with %d", role, got)
		}
	}
	before := s.accounts(t)
	contains(t, add(strings.ToUpper(ownLogin), store.RoleUser, http.StatusConflict), "Another account has this username")
	contains(t, add("no login!", store.RoleUser, http.StatusBadRequest), "Use 3 to 32")
	contains(t, add("third", "owner", http.StatusBadRequest), "Select a role")
	if !reflect.DeepEqual(s.accounts(t), before) {
		t.Error("a refused form changed something")
	}
}

func TestAdminChangesAnotherAccount(t *testing.T) {
	s := accountSite(t)
	admin, user := signIn(t, s.h, otherLogin), signIn(t, s.h, ownLogin, rememberMe)
	body := check(t, s.h, adminRequests[doCode](admin), http.StatusOK).Body.String()
	code := shownCode.FindStringSubmatch(body)
	if code == nil {
		t.Fatal("no code", body)
	}
	contains(t, page(t, s.h, user, "/"), ownLogin)
	to := check(t, s.h, adminRequests[doRename](admin), http.StatusSeeOther).Header().Get("Location")
	contains(t, page(t, s.h, admin, to), "The username was changed", "<h1>"+newName)
	contains(t, page(t, s.h, user, "/"), newName)
	fresh := given(check(t, s.h, codeReq(newName, code[1], nextPassword), http.StatusSeeOther))[0]
	to = check(t, s.h, adminRequests[doRole](admin), http.StatusSeeOther).Header().Get("Location")
	contains(t, page(t, s.h, admin, to), "The role was changed")
	lacks(t, page(t, s.h, fresh, "/"), newName)
	for path, status := range map[string]int{accountsPath + "/" + strings.ToUpper(idA): 404, accountsPath + "/x": 404,
		accountsPath + "/" + strings.Replace(idA, "0a", "0f", 1): 404} {
		check(t, s.h, visit(path, admin), status)
		check(t, s.h, adminReq(admin, path+"/code", url.Values{}), status)
	}
}

func TestDeletionNamesWhatStays(t *testing.T) {
	s := accountSite(t)
	admin := signIn(t, s.h, otherLogin)
	s.exec(t, "INSERT INTO vehicles VALUES('vehicle-a','"+idA+"','digest','0001',1,NULL,1)")
	v, _ := store.VehicleFor(testVIN)
	c := login(t, s.h, testVIN)
	imported(t, s.h, c, fixture(t, startFile))
	entered(t, s.h, c, minimal())
	for _, table := range []string{"reports", "independent_tests"} {
		s.exec(t, "UPDATE "+table+" SET owner='"+idA+"',vehicle='vehicle-a' WHERE vehicle='"+v.Key+"'")
	}
	contains(t, page(t, s.h, admin, pathA+"/delete"), "Delete "+ownLogin+"?", "1 report and 1 entered battery test.",
		"Keep the account")
	to := check(t, s.h, adminRequests[doDelete](admin), http.StatusSeeOther).Header().Get("Location")
	body := page(t, s.h, admin, to)
	contains(t, body, "The account was deleted")
	lacks(t, body, ownLogin)
	check(t, s.h, visit(pathA, admin), http.StatusNotFound)
	if n := len(rowsOf(t, s.raw, "reports")); n != 1 {
		t.Error(n, "reports")
	}
}

// A stolen session of an admin must not replace the password of this admin without the present one.
func TestAdminUsesTheAccountPageForTheOwnAccount(t *testing.T) {
	s := accountSite(t)
	admin := signIn(t, s.h, otherLogin)
	own := accountsPath + "/" + idB
	lacks(t, page(t, s.h, admin, own), "Issue a code", "Change username")
	before := s.accounts(t)
	for path, form := range map[string]url.Values{"/code": {}, "/username": {fieldLogin: {newName}}} {
		body := check(t, s.h, adminReq(admin, own+path, form), http.StatusConflict).Body.String()
		contains(t, body, "This is your own account")
		if shownCode.MatchString(body) {
			t.Error("shows a code")
		}
	}
	if !reflect.DeepEqual(s.accounts(t), before) {
		t.Error("something changed")
	}
}

func TestLastAdminCannotLeave(t *testing.T) {
	s := accountSite(t)
	admin := signIn(t, s.h, otherLogin)
	s.exec(t, "UPDATE accounts SET role='admin' WHERE id='"+idC+"'") // without a password
	before := s.accounts(t)
	remove := func() *http.Request { return adminReq(admin, accountsPath+"/"+idB+"/delete", url.Values{}) }
	for _, req := range []*http.Request{roleReq(admin, idB, store.RoleUser), remove()} {
		contains(t, check(t, s.h, req, http.StatusConflict).Body.String(), "No other admin has set a password")
	}
	if !reflect.DeepEqual(s.accounts(t), before) {
		t.Fatal("something changed")
	}
	s.exec(t, "UPDATE accounts SET role='admin' WHERE id='"+idA+"'")
	w := check(t, s.h, roleReq(admin, idB, store.RoleUser), http.StatusSeeOther)
	if c := given(w)[0]; c.MaxAge >= 0 || w.Header().Get("Location") != "/" {
		t.Error("the former admin keeps the cookie", c, w.Header())
	}
}

func TestFormOfAnotherSessionChangesNothingForAnAdmin(t *testing.T) {
	s := accountSite(t)
	admin, other := signIn(t, s.h, otherLogin), signIn(t, s.h, otherLogin)
	before := s.accounts(t)
	for name, prepare := range adminRequests {
		if reads(name) {
			continue
		}
		req := prepare(other)
		req.Header.Del("Cookie")
		req.AddCookie(admin)
		check(t, s.h, req, http.StatusConflict)
	}
	if !reflect.DeepEqual(s.accounts(t), before) {
		t.Error("something changed")
	}
}

func TestLogOfAnAdminHasNoCodeAndNoOtherName(t *testing.T) {
	s := accountSite(t)
	c := newClient(t, s.h)
	c.send(signInReq(otherLogin, password), http.StatusSeeOther)
	for _, name := range []string{doList, doAdd, doCode, doRename, doRole, doDelete} {
		req := adminRequests[name](c.cookies[cookieName])
		req.Header.Del("Cookie")
		status := http.StatusSeeOther
		if reads(name) || name == doAdd || name == doCode {
			status = http.StatusOK
		}
		w, lines := c.send(req, status)
		if got := person(t, lines); got != [2]any{idB, otherLogin} {
			t.Error(name, got)
		}
		lacks(t, c.log.String(), addedName, newName, ownLogin)
		if code := shownCode.FindStringSubmatch(w.Body.String()); code != nil {
			lacks(t, c.log.String(), code[1])
		}
	}
}
