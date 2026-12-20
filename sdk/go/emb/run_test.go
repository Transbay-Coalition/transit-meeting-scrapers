package emb

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type result struct {
	status   int
	stdout   string
	stderr   string
	response wireResponse
}

// runRequest serves one request in process, the way Run does.
func runRequest(t *testing.T, s Scraper, req map[string]any, body string) result {
	t.Helper()
	if _, ok := req["file"]; !ok {
		file := filepath.Join(t.TempDir(), "page")
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		req["file"] = file
	}
	in, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	got := result{status: run(s, bytes.NewReader(in), &stdout, &stderr)}
	got.stdout, got.stderr = stdout.String(), stderr.String()
	if got.status == 0 {
		if err := strict(stdout.Bytes(), &got.response); err != nil {
			t.Fatalf("response %q: %v", got.stdout, err)
		}
	} else if got.stdout != "" {
		t.Errorf("status %d with output on stdout: %s", got.status, got.stdout)
	}
	return got
}

func runPage(t *testing.T, s Scraper, parser, format, body string) result {
	t.Helper()
	return runRequest(t, s, map[string]any{
		"version": 1, "parser": parser, "url": "https://example.gov/page", "format": format,
	}, body)
}

func page(t *testing.T, markup string) *Selection {
	t.Helper()
	doc, err := parseHTML([]byte(markup))
	if err != nil {
		t.Fatal(err)
	}
	return doc.Selection
}

func named(title string) func(*Page) (Listing, error) {
	return func(*Page) (Listing, error) {
		return Listing{Meetings: []Meeting{{Title: title, Detail: "/m"}}}, nil
	}
}

func TestRunChoosesTheParser(t *testing.T) {
	s := Scraper{
		Listing:  named("default"),
		Listings: map[string]ListingFunc{"council": named("council")},
		Detail: func(*Page) (Meeting, error) {
			return Meeting{Title: "detail", Documents: []Document{}}, nil
		},
		Attachments: func(*Page) ([]Document, error) {
			return []Document{{Key: "a", Href: "/a.pdf"}}, nil
		},
	}
	request := func(parser, listingParser string) map[string]any {
		req := map[string]any{"version": 1, "parser": parser, "url": "https://example.gov/"}
		if listingParser != "" {
			req["listing_parser"] = listingParser
		}
		return req
	}
	for listingParser, want := range map[string]string{"": "default", "listing": "default", "council": "council"} {
		got := runRequest(t, s, request("listing", listingParser), "")
		if got.status != 0 || got.response.Listing == nil || got.response.Listing.Meetings[0].Title != want {
			t.Errorf("listing_parser %q: got %s %s, want the %s parser", listingParser, got.stdout, got.stderr, want)
		}
		if got.response.Detail != nil || got.response.Attachments != nil || got.response.StructureError != "" {
			t.Errorf("listing response carries another result: %s", got.stdout)
		}
	}
	if got := runRequest(t, s, request("detail", ""), ""); got.response.Detail == nil || got.response.Detail.Title != "detail" || got.response.Listing != nil {
		t.Errorf("detail: got %s %s", got.stdout, got.stderr)
	}
	if got := runRequest(t, s, request("attachments", ""), ""); len(got.response.Attachments) != 1 || got.response.Detail != nil {
		t.Errorf("attachments: got %s %s", got.stdout, got.stderr)
	}

	// The default parser may instead be registered by name.
	byName := Scraper{Listings: map[string]ListingFunc{"listing": named("by name")}}
	if got := runRequest(t, byName, request("listing", ""), ""); got.status != 0 || got.response.Listing.Meetings[0].Title != "by name" {
		t.Errorf("named default: got %s %s", got.stdout, got.stderr)
	}

	for name, tc := range map[string]struct {
		scraper Scraper
		request map[string]any
		want    string
	}{
		"unknown listing parser": {s, request("listing", "planning"), `no listing parser named "planning"`},
		"no default listing":     {Scraper{Listings: s.Listings}, request("listing", ""), `no listing parser named "listing"`},
		"two default listings": {Scraper{Listing: named("a"), Listings: map[string]ListingFunc{"listing": named("b")}},
			request("listing", ""), "two listing parsers"},
		"no detail":      {Scraper{}, request("detail", ""), "no detail parser"},
		"no attachments": {Scraper{}, request("attachments", ""), "no attachments parser"},
		"unknown parser": {s, request("summary", ""), `unsupported parser "summary"`},
		"version":        {s, map[string]any{"version": 2, "parser": "detail"}, "unsupported request version 2"},
		"format":         {s, map[string]any{"version": 1, "parser": "detail", "format": "xml"}, `unsupported format "xml"`},
		"missing file":   {s, map[string]any{"version": 1, "parser": "detail", "file": "/nonexistent/page"}, "reading the page"},
	} {
		got := runRequest(t, tc.scraper, tc.request, "")
		if got.status != 1 || !strings.Contains(got.stderr, tc.want) {
			t.Errorf("%s: got status %d, stderr %q; want status 1 and %q", name, got.status, got.stderr, tc.want)
		}
	}
}

