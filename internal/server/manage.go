package server

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

const (
	accountsPath = "/admin/accounts"
	savedRole    = "role"
	savedDeleted = "deleted"
	savedSame    = "same-role"
	ownInstead   = "This is your own account. Change its username and password on the page Account, with the present " +
		"password. Nothing changed."
	needsPassword = "Enter your present password. This gives a person the access of an admin, and a stolen session " +
		"must not be able to do that. Nothing changed."
	lastAdmin = "No other admin has set a password, so nobody could manage the accounts. Nothing changed."
)

var accountSaved = map[string]string{
	savedLogin:   "The username was changed. The sessions of the account stay.",
	savedRole:    "The role was changed. All sessions and the code of the account have ended.",
	savedSame:    "The account already has this role. Nothing changed, and its sessions and its code stay.",
	savedDeleted: "The account was deleted. Its reports and battery tests stay without an owner.",
}

// administered checks the session of an admin, the size and the binding of a form.
func (a appServer) administered(w http.ResponseWriter, r *http.Request) (store.Account, bool) {
	who, ok := a.admin(r)
	if !ok {
		refuseAdmin(w, r)
		return who, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, formLimit)
	if r.ParseForm() != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return who, false
	}
	return who, sameSession(w, r)
}

func (a appServer) showAccount(w http.ResponseWriter, r *http.Request) {
	a.managed(w, r, ui.PageManage)
}

func (a appServer) askDeletion(w http.ResponseWriter, r *http.Request) {
	a.managed(w, r, ui.PageDelete)
}

func (a appServer) managed(w http.ResponseWriter, r *http.Request, page string) {
	if _, ok := a.admin(r); !ok {
		refuseAdmin(w, r)
		return
	}
	a.accountList(w, r, ui.View{Page: page}, http.StatusOK)
}

// addAccount shows the code in its answer, because nobody can read it later.
func (a appServer) addAccount(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.administered(w, r)
	if !ok {
		return
	}
	page := ui.View{Page: ui.PageAccounts}
	role, ok := roleOf(r)
	if !ok {
		page.Error = "Select a role. Nothing changed."
		a.accountList(w, r, page, http.StatusBadRequest)
		return
	}
	by, ok := a.confirmed(w, r, admin, role, page)
	if !ok {
		return
	}
	who, code, err := a.db.AddAccount(r.Context(), by, r.PostForm.Get("login"), role, time.Now())
	if a.unmanaged(w, r, page, err) {
		return
	}
	page.Code = &ui.Code{Login: who.Login, Text: code}
	a.accountList(w, r, page, http.StatusOK)
}

// confirmed checks the present password of the admin if the role needs it and the form has it. The store decides again
// with the role in its transaction. It reports false after it has answered the request.
func (a appServer) confirmed(w http.ResponseWriter, r *http.Request, admin store.Account, role string,
	page ui.View) (store.Acting, bool) {
	by := store.Acting{Token: session(r)}
	if role != store.RoleAdmin || r.PostForm.Get("current") == "" {
		return by, true
	}
	by.Checked = a.present(w, r, admin, func(msg string, status int) {
		page.Error = msg
		a.accountList(w, r, page, status)
	})
	return by, by.Checked != ""
}

func roleOf(r *http.Request) (string, bool) {
	role := r.PostForm.Get("role")
	return role, role == store.RoleAdmin || role == store.RoleUser
}

// unmanaged answers a failed change of an account and reports whether it did.
func (a appServer) unmanaged(w http.ResponseWriter, r *http.Request, page ui.View, err error) bool {
	msg, status := loginFailure(err)
	switch {
	case errors.Is(err, store.ErrLastAdmin):
		msg, status = lastAdmin, http.StatusConflict
	case errors.Is(err, store.ErrPresentPassword):
		msg, status = needsPassword, http.StatusBadRequest
	}
	switch {
	case status != 0:
		page.Error = msg
		a.accountList(w, r, page, status)
	case errors.Is(err, sql.ErrNoRows):
		http.NotFound(w, r)
	default:
		return writeFailed(w, r, storeManage, err, "Cannot change the account")
	}
	return true
}

// other reports whether the form is for another account than the one of the session. A stolen session of an admin must
// not replace the password of this admin without the present one.
func (a appServer) other(w http.ResponseWriter, r *http.Request) (store.Account, bool) {
	admin, ok := a.administered(w, r)
	if ok && admin.ID == r.PathValue("id") {
		a.accountList(w, r, ui.View{Page: ui.PageManage, Error: ownInstead}, http.StatusConflict)
		return admin, false
	}
	return admin, ok
}

func (a appServer) issueCode(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.other(w, r)
	if !ok {
		return
	}
	page := ui.View{Page: ui.PageManage}
	// Only the store knows the present role of the account, so a password in the form is always checked.
	by, ok := a.confirmed(w, r, admin, store.RoleAdmin, page)
	if !ok {
		return
	}
	code, err := a.db.IssueAccountCode(r.Context(), by, r.PathValue("id"), time.Now())
	if a.unmanaged(w, r, page, err) {
		return
	}
	page.Code = &ui.Code{Text: code}
	a.accountList(w, r, page, http.StatusOK)
}

func (a appServer) renameAccount(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.other(w, r); !ok {
		return
	}
	id := r.PathValue("id")
	err := a.db.SetLogin(r.Context(), session(r), id, r.PostForm.Get("login"), time.Now())
	if !a.unmanaged(w, r, ui.View{Page: ui.PageManage}, err) {
		http.Redirect(w, r, accountsPath+"/"+id+"?saved="+savedLogin, http.StatusSeeOther)
	}
}

func (a appServer) changeRole(w http.ResponseWriter, r *http.Request) {
	who, ok := a.administered(w, r)
	if !ok {
		return
	}
	id, page := r.PathValue("id"), ui.View{Page: ui.PageManage}
	role, ok := roleOf(r)
	if !ok {
		page.Error = "Select a role. Nothing changed."
		a.accountList(w, r, page, http.StatusBadRequest)
		return
	}
	by, ok := a.confirmed(w, r, who, role, page)
	if !ok {
		return
	}
	saved, err := savedRole, a.db.SetRole(r.Context(), by, id, role, time.Now())
	if errors.Is(err, store.ErrSameRole) {
		saved, err = savedSame, nil
	}
	if a.unmanaged(w, r, page, err) {
		return
	}
	if who.ID == id && role != store.RoleAdmin {
		a.leave(w, r)
		return
	}
	http.Redirect(w, r, accountsPath+"/"+id+"?saved="+saved, http.StatusSeeOther)
}

func (a appServer) deleteAccount(w http.ResponseWriter, r *http.Request) {
	who, ok := a.administered(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	err := a.db.DeleteAccount(r.Context(), session(r), id, time.Now())
	if a.unmanaged(w, r, ui.View{Page: ui.PageManage}, err) {
		return
	}
	if who.ID == id {
		a.leave(w, r)
		return
	}
	http.Redirect(w, r, accountsPath+"?saved="+savedDeleted, http.StatusSeeOther)
}
