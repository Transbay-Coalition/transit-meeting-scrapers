package listwalk

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

const day = 24 * time.Hour

// base is the fixed "present" every fixture hangs off, so no test depends on
// the wall clock (CapSpan's unbounded branch is the one exception, and it
// asserts a tolerance rather than an instant).
var base = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// stub is the caller-supplied entry type these tests instantiate the
// generics with: a date and nothing else, because DateOf is the only thing
// listwalk is allowed to know about an entry.
type stub struct {
	date time.Time
}

func dateOf(s stub) time.Time { return s.date }

// pageOf builds a page from explicit dates; a zero time models an entry whose
// date the caller's parser could not read.
func pageOf(hasNext bool, dates ...time.Time) Page[stub] {
	p := Page[stub]{HasNext: hasNext}
	for _, d := range dates {
		p.Entries = append(p.Entries, stub{date: d})
	}
	return p
}

// fakePages synthesizes a newest-first archive: entry i is dated
// newest-i*stride, served perPage at a time, HasNext true until the entries run
// out. Page n therefore spans perPage*stride of calendar time and every page is
// strictly older than the one before it — the shape a real newest-first
// archive has and the seek's descending assumption is entitled to.
func fakePages(total int, perPage int, newest time.Time, stride time.Duration) func(page int) Page[stub] {
	return func(page int) Page[stub] {
		start := page * perPage
		if start >= total {
			return Page[stub]{}
		}
		end := start + perPage
		if end > total {
			end = total
		}
		p := Page[stub]{HasNext: end < total}
		for i := start; i < end; i++ {
			p.Entries = append(p.Entries, stub{date: newest.Add(-time.Duration(i) * stride)})
		}
		return p
	}
}

// listFake turns a page synthesizer into a Config.Fetch that tallies calls per
// page, so a test can prove both the total request budget and that a cached
// seek probe cost zero extra fetches.
type listFake struct {
	pages     func(page int) Page[stub]
	overrides map[int]Page[stub]
	errs      map[int]error
	counts    map[int]int
	total     int
}

func newFake(pages func(page int) Page[stub]) *listFake {
	return &listFake{pages: pages, overrides: map[int]Page[stub]{}, errs: map[int]error{}, counts: map[int]int{}}
}

func (f *listFake) set(page int, p Page[stub]) *listFake { f.overrides[page] = p; return f }

func (f *listFake) fail(page int, err error) *listFake { f.errs[page] = err; return f }

func (f *listFake) fetch(ctx context.Context, page int) (Page[stub], error) {
	f.counts[page]++
	f.total++
	if err, ok := f.errs[page]; ok {
		return Page[stub]{}, err
	}
	if p, ok := f.overrides[page]; ok {
		return p, nil
	}
	if f.pages == nil {
		return Page[stub]{}, nil
	}
	return f.pages(page), nil
}

// visitLog records the pages Walk handed to Visit, in call order.
type visitLog struct {
	pages []int
	sizes []int
}

func (v *visitLog) visit(page int, p Page[stub]) {
	v.pages = append(v.pages, page)
	v.sizes = append(v.sizes, len(p.Entries))
}

func TestWalk_StopsOnAllOlderDescendingPage(t *testing.T) {
	// Every entry predates the window and the page proves its own direction, so
	// the very first page settles that nothing beyond it can be in-window.
	f := newFake(nil).set(0, pageOf(true, base.Add(-10*day), base.Add(-11*day), base.Add(-12*day)))
	var v visitLog

	err := Walk(context.Background(), Config[stub]{
		Label:       "nid 2625 past list",
		Window:      meeting.Window{From: base.Add(-5 * day)},
		Past:        true,
		Fetch:       f.fetch,
		DateOf:      dateOf,
		Visit:       v.visit,
		MinPages:    5,
		DaysPerPage: 7,
	})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	if f.total != 1 {
		t.Errorf("fetches = %d, want 1 (the stop rule must fire on the first page)", f.total)
	}
	if got := len(v.pages); got != 1 {
		t.Errorf("visits = %d, want 1", got)
	}
}

