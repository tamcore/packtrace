package ui

import "github.com/tamcore/packtrace/internal/store"

// The actions of Move.
const (
	MoveAssign = "assign"
	MoveDelete = "delete"
)

// Move lets an admin select entries of one place, or asks to confirm the action.
type Move struct {
	Entry, Place   string // the address of the entry that opened the page, and the text of its place
	PlaceKey       string // comes back with the form, so that it applies only to this place
	Reports, Tests []Movable
	Hidden         int // entries that are not in the lists
	Accounts       []store.AccountEntry
	Target         store.Account
	VIN            string
	// AsksVIN marks a VIN history. Unowned marks entries that an admin can also delete.
	// Public marks a public report, which nobody can assign, because its VIN is unknown.
	AsksVIN, Unowned, Public bool
	Confirm                  string // the action, or empty for the selection
}

// Movable is an entry in a selection. Same means that the account has an equal recording.
type Movable struct {
	store.Filed
	Chosen, Same bool
}

// Page is the name of the page for its title.
func (m Move) Page() string {
	switch m.Confirm {
	case MoveAssign:
		return PageAssign
	case MoveDelete:
		return PageRemove
	}
	return PageMove
}

// Count is the number of selected entries.
func (m Move) Count() int {
	n := 0
	for _, list := range [][]Movable{m.Reports, m.Tests} {
		for _, e := range list {
			if e.Chosen {
				n++
			}
		}
	}
	return n
}

// Stay is the number of entries at the place that are not selected.
func (m Move) Stay() int { return len(m.Reports) + len(m.Tests) + m.Hidden - m.Count() }
