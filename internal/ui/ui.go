// Package ui embeds same-origin templates and styles.
package ui

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"math"
	"net/http"
	"strconv"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/version"
)

//go:embed index.html
var markup string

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

type View struct {
	Entry                  *store.Entry
	History                []store.Entry
	Suffix, Error, Binding string
	Latest, Protected      bool
	// Fixed marks a report whose profile this build cannot recalculate.
	Fixed  bool
	Next   Choice
	Limits []battery.Line
}

type tile struct {
	ID           int
	Value, Shade string
}

func tiles(g battery.Grid, cell bool) []tile {
	a := make([]tile, len(g.Values))
	coarse := isCoarse(g)
	for i, v := range g.Values {
		a[i] = tile{i + 1, "–", "missing"}
		if i >= len(g.Present) || !g.Present[i] {
			continue
		}
		rank := int(4 * (v - g.Min) / max(.001, g.Span()))
		a[i].Shade = fmt.Sprintf("s%d", rank)
		a[i].Value = fmt.Sprintf("%.2f", v)
		if cell && !coarse {
			a[i].Value = fmt.Sprintf("%.3f", v)
		}
	}
	return a
}

func isCoarse(g battery.Grid) bool {
	for _, v := range g.Values {
		if math.Abs(math.Round(100*v)-100*v) > 1e-6 {
			return false
		}
	}
	return true
}

func New() *template.Template {
	funcs := template.FuncMap{"tiles": tiles, "mv": func(v float64) float64 { return v * 1000 },
		"version": func() string { return version.Version },
		"exact":   func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }}
	return template.Must(template.New("app").Funcs(funcs).Parse(markup))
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
