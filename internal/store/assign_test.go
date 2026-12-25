package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// place is the source of an assignment, with an admin and an account that gets the entries.
type place struct {
	db            *Store
	admin, target person
	from          history
}

const (
	fromVIN     = "VIN history"
	fromAccount = "another account"
	carTable    = "vehicles"
)

// places are the three kinds of a source. Each one has two reports and one test.
func places(t *testing.T) map[string]func(*testing.T) place {
	t.Helper()
	car, _ := vehicles(t)
	start := func(t *testing.T, source func(*Store) history) place {
		db := openDB(t, t.TempDir())
		p := place{db, join(t, db, adminLogin, RoleAdmin), join(t, db, "target", RoleUser), source(db)}
		seed(t, db, p.from.v, time.Unix(0, 0))
		return p
	}
	ofAccount := func(t *testing.T) place {
		return start(t, func(db *Store) history { return accountHistory(t, db, ownLogin, car) })
	}
	return map[string]func(*testing.T) place{
		fromVIN: func(t *testing.T) place {
			return start(t, func(db *Store) history { return vinHistory(t, db, car) })
		},
		fromAccount: ofAccount,
		"deleted account": func(t *testing.T) place {
			p := ofAccount(t)
			if err := p.db.DeleteAccount(t.Context(), p.admin.token, p.from.v.Owner, time.Now()); err != nil {
				t.Fatal(err)
			}
			p.from.v.Owner = ""
			return p
		},
	}
}

func (p place) both() Selection {
	return Selection{Vehicle{Key: p.from.v.Key, Owner: p.from.v.Owner}, []string{p.from.report}, []string{p.from.entry}}
}

func (p place) assign(t *testing.T, sel Selection) (Vehicle, error) {
	car, _ := vehicles(t)
	return p.db.Assign(t.Context(), p.admin.token, sel, p.target.ID, car, time.Now())
}

// has adds the vehicle and an equal recording to the account.
func (p person) has(t *testing.T, db *Store) Vehicle {
	t.Helper()
	car, _ := vehicles(t)
	v, err := db.AddVehicle(t.Context(), p.token, p.ID, car, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	seed(t, db, v, time.Now())
	return v
}

// relocated returns the rows with the new owner and vehicle in the rows that name one of the IDs.
func relocated(rows []string, from, to Vehicle, ids ...string) []string {
	old := from.Owner
	if old == "" {
		old = "<nil>"
	}
	out := slices.Clone(rows)
	for i, row := range out {
		if slices.ContainsFunc(ids, func(id string) bool { return strings.Contains(row, id) }) {
			out[i] = strings.Replace(strings.ReplaceAll(row, from.Key, to.Key), old, to.Owner, 1)
		}
	}
	slices.Sort(out)
	return out
}

func TestAssignmentMovesOnlyTheSelectedEntries(t *testing.T) {
	for name, prepare := range places(t) {
		for _, has := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, account has the VIN %v", name, has), func(t *testing.T) {
				p := prepare(t)
				var own Vehicle
				if has {
					own = p.target.has(t, p.db)
				}
				before := p.rows(t)
				to, err := p.assign(t, p.both())
				if err != nil || to.Owner != p.target.ID || to.Number != 1 || has && to != own {
					t.Fatal(to, err)
				}
				p.wantOnly(t, to, before, p.rows(t))
				if err = sameOwners(t.Context(), p.db.db.pool); err != nil {
					t.Error(err)
				}
			})
		}
	}
}

func (p place) rows(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{carTable: dump(t, p.db.db.pool, carTable)}
	for _, table := range replacedTables {
		out[table] = dump(t, p.db.db.pool, table)
	}
	return out
}

