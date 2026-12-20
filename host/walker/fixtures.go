package walker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

// Inventory is a source's inventory.yaml.
type Inventory struct {
	// Pages are the exact response routes shared by capture and replay: the
	// fixture file for each path and query, or absolute URL.
	Pages map[string]string `yaml:"pages"`
}

// LoadInventory reads the exact response routes shared by capture and replay.
func LoadInventory(dir string) (map[string]string, error) {
	inv, err := ReadInventory(dir)
	return inv.Pages, err
}

// ReadInventory reads a source's inventory.yaml.
func ReadInventory(dir string) (Inventory, error) {
	f, err := os.Open(filepath.Join(dir, "inventory.yaml"))
	if err != nil {
		return Inventory{}, err
	}
	defer f.Close()
	var inventory Inventory
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err := dec.Decode(&inventory); err != nil {
		return Inventory{}, fmt.Errorf("%s: %w", f.Name(), err)
	}
	if dec.Decode(new(any)) != io.EOF || inventory.Pages == nil {
		return Inventory{}, fmt.Errorf("%s: expected one YAML document containing pages", f.Name())
	}
	for route, file := range inventory.Pages {
		if strings.TrimSpace(route) == "" || !filepath.IsLocal(file) || filepath.Clean(file) == "." {
			return Inventory{}, fmt.Errorf("%s: invalid route %q or file %q", f.Name(), route, file)
		}
	}
	return inventory, nil
}

// FixtureSelection describes a single response, independent of any walk.
type FixtureSelection struct {
	// Listing is an index into the source's resolved listings. Page is the
	// page number as it appears in the URL. Each is -1 if omitted; an
	// omitted Page is the listing's first page.
	Listing, Page       int
	Seed, Cursor        string
	Detail, Attachments string
	// From and To are the days for a listing's {from} and {to}, as
	// YYYY-MM-DD in the source's timezone. Each is required exactly when
	// the listing's URL has the placeholder. For calendar periods,
	// From selects the period containing that day.
	From, To string
}

type FixtureTarget struct {
	URL   *url.URL
	Stage string
	spec  catalog.Listing
}

// SelectFixture uses the same listing templates and cursor escaping as Discover.
func (c *Adapter) SelectFixture(s FixtureSelection) (FixtureTarget, error) {
	var target FixtureTarget
	var path string
	if s.Detail != "" || s.Attachments != "" {
		if s.Listing != -1 || s.Page != -1 || s.Seed != "" || s.Cursor != "" || s.From != "" || s.To != "" || (s.Detail != "" && s.Attachments != "") {
			return target, errors.New("select exactly one listing, detail or attachments page")
		}
		target.Stage, path = "detail", s.Detail
		if s.Attachments != "" {
			target.Stage, path = "attachments", s.Attachments
		}
	} else {
		if s.Listing < 0 || s.Listing >= len(c.cfg.Listings) {
			var b strings.Builder
			fmt.Fprintf(&b, "select a listing by its index, 0 to %d:", len(c.cfg.Listings)-1)
			for i, l := range c.cfg.Listings {
				fmt.Fprintf(&b, "\n  %d  %s  (parser %s)", i, l.URL, l.ParserName())
			}
			return target, errors.New(b.String())
		}
		spec := c.cfg.Listings[s.Listing]
		target.Stage, target.spec = "listing", spec
		if strings.Contains(spec.URL, "{seed}") != (s.Seed != "") || (s.Seed != "" && !slices.Contains(c.cfg.Seeds, s.Seed)) {
			return target, errors.New("supply a configured -seed only for a seeded listing")
		}
		if (s.Page >= 0 && !strings.Contains(spec.URL, "{page}")) || (s.Cursor != "" && spec.FirstCursor == "") {
			return target, errors.New("pagination flags do not match listing URL")
		}
		// Page is the number as the URL has it, so the first page of a
		// listing with first_page: 1 is page 1.
		page := spec.FirstPage
		if s.Page != -1 {
			page = s.Page
		}
		if page < spec.FirstPage {
			return target, fmt.Errorf("this listing's pages count from %d, got page %d", spec.FirstPage, s.Page)
		}
		pattern := strings.ReplaceAll(spec.URL, "{seed}", s.Seed)
		var days []time.Time
		for _, edge := range []struct{ name, day string }{{"from", s.From}, {"to", s.To}} {
			if spec.CalendarPeriod() != "" && edge.name == "from" {
				if edge.day == "" {
					return target, errors.New("supply -from with a day in the requested period")
				}
			} else if strings.Contains(spec.URL, "{"+edge.name+"}") != (edge.day != "") {
				return target, fmt.Errorf("supply -%s exactly when the listing URL has {%s}", edge.name, edge.name)
			}
			if edge.day == "" {
				continue
			}
			day, err := time.ParseInLocation(time.DateOnly, edge.day, c.loc)
			if err != nil {
				return target, fmt.Errorf("-%s: expected a day as YYYY-MM-DD, got %q", edge.name, edge.day)
			}
			days = append(days, day)
			if spec.CalendarPeriod() != "" {
				pattern = fillPeriod(pattern, day.Year(), day.Month())
			} else if edge.name == "to" {
				pattern = fill(pattern, "to", c.toDay(day, spec))
			} else {
				pattern = fill(pattern, "from", c.day(day, spec.DateFormat))
			}
		}
		// One page is one request, and a listing limited to a calendar year
		// asks for one year at a time.
		if spec.RangeLimit == catalog.RangeCalendarYear && len(days) == 2 {
			if years := c.years(days[0], days[1]); len(years) > 1 {
				var b strings.Builder
				fmt.Fprintf(&b, "listing %d has range_limit: calendar_year, so it is requested once per calendar year; select one at a time:", s.Listing)
				for _, year := range years {
					fmt.Fprintf(&b, "\n  -from %s -to %s", year[0].Format(time.DateOnly), year[1].Format(time.DateOnly))
				}
				return target, errors.New(b.String())
			}
		}
		p := pager{spec: spec, pattern: pattern, cursor: spec.FirstCursor, used: map[string]bool{}}
		if s.Cursor != "" {
			p.cursor = s.Cursor
		}
		var err error
		path, err = p.path(page - spec.FirstPage)
		if err != nil {
			return target, err
		}
	}
	u, err := c.base.Parse(path)
	if err != nil || u.Scheme != c.base.Scheme || u.Host != c.base.Host || u.User != nil || u.Fragment != "" {
		return target, fmt.Errorf("expected a same-origin page, got %q", path)
	}
	target.URL = u
	return target, nil
}

