package server

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

func (a appServer) removalRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /reports/{id}/delete", a.askReport)
	m.HandleFunc("POST /reports/{id}/delete", a.deleteReport)
	m.HandleFunc("GET /vehicles/{vehicle}/delete", a.askVehicle)
	m.HandleFunc("POST /vehicles/{vehicle}/delete", a.deleteVehicle)
}

// askReport shows the confirmation step. A vehicle session gets the same answer as for an unknown address.
func (a appServer) askReport(w http.ResponseWriter, r *http.Request) {
	v, status := a.subject(r)
	if status != 0 || v.Owner == "" {
		http.NotFound(w, r)
		return
	}
	e, _, err := a.db.Get(r.Context(), v, r.PathValue("id"), false)
	if loadFailed(w, r, err) {
		return
	}
	page := pageOf(r, v)
	page.Removal = &ui.Removal{Entry: &e}
	a.render(w, r, page, http.StatusOK)
}

func (a appServer) deleteReport(w http.ResponseWriter, r *http.Request) {
	v, ok := a.bound(w, r)
	if !ok {
		return
	}
	err := a.db.RemoveReport(r.Context(), session(r), v, time.Now(), r.PathValue("id"))
	if removalFailed(w, r, err) {
		return
	}
	http.Redirect(w, r, home(v), http.StatusSeeOther)
}

func (a appServer) askVehicle(w http.ResponseWriter, r *http.Request) {
	v, status := a.subject(r)
	if status != 0 {
		http.NotFound(w, r)
		return
	}
	a.vehicleRemoval(w, r, v, "", http.StatusOK)
}

func (a appServer) vehicleRemoval(w http.ResponseWriter, r *http.Request, v store.Vehicle, msg string, status int) {
	reports, tests, err := a.db.Contents(r.Context(), v)
	if err != nil {
		fail(w, r, storeReports, "Vehicle unavailable", err)
		return
	}
	page := pageOf(r, v)
	page.Error, page.Removal = msg, &ui.Removal{Reports: reports, Tests: tests}
	a.render(w, r, page, status)
}

func (a appServer) deleteVehicle(w http.ResponseWriter, r *http.Request) {
	v, ok := a.bound(w, r)
	if !ok {
		return
	}
	err := a.db.RemoveVehicle(r.Context(), session(r), v, time.Now())
	if errors.Is(err, store.ErrFilled) {
		a.vehicleRemoval(w, r, v, "Nothing was removed.", http.StatusConflict)
		return
	}
	if removalFailed(w, r, err) {
		return
	}
	a.waiting.dropVehicle(v.Key)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// removalFailed answers a failed deletion and reports whether it did.
func removalFailed(w http.ResponseWriter, r *http.Request, err error) bool {
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return true
	}
	return writeFailed(w, r, storeRemoval, err, "Could not delete it")
}
