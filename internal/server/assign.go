package server

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

// moveRoutes let an admin assign entries to an account, and delete entries without an account.
func (a appServer) moveRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /admin/reports/{id}/assign", a.selectReport)
	m.HandleFunc("GET /admin/tests/{id}/assign", a.selectTest)
	m.HandleFunc("POST /admin/reports/{id}/assign", a.moveReport)
	m.HandleFunc("POST /admin/tests/{id}/assign", a.moveTest)
}

const (
	// moveLimit is the number of reports, and of tests, in one selection. moveFormLimit fits all their IDs.
	moveLimit     = 500
	moveFormLimit = 128 << 10

	nothingChosen = "Select at least one entry. Nothing changed."
	noTarget      = "Select another account as the new owner. Nothing changed."
	otherVIN      = "This VIN does not belong to these entries. Nothing changed."
	entriesMoved  = "An entry or the account changed. Nothing was assigned or deleted. Check the selection again."
)

func (a appServer) selectReport(w http.ResponseWriter, r *http.Request) {
	if f, ok := a.found(w, r, a.db.ReportOf); ok {
		a.selection(w, r, f, itself(f), "", http.StatusOK)
	}
}

func (a appServer) selectTest(w http.ResponseWriter, r *http.Request) {
	if f, ok := a.found(w, r, a.db.TestOf); ok {
		a.selection(w, r, f, itself(f), "", http.StatusOK)
	}
}

func (a appServer) moveReport(w http.ResponseWriter, r *http.Request) {
	if f, ok := a.found(w, r, a.db.ReportOf); ok {
		a.move(w, r, f)
	}
}

func (a appServer) moveTest(w http.ResponseWriter, r *http.Request) {
	if f, ok := a.found(w, r, a.db.TestOf); ok {
		a.move(w, r, f)
	}
}

// selection shows the entries at the place of f, or the refused selection with a message.
func (a appServer) selection(w http.ResponseWriter, r *http.Request, f store.Filed, sel store.Selection, msg string,
	status int) {
	if m, ok := a.moveOf(w, r, f, sel); ok {
		a.render(w, r, ui.View{Page: m.Page(), Binding: binding(r), Error: msg, Move: &m}, status)
	}
}

// moveOf reads the entries at the place of f and the accounts. It answers a failure itself.
func (a appServer) moveOf(w http.ResponseWriter, r *http.Request, f store.Filed, sel store.Selection) (ui.Move, bool) {
	m := ui.Move{Entry: strings.TrimSuffix(r.URL.Path, "/assign"), Place: f.Place(), PlaceKey: placeKey(f.Vehicle),
		AsksVIN: f.Vehicle.Number == 0, Public: f.Vehicle.Public(),
		Unowned: f.Vehicle.Owner == "", VIN: r.PostForm.Get("vin")}
	reports, tests, total, err := a.db.Neighbours(r.Context(), f, moveLimit)
	accounts, failed := a.db.Accounts(r.Context(), time.Now())
	if err = errors.Join(err, failed); err != nil {
		fail(w, r, storeAll, "Entries unavailable", err)
		return m, false
	}
	m.Reports, m.Tests = movable(reports, sel.Reports), movable(tests, sel.Tests)
	m.Hidden = total - len(reports) - len(tests)
	m.Accounts = slices.DeleteFunc(accounts, func(o store.AccountEntry) bool { return o.ID == f.Vehicle.Owner })
	for _, o := range m.Accounts {
		if o.ID == r.PostForm.Get("account") {
			m.Target = o.Account
		}
	}
	return m, true
}

func movable(list []store.Filed, chosen []string) []ui.Movable {
	out := make([]ui.Movable, len(list))
	for i, f := range list {
		out[i] = ui.Movable{Filed: f, Chosen: slices.Contains(chosen, f.ID)}
	}
	return out
}

