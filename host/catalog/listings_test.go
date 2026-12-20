package catalog

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

// A site that publishes one upcoming list and one archive page per body.
const pagesScraper = `description: Example site with a page per body
params:
  host:     {type: string, pattern: '^[a-z0-9.-]+$'}
  upcoming: {type: path, pattern: '^[a-z0-9-]+$'}
  archives: {type: path_list, pattern: '^[a-z0-9-]+$', required: false}
  boards:   {type: int_list, required: false}
base_url: https://{host}
listings:
  - url: /{upcoming}/?p={page}
    first_page: 1
  - url: /{archives}/?from={upcoming}
    each: archives
    newest_first: true
  - url: /board/{boards}?all={boards}
    each: boards
    body: Board
    no_meeting_page: true
`

// pages is the valid catalog plus one source on pagesScraper with the given
// `with` values.
func pages(with string) fstest.MapFS {
	fsys := valid()
	set(fsys, "scrapers/pages/scraper.yaml", pagesScraper)
	set(fsys, "scrapers/pages/parser.py", "def listing(page):\n    pass\n")
	set(fsys, "scrapers/pages/README.md", "Pages\n")
	set(fsys, "sources/paged/source.yaml", source("paged", "jurisdiction: {cities: [berkeley]}\nscraper: pages\nwith: "+with+"\n"))
	for _, name := range []string{"inventory.yaml", "fixtures.yaml", "fixtures/p.html", "README.md"} {
		fsys["sources/paged/"+name] = fsys["sources/town/"+name]
	}
	return fsys
}

const pagedWith = "{host: www.example.invalid, upcoming: government/meetings, archives: [council/past, boards/planning/archive], boards: [3, 4]}"

func TestResolveRepeatsListings(t *testing.T) {
	fsys := pages(pagedWith)
	for _, p := range Lint(fsys, Options{Checkout: true}) {
		t.Error(p)
	}
	c, err := Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Resolve("paged")
	if err != nil {
		t.Fatal(err)
	}
	// {archives} and {boards} stand for one element in a repeated listing,
	// in the path and in the query alike. A path keeps its separators in a
	// path and is one value in a query.
	want := []Listing{
		{URL: "/government/meetings/?p={page}", FirstPage: 1},
		{URL: "/council/past/?from=government%2Fmeetings", NewestFirst: true},
		{URL: "/boards/planning/archive/?from=government%2Fmeetings", NewestFirst: true},
		{URL: "/board/3?all=3", Body: "Board", NoMeetingPage: true},
		{URL: "/board/4?all=4", Body: "Board", NoMeetingPage: true},
	}
	if !reflect.DeepEqual(r.Listings, want) {
		t.Errorf("listings\n%+v\nwant\n%+v", r.Listings, want)
	}
	// The parser still receives the whole list.
	params := map[string]any{"host": "www.example.invalid", "upcoming": "government/meetings",
		"archives": []string{"council/past", "boards/planning/archive"}, "boards": []int{3, 4}}
	if !reflect.DeepEqual(r.Params, params) {
		t.Errorf("params %#v", r.Params)
	}
	if err := r.Validate(); err != nil {
		t.Error(err)
	}

	// A repeated listing over a param the source leaves out is no listing.
	c, err = Load(pages("{host: www.example.invalid, upcoming: meetings}"))
	if err != nil {
		t.Fatal(err)
	}
	if r, err = c.Resolve("paged"); err != nil || !reflect.DeepEqual(r.Listings, []Listing{{URL: "/meetings/?p={page}", FirstPage: 1}}) {
		t.Errorf("without the lists: %+v, %v", r.Listings, err)
	}
}

