// Package ui embeds same-origin templates and styles.
package ui

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"slices"
	"strconv"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/version"
)

//go:embed index.html
var markup string

//go:embed review.html
var review string

//go:embed app.css
var stylesheet string

//go:embed theme.js
var script string

// Choice is the profile for the next import. Known is false when this build does not contain it.
type Choice struct {
	battery.Ref
	Variant           battery.Variant
	Remembered, Known bool
}

// Review asks for the profile of an upload that is not saved yet.
type Review struct {
	ID      string
	Minutes int
	battery.Match
}

type View struct {
	Entry                  *store.Entry
	History                []store.Entry
	Suffix, Error, Binding string
	Latest, Protected      bool
	// Fixed marks a report whose profile this build cannot recalculate.
	Fixed  bool
	Next   Choice
	Limits []battery.Line
	Review *Review
	// Waits marks an upload that still needs a decision.
	Waits    bool
	Variants []battery.Variant
}

// Lost reports that the remembered profile cannot read the upload under review.
func (v View) Lost() bool {
	return v.Next.Remembered && !slices.ContainsFunc(v.Review.Fits,
		func(f battery.Fit) bool { return f.Ref == v.Next.Ref })
}

// shade is the CSS class of a tile or legend entry, from s0 (far below the average) to s6 (far above).
func shade(n int) string { return fmt.Sprintf("s%d", n+battery.MaxShade) }

func New() *template.Template {
	funcs := template.FuncMap{"shade": shade, "mv": func(v float64) float64 { return v * 1000 },
		"version": func() string { return version.Version },
		"exact":   func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }}
	return template.Must(template.New("app").Funcs(funcs).Parse(markup + review))
}

func CSS(w http.ResponseWriter, _ *http.Request) {
	serve(w, "text/css; charset=utf-8", stylesheet)
}

func Script(w http.ResponseWriter, _ *http.Request) {
	serve(w, "text/javascript; charset=utf-8", script)
}

func serve(w http.ResponseWriter, contentType, body string) {
	w.Header().Set("Content-Type", contentType)
	_, _ = io.WriteString(w, body)
}

func Render(w http.ResponseWriter, t *template.Template, v View, status int) {
	var buf bytes.Buffer
	if err := t.Execute(&buf, v); err != nil {
		http.Error(w, "Could not render report", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}