// InspectFixture invokes just the selected page parser. It never follows links.
// Expectation snippets intentionally omit totals and other multi-page results.
func (c *Adapter) InspectFixture(ctx context.Context, target FixtureTarget, file string, data []byte, expect bool) ([]byte, error) {
	r, err := c.parse(ctx, target.Stage, target.URL.String(), data, target.spec.Parser)
	if err != nil {
		return nil, err
	}
	if !expect {
		var result any = r.Attachments
		switch target.Stage {
		case "listing":
			result = r.Listing
		case "detail":
			result = r.Detail
		}
		// Printed for a person: a URL keeps its "&".
		var out bytes.Buffer
		enc := json.NewEncoder(&out)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		err := enc.Encode(result)
		return out.Bytes(), err
	}
	var group, key string
	fields := map[string]any{}
	checks := map[string]any{}
	switch target.Stage {
	case "listing":
		pagination := map[string]any{"has_next": *r.Listing.HasNext}
		if r.Listing.NextCursor != "" {
			pagination["next_cursor"] = r.Listing.NextCursor
		}
		checks["pagination"] = map[string]any{file: pagination}
		// The unreadable rows, then each row that breaks the meeting-page
		// rule: the problems a walk of the page reports.
		var problems []map[string]string
		for _, p := range r.Listing.Problems {
			problems = append(problems, map[string]string{"scope": fmt.Sprintf("%s row %d", target.URL.RequestURI(), p.Row), "detail": p.Detail})
		}
		for _, p := range meetingPageProblems(target.spec, target.URL.RequestURI(), r.Listing.Meetings) {
			problems = append(problems, map[string]string{"scope": p.Scope, "detail": p.Detail})
		}
		if len(problems) > 0 {
			checks["problems"] = problems
		}
		if len(r.Listing.Meetings) == 0 {
			return yaml.Marshal(checks)
		}
		h := r.Listing.Meetings[0]
		group, key = "headers", h.Key
		if h.Detail != "" && key == "" {
			u, err := target.URL.Parse(h.Detail)
			if err != nil {
				return nil, err
			}
			key = u.RequestURI()
		}
		header := meeting.Header{SourceKey: key, Title: h.Title, Body: c.rowBody(target.spec, h)}
		if header.StartUTC, err = c.rowStart(h); err != nil {
			return nil, err
		}
		fields["title"], fields["body"], fields["start"] = header.Title, header.Body, "unknown"
		if !header.StartUTC.IsZero() {
			fields["start"] = header.StartUTC.In(c.loc).Format(time.RFC3339)
		}
		if h.Inline != nil {
			whole := *h.Inline
			whole.Documents = append(slices.Clone(h.Documents), h.Inline.Documents...)
			m, err := c.resolveDetail(header, target.URL, &whole)
			if err != nil {
				return nil, err
			}
			checks["details"] = map[string]any{key: c.draftDetail(m)}
		}
	case "detail":
		group, key = "details", target.URL.RequestURI()
		if r.Detail.Key != "" {
			key = r.Detail.Key
		}
		m, err := c.resolveDetail(meeting.Header{SourceKey: key}, target.URL, r.Detail)
		if err != nil {
			return nil, err
		}
		fields = c.draftDetail(m)
		if r.Detail.Title != "" {
			fields["title"] = r.Detail.Title
		}
	default:
		return nil, errors.New("attachments assertions belong to a parent detail")
	}
	checks[group] = map[string]any{key: fields}
	return yaml.Marshal(checks)
}

// draftDetail drafts the details expectation of a meeting read from one
// page. Inspect reads no attachments page or video feed, so the counts are
// left out when the meeting names an attachments page, and the external count
// when videos come from a feed.
func (c *Adapter) draftDetail(m resolvedDetail) map[string]any {
	refs, _ := c.finish(m.docs)
	fields := map[string]any{"status": m.Status}
	artifacts, external := map[string]any{}, 0
	for _, a := range refs {
		check := map[string]string{"kind": string(a.Kind)}
		if a.Title != "" {
			check["title"] = a.Title
		}
		artifacts[a.Key] = check
		if a.External {
			external++
		}
	}
	if m.extra == nil {
		fields["documents"] = len(refs) - external
		if c.cfg.GranicusByDate == "" {
			fields["external"] = external
		}
	}
	if len(artifacts) > 0 {
		fields["artifacts"] = artifacts
	}
	return fields
}