func TestPathParams(t *testing.T) {
	// Without a pattern any text is a segment, and it is escaped as one.
	declared := map[string]Param{"p": {Type: TypePath}, "ps": {Type: TypePathList}, "s": {Type: TypeString}}
	values := map[string]any{"p": "a b/c?d/%2F", "ps": []string{"x/y", "z"}, "s": "a b/c"}
	for _, tc := range []struct {
		kind       templateKind
		tmpl, want string
	}{
		{listingTemplate, "/{p}/list", "/a%20b/c%3Fd/%252F/list"},
		{listingTemplate, "/list?next={p}", "/list?next=a+b%2Fc%3Fd%2F%252F"},
		{listingTemplate, "/{ps}", "/x/y,z"},
		// A plain string is still one segment wherever it lands in a path.
		{listingTemplate, "/{s}/list", "/a%20b%2Fc/list"},
	} {
		if got, err := expand(tc.tmpl, tc.kind, values, declared); err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v, want %q", tc.tmpl, got, err, tc.want)
		}
	}
	// Never in a hostname, even when the value would pass as one.
	for _, tmpl := range []string{"https://{p}.example.invalid", "https://{ps}.example.invalid"} {
		hostile := map[string]any{"p": "www", "ps": []string{"www"}}
		if got, err := expand(tmpl, baseTemplate, hostile, declared); err == nil || !strings.Contains(err.Error(), "hostname") {
			t.Errorf("%s: expanded to %q, %v", tmpl, got, err)
		}
	}

	strict := Param{Type: TypePath, Pattern: `[a-z0-9-]+`}
	for _, ok := range []string{"meetings", "government/city-council/meetings"} {
		if got, err := strict.convert(ok); err != nil || got != ok {
			t.Errorf("%q: got %v, %v", ok, got, err)
		}
	}
	for value, want := range map[string]string{
		"":                   "empty",
		"/meetings":          "segment",
		"meetings/":          "segment",
		"a//b":               "segment",
		"a/./b":              "segment",
		"a/../b":             "segment",
		"..":                 "segment",
		"a/B":                `segment "B"`,
		"a/b?c":              `segment "b?c"`,
		" a/b":               "padded",
		"a/b\n":              "padded",
		"a\x00/b":            "control",
		"https:/example.gov": `segment "https:"`,
	} {
		if got, err := strict.convert(value); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, %v; want an error mentioning %q", value, got, err, want)
		}
	}
	// No pattern can admit a dot segment or match across a separator.
	for _, pattern := range []string{"", `.*`, `[a-z]+/[a-z]+`, `\.\./admin`} {
		loose := Param{Type: TypePath, Pattern: pattern}
		for _, value := range []string{"../admin", "a/..", "a/b/", ".", "a/./b"} {
			if got, err := loose.convert(value); err == nil {
				t.Errorf("pattern %q accepted %q as %v", pattern, value, got)
			}
		}
	}
	if got, err := (Param{Type: TypePath, Pattern: `[a-z]+/[a-z]+`}).convert("a/b"); err == nil {
		t.Errorf("a pattern was matched against the whole path: %v", got)
	}
	// A list of paths checks each element the same way and keeps them distinct.
	list := Param{Type: TypePathList, Pattern: `[a-z]+`, MinItems: 1}
	if got, err := list.convert([]any{"a/b", "c"}); err != nil || !reflect.DeepEqual(got, []string{"a/b", "c"}) {
		t.Errorf("path list: %v, %v", got, err)
	}
	for name, raw := range map[string][]any{"dot segment": {"a", "b/../c"}, "repeat": {"a/b", "a/b"}, "empty": {}, "not text": {7}} {
		if got, err := list.convert(raw); err == nil {
			t.Errorf("%s: accepted %v", name, got)
		}
	}
}