func TestRunReportsErrors(t *testing.T) {
	missing := StructureErrorf("Missing table.meetings")
	detail := func(err error) Scraper {
		return Scraper{Detail: func(*Page) (Meeting, error) { return Meeting{Documents: []Document{}}, err }}
	}
	for name, tc := range map[string]struct {
		scraper   Scraper
		status    int
		structure string
		stderr    string
	}{
		"structure error":         {detail(missing), 0, "Missing table.meetings", ""},
		"wrapped structure error": {detail(fmt.Errorf("agenda block: %w", missing)), 0, "agenda block: Missing table.meetings", ""},
		"blank structure error":   {detail(StructureErrorf(" ")), 0, "structure error", ""},
		"other error":             {detail(errors.New("disk on fire")), 1, "", "disk on fire"},
		"must with a structure error": {Scraper{Detail: func(*Page) (Meeting, error) {
			Must(Require(page(t, "<p>"), "table.meetings"))
			return Meeting{Documents: []Document{}}, nil
		}}, 0, "Missing table.meetings", ""},
		"check with another error": {Scraper{Detail: func(*Page) (Meeting, error) {
			Check(errors.New("disk on fire"))
			return Meeting{Documents: []Document{}}, nil
		}}, 1, "", "disk on fire"},
		"panic": {Scraper{Detail: func(*Page) (Meeting, error) {
			var rows []string
			return Meeting{Title: rows[len(rows)]}, nil
		}}, 2, "", "index out of range"},
		"panic with a structure error": {Scraper{Detail: func(*Page) (Meeting, error) {
			panic(missing)
		}}, 2, "", "Missing table.meetings"},
		"invalid selector": {Scraper{Detail: func(p *Page) (Meeting, error) {
			return Meeting{Title: Text(p.HTML(), "a[href"), Documents: []Document{}}, nil
		}}, 2, "", `invalid CSS selector "a[href"`},
	} {
		got := runPage(t, tc.scraper, "detail", "html", "<p>")
		if got.status != tc.status || got.response.StructureError != tc.structure || !strings.Contains(got.stderr, tc.stderr) {
			t.Errorf("%s: got status %d, stdout %q, stderr %q", name, got.status, got.stdout, got.stderr)
		}
		if tc.structure != "" && got.stdout != fmt.Sprintf(`{"version":1,"structure_error":%q}`+"\n", tc.structure) {
			t.Errorf("%s: structure error response is %s", name, got.stdout)
		}
	}
	if got := runPage(t, detail(nil), "detail", "html", ""); got.status != 0 || got.response.Detail == nil {
		t.Errorf("a parser without an error: got %d %s", got.status, got.stderr)
	}
	// A panic names the scraper's own code.
	got := runPage(t, Scraper{Detail: explode}, "detail", "html", "")
	if !strings.Contains(got.stderr, "panic: boom") || !strings.Contains(got.stderr, "emb.explode(") {
		t.Errorf("panic output lacks the message or the stack: %s", got.stderr)
	}
}

func explode(*Page) (Meeting, error) { panic("boom") }

