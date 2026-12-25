package server

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

// Values of the profile field besides the name of a variant. An empty value means automatic.
const (
	askFirst = "review"
	unknown  = "unknown" // the review form adds a colon and one mapping
)

// cancelAction is the button that removes an upload that waits.
const cancelAction = "cancel"

// reviewPath has no vehicle in it, because a session has at most one upload that waits.
const reviewPath = "/import"

const (
	nothingWaits = "No upload waits for a decision. It was saved, cancelled or removed after its time limit. " +
		"Select the file again if you still need the report."
	tooManyWait = "This import needs a decision, but too many uploads wait for one now. Nothing was saved. " +
		"Try again in a few minutes, or select the profile in the form before you upload."
)

// resolve finds the profile of an import. It reports true when only the user can decide.
func (a appServer) resolve(m battery.Match, next ui.Choice, want string) (battery.Profile, bool, error) {
	if want == askFirst || len(m.Doubts) > 0 || want == unknown && len(m.Mappings) > 1 {
		return battery.Profile{}, true, nil
	}
	if want != "" {
		p, err := a.pick(m, want)
		return p, false, err
	}
	var remembered *battery.Ref
	if next.Remembered {
		if remembered = &next.Ref; !next.Known {
			return battery.Profile{}, false, fmt.Errorf("this version of Packtrace does not contain the remembered "+
				"profile %s. Clear it and import again, or select another profile", next.Ref)
		}
	}
	ref, how, decided := a.profiles.Decide(m, remembered)
	if !decided {
		return battery.Profile{}, true, nil
	}
	p, err := a.profiles.Apply(ref, how)
	return p, false, err
}

// pick applies the profile that a user selected, if it can read the export.
func (a appServer) pick(m battery.Match, want string) (battery.Profile, error) {
	for _, ref := range m.Mappings {
		if want == unknown || want == unknown+":"+ref.String() {
			return a.profiles.Unidentified(ref)
		}
	}
	if v, ok := a.profiles.Find(want); ok {
		want = a.profiles.Newest(v.Ref).String() // the form can come from an older release
	}
	i := slices.IndexFunc(m.Fits, func(f battery.Fit) bool { return f.String() == want })
	if i < 0 {
		return battery.Profile{}, errors.New("the selected profile cannot read this export")
	}
	return a.profiles.Apply(m.Fits[i].Ref, battery.ByHand)
}

// hold keeps the upload in memory and sends the user to the review page. Without a key of the vehicle, this page asks
// for the vehicle first.
func (a appServer) hold(w http.ResponseWriter, r *http.Request, v store.Vehicle, p pending) {
	p.from, p.id, p.vehicle = p.id, rand.Text(), v.Key
	if p.anonymous = false; v.Owner == "" {
		hash, err := a.db.Credential(r.Context(), v)
		if err != nil {
			fail(w, r, storeCredential, notSaved, err)
			return
		}
		p.anonymous = hash == ""
	}
	for i := range p.parts {
		p.parts[i].result = battery.Report{} // the limits do not count it, and the answer needs a new analysis
	}
	key := binding(r)
	end, err := a.sessionEnd(r)
	if err == nil && !a.waiting.hold(key, p, end) {
		note(r.Context(), overloadHeld, "")
		if v.Key == "" {
			a.intro(w, r, tooManyWait, http.StatusServiceUnavailable)
			return
		}
		a.history(w, r, v, tooManyWait, http.StatusServiceUnavailable)
		return
	}
	// A password change after the first check could not see this upload yet.
	if err == nil {
		_, err = a.sessionEnd(r)
	}
	if err != nil {
		a.waiting.end(key, p.id, false)
		if errors.Is(err, sql.ErrNoRows) || errors.Is(err, http.ErrNoCookie) {
			err = store.ErrDenied
		}
		writeFailed(w, r, storeSession, err, "Could not check the session")
		return
	}
	http.Redirect(w, r, reviewPath, http.StatusSeeOther)
}

func (a appServer) sessionEnd(r *http.Request) (time.Time, error) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return time.Time{}, err
	}
	return a.db.SessionEnd(r.Context(), c.Value, time.Now())
}

// held returns the upload of this session or answers that there is none.
func (a appServer) held(w http.ResponseWriter, r *http.Request, v store.Vehicle) (pending, bool) {
	p, ok := a.waiting.get(binding(r))
	if !ok || p.vehicle != v.Key || r.Method == http.MethodPost && p.id != r.PostForm.Get("id") {
		a.history(w, r, v, nothingWaits, http.StatusGone)
		return p, false
	}
	return p, true
}

func (a appServer) review(w http.ResponseWriter, r *http.Request) {
	v, status := a.subject(r)
	switch status {
	case http.StatusUnauthorized:
		http.Error(w, ended(r), status)
		return
	case http.StatusNotFound:
		a.absent(w, r)
		return
	}
	if p, ok := a.held(w, r, v); ok {
		a.question(w, r, v, p, "", http.StatusOK)
	}
}

func (a appServer) question(w http.ResponseWriter, r *http.Request, v store.Vehicle, p pending, msg string,
	status int) {
	next, err := a.choice(r.Context(), v)
	if err != nil {
		fail(w, r, storePreference, "Could not read the remembered profile", err)
		return
	}
	q, err := a.inquiry(p)
	if err != nil {
		fail(w, r, parseMatches, "Could not read the upload", err)
		return
	}
	page := pageOf(r, v)
	page.Error, page.Next, page.Review = msg, next, q
	a.render(w, r, page, status)
}

// decide saves or cancels the upload that waits in this session.
func (a appServer) decide(w http.ResponseWriter, r *http.Request) {
	v, ok := a.bound(w, r)
	if !ok {
		return
	}
	p, ok := a.held(w, r, v)
	if !ok {
		return
	}
	switch r.PostForm.Get("action") {
	case cancelAction:
		a.waiting.end(binding(r), p.id, false)
		http.Redirect(w, r, home(v), http.StatusSeeOther)
	case "save":
		a.accept(w, r, v, p, r.PostForm.Get("profile"))
	default:
		http.Error(w, "Invalid request", 400)
	}
}

func (a appServer) accept(w http.ResponseWriter, r *http.Request, v store.Vehicle, p pending, want string) {
	if p.asks() && (want == "" || want == unknown) {
		a.question(w, r, v, p, "Select a profile.", http.StatusUnprocessableEntity)
		return
	}
	if !a.enter(w, r, member, func() { a.question(w, r, v, p, stillWaits, http.StatusServiceUnavailable) }) {
		return
	}
	defer a.uploads.leave(member)
	done, err := a.answer(p, want)
	if err != nil {
		a.question(w, r, v, p, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if !done.allowed(r.PostForm.Get("without")) {
		a.question(w, r, v, done, leaveFirst, http.StatusUnprocessableEntity)
		return
	}
	if !a.waiting.take(binding(r), p.id) {
		a.history(w, r, v, nothingWaits, http.StatusGone)
		return
	}
	defer a.conclude(r, binding(r), p.id)
	a.save(w, r, v, done)
}
