package server

import (
	"compress/zlib"
	"io"
	"regexp"
	"strings"
	"testing"
)

var pdfStreams = regexp.MustCompile(`(?s)stream\r?\n(.*?)\r?\nendstream`)

// printed returns the raw bytes of a PDF, which hold its metadata, and the text of all pages.
func printed(t *testing.T, pdf string) string {
	t.Helper()
	var out strings.Builder
	out.WriteString(pdf)
	for _, m := range pdfStreams.FindAllStringSubmatch(pdf, -1) {
		r, err := zlib.NewReader(strings.NewReader(m[1]))
		if err != nil {
			continue
		}
		if _, err = io.Copy(&out, r); err != nil {
			t.Fatal(err)
		}
	}
	return out.String()
}

// Two vehicles with the same VIN suffix download every copy into one folder.
func TestDownloadNames(t *testing.T) {
	h, _ := app(t)
	stranger, private := login(t, h, "TEST0000000000002"), map[string]bool{}
	for _, vin := range []string{testVIN, siblingVIN} {
		c := login(t, h, vin)
		path := check(t, h, uploadNamed(t, c, "Trip Anna", fixture(t, "midtrip.csv")), 303).Header().Get("Location")
		id := strings.TrimPrefix(path, "/reports/")
		for _, p := range []struct {
			query, name string
			sanitized   bool
		}{
			{"/pdf?interval=1", "packtrace-private-saved-" + id, false},
			{"/latest/pdf?interval=1", "packtrace-private-recalculated-" + id, false},
			{"/pdf?interval=1&sanitized=1", "packtrace-sanitized-saved", true},
			{"/latest/pdf?interval=1&sanitized=1", "packtrace-sanitized-recalculated", true},
		} {
			w := check(t, h, visit(path+p.query, c), 200)
			if got := w.Header().Get("Content-Disposition"); got != `attachment; filename="`+p.name+`.pdf"` {
				t.Errorf("%s: %s", p.query, got)
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("%s may be cached", p.query)
			}
			text := printed(t, w.Body.String())
			contains(t, text, "Interval 2 of 3")
			for _, s := range []string{"Trip Anna", "VIN ending", "Imported"} {
				if strings.Contains(text, s) == p.sanitized {
					t.Errorf("%s: wrong handling of %q", p.query, s)
				}
			}
			if private[p.name] {
				t.Errorf("%s names two reports", p.name)
			}
			private[p.name] = !p.sanitized
			check(t, h, visit(path+p.query, stranger), 404)
		}
	}
}

func TestDownloadActionsExplainThemselves(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := imported(t, h, c, fixture(t, "midtrip.csv"))
	for _, p := range []string{path, path + "/latest"} {
		contains(t, page(t, h, c, p+"?interval=1"), "Interval 2 of 3",
			`href="`+p+`/pdf?interval=1" aria-describedby="private-note">Private PDF`,
			`href="`+p+`/pdf?interval=1&amp;sanitized=1" aria-describedby="sanitized-note">Sanitized PDF for sharing`,
			`id="private-note"`, `id="sanitized-note"`, "Omits the report name, the VIN characters")
	}
}
