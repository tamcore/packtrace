package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// reportPath removes the reference to the notice about a report that the history already had.
func reportPath(location string) string {
	path, _, _ := strings.Cut(location, "?")
	return path
}

// A failed upload must lead to a page with the form, so that the user can try again.
func TestFailedUploadOffersTheFormAgain(t *testing.T) {
	t.Parallel()
	h, db := app(t)
	c := login(t, h, testVIN)
	crossed := upload(t, login(t, h, siblingVIN), native(t).BRC())
	crossed.Header.Del("Cookie")
	crossed.AddCookie(c)
	broken, brokenDrop := httptest.NewRequest("POST", "/reports", nil), httptest.NewRequest("POST", dropPath, nil)
	broken.AddCookie(c)
	brokenDrop.AddCookie(c)
	const start, mine, history = `action="/upload"`, `action="/drop"`, `/reports" method="post"`
	for name, s := range map[string]struct {
		req          *http.Request
		status       int
		form, reason string
	}{
		"large drop":    {dropped(t, strings.Repeat("x", limit), c), 413, mine, tooLarge},
		"broken drop":   {brokenDrop, 400, mine, incompleteUpload},
		"large upload":  {upload(t, c, strings.Repeat("x", limit)), 413, history, tooLarge},
		"broken upload": {broken, 400, history, incompleteUpload},
		"no file":       {upload(t, c), 400, history, "Select one file"},
		"other vehicle": {crossed, 409, history, "session ended or changed"},
		"no session":    {dropped(t, native(t).BRC()), 401, start, "Sign in, then"},
		"large public":  {public(t, strings.Repeat("x", limit)), 413, start, tooLarge},
		"broken public": {httptest.NewRequest("POST", publicPath, nil), 400, start, incompleteUpload},
	} {
		body := check(t, h, s.req, s.status).Body.String()
		contains(t, body, `role="alert"`, s.form, s.reason)
		noCanary(t, name, body)
	}
	if len(reports(t, db, testVIN)) != 0 {
		t.Fatal("a failed upload left a report")
	}
}

func TestRepeatedUploadSaysThatItIsKnown(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	src := native(t).BRC()
	path := imported(t, h, c, src)
	if strings.Contains(path, "?") {
		t.Error("a new report needs no notice", path)
	}
	for _, req := range []*http.Request{upload(t, c, src), dropped(t, src, c)} {
		again := check(t, h, req, 303).Header().Get("Location")
		if !strings.HasPrefix(again, path+"?batch=") {
			t.Fatal(again)
		}
		contains(t, page(t, h, c, again), "No new report", "1 report was already in the history")
	}
	if len(reports(t, db, testVIN)) != 1 {
		t.Fatal("saved twice")
	}
}

// The browser keeps no file, but the name and the profile must stay, because nobody can change the profile later.
func TestRefusedUploadKeepsNameAndProfile(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	const name = `Trip "A" <b>`
	form := func(profile, name string, files ...string) *http.Request {
		return uploadForm(t, c, map[string]string{fieldProfile: profile, fieldName: name}, files...)
	}
	for _, profile := range []string{unknown, askFirst, defaultProfile} {
		body := check(t, h, form(profile, name, "Unknown sensor: 30 V"), 422).Body.String()
		contains(t, body, `value="Trip &#34;A&#34; &lt;b&gt;"`, `<option value="`+profile+`" selected>`)
		if n := strings.Count(body, " selected>"); n != 1 {
			t.Error(n, "selected options")
		}
	}
	body := check(t, h, form(unknown, "東京", fixture(t, startFile)), 422).Body.String()
	contains(t, body, `value="東京"`, `<option value="unknown" selected>`)
	contains(t, check(t, h, form(unknown, name), 400).Body.String(), `<option value="unknown" selected>`)
	lacks(t, check(t, h, prefer(c, "remember", "synthetic-z@1"), 422).Body.String(), " selected>")
	lacks(t, page(t, h, c, "/"), " selected>", "Trip")
}
