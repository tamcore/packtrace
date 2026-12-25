package ui

import (
	_ "embed"
	"net/url"
	"strconv"

	"github.com/tamcore/packtrace/internal/store"
)

//go:embed listing.html
var listing string

// Listing is one page of the reports and battery tests of several vehicles. Vehicle is the ID of the selected one, or
// empty for all.
type Listing struct {
	Path, Vehicle string
	Items         []store.Item
	Total, Number int
}

// Last is the number of the last page. An empty list has one page.
func (l Listing) Last() int { return max(1, (l.Total+store.PageSize-1)/store.PageSize) }

func (l Listing) Newer() string { return l.to(l.Number - 1) }

func (l Listing) Older() string { return l.to(l.Number + 1) }

// to returns the address of a page, or nothing if it does not exist.
func (l Listing) to(number int) string {
	if number < 1 || number > l.Last() {
		return ""
	}
	q := url.Values{"page": {strconv.Itoa(number)}}
	if l.Vehicle != "" {
		q.Set("vehicle", l.Vehicle)
	}
	return l.Path + "?" + q.Encode()
}
