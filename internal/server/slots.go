package server

import (
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

const (
	// uploadSlots bounds the uploads that are read, unpacked, analyzed and saved at the same time. With it, the largest
	// uploads and full held uploads stay below the memory limit of the chart, see docs/deployment.md.
	uploadSlots = 2
	// visitorUploads leaves a slot for requests with a session.
	visitorUploads = uploadSlots - 1

	// uploadTime bounds the time to send one upload, stallTime the time without any data from the client.
	uploadTime = 90 * time.Second
	stallTime  = 15 * time.Second

	tooManyUploads = "The server works on other uploads now. Nothing was saved. Send the file again in a moment."
	stillWaits     = "The server works on other uploads now. Nothing was saved, and your upload still waits here. Try " +
		"again in a moment."
)

// party tells if the request has a session of a vehicle or an account. It leaves no trace in the log or at the answer.
func (a appServer) party(r *http.Request) party {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return visitor
	}
	if _, err = a.db.Lookup(r.Context(), c.Value, time.Now()); err != nil && a.accounts {
		_, err = a.db.SignedIn(r.Context(), c.Value, time.Now())
	}
	return err == nil
}

// enter takes a slot for the work on one upload. The caller gives it back with a.uploads.leave. Without a free slot, it
// reads the body and keeps nothing of it, because a browser shows the answer only after it sent the file. Then it calls
// refuse, which must answer with 503.
func (a appServer) enter(w http.ResponseWriter, r *http.Request, who party, refuse func()) bool {
	if a.uploads.join(who) {
		return true
	}
	note(r.Context(), overloadUpload, "")
	_ = paced(w, r, func() error { return nil })
	if r.Context().Err() != nil {
		a.cutOff(w, r, tooManyUploads, http.StatusServiceUnavailable)
		return false
	}
	refuse()
	return false
}

// cutOff answers a request whose body did not arrive in time. The server then cancels the context of the request, so
// the page needs no store. It shows nothing of a vehicle or an account, so the gate checks no session.
func (a appServer) cutOff(w http.ResponseWriter, r *http.Request, msg string, status int) {
	if g := gateOf(r); g != nil {
		g.check, g.user = nil, store.Account{}
	}
	a.intro(w, r, msg, status)
}

// paced runs read and then takes the rest of the body, at most limit bytes in total. It returns an error if the client
// is too slow.
func paced(w http.ResponseWriter, r *http.Request, read func() error) error {
	c := http.NewResponseController(w)
	body := &pacedBody{ReadCloser: r.Body, deadline: c.SetReadDeadline, end: time.Now().Add(uploadTime)}
	r.Body = http.MaxBytesReader(w, body, limit)
	err := read()
	if err == nil {
		_, err = io.Copy(io.Discard, r.Body)
	}
	// The server can still read the rest of the body after an error, so the last deadline must stay then.
	switch {
	case body.late:
		return os.ErrDeadlineExceeded // a parser can hide it behind an error of its own
	case err != nil:
		return err
	}
	// A deadline that expires after the body would cancel the context of the request.
	if err = c.SetReadDeadline(time.Time{}); errors.Is(err, http.ErrNotSupported) {
		return nil
	}
	return err
}

type pacedBody struct {
	io.ReadCloser
	deadline func(time.Time) error
	end      time.Time
	late     bool
}

func (b *pacedBody) Read(p []byte) (int, error) {
	next := time.Now().Add(stallTime)
	if next.After(b.end) {
		next = b.end
	}
	if err := b.deadline(next); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return 0, err
	}
	n, err := b.ReadCloser.Read(p)
	b.late = b.late || errors.Is(err, os.ErrDeadlineExceeded)
	return n, err
}
