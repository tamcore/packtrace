package server

import (
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/store"
)

// The label, the button and the field have the order of the page, so the focus and a screen reader follow it.
var vinField = regexp.MustCompile(`(?s)<div class="vin"><label for="([^"]*)">Vehicle identification number</label>\s*` +
	`(<button [^>]*>Paste VIN</button></div>)\s*(<input id="[^"]*" name="vin"[^>]*>)\s*(<p [^>]*></p>)`)

// Without the script, the page must stay as it is, so the button is hidden. It must never submit the form.
func TestEveryVINFieldHasAPasteButton(t *testing.T) {
	h, _ := app(t)
	start := check(t, h, httptest.NewRequest("GET", "/", nil), http.StatusOK)
	if policy := start.Header().Get("Permissions-Policy"); policy != "" {
		t.Errorf("a policy can forbid the clipboard: %q", policy)
	}
	c, _ := parked(t, h, nativeFor(t, "").BRC())
	for _, p := range []struct {
		body string
		want []string
	}{{start.Body.String(), []string{fieldVIN, "setup-vin"}}, {page(t, h, c, dropPath), []string{fieldVIN}}} {
		contains(t, p.body, `<script src="/static/paste.js"></script>`)
		fields := vinField.FindAllStringSubmatch(p.body, -1)
		if len(fields) != len(p.want) || strings.Count(p.body, `name="vin"`) != len(p.want) {
			t.Fatalf("%d VIN fields with a button, want %v", len(fields), p.want)
		}
		for i, id := range p.want {
			contains(t, fields[i][3], `id="`+id+`"`, id+`-paste"`)
			contains(t, fields[i][2], `type="button"`, ` hidden>`, `aria-controls="`+id+`"`)
			contains(t, fields[i][4], `id="`+id+`-paste"`, `role="status"`)
		}
	}
}

// The script checks a pasted VIN with the pattern of the field.
func TestVINPatternEqualsTheServerRule(t *testing.T) {
	h, _ := app(t)
	body := check(t, h, httptest.NewRequest("GET", "/", nil), http.StatusOK).Body.String()
	patterns := regexp.MustCompile(`name="vin"[^>]* pattern="([^"]*)"`).FindAllStringSubmatch(body, -1)
	if len(patterns) != 2 {
		t.Fatal(len(patterns))
	}
	for _, p := range patterns {
		field := regexp.MustCompile("^(?:" + html.UnescapeString(p[1]) + ")$")
		for r := range rune(128) {
			vin := testVIN[:16] + string(r)
			if _, ok := store.VehicleFor(vin); ok != field.MatchString(vin) {
				t.Errorf("%q: the server says %t", r, ok)
			}
		}
		for _, vin := range []string{"", testVIN[:16], testVIN + "2", testVIN + "\n" + siblingVIN} {
			if _, ok := store.VehicleFor(vin); ok || field.MatchString(vin) {
				t.Errorf("accepts %q", vin)
			}
		}
	}
}
