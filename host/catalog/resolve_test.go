package catalog

import (
	"reflect"
	"strings"
	"testing"
)

func TestResolveExpandsParams(t *testing.T) {
	fsys := valid()
	edit(fsys, "sources/city/source.yaml", "with: {", "with: {label: 'Budget & Finance/2026', ")
	c, err := Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Resolve("city")
	if err != nil {
		t.Fatal(err)
	}
	const listing = "/v1/Events/GetEventsList(fromDate='',toDate='',categoryIds=[2,12],skip=0,sortDescending=true,cursorId={cursor})"
	const search = "/v1/search?label=Budget+%26+Finance%2F2026&from={from}&to={to}&page={page}"
	want := Resolved{
		ID: "city", Name: "Example", Timezone: "America/Los_Angeles", Jurisdiction: Jurisdiction{Cities: []string{"daly-city"}},
		Scraper: "platform", Runtime: Python,
		Params:  map[string]any{"tenant": "test-city", "categories": []int{2, 12}, "label": "Budget & Finance/2026"},
		BaseURL: "https://test-city.api.example.invalid", Format: "json",
		DocumentHosts: []string{"test-city.files.example.invalid"},
		Listings: []Listing{
			{URL: listing, FirstCursor: "0", NewestFirst: true},
			{URL: search, Parser: "search", DateFormat: "MM/DD/YYYY", RangeLimit: RangeCalendarYear},
		},
		ClassifyByLabel: true, Minutes: "current",
	}
	if !reflect.DeepEqual(r, want) {
		t.Errorf("resolved\n%+v\nwant\n%+v", r, want)
	}
	if err := r.Validate(); err != nil {
		t.Error(err)
	}

	// The default format is explicit on the wire, and a scraper without
	// params still sends an object.
	town, err := c.Resolve("town")
	if err != nil || town.Format != "html" || town.Params == nil || len(town.Params) != 0 || !reflect.DeepEqual(town.Seeds, []string{"1", "2"}) {
		t.Errorf("bespoke source resolved to %+v, %v", town, err)
	}
	if !town.BodyFromTitle || !town.DateFromTitle || r.BodyFromTitle || r.DateFromTitle {
		t.Errorf("title conventions: town %+v, city %+v", town, r)
	}

	native, err := c.Resolve("county")
	if err != nil || !native.Native || native.Scraper != "legistar" || native.Runtime != "" ||
		native.BaseURL != "" || len(native.Listings) != 0 || !reflect.DeepEqual(native.Params, map[string]any{"client": "example"}) {
		t.Errorf("native source resolved to %+v, %v", native, err)
	}
	if err := native.Validate(); err == nil {
		t.Error("the walker must not run a native kind")
	}
	if _, err := c.Resolve("nowhere"); err == nil {
		t.Error("resolved an unknown source")
	}
}

func TestExpandEscapesByComponent(t *testing.T) {
	values := map[string]any{"host": "www.example.invalid", "word": "a b/c?d", "ids": []int{3, 4}, "names": []string{"x,y", "z"}}
	for _, tc := range []struct {
		kind       templateKind
		tmpl, want string
	}{
		{baseTemplate, "https://{host}", "https://www.example.invalid"},
		{hostTemplate, "files.{host}", "files.www.example.invalid"},
		{listingTemplate, "/a/{word}/list", "/a/a%20b%2Fc%3Fd/list"},
		{listingTemplate, "/list?q={word}", "/list?q=a+b%2Fc%3Fd"},
		{listingTemplate, "/list/{ids}?ids={ids}&n={names}", "/list/3,4?ids=3,4&n=x%2Cy,z"},
		{listingTemplate, "/list?p={page}&c={cursor}&s={seed}", "/list?p={page}&c={cursor}&s={seed}"},
		{listingTemplate, "/list?missing={optional}", "/list?missing="},
	} {
		if got, err := expand(tc.tmpl, tc.kind, values, nil); err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v, want %q", tc.tmpl, got, err, tc.want)
		}
	}
	for _, tc := range []struct {
		kind templateKind
		tmpl string
	}{
		{baseTemplate, "https://{word}.example.invalid"},
		{baseTemplate, "https://{names}.example.invalid"},
		{hostTemplate, "{word}"},
		{baseTemplate, "https://{page}.example.invalid"},
	} {
		if got, err := expand(tc.tmpl, tc.kind, values, nil); err == nil {
			t.Errorf("%s: expanded to %q", tc.tmpl, got)
		}
	}
}

// A value may not move a URL to another host, even when the scraper declares
// no pattern for it.
func TestParamCannotChangeOrigin(t *testing.T) {
	for _, tenant := range []string{"evil.example.org/", "evil.example.org#", "user@evil.example.org", "evil.example.org:8443", "Evil"} {
		fsys := valid()
		edit(fsys, "scrapers/platform/scraper.yaml", "{type: string, pattern: '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$'}", "{type: string}")
		edit(fsys, "sources/city/source.yaml", "tenant: test-city", "tenant: '"+tenant+"'")
		c, err := Load(fsys)
		if err != nil {
			t.Fatal(err)
		}
		r, err := c.Resolve("city")
		if err == nil || !strings.Contains(err.Error(), "hostname") {
			t.Errorf("tenant %q resolved to %s, %v", tenant, r.BaseURL, err)
		}
	}
}

func TestPublicHost(t *testing.T) {
	for _, host := range []string{"example.gov", "www.city-of-example.ca.us", "a.b.c.example.invalid", "xn--bcher-kva.example"} {
		if err := publicHost(host); err != nil {
			t.Error(err)
		}
	}
	for _, host := range []string{"", "localhost", "intranet", "127.0.0.1", "127.1", "0x7f.0.0.1", "2130706433", "::1", "[::1]",
		"fe80::1%eth0", "printer.local", "api.internal", "app.localhost", "Example.gov", "example.gov.", "exa mple.gov",
		"example.gov:443", "user@example.gov", "-a.example.gov", "a..example.gov", "example.gov/path"} {
		if publicHost(host) == nil {
			t.Errorf("accepted %q", host)
		}
	}
}
