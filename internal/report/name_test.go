package report

import (
	"bytes"
	"compress/zlib"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

const alias = "VIN ending 0001"

func TestName(t *testing.T) {
	for in, want := range map[string]string{
		"  Road trip 21.12.26 \t": "Road trip 21.12.26",
		"":                        "",
		"   ":                     "",
		"Fahrt nach München €":    "Fahrt nach München €",
		strings.Repeat("ä", 80):   strings.Repeat("ä", 80),
	} {
		if got, err := Name(in); err != nil || got != want {
			t.Errorf("Name(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{strings.Repeat("x", 81), "a\nb", "a\x00b", "東京", "trip \xff", "a\u200bb"} {
		if _, err := Name(in); err == nil {
			t.Errorf("accepted %q", in)
		}
	}
}

// text inflates every content stream, so tests can search the PDF for rendered strings.
func text(t *testing.T, pdf []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	for _, m := range regexp.MustCompile(`(?s)stream\r?\n(.*?)endstream`).FindAllSubmatch(pdf, -1) {
		r, err := zlib.NewReader(bytes.NewReader(m[1]))
		if err != nil {
			out.Write(m[1])
			continue
		}
		_, _ = io.Copy(&out, r)
	}
	return out.Bytes()
}

func TestPDFShowsName(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/snapshot.txt")
	if err != nil {
		t.Fatal(err)
	}
	r, err := battery.Analyze([]string{string(raw)})
	if err != nil {
		t.Fatal(err)
	}
	named, err := PDF(store.Entry{Alias: alias, Name: "Fahrt nach München", Report: r}, false, nil)
	if err != nil || !bytes.Contains(text(t, named), []byte("(Fahrt nach M\xfcnchen   /   "+alias+")")) {
		t.Fatal("named PDF lacks the name", err)
	}
	plain, err := PDF(store.Entry{Alias: alias, Report: r}, false, nil)
	if err != nil || !bytes.Contains(text(t, plain), []byte("(Snapshot   /   "+alias+")")) {
		t.Fatal("unnamed PDF lacks the generic label", err)
	}
}
