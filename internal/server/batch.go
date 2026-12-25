package server

import (
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

const (
	aloneZIP      = "upload a ZIP archive without a second file"
	mixedVehicles = "the recordings in this archive belong to different vehicles. Nothing was saved. Import the " +
		"recordings of each vehicle separately, for example one .brc file at a time"
	unprovenPart = "recording %d of %d does not prove which vehicle it belongs to. Nothing was saved. Import the " +
		"recordings separately, one .brc file at a time. Reason: %w"
	namelessPart = "recording %d of %d has no valid VIN. Nothing was saved. Drop this .brc file on its own and enter " +
		"the VIN there. Then import the others without it"
	largeResult = "the result of this recording is larger than %d MiB, the limit for one report. It has %d intervals, " +
		"and Packtrace keeps the readings of all cell groups and sensors for both ends of each one. Nothing of it is " +
		"saved. Record shorter sessions, or export the recording as CSV and split it"
	largeResults = "the results of this archive are larger than %d MiB together, the limit for one upload. Nothing was " +
		"saved. Import the recordings in several smaller archives"
	leaveFirst = "Some recordings cannot be imported. Confirm that Packtrace leaves them out, or cancel."
)

// maxResults limits the results of one upload in bytes. They stay in memory until the save.
const maxResults = 16 * battery.MaxResult

// part is the input of one report. Every import has at least one.
type part struct {
	place   int // among the recordings of an archive
	files   []string
	match   battery.Match
	asked   bool            // the user selects the profile
	profile battery.Profile // without a provenance while the selection is missing
	fault   string          // why there can be no report
	result  battery.Report
	attempt string // the same ID in each attempt to save it
}

// load turns the files of a request into parts. It fails if no part can give a report.
func (a appServer) load(files []string) (pending, error) {
	if !slices.ContainsFunc(files, battery.IsArchive) {
		m, err := a.profiles.Match(files)
		return pending{parts: []part{{files: files, match: m}}}, err
	}
	if len(files) > 1 {
		return pending{}, errors.New(aloneZIP)
	}
	z, err := battery.Unpack(files[0])
	if err != nil {
		return pending{}, err
	}
	p := pending{total: z.Total, extras: z.Extras}
	for _, rec := range z.Recordings {
		t, err := part{place: rec.Place, files: []string{rec.Data}}, rec.Err
		if err == nil {
			t.match, err = a.profiles.Match(t.files)
		}
		if errors.Is(err, battery.ErrDamaged) && len(z.Recordings) > 1 {
			return pending{}, fmt.Errorf(unprovenPart, t.place, p.total, err)
		}
		if err != nil {
			t.fault = err.Error()
		}
		p.parts = append(p.parts, t)
	}
	return p, p.hopeless()
}

// identity is what the recordings of an import say about their vehicle.
type identity struct {
	owner         store.Vehicle
	known, native bool
}

// identify needs the same full VIN in every native recording of a batch, also in one that gives no report. It never
// derives a VIN from another recording. A CSV beside them already has a fault.
func (p pending) identify() (identity, error) {
	var id identity
	for _, t := range p.parts {
		vin, native, err := battery.EmbeddedVIN(t.files[0])
		if err != nil {
			return identity{}, err
		}
		if !native {
			continue
		}
		id.native = true
		v, known := store.VehicleFor(vin)
		switch {
		case known && id.known && v.Key != id.owner.Key:
			return identity{}, errors.New(mixedVehicles)
		case known:
			id.owner, id.known = v, true
		case len(p.parts) > 1:
			return identity{}, fmt.Errorf(namelessPart, t.place, p.total)
		}
	}
	return id, nil
}

// analyze fills in the results of all parts that have a profile. It keeps no result above the limits.
func (a appServer) analyze(p pending) (pending, error) {
	p.parts = slices.Clone(p.parts)
	total := 0
	for i := range p.parts {
		t := &p.parts[i]
		if t.fault != "" || t.profile.Provenance == "" {
			continue
		}
		r, size, err := a.sized(*t)
		if err != nil {
			t.fault = err.Error()
			continue
		}
		if total += size; total > maxResults {
			return p, fmt.Errorf(largeResults, maxResults>>20)
		}
		t.result = r
	}
	return p, p.hopeless()
}

// sized analyzes one part. A recalculation has no limit, because it saves nothing.
func (a appServer) sized(t part) (battery.Report, int, error) {
	r, err := a.profiles.Analyze(t.files, t.profile)
	if err != nil {
		return r, 0, err
	}
	size, err := r.Size()
	if err == nil && size > battery.MaxResult {
		err = fmt.Errorf(largeResult, battery.MaxResult>>20, len(r.Intervals))
	}
	return r, size, err
}

// answer applies the profile that the user selected to the parts of the question.
func (a appServer) answer(p pending, want string) (pending, error) {
	p.chosen, p.parts = want, slices.Clone(p.parts)
	for i := range p.parts {
		t := &p.parts[i]
		if !t.asked || t.fault != "" {
			continue
		}
		var err error
		if t.profile, err = a.pick(t.match, want); err != nil {
			return p, err
		}
		if s := t.match.Suggestion(); s != nil && s.Ref == t.profile.Variant {
			t.profile.Provenance = battery.Confirmed
		}
	}
	return a.analyze(p)
}

// hopeless returns the reasons if no part can give a report.
func (p pending) hopeless() error {
	reasons := map[string][]int{}
	var order []string
	for _, t := range p.parts {
		if t.fault == "" {
			return nil
		}
		if reasons[t.fault] == nil {
			order = append(order, t.fault)
		}
		reasons[t.fault] = append(reasons[t.fault], t.place)
	}
	if len(p.parts) == 1 {
		return errors.New(p.parts[0].fault)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "none of the %d recordings can be imported. Nothing was saved.", len(p.parts))
	for _, why := range order {
		fmt.Fprintf(&b, " %s: %s.", capital(numbered(reasons[why])), strings.TrimSuffix(why, "."))
	}
	return errors.New(b.String())
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// numbered names recordings by their position, for example "recordings 1, 2 and 4".
func numbered(places []int) string {
	text := make([]string, len(places))
	for i, n := range places {
		text[i] = strconv.Itoa(n)
	}
	if last := len(text) - 1; last > 0 {
		return "recordings " + strings.Join(text[:last], ", ") + " and " + text[last]
	}
	return "recording " + text[0]
}

// natives counts the recordings that can name their vehicle.
func (p pending) natives() int {
	n := 0
	for _, t := range p.parts {
		if _, native, _ := battery.EmbeddedVIN(t.files[0]); native {
			n++
		}
	}
	return n
}

func (p pending) asks() bool {
	return slices.ContainsFunc(p.parts, func(t part) bool { return t.asked })
}

// faults lists the parts that give no report. Only the user who sent them sees the start times.
func (p pending) faults() []ui.Fault {
	var out []ui.Fault
	for _, t := range p.parts {
		if t.fault == "" {
			continue
		}
		out = append(out, ui.Fault{Place: t.place, Total: p.total, Reason: t.fault, Started: battery.StartOf(t.files[0])})
	}
	return out
}

// allowed reports whether the user confirmed every part that is left out.
func (p pending) allowed(confirmed string) bool {
	places := strings.Split(confirmed, ".")
	return !slices.ContainsFunc(p.faults(),
		func(f ui.Fault) bool { return !slices.Contains(places, strconv.Itoa(f.Place)) })
}

// inquiry describes the open questions of an import. All recordings of a batch share one answer.
func (a appServer) inquiry(p pending) (*ui.Review, error) {
	q := &ui.Review{ID: p.id, Nameless: p.nameless, Export: p.natives() == 0, Minutes: p.minutes(),
		Chosen: p.chosen, Faults: p.faults(), Notes: p.extras.Notes()}
	q.Usable = len(p.parts) - len(q.Faults)
	left := make([]string, len(q.Faults))
	out := make([]int, len(q.Faults))
	for i, f := range q.Faults {
		left[i], out[i] = strconv.Itoa(f.Place), f.Place
	}
	if len(out) > 0 {
		q.Left, q.LeftOut = strings.Join(left, "."), numbered(out)
	}
	var open []battery.Match
	var places []int
	for _, t := range p.parts {
		if t.asked {
			open, places = append(open, t.match), append(places, t.place)
		}
	}
	switch {
	case len(open) == 0:
		return q, nil
	case len(open) == 1:
		q.Match = open[0]
	default:
		var err error
		if q.Match, err = a.profiles.Join(open); err != nil {
			return nil, err
		}
	}
	if len(p.parts) > 1 {
		q.Asked = numbered(places)
	}
	return q, nil
}

// save stores all reports or none and opens the result.
func (a appServer) save(w http.ResponseWriter, r *http.Request, v store.Vehicle, p pending) {
	uploads := make([]store.Upload, 0, len(p.parts))
	for _, t := range p.parts {
		if t.fault == "" {
			uploads = append(uploads, store.Upload{Report: t.result, Profile: t.profile, Raw: t.files, Name: p.name,
				Attempt: t.attempt, Once: p.total > 0})
		}
	}
	slices.SortStableFunc(uploads, func(a, b store.Upload) int {
		return cmp.Compare(battery.StartOf(a.Raw[0]), battery.StartOf(b.Raw[0]))
	})
	reports, err := a.db.Import(r.Context(), session(r), v, time.Now(), uploads)
	if errors.Is(err, store.ErrDenied) {
		http.Error(w, signInAgain, http.StatusUnauthorized)
		return
	}
	if err != nil {
		fail(w, r, storeImport, notSaved, err)
		return
	}
	http.Redirect(w, r, a.outcome(r, v, p, reports), http.StatusSeeOther)
}

// outcome returns the page that shows an import: the report, or the history after a batch. A notice tells the user
// that the history already had the report.
func (a appServer) outcome(r *http.Request, v store.Vehicle, p pending, reports []store.Saved) string {
	b := ui.Batch{Faults: p.faults(), Extras: p.extras}
	for _, s := range reports {
		if s.Known {
			b.Known = append(b.Known, s.ID)
		} else {
			b.New = append(b.New, s.ID)
		}
	}
	to := home(v)
	if len(p.parts) == 1 {
		to = "/reports/" + reports[0].ID
		if len(b.New) == 1 && b.Extras == (battery.Extras{}) {
			return to
		}
	}
	return to + "?batch=" + a.notices.put(noticeKey(r), b)
}

// notices keeps the result of the last archive of each session, so that a reloaded page shows it again.
// ponytail: in memory like waiting. After a restart the history is complete, but marks nothing.
type notices struct {
	mu    sync.Mutex
	items map[string]notice
}

// noticeTime is long enough to read the result of an archive.
const noticeTime = 30 * time.Minute

type notice struct {
	id    string
	until time.Time
	batch ui.Batch
}

// put returns the ID that shows the result in this session.
func (n *notices) put(session string, b ui.Batch) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := time.Now()
	maps.DeleteFunc(n.items, func(_ string, o notice) bool { return now.After(o.until) })
	id := rand.Text()
	n.items[session] = notice{id, now.Add(noticeTime), b}
	return id
}

// noticeKey is the session, or the link of a public report.
func noticeKey(r *http.Request) string {
	if link := r.PathValue("link"); link != "" {
		return linkPath + link
	}
	return binding(r)
}

func (n *notices) of(r *http.Request) *ui.Batch {
	n.mu.Lock()
	defer n.mu.Unlock()
	if o, ok := n.items[noticeKey(r)]; ok && o.id == r.URL.Query().Get("batch") {
		return &o.batch
	}
	return nil
}
