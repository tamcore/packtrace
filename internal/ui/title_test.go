package ui

import (
	"html"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

var titleTag = regexp.MustCompile(`<title>([^<]*)</title>`)

func TestEveryStateHasItsOwnPrivateTitle(t *testing.T) {
	const private = "PRIVATE"
	entry := &store.Entry{ID: private, Name: private, Kind: private}
	test := func(mode, id string) *TestPage {
		return &TestPage{ID: id, Provider: private, Mode: mode}
	}
	person := store.Account{ID: private, Login: private}
	managed := &store.AccountEntry{Account: person}
	unclear := &Review{ID: private, Asked: private, Mappings: []battery.Ref{{ID: private}}}
	seen := map[string]bool{}
	for want, v := range map[string]View{
		"Open a vehicle":             {},
		"Sign in":                    {Page: PageSignIn},
		"Manage an account":          {Page: PageManage, Managed: managed, Code: &Code{Text: private}},
		"Delete an account":          {Page: PageDelete, Managed: managed},
		"Accounts":                   {Page: PageAccounts, Accounts: []store.AccountEntry{{Account: person}}},
		"Account":                    {Page: PageAccount, User: person},
		"Set a password with a code": {Page: PageCode},
		"My reports":                 {User: person},
		"Which vehicle is this?":     {Drop: &Drop{ID: private}},
		"Enter the vehicle password": {Drop: &Drop{ID: private, Suffix: private}},
		"Vehicle history":            {Suffix: private, History: []store.Entry{*entry}},
		"Import result":              {Suffix: private, Batch: &Batch{New: []string{private}}},
		"Saved report":               {Suffix: private, Entry: entry},
		"Recalculated preview":       {Suffix: private, Entry: entry, Latest: true},
		"Choose the vehicle profile": {Suffix: private, Review: unclear},
		"Check the archive":          {Suffix: private, Review: &Review{ID: private, LeftOut: private}},
		"Independent battery test":   {Suffix: private, Test: test(TestShow, private)},
		"Enter a battery test":       {Suffix: private, Test: test(TestForm, "")},
		"Edit battery test":          {Suffix: private, Test: test(TestForm, private)},
		"Delete battery test":        {Suffix: private, Test: test(TestDelete, private)},
		"Battery over time":          {Suffix: private, Trend: &TrendPage{}},
		"Delete report":              {Suffix: private, Removal: &Removal{Entry: entry}},
		"Remove vehicle":             {Suffix: private, Label: private, Removal: &Removal{}},
	} {
		for prefix, msg := range map[string]string{"": "", "Error: ": private} {
			v.Error = msg
			w := httptest.NewRecorder()
			if err := Render(w, New(), v, 200); err != nil {
				t.Fatal(err)
			}
			found := titleTag.FindStringSubmatch(html.UnescapeString(w.Body.String()))
			if found == nil || found[1] != prefix+want+" · Packtrace" || seen[found[1]] {
				t.Errorf("title %q, want %q once", found, prefix+want)
				continue
			}
			seen[found[1]] = true
		}
	}
}

func TestComparisonLinksToTheReportOfItsReader(t *testing.T) {
	page := &TestPage{Mode: TestShow, Compared: []Comparison{{Path: "/reports/x?interval=1", Label: "Drive"}}}
	for prefix, admin := range map[string]bool{"": false, "/admin": true} {
		w := httptest.NewRecorder()
		if err := Render(w, New(), View{Suffix: "0001", Admin: admin, Test: page}, 200); err != nil {
			t.Fatal(err)
		}
		if want := `href="` + prefix + `/reports/x?interval=1"`; !strings.Contains(w.Body.String(), want) {
			t.Error("no", want)
		}
	}
}

func TestSkipLinkComesFirst(t *testing.T) {
	w := httptest.NewRecorder()
	if err := Render(w, New(), View{}, 200); err != nil {
		t.Fatal(err)
	}
	_, body, _ := strings.Cut(w.Body.String(), "<body>")
	if !strings.HasPrefix(strings.TrimSpace(body), `<a class="skip" href="#main">Skip to main content</a>`) ||
		strings.Count(body, `<main id="main" tabindex="-1">`) != 1 {
		t.Error("no skip link to the main content")
	}
}
