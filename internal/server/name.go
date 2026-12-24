package server

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/tamcore/packtrace/internal/report"
)

func (a appServer) rename(w http.ResponseWriter, r *http.Request) {
	v, ok := a.bound(w, r)
	if !ok {
		return
	}
	name, err := report.Name(r.PostForm.Get("name"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	id := r.PathValue("id")
	err = a.db.Rename(r.Context(), session(r), v, time.Now(), id, name)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if writeFailed(w, r, storeName, err, "Could not rename report") {
		return
	}
	http.Redirect(w, r, edited(id, r.PostForm), http.StatusSeeOther)
}
