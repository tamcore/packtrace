package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
	"github.com/tamcore/packtrace/internal/version"
)

// choice returns the profile for the next import of v: the remembered one, or the automatic default.
func (a appServer) choice(ctx context.Context, v store.Vehicle) (ui.Choice, error) {
	ref, err := a.db.Preference(ctx, v)
	if err != nil {
		return ui.Choice{}, err
	}
	c := ui.Choice{Ref: a.profiles.Default, Remembered: ref != nil}
	if c.Remembered {
		c.Ref = *ref
	}
	c.Variant, c.Known = a.profiles.Find(c.String())
	return c, nil
}

// analyze reads an upload with the profile that applies to v now.
func (a appServer) analyze(files []string, c ui.Choice) (battery.Report, battery.Profile, error) {
	how := battery.ByDefault
	if c.Remembered {
		how = battery.Confirmed
	}
	p, err := a.profiles.Apply(c.Ref, how)
	if err != nil {
		return battery.Report{}, p, fmt.Errorf("this version of Packtrace does not contain the remembered profile %s. "+
			"Clear it and import again", c.Ref)
	}
	r, err := a.profiles.Analyze(files, p)
	return r, p, err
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
	msg := "Recalculation failed. Original report preserved."
	if errors.Is(err, battery.ErrUnknownProfile) {
		msg = "Recalculation is not possible, because this version of Packtrace does not contain the profile " +
			"of the report: " + err.Error() + ". The original report stays unchanged."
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
		_, err = a.db.Forget(r.Context(), v)
	case "remember":
		chosen, known := a.profiles.Find(r.PostForm.Get("profile"))
		if !known {
			a.history(w, r, v, "This profile is not available. Nothing changed.", http.StatusUnprocessableEntity)
			return
		}
		err = a.db.Remember(r.Context(), v, chosen.Ref, time.Now())
	default:
		http.Error(w, "Invalid request", 400)
		return
	}
	if err != nil {
		http.Error(w, "Could not save the profile preference", 500)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
