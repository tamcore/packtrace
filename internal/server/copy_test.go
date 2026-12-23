package server

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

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
		"start":        start.Body.String(),
		"empty":        empty.Body.String(),
		"error":        bad.Body.String(),
		"history":      check(t, h, visit("/", c), 200).Body.String(),
		"original":     check(t, h, visit(path, c), 200).Body.String(),
		"recalculated": check(t, h, visit(path+"/latest", c), 200).Body.String(),
	} {
		for _, model := range []string{"enyaq", "škoda", "skoda"} {
			if strings.Contains(strings.ToLower(page), model) {
				t.Errorf("%s assumes a vehicle model", name)
			}
		}
		isReport := name == "original" || name == "recalculated"
		if strings.Contains(page, "77 kWh") || strings.Contains(page, "No benchmark") != isReport {
			t.Errorf("%s must show no fixed capacity and the missing benchmark only on reports", name)
		}
	}
}