func TestWalk_AmbiguousDirectionDoesNotStop(t *testing.T) {
	// Page 0 is entirely older than the window but carries a single dated entry,
	// so its sort direction is unprovable: reading it as descending would stop
	// the walk on an ascending list. It must keep paging until a page proves
	// descending order.
	f := newFake(nil).
		set(0, pageOf(true, base.Add(-10*day))).
		set(1, pageOf(true, base.Add(-11*day), base.Add(-12*day)))
	var v visitLog

	err := Walk(context.Background(), Config[stub]{
		Label:       "nid 2625 past list",
		Window:      meeting.Window{From: base.Add(-5 * day)},
		Past:        true,
		Fetch:       f.fetch,
		DateOf:      dateOf,
		Visit:       v.visit,
		MinPages:    5,
		DaysPerPage: 7,
	})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	if f.total != 2 {
		t.Errorf("fetches = %d, want 2 (page 0 is ambiguous, page 1 proves descending)", f.total)
	}
	if got := fmt.Sprint(v.pages); got != "[0 1]" {
		t.Errorf("visited %s, want [0 1]", got)
	}
}

func TestWalk_UnreadableDateDoesNotStopTheWalk(t *testing.T) {
	// Page 0's readable dates all predate the window and the page is provably
	// descending, so it looks like a clean stop — except one entry's date did not
	// parse. That entry could be anything, including in-window, so it defeats
	// allOlder and the walk goes on. Treating an unreadable date as "old" would
	// stop here and drop every meeting from page 1 down, reporting the gap as a
	// clean success.
	f := newFake(nil).
		set(0, pageOf(true, base.Add(-10*day), time.Time{}, base.Add(-12*day))).
		set(1, pageOf(true, base.Add(-13*day), base.Add(-14*day)))
	var v visitLog

	err := Walk(context.Background(), Config[stub]{
		Label:       "nid 2625 past list",
		Window:      meeting.Window{From: base.Add(-5 * day)},
		Past:        true,
		Fetch:       f.fetch,
		DateOf:      dateOf,
		Visit:       v.visit,
		MinPages:    5,
		DaysPerPage: 7,
	})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	if f.total != 2 {
		t.Errorf("fetches = %d, want 2 (the unreadable date must keep page 0 from ending the walk)", f.total)
	}
}

func TestWalk_EmptyPageAndNoNextEndCleanly(t *testing.T) {
	// Both non-error stop shapes: the pager stops offering a next page, and the
	// list runs out of entries. Neither is a cap and neither is an error.
	tests := []struct {
		name        string
		fake        *listFake
		wantFetches int
		wantVisits  int
	}{
		{
			name:        "no next page",
			fake:        newFake(nil).set(0, pageOf(false, base, base.Add(-day))),
			wantFetches: 1,
			wantVisits:  1,
		},
		{
			name: "filtered page does not end the list",
			fake: newFake(nil).
				set(0, Page[stub]{NoMatches: true, HasNext: true}).
				set(1, pageOf(false, base)),
			wantFetches: 2,
			wantVisits:  1,
		},
		{
			name: "empty page ends the list",
			fake: newFake(nil).
				set(0, pageOf(true, base, base.Add(-day))).
				set(1, Page[stub]{}),
			wantFetches: 2,
			wantVisits:  1, // the empty page is never visited
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var v visitLog
			err := Walk(context.Background(), Config[stub]{
				Label:       "nid 2625 past list",
				Window:      meeting.Window{From: base.Add(-90 * day)},
				Past:        true,
				Fetch:       tc.fake.fetch,
				DateOf:      dateOf,
				Visit:       v.visit,
				MinPages:    5,
				DaysPerPage: 7,
			})
			if err != nil {
				t.Fatalf("Walk: %v", err)
			}
			if tc.fake.total != tc.wantFetches {
				t.Errorf("fetches = %d, want %d", tc.fake.total, tc.wantFetches)
			}
			if len(v.pages) != tc.wantVisits {
				t.Errorf("visits = %d, want %d", len(v.pages), tc.wantVisits)
			}
		})
	}
}

