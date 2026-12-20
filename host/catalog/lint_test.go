package catalog

import (
	"maps"
	"strings"
	"testing"
	"testing/fstest"
)

const platformScraper = `description: Example platform
params:
  tenant:     {type: string, pattern: '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$'}
  categories: {type: int_list, min_items: 1, pattern: '^[1-9][0-9]*$'}
  label:      {type: string, required: false}
base_url: https://{tenant}.api.example.invalid
format: json
document_hosts: ['{tenant}.files.example.invalid']
listings:
  - url: /v1/Events/GetEventsList(fromDate='',toDate='',categoryIds=[{categories}],skip=0,sortDescending=true,cursorId={cursor})
    first_cursor: "0"
    newest_first: true
  - url: /v1/search?label={label}&from={from}&to={to}&page={page}
    parser: search
    date_format: MM/DD/YYYY
    range_limit: calendar_year
classify_by_label: true
minutes: current
`

const siteScraper = `description: Example site
base_url: https://www.example.invalid
seeds: [1, 2]
listings:
  - url: /meetings/{seed}?page={page}
body_from_title: true
date_from_title: true
`

func source(id, rest string) string {
	return "id: " + id + "\nname: Example\ntimezone: America/Los_Angeles\n" + rest
}

// A catalog with one source of each kind that lints cleanly as a checkout.
func valid() fstest.MapFS {
	file := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	return fstest.MapFS{
		"host/native/legistar.yaml":      file("description: Example\nparams:\n  client: {type: string, pattern: '^[a-z0-9-]+$'}\n"),
		"scrapers/platform/scraper.yaml": file(platformScraper),
		"scrapers/platform/parser.py":    file("def listing(page):\n    pass\n\ndef search(page):\n    pass\n"),
		"scrapers/site/scraper.yaml":     file(siteScraper),
		"scrapers/site/parser.py":        file("def listing(page):\n    pass\n"),
		"sources/town/source.yaml":       file(source("town", "jurisdiction: {cities: [berkeley]}\nscraper: site\n")),
		"sources/town/inventory.yaml":    file("pages: {}\n"),
		"sources/town/fixtures.yaml":     file("from: 2026-01-01\nmeetings: 0\n"),
		"sources/town/fixtures/p.html":   file("<html>"),
		"sources/city/source.yaml": file(source("city",
			"jurisdiction: {cities: [daly-city]}\nscraper: platform\nwith: {tenant: test-city, categories: [2, 12]}\n")),
		"sources/city/inventory.yaml":  file("pages: {}\n"),
		"sources/city/fixtures.yaml":   file("from: 2026-01-01\nmeetings: 0\n"),
		"sources/city/fixtures/p.json": file("{}"),
		"sources/county/source.yaml": file(source("county",
			"jurisdiction: {counties: [san-francisco]}\nscraper: legistar\nwith: {client: example}\n")),
		"sources/county/README.md":    file("Settings come from https://example.invalid/calendar\n"),
		"scrapers/platform/README.md": file("Platform\n"),
		"scrapers/site/README.md":     file("Site\n"),
		"sources/town/README.md":      file("Town\n"),
		"sources/city/README.md":      file("City\n"),
	}
}

func edit(fsys fstest.MapFS, name, old, new string) {
	data := string(fsys[name].Data)
	if !strings.Contains(data, old) {
		panic("test edit of " + name + " found no " + old)
	}
	fsys[name] = &fstest.MapFile{Data: []byte(strings.Replace(data, old, new, 1))}
}

func set(fsys fstest.MapFS, name, data string) {
	fsys[name] = &fstest.MapFile{Data: []byte(data)}
}

func TestValidCatalog(t *testing.T) {
	for _, checkout := range []bool{false, true} {
		for _, p := range Lint(valid(), Options{Checkout: checkout}) {
			t.Errorf("checkout=%t: %v", checkout, p)
		}
	}
	if _, err := Load(valid()); err != nil {
		t.Fatal(err)
	}
}

