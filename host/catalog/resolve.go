package catalog

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/geo"
)

// Resolved is one source with its scraper's settings expanded: what the
// walker consumes. For a native kind only the identity, Scraper and Params
// are set, because the host's own connector does the walking.
type Resolved struct {
	ID           string
	Name         string
	Timezone     string
	Jurisdiction Jurisdiction

	Scraper string  // scraper directory name, or the native kind
	Native  bool    // Scraper names a native kind
	Runtime Runtime // empty for a native kind
	// Params are the source's `with` values as sent to the parser: string,
	// int, []string or []int. Never nil.
	Params map[string]any
	Mode   string

	BaseURL           string
	Format            string // html or json
	DetailFormat      string
	AttachmentsFormat string
	DocumentHosts     []string
	Seeds             []string
	// Listings carry param values already; {page}, {cursor}, {seed}, {from},
	// {to} and calendar fields are left for the walker.
	Listings        []Listing
	BodyFromTitle   bool
	DateFromTitle   bool
	ClassifyByLabel bool
	Minutes         string
	GranicusByDate  string
}

// unexpanded views a scraper as a Resolved so the checks that do not depend
// on param values can run once per scraper.
func (s *Scraper) unexpanded() *Resolved {
	return &Resolved{Scraper: s.Name, Runtime: s.Runtime, Mode: s.Mode, Params: map[string]any{},
		DetailFormat: s.DetailFormat, AttachmentsFormat: s.AttachmentsFormat,
		BaseURL: s.BaseURL, Format: s.Format, DocumentHosts: s.DocumentHosts, Seeds: s.Seeds,
		Listings: s.Listings, BodyFromTitle: s.BodyFromTitle, DateFromTitle: s.DateFromTitle,
		ClassifyByLabel: s.ClassifyByLabel, Minutes: s.Minutes, GranicusByDate: s.GranicusByDate}
}

var (
	parserName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	seedValue  = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)
	hostLabel  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	digits     = regexp.MustCompile(`^[0-9]+$`)
)

