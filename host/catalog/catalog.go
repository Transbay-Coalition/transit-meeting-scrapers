// Package catalog loads scraper and source configuration, expands a source's
// params into the settings the walker consumes, and lints the whole set.
//
// Every path is relative to an fs.FS rooted at the repository root, so the
// same code reads a checkout (os.DirFS) and the embedded catalog (embed.FS).
// The formats are specified in docs/contract.md.
package catalog

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

const (
	scrapersDir = "scrapers"
	sourcesDir  = "sources"
	nativeDir   = "host/native"
)

// Runtime is how a scraper's code is started. It is derived from the files in
// the scraper directory; configuration cannot name a command.
type Runtime string

const (
	Python Runtime = "python" // parser.py, run by sdk/python/runner.py
	Go     Runtime = "go"     // main.go, built to an executable
)

// The values of Param.Type.
const (
	TypeString     = "string"
	TypeInt        = "int"
	TypeStringList = "string_list"
	TypeIntList    = "int_list"
	// TypePath is one or more URL path segments separated by "/", such as
	// "government/city-council/meetings". In a URL path each segment is
	// escaped and the separators are kept. It cannot be part of a hostname.
	TypePath     = "path"
	TypePathList = "path_list"
)

// Param declares one value a source supplies in `with`.
type Param struct {
	Type string `yaml:"type"` // one of the Type constants
	// Pattern must match the whole value. For a list it applies to each
	// element, for an int to its decimal form and for a path to each
	// segment.
	Pattern  string `yaml:"pattern"`
	MinItems int    `yaml:"min_items"`
	Required *bool  `yaml:"required"`
}

func (p Param) required() bool { return p.Required == nil || *p.Required }

func (p Param) list() bool {
	return p.Type == TypeStringList || p.Type == TypeIntList || p.Type == TypePathList
}

func (p Param) path() bool { return p.Type == TypePath || p.Type == TypePathList }

// MaxListings is the most listings one source resolves to, counting one for
// each element of a param a listing is repeated over. Every listing is
// requested on every pass, at least one page each, so the count is a floor
// on the requests a pass makes to one site whether or not anything changed.
const MaxListings = 12

// ModeDirected opts a scraper into a whole-run invocation.
const ModeDirected = "directed"

// Listing is one paginated index of meetings.
type Listing struct {
	URL    string `yaml:"url"`
	Parser string `yaml:"parser"`
	Format string `yaml:"format"`
	Period string `yaml:"period"`
	Body   string `yaml:"body"`
	// Each names a list param: the listing is repeated once per element,
	// with {param} in URL standing for that element. Resolve expands it, so
	// it is empty on a Resolved listing.
	Each        string `yaml:"each"`
	NewestFirst bool   `yaml:"newest_first"`
	FirstCursor string `yaml:"first_cursor"`
	// FirstPage is the number {page} has on the first page: 0 or 1.
	FirstPage  int    `yaml:"first_page"`
	DateFormat string `yaml:"date_format"`
	// RangeLimit is the widest {from}..{to} range the site answers in one
	// request. With RangeCalendarYear the walker asks once per calendar year
	// the two days cover.
	RangeLimit string `yaml:"range_limit"`
	// ToExclusive says the site leaves out {to}'s own day, so the walker
	// sends the day after the last day it wants. Not with RangeLimit.
	ToExclusive bool `yaml:"to_exclusive"`
	// NoMeetingPage states that the meetings on this listing have no page of
	// their own: each row is complete, with inline_detail and no page.
	// Otherwise a complete row names its page or sets its own marker.
	NoMeetingPage bool `yaml:"no_meeting_page"`
}

// RangeCalendarYear is the one RangeLimit: one request spans at most one
// calendar year.
const RangeCalendarYear = "calendar_year"

// CalendarPeriod returns the local calendar unit selected by this listing.
// A URL with {year} alone is shorthand for period: year.
func (l Listing) CalendarPeriod() string {
	if l.Period == "" && strings.Contains(l.URL, "{year}") {
		return "year"
	}
	return l.Period
}

// ParserName is the listing parser the host asks for.
func (l Listing) ParserName() string {
	if l.Parser == "" {
		return "listing"
	}
	return l.Parser
}

