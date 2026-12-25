package server

import (
	"net/http"
	"slices"

	"github.com/tamcore/packtrace/internal/store"
)

// dropCookie binds a public upload to the browser that sent it. It gives access to nothing else.
const dropCookie = "packtrace_drop"

const signInFirst = "Sign in, then import the file again. Nothing was saved."

// drop imports a recording of an account. The VIN in a file selects the vehicle of the account.
func (a appServer) drop(w http.ResponseWriter, r *http.Request) {
	who, ok := a.account(r)
	if !ok {
		_ = paced(w, r, func() error { return nil }) // a browser shows the answer only after it sent the file
		a.intro(w, r, signInFirst, http.StatusUnauthorized)
		return
	}
	if !a.enter(w, r, member, func() { a.intro(w, r, tooManyUploads, http.StatusServiceUnavailable) }) {
		return
	}
	defer a.uploads.leave(member)
	p, id, msg, status := a.received(w, r)
	switch status {
	case 0:
		a.deliver(w, r, who, p, id)
	case http.StatusRequestTimeout:
		a.cutOff(w, r, msg, status)
	default:
		a.intro(w, r, msg, status)
	}
}

// received reads the recordings of a drop. It returns the message and status of a failure, or 0.
func (a appServer) received(w http.ResponseWriter, r *http.Request) (pending, identity, string, int) {
	refuse := func(msg string, status int) (pending, identity, string, int) {
		return pending{}, identity{}, msg, status
	}
	if msg, status := parseUpload(w, r); status != 0 {
		return refuse(msg, status)
	}
	if r.PostForm.Get("binding") != binding(r) {
		return refuse(otherSession, http.StatusConflict)
	}
	files, err := readFiles(r)
	if err != nil || len(files) != 1 {
		return refuse("Select one recording or one ZIP archive.", http.StatusBadRequest)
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
	case other:
		a.history(w, r, v, otherCar, http.StatusConflict)
		return
	}
	if p.nameless = id.native && !id.known && !p.confirmed; p.nameless {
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