// Each case breaks the valid catalog in one way and names the rule that must
// report it and a phrase from the finding.
func TestLintRules(t *testing.T) {
	const town, city, county = "sources/town/source.yaml", "sources/city/source.yaml", "sources/county/source.yaml"
	const site, platform = "scrapers/site/scraper.yaml", "scrapers/platform/scraper.yaml"
	for _, tc := range []struct {
		name, rule, detail string
		embedded           bool // lint as the embedded catalog instead of a checkout
		mutate             func(fstest.MapFS)
	}{
		// Strict YAML.
		{"unknown source key", RuleYAML, "poll_interval", false, func(f fstest.MapFS) { edit(f, town, "scraper:", "poll_interval: 1h\nscraper:") }},
		{"scraper setting in a source", RuleYAML, "base_url", false, func(f fstest.MapFS) { edit(f, city, "scraper:", "base_url: https://example.org\nscraper:") }},
		{"listings in a source", RuleYAML, "listings", false, func(f fstest.MapFS) { edit(f, city, "scraper:", "listings: [{url: /}]\nscraper:") }},
		{"unknown scraper key", RuleYAML, "command", false, func(f fstest.MapFS) { edit(f, site, "seeds:", "command: [sh]\nseeds:") }},
		{"unknown listing key", RuleYAML, "method", false, func(f fstest.MapFS) { edit(f, site, "?page={page}", "?page={page}\n    method: POST") }},
		{"unknown native key", RuleYAML, "enabled", false, func(f fstest.MapFS) { edit(f, "host/native/legistar.yaml", "params:", "enabled: true\nparams:") }},
		{"two documents", RuleYAML, "exactly one", false, func(f fstest.MapFS) { edit(f, town, "scraper: site\n", "scraper: site\n---\nid: other\n") }},
		{"empty file", RuleYAML, "empty", false, func(f fstest.MapFS) { set(f, town, "") }},
		{"duplicate key", RuleYAML, "already defined", false, func(f fstest.MapFS) { edit(f, town, "scraper:", "name: Again\nscraper:") }},
		// Identity.
		{"id differs from directory", RuleID, "must equal the directory", false, func(f fstest.MapFS) { edit(f, town, "id: town", "id: village") }},
		{"source directory is not a slug", RuleID, "lowercase", false, func(f fstest.MapFS) { set(f, "sources/Town_2/source.yaml", source("Town_2", "")) }},
		{"scraper directory is not a slug", RuleID, "lowercase", false, func(f fstest.MapFS) { set(f, "scrapers/My.Site/scraper.yaml", siteScraper) }},
		{"scraper named like a native kind", RuleUnique, "native kind", false, func(f fstest.MapFS) {
			set(f, "scrapers/legistar/scraper.yaml", siteScraper)
			set(f, "scrapers/legistar/parser.py", "def listing(page):\n    pass\n")
		}},
		{"directory without source.yaml", RuleLayout, "missing source.yaml", false, func(f fstest.MapFS) { delete(f, town) }},
		// The scraper reference.
		{"unknown scraper", RuleScraper, "neither a directory", false, func(f fstest.MapFS) { edit(f, town, "scraper: site", "scraper: bogus") }},
		{"no scraper", RuleScraper, "neither a directory", false, func(f fstest.MapFS) { edit(f, town, "scraper: site\n", "") }},
		// Params.
		{"missing required param", RuleParams, "with.categories: required", false, func(f fstest.MapFS) { edit(f, city, ", categories: [2, 12]", "") }},
		{"missing with", RuleParams, "with.tenant: required", false, func(f fstest.MapFS) { edit(f, city, "with: {tenant: test-city, categories: [2, 12]}", "") }},
		{"undeclared param", RuleParams, "no such param", false, func(f fstest.MapFS) { edit(f, city, "with: {", "with: {region: west, ") }},
		{"param on a scraper without params", RuleParams, "no such param", false, func(f fstest.MapFS) { edit(f, town, "scraper: site", "scraper: site\nwith: {tenant: stray}") }},
		{"string for an int list", RuleParams, "expected a list", false, func(f fstest.MapFS) { edit(f, city, "[2, 12]", "two") }},
		{"string inside an int list", RuleParams, "expected an integer", false, func(f fstest.MapFS) { edit(f, city, "[2, 12]", "[2, x]") }},
		{"number for a string", RuleParams, "expected a string", false, func(f fstest.MapFS) { edit(f, city, "tenant: test-city", "tenant: 12") }},
		{"pattern mismatch: domain", RuleParams, "does not match", false, func(f fstest.MapFS) { edit(f, city, "test-city", "x.example.org") }},
		{"pattern mismatch: path", RuleParams, "does not match", false, func(f fstest.MapFS) { edit(f, city, "test-city", "'x/y'") }},
		{"pattern mismatch: zero", RuleParams, "does not match", false, func(f fstest.MapFS) { edit(f, city, "[2, 12]", "[0]") }},
		{"pattern mismatch: negative", RuleParams, "does not match", false, func(f fstest.MapFS) { edit(f, city, "[2, 12]", "[-1]") }},
		{"too few items", RuleParams, "at least 1", false, func(f fstest.MapFS) { edit(f, city, "[2, 12]", "[]") }},
		{"repeated item", RuleParams, "listed twice", false, func(f fstest.MapFS) { edit(f, city, "[2, 12]", "[3, 3]") }},
		{"native kind param", RuleParams, "does not match", false, func(f fstest.MapFS) { edit(f, county, "client: example", "client: Example/Two") }},
		{"native kind extra param", RuleParams, "no such param", false, func(f fstest.MapFS) { edit(f, county, "with: {", "with: {backfill: true, ") }},
		// Expanded URLs.
		{"http base", RuleURL, "must use https", false, func(f fstest.MapFS) { edit(f, site, "https://www", "http://www") }},
		{"credentials", RuleURL, "credentials", false, func(f fstest.MapFS) { edit(f, site, "https://www", "https://user:pw@www") }},
		{"base with a path", RuleURL, "origin", false, func(f fstest.MapFS) { edit(f, site, "example.invalid", "example.invalid/portal") }},
		{"IPv4 literal", RuleURL, "IP address", false, func(f fstest.MapFS) { edit(f, site, "www.example.invalid", "192.0.2.7") }},
		{"IPv6 literal", RuleURL, "IP address", false, func(f fstest.MapFS) { edit(f, site, "www.example.invalid", "[2001:db8::1]") }},
		{"short numeric address", RuleURL, "IP address", false, func(f fstest.MapFS) { edit(f, site, "www.example.invalid", "127.1") }},
		{"localhost", RuleURL, "no domain", false, func(f fstest.MapFS) { edit(f, site, "www.example.invalid", "localhost") }},
		{"single label", RuleURL, "no domain", false, func(f fstest.MapFS) { edit(f, site, "www.example.invalid", "intranet") }},
		{".local", RuleURL, "not a public hostname", false, func(f fstest.MapFS) { edit(f, site, "www.example.invalid", "printer.local") }},
		{".internal", RuleURL, "not a public hostname", false, func(f fstest.MapFS) { edit(f, site, "www.example.invalid", "db.corp.internal") }},
		{"port", RuleURL, "default port", false, func(f fstest.MapFS) { edit(f, site, "example.invalid", "example.invalid:8443") }},
		{"listing on another host", RuleURL, "path and query on", false, func(f fstest.MapFS) { edit(f, site, "url: /meetings", "url: //other.example.invalid/meetings") }},
		{"absolute listing", RuleURL, "path and query on", false, func(f fstest.MapFS) { edit(f, site, "url: /meetings", "url: https://other.example.invalid/meetings") }},
		{"relative listing", RuleURL, "path and query on", false, func(f fstest.MapFS) { edit(f, site, "url: /meetings", "url: meetings") }},
		{"document host is a URL", RuleURL, "document_hosts[0]", false, func(f fstest.MapFS) {
			edit(f, platform, "'{tenant}.files.example.invalid'", "'https://{tenant}.files.example.invalid/'")
		}},
		{"document host is an address", RuleURL, "document_hosts[0]", false, func(f fstest.MapFS) {
			edit(f, platform, "'{tenant}.files.example.invalid'", "'10.0.0.1'")
		}},
		{"feed over http", RuleURL, "granicus_by_date", false, func(f fstest.MapFS) {
			edit(f, site, "body_from_title: true", "granicus_by_date: http://video.example.invalid/rss")
		}},
		{"feed on an unlisted host", RuleURL, "not listed in document_hosts", false, func(f fstest.MapFS) {
			edit(f, site, "body_from_title: true", "granicus_by_date: https://video.example.invalid/rss")
		}},
		{"two sources with the same params", RuleDuplicate, `source "city"`, false, func(f fstest.MapFS) {
			set(f, "sources/twin/source.yaml", source("twin", "jurisdiction: {cities: [daly-city]}\nscraper: platform\nwith: {categories: [12, 2], tenant: test-city}\n"))
			for _, name := range []string{"inventory.yaml", "fixtures.yaml", "fixtures/p.json"} {
				f["sources/twin/"+name] = f["sources/city/"+name]
			}
		}},
		{"two sources on one bespoke scraper", RuleDuplicate, `source "town"`, true, func(f fstest.MapFS) {
			set(f, "sources/village/source.yaml", source("village", "jurisdiction: {cities: [berkeley]}\nscraper: site\n"))
		}},
		{"two sources on one native client", RuleDuplicate, `source "county"`, true, func(f fstest.MapFS) {
			set(f, "sources/region/source.yaml", source("region", "jurisdiction: {counties: [alameda]}\nscraper: legistar\nwith: {client: example}\n"))
		}},
		// Timezone and jurisdiction.
		{"unknown zone", RuleTimezone, "does not load", false, func(f fstest.MapFS) { edit(f, town, "America/Los_Angeles", "America/Bay_Area") }},
		{"machine-local zone", RuleTimezone, "IANA", false, func(f fstest.MapFS) { edit(f, town, "America/Los_Angeles", "Local") }},
		{"unknown city", RuleJurisdiction, "unknown city", false, func(f fstest.MapFS) { edit(f, town, "[berkeley]", "[berkley]") }},
		{"unknown county", RuleJurisdiction, "unknown county", false, func(f fstest.MapFS) { edit(f, county, "[san-francisco]", "[marin-county]") }},
		{"city slug used as a county", RuleJurisdiction, "unknown county", false, func(f fstest.MapFS) { edit(f, town, "cities: [berkeley]", "counties: [berkeley]") }},
		{"no jurisdiction", RuleJurisdiction, "at least one", false, func(f fstest.MapFS) { edit(f, town, "jurisdiction: {cities: [berkeley]}\n", "") }},
		{"city inside a listed county", RuleJurisdiction, "already covered", false, func(f fstest.MapFS) {
			edit(f, town, "{cities: [berkeley]}", "{counties: [alameda], cities: [berkeley]}")
		}},
		// Fixtures, expectations and READMEs.
		{"no inventory", RuleFiles, "missing inventory.yaml", false, func(f fstest.MapFS) { delete(f, "sources/town/inventory.yaml") }},
		{"no expectations", RuleFiles, "missing fixtures.yaml", false, func(f fstest.MapFS) { delete(f, "sources/town/fixtures.yaml") }},
		{"no saved page", RuleFiles, "at least one saved page", false, func(f fstest.MapFS) { delete(f, "sources/town/fixtures/p.html") }},
		{"native source without README", RuleLayout, "needs a README.md", false, func(f fstest.MapFS) { delete(f, "sources/county/README.md") }},
		{"source without README", RuleLayout, "needs a README.md", false, func(f fstest.MapFS) { delete(f, "sources/town/README.md") }},
		{"scraper without README", RuleLayout, "needs a README.md", false, func(f fstest.MapFS) { delete(f, "scrapers/site/README.md") }},
		{"native README without a link", RuleFiles, "must link", false, func(f fstest.MapFS) { set(f, "sources/county/README.md", "Trust me.\n") }},
		// Scraper directories.
		{"no parser file", RuleRuntime, "exactly one", true, func(f fstest.MapFS) { delete(f, "scrapers/site/parser.py") }},
		{"both parser files", RuleRuntime, "exactly one", true, func(f fstest.MapFS) { set(f, "scrapers/site/main.go", "package main\n") }},
		{"default parser undefined", RuleParser, `"listing"`, true, func(f fstest.MapFS) { set(f, "scrapers/site/parser.py", "def detail(page):\n    pass\n") }},
		{"named parser undefined", RuleParser, `"search"`, true, func(f fstest.MapFS) { edit(f, "scrapers/platform/parser.py", "def search", "def find") }},
		{"parser defined only as a method", RuleParser, `"listing"`, true, func(f fstest.MapFS) {
			set(f, "scrapers/site/parser.py", "class Site:\n    def listing(self, page):\n        pass\n")
		}},
		{"named Go parser undefined", RuleParser, `"search"`, false, func(f fstest.MapFS) {
			delete(f, "scrapers/platform/parser.py")
			set(f, "scrapers/platform/main.go", "package main\n\nfunc main() {}\n")
		}},
		{"scraper without a source", RuleUnused, "no source uses", true, func(f fstest.MapFS) {
			maps.DeleteFunc(f, func(name string, _ *fstest.MapFile) bool { return strings.HasPrefix(name, "sources/town/") })
		}},
		// Param declarations.
		{"unknown param type", RuleSchema, "is not string", false, func(f fstest.MapFS) { edit(f, platform, "type: int_list", "type: float_list") }},
		{"pattern does not compile", RuleSchema, "does not compile", false, func(f fstest.MapFS) { edit(f, platform, "'^[1-9][0-9]*$'", "'^[1-9'") }},
		{"reserved param name", RuleSchema, "reserved", false, func(f fstest.MapFS) { edit(f, platform, "  label:", "  cursor:") }},
		{"min_items on a scalar", RuleSchema, "min_items", false, func(f fstest.MapFS) {
			edit(f, platform, "{type: string, required: false}", "{type: string, min_items: 2}")
		}},
		// Templates.
		{"undeclared placeholder", RuleTemplate, "{region} is not a declared param", false, func(f fstest.MapFS) { edit(f, platform, "label={label}", "label={region}") }},
		{"walker placeholder in base_url", RuleTemplate, "valid only in a listing url", false, func(f fstest.MapFS) { edit(f, site, "www.example", "{seed}.example") }},
		{"optional param in a hostname", RuleTemplate, "required string param", false, func(f fstest.MapFS) { edit(f, platform, "https://{tenant}.", "https://{label}.") }},
		{"list param in a hostname", RuleTemplate, "required string param", false, func(f fstest.MapFS) { edit(f, platform, "'{tenant}.files", "'{categories}.files") }},
		{"stray brace", RuleTemplate, "unbalanced", false, func(f fstest.MapFS) { edit(f, site, "/meetings/{seed}", "/meetings/{seed") }},
		// Settings.
		{"unknown format", RuleConfig, "not html or json", false, func(f fstest.MapFS) { edit(f, platform, "format: json", "format: xml") }},
		{"classify without a minutes policy", RuleConfig, "needs minutes", false, func(f fstest.MapFS) { edit(f, platform, "minutes: current\n", "") }},
		{"body twice", RuleConfig, "choose a listing body", false, func(f fstest.MapFS) { edit(f, site, "?page={page}", "?page={page}\n    body: Council") }},
		{"reserved parser name", RuleConfig, "reserved", false, func(f fstest.MapFS) { edit(f, platform, "parser: search", "parser: detail") }},
		{"cursor without first_cursor", RuleConfig, "first_cursor", false, func(f fstest.MapFS) { edit(f, platform, "    first_cursor: \"0\"\n", "") }},
		{"seed without seeds", RuleConfig, "requires seeds", false, func(f fstest.MapFS) { edit(f, site, "seeds: [1, 2]\n", "") }},
		{"no listings", RuleConfig, "at least one", false, func(f fstest.MapFS) { edit(f, site, "listings:\n  - url: /meetings/{seed}?page={page}\n", "") }},
		{"date_format without a window", RuleConfig, "needs {from} or {to}", false, func(f fstest.MapFS) { edit(f, platform, "&from={from}&to={to}", "") }},
		{"range_limit without {to}", RuleConfig, "range_limit needs {from} and {to}", false, func(f fstest.MapFS) { edit(f, platform, "&to={to}", "") }},
		{"range_limit without {from}", RuleConfig, "range_limit needs {from} and {to}", false, func(f fstest.MapFS) { edit(f, platform, "&from={from}", "") }},
		{"to_exclusive without {to}", RuleConfig, "to_exclusive needs {to}", false, func(f fstest.MapFS) {
			edit(f, platform, "range_limit: calendar_year", "to_exclusive: true")
			edit(f, platform, "&to={to}", "")
		}},
		{"to_exclusive with range_limit", RuleConfig, "to_exclusive cannot be combined with range_limit", false, func(f fstest.MapFS) {
			edit(f, platform, "range_limit: calendar_year", "range_limit: calendar_year\n    to_exclusive: true")
		}},
		{"range_limit of another span", RuleConfig, `range_limit is calendar_year, got "month"`, false, func(f fstest.MapFS) { edit(f, platform, "range_limit: calendar_year", "range_limit: month") }},
		{"date_format tokens", RuleConfig, "once each", false, func(f fstest.MapFS) { edit(f, platform, "MM/DD/YYYY", "MM/YYYY") }},
		{"date_format letters", RuleConfig, "only with", false, func(f fstest.MapFS) { edit(f, platform, "MM/DD/YYYY", "MMxDDxYYYY") }},
		{"long description", RuleConfig, "description is one line", false, func(f fstest.MapFS) {
			edit(f, site, "description: Example site", "description: |\n  Example site.\n  It has many pages.")
		}},
		{"no name", RuleConfig, "name is required", false, func(f fstest.MapFS) { edit(f, town, "name: Example\n", "") }},
		// A wrong working directory.
		{"empty root", RuleLayout, "repository root", false, func(f fstest.MapFS) { clear(f) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fsys := valid()
			tc.mutate(fsys)
			problems := Lint(fsys, Options{Checkout: !tc.embedded})
			for _, p := range problems {
				if p.Rule == tc.rule && strings.Contains(p.Detail, tc.detail) {
					return
				}
			}
			t.Errorf("want a %q finding mentioning %q, got %v", tc.rule, tc.detail, problems)
		})
	}
}

