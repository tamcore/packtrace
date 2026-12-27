package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/brctest"
)

func TestLeafRecordingWithoutVIN(t *testing.T) {
	const mapping = "nissan-leaf-ze1-en@1"
	h, db := app(t)
	c, sibling := login(t, h, testVIN), login(t, h, siblingVIN)
	rec := brctest.Recording{Start: recorded, Model: "Nissan Leaf ZE1 (2017-2025)"}
	rec.Add(0, brctest.Channel{Label: "Total Battery Voltage", Unit: "V"}, 384.12)
	rec.Add(1, brctest.Channel{Label: "Cell Voltage 1", Unit: "mV"}, 4001)
	rec.Add(1, brctest.Channel{Label: "Cell Voltage 2", Unit: "mV"}, 3998)
	rec.Add(2, brctest.Channel{Label: "Battery Temperature 1", Unit: "℃"}, 21.25)
	src := rec.WithLocation().BRC()
	id := asked(t, h, c, src)
	body := page(t, h, c, reviewPath)
	contains(t, body, "no valid VIN", "Nissan Leaf ZE1 recording, unknown pack", `value="unknown:`+mapping+`"`)
	lacks(t, body, unknownMapping, assumedPack)
	noCanary(t, "review", body)
	check(t, h, answer(c, id, saveAction, defaultProfile), http.StatusUnprocessableEntity)
	reply := check(t, h, answer(c, id, saveAction, "unknown:"+mapping), http.StatusSeeOther)
	path := reply.Header().Get("Location")
	for _, p := range reportPages(path) {
		text := page(t, h, c, p)
		if strings.HasSuffix(p, "/pdf") {
			text = printed(t, text)
		}
		contains(t, text, mapping, "Nissan Leaf", "no verified energy counters", "384.12 V", "4.001", "3.998",
			"3 mV", "21.25")
		lacks(t, text, assumedPack, "skoda-enyaq", "of 96", "of 24")
		noCanary(t, p, text)
		check(t, h, visit(p, sibling), http.StatusNotFound)
	}
	e, raw := entry(t, db, path)
	if e.Profile.Provenance != battery.Unidentified || e.Profile.Capacity != nil || len(raw) != 1 || raw[0] != src {
		t.Fatal("expected a single unmodified recording without an assumed pack")
	}
}

func TestPublicLeafRecording(t *testing.T) {
	_, db := app(t)
	h := New(db, false)
	rec := brctest.Recording{Start: recorded, Model: "Nissan Leaf ZE0/AZE0 (2010-2017)"}
	rec.Add(1, brctest.Channel{Label: "Battery voltage", Unit: "V"}, 384.32)
	rec.Add(1, brctest.Channel{Label: "Cell #1", Unit: "mV"}, 4006)
	rec.Add(1, brctest.Channel{Label: "Cell #1 shunt"}, 1)
	w := check(t, h, public(t, rec.WithLocation().BRC()), http.StatusSeeOther)
	c := cookieOf(t, w, dropCookie)
	body := page(t, h, c, publicPath)
	contains(t, body, "Nissan Leaf ZE0/AZE0 recording, unknown pack")
	lacks(t, body, assumedPack)
	id := importID.FindStringSubmatch(body)[1]
	w = check(t, h, publicAnswer(c, id, saveAction, "unknown:nissan-leaf-ze0-en@1"), http.StatusSeeOther)
	path := w.Header().Get("Location")
	if !strings.HasPrefix(path, linkPath) || filed(t, db) != 1 {
		t.Fatal("expected one public report")
	}
	body = check(t, h, anyone(path), http.StatusOK).Body.String()
	contains(t, body, "384.32 V", "4.006 V", "Nissan Leaf")
	lacks(t, body, assumedPack, "/reports/", trendPath, "Cell #1 shunt")
	noCanary(t, "public Leaf", body)
}
