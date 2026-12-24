package brctest

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCanariesCoverLocation(t *testing.T) {
	for _, v := range []float64{Position, Longitude, Altitude} {
		for _, field := range []string{number(v), number(-v), fmt.Sprintf("%.1f", v)} {
			if !slices.ContainsFunc(Canaries, func(c string) bool { return strings.Contains(field, c) }) {
				t.Errorf("nobody would find %q", field)
			}
		}
	}
	src := FromLong("0;Charge;80;%\n60;Charge;70;%\n", time.Time{}).WithLocation()
	for _, csv := range []string{src.Long(), src.Wide(",")} {
		for _, v := range []float64{Position, Longitude, Altitude} {
			if !strings.Contains(csv, number(v)) {
				t.Errorf("no %v in %q", v, csv)
			}
		}
	}
}
