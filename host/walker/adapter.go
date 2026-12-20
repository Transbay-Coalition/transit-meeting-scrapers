// Package walker turns one source's configuration and a page parser into
// meetings. It decides which pages to request, applies the date window,
// removes duplicates, validates what the parser returns and enforces the
// limits that hold regardless of configuration. Fetching and running the
// parser are the caller's, through Fetcher and Runner.
package walker

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/docdate"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/listwalk"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meetingparse"
)

// Fetcher returns the body of one page. The caller owns pacing, size limits,
// redirects and timeouts; the walker only decides which page to ask for.
type Fetcher interface {
	Fetch(ctx context.Context, url string) ([]byte, error)
}

// PageFetcher extends Fetcher with the effective URL of the response.
type PageFetcher interface {
	Fetcher
	FetchPage(ctx context.Context, u string) (body []byte, finalURL string, err error)
}

// Runner hands one JSON request to a scraper's parser and returns the JSON
// it wrote to stdout. How the scraper is started, and with what isolation,
// is the implementation's choice. host/runner has the local one.
type Runner interface {
	Run(ctx context.Context, scraper string, request []byte) (stdout []byte, err error)
}

// Options are the settings of one pass that belong to the operator, not to
// the source.
type Options struct {
	// Through is the inclusive forward cutoff for listing requests and page
	// budgets. When unset, use Now plus Forward.
	Through time.Time
	Forward time.Duration
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Scratch holds the file each parser call reads the page from. Empty
	// means os.TempDir().
	Scratch string
	// AuditLead is how long before a complete row's meeting leaves the
	// window that reading it also reads the meeting page the row names, to
	// check that the page shows nothing the row lacks. Zero means no check
	// reads.
	AuditLead time.Duration
	// StopOnError identifies failures that must end the pass even during
	// optional reads, such as an unavailable parser service or open circuit.
	StopOnError func(error) bool
}

// Adapter discovers and hydrates one source's meetings.
type Adapter struct {
	cfg     catalog.Resolved
	loc     *time.Location
	base    *url.URL
	fetcher Fetcher
	runner  Runner
	forward time.Duration
	through time.Time
	clock   func() time.Time
	scratch string
	// auditLead is Options.AuditLead.
	auditLead   time.Duration
	stopOnError func(error) bool
	// followUps counts uses of detail, attachments and feed pages.
	followUps   atomic.Int64
	followMu    sync.Mutex
	followCache map[string]*followResponse
	followBytes int
	rssOnce     sync.Once
	videos      map[string]meetingparse.Video
	videosErr   error // why the pass has no feed
	// OnListing lets offline replay assert pagination before sample mode
	// stops the walk. Set it before discovery.
	OnListing func(pageURL string, hasNext bool, nextCursor string)
}