func TestPageJSON(t *testing.T) {
	type event struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	var seen event
	var loose any
	s := Scraper{Attachments: func(p *Page) ([]Document, error) {
		if err := p.JSON(&seen); err != nil {
			return nil, err
		}
		return nil, p.JSON(&loose)
	}}
	body := "\ufeff" + `{"id": 9007199254740993, "name": "Council"}`
	got := runPage(t, s, "attachments", "json", body)
	if got.status != 0 || got.stdout != `{"version":1,"attachments":[]}`+"\n" {
		t.Fatalf("got %d %s %s", got.status, got.stdout, got.stderr)
	}
	if seen != (event{9007199254740993, "Council"}) {
		t.Errorf("decoded %+v", seen)
	}
	if id := loose.(map[string]any)["id"]; id != json.Number("9007199254740993") {
		t.Errorf("a number in an any is %#v, want the json.Number", id)
	}

	called := false
	never := Scraper{Attachments: func(*Page) ([]Document, error) { called = true; return nil, nil }}
	for _, body := range []string{"", "<html>", `{"a": 1} {"b": 2}`, `{"a": 1}]`} {
		got := runPage(t, never, "attachments", "json", body)
		if got.status != 0 || !strings.HasPrefix(got.response.StructureError, "Expected JSON") || called {
			t.Errorf("body %q: got %d %s %s, parser called %v", body, got.status, got.stdout, got.stderr, called)
		}
	}
}

func TestPageHTMLAndParams(t *testing.T) {
	var seen *Page
	s := Scraper{Attachments: func(p *Page) ([]Document, error) { seen = p; return nil, nil }}
	markup := "\ufeff<table><tr><td>Cell</td></tr></table><noscript><a href='/plain'>Plain</a></noscript>"
	got := runRequest(t, s, map[string]any{
		"version": 1, "parser": "attachments", "url": "https://example.gov/meetings?page=2",
		"params": map[string]any{"tenant": "example", "limit": 25, "categories": []int{26, 31}, "tags": []string{"a", "b"}, "empty": nil},
	}, markup)
	if got.status != 0 {
		t.Fatal(got.stderr)
	}
	if seen.URL != "https://example.gov/meetings?page=2" || seen.Format != "html" {
		t.Errorf("page is %q %q", seen.URL, seen.Format)
	}
	if string(seen.Body()) != strings.TrimPrefix(markup, "\ufeff") {
		t.Errorf("body is %q", seen.Body())
	}
	if Text(seen.HTML(), "table > tbody > tr > td") != "Cell" {
		t.Error("the page is not parsed as a browser parses it")
	}
	if Text(seen.HTML(), "noscript a[href]") != "Plain" {
		t.Error("noscript contents are not elements")
	}
	if seen.Param("tenant") != "example" || seen.ParamInt("limit") != 25 ||
		!reflect.DeepEqual(seen.ParamInts("categories"), []int{26, 31}) ||
		!reflect.DeepEqual(seen.ParamStrings("tags"), []string{"a", "b"}) {
		t.Error("params are not read back")
	}
	if !seen.HasParam("tenant") || seen.HasParam("region") {
		t.Error("HasParam is wrong")
	}
	for name, read := range map[string]func(){
		`param "region" is not set`: func() { seen.Param("region") },
		`param "tenant" is`:         func() { seen.ParamInt("tenant") },
		`param "limit" is`:          func() { seen.Param("limit") },
		`param "categories" is`:     func() { seen.ParamStrings("categories") },
		`param "empty" is`:          func() { seen.Param("empty") },
	} {
		if message := usageOf(read); !strings.Contains(message, name) {
			t.Errorf("got %q, want a stop containing %q", message, name)
		}
	}

	// A request without params, and one that is not HTML.
	got = runPage(t, s, "attachments", "json", "{}")
	if got.status != 0 || seen.HasParam("tenant") {
		t.Errorf("no params: %d %s", got.status, got.stderr)
	}
	if message := usageOf(func() { seen.HTML() }); !strings.Contains(message, "not html") {
		t.Errorf("HTML on a JSON page: %q", message)
	}
}

// usageOf returns the message a helper stops the scraper with, or "".
func usageOf(f func()) (message string) {
	defer func() {
		if u, ok := recover().(usage); ok {
			message = string(u)
		}
	}()
	f()
	return ""
}