// configProblems checks the settings that do not depend on param values.
func configProblems(r *Resolved) []string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	switch r.Mode {
	case ModeDirected:
		if len(r.Listings) != 0 || len(r.Seeds) != 0 || r.Format != "" || r.DetailFormat != "" ||
			r.AttachmentsFormat != "" || r.BodyFromTitle || r.DateFromTitle || r.ClassifyByLabel ||
			r.Minutes != "" || r.GranicusByDate != "" {
			add("directed mode cannot use page parser settings")
		}
		return out
	case "":
	default:
		add("unknown mode %q", r.Mode)
	}
	checkFormat := func(field, value string) {
		if value != "" && value != "html" && value != "json" {
			add("%s %q is not html or json", field, value)
		}
	}
	checkFormat("format", r.Format)
	checkFormat("detail_format", r.DetailFormat)
	checkFormat("attachments_format", r.AttachmentsFormat)
	switch r.Minutes {
	case "prior_unless_matching_date", "current":
	case "":
		if r.ClassifyByLabel {
			add("classify_by_label needs minutes: current or prior_unless_matching_date")
		}
	default:
		add("minutes %q is not current or prior_unless_matching_date", r.Minutes)
	}
	for i, seed := range r.Seeds {
		if !seedValue.MatchString(seed) || slices.Contains(r.Seeds[:i], seed) {
			add("seeds[%d]: %q must be distinct and made of letters, digits and . _ ~ -", i, seed)
		}
	}
	if len(r.Listings) == 0 {
		add("listings: at least one is required")
	}
	formats := make(map[string]string)
	for i, l := range r.Listings {
		at := fmt.Sprintf("listings[%d]", i)
		checkFormat(at+".format", l.Format)
		parser, format := l.ParserName(), cmp.Or(l.Format, r.Format, "html")
		if previous, ok := formats[parser]; ok && previous != format {
			add("%s: parser %q has conflicting formats %q and %q", at, parser, previous, format)
		}
		formats[parser] = format
		if l.Body != "" && r.BodyFromTitle {
			add("%s: choose a listing body or body_from_title", at)
		}
		if l.Parser == "detail" || l.Parser == "attachments" {
			add("%s: parser name %q is reserved", at, l.Parser)
		} else if l.Parser != "" && !parserName.MatchString(l.Parser) {
			add("%s: parser name %q must be an identifier", at, l.Parser)
		}
		cursor := strings.Contains(l.URL, "{cursor}")
		if l.URL == "" || (cursor && strings.Contains(l.URL, "{page}")) || cursor != (l.FirstCursor != "") {
			add("%s: expected a fixed URL, {page}, or {cursor} with first_cursor, got %q", at, l.URL)
		}
		if l.FirstPage != 0 && l.FirstPage != 1 {
			add("%s: first_page is 0 or 1, got %d", at, l.FirstPage)
		} else if l.FirstPage != 0 && !strings.Contains(l.URL, "{page}") {
			add("%s: first_page needs {page} in the url", at)
		}
		if strings.Contains(l.URL, "{seed}") && len(r.Seeds) == 0 {
			add("%s: {seed} requires seeds", at)
		}
		windowed := strings.Contains(l.URL, "{from}") || strings.Contains(l.URL, "{to}")
		year := strings.Contains(l.URL, "{year}")
		month := strings.Contains(l.URL, "{month}") || strings.Contains(l.URL, "{month02}")
		switch l.CalendarPeriod() {
		case "", "year":
			if month {
				add("%s: {month} or {month02} needs period: month", at)
			}
			if l.Period == "year" && !year {
				add("%s: period: year needs {year}", at)
			}
		case "month":
			if !year || !month {
				add("%s: period: month needs {year} and either {month} or {month02}", at)
			}
		default:
			add("%s: period must be month or year, got %q", at, l.Period)
		}
		if l.CalendarPeriod() != "" && (windowed || l.RangeLimit != "") {
			add("%s: period selection cannot be combined with {from}, {to} or range_limit", at)
		}
		if l.DateFormat != "" {
			if !windowed {
				add("%s: date_format needs {from} or {to} in the url", at)
			}
			if err := checkDateFormat(l.DateFormat); err != nil {
				add("%s: %v", at, err)
			}
		}
		if l.RangeLimit != "" {
			if l.RangeLimit != RangeCalendarYear {
				add("%s: range_limit is %s, got %q", at, RangeCalendarYear, l.RangeLimit)
			}
			if !strings.Contains(l.URL, "{from}") || !strings.Contains(l.URL, "{to}") {
				add("%s: range_limit needs {from} and {to} in the url", at)
			}
		}
		if l.ToExclusive && !strings.Contains(l.URL, "{to}") {
			add("%s: to_exclusive needs {to} in the url", at)
		}
		// A year segment would end on January 1 of the next year. No site is
		// known to need both.
		if l.ToExclusive && l.RangeLimit != "" {
			add("%s: to_exclusive cannot be combined with range_limit", at)
		}
	}
	return out
}

// checkDateFormat accepts YYYY, MM and DD once each, in any order, separated
// by punctuation.
func checkDateFormat(format string) error {
	rest := format
	for _, token := range []string{"YYYY", "MM", "DD"} {
		if strings.Count(format, token) != 1 {
			return fmt.Errorf("date_format %q needs YYYY, MM and DD once each", format)
		}
		rest = strings.Replace(rest, token, "", 1)
	}
	if strings.ContainsFunc(rest, func(r rune) bool { return !strings.ContainsRune("-/. ", r) }) {
		return fmt.Errorf("date_format %q may separate the tokens only with - / . or a space", format)
	}
	return nil
}

// publicHost rejects names that cannot be a public website. It does no DNS
// lookup, so a name that resolves to a private address still passes.
func publicHost(host string) error {
	if _, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil || strings.Contains(host, ":") {
		return fmt.Errorf("%q is an IP address, not a hostname", host)
	}
	labels := strings.Split(host, ".")
	if len(host) > 253 || slices.ContainsFunc(labels, func(l string) bool { return !hostLabel.MatchString(l) }) {
		return fmt.Errorf("%q is not a lowercase hostname", host)
	}
	last := labels[len(labels)-1]
	switch {
	case len(labels) < 2:
		return fmt.Errorf("%q has no domain", host)
	case digits.MatchString(last):
		return fmt.Errorf("%q is an IP address, not a hostname", host)
	case last == "local" || last == "internal" || last == "localhost":
		return fmt.Errorf("%q is not a public hostname", host)
	}
	return nil
}