// Scraper is one scrapers/<name>/scraper.yaml plus what its directory implies.
type Scraper struct {
	Name string `yaml:"-"`
	// Runtime is empty when the directory holds neither or both of
	// parser.py and main.go, which Lint reports.
	Runtime Runtime `yaml:"-"`

	Description       string           `yaml:"description"`
	Mode              string           `yaml:"mode"`
	Params            map[string]Param `yaml:"params"`
	BaseURL           string           `yaml:"base_url"`
	Format            string           `yaml:"format"`
	DetailFormat      string           `yaml:"detail_format"`
	AttachmentsFormat string           `yaml:"attachments_format"`
	DocumentHosts     []string         `yaml:"document_hosts"`
	Seeds             []string         `yaml:"seeds"`
	Listings          []Listing        `yaml:"listings"`
	BodyFromTitle     bool             `yaml:"body_from_title"`
	DateFromTitle     bool             `yaml:"date_from_title"`
	ClassifyByLabel   bool             `yaml:"classify_by_label"`
	Minutes           string           `yaml:"minutes"`
	GranicusByDate    string           `yaml:"granicus_by_date"`
}

// NativeKind is one host/native/<kind>.yaml: a connector built into the host
// that sources may target. Only its params are public.
type NativeKind struct {
	Name        string           `yaml:"-"`
	Description string           `yaml:"description"`
	Params      map[string]Param `yaml:"params"`
}

// Jurisdiction lists the places an entity governs, as host/geo slugs.
type Jurisdiction struct {
	Counties []string `yaml:"counties"`
	Cities   []string `yaml:"cities"`
}

// Source is one sources/<id>/source.yaml.
type Source struct {
	ID           string         `yaml:"id"`
	Name         string         `yaml:"name"`
	Timezone     string         `yaml:"timezone"`
	Jurisdiction Jurisdiction   `yaml:"jurisdiction"`
	Scraper      string         `yaml:"scraper"`
	With         map[string]any `yaml:"with"`
}

// Catalog is every scraper, source and native kind under one root.
type Catalog struct {
	Scrapers map[string]*Scraper
	Sources  map[string]*Source
	Native   map[string]*NativeKind

	// Scraper directories that exist but did not load. A source pointing at
	// one is not also reported as an unresolved reference.
	broken map[string]bool
	// Source directories that did not load. While there are any, which
	// scrapers are in use is unknown.
	unread int
}

// SourceIDs returns every source id in order.
func (c *Catalog) SourceIDs() []string { return slices.Sorted(maps.Keys(c.Sources)) }

// Problem is one lint finding.
type Problem struct {
	Rule   string // stable short code, see the rule constants
	Path   string // file or directory, relative to the root
	Detail string
}

func (p Problem) Error() string { return fmt.Sprintf("%s: %s [%s]", p.Path, p.Detail, p.Rule) }

// Rule codes, one per kind of finding.
const (
	RuleLayout       = "layout"       // nothing to check, or a directory without its config file or README
	RuleYAML         = "yaml"         // strict YAML: unknown keys, more than one document
	RuleID           = "id"           // slug-shaped names; a source id equals its directory
	RuleUnique       = "unique"       // a scraper may not share a native kind's name
	RuleSchema       = "schema"       // param declarations
	RuleConfig       = "config"       // settings that are missing or contradict each other
	RuleTemplate     = "template"     // placeholders in URL templates
	RuleScraper      = "scraper"      // a source's scraper is a scraper directory or a native kind
	RuleParams       = "params"       // `with` matches the declared params
	RuleURL          = "url"          // expanded URLs: https, public host, same origin
	RuleListings     = "listings"     // a source's expanded listings: distinct, at most MaxListings
	RuleDuplicate    = "duplicate"    // two sources with one scraper and the same params
	RuleTimezone     = "timezone"     // the zone loads
	RuleJurisdiction = "jurisdiction" // slugs exist in host/geo
	RuleFiles        = "files"        // fixtures and expectations, or a README for a native kind
	RuleRuntime      = "runtime"      // exactly one of parser.py / main.go
	RuleParser       = "parser"       // listing parser names exist
	RuleUnused       = "unused"       // a scraper no source uses is never replayed
)

var slug = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func validSlug(s string) bool { return len(s) <= 63 && slug.MatchString(s) }

// Load reads the catalog and fails on any file that is malformed. It does
// not check sources against scrapers: Resolve does that for one source, and
// Lint for all of them along with everything else.
func Load(fsys fs.FS) (*Catalog, error) {
	c, problems := load(fsys)
	if len(problems) > 0 {
		return nil, joinProblems(problems)
	}
	return c, nil
}

func joinProblems(problems []Problem) error {
	errs := make([]error, len(problems))
	for i, p := range problems {
		errs[i] = p
	}
	return errors.Join(errs...)
}

// decodeStrict reads exactly one YAML document and rejects unknown keys.
func decodeStrict(data []byte, out any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil {
		if err == io.EOF {
			return errors.New("file is empty")
		}
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("expected exactly one YAML document")
	}
	return nil
}

