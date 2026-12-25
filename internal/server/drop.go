package server

import (
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

// dropCookie binds an upload to the browser that sent it while no vehicle is open. It gives access to nothing else.
const dropCookie = "packtrace_drop"

const (
	noRecording = "This is not a native Car Scanner recording (.brc) or a ZIP archive with a recording. Enter the " +
		"VIN to open the vehicle and import a TXT or CSV export there."
	otherVehicle = "This upload belongs to another vehicle than the one that is open. Nothing was saved. Close " +
		"the vehicle first, then drop the file on the start page."
	otherOpen    = "Another vehicle is open in this browser. Close it first, then drop the file again."
	noAnswer     = "Confirm that the recording comes from this vehicle."
	tooManyDrops = "Too many uploads wait for an answer now. Nothing was saved. Try again in a few minutes, or enter " +
		"the VIN to open the vehicle and import the file there."
	signInFirst = "Sign in, then import the file again. Nothing was saved."
)

// drop imports native recordings from the start page. The VIN in a file only finds the vehicle. It proves nothing,
// so a protected vehicle still needs its password or an open session.
func (a appServer) drop(w http.ResponseWriter, r *http.Request) {
	who, signedIn := a.account(r)
	if a.onlyAccounts && !signedIn {
		_ = paced(w, r, func() error { return nil }) // a browser shows the answer only after it sent the file
		a.intro(w, r, signInFirst, http.StatusUnauthorized)
		return
	}
	slot := party(signedIn) || a.party(r)
	if !a.enter(w, r, slot, func() { a.intro(w, r, tooManyUploads, http.StatusServiceUnavailable) }) {
		return
	}
	defer a.uploads.leave(slot)
	p, id, msg, status := a.received(w, r, signedIn, slot)
	if status == http.StatusRequestTimeout {
		a.cutOff(w, r, msg, status)
		return
	}
	if status != 0 {
		a.intro(w, r, msg, status)
		return
	}
	if signedIn {
		a.deliver(w, r, who, p, id)
		return
	}
	if open, ok := a.vehicle(r); ok {
		p.landed = true
		a.join(w, r, open, p, "")
		return
	}
	if unread(w, r) {
		return
	}
	owner := id.owner
	if !id.known {
		a.park(w, r, p)
		return
	}
	hash, err := a.db.Credential(r.Context(), owner)
	switch {
	case err != nil:
		fail(w, r, storeCredential, "Cannot open vehicle", err)
	case hash != "":
		p.owner, p.vehicle = owner, owner.Key
		a.park(w, r, p)
	default:
		a.admit(w, r, owner, hash, p)
	}
}

// received reads the recordings of a drop. It returns the message and status of a failure, or 0. Only the form of an
// account sends a binding, which is valid only in its live session. The cookie of an ended session has the same one.
func (a appServer) received(w http.ResponseWriter, r *http.Request, signedIn bool, live party) (pending, identity,
	string, int) {
	refuse := func(msg string, status int) (pending, identity, string, int) {
		return pending{}, identity{}, msg, status
	}
	if msg, status := parseUpload(w, r); status != 0 {
		return refuse(msg, status)
	}
	sent := r.PostForm.Get("binding")
	if (signedIn || sent != "") && (live == visitor || sent != binding(r)) {
		if live == visitor {
			a.vehicle(r) // tells the gate about a failed lookup, which is no ended session
		}
		return refuse(otherSession, http.StatusConflict)
	}
	files, err := readFiles(r)
	if err != nil || len(files) != 1 {
		return refuse("Select one recording or one ZIP archive.", http.StatusBadRequest)
	}
	_, native, err := battery.EmbeddedVIN(files[0])
	if err == nil && !native && !battery.IsArchive(files[0]) && !signedIn {
		return refuse(noRecording, http.StatusUnprocessableEntity)
	}
	p, err := a.load(files)
	var id identity
	if err == nil {
		id, err = p.identify()
	}
	if err != nil {
		return refuse(err.Error(), http.StatusUnprocessableEntity)
	}
	return p, id, "", 0
}

// join imports an upload into the vehicle, unless a recording names another one.
func (a appServer) join(w http.ResponseWriter, r *http.Request, v store.Vehicle, p pending, want string) {
	id, err := p.identify()
	if err != nil {
		a.history(w, r, v, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	other, err := a.contradicts(r, v, id)
	switch {
	case err != nil:
		fail(w, r, storeVehicles, notSaved, err)
		return
	case other && v.Owner != "":
		a.history(w, r, v, otherCar, http.StatusConflict)
		return
	case other:
		a.history(w, r, v, otherVehicle, http.StatusConflict)
		return
	}
	if p.nameless = (id.native || p.landed) && !id.known && !p.confirmed; p.nameless {
		want = askFirst
	}
	if p, err = a.evaluate(r, v, p, want); broke(w, r, notSaved, err) {
		return
	}
	if err != nil {
		a.history(w, r, v, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	a.finish(w, r, v, p)
}

// admit opens an authorized vehicle for an upload that can be imported. hash is the credential that was checked.
func (a appServer) admit(w http.ResponseWriter, r *http.Request, v store.Vehicle, hash string, p pending) {
	p, err := a.evaluate(r, v, p, "")
	if broke(w, r, notSaved, err) {
		return
	}
	if err != nil {
		a.unpark(w, r)
		a.intro(w, r, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	token, err := a.db.Unlock(r.Context(), v, hash, time.Now())
	if errors.Is(err, store.ErrDenied) {
		a.unpark(w, r)
		a.intro(w, r, denied, http.StatusUnauthorized)
		return
	}
	if err != nil {
		fail(w, r, storeUnlock, "Cannot open vehicle", err)
		return
	}
	if !a.startSession(w, r, token, vehicleLifetime) {
		return
	}
	p.anonymous = false
	a.finish(w, withSession(r, token), v, p)
}

// without returns the request as if the browser had not sent the cookie.
func without(r *http.Request, name string) *http.Request {
	out := r.Clone(r.Context())
	out.Header.Del("Cookie")
	for _, c := range r.Cookies() {
		if c.Name != name {
			out.AddCookie(c)
		}
	}
	return out
}

// withSession returns the request as if the browser had sent it with the new session.
func withSession(r *http.Request, token string) *http.Request {
	r = r.Clone(r.Context())
	r.Header.Del("Cookie")
	r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
	return r
}

// evaluate selects the profile of every part with the same rules as for a single upload and analyzes the parts. It
// fails if nothing can be imported.
func (a appServer) evaluate(r *http.Request, v store.Vehicle, p pending, want string) (pending, error) {
	next, err := a.choice(r.Context(), v)
	if err != nil {
		return p, internalError{err, storePreference}
	}
	p.parts = slices.Clone(p.parts)
	for i := range p.parts {
		t := &p.parts[i]
		if t.fault != "" {
			continue
		}
		if t.profile, t.asked, err = a.resolve(t.match, next, want); err != nil {
			return p, err
		}
	}
	if p, err = a.analyze(p); err == nil {
		_, err = a.inquiry(p)
	}
	return p, err
}

// finish saves an import or asks first. A recording is never left out without an answer.
func (a appServer) finish(w http.ResponseWriter, r *http.Request, v store.Vehicle, p pending) {
	if p.asks() || len(p.faults()) > 0 {
		a.hold(w, r, v, p)
		return
	}
	a.save(w, r, v, p)
}

// park keeps an upload in memory until this browser names or unlocks its vehicle.
func (a appServer) park(w http.ResponseWriter, r *http.Request, p pending) {
	a.unpark(w, r)
	token := rand.Text()
	p.id, p.anonymous = rand.Text(), true
	if !a.waiting.hold(dropKey(token), p, time.Now().Add(reviewTime)) {
		note(r.Context(), overloadParked, "")
		a.intro(w, r, tooManyDrops, http.StatusServiceUnavailable)
		return
	}
	a.setCookie(w, r, dropCookie, token, int(reviewTime.Seconds()))
	http.Redirect(w, r, "/drop", http.StatusSeeOther)
}

func dropKey(token string) string { return "drop:" + token }

func (a appServer) parked(r *http.Request) (string, pending, bool) {
	c, err := r.Cookie(dropCookie)
	if err != nil {
		return "", pending{}, false
	}
	p, ok := a.waiting.get(dropKey(c.Value))
	return dropKey(c.Value), p, ok
}

// unpark removes the upload that waits for this browser.
func (a appServer) unpark(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(dropCookie); err == nil {
		a.waiting.drop(dropKey(c.Value))
		a.setCookie(w, r, dropCookie, "", -1)
	}
}

func (a appServer) ask(w http.ResponseWriter, r *http.Request) {
	_, signedIn := a.account(r)
	if _, p, ok := a.parked(r); ok && !signedIn {
		a.askOwner(w, r, p, "", http.StatusOK)
		return
	}
	a.intro(w, r, nothingWaits, http.StatusGone)
}

func (a appServer) askOwner(w http.ResponseWriter, r *http.Request, p pending, msg string, status int) {
	a.render(w, r, ui.View{Error: msg,
		Drop: &ui.Drop{ID: p.id, Suffix: p.owner.Suffix, Count: p.natives(), Minutes: p.minutes()}}, status)
}

// reply answers the question of a parked upload and continues the import.
func (a appServer) reply(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, formLimit)
	if r.ParseForm() != nil {
		a.intro(w, r, "Invalid request", http.StatusBadRequest)
		return
	}
	_, signedIn := a.account(r)
	key, p, ok := a.parked(r)
	if signedIn || !ok || p.id != r.PostForm.Get("id") {
		a.intro(w, r, nothingWaits, http.StatusGone)
		return
	}
	if r.PostForm.Get("action") == cancelAction {
		a.unpark(w, r)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	owner := p.owner
	if owner.Key == "" {
		var msg string
		if owner, msg = named(r); msg != "" {
			a.askOwner(w, r, p, msg, http.StatusBadRequest)
			return
		}
		p.confirmed = true
	}
	a.unlock(w, r, key, p, owner)
}

// named reads a VIN that the user entered and confirmed.
func named(r *http.Request) (store.Vehicle, string) {
	v, ok := store.VehicleFor(r.PostForm.Get("vin"))
	switch {
	case !ok:
		return v, badVIN
	case r.PostForm.Get("confirm") != "yes":
		return v, noAnswer
	}
	return v, ""
}

// unlock continues a parked upload with an open session of its vehicle or with the password.
func (a appServer) unlock(w http.ResponseWriter, r *http.Request, key string, p pending, owner store.Vehicle) {
	open, isOpen := a.vehicle(r)
	if unread(w, r) {
		return
	}
	if isOpen && open.Key != owner.Key {
		a.askOwner(w, r, p, otherOpen, http.StatusConflict)
		return
	}
	hash := ""
	if !isOpen {
		var err error
		if hash, err = a.db.Credential(r.Context(), owner); err != nil {
			fail(w, r, storeCredential, "Cannot open vehicle", err)
			return
		}
	}
	if hash != "" {
		if status := a.verify(r.Context(), visitor, owner.Key, hash, r.PostForm.Get("password")); status != 0 {
			a.askOwner(w, r, p, failure[status], status)
			return
		}
	}
	who := a.party(r)
	if !a.enter(w, r, who, func() { a.askOwner(w, r, p, stillWaits, http.StatusServiceUnavailable) }) {
		return
	}
	defer a.uploads.leave(who)
	// The upload can have ended during the check, for example because of a new password.
	if !a.waiting.take(key, p.id) {
		a.intro(w, r, nothingWaits, http.StatusGone)
		return
	}
	defer a.conclude(r, key, p.id)
	if isOpen {
		a.join(w, r, open, p, "")
		return
	}
	a.admit(w, without(r, dropCookie), owner, hash, p) // a new session would remove the upload before conclude
}
