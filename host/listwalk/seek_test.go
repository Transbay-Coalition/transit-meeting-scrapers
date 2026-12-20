package listwalk

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

// seekCfg is the minimal Config the seek reads: Past, Window.To, Fetch, DateOf.
func seekCfg(f *listFake, past bool, to time.Time) Config[stub] {
	return Config[stub]{
		Label:       "nid 2625 past list",
		Window:      meeting.Window{From: to.Add(-30 * day), To: to},
		Past:        past,
		Fetch:       f.fetch,
		DateOf:      dateOf,
		Visit:       func(int, Page[stub]) {},
		MinPages:    5,
		DaysPerPage: 7,
	}
}

func TestSeek_NotApplicable(t *testing.T) {
	// The seek assumes a newest-first archive being read backwards. An upcoming
	// walk is neither, and an open-ended window has no far edge to seek to, so
	// both must start at page 0 without spending a single probe.
	tests := []struct {
		name string
		past bool
		to   time.Time
	}{
		{name: "upcoming walk", past: false, to: base.Add(-30 * day)},
		{name: "open-ended window", past: true, to: time.Time{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(fakePages(7*100, 7, base, day))
			cfg := seekCfg(f, tc.past, tc.to)
			cfg.Window = meeting.Window{From: base.Add(-60 * day), To: tc.to}
			res, err := seek(context.Background(), cfg)
			if err != nil {
				t.Fatalf("seek: %v", err)
			}
			if res.Start != 0 {
				t.Errorf("Start = %d, want 0", res.Start)
			}
			if f.total != 0 {
				t.Errorf("probes = %d, want 0", f.total)
			}
		})
	}
}

func TestSeek_LandsOnBoundaryAndBacksOffOne(t *testing.T) {
	// A 7-entry/day archive: page n covers days 7n..7n+6 before base. With
	// To = base-30d, pages 0..3 lie entirely after the window (page 3's oldest
	// entry is base-27d) and page 4 straddles it.
	//
	// The seek must land on lo (3), not hi (4): lo is *proven* entirely-after,
	// while hi is only "not proven", and starting one page early costs a wasted
	// page where starting one page late costs a meeting.
	f := newFake(fakePages(7*100, 7, base, day))
	to := base.Add(-30 * day)
	cfg := seekCfg(f, true, to)
	cfg.CapSpan = CapSpan(cfg.Window)

	res, err := seek(context.Background(), cfg)
	if err != nil {
		t.Fatalf("seek: %v", err)
	}
	if res.Start != 3 {
		t.Fatalf("Start = %d, want 3 (the last page proven entirely after the window)", res.Start)
	}
	// Cached holds exactly Start and Start+1: the bisect ends with hi == lo+1,
	// so those are the only probes the forward walk can reach.
	if len(res.Cached) != 2 {
		t.Errorf("Cached holds %d pages, want 2 (%d and %d)", len(res.Cached), res.Start, res.Start+1)
	}
	for _, p := range []int{res.Start, res.Start + 1} {
		if _, ok := res.Cached[p]; !ok {
			t.Errorf("Cached is missing page %d", p)
		}
	}

	// Now the whole walk: pages 3 and 4 must come out of the cache, so neither is
	// fetched twice across seek + walk.
	f2 := newFake(fakePages(7*100, 7, base, day))
	cfg2 := seekCfg(f2, true, to)
	cfg2.CapSpan = CapSpan(cfg2.Window)
	var v visitLog
	cfg2.Visit = v.visit
	if err := Walk(context.Background(), cfg2); err != nil {
		t.Fatalf("Walk: %v", err)
	}
	if len(v.pages) == 0 || v.pages[0] != 3 {
		t.Errorf("visited %v, want the walk to begin at page 3", v.pages)
	}
	for _, p := range []int{3, 4} {
		if f2.counts[p] != 1 {
			t.Errorf("page %d fetched %d times, want exactly 1 (the seek probe must be reused)", p, f2.counts[p])
		}
	}
	if f2.counts[0] != 1 {
		t.Errorf("page 0 fetched %d times, want 1 (probed once, never walked)", f2.counts[0])
	}
}