func TestWalk_PageCapErrors(t *testing.T) {
	const (
		unproven = "without establishing that the entries beyond it fall outside the window"
		inWindow = "with in-window entries still on the last page"
	)
	// An endless pager whose entries never leave the window: the walk can only
	// end at the cap.
	endless := func(d time.Time) func(int) Page[stub] {
		return func(page int) Page[stub] { return pageOf(true, d, d) }
	}

	tests := []struct {
		name       string
		past       bool
		entryDate  time.Time
		wantReason string
	}{
		{
			name:       "past walk with in-window entries on the last page",
			past:       true,
			entryDate:  base.Add(-day),
			wantReason: inWindow,
		},
		{
			name:       "past walk whose last page had no readable date",
			past:       true,
			entryDate:  time.Time{},
			wantReason: unproven,
		},
		{
			name:       "upcoming walk never claims in-window certainty",
			past:       false,
			entryDate:  base.Add(-day),
			wantReason: unproven,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(endless(tc.entryDate))
			var v visitLog
			w := meeting.Window{From: base.Add(-30 * day)}
			err := Walk(context.Background(), Config[stub]{
				Label:       "nid 2625 past list",
				Window:      w,
				Past:        tc.past,
				Fetch:       f.fetch,
				DateOf:      dateOf,
				Visit:       v.visit,
				MinPages:    5,
				DaysPerPage: 7,
			})
			if !errors.Is(err, ErrPageCap) {
				t.Fatalf("err = %v, want one wrapping ErrPageCap", err)
			}
			if !strings.Contains(err.Error(), tc.wantReason) {
				t.Errorf("err = %q\nwant reason %q", err, tc.wantReason)
			}
			if !strings.Contains(err.Error(), "nid 2625 past list") {
				t.Errorf("err = %q, want the label in it", err)
			}
			// CapSpan is unset, so the budget is MinPages alone.
			if !strings.Contains(err.Error(), "hit page cap 5 ") {
				t.Errorf("err = %q, want the cap count in it", err)
			}
			// An unbounded end is named, not printed as year 1.
			if !strings.Contains(err.Error(), fmt.Sprintf("(window %s to open)", base.Add(-30*day).Format(time.DateOnly))) {
				t.Errorf("err = %q, want the rendered window bounds", err)
			}
			if f.total != 5 {
				t.Errorf("fetches = %d, want 5 (the cap is also the request budget)", f.total)
			}
		})
	}
}

func TestWalk_CapSpanArithmetic(t *testing.T) {
	// The budget must stay bit-identical to MinPages +
	// int(span.Hours()/(24*DaysPerPage)): callers' page expectations depend on
	// that exact arithmetic.
	t.Run("budget", func(t *testing.T) {
		tests := []struct {
			name        string
			minPages    int
			daysPerPage int
			capSpan     time.Duration
			want        int
		}{
			{name: "sfmta 120-day window", minPages: 5, daysPerPage: 7, capSpan: 120 * day, want: 5 + 17},
			{name: "sfmta 30-day window", minPages: 5, daysPerPage: 7, capSpan: 30 * day, want: 5 + 4},
			{name: "no span is min pages alone", minPages: 5, daysPerPage: 7, want: 5},
			{name: "span shorter than a page adds nothing", minPages: 5, daysPerPage: 7, capSpan: 3 * day, want: 5},
			{name: "sfcta 30-day pages", minPages: 4, daysPerPage: 30, capSpan: 365 * day, want: 4 + 12},
			{name: "zero DaysPerPage cannot divide", minPages: 3, daysPerPage: 0, capSpan: 365 * day, want: 3},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				f := newFake(func(page int) Page[stub] { return pageOf(true, base, base) })
				err := Walk(context.Background(), Config[stub]{
					Label:       "budget",
					Window:      meeting.Window{From: base.Add(-tc.capSpan)},
					Fetch:       f.fetch,
					DateOf:      dateOf,
					Visit:       func(int, Page[stub]) {},
					MinPages:    tc.minPages,
					DaysPerPage: tc.daysPerPage,
					CapSpan:     tc.capSpan,
				})
				if !errors.Is(err, ErrPageCap) {
					t.Fatalf("err = %v, want one wrapping ErrPageCap", err)
				}
				if !strings.Contains(err.Error(), fmt.Sprintf("hit page cap %d ", tc.want)) {
					t.Errorf("err = %q, want cap %d", err, tc.want)
				}
				if f.total != tc.want {
					t.Errorf("fetches = %d, want %d", f.total, tc.want)
				}
			})
		}
	})

	t.Run("CapSpan", func(t *testing.T) {
		from := time.Now().UTC().Add(-100 * day)
		tests := []struct {
			name string
			w    meeting.Window
			want time.Duration
			// tol > 0 means "within tol of want", for the branch that reads the clock.
			tol time.Duration
		}{
			{
				name: "bounded window is its own span, not its depth",
				w:    meeting.Window{From: base.Add(-400 * day), To: base.Add(-370 * day)},
				want: 30 * day,
			},
			{
				name: "unbounded To reaches the present",
				w:    meeting.Window{From: from},
				want: 100 * day,
				tol:  time.Minute,
			},
			{
				name: "wholly unbounded window has no span to size a budget from",
				w:    meeting.Window{},
				want: 0,
			},
			{
				// A zero From is the walk's stop edge missing, so there is no reach
				// to derive a span from — and To-From would saturate at Duration's
				// ~292-year ceiling, buying a ~15,000-page budget pointed at one
				// agency's host. MinPages alone must bound it.
				name: "zero From cannot be subtracted from even a bounded To",
				w:    meeting.Window{To: base},
				want: 0,
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got := CapSpan(tc.w)
				diff := got - tc.want
				if diff < 0 {
					diff = -diff
				}
				if diff > tc.tol {
					t.Errorf("CapSpan = %v, want %v (tolerance %v)", got, tc.want, tc.tol)
				}
			})
		}
	})
}

