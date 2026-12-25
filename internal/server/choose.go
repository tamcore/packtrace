package server

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

const (
	addCar = "new" // the value for a vehicle that the account does not have yet

	noChoice   = "Select the vehicle of this upload, or add one with its VIN."
	twoChoices = "Select a vehicle, or select “Add a vehicle” and enter its VIN. Do not do both."
)

// which asks for the vehicle of an upload that names none.
func (a appServer) which(w http.ResponseWriter, r *http.Request, p pending, msg string, status int) {
	list, err := a.db.Vehicles(r.Context(), gateOf(r).user.ID)
	if err != nil {
		fail(w, r, storeVehicles, "Vehicles unavailable", err)
		return
	}
	a.render(w, r, ui.View{Binding: binding(r), Vehicles: list, Error: msg,
		Choose: &ui.Choose{ID: p.id, Minutes: p.minutes()}}, status)
}

// settle continues an upload with the vehicle that the user selected or adds.
func (a appServer) settle(w http.ResponseWriter, r *http.Request) {
	who, ok := a.account(r)
	if !ok {
		http.Error(w, "Sign in again", http.StatusUnauthorized)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, formLimit)
	if r.ParseForm() != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}
	if !sameSession(w, r) {
		return
	}
	p, ok := a.waiting.get(binding(r))
	if !ok || p.vehicle != "" || p.id != r.PostForm.Get("id") {
		a.intro(w, r, nothingWaits, http.StatusGone)
		return
	}
	if r.PostForm.Get("action") == cancelAction {
		a.waiting.end(binding(r), p.id, false)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	v, msg, err := a.chosen(r, who)
	switch {
	case err != nil:
		fail(w, r, storeVehicles, "Vehicles unavailable", err)
		return
	case msg != "":
		a.which(w, r, p, msg, http.StatusUnprocessableEntity)
		return
	}
	if !a.enter(w, r, member, func() { a.which(w, r, p, stillWaits, http.StatusServiceUnavailable) }) {
		return
	}
	defer a.uploads.leave(member)
	if !a.waiting.take(binding(r), p.id) {
		a.intro(w, r, nothingWaits, http.StatusGone)
		return
	}
	defer a.conclude(r, binding(r), p.id)
	p.confirmed = true
	if v.Owner == "" {
		a.place(w, r, who, v, p)
		return
	}
	a.join(w, r, v, p, "")
}

// chosen returns a vehicle of the account, or one without an owner for a VIN that the user entered. The message tells
// what is wrong with the answer.
func (a appServer) chosen(r *http.Request, who store.Account) (store.Vehicle, string, error) {
	key, vin := r.PostForm.Get("vehicle"), r.PostForm.Get("vin")
	if key == addCar {
		car, ok := store.VehicleFor(vin)
		if !ok {
			return car, badVIN, nil
		}
		return car, "", nil
	}
	if vin != "" {
		return store.Vehicle{}, twoChoices, nil
	}
	v, err := a.db.VehicleByID(r.Context(), who.ID, key)
	if errors.Is(err, sql.ErrNoRows) {
		return v, noChoice, nil
	}
	return v, "", err
}