func TestSeek_StrayEntryOnOlderPageIsNotSkipped(t *testing.T) {
	t.Run("predicate", func(t *testing.T) {
		to := base.Add(-15 * day)
		tests := []struct {
			name string
			page Page[stub]
			want bool
		}{
			{name: "all entries after the window's far edge", page: pageOf(true, base.Add(-day), base.Add(-2*day)), want: true},
			{name: "an entry exactly on the edge still counts as after", page: pageOf(true, base.Add(-day), to), want: true},
			{name: "one older entry keeps the page", page: pageOf(true, base.Add(-day), base.Add(-16*day)), want: false},
			{name: "one unreadable date keeps the page", page: pageOf(true, base.Add(-day), time.Time{}), want: false},
			{name: "an empty page proves nothing", page: Page[stub]{}, want: false},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				cfg := seekCfg(newFake(nil), true, to)
				if got := skippable(cfg, tc.page); got != tc.want {
					t.Errorf("skippable = %v, want %v", got, tc.want)
				}
			})
		}
	})

	t.Run("through the gallop", func(t *testing.T) {
		// Pages 0 and 1 are entirely after the window. Page 2 is otherwise older
		// than it but carries one stray newer entry — the shape that a sloppy
		// "any entry is after the edge" predicate would skip, stranding the six
		// in-window meetings beneath the stray.
		to := base.Add(-15 * day)
		f := newFake(nil).
			set(0, pageOf(true, base, base.Add(-6*day))).
			set(1, pageOf(true, base.Add(-7*day), base.Add(-13*day))).
			set(2, pageOf(true, base.Add(-14*day), base.Add(-30*day), base.Add(-31*day))).
			set(3, pageOf(true, base.Add(-32*day), base.Add(-40*day))).
			set(4, pageOf(false, base.Add(-41*day), base.Add(-50*day)))

		res, err := seek(context.Background(), seekCfg(f, true, to))
		if err != nil {
			t.Fatalf("seek: %v", err)
		}
		if res.Start != 1 {
			t.Errorf("Start = %d, want 1 (page 2 is not skippable)", res.Start)
		}
	})
}

func TestSeek_PageGranularInversionDiscardsSeek(t *testing.T) {
	// Page 8 holds entries newer than everything on page 4 — so at the indices
	// the gallop actually looked at, the list is not newest-first. That is
	// exactly the inversion that lets a gallop leap over in-window pages, so the
	// seek must be discarded wholesale rather than trusted with a fudge factor.
	to := base.Add(-100 * day)
	f := newFake(fakePages(7*100, 7, base, day)).
		set(8, pageOf(true, base.Add(7*day), base.Add(6*day), base.Add(day)))

	res, err := seek(context.Background(), seekCfg(f, true, to))
	if err != nil {
		t.Fatalf("seek: %v", err)
	}
	if res.Start != 0 {
		t.Errorf("Start = %d, want 0 (an inverted probe sequence disproves newest-first ordering)", res.Start)
	}
	if len(res.Cached) != 0 {
		t.Errorf("Cached holds %d pages, want none: a discarded seek keeps no evidence", len(res.Cached))
	}

	// The same archive without the planted page still seeks normally, so the
	// guard is detecting the inversion and not merely refusing to seek.
	clean := newFake(fakePages(7*100, 7, base, day))
	cleanRes, err := seek(context.Background(), seekCfg(clean, true, to))
	if err != nil {
		t.Fatalf("seek: %v", err)
	}
	if cleanRes.Start != 13 {
		t.Errorf("clean Start = %d, want 13", cleanRes.Start)
	}
}

func TestSeek_UnparseableDatesDisableSkipping(t *testing.T) {
	// One unreadable date on page 0 makes it non-skippable, which ends the
	// gallop immediately: lo stays -1, the walk starts at 0, and page 0's body
	// is kept so the walk does not pay for it twice.
	f := newFake(nil).set(0, pageOf(true, base, time.Time{}, base.Add(-2*day)))

	res, err := seek(context.Background(), seekCfg(f, true, base.Add(-30*day)))
	if err != nil {
		t.Fatalf("seek: %v", err)
	}
	if res.Start != 0 {
		t.Errorf("Start = %d, want 0", res.Start)
	}
	if f.total != 1 {
		t.Errorf("probes = %d, want 1", f.total)
	}
	if _, ok := res.Cached[0]; !ok {
		t.Errorf("Cached is missing page 0; the probe body must be reused")
	}
}

