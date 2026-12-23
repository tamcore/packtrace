package report

import (
	"bytes"
	"os"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

func TestPDF(t *testing.T) {
	for _, name := range []string{"drive.csv", "snapshot.txt"} {
		raw, err := os.ReadFile("../../testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		r, err := battery.Analyze([]string{string(raw)})
		if err != nil {
			t.Fatal(err)
		}
		b, err := PDF(store.Entry{Alias: "Test", Report: r})
		if err != nil || !bytes.HasPrefix(b, []byte("%PDF-")) || !bytes.Contains(b, []byte("%%EOF")) {
			t.Fatal(err)
		}
	}
}
