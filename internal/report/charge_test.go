package report

import (
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
)

const regenerationLimit = "One short drive showed signals consistent with regeneration. The amount recovered has not " +
	"been independently verified."

// The synthetic charge has both currents and both Ah counters of the shipped mapping.
func TestShippedChargeInHTMLAndPDF(t *testing.T) {
	e := confirmed(t, "charge.csv")
	if e.ChargeCheck == nil || e.ChargeCheck.Status != battery.Consistent {
		t.Fatalf("%+v", e.ChargeCheck)
	}
	const directions = "Start 120 A, charging; end 60 A, charging"
	page := htmlOf(e)
	for _, want := range []string{"<dt>Pack current</dt><dd>" + directions + " <span>",
		"<dt>Second current channel</dt><dd>" + directions + " <span>", "Charge cross-check", "60.00 Ah, I·t 60.00 Ah",
		regenerationLimit} {
		if !strings.Contains(page, want) {
			t.Errorf("HTML lacks %q", want)
		}
	}
	if strings.Contains(page, "-0.00") {
		t.Error("negative zero")
	}
	for _, sanitized := range []bool{false, true} {
		text := bodyText(t, e, sanitized)
		for _, want := range []string{"Pack current: " + directions, "Second current channel: " + directions,
			"Charge cross-check", regenerationLimit} {
			if !strings.Contains(text, drawnAs(want)) {
				t.Errorf("PDF lacks %q, sanitized=%v", want, sanitized)
			}
		}
	}
}
