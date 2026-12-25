package server

import "net/http"

// publicRoutes are for a visitor without an account.
func (a appServer) publicRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /upload", a.publish)
	m.HandleFunc("GET /upload", a.askPublic)
	m.HandleFunc("POST /upload/answer", a.answerPublic)
	m.HandleFunc("GET /r/{link}", a.linked)
	m.HandleFunc("GET /r/{link}/pdf", a.linked)
	m.HandleFunc("GET /r/{link}/latest", a.recalculated)
	m.HandleFunc("GET /r/{link}/latest/pdf", a.recalculated)
}
