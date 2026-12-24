package server

import (
	"html"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

const (
	fieldWindow    = "window"
	methodAnswer   = fieldMethod + ui.ChoiceSuffix
	windowAnswer   = fieldWindow + ui.ChoiceSuffix
	fieldHealth    = "health"
	fieldUsableNew = "usable_new"
	ownText        = "this is the method of Packtrace"
	otherText      = "Other"
)

var (
	inputTag  = regexp.MustCompile(`<input [^>]*>`)
	attribute = regexp.MustCompile(` (name|type|value)="([^"]*)"`)
)

// submitted returns what a browser sends for an unchanged form.
func submitted(body string) url.Values {
	form := url.Values{}
	for _, tag := range inputTag.FindAllString(body, -1) {
		at := map[string]string{}
		for _, m := range attribute.FindAllStringSubmatch(tag, -1) {
			at[m[1]] = html.UnescapeString(m[2])
		}
		if at["type"] != "radio" || strings.Contains(tag, " checked") {
			form.Set(at["name"], at["value"])
		}
	}
	return form
}

func TestUnchangedEditKeepsEveryValue(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	v, _ := store.VehicleFor(testVIN)
	method, window := battery.OwnMethod()
	for name, s := range map[string]struct{ method, window, methodAnswer, windowAnswer string }{
		"not stated": {},
		"recognized": {method, window, ui.ChoiceOwn, ui.ChoiceOwn},
		"similar":    {strings.ToUpper(method), window + ".", ui.ChoiceOther, ui.ChoiceOther},
		"one match":  {method, `a  "quoted"  <b> & é`, ui.ChoiceOwn, ui.ChoiceOther},
		"answers":    {ui.ChoiceOwn, ui.ChoiceNone, ui.ChoiceOther, ui.ChoiceOther},
	} {
		entry := battery.IndependentTest{Date: testDay, Provider: `A  "B" & <c>`, Method: s.method, Window: s.window,
			Odometer: new(0), Health: new(87.125), Usable: battery.Pair{Current: new(0.1), New: new(999.999)}}
		id, err := db.AddTest(t.Context(), c.Value, v, time.Now(), entry)
		if err != nil {
			t.Fatal(name, err)
		}
		form := submitted(page(t, h, c, testsPath+"/"+id+"/edit"))
		if form.Get(methodAnswer) != s.methodAnswer || form.Get(windowAnswer) != s.windowAnswer {
			t.Error(name, "shows another answer", form)
		}
		check(t, h, confirmForm(c, testsPath+"/"+id, form), 303)
		after, err := db.Test(t.Context(), v, id)
		if err != nil || !reflect.DeepEqual(after.IndependentTest, entry) {
			t.Errorf("%s: %v\n%+v\n%+v", name, err, after.IndependentTest, entry)
		}
	}
}

func TestNewTestFormExplainsItsFields(t *testing.T) {
	h, _ := app(t)
	body := page(t, h, login(t, h, testVIN), testsPath+"/new")
	contains(t, body, "Only the test date and the provider are required", "Test date <em>required</em>",
		"Provider <em>required</em>", "Not stated or unknown", "Same as Packtrace", "Text from the certificate",
		"1 to 120 %", "0.1 to 1000 kWh", "Whole kilometers", `<a href="/">Cancel without saving</a>`)
	for _, wrong := range []string{" checked>", " checked ar", "aria-invalid", `role="alert"`, "datalist"} {
		if strings.Contains(body, wrong) {
			t.Errorf("a new form contains %q", wrong)
		}
	}
	if strings.Count(body, " required ") != 2 {
		t.Error("only two fields are required")
	}
}

func TestComparisonNeedsDeliberateAnswer(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	method, _ := battery.OwnMethod()
	for name, s := range map[string]struct{ answer, text, want string }{
		"match as text":            {ui.ChoiceOther, method, ownText},
		"match without answer":     {"", method, ownText},
		"match, invented answer":   {"invented", method, ownText},
		"match and another text":   {ui.ChoiceOwn, otherText, "remove this text"},
		"unknown and another text": {ui.ChoiceNone, otherText, "remove this text"},
		"no text":                  {ui.ChoiceOther, " ", "enter the text for the method"},
	} {
		form := matchingForm()
		form.Set(methodAnswer, s.answer)
		form.Set(fieldMethod, s.text)
		body := check(t, h, confirmForm(c, testsPath, form), 422).Body.String()
		contains(t, body, s.want, `href="#method"`, `aria-describedby="method-hint method-error" aria-invalid="true"`)
		if again := submitted(body); again.Get(fieldMethod) != s.text || again.Get(windowAnswer) != ui.ChoiceOwn {
			t.Errorf("%s: input lost %v", name, again)
		}
	}
	if len(storedTests(t, db)) != 0 {
		t.Fatal("stored a rejected entry")
	}
	form := minimal()
	form.Set(fieldMethod, otherText)
	entered(t, h, c, form)
	form.Set(fieldMethod, "")
	form.Set(methodAnswer, ui.ChoiceNone)
	entered(t, h, c, form)
	list := storedTests(t, db)
	if len(list) != 2 || list[0].Method+list[1].Method != otherText {
		t.Fatal("a text without an answer is the text of the certificate", list)
	}
}

func TestEveryProblemIsNamedAtItsField(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := entered(t, h, c, minimal())
	form := revised(url.Values{fieldDate: {"1999-12-31"}, fieldProvider: {testCompany}, fieldHealth: {"121"},
		"gross_new": {"1,234"}, "net_current": {"72,5"}, fieldUsableNew: {"75.1234"}}, "1")
	body := check(t, h, confirmForm(c, path, form), 422).Body.String()
	contains(t, body, "Correct these 4 values", `role="alert" tabindex="-1" autofocus`, `<a href="`+path+`">Cancel`)
	last := 0
	for _, field := range []string{fieldDate, fieldHealth, "gross_new", fieldUsableNew} {
		at := strings.Index(body, `href="#`+field+`"`)
		if at < last || !strings.Contains(body, `id="`+field+`-error"`) || !strings.Contains(body, `id="`+field+`" name`) {
			t.Error("no link, message or field in page order for", field)
		}
		last = at
	}
	if strings.Count(body, `aria-invalid="true"`) != 4 {
		t.Error("another field is marked")
	}
	again := submitted(body)
	for name, want := range form {
		if again.Get(name) != want[0] {
			t.Errorf("%s: lost %q, got %q", name, want[0], again.Get(name))
		}
	}
}

// The browser stops a value that does not match the pattern, so the hints and the title must state the limit of the
// server.
func TestDecimalLimitIsStatedAndEnforced(t *testing.T) {
	const limit = "Up to 3 digits after a point or 2 after a comma."
	h, db := app(t)
	c := login(t, h, testVIN)
	body := page(t, h, c, testsPath+"/new")
	for _, hint := range []string{"health-hint", "capacity-hint"} {
		_, text, _ := strings.Cut(body, `id="`+hint+`">`)
		if text, _, _ = strings.Cut(text, "</p>"); !strings.Contains(text, limit) {
			t.Errorf("%s: %q", hint, text)
		}
	}
	fields := regexp.MustCompile(`pattern="([^"]*)" title="([^"]*)"`).FindAllStringSubmatch(body, -1)
	if len(fields) != 7 {
		t.Fatal("health and six capacities have a pattern and a title", len(fields))
	}
	for value, want := range map[string]float64{"72,5": 72.5, "72.750": 72.75, "72,750": 0} {
		for _, f := range fields {
			browser := regexp.MustCompile("^(?:" + html.UnescapeString(f[1]) + ")$")
			if browser.MatchString(value) != (want != 0) || !strings.Contains(f[2], limit) {
				t.Errorf("%s: pattern %s, title %q", value, f[1], f[2])
			}
		}
		form := minimal()
		form.Set(fieldHealth, value)
		form.Set("net_current", value)
		if want == 0 {
			refusal := check(t, h, confirmForm(c, testsPath, form), 422).Body.String()
			contains(t, refusal, "Correct these 2 values", "Use up to 3 digits after a point or 2 after a comma",
				`value="`+value+`"`)
			continue
		}
		id := strings.TrimPrefix(entered(t, h, c, form), testsPath+"/")
		v, _ := store.VehicleFor(testVIN)
		if e, err := db.Test(t.Context(), v, id); err != nil || *e.Health != want || *e.Net.Current != want {
			t.Error(value, err, e)
		}
	}
}
