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
	// Admin shows the place of each entry and leads to the pages of an admin. Logins has the owners by their IDs. Unowned
	// marks the list of the entries without an owner.
	Admin, Unowned bool
	Logins         map[string]string
}

// Report returns the address of a report for this reader.
func (l Listing) Report(id string) string { return View{Admin: l.Admin}.Report(id) }

// Test returns the address of a battery test for this reader.
func (l Listing) Test(id string) string {
	if l.Admin {
		return "/admin/tests/" + id
	}
	return "/tests/" + id
}

// Place names the vehicle, and for an admin also its owner.
func (l Listing) Place(v store.Vehicle) string {
	if l.Admin {
		return v.Place(l.Logins[v.Owner])
	}
	return v.Label()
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
	if l.Unowned {
		q.Set("owner", "none")
	}
	return l.Path + "?" + q.Encode()
}
