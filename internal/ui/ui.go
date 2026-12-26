// Package ui embeds same-origin templates and styles.
package ui

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/version"
)

//go:embed index.html
var markup string

//go:embed review.html
var review string

//go:embed tests.html
var tests string

//go:embed batch.html
var batch string

//go:embed choose.html
var chooser string

//go:embed drop.html
var drop string

//go:embed passkeys.html
var passkeys string

//go:embed passkey.js
var passkeyScript string

//go:embed public.html
var public string

//go:embed assign.html
var move string

//go:embed filed.html
var filed string

//go:embed account.html
var account string

//go:embed admin.html
var admin string

//go:embed removal.html
var removal string

//go:embed password.js
var passwordScript string

//go:embed paste.js
var pasteScript string

//go:embed drop.js
var dropScript string

//go:embed app.css
var stylesheet string

//go:embed theme.js
var script string

// Choice is the profile for the next import. Known is false when this build does not contain it.
type Choice struct {
	battery.Ref
	Variant           battery.Variant
	Remembered, Known bool
}

// Review asks for the profile of an upload that is not saved yet.
type Review struct {
	ID      string
	Minutes int
	// Nameless marks a recording without a valid VIN. Export says that it is a CSV, which never has one.
	Nameless, Export bool
	// Match is empty if the profile is no question.
	battery.Match
	// Chosen is the last answer, which was not sufficient.
	Chosen string
	// Asked names the recordings of a batch that need the profile.
	Asked string
	// Faults cannot be imported. The user confirms them with Left, and LeftOut names them. Usable counts the others.
	Faults        []Fault
	Left, LeftOut string
	Usable        int
	Notes         []string
}

// Fault is a recording of an archive that gives no report.
type Fault struct {
	Place, Total    int
	Started, Reason string
}

// Batch is the result of an archive, or of an upload that the history already had.
type Batch struct {
	New, Known []string // report IDs
	Faults     []Fault
	battery.Extras
}

// Has says how a report belongs to the batch. A page without a batch has nil.
func (b *Batch) Has(id string) string {
	switch {
	case b == nil:
		return ""
	case slices.Contains(b.New, id):
		return "New"
	case slices.Contains(b.Known, id):
		return "Already saved"
	}
	return ""
}

// TestPage shows, edits or deletes one independent test. Form holds the text of every field as entered.
type TestPage struct {
	store.TestEntry
	Mode     string
	Form     url.Values
	Compared []Comparison
	// Reasons says why the other reports are not compared.
	Reasons []string
	// Newest imports of Total reports are compared.
	Newest, Total int
	// Problems are the refused values of Form in the order of the page.
	Problems []battery.Problem
}

const (
	TestShow   = "show"
	TestForm   = "form"
	TestDelete = "delete"
)

// Comparison is one report beside an independent test.
type Comparison struct{ Path, Label, Text string }

// Code is a new one-time code. Login is empty on the page of its account.
type Code struct{ Login, Text string }

// Removal asks before the deletion of a report or, without an Entry, of a vehicle. Reports and Tests keep a vehicle.
type Removal struct {
	Entry          *store.Entry
	Reports, Tests int
}

// Left names what keeps the vehicle, or is empty.
func (r Removal) Left() string {
	var out []string
	if r.Reports > 0 {
		out = append(out, count(r.Reports, "report"))
	}
	if r.Tests > 0 {
		out = append(out, count(r.Tests, "battery test"))
	}
	return strings.Join(out, " and ")
}

// Choose asks an account for the vehicle of an upload without a VIN.
type Choose struct {
	ID      string
	Minutes int
}

// Refused holds the answers of an upload form that nothing was saved from.
type Refused struct{ Name, Profile string }