// move checks the form of a selection, and then asks for the confirmation or does the confirmed action.
func (a appServer) move(w http.ResponseWriter, r *http.Request, f store.Filed) {
	r.Body = http.MaxBytesReader(w, r.Body, moveFormLimit)
	if r.ParseForm() != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}
	if !sameSession(w, r) {
		return
	}
	if r.PostForm.Get("place") != placeKey(f.Vehicle) {
		a.selection(w, r, f, itself(f), entriesMoved, http.StatusConflict)
		return
	}
	sel := store.Selection{From: f.Vehicle, Reports: r.PostForm["report"], Tests: r.PostForm["test"]}
	m, ok := a.moveOf(w, r, f, sel)
	if !ok {
		return
	}
	action := r.PostForm.Get("action")
	if (action != ui.MoveAssign || m.Public) && (action != ui.MoveDelete || !m.Unowned) {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}
	car, _ := store.VehicleFor(m.VIN)
	msg, status := refusedMove(m, sel, action, car)
	switch {
	case status != 0:
		a.selection(w, r, f, sel, msg, status)
	case r.PostForm.Get("confirm") == "yes":
		a.moveNow(w, r, f, sel, m, action, car)
	default:
		a.askMove(w, r, sel, m, action, car)
	}
}

// placeKey identifies the owner and the vehicle that a form shows. Another admin can move the entry before the form
// comes back, and then the form must not apply to the new place. The key hides the VIN digest of a VIN history.
func placeKey(v store.Vehicle) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte("place:"+v.Owner+":"+v.Key)))
}

// itself selects only the entry in the address.
func itself(f store.Filed) store.Selection {
	if f.Test.Provider != "" {
		return store.Selection{Tests: []string{f.ID}}
	}
	return store.Selection{Reports: []string{f.ID}}
}

// refusedMove returns the message and the status for a selection that cannot be confirmed, or 0.
func refusedMove(m ui.Move, sel store.Selection, action string, car store.Vehicle) (string, int) {
	switch chosen := len(sel.Reports) + len(sel.Tests); {
	case chosen == 0:
		return nothingChosen, http.StatusUnprocessableEntity
	case chosen != m.Count():
		return entriesMoved, http.StatusConflict
	case action == ui.MoveDelete:
		return "", 0
	case m.Target.ID == "":
		return noTarget, http.StatusUnprocessableEntity
	case m.AsksVIN && car.Key != sel.From.Key:
		return otherVIN, http.StatusUnprocessableEntity
	}
	return "", 0
}

func (a appServer) askMove(w http.ResponseWriter, r *http.Request, sel store.Selection, m ui.Move, action string,
	car store.Vehicle) {
	m.Confirm = action
	if action == ui.MoveAssign {
		same, err := a.db.SameRecordings(r.Context(), sel, m.Target.ID, car)
		if err != nil {
			fail(w, r, storeAll, "Entries unavailable", err)
			return
		}
		for i := range m.Reports {
			m.Reports[i].Same = slices.Contains(same, m.Reports[i].ID)
		}
	}
	a.render(w, r, ui.View{Page: m.Page(), Binding: binding(r), Move: &m}, http.StatusOK)
}

func (a appServer) moveNow(w http.ResponseWriter, r *http.Request, f store.Filed, sel store.Selection, m ui.Move,
	action string, car store.Vehicle) {
	next := m.Entry
	var err error
	if action == ui.MoveDelete {
		next = "/admin/reports?owner=none"
		err = a.db.DeleteUnowned(r.Context(), session(r), sel, time.Now())
	} else {
		_, err = a.db.Assign(r.Context(), session(r), sel, m.Target.ID, car, time.Now())
	}
	if errors.Is(err, store.ErrMoved) || errors.Is(err, store.ErrWrongVIN) {
		a.selection(w, r, f, sel, entriesMoved, http.StatusConflict)
		return
	}
	if writeFailed(w, r, storeMove, err, "Could not change the entries") {
		return
	}
	a.waiting.dropVehicle(f.Vehicle.Key)
	if g := gateOf(r); g != nil && g.user.ID == f.Vehicle.Owner {
		next = "/" // the assignment of own entries ends the own sessions
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}