// publicURL parses an absolute https URL on a public host.
func publicURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return nil, err
	case u.Scheme != "https":
		return nil, fmt.Errorf("%q must use https", raw)
	case u.User != nil:
		return nil, fmt.Errorf("%q must not carry credentials", raw)
	case u.Fragment != "" || u.Opaque != "":
		return nil, fmt.Errorf("%q is not a plain https URL", raw)
	case u.Port() != "" && u.Port() != "443":
		return nil, fmt.Errorf("%q must use the default port", raw)
	}
	if err := publicHost(u.Hostname()); err != nil {
		return nil, err
	}
	return u, nil
}

// urlProblems checks every address of an expanded configuration.
func urlProblems(r *Resolved) []string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	base, err := publicURL(r.BaseURL)
	if err == nil && (strings.Trim(base.Path, "/") != "" || base.RawQuery != "") {
		err = fmt.Errorf("%q must be an origin without a path or query", r.BaseURL)
	}
	if err != nil {
		add("base_url: %v", err)
	}
	for i, l := range r.Listings {
		if base == nil {
			break
		}
		// The walker's own placeholders never change the origin.
		sample := l.URL
		for name := range reserved {
			sample = strings.ReplaceAll(sample, "{"+name+"}", "0")
		}
		u, err := base.Parse(sample)
		if err != nil || !strings.HasPrefix(l.URL, "/") || u.Scheme != base.Scheme || u.Host != base.Host || u.User != nil || u.Fragment != "" {
			add("listings[%d].url: %q must be a path and query on %s", i, l.URL, base.Host)
		}
	}
	for i, host := range r.DocumentHosts {
		if err := publicHost(host); err != nil {
			add("document_hosts[%d]: %v", i, err)
		} else if slices.Contains(r.DocumentHosts[:i], host) {
			add("document_hosts[%d]: %q is listed twice", i, host)
		}
	}
	if r.GranicusByDate != "" {
		feed, err := publicURL(r.GranicusByDate)
		if err != nil {
			add("granicus_by_date: %v", err)
		} else if base != nil && feed.Hostname() != base.Hostname() && !slices.Contains(r.DocumentHosts, feed.Hostname()) {
			// The feed is the one page fetched off the base_url host. Listing
			// its host keeps document_hosts the whole set of other hosts the
			// walker may contact.
			add("granicus_by_date: host %q is not listed in document_hosts", feed.Hostname())
		}
	}
	return out
}

// listingProblems checks a source's listings as a set, after `each` has been
// expanded: the walker requests every one of them on every pass.
func listingProblems(r *Resolved) []string {
	var out []string
	if len(r.Listings) > MaxListings {
		out = append(out, fmt.Sprintf("%d listings, and a source may have at most %d: use a page that lists several bodies, or split the source", len(r.Listings), MaxListings))
	}
	for i, l := range r.Listings {
		if l.Each != "" {
			out = append(out, fmt.Sprintf("listings[%d]: each %q is not expanded; catalog.Resolve does that", i, l.Each))
		}
		if j := slices.IndexFunc(r.Listings[:i], func(other Listing) bool { return other.URL == l.URL }); j >= 0 {
			out = append(out, fmt.Sprintf("listings[%d] and listings[%d] are the same page, %s", j, i, l.URL))
		}
	}
	return out
}

// Validate reports whether the walker can run this configuration. Resolve
// has already applied it; it is exported for configurations built by hand.
func (r Resolved) Validate() error {
	if r.Native {
		return fmt.Errorf("source %s uses native kind %s, which the host's own connector runs", r.ID, r.Scraper)
	}
	problems := slices.Concat(configProblems(&r), urlProblems(&r), listingProblems(&r))
	if r.ID == "" || r.Scraper == "" {
		problems = append(problems, "id and scraper are required")
	}
	if r.Mode != ModeDirected && r.Format != "html" && r.Format != "json" {
		problems = append(problems, "format must be html or json")
	}
	if _, err := loadZone(r.Timezone); err != nil {
		problems = append(problems, err.Error())
	}
	if len(problems) > 0 {
		return fmt.Errorf("source %s: %s", r.ID, strings.Join(problems, "; "))
	}
	return nil
}