func TestSeek_GallopBoundedByMaxSeekPage(t *testing.T) {
	// An archive that is skippable forever (a looping pager, a site that ignores
	// ?page=) must not gallop off to infinity. The probe sequence is 0 then
	// 2^0..2^14, so the gallop costs 16 fetches and then gives up: page 0, a
	// capped forward walk, and a loud page-cap error beats an unbounded crawl.
	f := newFake(func(page int) Page[stub] { return pageOf(true, base, base) })

	res, err := seek(context.Background(), seekCfg(f, true, base.Add(-30*day)))
	if err != nil {
		t.Fatalf("seek: %v", err)
	}
	if res.Start != 0 {
		t.Errorf("Start = %d, want 0 (an absurd depth falls back to a capped walk)", res.Start)
	}
	if f.total != 16 {
		t.Errorf("probes = %d, want 16 (page 0 plus 2^0..2^14)", f.total)
	}
	if got := f.counts[maxSeekPage]; got != 1 {
		t.Errorf("page %d probed %d times, want 1", maxSeekPage, got)
	}
	if f.counts[maxSeekPage*2] != 0 {
		t.Errorf("probed past maxSeekPage")
	}
	if _, ok := res.Cached[0]; !ok {
		t.Errorf("Cached is missing page 0; the abandoned gallop still fetched it")
	}
}

func TestSeek_ProbeErrorPropagates(t *testing.T) {
	// A failed probe fails the walk. Guessing a start page from a broken probe
	// would silently skip whatever the page it could not read was hiding.
	sentinel := errors.New("probe boom")
	f := newFake(fakePages(7*100, 7, base, day)).fail(4, sentinel)

	if _, err := seek(context.Background(), seekCfg(f, true, base.Add(-100*day))); !errors.Is(err, sentinel) {
		t.Fatalf("seek err = %v, want the fetch error verbatim", err)
	}

	f2 := newFake(fakePages(7*100, 7, base, day)).fail(4, sentinel)
	cfg := seekCfg(f2, true, base.Add(-100*day))
	if err := Walk(context.Background(), cfg); !errors.Is(err, sentinel) {
		t.Fatalf("Walk err = %v, want the probe error to abort the walk", err)
	}
}

func TestSeek_DescendingEvidence(t *testing.T) {
	// The guard compares each probed page's newest date against the previous
	// page's *oldest*, by page index — page-granular, not entry-granular, so a
	// page that is internally unsorted is fine as long as the pages themselves
	// step backwards.
	tests := []struct {
		name string
		recs map[int]pageDates
		want bool
	}{
		{name: "no evidence either way", recs: nil, want: true},
		{
			name: "one page proves nothing about ordering",
			recs: map[int]pageDates{4: {idx: 4, newest: base, oldest: base.Add(-day)}},
			want: true,
		},
		{
			name: "consecutive probes step backwards",
			recs: map[int]pageDates{
				0: {idx: 0, newest: base, oldest: base.Add(-6 * day)},
				4: {idx: 4, newest: base.Add(-28 * day), oldest: base.Add(-34 * day)},
				2: {idx: 2, newest: base.Add(-14 * day), oldest: base.Add(-20 * day)},
			},
			want: true,
		},
		{
			name: "touching at the boundary is still descending",
			recs: map[int]pageDates{
				0: {idx: 0, newest: base, oldest: base.Add(-6 * day)},
				1: {idx: 1, newest: base.Add(-6 * day), oldest: base.Add(-12 * day)},
			},
			want: true,
		},
		{
			name: "a later page holding a newer date is an inversion",
			recs: map[int]pageDates{
				0: {idx: 0, newest: base, oldest: base.Add(-6 * day)},
				1: {idx: 1, newest: base.Add(-5 * day), oldest: base.Add(-12 * day)},
			},
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := provablyDescending(tc.recs); got != tc.want {
				t.Errorf("provablyDescending = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSeek_NewestOldestIgnorePosition(t *testing.T) {
	// The evidence records use max/min, not first/last: a page whose own rows are
	// shuffled must still contribute its true extremes, or the guard would fire
	// on within-page noise it is not meant to police.
	cfg := seekCfg(newFake(nil), true, base.Add(-30*day))
	p := pageOf(true, base.Add(-3*day), base.Add(-day), time.Time{}, base.Add(-5*day), base.Add(-2*day))
	got, ok := datesOf(cfg, p)
	if !ok {
		t.Fatal("datesOf reported no dates")
	}
	if !got.newest.Equal(base.Add(-day)) || !got.oldest.Equal(base.Add(-5*day)) {
		t.Errorf("newest/oldest = %s/%s, want %s/%s",
			got.newest.Format(time.DateOnly), got.oldest.Format(time.DateOnly),
			base.Add(-day).Format(time.DateOnly), base.Add(-5*day).Format(time.DateOnly))
	}

	if _, ok := datesOf(cfg, pageOf(true, time.Time{}, time.Time{})); ok {
		t.Error("a page with no readable date must contribute no evidence")
	}
}