// NewPage and Call let a test run a parser function in process and see the
// error Run would have turned into a response or an exit status.
func TestNewPageAndCall(t *testing.T) {
	p, err := NewPage([]byte("\ufeff<ul><li><a href='/m/1'>Council</a></li></ul>"), "https://example.gov/meetings", "html",
		map[string]any{"tenant": "example", "limit": 25, "categories": []int{26, 31}, "tags": []string{"a", "b"}})
	if err != nil {
		t.Fatal(err)
	}
	if p.URL != "https://example.gov/meetings" || p.Format != "html" || string(p.Body()) != "<ul><li><a href='/m/1'>Council</a></li></ul>" {
		t.Errorf("page is %q %q %q", p.URL, p.Format, p.Body())
	}
	if p.Param("tenant") != "example" || p.ParamInt("limit") != 25 || !reflect.DeepEqual(p.ParamInts("categories"), []int{26, 31}) ||
		!reflect.DeepEqual(p.ParamStrings("tags"), []string{"a", "b"}) || p.HasParam("region") {
		t.Error("params are not read back")
	}

	listing := func(p *Page) (Listing, error) {
		return HTMLListing(p.HTML(), Rows{Select: "li"}, func(li *Selection) (Meeting, error) {
			return MeetingFromLink(Must(Require(li, "a[href]"))), nil
		})
	}
	list, err := Call(listing, p)
	if err != nil || len(list.Meetings) != 1 || list.Meetings[0].Detail != "/m/1" {
		t.Errorf("listing: %+v, %v", list, err)
	}

	// A Must stop is the returned error, not a panic or an exit.
	detail := func(p *Page) (Meeting, error) {
		return Meeting{Title: Must(RequireText(p.HTML(), "h1")), Documents: []Document{}}, nil
	}
	if m, err := Call(detail, p); structureMessage(t, err) != "Missing text in h1" || m.Title != "" {
		t.Errorf("Must in a parser: %+v, %v", m, err)
	}
	broken := errors.New("disk on fire")
	if _, err := Call(func(*Page) (Meeting, error) { Check(broken); return Meeting{}, nil }, p); err != broken {
		t.Errorf("Check with another error: %v", err)
	}
	// A result Run would refuse is refused here.
	for name, call := range map[string]func() error{
		"detail without documents": func() error {
			_, err := Call(func(*Page) (Meeting, error) { return Meeting{Title: "Council"}, nil }, p)
			return err
		},
		"row without a title": func() error {
			_, err := Call(func(*Page) (Listing, error) { return Listing{Meetings: []Meeting{{Detail: "/m/1"}}}, nil }, p)
			return err
		},
		"document without a key": func() error {
			_, err := Call(func(*Page) ([]Document, error) { return []Document{{Href: "/a.pdf"}}, nil }, p)
			return err
		},
	} {
		if err := call(); err == nil || !isStructureError(err) {
			t.Errorf("%s: got %v, want a *StructureError", name, err)
		}
	}
	if docs, err := Call(func(*Page) ([]Document, error) { return []Document{{Key: "a", Href: "/a.pdf"}}, nil }, p); err != nil || len(docs) != 1 {
		t.Errorf("attachments: %+v, %v", docs, err)
	}
	// A mistake in the scraper's code still stops it.
	if message := usageOf(func() { Call(func(p *Page) (Meeting, error) { return Meeting{Title: p.Param("region")}, nil }, p) }); !strings.Contains(message, `param "region" is not set`) {
		t.Errorf("a missing param stopped with %q", message)
	}

	// JSON, and bodies that are not the format.
	j, err := NewPage([]byte(`{"items": [{"id": 7}]}`), "https://example.gov/api", "json", nil)
	if err != nil || j.Format != "json" || j.HasParam("tenant") {
		t.Fatalf("JSON page: %+v, %v", j, err)
	}
	var value any
	if err := j.JSON(&value); err != nil || len(Must(Field[[]any](value, "items"))) != 1 {
		t.Errorf("JSON page decodes to %v, %v", value, err)
	}
	if _, err := NewPage([]byte("<html>"), "https://example.gov/api", "json", nil); !strings.HasPrefix(structureMessage(t, err), "Expected JSON") {
		t.Errorf("HTML given as JSON: %v", err)
	}
	if _, err := NewPage(nil, "https://example.gov/", "xml", nil); err == nil || isStructureError(err) || !strings.Contains(err.Error(), `unsupported format "xml"`) {
		t.Errorf("unknown format: %v", err)
	}
	if _, err := NewPage(nil, "https://example.gov/", "html", map[string]any{"bad": func() {}}); err == nil || !strings.Contains(err.Error(), `param "bad"`) {
		t.Errorf("a param that is not JSON: %v", err)
	}
}
