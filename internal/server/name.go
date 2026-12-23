package server

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/tamcore/packtrace/internal/report"
)

func (a appServer) rename(w http.ResponseWriter, r *http.Request) {
	v, ok := a.vehicle(r)
	if !ok {
		http.Error(w, "Open the vehicle again", http.StatusUnauthorized)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if r.ParseForm() != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	if r.PostForm.Get("binding") != binding(r) {
		http.Error(w, "Vehicle changed. Refresh first.", http.StatusConflict)
		return
	}
	name, err := report.Name(r.PostForm.Get("name"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	id := r.PathValue("id")
	err = a.db.Rename(r.Context(), v, id, name)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Could not rename report", 500)
		return
	}
	http.Redirect(w, r, "/reports/"+id, http.StatusSeeOther)
}