// loadZone accepts IANA names only. time.LoadLocation also accepts "" and
// "Local", which would make times depend on the machine.
func loadZone(name string) (*time.Location, error) {
	if name == "" || name == "Local" {
		return nil, fmt.Errorf("timezone %q is not an IANA zone name", name)
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("timezone %q does not load: %v", name, err)
	}
	return loc, nil
}

func jurisdictionProblems(j Jurisdiction) []string {
	var out []string
	if len(j.Counties)+len(j.Cities) == 0 {
		out = append(out, "jurisdiction needs at least one county or city")
	}
	for i, slug := range j.Counties {
		if _, ok := geo.LookupCounty(slug); !ok {
			out = append(out, fmt.Sprintf("unknown county %q, expected one of %s", slug, strings.Join(geo.CountySlugs(), ", ")))
		} else if slices.Contains(j.Counties[:i], slug) {
			out = append(out, fmt.Sprintf("county %q is listed twice", slug))
		}
	}
	for i, slug := range j.Cities {
		city, ok := geo.LookupCity(slug)
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("unknown city %q, see host/geo/places.go", slug))
		case slices.Contains(j.Cities[:i], slug):
			out = append(out, fmt.Sprintf("city %q is listed twice", slug))
		case slices.Contains(j.Counties, city.ParentSlug):
			out = append(out, fmt.Sprintf("city %q is already covered by county %q", slug, city.ParentSlug))
		}
	}
	return out
}

// ErrNoSource is what Resolve returns, wrapped, for an id the catalog does
// not hold. Test for it with errors.Is.
var ErrNoSource = errors.New("no such source")

// Resolve returns the expanded configuration of one source: its params
// substituted into the scraper's URLs, and each listing with `each`
// repeated once per element. An unknown id is an error wrapping ErrNoSource.
func (c *Catalog) Resolve(id string) (Resolved, error) {
	if _, ok := c.Sources[id]; !ok {
		return Resolved{}, fmt.Errorf("%w: %q", ErrNoSource, id)
	}
	r, problems := c.resolve(id)
	if len(problems) > 0 {
		return Resolved{}, joinProblems(problems)
	}
	return r, nil
}

// ResolveSource resolves a source that is not in the catalog, such as one a
// host defines to aim a scraper at its own copy of a site, against the
// catalog's scrapers and native kinds. The rules are Resolve's, with two
// differences: the id must be one the catalog does not hold, and the
// jurisdiction may be empty, because a source that stands for no entity
// governs no place. A jurisdiction that is given is checked as Resolve checks
// it.
func (c *Catalog) ResolveSource(src Source) (Resolved, error) {
	if !validSlug(src.ID) {
		return Resolved{}, fmt.Errorf("source id %q must be lowercase letters, digits and hyphens", src.ID)
	}
	if _, ok := c.Sources[src.ID]; ok {
		return Resolved{}, fmt.Errorf("source id %q is already a catalog source: use Resolve, or choose another id", src.ID)
	}
	r, problems := c.resolveSource(&src, "source "+src.ID, len(src.Jurisdiction.Counties)+len(src.Jurisdiction.Cities) > 0)
	if len(problems) > 0 {
		return Resolved{}, joinProblems(problems)
	}
	return r, nil
}

func (c *Catalog) resolve(id string) (Resolved, []Problem) {
	file := sourcesDir + "/" + id + "/source.yaml"
	src, ok := c.Sources[id]
	if !ok {
		return Resolved{}, []Problem{{Rule: RuleLayout, Path: file, Detail: fmt.Sprintf("no source %q", id)}}
	}
	return c.resolveSource(src, file, true)
}

