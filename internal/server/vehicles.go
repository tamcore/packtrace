package server

import (
	"cmp"
	"net/http"
	"strings"
	"time"

	"github.com/tamcore/packtrace/internal/report"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

// vehicleRoutes are for an account session. Reports and tests keep their addresses, because subject finds the vehicle.
func (a appServer) vehicleRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /vehicles/{vehicle}", a.car)
	m.HandleFunc("POST /vehicles/{vehicle}/reports", a.create)
	m.HandleFunc("GET /vehicles/{vehicle}/trend", a.trend)
	m.HandleFunc("GET /vehicles/{vehicle}/tests/new", a.newTest)
	m.HandleFunc("POST /vehicles/{vehicle}/tests", a.addTest)
	m.HandleFunc("POST /vehicles/{vehicle}/profile", a.prefer)
	m.HandleFunc("POST /vehicles/{vehicle}/name", a.nameVehicle)
}

// subject returns the vehicle of a request, or the status of its refusal. In a vehicle session it is the open vehicle.
// An account names a vehicle, a report or a test in the address, and those of others are as unknown as a wrong ID.
func (a appServer) subject(r *http.Request) (store.Vehicle, int) {
	user, ok := a.account(r)
	if !ok {
		v, open := a.vehicle(r)
		switch {
		case !open:
			return store.Vehicle{}, http.StatusUnauthorized
		case r.PathValue("vehicle") != "":
			return store.Vehicle{}, http.StatusNotFound
		}
		return v, 0
	}
	v, err := a.addressed(r, user.ID)
	if err == nil {
		return v, 0
	}
	lose(r, err)
	return store.Vehicle{}, http.StatusNotFound
}

func (a appServer) addressed(r *http.Request, account string) (store.Vehicle, error) {
	id := r.PathValue("id")
	switch {
	case r.PathValue("vehicle") != "":
		return a.db.VehicleByID(r.Context(), account, r.PathValue("vehicle"))
	case strings.HasPrefix(r.URL.Path, "/tests/"):
		return a.db.VehicleOfTest(r.Context(), account, id)
	}
	return a.db.VehicleOfReport(r.Context(), account, id)
}

// base starts the addresses of a vehicle of an account. It is empty for a vehicle session.
func base(v store.Vehicle) string {
	if v.Owner == "" {
		return ""
	}
	return "/vehicles/" + v.Key
}

// home is the address of the history of a vehicle.
func home(v store.Vehicle) string { return cmp.Or(base(v), "/") }

// pageOf starts a page of a vehicle.
func pageOf(r *http.Request, v store.Vehicle) ui.View {
	page := ui.View{Suffix: v.Suffix, Binding: binding(r), Base: base(v)}
	if v.Owner != "" {
		page.Label, page.Name = v.Label(), v.Name
	}
	return page
}

func (a appServer) mine(w http.ResponseWriter, r *http.Request, who store.Account) {
	list, err := a.db.Vehicles(r.Context(), who.ID)
	if err != nil {
		fail(w, r, storeVehicles, "Vehicles unavailable", err)
		return
	}
	a.render(w, r, ui.View{Vehicles: list}, http.StatusOK)
}

func (a appServer) car(w http.ResponseWriter, r *http.Request) {
	v, status := a.subject(r)
	if status != 0 {
		http.NotFound(w, r)
		return
	}
	a.history(w, r, v, "", http.StatusOK)
}

func (a appServer) nameVehicle(w http.ResponseWriter, r *http.Request) {
	v, ok := a.bound(w, r)
	if !ok {
		return
	}
	name, err := report.Name(r.PostForm.Get("name"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	err = a.db.NameVehicle(r.Context(), session(r), v, time.Now(), name)
	if writeFailed(w, r, storeName, err, "Could not rename the vehicle") {
		return
	}
	http.Redirect(w, r, home(v), http.StatusSeeOther)
}