type View struct {
	// Base starts the addresses of a vehicle of an account, whose Label and Name the page shows. All are empty for
	// an entry without an account.
	Base, Label, Name string
	// Public marks a public report. Link is the secret part of its address if the reader came with it.
	Public bool
	Link   string
	// Move is the selection or the confirmation of an admin who moves entries.
	Move *Move
	// Admin marks a page that shows an admin the entry of another owner. It cannot change the entry.
	Admin bool

	Entry                  *store.Entry
	History                []store.Entry
	Suffix, Error, Binding string
	Latest                 bool
	// Fixed marks a report whose profile this build cannot recalculate.
	Fixed bool
	// Vehicle describes the profile. Shown identifies the interval in the link to the other analysis. Notice says
	// that this analysis shows another interval than the one the user came from.
	Vehicle, Shown, Notice string

	Refused Refused
	Next    Choice
	Review  *Review
	Choose  *Choose
	Trend   *TrendPage
	// Waits marks an upload that still needs a decision.
	Waits    bool
	Variants []battery.Variant
	Removal  *Removal
	Test     *TestPage
	Tests    []store.TestEntry
	Batch    *Batch
	// Vehicles are those of the signed-in account.
	Vehicles []store.Vehicle
	Listing  Listing
	// User is empty without a session.
	User store.Account
	// HasPasskeys says that the server accepts passkeys. Passkeys are those of User on the page of the account.
	HasPasskeys bool
	Passkeys    []store.Passkey
	// Page names a page of an account. Saved says what the request before has changed.
	Page, Saved string
	// Accounts is for an admin. Managed is the one of the address, and Code was issued by this request.
	Accounts []store.AccountEntry
	Managed  *store.AccountEntry
	Code     *Code
}

// To returns the address of a page of the vehicle.
func (v View) To(page string) string { return under(v.Base, page) }

// Report returns the address of a report for this reader.
func (v View) Report(id string) string {
	switch {
	case v.Link != "":
		return "/r/" + v.Link
	case v.Admin:
		return "/admin/reports/" + id
	}
	return "/reports/" + id
}

// ReadOnly reports that this reader cannot change the report.
func (v View) ReadOnly() bool { return v.Admin || v.Link != "" }

func under(base, page string) string {
	if base == "" {
		return page
	}
	return strings.TrimSuffix(base+page, "/")
}

// Lost reports that the remembered profile cannot read the upload under review.
func (v View) Lost() bool {
	return v.Next.Remembered && len(v.Review.Mappings) > 0 && !slices.ContainsFunc(v.Review.Fits,
		func(f battery.Fit) bool { return f.Ref == v.Next.Ref })
}

// shade is the CSS class of a tile or legend entry, from s0 (far below the average) to s6 (far above).
func shade(n int) string { return fmt.Sprintf("s%d", n+battery.MaxShade) }

func New() *template.Template {
	funcs := template.FuncMap{"shade": shade, "mv": func(v float64) float64 { return v * 1000 },
		"qualityNote": func() string { return battery.QualityNote },
		"entered":     func() string { return battery.EnteredLabel },
		"kinds": func() []battery.CapacityKind {
			return []battery.CapacityKind{battery.Gross, battery.Net, battery.Usable}
		},
		"decimals": func() string { return battery.Decimals },
		"version":  func() string { return version.Version },
		"exact":    func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }}
	return template.Must(template.New("app").Funcs(funcs).Parse(markup + review + tests + drop + trend + batch +
		account + admin + listing + filed + move + removal + chooser + public + passkeys))
}

func CSS(w http.ResponseWriter, _ *http.Request) {
	serve(w, "text/css; charset=utf-8", stylesheet)
}

func Script(w http.ResponseWriter, _ *http.Request) {
	serve(w, "text/javascript; charset=utf-8", script)
}

func DropScript(w http.ResponseWriter, _ *http.Request) {
	serve(w, "text/javascript; charset=utf-8", dropScript)
}

func PasswordScript(w http.ResponseWriter, _ *http.Request) {
	serve(w, "text/javascript; charset=utf-8", passwordScript)
}

func PasskeyScript(w http.ResponseWriter, _ *http.Request) {
	serve(w, "text/javascript; charset=utf-8", passkeyScript)
}

func PasteScript(w http.ResponseWriter, _ *http.Request) {
	serve(w, "text/javascript; charset=utf-8", pasteScript)
}

func serve(w http.ResponseWriter, contentType, body string) {
	w.Header().Set("Content-Type", contentType)
	_, _ = io.WriteString(w, body)
}

// Render writes the page, or nothing if it returns an error.
func Render(w http.ResponseWriter, t *template.Template, v View, status int) error {
	var buf bytes.Buffer
	if err := t.Execute(&buf, v); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
	return nil
}