// wantOnly checks that only the selected entries have moved to the vehicle.
func (p place) wantOnly(t *testing.T, to Vehicle, before, after map[string][]string) {
	t.Helper()
	for table, got := range after {
		want := before[table]
		switch table {
		case carTable: // can have a new one
			got = slices.DeleteFunc(got, func(row string) bool { return !slices.Contains(want, row) })
		case "profile_preferences":
		default:
			want = relocated(want, p.from.v, to, p.from.report, p.from.entry)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: got\n%s\nwant\n%s", table, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}

func TestLastAssignmentRemovesTheProfileOfTheSource(t *testing.T) {
	const remembered = "SELECT vehicle FROM profile_preferences"
	for name, prepare := range places(t) {
		t.Run(name, func(t *testing.T) {
			p := prepare(t)
			from := p.both().From
			list, err := p.db.List(t.Context(), from)
			if err != nil || len(list) != 2 {
				t.Fatal(list, err)
			}
			for i, e := range list {
				if rows := lines(t, p.db.db, remembered); len(rows) != 1 {
					t.Fatal("before report", i, rows)
				}
				if _, err = p.assign(t, Selection{From: from, Reports: []string{e.ID}}); err != nil {
					t.Fatal(err)
				}
			}
			if rows := lines(t, p.db.db, remembered); len(rows) != 0 {
				t.Error("the profile stays", rows)
			}
		})
	}
}

// refusals are callers and selections that must change nothing.
func (p place) refusals(t *testing.T) map[string]func() error {
	car, sibling := vehicles(t)
	assign := func(token, account string, car Vehicle, change func(*Selection)) func() error {
		return func() error {
			sel := p.both()
			change(&sel)
			_, err := p.db.Assign(t.Context(), token, sel, account, car, time.Now())
			return err
		}
	}
	wrong := func(change func(*Selection)) func() error { return assign(p.admin.token, p.target.ID, car, change) }
	same := func(*Selection) {}
	out := map[string]func() error{
		RoleUser:          assign(p.target.token, p.target.ID, car, same),
		"no session":      assign("", p.target.ID, car, same),
		"unknown account": assign(p.admin.token, newReportID(), car, same),
		"no account":      assign(p.admin.token, "", car, same),
		"empty selection": wrong(func(s *Selection) { s.Reports, s.Tests = nil, nil }),
		"another vehicle": assign(p.admin.token, p.target.ID, sibling, func(s *Selection) { s.From.Key = sibling.Key }),
		"another owner":   wrong(func(s *Selection) { s.From.Owner = p.admin.ID }),
	}
	for _, id := range []string{"", "\x00", "x", newReportID(), randomID(), p.from.entry} {
		out["report "+id] = wrong(func(s *Selection) { s.Reports = append(s.Reports, id) })
	}
	for _, id := range []string{"", "\xff", newReportID(), randomID(), p.from.report} {
		out["test "+id] = wrong(func(s *Selection) { s.Tests = append(s.Tests, id) })
	}
	if p.from.v.Key == car.Key {
		out["wrong VIN"] = assign(p.admin.token, p.target.ID, sibling, same)
		out["no VIN"] = assign(p.admin.token, p.target.ID, Vehicle{}, same)
	}
	return out
}

func TestRefusedAssignmentChangesNothing(t *testing.T) {
	for name, prepare := range places(t) {
		t.Run(name, func(t *testing.T) {
			p := prepare(t)
			before := state(t, p.db.db.pool)
			for what, try := range p.refusals(t) {
				err := try()
				if !errors.Is(err, ErrMoved) && !errors.Is(err, ErrDenied) && !errors.Is(err, ErrWrongVIN) {
					t.Errorf("%q: %v", what, err)
				}
			}
			wantState(t, p.db.db.pool, before)
		})
	}
}

func TestAssignmentEndsTheAccessOfTheEarlierOwner(t *testing.T) {
	for name, prepare := range places(t) {
		t.Run(name, func(t *testing.T) {
			p := prepare(t)
			ctx, now := t.Context(), time.Now()
			_, sibling := cars(t, p.db)
			neighbour, earlier := session(t, p.db, sibling), session(t, p.db, p.from.v)
			if _, err := p.assign(t, p.both()); err != nil {
				t.Fatal(err)
			}
			if _, err := p.db.SessionEnd(ctx, earlier, now); !errors.Is(err, sql.ErrNoRows) {
				t.Error("the earlier owner still has a session", err)
			}
			for who, token := range map[string]string{"target": p.target.token, "admin": p.admin.token,
				"neighbour": neighbour} {
				if _, err := p.db.SessionEnd(ctx, token, now); err != nil {
					t.Error("ended the session of", who, err)
				}
			}
		})
	}
}

func TestInterruptedAssignmentChangesNothing(t *testing.T) {
	events := map[string]string{carTable: "AFTER INSERT"}
	for _, table := range append([]string{reportTable, testTable}, entryTables...) {
		events[table] = "AFTER UPDATE"
	}
	const grants = "account_sessions"
	events[grants] = "AFTER DELETE" // the sessions of the earlier owner, which is the last step
	for table, event := range events {
		source := fromVIN
		if table == grants {
			source = fromAccount
		}
		t.Run(table, func(t *testing.T) {
			p := places(t)[source](t)
			session(t, p.db, p.from.v)
			before := state(t, p.db.db.pool)
			release := trap(t, p.db, event, table)
			_, err := p.assign(t, p.both())
			release()
			if err == nil || errors.Is(err, ErrMoved) {
				t.Fatal("the test did not stop the assignment", err)
			}
			wantState(t, p.db.db.pool, before)
			if _, err = p.assign(t, p.both()); err != nil {
				t.Error("not possible afterwards", err)
			}
		})
	}
}

func TestOnlyOneOfSimultaneousAssignmentsWins(t *testing.T) {
	one, two := servers(t)
	car, _ := vehicles(t)
	admin := join(t, one, adminLogin, RoleAdmin)
	a, b := join(t, one, ownLogin, RoleUser), join(t, one, otherLogin, RoleUser)
	for range 5 {
		sel := Selection{From: Vehicle{Key: car.Key}, Reports: []string{seed(t, one, car, time.Now())}}
		done := make(chan error, 3)
		for id, db := range map[string]*Store{a.ID: one, b.ID: two} {
			go func() {
				_, err := db.Assign(t.Context(), admin.token, sel, id, car, time.Now())
				done <- err
			}()
		}
		go func() { done <- two.DeleteUnowned(t.Context(), admin.token, sel, time.Now()) }()
		won := 0
		for range 3 {
			switch err := <-done; {
			case err == nil:
				won++
			case !errors.Is(err, ErrMoved):
				t.Error(err)
			}
		}
		if won != 1 {
			t.Error("winners:", won)
		}
	}
}

func TestDeleteUnowned(t *testing.T) {
	for name, prepare := range places(t) {
		t.Run(name, func(t *testing.T) {
			p := prepare(t)
			ctx, now := t.Context(), time.Now()
			p.target.has(t, p.db)
			before, more := state(t, p.db.db.pool), p.both()
			more.Tests = append(more.Tests, randomID())
			_, foreign := vehicles(t)
			elsewhere := Selection{From: foreign, Reports: p.both().Reports}
			for what, err := range map[string]error{
				"user":             p.db.DeleteUnowned(ctx, p.target.token, p.both(), now),
				"no session":       p.db.DeleteUnowned(ctx, "", p.both(), now),
				"one unknown test": p.db.DeleteUnowned(ctx, p.admin.token, more, now),
				"another vehicle":  p.db.DeleteUnowned(ctx, p.admin.token, elsewhere, now),
			} {
				if !errors.Is(err, ErrMoved) && !errors.Is(err, ErrDenied) {
					t.Error(what, err)
				}
			}
			wantState(t, p.db.db.pool, before)
			err := p.db.DeleteUnowned(ctx, p.admin.token, p.both(), now)
			if p.from.v.Owner != "" {
				if !errors.Is(err, ErrMoved) {
					t.Error("deleted a report of an account", err)
				}
				wantState(t, p.db.db.pool, before)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range state(t, p.db.db.pool) {
				if strings.Contains(row, p.from.report) || strings.Contains(row, p.from.entry) {
					t.Error("a row stays", row)
				}
			}
			if rows := lines(t, p.db.db, "SELECT id FROM reports"); len(rows) != 2 {
				t.Error("other reports are gone", rows)
			}
		})
	}
}

func TestSameRecordings(t *testing.T) {
	car, _ := vehicles(t)
	for name, prepare := range places(t) {
		t.Run(name, func(t *testing.T) {
			p := prepare(t)
			ask := func(account string) []string {
				same, err := p.db.SameRecordings(t.Context(), p.both(), account, car)
				if err != nil {
					t.Fatal(err)
				}
				return same
			}
			if same := ask(p.target.ID); len(same) != 0 {
				t.Error("an account without reports has", same)
			}
			p.target.has(t, p.db)
			if same := ask(p.admin.ID); len(same) != 0 {
				t.Error("found a recording of another account", same)
			}
			for table, want := range map[string]int{"same": 1, "other": 0} {
				put(t, p.db.db.pool, "UPDATE reports SET first_export=?,second_export=NULL WHERE id=?", []byte("same"),
					p.from.report)
				put(t, p.db.db.pool, "UPDATE reports SET first_export=?,second_export=NULL WHERE owner=?", []byte(table),
					p.target.ID)
				if same := ask(p.target.ID); len(same) != want {
					t.Errorf("%s recording: %v", table, same)
				}
			}
		})
	}
}

// adminWrites has the methods that move or delete entries for an admin.
func adminWrites(t *testing.T, db *Store, now time.Time) map[string]func(string) error {
	t.Helper()
	admin, target := join(t, db, "mover", RoleAdmin), join(t, db, "receiver", RoleUser)
	car, _ := vehicles(t)
	sel := Selection{From: Vehicle{Key: car.Key}, Reports: []string{seed(t, db, car, now)}}
	return map[string]func(string) error{
		"Assign": func(string) error {
			_, err := db.Assign(t.Context(), admin.token, sel, target.ID, car, now)
			return err
		},
		"DeleteUnowned": func(string) error { return db.DeleteUnowned(t.Context(), admin.token, sel, now) },
	}
}