func TestWalk_BudgetIndependentOfDepth(t *testing.T) {
	// The O(n^2) regression test at unit level. Two 30-day windows over the same
	// deep archive, one a year back and one three years back: the walk itself
	// must cost the same, and the seek must add only a logarithmic difference.
	// Paging from the present for every chunk would make the deeper window
	// cost three times the shallower one.
	run := func(t *testing.T, depthDays int) (visits, fetches int) {
		t.Helper()
		to := base.Add(-time.Duration(depthDays) * day)
		w := meeting.Window{From: to.Add(-30 * day), To: to}
		f := newFake(fakePages(7*400, 7, base, day))
		var v visitLog
		err := Walk(context.Background(), Config[stub]{
			Label:       fmt.Sprintf("depth %dd", depthDays),
			Window:      w,
			Past:        true,
			Fetch:       f.fetch,
			DateOf:      dateOf,
			Visit:       v.visit,
			MinPages:    5,
			DaysPerPage: 7,
			CapSpan:     CapSpan(w),
		})
		if err != nil {
			t.Fatalf("Walk at depth %dd: %v", depthDays, err)
		}
		return len(v.pages), f.total
	}

	shallowVisits, shallowFetches := run(t, 365)
	deepVisits, deepFetches := run(t, 1095)
	t.Logf("shallow: %d visits / %d fetches; deep: %d visits / %d fetches",
		shallowVisits, shallowFetches, deepVisits, deepFetches)

	if shallowVisits != deepVisits {
		t.Errorf("walked pages = %d shallow vs %d deep; a window's walk must cost its span, not its depth",
			shallowVisits, deepVisits)
	}
	if shallowVisits == 0 {
		t.Fatal("walked no pages; the fixture is wrong")
	}
	// The deeper window starts 155 pages in. Anything near that is a linear walk.
	if deepFetches > 30 {
		t.Errorf("deep fetches = %d, want a logarithmic seek plus a span-sized walk", deepFetches)
	}
	if deepFetches-shallowFetches > 8 {
		t.Errorf("deep costs %d more fetches than shallow; the seek is not logarithmic in depth",
			deepFetches-shallowFetches)
	}
}

func TestWalk_FetchErrorPropagates(t *testing.T) {
	// A failed page is not an empty page: the walk fails rather than reporting a
	// short list as a clean success.
	sentinel := errors.New("boom")
	f := newFake(fakePages(70, 7, base, day)).fail(1, sentinel)
	var v visitLog

	err := Walk(context.Background(), Config[stub]{
		Label:       "nid 2625 past list",
		Window:      meeting.Window{From: base.Add(-90 * day)},
		Past:        true,
		Fetch:       f.fetch,
		DateOf:      dateOf,
		Visit:       v.visit,
		MinPages:    5,
		DaysPerPage: 7,
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want the fetch error verbatim", err)
	}
}

func TestWalk_CanceledContextPropagates(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fetch := func(ctx context.Context, page int) (Page[stub], error) {
		if err := ctx.Err(); err != nil {
			return Page[stub]{}, err
		}
		return pageOf(true, base), nil
	}
	err := Walk(ctx, Config[stub]{
		Label:       "nid 2625 past list",
		Window:      meeting.Window{From: base.Add(-90 * day)},
		Past:        true,
		Fetch:       fetch,
		DateOf:      dateOf,
		Visit:       func(int, Page[stub]) {},
		MinPages:    5,
		DaysPerPage: 7,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