// resolveSource resolves src and reports its problems against file. The
// jurisdiction is checked only when checkJurisdiction is set.
func (c *Catalog) resolveSource(src *Source, file string, checkJurisdiction bool) (Resolved, []Problem) {
	var problems []Problem
	report := func(rule, format string, args ...any) {
		problems = append(problems, Problem{Rule: rule, Path: file, Detail: fmt.Sprintf(format, args...)})
	}
	r := Resolved{ID: src.ID, Name: src.Name, Timezone: src.Timezone, Jurisdiction: src.Jurisdiction,
		Scraper: src.Scraper, Params: map[string]any{}}
	if strings.TrimSpace(src.Name) == "" || strings.TrimSpace(src.Name) != src.Name || strings.ContainsAny(src.Name, "\r\n\t") {
		report(RuleConfig, "name is required and is one line")
	}
	if _, err := loadZone(src.Timezone); err != nil {
		report(RuleTimezone, "%v", err)
	}
	if checkJurisdiction {
		for _, detail := range jurisdictionProblems(src.Jurisdiction) {
			report(RuleJurisdiction, "%s", detail)
		}
	}

	var declared map[string]Param
	scraper := c.Scrapers[src.Scraper]
	if kind, native := c.Native[src.Scraper]; native {
		r.Native, declared = true, kind.Params
	} else if scraper != nil {
		r.Runtime, r.Mode, declared = scraper.Runtime, scraper.Mode, scraper.Params
	} else {
		if c.broken[src.Scraper] {
			// The scraper's own findings are reported against its files.
			report(RuleScraper, "scraper %q did not load", src.Scraper)
		} else {
			report(RuleScraper, "scraper %q is neither a directory under scrapers/ nor a native kind", src.Scraper)
		}
		return r, problems
	}
	values, details := checkWith(declared, src.With)
	for _, detail := range details {
		report(RuleParams, "%s", detail)
	}
	if len(details) > 0 || r.Native {
		r.Params = values
		return r, problems
	}
	r.Params = values

	expanded := true
	expandInto := func(field, tmpl string, kind templateKind, values map[string]any) string {
		value, err := expand(tmpl, kind, values, declared)
		if err != nil {
			expanded = false
			report(RuleURL, "%s: %v", field, err)
		}
		return value
	}
	r.BaseURL = expandInto("base_url", scraper.BaseURL, baseTemplate, values)
	for i, host := range scraper.DocumentHosts {
		r.DocumentHosts = append(r.DocumentHosts, expandInto(fmt.Sprintf("document_hosts[%d]", i), host, hostTemplate, values))
	}
	for i, l := range scraper.Listings {
		field := fmt.Sprintf("listings[%d].url", i)
		if l.Each == "" {
			l.URL = expandInto(field, l.URL, listingTemplate, values)
			r.Listings = append(r.Listings, l)
			continue
		}
		// One listing per element, with the element standing where the
		// whole list would. The walker sees ordinary listings.
		var elements []any
		switch list := values[l.Each].(type) {
		case []string:
			for _, item := range list {
				elements = append(elements, item)
			}
		case []int:
			for _, item := range list {
				elements = append(elements, item)
			}
		}
		tmpl, each := l.URL, l.Each
		l.Each = ""
		for _, element := range elements {
			one := maps.Clone(values)
			one[each] = element
			l.URL = expandInto(field, tmpl, listingTemplate, one)
			r.Listings = append(r.Listings, l)
		}
	}
	if r.Mode != ModeDirected && len(r.Listings) == 0 {
		report(RuleListings, "no listings: each one is repeated over a param this source leaves empty")
	}
	r.DetailFormat, r.AttachmentsFormat = scraper.DetailFormat, scraper.AttachmentsFormat
	r.Format = scraper.Format
	if r.Format == "" && r.Mode != ModeDirected {
		r.Format = "html"
	}
	r.Seeds = slices.Clone(scraper.Seeds)
	r.BodyFromTitle, r.DateFromTitle = scraper.BodyFromTitle, scraper.DateFromTitle
	r.ClassifyByLabel = scraper.ClassifyByLabel
	r.Minutes, r.GranicusByDate = scraper.Minutes, scraper.GranicusByDate
	if expanded {
		for _, detail := range urlProblems(&r) {
			report(RuleURL, "%s (after substituting this source's params)", detail)
		}
		for _, detail := range listingProblems(&r) {
			report(RuleListings, "%s (after substituting this source's params)", detail)
		}
	}
	return r, problems
}