func TestListingRules(t *testing.T) {
	const scraper, src = "scrapers/pages/scraper.yaml", "sources/paged/source.yaml"
	many := make([]string, MaxListings)
	for i := range many {
		many[i] = fmt.Sprintf("body-%d", i)
	}
	for _, tc := range []struct {
		name, rule, detail string
		mutate             func(fstest.MapFS)
	}{
		{"each names no param", RuleTemplate, `listings[1].each: "archive" is not a declared param`, func(f fstest.MapFS) { edit(f, scraper, "each: archives", "each: archive") }},
		{"each over a scalar", RuleTemplate, "repeated over a list", func(f fstest.MapFS) { edit(f, scraper, "each: archives", "each: upcoming") }},
		{"each without its placeholder", RuleTemplate, "every repeat would be the same page", func(f fstest.MapFS) { edit(f, scraper, "/{archives}/?from", "/archive/?from") }},
		{"each on a reserved name", RuleTemplate, "is not a declared param", func(f fstest.MapFS) { edit(f, scraper, "each: archives", "each: page") }},
		{"repeated element", RuleParams, "listed twice", func(f fstest.MapFS) {
			edit(f, src, "[council/past, boards/planning/archive]", "[council/past, council/past]")
		}},
		{"too many listings", RuleListings, fmt.Sprintf("at most %d", MaxListings), func(f fstest.MapFS) {
			edit(f, src, "[council/past, boards/planning/archive]", "["+strings.Join(many, ", ")+"]")
		}},
		{"an element repeats another listing", RuleListings, "listings[0] and listings[2] are the same page", func(f fstest.MapFS) {
			edit(f, scraper, "/{upcoming}/?p={page}\n    first_page: 1", "/{upcoming}/?from={upcoming}")
			edit(f, src, "boards/planning/archive", "government/meetings")
		}},
		{"two listings with one url", RuleListings, "are the same page", func(f fstest.MapFS) {
			edit(f, "scrapers/site/scraper.yaml", "  - url: /meetings/{seed}?page={page}\n", "  - url: /meetings/{seed}?page={page}\n  - url: /meetings/{seed}?page={page}\n    parser: other\n")
			set(f, "scrapers/site/parser.py", "def listing(page):\n    pass\n\ndef other(page):\n    pass\n")
		}},
		{"every listing repeated over nothing", RuleListings, "no listings", func(f fstest.MapFS) {
			edit(f, scraper, "  - url: /{upcoming}/?p={page}\n    first_page: 1\n", "")
			edit(f, src, ", archives: [council/past, boards/planning/archive], boards: [3, 4]", "")
		}},
		{"first page two", RuleConfig, "first_page is 0 or 1", func(f fstest.MapFS) { edit(f, scraper, "first_page: 1", "first_page: 2") }},
		{"negative first page", RuleConfig, "first_page is 0 or 1", func(f fstest.MapFS) { edit(f, scraper, "first_page: 1", "first_page: -1") }},
		{"first page without pages", RuleConfig, "first_page needs {page}", func(f fstest.MapFS) { edit(f, scraper, "/?p={page}", "/") }},
		{"first page with a cursor", RuleConfig, "first_page needs {page}", func(f fstest.MapFS) {
			edit(f, scraper, "/?p={page}\n", "/?p={cursor}\n    first_cursor: \"1\"\n")
		}},
		{"path in a hostname", RuleTemplate, "required string param", func(f fstest.MapFS) { edit(f, scraper, "https://{host}", "https://{upcoming}.example.invalid") }},
		{"path list in a document host", RuleTemplate, "required string param", func(f fstest.MapFS) {
			edit(f, scraper, "listings:", "document_hosts: ['{archives}.example.invalid']\nlistings:")
		}},
		{"dot segment", RuleParams, "segment", func(f fstest.MapFS) { edit(f, src, "government/meetings", "government/../admin") }},
		{"leading slash", RuleParams, "segment", func(f fstest.MapFS) { edit(f, src, "government/meetings", "/government/meetings") }},
		{"segment off the pattern", RuleParams, `segment "City Council"`, func(f fstest.MapFS) { edit(f, src, "government/meetings", "government/City Council") }},
		{"list for a path", RuleParams, "expected a string", func(f fstest.MapFS) { edit(f, src, "upcoming: government/meetings", "upcoming: [government]") }},
		{"path for a list", RuleParams, "expected a list", func(f fstest.MapFS) { edit(f, src, "[council/past, boards/planning/archive]", "council/past") }},
		{"min_items on a path", RuleSchema, "min_items", func(f fstest.MapFS) { edit(f, scraper, "{type: path, pattern", "{type: path, min_items: 1, pattern") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fsys := pages(pagedWith)
			tc.mutate(fsys)
			problems := Lint(fsys, Options{Checkout: true})
			for _, p := range problems {
				if p.Rule == tc.rule && strings.Contains(p.Detail, tc.detail) {
					return
				}
			}
			t.Errorf("want a %q finding mentioning %q, got %v", tc.rule, tc.detail, problems)
		})
	}

	// Exactly MaxListings is allowed: one upcoming list and the rest archives.
	fsys := pages(pagedWith)
	edit(fsys, src, "[council/past, boards/planning/archive], boards: [3, 4]", "["+strings.Join(many[1:], ", ")+"]")
	for _, p := range Lint(fsys, Options{Checkout: true}) {
		t.Errorf("%d listings: %v", MaxListings, p)
	}
}

