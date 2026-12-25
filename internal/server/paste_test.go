package server

import (
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/store"
)

// The label, the button and the field have the order of the page, so the focus and a screen reader follow it.
var vinField = regexp.MustCompile(`(?s)<div class="vin"><label for="([^"]*)">Vehicle identification number</label>\s*` +
	`(<button [^>]*>Paste VIN</button></div>)\s*(<input id="[^"]*" name="vin"[^>]*>)\s*(<p [^>]*></p>)`)

// Without the script, the page must stay as it is, so the button is hidden. It must never submit the form.
func TestVINFieldHasAPasteButton(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	_, body := unplaced(t, h, c, fixture(t, startFile))
	if policy := check(t, h, visit(reviewPath, c), http.StatusOK).Header().Get("Permissions-Policy"); policy != "" {
		t.Errorf("a policy can forbid the clipboard: %q", policy)
	}
	contains(t, body, `<script src="/static/paste.js"></script>`)
	field := vinField.FindStringSubmatch(body)
	if field == nil || strings.Count(body, `name="vin"`) != 1 {
		t.Fatal("want one VIN field with a button")
	}
	contains(t, field[3], `id="vin"`, `vin-paste"`)
	contains(t, field[2], `type="button"`, ` hidden>`, `aria-controls="vin"`)
	contains(t, field[4], `id="vin-paste"`, `role="status"`)
}

// The script checks a pasted VIN with the pattern of the field.
func TestVINPatternEqualsTheServerRule(t *testing.T) {
	h, _ := app(t)
	_, body := unplaced(t, h, login(t, h, testVIN), fixture(t, startFile))
	patterns := regexp.MustCompile(`name="vin"[^>]* pattern="([^"]*)"`).FindAllStringSubmatch(body, -1)
	if len(patterns) != 1 {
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