// New binds a resolved source to the code that runs its parser and the
// transport that fetches its pages. One Adapter serves one pass.
func New(cfg catalog.Resolved, runner Runner, fetcher Fetcher, opts Options) (*Adapter, error) {
	if runner == nil || fetcher == nil {
		return nil, errors.New("a walker requires a parser runner and a page fetcher")
	}
	if cfg.Mode == catalog.ModeDirected {
		return nil, fmt.Errorf("source %s uses a directed runner", cfg.ID)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		return nil, err
	}
	base, err := url.Parse(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	if opts.Forward < 0 {
		return nil, fmt.Errorf("source %s: the forward limit cannot be negative, got %s", cfg.ID, opts.Forward)
	}
	if opts.AuditLead < 0 {
		return nil, fmt.Errorf("source %s: the audit lead cannot be negative, got %s", cfg.ID, opts.AuditLead)
	}
	for _, spec := range cfg.Listings {
		// Without a forward limit {to} would be today, and every upcoming
		// meeting would be missing from a pass that reports success.
		if (strings.Contains(spec.URL, "{to}") || spec.CalendarPeriod() != "") && opts.Forward == 0 && opts.Through.IsZero() {
			return nil, fmt.Errorf("source %s: listing %q needs a forward limit (Options.Through or Options.Forward)", cfg.ID, spec.URL)
		}
	}
	if len(cfg.Seeds) == 0 {
		cfg.Seeds = []string{""}
	}
	return &Adapter{cfg: cfg, loc: loc, base: base, fetcher: fetcher, runner: runner, forward: opts.Forward, through: opts.Through, clock: opts.Now,
		scratch: opts.Scratch, auditLead: opts.AuditLead, stopOnError: opts.StopOnError}, nil
}

func (c *Adapter) stop(ctx context.Context, err error) bool {
	return c.stopOnError != nil && (ctx.Err() != nil || c.stopOnError(err))
}

func (c *Adapter) now() time.Time {
	if c.clock == nil {
		return time.Now()
	}
	return c.clock()
}

func (c *Adapter) ID() meeting.SourceID { return meeting.SourceID(c.cfg.ID) }

// BaseURL returns a copy of the resolved source origin for fixture routes.
func (c *Adapter) BaseURL() url.URL { return *c.base }

func (c *Adapter) Discover(ctx context.Context, w meeting.Window) ([]meeting.Header, error) {
	return c.discover(ctx, w, false)
}

// DiscoverSample verifies just the first response of each listing. Only
// offline fixture replay opts into this, never a normal discovery pass.
func (c *Adapter) DiscoverSample(ctx context.Context, w meeting.Window) ([]meeting.Header, error) {
	return c.discover(ctx, w, true)
}

type listingEntry struct {
	meeting.Header
	dateOnly bool
	// stamps are the stamp values of every row merged into this one.
	stamps []string
	// drops names each document key dropped for having two URLs on two
	// rows, with the problem to report.
	drops map[string]string
	// pageless are the listing pages of the complete rows merged into this
	// one that name no page because their listing sets no_meeting_page.
	pageless []string
	// rejects are the row documents the host could not record.
	rejects []rowReject
	// unusable is set on a row the host could not use, and holds the
	// problem to report. Such an entry is no meeting: it carries only the
	// row's start, which the walk's stop rule reads as it would a usable
	// row's.
	unusable *meeting.Problem
}

// rowReject is a row document the host could not record: its key, and the
// problem to report.
type rowReject struct {
	key     string
	problem meeting.Problem
}

// A day without a clock may overlap the lower bound even if midnight
// precedes it. A known midnight is an exact instant.
func (c *Adapter) inWindow(w meeting.Window, entry listingEntry) bool {
	if w.Contains(entry.StartUTC) {
		return true
	}
	return entry.dateOnly && entry.StartUTC.Before(w.From) &&
		entry.StartUTC.In(c.loc).AddDate(0, 0, 1).After(w.From)
}

// audits reports whether reading the meeting of a complete row also reads
// the meeting page the row names: the row has a start, and leaves the window
// within the audit lead. A row leaves the window at its start, or a row that
// gives only a day at the end of that local day, as inWindow keeps it.
func (c *Adapter) audits(w meeting.Window, entry listingEntry) bool {
	r, ok := entry.Detail.(inlineRecord)
	if !ok || r.own == "" || entry.StartUTC.IsZero() || c.auditLead <= 0 {
		return false
	}
	leave := entry.StartUTC
	if entry.dateOnly {
		leave = entry.StartUTC.In(c.loc).AddDate(0, 0, 1)
	}
	return leave.Before(w.From.Add(c.auditLead))
}

func (c *Adapter) discover(ctx context.Context, w meeting.Window, sample bool) ([]meeting.Header, error) {
	var problems []meeting.Problem
	var lastErr error
	walked := map[string]bool{}
	// One entry per identity, in the order first seen. The window is applied
	// after the walk, to the entry that was kept.
	var order []string
	seen := map[string]listingEntry{}
	conflicts := map[string]bool{}
	var unusable []listingEntry
	visit := func(_ int, p listwalk.Page[listingEntry]) {
		for _, entry := range p.Entries {
			if entry.unusable != nil {
				unusable = append(unusable, entry)
				continue
			}
			key := entry.SourceKey
			prev, ok := seen[key]
			if !ok {
				order = append(order, key)
				seen[key] = entry
				continue
			}
			if conflicts[key] {
				continue
			}
			kept, same := c.reconcile(prev, entry)
			if !same {
				conflicts[key] = true
				lastErr = fmt.Errorf("conflicting meetings for key %q (%s and %s): %s; both dropped", key,
					describeRow(prev, c.loc), describeRow(entry, c.loc), c.differences(prev, entry))
				problems = append(problems, meeting.Problem{Scope: key, Detail: lastErr.Error(), Retryable: true})
				continue
			}
			kept.rejects = slices.Clone(prev.rejects)
			for _, p := range entry.rejects {
				if !slices.Contains(kept.rejects, p) {
					kept.rejects = append(kept.rejects, p)
				}
			}
			seen[key] = kept
		}
	}
	for _, seed := range c.cfg.Seeds {
		for _, spec := range c.cfg.Listings {
			patterns, capSpan, err := c.fillWindow(spec, strings.ReplaceAll(spec.URL, "{seed}", seed), w)
			if err != nil {
				lastErr = fmt.Errorf("%s: %w", spec.URL, err)
				problems = append(problems, meeting.Problem{Scope: spec.URL, Detail: err.Error(), Retryable: true})
				continue
			}
			pattern := patterns[0]
			if walked[pattern] {
				continue
			}
			walked[pattern] = true
			// The walk never seeks: listwalk seeks only toward the upper
			// edge of a bounded historical window, and a walk with an open
			// upper edge reads its pages in order from the first. The
			// window w still filters the rows and sizes the page budget.
			walkWindow := meeting.IncrementalWindow(w.From)
			pages := pager{spec: spec, pattern: pattern, segments: patterns[1:], sample: sample,
				cursor: spec.FirstCursor, used: make(map[string]bool), inWindow: func(e listingEntry) bool { return c.inWindow(w, e) }}
			// A date-only row on the boundary day cannot prove that the
			// rest of the listing is older than the window.
			if !w.From.IsZero() {
				y, m, d := w.From.In(c.loc).Date()
				walkWindow.From = time.Date(y, m, d, 0, 0, 0, 0, c.loc).UTC()
			}
			err = listwalk.Walk(ctx, listwalk.Config[listingEntry]{
				// Newest-first order within one period says nothing about later periods.
				Label: pattern, Window: walkWindow, Past: spec.NewestFirst && len(patterns) == 1,
				MinPages: MinListingPages, DaysPerPage: ListingDaysPerPage, CapSpan: capSpan,
				Fetch: func(ctx context.Context, n int) (listwalk.Page[listingEntry], error) {
					return c.readListing(ctx, &pages, n)
				},
				DateOf: func(h listingEntry) time.Time { return h.StartUTC },
				Visit:  visit,
			})
			problems = append(problems, pages.problems...)
			if err != nil {
				if c.stop(ctx, err) {
					return nil, err
				}
				lastErr = fmt.Errorf("%s: %w", pattern, err)
				problems = append(problems, meeting.Problem{Scope: pattern, Detail: err.Error(), Retryable: true})
			}
		}
	}
	// A row the window would have discarded costs nothing when it is
	// dropped. One without a start is in every window.
	for _, entry := range unusable {
		if c.inWindow(w, entry) {
			problems = append(problems, *entry.unusable)
		}
	}
	// Drop both sides of a conflict, never just the second one. Apply the
	// undated budget only after deduplication, across all listings.
	undated := 0
	var headers []meeting.Header
	for _, key := range order {
		entry := seen[key]
		if conflicts[key] || !c.inWindow(w, entry) {
			continue
		}
		// Retrying cannot heal a key that names two files: the rows will
		// say the same thing on the next pass.
		for _, doc := range slices.Sorted(maps.Keys(entry.drops)) {
			problems = append(problems, meeting.Problem{Scope: key + " document " + doc, Detail: entry.drops[doc]})
		}
		for _, r := range entry.rejects {
			problems = append(problems, r.problem)
		}
		// A row whose listing declares no meeting page is not reported on its
		// own; a row on another listing that names a page contradicts it.
		if page := RowPage(entry.Header); page != "" && len(entry.pageless) > 0 {
			problems = append(problems, meeting.Problem{Scope: key, Detail: fmt.Sprintf("the meeting's row on %s names no page, "+
				"as the row or listing sets no_meeting_page, and its row on another listing names page %s: the listings disagree. "+
				"The page is kept, and checked only while a listing that names it shows the meeting", strings.Join(entry.pageless, " and "), page)})
		}
		h := entry.Header
		h.Evidence = evidence(entry)
		if r, ok := h.Detail.(inlineRecord); ok {
			r.audit, r.dateOnly = c.audits(w, entry), entry.dateOnly
			r.rejected = nil
			for _, reject := range entry.rejects {
				r.rejected = append(r.rejected, reject.key)
			}
			h.Detail = r
		}
		h.NoFetch = c.noFetch(h)
		inline, complete := h.Detail.(inlineRecord)
		if h.StartUTC.IsZero() && (!complete || inline.data.AttachmentsURL != "") {
			undated++
			if undated > MaxUndatedFollowUps {
				continue
			}
		}
		headers = append(headers, h)
	}
	if undated > MaxUndatedFollowUps {
		problems = append(problems, meeting.Problem{Scope: string(c.ID()), Retryable: true,
			Detail: fmt.Sprintf("undated follow-up limit %d reached, skipped %d meetings", MaxUndatedFollowUps, undated-MaxUndatedFollowUps)})
	}
	if over := len(headers) - MaxMeetings; over > 0 {
		headers = headers[:MaxMeetings]
		problems = append(problems, meeting.Problem{Scope: string(c.ID()), Retryable: true,
			Detail: fmt.Sprintf("meeting limit %d reached, skipped %d meetings", MaxMeetings, over)})
	}
	if len(headers) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return headers, meeting.Partial(problems)
}

// reconcile decides what two rows with one identity are, and returns the row
// to keep. A row can appear on adjacent archive pages, or on an upcoming list
// and an archive at once. Their documents and stamps are not compared; merge
// joins them.
//
//   - Rows that agree are one meeting: the first is kept.
//   - Rows that differ only in that one gives the day and the other a time on
//     that local day are one meeting: the row with the time is kept.
//   - Complete rows of which one names a meeting page and the other none are
//     one meeting, also when they differ in the start as above: merge gives
//     the kept row the page.
//   - Anything else is two meetings claiming one identity, and same is false.
func (c *Adapter) reconcile(a, b listingEntry) (kept listingEntry, same bool) {
	if !sameExceptStart(a.Header, b.Header) || conflictingLocations(a, b) {
		return a, false
	}
	if !c.startsAgree(a, b) || (a.dateOnly == b.dateOnly && !sameInline(a.Header, b.Header, false)) {
		return a, false
	}
	kept = a
	if a.dateOnly && !b.dateOnly {
		kept = b
	}
	return merge(kept, a, b), true
}

// A blank location on one listing leaves the other listing's value intact.
func conflictingLocations(a, b listingEntry) bool {
	left, _ := a.Detail.(linkedRecord)
	right, _ := b.Detail.(linkedRecord)
	return left.location != "" && right.location != "" && left.location != right.location
}

// startsAgree reports whether two rows give one start: the same instant, or
// a day and a time on that local day. A row with no start gives no day.
func (c *Adapter) startsAgree(a, b listingEntry) bool {
	if a.dateOnly == b.dateOnly {
		return a.StartUTC.Equal(b.StartUTC)
	}
	day := func(e listingEntry) string { return e.StartUTC.In(c.loc).Format(time.DateOnly) }
	return day(a) == day(b)
}

// differences names what makes two rows with one identity two meetings, for
// the problem that reports them: the fields reconcile found unequal, or that
// one row links detail and the other is complete.
func (c *Adapter) differences(a, b listingEntry) string {
	left, il := a.Detail.(inlineRecord)
	right, ir := b.Detail.(inlineRecord)
	if il != ir {
		return "one row links detail and the other is complete"
	}
	var fields []string
	if conflictingLocations(a, b) {
		fields = append(fields, "location")
	}
	if DetailPath(a.Header) != DetailPath(b.Header) {
		fields = append(fields, "detail link")
	}
	if a.Title != b.Title {
		fields = append(fields, "title")
	}
	if a.BodyKey != b.BodyKey {
		fields = append(fields, "body")
	}
	if !c.startsAgree(a, b) {
		fields = append(fields, "start")
	}
	if il {
		if left.own != "" && right.own != "" && left.own != right.own {
			fields = append(fields, "page")
		}
		l, r := reflect.ValueOf(left.comparable()), reflect.ValueOf(right.comparable())
		for i := range l.NumField() {
			name, _, _ := strings.Cut(l.Type().Field(i).Tag.Get("json"), ",")
			// Documents are joined, not compared; a record's start is
			// compared only between rows that both give a time or both a day.
			if name == "documents" || ((name == "local_start" || name == "time_text") && a.dateOnly != b.dateOnly) {
				continue
			}
			if !reflect.DeepEqual(l.Field(i).Interface(), r.Field(i).Interface()) {
				fields = append(fields, "inline_detail."+name)
			}
		}
	}
	if len(fields) == 0 {
		return "they differ"
	}
	return "they differ in " + strings.Join(fields, ", ")
}

// sameExceptStart compares everything two rows say apart from when the
// meeting starts, their documents and their stamps. The page a row was on is
// incidental.
func sameExceptStart(a, b meeting.Header) bool {
	return DetailPath(a) == DetailPath(b) && a.Title == b.Title && a.BodyKey == b.BodyKey &&
		sameInline(a, b, true)
}

// sameInline compares the complete records two rows carry, if they do, apart
// from their documents. With ignoreStart the records may differ in their
// start. Rows that name two meeting pages are not the same meeting; a row
// that names a page and one that names none are, and merge keeps the page.
func sameInline(a, b meeting.Header, ignoreStart bool) bool {
	left, il := a.Detail.(inlineRecord)
	right, ir := b.Detail.(inlineRecord)
	if il != ir || !il {
		return il == ir
	}
	if left.own != "" && right.own != "" && left.own != right.own {
		return false
	}
	l, r := left.comparable(), right.comparable()
	if ignoreStart {
		l.LocalStart, l.TimeText, r.LocalStart, r.TimeText = "", "", "", ""
	}
	return reflect.DeepEqual(l, r)
}

// comparable is the record r carries without its documents, with its links
// resolved against the listing page it was on: two listings in different
// directories may write one link differently, or one value for two pages.
func (r inlineRecord) comparable() detail {
	d := *r.data
	d.Documents = nil
	if d.SourceURL != "" {
		d.SourceURL = resolve(r.page, d.SourceURL)
	}
	if d.AttachmentsURL != "" {
		d.AttachmentsURL = resolve(r.page, d.AttachmentsURL)
	}
	return d
}

// describeRow prints a row for a problem: its title, its start and the
// meeting page it names, if any.
func describeRow(e listingEntry, loc *time.Location) string {
	s := fmt.Sprintf("%s at %s", e.Title, describeStart(e, loc))
	if page := RowPage(e.Header); page != "" {
		s += " with meeting page " + page
	}
	return s
}

// describeStart prints a row's start for a problem: the local day, with the
// time if the row gave one.
func describeStart(e listingEntry, loc *time.Location) string {
	return describeInstant(e.StartUTC, e.dateOnly, loc)
}

// describeInstant prints a start for a problem: the local day, with the time
// unless the start gives only the day.
func describeInstant(t time.Time, dateOnly bool, loc *time.Location) string {
	switch {
	case t.IsZero():
		return "an unknown time"
	case dateOnly:
		return t.In(loc).Format(time.DateOnly)
	}
	return t.In(loc).Format("2006-01-02 15:04")
}

// dayFormat is the default listings[].date_format.
const dayFormat = "YYYY-MM-DD"

// day formats the local day that contains t, in the source's timezone.
func (c *Adapter) day(t time.Time, format string) string {
	if format == "" {
		format = dayFormat
	}
	y, m, d := t.In(c.loc).Date()
	return strings.NewReplacer("YYYY", fmt.Sprintf("%04d", y), "MM", fmt.Sprintf("%02d", int(m)), "DD", fmt.Sprintf("%02d", d)).Replace(format)
}

// fill substitutes value for every {name} in a listing URL, escaped for the
// part of the URL each one lands in: a path segment before the first "?", a
// query value after it.
func fill(pattern, name, value string) string {
	token := "{" + name + "}"
	var b strings.Builder
	for {
		before, after, found := strings.Cut(pattern, token)
		b.WriteString(before)
		if !found {
			return b.String()
		}
		if strings.Contains(b.String(), "?") {
			b.WriteString(url.QueryEscape(value))
		} else {
			b.WriteString(url.PathEscape(value))
		}
		pattern = after
	}
}

// fillWindow expands calendar periods or fills the date range of a request.
// {from} and {to} give the first and last local day to
// ask the server for. Both are rounded outward to whole days in the source's
// timezone, since the server filter is an optimization and the walker's own
// window filter trims what comes back (see meeting.Window).
//
// {from} is the day containing the window's lower bound. {to} is the day
// containing now plus the forward limit, or the window's upper bound when
// that is set and earlier; with to_exclusive, the day after it.
//
// For a period listing it returns one pattern per local month or year.
// Otherwise it returns one URL pattern, or for a listing with range_limit:
// calendar_year whose days lie in more than one calendar year, one pattern
// per year: the first from {from} to December 31, the last from January 1
// to {to}. The walk requests them in that order as the pages of one listing.
//
// It also returns the span the page budget is sized for: the whole list's
// (listwalk.CapSpan), or the requested slice's when the server cuts both ends.
func (c *Adapter) fillWindow(spec catalog.Listing, pattern string, w meeting.Window) ([]string, time.Duration, error) {
	through := c.through
	if through.IsZero() {
		through = c.now().Add(c.forward)
	}
	budget := w
	if budget.To.IsZero() {
		budget.To = through
	}
	span := listwalk.CapSpan(budget)
	if period := spec.CalendarPeriod(); period != "" {
		if w.From.IsZero() {
			return nil, 0, errors.New("period selection needs a window with a lower bound")
		}
		// To is exclusive, even when it is exactly local midnight. Through
		// is inclusive, so it can itself select the next month or year.
		if !w.To.IsZero() && !through.Before(w.To) {
			through = w.To.Add(-time.Nanosecond)
		}
		if through.Before(w.From) {
			return nil, 0, errors.New("period selection needs a nonempty window")
		}
		return c.periods(pattern, period, w.From, through), span, nil
	}
	var first, last time.Time
	if strings.Contains(pattern, "{from}") {
		if w.From.IsZero() {
			return nil, 0, errors.New("{from} needs a window with a lower bound")
		}
		first = w.From
	}
	if strings.Contains(pattern, "{to}") {
		last = through
		if !w.To.IsZero() && w.To.Before(last) {
			last = w.To
		}
		if !first.IsZero() {
			span = max(0, last.Sub(first))
		}
	}
	if spec.RangeLimit != catalog.RangeCalendarYear || first.IsZero() || last.IsZero() {
		return []string{c.fillDays(pattern, spec, first, last)}, span, nil
	}
	var patterns []string
	for _, days := range c.years(first, last) {
		patterns = append(patterns, c.fillDays(pattern, spec, days[0], days[1]))
	}
	return patterns, span, nil
}

// periods enumerates local calendar fields without stepping by elapsed hours
// or carrying a day like January 31 into the next month.
func (c *Adapter) periods(pattern, period string, first, last time.Time) []string {
	// Use UTC for arithmetic on the local year and month fields, so even
	// zones that skip midnight cannot shift the first day into another month.
	anchor := func(t time.Time) time.Time {
		year, month, _ := t.In(c.loc).Date()
		if period == "year" {
			month = time.January
		}
		return time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
	}
	step := 1
	if period == "year" {
		step = 12
	}
	var out []string
	for d, end := anchor(first), anchor(last); !d.After(end); d = d.AddDate(0, step, 0) {
		out = append(out, fillPeriod(pattern, d.Year(), d.Month()))
	}
	return out
}

func fillPeriod(pattern string, year int, month time.Month) string {
	pattern = fill(pattern, "year", fmt.Sprintf("%04d", year))
	pattern = fill(pattern, "month", strconv.Itoa(int(month)))
	return fill(pattern, "month02", fmt.Sprintf("%02d", month))
}

// fillDays substitutes the local day containing from for {from} and the one
// containing to for {to}, each only when it is set.
func (c *Adapter) fillDays(pattern string, spec catalog.Listing, from, to time.Time) string {
	if !from.IsZero() {
		pattern = fill(pattern, "from", c.day(from, spec.DateFormat))
	}
	if !to.IsZero() {
		pattern = fill(pattern, "to", c.toDay(to, spec))
	}
	return pattern
}

// toDay is what {to} is filled with for the last wanted day containing t:
// that day, or with to_exclusive the day after it.
func (c *Adapter) toDay(t time.Time, spec catalog.Listing) string {
	if spec.ToExclusive {
		local := t.In(c.loc)
		t = time.Date(local.Year(), local.Month(), local.Day()+1, 12, 0, 0, 0, c.loc)
	}
	return c.day(t, spec.DateFormat)
}

// years cuts the local days from first to last at each New Year in the
// source's timezone. Days in one year, or a first day after the last, are
// one range.
func (c *Adapter) years(first, last time.Time) [][2]time.Time {
	from, to := first.In(c.loc).Year(), last.In(c.loc).Year()
	if from >= to {
		return [][2]time.Time{{first, last}}
	}
	var out [][2]time.Time
	for year := from; year <= to; year++ {
		start, end := time.Date(year, 1, 1, 12, 0, 0, 0, c.loc), time.Date(year, 12, 31, 12, 0, 0, 0, c.loc)
		if year == from {
			start = first
		}
		if year == to {
			end = last
		}
		out = append(out, [2]time.Time{start, end})
	}
	return out
}

type pager struct {
	spec         catalog.Listing
	previous     []string
	previousPage int
	pattern      string
	// segments are the patterns still to walk after pattern, for a listing
	// split by period or year range. Each starts at the listing's first page or cursor.
	segments []string
	// start is the walk's page number of the current segment's first page.
	start int
	// sample stops each segment after its first page.
	sample  bool
	cursor  string
	used    map[string]bool
	fetched int // pages requested
	// inWindow reports whether a row is in the pass's window.
	inWindow func(listingEntry) bool
	// problems are the rows the parser reported unreadable, on every page
	// read so far.
	problems []meeting.Problem
}

// path returns the request path of the walk's page n, counted from 0. In the
// URL the page has the number the site gives it: its place in the current
// segment plus first_page.
func (p *pager) path(n int) (string, error) {
	if p.cursor == "" {
		return strings.ReplaceAll(p.pattern, "{page}", strconv.Itoa(n-p.start+p.spec.FirstPage)), nil
	}
	if p.used[p.cursor] {
		return "", fmt.Errorf("repeated cursor %q", p.cursor)
	}
	p.used[p.cursor] = true
	return fill(p.pattern, "cursor", p.cursor), nil
}

// advance checks the pagination of the walk's page n and reports whether
// the walk goes on, and whether it goes on to the next segment's first page.
func (p *pager) advance(n int, hasNext bool, next string) (more, segment bool, err error) {
	if hasNext && p.cursor == "" && !strings.Contains(p.pattern, "{page}") {
		return false, false, errors.New("single-page listing unexpectedly has a next page")
	}
	if p.cursor != "" && hasNext {
		if next == "" {
			return false, false, errors.New("missing next_cursor for paginated response")
		}
		// Check the outgoing cursor even when sample replay stops here.
		if p.used[next] {
			return false, false, fmt.Errorf("repeated cursor %q", next)
		}
		p.cursor = next
	} else if next != "" {
		return false, false, errors.New("unexpected next_cursor on a numbered or final page")
	}
	if hasNext && !p.sample {
		return true, false, nil
	}
	if len(p.segments) == 0 {
		return false, false, nil
	}
	p.pattern, p.segments, p.start = p.segments[0], p.segments[1:], n+1
	p.cursor, p.used = p.spec.FirstCursor, map[string]bool{}
	return true, true, nil
}

// A complete listing row travels with its header. The listing URL resolves
// relative links but is shared by multiple meetings and may change as they age.
type inlineRecord struct {
	page *url.URL
	data *detail
	// dropped are document keys that named two URLs on two rows.
	dropped []string
	// own is the request path and query of the meeting's own page, from the
	// row's page, or "" when the meeting has none.
	own string
	// audit says reading the meeting also reads own to check the row
	// against it. Discover sets it; see audits.
	audit bool
	// dateOnly says the row's start gives only the day. Discover sets it.
	dateOnly bool
	// rejected are the keys of the row documents the host could not
	// record. Discover sets it.
	rejected []string
}

// RowPage returns the request path and query of the meeting page a complete
// row names, or "" for any other row.
func RowPage(h meeting.Header) string {
	r, _ := h.Detail.(inlineRecord)
	return r.own
}

// A linked row travels with its header when the listing said more than the
// link: a publisher ID that identifies the meeting independently of its
// current URL, or documents published on the row itself.
type linkedRecord struct {
	location  string
	cancelled bool
	path      string // request path and query of the meeting's own page
	// docs are the row's documents, with each href already resolved against
	// the listing page. Nil when the row has none.
	docs []document
	// dropped are document keys that named two URLs on two rows.
	dropped []string
}

// DetailPath returns the request path and query, or "" for inline records.
func DetailPath(h meeting.Header) string {
	switch v := h.Detail.(type) {
	case inlineRecord:
		return ""
	case linkedRecord:
		return v.path
	default:
		return h.SourceKey
	}
}

func rowDocuments(h meeting.Header) []document {
	linked, _ := h.Detail.(linkedRecord)
	return linked.docs
}

// ownPage resolves a row's link to a meeting's own page, a detail or a page,
// against the listing page u. It must be non-blank, carry no credentials and
// be on base_url's scheme and host.
func (c *Adapter) ownPage(u *url.URL, ref string) (*url.URL, bool) {
	link, err := u.Parse(ref)
	if err != nil || strings.TrimSpace(ref) == "" || link.User != nil || link.Host != c.base.Host || link.Scheme != c.base.Scheme {
		return nil, false
	}
	return link, true
}

// checkMeetingPage holds a row to what its listing states about meeting
// pages, and returns what is wrong with it, or "". A complete row names its
// meeting's page with page, unless the row or listing sets no_meeting_page; on such
// a listing no row names a page, by page or by detail. The row is kept as the
// parser gave it either way: dropping it would lose a meeting to a mistake
// about a page.
func checkMeetingPage(spec catalog.Listing, item row) string {
	if problem := item.invalidRowFacts(); problem != "" {
		return problem
	}
	switch {
	case !spec.NoMeetingPage && !item.NoMeetingPage && item.Inline != nil && item.Page == "":
		return fmt.Sprintf("%s has inline_detail and no page, and its listing does not set no_meeting_page, so nothing checks the row "+
			"against a meeting page; the row is kept. Give page, the link to the meeting's own page, "+
			"or set no_meeting_page: true on the row or on this listing in scraper.yaml if its meetings have no page of their own", describeItem(item))
	case spec.NoMeetingPage && item.Page != "":
		return fmt.Sprintf("%s names page %q, but its listing sets no_meeting_page: the row and scraper.yaml contradict each other. "+
			"The row is kept with its page, which is checked as any row's page is", describeItem(item), item.Page)
	case spec.NoMeetingPage && item.Inline == nil:
		return fmt.Sprintf("%s links detail %q, but its listing sets no_meeting_page: the row and scraper.yaml contradict each other. "+
			"The row is kept, and its page is read as any linked row's is", describeItem(item), item.Detail)
	}
	return ""
}

// describeItem names a listing row for a problem: by its key, else its detail
// link, else its title.
func describeItem(item row) string {
	switch {
	case item.Key != "":
		return fmt.Sprintf("row with key %q", item.Key)
	case item.Detail != "":
		return fmt.Sprintf("row linking %q", item.Detail)
	}
	return fmt.Sprintf("row titled %q", item.Title)
}

func (c *Adapter) readListing(ctx context.Context, pages *pager, n int) (listwalk.Page[listingEntry], error) {
	var page listwalk.Page[listingEntry]
	path, err := pages.path(n)
	if err != nil {
		return page, err
	}
	u, err := c.base.Parse(path)
	if err != nil {
		return page, err
	}
	// The span-derived budget has no ceiling of its own.
	if pages.fetched >= MaxListingPages {
		return page, fmt.Errorf("listing page limit %d reached before %s: %w", MaxListingPages, u, listwalk.ErrPageCap)
	}
	pages.fetched++
	raw, final, err := c.fetch(ctx, u.String())
	if err != nil {
		return page, err
	}
	result, err := c.parse(ctx, "listing", final.String(), raw, pages.spec.Parser)
	if err != nil {
		return page, err
	}
	// The page is good as far as it goes: the rows the parser could read
	// are kept, and each one it could not is a gap in the pass. It is
	// retryable because a later pass can fill it, once the page or the
	// scraper changes.
	for _, p := range result.Listing.Problems {
		pages.problems = append(pages.problems, meeting.Problem{Scope: fmt.Sprintf("%s row %d", u, p.Row), Detail: p.Detail, Retryable: true})
	}
	more, segment, err := pages.advance(n, *result.Listing.HasNext, result.Listing.NextCursor)
	if err != nil {
		return page, fmt.Errorf("%s: %w", u, err)
	}
	page.HasNext = more
	// An empty segment does not end the walk: the next segment follows.
	page.NoMatches = len(result.Listing.Meetings) == 0 && (result.Listing.Skipped > 0 || segment)
	if c.OnListing != nil {
		c.OnListing(u.String(), *result.Listing.HasNext, result.Listing.NextCursor)
	}
	// keys identify each row for the repeated-page check: a kept row by its
	// identity, a dropped one by what the parser returned for it, which,
	// unlike its problem, does not name the page.
	keys := make([]string, 0, len(result.Listing.Meetings))
	dropped, reported := 0, 0
	for i, item := range result.Listing.Meetings {
		// The scope counts the row among the response's meetings, which is
		// not the page row a parser's own problem numbers.
		scope := fmt.Sprintf("%s meeting %d", u, i+1)
		entry, err := c.rowEntry(pages.spec, final, item)
		if err != nil {
			// Not retryable: the same page and parser give the same row on
			// every read. The row's start, if it has one, still counts for
			// the stop rule; without one it keeps the walk going, as an
			// unreadable date does.
			dropped++
			entry = listingEntry{unusable: &meeting.Problem{Scope: scope,
				Detail: fmt.Sprintf("%s could not be used and is dropped: %v", describeItem(item), err)}}
			if start, err := c.rowStart(item); err == nil {
				entry.StartUTC = start
				entry.dateOnly = !start.IsZero() && (item.LocalStart == "" || len(item.LocalStart) == len(time.DateOnly))
			}
			if pages.inWindow(entry) {
				reported++
			}
			raw, _ := json.Marshal(item)
			keys = append(keys, "\x00"+string(raw))
			page.Entries = append(page.Entries, entry)
			continue
		}
		// Not retryable: the same page and configuration break the rule
		// again on every read.
		if detail := checkMeetingPage(pages.spec, item); detail != "" {
			pages.problems = append(pages.problems, meeting.Problem{Scope: scope, Detail: detail})
		}
		keys = append(keys, entry.SourceKey)
		page.Entries = append(page.Entries, entry)
	}
	// As for a parser's own problems: a page of which nothing was kept or
	// deliberately excluded has changed, not one row. Rows the window
	// would have discarded are no evidence either way.
	if reported > 0 && dropped == len(result.Listing.Meetings) && result.Listing.Skipped == 0 {
		return page, fmt.Errorf("%w: %s: none of %d rows could be used; %s", meeting.ErrListStructureMissing, u, dropped, page.Entries[0].unusable.Detail)
	}
	// A segment's first page follows another request's last page.
	if n == pages.previousPage+1 && n != pages.start && len(keys) > 0 && slices.Equal(keys, pages.previous) {
		return page, fmt.Errorf("%s: repeated listing without pagination progress", u)
	}
	pages.previous, pages.previousPage = keys, n
	return page, nil
}

// rowEntry validates one listing row of a page at u and returns its entry,
// or why the row cannot be used.
func (c *Adapter) rowEntry(spec catalog.Listing, u *url.URL, item row) (listingEntry, error) {
	var h meeting.Header
	var rejects []rowReject
	if problem := item.invalidRowFacts(); problem != "" {
		return listingEntry{}, errors.New(problem)
	}
	if item.Inline != nil {
		if strings.TrimSpace(item.Key) == "" || item.Detail != "" || item.Inline.Documents == nil {
			return listingEntry{}, errors.New("inline meeting requires a key, documents and no detail URL")
		}
		h.SourceKey = item.Key
		// The row and its inline detail are one page, so their
		// documents are one list. One that cannot be recorded is
		// dropped here, before rows of one meeting are merged, where it
		// would read as a second answer for its key.
		whole := *item.Inline
		whole.Documents = []document{}
		for _, doc := range append(slices.Clone(item.Documents), item.Inline.Documents...) {
			if _, err := c.artifact(doc, u, time.Time{}); err != nil {
				rejects = append(rejects, rowReject{doc.Key, rejectDocument(h.SourceKey, doc, "its listing row on "+u.String(), err)})
				continue
			}
			whole.Documents = append(whole.Documents, doc)
		}
		item.Inline = &whole
		record := inlineRecord{page: u, data: item.Inline}
		if item.Page != "" {
			link, ok := c.ownPage(u, item.Page)
			if !ok {
				return listingEntry{}, fmt.Errorf("invalid page link %q", item.Page)
			}
			record.own = link.RequestURI()
		}
		h.Detail = record
	} else {
		if item.Page != "" {
			return listingEntry{}, fmt.Errorf("page %q on a row with a detail link: page belongs to a row with inline_detail", item.Page)
		}
		link, ok := c.ownPage(u, item.Detail)
		if !ok {
			return listingEntry{}, fmt.Errorf("invalid detail link %q", item.Detail)
		}
		linked := linkedRecord{path: link.RequestURI(), location: item.Location, cancelled: item.Cancelled}
		h.SourceKey = linked.path
		if item.Key != "" {
			if strings.TrimSpace(item.Key) == "" {
				return listingEntry{}, errors.New("blank meeting key")
			}
			h.SourceKey = item.Key
		}
		// The detail page has another URL, so resolve the row's
		// documents here, against the page they appeared on. One that
		// cannot be recorded is dropped and reported, as on any page.
		for _, doc := range item.Documents {
			ref, err := c.artifact(doc, u, time.Time{})
			if err != nil {
				rejects = append(rejects, rowReject{doc.Key, rejectDocument(h.SourceKey, doc, "its listing row on "+u.String(), err)})
				continue
			}
			doc.Href = ref.URL
			linked.docs = append(linked.docs, doc)
		}
		if item.Key != "" || linked.docs != nil || linked.location != "" || linked.cancelled {
			h.Detail = linked
		}
	}
	h.Title, h.Body = item.Title, c.rowBody(spec, item)
	if strings.TrimSpace(h.Body) == "" || strings.TrimSpace(h.Title) == "" {
		return listingEntry{}, fmt.Errorf("missing title or body for %s", h.SourceKey)
	}
	h.BodyKey = meeting.NormalizeBodyName(h.Body)
	h.StartLocal = item.DateLabel
	var err error
	if h.StartUTC, err = c.rowStart(item); err != nil {
		return listingEntry{}, err
	}
	// Validate even rows outside the requested window, without chasing links.
	if item.Inline != nil {
		if _, err := c.resolveDetail(h, u, item.Inline); err != nil {
			return listingEntry{}, err
		}
	}
	dateOnly := !h.StartUTC.IsZero() && (item.LocalStart == "" || len(item.LocalStart) == len(time.DateOnly))
	entry := listingEntry{Header: h, dateOnly: dateOnly, rejects: rejects}
	if item.Stamp != "" {
		entry.stamps = []string{item.Stamp}
	}
	if (spec.NoMeetingPage || item.NoMeetingPage) && item.Inline != nil && item.Page == "" {
		entry.pageless = []string{u.String()}
	}
	return entry, nil
}

// rowBody is the body recorded for a row of the listing spec.
func (c *Adapter) rowBody(spec catalog.Listing, item row) string {
	if c.cfg.BodyFromTitle {
		return meetingparse.BodyFromTitle(item.Title)
	}
	return cmp.Or(item.Body, spec.Body)
}

// rowStart is the start recorded for a row: zero without local_start. Only
// a scraper that declares the convention has its titles read for a date:
// applied to every scraper, it hid date parsing that had stopped working.
func (c *Adapter) rowStart(item row) (time.Time, error) {
	if item.LocalStart == "" && c.cfg.DateFromTitle {
		return meetingparse.TitleDate(item.Title, c.loc), nil
	}
	if item.LocalStart == "" {
		return time.Time{}, nil
	}
	return c.localStart(item.LocalStart)
}

func (c *Adapter) localStart(value string) (time.Time, error) {
	layout := "2006-01-02T15:04:05"
	if len(value) == len(time.DateOnly) {
		layout = time.DateOnly
	}
	start, err := time.ParseInLocation(layout, value, c.loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid local_start: %w", err)
	}
	return start.UTC(), nil
}

func (c *Adapter) Hydrate(ctx context.Context, h meeting.Header) (meeting.Meeting, error) {
	if row, ok := h.Detail.(inlineRecord); ok {
		return c.meeting(ctx, h, row.page, row.data, nil)
	}
	u, err := c.base.Parse(DetailPath(h))
	if err != nil {
		return meeting.Meeting{}, err
	}
	raw, final, err := c.followUp(ctx, u.String())
	if err != nil {
		return c.listingOnly(ctx, h, u, err, true)
	}
	result, err := c.parse(ctx, "detail", final.String(), raw)
	if err != nil {
		// Preserve the typed structure error for a rejected page.
		if errors.As(err, new(answerError)) {
			return meeting.Meeting{}, err
		}
		return c.listingOnly(ctx, h, u, err, true)
	}
	if key := result.Detail.Key; key != "" && key != h.SourceKey {
		return c.listingOnly(ctx, h, u, fmt.Errorf("meeting key mismatch: listing %q, detail %q", h.SourceKey, key), false)
	}
	return c.meeting(ctx, h, final, result.Detail, raw)
}

// A verified listing is independent of a failed detail. Never promote a
// caller-supplied key without a row, or any part of a mismatched page.
func (c *Adapter) listingOnly(ctx context.Context, h meeting.Header, u *url.URL, cause error, retry bool) (meeting.Meeting, error) {
	if h.Evidence == "" || ctx.Err() != nil || c.stop(ctx, cause) {
		return meeting.Meeting{}, cause
	}
	m, err := c.resolveDetail(h, u, &detail{})
	if err != nil {
		return meeting.Meeting{}, err
	}
	m.ListingOnly = true
	files, problems := c.finish(m.docs)
	m.Artifacts = files
	return m.Meeting, meeting.Partial(append(problems, meeting.Problem{
		Scope: h.SourceKey + " detail", Detail: fmt.Sprintf("%s: %v", u, cause), Retryable: retry,
	}))
}

type resolvedDetail struct {
	meeting.Meeting
	extra         *url.URL
	confirmedDate bool
	dateOnly      bool      // the start gives only the day
	published     time.Time // the meeting's civil date, for classifying documents
	docs          *documents
	// attachmentsUnread says the attachments page extra names could not
	// be fetched or parsed, so docs lack whatever it lists.
	attachmentsUnread bool
}

// Resolve and validate the data supplied by a single page without doing I/O.
func (c *Adapter) resolveDetail(h meeting.Header, u *url.URL, d *detail) (resolvedDetail, error) {
	if d.Key != "" && d.Key != h.SourceKey {
		return resolvedDetail{}, fmt.Errorf("%s: meeting key mismatch: listing %q, detail %q", u, h.SourceKey, d.Key)
	}
	if d.Title != "" {
		h.Title = d.Title
		if c.cfg.BodyFromTitle {
			h.Body = meetingparse.BodyFromTitle(h.Title)
			h.BodyKey = meeting.NormalizeBodyName(h.Body)
		}
	}
	// A linked meeting already has an independently validated listing.
	// Keep the other detail fields if one optional value is unusable.
	row, inline := h.Detail.(inlineRecord)
	var problems []meeting.Problem
	invalid := func(err error) error {
		if inline {
			return err
		}
		problems = append(problems, meeting.Problem{Scope: h.SourceKey + " detail", Detail: err.Error()})
		return nil
	}
	// The detail's start is its local_start. Its time_text is a label only.
	var start time.Time
	hasTime, found := false, false
	if d.LocalStart != "" {
		var err error
		if start, err = c.localStart(d.LocalStart); err != nil {
			if err := invalid(fmt.Errorf("%s: %w", u, err)); err != nil {
				return resolvedDetail{}, err
			}
		} else {
			hasTime, found = len(d.LocalStart) != len(time.DateOnly), true
		}
	}
	// A date alone confirms the day without replacing a known start time
	// on that day with midnight.
	sameDay := found && !h.StartUTC.IsZero() && start.In(c.loc).Format(time.DateOnly) == h.StartUTC.In(c.loc).Format(time.DateOnly)
	dateOnly := row.dateOnly
	if (found || d.LocalStart == "") && (hasTime || !sameDay) {
		if d.TimeText != "" {
			h.StartLocal = d.TimeText
		}
		if found {
			h.StartUTC, dateOnly = start, !hasTime
		}
	}
	m := meeting.Meeting{Header: h, TimeZone: c.cfg.Timezone, Location: d.Location,
		SourceURL: u.String(), Status: "scheduled"}
	if d.SourceURL != "" {
		src, err := u.Parse(d.SourceURL)
		if err != nil || (src.Scheme != "https" && src.Scheme != "http") || src.Hostname() == "" || src.User != nil {
			if err := invalid(fmt.Errorf("%s: invalid source_url %q", u, d.SourceURL)); err != nil {
				return resolvedDetail{}, err
			}
		} else {
			m.SourceURL = src.String()
		}
	}
	linked, _ := h.Detail.(linkedRecord)
	if m.Location == "" {
		m.Location = linked.location
	}
	if d.Cancelled || linked.cancelled {
		m.Status = "cancelled"
	}

	var extra *url.URL
	if d.AttachmentsURL != "" {
		var err error
		extra, err = u.Parse(d.AttachmentsURL)
		if err != nil || extra.User != nil || extra.Scheme != c.base.Scheme || extra.Host != c.base.Host {
			if err := invalid(fmt.Errorf("%s: invalid attachments_url %q", u, d.AttachmentsURL)); err != nil {
				return resolvedDetail{}, err
			}
			extra = nil
		}
	}
	result := resolvedDetail{Meeting: m, extra: extra, confirmedDate: found, dateOnly: dateOnly,
		published: docdate.Civil(m.StartUTC, c.loc), docs: newDocuments(h.SourceKey)}
	result.docs.problems = problems
	// A key two listing rows disagree on stays dropped, whatever the
	// meeting's own page says. Discover reported it.
	for _, key := range droppedKeys(h) {
		result.docs.conflict[key] = true
	}
	// So is one the row gave unusably; another page may still give it.
	for _, key := range row.rejected {
		result.docs.rejected[key] = true
	}
	// The listing row's documents come first: they were published first.
	c.addPage(&result, "the listing row", u, rowDocuments(h))
	c.addPage(&result, u.String(), u, d.Documents)
	return result, nil
}

// documents is one meeting's documents, merged by key across the pages that
// name them: the listing row, the detail page and the attachments page.
type documents struct {
	scope    string // the meeting's key, to name a document in a problem
	order    []string
	refs     map[string]meeting.ArtifactRef
	seenOn   map[string]string
	conflict map[string]bool
	// rejected are the keys of documents dropped because they could not be
	// recorded; another page may still give the key.
	rejected map[string]bool
	problems []meeting.Problem
}

func newDocuments(scope string) *documents {
	return &documents{scope: scope, refs: map[string]meeting.ArtifactRef{}, seenOn: map[string]string{}, conflict: map[string]bool{},
		rejected: map[string]bool{}}
}

func (d *documents) problem(key, format string, args ...any) {
	// Not retryable: reading the same pages again gives the same answer. A
	// later pass records the document once the page, the scraper or its
	// configuration changes.
	d.problems = append(d.problems, meeting.Problem{Scope: d.scope + " document " + key, Detail: fmt.Sprintf(format, args...)})
}

// add files one document under its key. The same key with the same URL and
// kind is one document, wherever it appears. The same key with another URL
// or kind is two answers to one question: neither is recorded, and every
// later use of the key is dropped with them.
func (d *documents) add(ref meeting.ArtifactRef, where string) {
	if d.conflict[ref.Key] {
		return
	}
	previous, seen := d.refs[ref.Key]
	if !seen {
		d.order = append(d.order, ref.Key)
		d.refs[ref.Key], d.seenOn[ref.Key] = ref, where
		return
	}
	if previous.URL == ref.URL && previous.Kind == ref.Kind {
		switch {
		case previous.ChangeToken == "":
			previous.ChangeToken = ref.ChangeToken
			d.refs[ref.Key] = previous
		case ref.ChangeToken != "" && previous.ChangeToken != ref.ChangeToken:
			// The publisher may have changed the file between reads. Never
			// certify bytes against an arbitrarily selected revision.
			d.conflict[ref.Key] = true
			d.problems = append(d.problems, meeting.Problem{Scope: d.scope + " document " + ref.Key,
				Detail: fmt.Sprintf("conflicting change tokens on %s and %s for %s; dropped", d.seenOn[ref.Key], where, ref.URL), Retryable: true})
		}
		return
	}
	d.conflict[ref.Key] = true
	d.problem(ref.Key, "key %q is %s (%s) on %s and %s (%s) on %s; both dropped",
		ref.Key, previous.URL, previous.Kind, d.seenOn[ref.Key], ref.URL, ref.Kind, where)
}

// addPage adds every document of one page, resolving each href against that
// page. A document that cannot be recorded at all (no key, no usable URL, an
// unknown kind) is dropped with a problem; the page's other documents are
// added.
func (c *Adapter) addPage(m *resolvedDetail, where string, page *url.URL, docs []document) {
	for _, doc := range docs {
		ref, err := c.artifact(doc, page, m.published)
		if err != nil {
			m.docs.reject(doc, where, err)
			continue
		}
		m.docs.add(ref, where)
	}
}

// rejectDocument is the problem for a document on where that cannot be
// recorded, in the meeting scope. Not retryable: the same page gives the
// same document again.
func rejectDocument(scope string, doc document, where string, err error) meeting.Problem {
	name := doc.Key
	if strings.TrimSpace(name) == "" {
		name = fmt.Sprintf("with href %q", doc.Href)
	}
	return meeting.Problem{Scope: scope + " document " + name, Detail: fmt.Sprintf("%v on %s; dropped", err, where)}
}

// reject drops a document that cannot be recorded, with a problem.
func (d *documents) reject(doc document, where string, err error) {
	d.problems = append(d.problems, rejectDocument(d.scope, doc, where, err))
	d.rejected[doc.Key] = true
}

// downloadable reports whether the host may fetch a document from this URL:
// only from base_url's host or one of document_hosts, on the scheme's own
// port.
func (c *Adapter) downloadable(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if port := u.Port(); port != "" && port != map[string]string{"http": "80", "https": "443"}[u.Scheme] {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == c.base.Hostname() || slices.Contains(c.cfg.DocumentHosts, host)
}

// finish returns the documents to record, in the order first seen, and the
// problems for the ones dropped.
func (c *Adapter) finish(d *documents) ([]meeting.ArtifactRef, []meeting.Problem) {
	var artifacts []meeting.ArtifactRef
	for _, key := range d.order {
		ref := d.refs[key]
		switch {
		case d.conflict[key]:
		case !ref.External && !c.downloadable(ref.URL):
			d.problem(key, "%s is not on base_url's host or one of document_hosts; list the host, or mark the document external", ref.URL)
		default:
			artifacts = append(artifacts, ref)
		}
	}
	if over := len(artifacts) - MaxDocuments; over > 0 {
		artifacts = artifacts[:MaxDocuments]
		// Not retryable: the same page names as many documents next time.
		d.problems = append(d.problems, meeting.Problem{Scope: d.scope,
			Detail: fmt.Sprintf("document limit %d reached, dropped %d documents", MaxDocuments, over)})
	}
	return artifacts, d.problems
}

func (c *Adapter) meeting(ctx context.Context, h meeting.Header, u *url.URL, d *detail, raw []byte) (meeting.Meeting, error) {
	m, err := c.resolveDetail(h, u, d)
	if err != nil {
		return meeting.Meeting{}, err
	}
	m.RawBlob = bytes.Clone(raw)
	var problems []meeting.Problem
	if linked, ok := h.Detail.(linkedRecord); ok && linked.location != "" && d.Location != "" && linked.location != d.Location {
		problems = append(problems, meeting.Problem{Scope: h.SourceKey,
			Detail: fmt.Sprintf("listing location %q differs from detail location %q at %s, kept detail location", linked.location, d.Location, u)})
	}
	extra := m.extra
	if err := c.readAttachments(ctx, &m); err != nil {
		if c.stop(ctx, err) {
			return meeting.Meeting{}, err
		}
		problems = append(problems, meeting.Problem{Scope: extra.String(), Detail: err.Error(), Retryable: true})
	}
	if row, ok := h.Detail.(inlineRecord); ok && row.audit {
		check, err := c.audit(ctx, h, m)
		if err != nil {
			return meeting.Meeting{}, err
		}
		problems = append(problems, check...)
	}
	var dropped []meeting.Problem
	m.Artifacts, dropped = c.finish(m.docs)
	problems = append(problems, dropped...)
	if raw == nil {
		// Preserve the individual row instead of copying the archive per meeting.
		row := *d
		if extra != nil {
			row.AttachmentsURL = extra.String()
		}
		m.Raw, err = json.Marshal(row)
	} else {
		docCount := 0
		for _, a := range m.Artifacts {
			if !a.External {
				docCount++
			}
		}
		summary := map[string]any{"title": d.Title, "time_text": d.TimeText, "location": d.Location, "doc_count": docCount}
		if extra != nil {
			summary["attachments_url"] = extra.String()
		}
		m.Raw, err = json.Marshal(summary)
	}
	if err != nil {
		return meeting.Meeting{}, err
	}

	// A listing date is enough for minutes. Only join video on a confirmed
	// detail date, and only once the meeting's day has come.
	if c.wantsFeed(m.confirmedDate, m.StartUTC) {
		c.rssOnce.Do(func() { c.loadVideos(ctx) })
		if c.videosErr != nil {
			if c.stop(ctx, c.videosErr) {
				return meeting.Meeting{}, c.videosErr
			}
			// The meeting is complete but for a video it may have. Every
			// meeting read without the feed says so, since each is the one
			// that may lack its link.
			problems = append(problems, meeting.Problem{Scope: c.cfg.GranicusByDate, Retryable: true,
				Detail: fmt.Sprintf("video feed unavailable, so no video link was looked up: %v", c.videosErr)})
		} else if v := c.videos[m.StartUTC.In(c.loc).Format(time.DateOnly)]; v.Link != "" {
			m.Artifacts = append(m.Artifacts, v.Artifact())
		}
	}
	return m.Meeting, meeting.Partial(problems)
}

// wantsFeed reports whether reading a meeting looks up its video in the
// granicus_by_date feed: the detail confirmed its date and the meeting's local
// day is today or earlier. A meeting yet to happen has no recording.
func (c *Adapter) wantsFeed(confirmed bool, start time.Time) bool {
	if c.cfg.GranicusByDate == "" || !confirmed {
		return false
	}
	return start.In(c.loc).Format(time.DateOnly) <= c.now().In(c.loc).Format(time.DateOnly)
}

// readAttachments adds the documents of the attachments page m names, if it
// names one. A page that cannot be fetched or parsed adds nothing, and sets
// m.attachmentsUnread.
func (c *Adapter) readAttachments(ctx context.Context, m *resolvedDetail) error {
	if m.extra == nil {
		return nil
	}
	docs, final, err := c.attachments(ctx, m.extra.String())
	if err != nil {
		m.attachmentsUnread = true
		return err
	}
	c.addPage(m, m.extra.String(), final, docs)
	return nil
}

func (c *Adapter) attachments(ctx context.Context, u string) ([]document, *url.URL, error) {
	raw, final, err := c.followUp(ctx, u)
	if err != nil {
		return nil, nil, err
	}
	page, err := c.parse(ctx, "attachments", final.String(), raw)
	if err != nil {
		return nil, nil, err
	}
	return page.Attachments, final, nil
}

func (c *Adapter) artifact(d document, page *url.URL, published time.Time) (meeting.ArtifactRef, error) {
	u, err := page.Parse(d.Href)
	if err != nil || strings.TrimSpace(d.Key) == "" || strings.TrimSpace(d.Href) == "" || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return meeting.ArtifactRef{}, fmt.Errorf("invalid document %q with href %q", d.Key, d.Href)
	}
	a := meeting.ArtifactRef{Key: d.Key, URL: u.String(), Title: d.Title, ContentType: d.ContentType, Kind: meeting.KindOther, ChangeToken: d.ChangeToken}
	if a.Title == "" {
		a.Title = d.Label
	}
	a.External = d.External
	if d.Kind != "" {
		switch d.Kind {
		case meeting.KindVideo:
			a.External = true
		case meeting.KindAgenda, meeting.KindMinutes, meeting.KindStaffReport, meeting.KindPresentation, meeting.KindResolution, meeting.KindMatterAttachment, meeting.KindOther:
		case meeting.KindPriorMinutes:
			a.CoversDate, _ = docdate.CoveredDate(a.Title, a.URL, published)
		default:
			return a, fmt.Errorf("document %q: unknown kind %q", d.Key, d.Kind)
		}
		a.Kind = d.Kind
		a.ItemLabel = meetingparse.ItemLabel(a.Title, d.Label)
	} else if c.cfg.ClassifyByLabel {
		minutes := meeting.KindMinutes
		if c.cfg.Minutes == "prior_unless_matching_date" {
			minutes = meeting.KindPriorMinutes
		}
		meetingparse.ClassifyDoc(&a, d.Label, published, minutes)
	}
	if d.Item != "" {
		a.ItemLabel = "Item " + d.Item
	}
	return a, nil
}

// One pass has one snapshot of the feed. A feed failure does not erase a
// valid meeting or cause another request for each meeting: it is kept and
// reported as a problem with each meeting hydrated without the feed.
func (c *Adapter) loadVideos(ctx context.Context) {
	u := c.cfg.GranicusByDate
	if err := c.chargeFollowUp(ctx, u); err != nil {
		c.videosErr = err
		return
	}
	// The feed has a separately approved origin from the source config.
	approved, err := url.Parse(u)
	if err != nil {
		c.videosErr = err
		return
	}
	raw, _, err := c.fetchFrom(ctx, u, approved)
	if err != nil {
		c.videosErr = err
		return
	}
	videos, err := meetingparse.ParseGranicusRSS(bytes.NewReader(raw), c.loc)
	if err != nil {
		c.videosErr = err
		return
	}
	c.videos = meetingparse.IndexVideosByDate(videos)
}
