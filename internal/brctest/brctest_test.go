package brctest

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// A short number can be a part of a timestamp, a size or a random ID, and then a test fails without a leak.
func TestCanariesCannotOccurByChance(t *testing.T) {
	for _, c := range Canaries {
		if strings.Trim(c, "0123456789abcdef") == "" {
			t.Errorf("%q has only hexadecimal digits", c)
		}
	}
}

func TestCanariesCoverEveryField(t *testing.T) {
	name, address, _ := strings.Cut(Adapter, " ")
	host, port, _ := strings.Cut(address, ":")
	for _, field := range []string{VIN, Vehicle, Model, name, host, port, Fault, Short, fmt.Sprintf("%.1f", Position)} {
		if !slices.ContainsFunc(Canaries, func(c string) bool { return strings.Contains(strings.ToLower(field), c) }) {
			t.Errorf("nobody would find %q", field)
		}
	}
}
