package report

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-pdf/fpdf"
)

const maxName = 80

var (
	errNameLength = errors.New("use at most 80 characters for the report name")
	errNameChars  = errors.New("use only Western European letters, digits and punctuation in the report name")
)

// latin1 converts to the code page of the built-in PDF fonts. Unsupported runes become '.'.
func latin1(s string) string {
	return fpdf.New("P", "mm", "A4", "").UnicodeTranslatorFromDescriptor("")(s)
}

// Name trims a report name and checks that the PDF fonts can print it. An empty result clears the name.
func Name(s string) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > maxName {
		return "", errNameLength
	}
	encoded := latin1(s)
	for i, r := range []rune(s) {
		if !unicode.IsPrint(r) || r >= utf8.RuneSelf && encoded[i] == '.' {
			return "", errNameChars
		}
	}
	return s, nil
}