// The video feed is the one page the walker fetches off the base_url host,
// so its host is listed like any other host the walker may contact.
func TestFeedHostIsListed(t *testing.T) {
	for _, hosts := range []string{"document_hosts: [video.example.invalid]\n", ""} {
		fsys := valid()
		feed := "https://video.example.invalid/rss"
		if hosts == "" {
			feed = "https://www.example.invalid/rss" // the base_url host needs no listing
		}
		edit(fsys, "scrapers/site/scraper.yaml", "body_from_title: true", hosts+"granicus_by_date: "+feed)
		for _, p := range Lint(fsys, Options{Checkout: true}) {
			t.Errorf("%q: %v", hosts, p)
		}
	}
}

// A finding for one source must not hide the others' findings.
func TestLintReportsEverySource(t *testing.T) {
	fsys := valid()
	edit(fsys, "sources/town/source.yaml", "America/Los_Angeles", "Mars/Olympus")
	edit(fsys, "sources/city/source.yaml", "[2, 12]", "[]")
	edit(fsys, "sources/county/source.yaml", "[san-francisco]", "[atlantis]")
	problems := Lint(fsys, Options{Checkout: true})
	if len(problems) != 3 {
		t.Fatalf("want one finding per source, got %v", problems)
	}
	if _, err := Load(fsys); err != nil {
		t.Fatalf("Load reads files only, and these files are well formed: %v", err)
	}
	for _, id := range []string{"town", "city", "county"} {
		c, _ := Load(fsys)
		if _, err := c.Resolve(id); err == nil {
			t.Errorf("resolved %s despite its finding", id)
		}
	}
}
