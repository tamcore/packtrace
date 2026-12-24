package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
	"github.com/tamcore/packtrace/internal/version"
)

// choice returns the profile for the next import of v: the newest version of the remembered one, or the default.
func (a appServer) choice(ctx context.Context, v store.Vehicle) (ui.Choice, error) {
	ref, err := a.db.Preference(ctx, v)
	if err != nil {
		return ui.Choice{}, err
	}
	c := ui.Choice{Ref: a.profiles.Default, Remembered: ref != nil}
	if c.Remembered {
		c.Ref = a.profiles.Newest(*ref)
	}
	c.Variant, c.Known = a.profiles.Find(c.String())
	return c, nil
}

// recalculate analyzes the stored inputs with the profile stored in the report, never with the preference.
func (a appServer) recalculate(e store.Entry, raw []string) (store.Entry, error) {
	p, err := a.profiles.Reusable(e.Profile)
	if err != nil {
		return e, err
	}
	e.Report, err = a.profiles.Analyze(raw, p)
	e.Profile, e.Engine = p, version.Version+"@"+version.Commit
	e.Alias += " (recalculated)"
	return e, err
}

func recalculationFailed(w http.ResponseWriter, err error) {
	msg := "Recalculation failed. The saved report stays unchanged."
	if errors.Is(err, battery.ErrUnknownProfile) {
		msg = "Recalculation is not possible, because this version of Packtrace does not contain the profile " +
			"of the report: " + err.Error() + ". The saved report stays unchanged."
	}
	http.Error(w, msg, http.StatusUnprocessableEntity)
}

// prefer remembers or clears the profile for future imports. Saved reports keep their own profile.
func (a appServer) prefer(w http.ResponseWriter, r *http.Request) {
	v, ok := a.bound(w, r)
	if !ok {
		return
	}
	var err error
	switch r.PostForm.Get("action") {
	case "clear":
		err = a.db.Forget(r.Context(), session(r), v, time.Now())
	case "remember":
		chosen, known := a.profiles.Find(r.PostForm.Get("profile"))
		if !known {
			a.history(w, r, v, "This profile is not available. Nothing changed.", http.StatusUnprocessableEntity)
			return
		}
		err = a.db.Remember(r.Context(), session(r), v, time.Now(), chosen.Ref)
	default:
		http.Error(w, "Invalid request", 400)
		return
	}
	if writeFailed(w, r, storePreference, err, "Could not save the profile preference") {
		return
	}
	http.Redirect(w, r, home(v), http.StatusSeeOther)
}
