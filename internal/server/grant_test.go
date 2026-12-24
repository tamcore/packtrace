package server

import (
	"net/http"
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

const pathC = accountsPath + "/" + idC

// grants has every form that gives a person the access of an admin. Account C must be an admin.
func grants(c *http.Cookie, current string) map[string]*http.Request {
	forms := map[string]url.Values{
		accountsPath:    {fieldLogin: {addedName}, fieldRole: {store.RoleAdmin}},
		pathA + "/role": {fieldRole: {store.RoleAdmin}},
		pathC + "/code": {},
	}
	out := map[string]*http.Request{}
	for path, form := range forms {
		if current != "" {
			form.Set(fieldCurrent, current)
		}
		out[path] = adminReq(c, path, form)
	}
	return out
}

func siteWithTwoAdmins(t *testing.T) (site, *http.Cookie) {
	s := accountSite(t)
	s.exec(t, "UPDATE accounts SET role='admin' WHERE id='"+idC+"'")
	return s, signIn(t, s.h, otherLogin)
}

// A stolen session could otherwise create a second admin, or take over another one, and then issue a code for the
// first account.
func TestStolenAdminSessionGetsNoOtherAdmin(t *testing.T) {
	s, stolen := siteWithTwoAdmins(t)
	before := s.accounts(t)
	for path, req := range grants(stolen, "") {
		body := check(t, s.h, req, http.StatusBadRequest).Body.String()
		contains(t, body, "Enter your present password", "Nothing changed")
		if shownCode.MatchString(body) {
			t.Error(path, "shows a code")
		}
	}
	tries := 0
	for tries < maxFailures {
		for _, req := range grants(stolen, wrong) {
			if tries++; tries > maxFailures {
				break
			}
			contains(t, check(t, s.h, req, http.StatusUnauthorized).Body.String(), deniedOwn)
		}
	}
	for _, req := range grants(stolen, password) {
		contains(t, check(t, s.h, req, http.StatusTooManyRequests).Body.String(), busy)
	}
	check(t, s.h, usernameReq(stolen, password, newName), http.StatusTooManyRequests)
	if !reflect.DeepEqual(s.accounts(t), before) {
		t.Error("something changed")
	}
	// These actions give nobody the access of an admin, so they need no password.
	for path, form := range map[string]url.Values{accountsPath: {fieldLogin: {addedName}, fieldRole: {store.RoleUser}},
		pathA + "/code": {}, pathA + "/username": {fieldLogin: {newName}}, pathC + "/role": {fieldRole: {store.RoleUser}},
		pathA + "/delete": {}} {
		if path == pathA+"/delete" {
			continue // after the others
		}
		if got := serve(s.h, adminReq(stolen, path, form)); got >= http.StatusBadRequest {
			t.Error(path, got)
		}
	}
	check(t, s.h, adminReq(stolen, pathA+"/delete", url.Values{}), http.StatusSeeOther)
}

func TestPresentPasswordGivesAdminAccess(t *testing.T) {
	for path := range grants(&http.Cookie{Name: "x"}, "") {
		s, admin := siteWithTwoAdmins(t)
		w := check(t, s.h, grants(admin, password)[path], map[bool]int{true: 303, false: 200}[path == pathA+"/role"])
		login, code := noPassword, shownCode.FindStringSubmatch(w.Body.String())
		switch {
		case path == pathA+"/role":
			c := signIn(t, s.h, ownLogin)
			check(t, s.h, visit(accountsPath, c), http.StatusOK)
			continue
		case code == nil:
			t.Fatal(path, "no code")
		case path == accountsPath:
			login = addedName
		}
		c := given(check(t, s.h, codeReq(login, code[1], nextPassword), http.StatusSeeOther))[0]
		check(t, s.h, visit(accountsPath, c), http.StatusOK)
	}
}

// Another request changes the password of the admin after the slow check.
func TestNewPasswordDuringTheCheckRefusesTheGrant(t *testing.T) {
	for path := range grants(&http.Cookie{Name: "x"}, "") {
		t.Run(path, func(t *testing.T) {
			s, admin := siteWithTwoAdmins(t)
			who := store.Account{ID: idB, Login: otherLogin}
			by, original := s.acting(t, otherLogin), verifyPassword
			t.Cleanup(func() { verifyPassword = original })
			var after map[string][]string
			req := grants(admin, password)[path]
			verifyPassword = func(hash, pw string) bool {
				if _, err := s.db.SetAccountPassword(t.Context(), by.Token, who, by.Checked, "new hash", time.Now()); err != nil {
					t.Error(err)
				}
				after = s.accounts(t)
				return original(hash, pw)
			}
			check(t, s.h, req, http.StatusUnauthorized)
			if !reflect.DeepEqual(s.accounts(t), after) {
				t.Error("something changed")
			}
		})
	}
}

func TestUnchangedRoleSaysThatNothingEnded(t *testing.T) {
	for id, role := range map[string]string{idA: store.RoleUser, idC: store.RoleAdmin} {
		s, admin := siteWithTwoAdmins(t)
		login := map[string]string{idA: ownLogin, idC: noPassword}[id]
		check(t, s.h, codeReq(noPassword, s.code(t, idC), password), http.StatusSeeOther)
		open, code := signIn(t, s.h, login), s.code(t, id)
		form := url.Values{fieldRole: {role}} // the form of the page, without a password
		w := check(t, s.h, adminReq(admin, accountsPath+"/"+id+"/role", form), http.StatusSeeOther)
		body := page(t, s.h, admin, w.Header().Get("Location"))
		contains(t, body, "The account already has this role. Nothing changed, and its sessions and its code stay.")
		lacks(t, body, "have ended")
		contains(t, page(t, s.h, open, "/"), "signed in as "+login)
		check(t, s.h, codeReq(login, code, nextPassword), http.StatusSeeOther)
	}
}
