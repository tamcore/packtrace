package server

import (
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

const landing = "landing"

// profileText matches the places that name the profile. Each must say that nobody confirmed it.
var profileText = regexp.MustCompile(`(?s)<h2>Vehicle profile</h2>.*?nobody confirmed it.*?</section>|` +
	`skoda-enyaq-77@3 with signal mapping skoda-enyaq-en@3\. Detected from the export\. No user confirmed it\.|` +
	`Škoda Enyaq, detected in the export, not confirmed ·`)

// profileList offers every known variant and preselects none.
var profileList = regexp.MustCompile(`(?s)<select id="profile" name="profile"[^>]*>\s*<option value="">.*?</select>`)

func TestVehicleNeutralCopy(t *testing.T) {
	h, _ := app(t)
	start := check(t, h, httptest.NewRequest("GET", "/", nil), 200)
	c := login(t, h, testVIN)
	empty := check(t, h, visit("/", c), 200)
	bad := check(t, h, upload(t, c, "Unknown sensor: 30 V"), 422)
	raw, err := os.ReadFile("../../testdata/snapshot.txt")
	if err != nil {
		t.Fatal(err)
	}
	saved := check(t, h, upload(t, c, string(raw)), 303)
	path := saved.Header().Get("Location")
	for name, page := range map[string]string{
		landing:        start.Body.String(),
		"empty":        empty.Body.String(),
		"error":        bad.Body.String(),
		"history":      check(t, h, visit("/", c), 200).Body.String(),
		"original":     check(t, h, visit(path, c), 200).Body.String(),
		"recalculated": check(t, h, visit(path+"/latest", c), 200).Body.String(),
	} {
		isReport := name == "original" || name == "recalculated"
		want := 1
		if name == landing {
			want = 0
		} else if isReport {
			want = 2
		}
		if found := len(profileText.FindAllString(page, -1)); found != want {
			t.Errorf("%s names the profile %d times", name, found)
		}
		page = profileList.ReplaceAllString(profileText.ReplaceAllString(page, ""), "")
		for _, model := range []string{"enyaq", "škoda", "skoda"} {
			if strings.Contains(strings.ToLower(page), model) {
				t.Errorf("%s assumes a vehicle model", name)
			}
		}
		if strings.Contains(page, "77 kWh") || strings.Contains(page, "No benchmark") != isReport {
			t.Errorf("%s must show no fixed capacity and the missing benchmark only on reports", name)
		}
	}
}