// subdirs lists the entries of dir that hold a scraper or a source. Hidden
// and underscore-prefixed directories and plain files are not entries.
func subdirs(fsys fs.FS, dir string) ([]string, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(e.Name(), "_") {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

func exists(fsys fs.FS, name string) bool {
	info, err := fs.Stat(fsys, name)
	return err == nil && info.Mode().IsRegular()
}

func load(fsys fs.FS) (*Catalog, []Problem) {
	c := &Catalog{Scrapers: map[string]*Scraper{}, Sources: map[string]*Source{},
		Native: map[string]*NativeKind{}, broken: map[string]bool{}}
	var problems []Problem
	report := func(rule, file, format string, args ...any) {
		problems = append(problems, Problem{Rule: rule, Path: file, Detail: fmt.Sprintf(format, args...)})
	}

	kinds, err := fs.ReadDir(fsys, nativeDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		report(RuleLayout, nativeDir, "%v", err)
	}
	for _, e := range kinds {
		name, isYAML := strings.CutSuffix(e.Name(), ".yaml")
		if e.IsDir() || !isYAML {
			continue
		}
		file := path.Join(nativeDir, e.Name())
		if !validSlug(name) {
			report(RuleID, file, "native kind %q must be lowercase letters, digits and hyphens", name)
			continue
		}
		data, err := fs.ReadFile(fsys, file)
		if err != nil {
			report(RuleLayout, file, "%v", err)
			continue
		}
		kind := &NativeKind{Name: name}
		if err := decodeStrict(data, kind); err != nil {
			report(RuleYAML, file, "%v", err)
			continue
		}
		for _, detail := range paramDeclProblems(kind.Params) {
			report(RuleSchema, file, "%s", detail)
		}
		c.Native[name] = kind
	}

	names, err := subdirs(fsys, scrapersDir)
	if err != nil {
		report(RuleLayout, scrapersDir, "%v", err)
	}
	for _, name := range names {
		dir := path.Join(scrapersDir, name)
		file := path.Join(dir, "scraper.yaml")
		c.broken[name] = true
		if !validSlug(name) {
			report(RuleID, dir, "scraper name %q must be lowercase letters, digits and hyphens", name)
			continue
		}
		if _, clash := c.Native[name]; clash {
			report(RuleUnique, dir, "scraper %q has the same name as a native kind", name)
			continue
		}
		data, err := fs.ReadFile(fsys, file)
		if err != nil {
			report(RuleLayout, dir, "missing scraper.yaml")
			continue
		}
		s := &Scraper{Name: name}
		if err := decodeStrict(data, s); err != nil {
			report(RuleYAML, file, "%v", err)
			continue
		}
		python, golang := exists(fsys, path.Join(dir, "parser.py")), exists(fsys, path.Join(dir, "main.go"))
		// Neither or both leaves the runtime empty. Lint reports that, and
		// Load does not, so a page can be captured before its parser exists.
		switch {
		case python && !golang:
			s.Runtime = Python
		case golang && !python:
			s.Runtime = Go
		}
		before := len(problems)
		if strings.ContainsAny(strings.TrimSpace(s.Description), "\r\n") {
			report(RuleConfig, file, "description is one line")
		}
		for _, detail := range paramDeclProblems(s.Params) {
			report(RuleSchema, file, "%s", detail)
		}
		for _, detail := range configProblems(s.unexpanded()) {
			report(RuleConfig, file, "%s", detail)
		}
		for _, detail := range templateProblems(s) {
			report(RuleTemplate, file, "%s", detail)
		}
		if len(problems) == before {
			delete(c.broken, name)
			c.Scrapers[name] = s
		}
	}

	ids, err := subdirs(fsys, sourcesDir)
	if err != nil {
		report(RuleLayout, sourcesDir, "%v", err)
	}
	for _, id := range ids {
		dir := path.Join(sourcesDir, id)
		file := path.Join(dir, "source.yaml")
		c.unread++
		if !validSlug(id) {
			report(RuleID, dir, "source id %q must be lowercase letters, digits and hyphens", id)
			continue
		}
		data, err := fs.ReadFile(fsys, file)
		if err != nil {
			report(RuleLayout, dir, "missing source.yaml")
			continue
		}
		src := &Source{}
		if err := decodeStrict(data, src); err != nil {
			report(RuleYAML, file, "%v", err)
			continue
		}
		if src.ID != id {
			report(RuleID, file, "id %q must equal the directory name %q", src.ID, id)
			continue
		}
		c.unread--
		c.Sources[id] = src
	}
	return c, problems
}
