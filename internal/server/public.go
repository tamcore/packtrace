package server

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

const (
	linkPath   = "/r/"
	publicPath = "/upload"

	oneRecording = "a public report needs exactly one recording, and this archive has %d. Nothing was saved. Upload one " +
		"of them, or sign in to import all"
	oneFile         = "Select one Car Scanner file. Nothing was saved."
	savedStillOpens = "The server works on other files now and cannot recalculate the report. The saved report still " +
		"opens. Try again in a moment."
	tooManyAsked = "Packtrace must ask you for the vehicle profile, but too many uploads wait for an answer now. " +
		"Nothing was saved. Try again in a few minutes."
)

// publish saves the recording of a visitor as a public report. Its link is the only way to it, besides an admin.
func (a appServer) publish(w http.ResponseWriter, r *http.Request) {
	if !a.enter(w, r, visitor, func() { a.start(w, r, tooManyUploads, http.StatusServiceUnavailable) }) {
		return
	}
	defer a.uploads.leave(visitor)
	msg, status := parseUpload(w, r)
	switch status {
	case 0:
	case http.StatusRequestTimeout:
		a.cutOff(w, r, msg, status)
		return
	default:
		a.start(w, r, msg, status)
		return
	}
	files, err := readFiles(r)
	if err != nil || len(files) != 1 {
		a.start(w, r, oneFile, http.StatusBadRequest)
		return
	}
	p, err := a.publishable(r, files)
	if broke(w, r, notSaved, err) {
		return
	}
	if err != nil {
		a.start(w, r, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if p.link = store.NewLink(); p.asks() {
		a.holdPublic(w, r, p)
		return
	}
	a.saveLink(w, r, p)
}

// start shows the start page of a visitor, also in a browser with a session.
func (a appServer) start(w http.ResponseWriter, r *http.Request, msg string, status int) {
	a.render(w, r, ui.View{Page: ui.PageStart, Error: msg}, status)
}

// publishable analyzes an upload with one recording. There is no vehicle, so no remembered profile applies.
func (a appServer) publishable(r *http.Request, files []string) (pending, error) {
	p, err := a.load(files)
	if err != nil {
		return p, err
	}
	if len(p.parts) != 1 {
		return p, fmt.Errorf(oneRecording, len(p.parts))
	}
	if _, err = p.identify(); err != nil { // refuses a damaged recording
		return p, err
	}
	return a.evaluate(r, store.Vehicle{}, p, "")
}

func (a appServer) holdPublic(w http.ResponseWriter, r *http.Request, p pending) {
	a.unpark(w, r)
	token := rand.Text()
	p.id, p.anonymous = rand.Text(), true
	p.parts[0].result = battery.Report{} // the answer needs a new analysis
	if !a.waiting.hold(dropKey(token), p, time.Now().Add(reviewTime)) {
		note(r.Context(), overloadHeld, "")
		a.start(w, r, tooManyAsked, http.StatusServiceUnavailable)
		return
	}
	a.setCookie(w, r, dropCookie, token, int(reviewTime.Seconds()))
	http.Redirect(w, r, publicPath, http.StatusSeeOther)
}

func (a appServer) askPublic(w http.ResponseWriter, r *http.Request) {
	if _, p, ok := a.parked(r); ok {
		a.publicQuestion(w, r, p, "", http.StatusOK)
		return
	}
	a.start(w, r, nothingWaits, http.StatusGone)
}

func (a appServer) publicQuestion(w http.ResponseWriter, r *http.Request, p pending, msg string, status int) {
	q, err := a.inquiry(p)
	if err != nil {
		fail(w, r, parseMatches, "Could not read the upload", err)
		return
	}
	a.render(w, r, ui.View{Page: ui.PagePublic, Error: msg, Review: q}, status)
}

// answerPublic saves or cancels the public upload that waits in this browser.
func (a appServer) answerPublic(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, formLimit)
	if r.ParseForm() != nil {
		a.start(w, r, "Invalid request", http.StatusBadRequest)
		return
	}
	key, p, ok := a.parked(r)
	if !ok || p.id != r.PostForm.Get("id") {
		a.start(w, r, nothingWaits, http.StatusGone)
		return
	}
	if r.PostForm.Get("action") == cancelAction {
		a.unpark(w, r)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	want := r.PostForm.Get("profile")
	if want == "" || want == unknown {
		a.publicQuestion(w, r, p, "Select a profile.", http.StatusUnprocessableEntity)
		return
	}
	if !a.enter(w, r, visitor, func() { a.publicQuestion(w, r, p, stillWaits, http.StatusServiceUnavailable) }) {
		return
	}
	defer a.uploads.leave(visitor)
	done, err := a.answer(p, want)
	if err != nil {
		a.publicQuestion(w, r, p, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if !a.waiting.take(key, p.id) {
		a.start(w, r, nothingWaits, http.StatusGone)
		return
	}
	defer a.conclude(r, key, p.id)
	a.saveLink(w, r, done)
}

func (a appServer) saveLink(w http.ResponseWriter, r *http.Request, p pending) {
	t := p.parts[0]
	err := a.db.Publish(r.Context(), p.link, time.Now(),
		store.Upload{Report: t.result, Profile: t.profile, Raw: t.files, Attempt: t.attempt})
	if err != nil {
		fail(w, r, storeImport, notSaved, err)
		return
	}
	to := linkPath + p.link
	if p.extras != (battery.Extras{}) {
		to += "?" + url.Values{"batch": {a.notices.put(to, ui.Batch{New: []string{p.link}, Extras: p.extras})}}.Encode()
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// recalculated shows a public report with a new analysis. It takes the slot of the visitors before it loads the
// original file, so that accounts can always upload.
func (a appServer) recalculated(w http.ResponseWriter, r *http.Request) {
	if !a.enter(w, r, visitor, func() { a.start(w, r, savedStillOpens, http.StatusServiceUnavailable) }) {
		return
	}
	defer a.uploads.leave(visitor)
	a.linked(w, r)
}

// linked shows a public report. It uses no session.
func (a appServer) linked(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Robots-Tag", "noindex")
	link := r.PathValue("link")
	id, err := a.db.Linked(r.Context(), link)
	if loadFailed(w, r, err) {
		return
	}
	v := store.LinkFor(link)
	v.Suffix = unknownEnding
	r.SetPathValue("id", id)
	a.showReport(w, r, v, "")
}