// Validate holds a configuration built by hand to what Resolve guarantees.
func TestValidateListings(t *testing.T) {
	c, err := Load(pages(pagedWith))
	if err != nil {
		t.Fatal(err)
	}
	base, err := c.Resolve("paged")
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		change func(*Resolved)
		want   string
	}{
		"unexpanded each": {func(r *Resolved) { r.Listings[1].Each = "archives" }, "not expanded"},
		"duplicate":       {func(r *Resolved) { r.Listings[2].URL = r.Listings[1].URL }, "same page"},
		"too many": {func(r *Resolved) {
			for i := len(r.Listings); i <= MaxListings; i++ {
				r.Listings = append(r.Listings, Listing{URL: fmt.Sprintf("/extra/%d", i)})
			}
		}, "at most"},
		"first page": {func(r *Resolved) { r.Listings[0].FirstPage = 2 }, "first_page"},
	} {
		r := base
		r.Listings = append([]Listing(nil), base.Listings...)
		tc.change(&r)
		if err := r.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestErrNoSource(t *testing.T) {
	fsys := valid()
	edit(fsys, "sources/town/source.yaml", "America/Los_Angeles", "Mars/Olympus")
	c, err := Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Resolve("nowhere"); !errors.Is(err, ErrNoSource) || !strings.Contains(err.Error(), `"nowhere"`) {
		t.Errorf("unknown id: %v", err)
	}
	// A source that exists and does not resolve is another failure.
	if _, err := c.Resolve("town"); err == nil || errors.Is(err, ErrNoSource) {
		t.Errorf("broken source: %v", err)
	}
	if _, err := c.Resolve("city"); err != nil {
		t.Error(err)
	}
}

// A source from outside the catalog resolves by the catalog's rules, except
// that it may name no jurisdiction and may not reuse a catalog id.
func TestResolveSource(t *testing.T) {
	c, err := Load(valid())
	if err != nil {
		t.Fatal(err)
	}
	sources := len(c.Sources)
	city := *c.Sources["city"]
	city.ID, city.Jurisdiction = "city-copy", Jurisdiction{}
	got, err := c.ResolveSource(city)
	if err != nil {
		t.Fatal(err)
	}
	want, err := c.Resolve("city")
	if err != nil {
		t.Fatal(err)
	}
	want.ID, want.Jurisdiction = "city-copy", Jurisdiction{}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("resolved\n%+v\nwant the catalog source's settings\n%+v", got, want)
	}
	if native, err := c.ResolveSource(Source{ID: "county-copy", Name: "Copy", Timezone: "America/Los_Angeles",
		Scraper: "legistar", With: map[string]any{"client": "example"}}); err != nil || !native.Native {
		t.Errorf("native kind resolved to %+v, %v", native, err)
	}
	if len(c.Sources) != sources {
		t.Errorf("the catalog went from %d sources to %d", sources, len(c.Sources))
	}

	for name, tc := range map[string]struct {
		change func(*Source)
		want   string
	}{
		"catalog id":           {func(s *Source) { s.ID = "city" }, "already a catalog source"},
		"invalid id":           {func(s *Source) { s.ID = "City Copy" }, "lowercase"},
		"unknown jurisdiction": {func(s *Source) { s.Jurisdiction = Jurisdiction{Cities: []string{"atlantis"}} }, `unknown city "atlantis"`},
		"no name":              {func(s *Source) { s.Name = "" }, "name is required"},
		"timezone":             {func(s *Source) { s.Timezone = "Mars/Olympus" }, "Mars/Olympus"},
		"unknown scraper":      {func(s *Source) { s.Scraper = "nowhere" }, `scraper "nowhere"`},
		"missing param":        {func(s *Source) { s.With = map[string]any{"categories": []any{2}} }, "with.tenant: required"},
		"host param":           {func(s *Source) { s.With = map[string]any{"tenant": "evil.example.org/", "categories": []any{2}} }, "with.tenant"},
	} {
		src := city
		tc.change(&src)
		if _, err := c.ResolveSource(src); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error containing %q", name, err, tc.want)
		}
	}
}

// The exported type names are the ones scraper.yaml accepts.
func TestParamTypeConstants(t *testing.T) {
	types := []string{TypeString, TypeInt, TypeStringList, TypeIntList, TypePath, TypePathList}
	want := []string{"string", "int", "string_list", "int_list", "path", "path_list"}
	if !reflect.DeepEqual(types, want) {
		t.Fatalf("type names %v, want %v", types, want)
	}
	for _, name := range types {
		if problems := paramDeclProblems(map[string]Param{"value": {Type: name}}); len(problems) != 0 {
			t.Errorf("%s: %v", name, problems)
		}
	}
	if problems := paramDeclProblems(map[string]Param{"value": {Type: "paths"}}); len(problems) != 1 {
		t.Errorf("unknown type: %v", problems)
	}
}
