package listwalk

import (
	"context"
	"slices"
	"time"
)

// maxSeekPage bounds the seek gallop. A real archive is far shallower than this;
// exceeding it means the pager is looping or the site ignores the page
// parameter, and the answer to that is a capped walk from page 0 with its loud
// page-cap error, not an unbounded crawl.
const maxSeekPage = 1 << 14

// seekResult is where the forward walk should begin and what the seek already
// paid for on its way there.
type seekResult[E any] struct {
	// Start is the page the forward walk begins at.
	Start int

	// Cached holds at most two page bodies — Start and Start+1 — that the seek
	// fetched and the walk is about to want. Walk deletes each on use.
	Cached map[int]Page[E]
}

// pageDates is one probed page's date extremes: the evidence the seek collects,
// for free, that the list really is newest-first at the indices it looked at.
type pageDates struct {
	idx    int
	newest time.Time // max date on the page, regardless of row position
	oldest time.Time // min date on the page, regardless of row position
}

// seek locates the first past-list page that can contain entries inside the
// window, using a gallop (0, 1, 2, 4, ...) followed by a bisect, so a deep
// backfill chunk costs O(log depth) probes instead of re-fetching every newer
// page. It is the whole reason a backfill is linear rather than quadratic.
//
// The shortcut is only sound on a newest-first list, and the seek refuses to
// assume that. It requires positive evidence twice over: a page counts as
// skippable only when every one of its entries has a parseable date at or after
// the window's far edge, and the probed pages as a whole must step backwards in
// time (see provablyDescending). Failing either, the seek gives itself up and
// the walk starts at page 0 — slow, correct, and bounded by the page cap.
func seek[E any](ctx context.Context, cfg Config[E]) (seekResult[E], error) {
	// An upcoming list runs the other way, and an open-ended window has no far
	// edge to seek to. Neither is seekable; both start at page 0.
	if !cfg.Past || cfg.Window.To.IsZero() {
		return seekResult[E]{}, nil
	}

	probed := map[int]Page[E]{}
	evidence := map[int]pageDates{}
	fetch := func(page int) (Page[E], error) {
		p, err := cfg.Fetch(ctx, page)
		if err != nil {
			return Page[E]{}, err
		}
		probed[page] = p
		if d, ok := datesOf(cfg, p); ok {
			d.idx = page
			evidence[page] = d
		}
		return p, nil
	}

	lo := -1 // highest page proven to lie entirely after the window
	hi := -1 // lowest page that might overlap it (or lie beyond it)
	for probe := 0; ; probe = max(1, probe*2) {
		if probe > maxSeekPage {
			// Absurd depth: fall back to a capped walk from page 0, keeping page
			// 0's body so the fallback does not re-fetch what the gallop already
			// has.
			return seekResult[E]{Start: 0, Cached: keep(probed, 0)}, nil
		}
		p, err := fetch(probe)
		if err != nil {
			// A failed probe fails the walk. Guessing a start page from a page it
			// could not read would silently skip whatever that page was hiding.
			return seekResult[E]{}, err
		}
		if !skippable(cfg, p) {
			hi = probe
			break
		}
		lo = probe
	}

	for hi-lo > 1 {
		mid := lo + (hi-lo)/2
		p, err := fetch(mid)
		if err != nil {
			return seekResult[E]{}, err
		}
		if skippable(cfg, p) {
			lo = mid
		} else {
			hi = mid
		}
	}

	if !provablyDescending(evidence) {
		return seekResult[E]{}, nil
	}

	// Land on lo, never hi. lo is proven to lie entirely after the window, so
	// starting there is safe unconditionally; hi is merely "not proven", and the
	// asymmetry is the point — backing off one page costs one wasted fetch on a
	// boundary rounding, while trusting hi costs a meeting whenever the boundary
	// page straddles the edge.
	start := max(lo, 0)

	// The bisect ends with hi == lo+1, so lo and hi are exactly the pages the
	// forward walk can reach before it leaves probed territory. Nothing else is
	// worth keeping.
	return seekResult[E]{Start: start, Cached: keep(probed, lo, hi)}, nil
}

// skippable reports that a page lies entirely after the window's far edge, so
// the walk may start below it.
//
// It demands unanimity: one entry whose date failed to parse, or one entry
// already inside the window, and the page stays. The bias is deliberate — a
// false "skippable" silently drops every meeting on the page, while a false
// "not skippable" costs one extra page of walking. An empty page proves nothing
// either way and so is never skippable.
func skippable[E any](cfg Config[E], p Page[E]) bool {
	if len(p.Entries) == 0 {
		return false
	}
	for _, e := range p.Entries {
		d := cfg.DateOf(e)
		if d.IsZero() || d.Before(cfg.Window.To) {
			return false
		}
	}
	return true
}

// datesOf returns a page's newest and oldest parseable dates, and whether it had
// any. These are extremes, not positions: within-page row order is noise the
// ordering guard is not meant to police, so a page whose own rows are shuffled
// still contributes its true span.
func datesOf[E any](cfg Config[E], p Page[E]) (pageDates, bool) {
	var out pageDates
	found := false
	for _, e := range p.Entries {
		d := cfg.DateOf(e)
		if d.IsZero() {
			continue
		}
		if !found {
			out.newest, out.oldest = d, d
			found = true
			continue
		}
		if d.After(out.newest) {
			out.newest = d
		}
		if d.Before(out.oldest) {
			out.oldest = d
		}
	}
	return out, found
}

// provablyDescending checks the probed pages against each other: taken in page
// order, each page's newest date must be no newer than the previous page's
// oldest. That is the page-granular ordering the gallop relies on, and it is
// checked with the dates the probes already returned — zero extra fetches.
//
// A violation means the list is not newest-first at the very indices the seek
// jumped between, which is exactly the shape that lets a gallop leap over
// in-window pages, so the caller discards the seek outright. There is no
// tolerance knob on purpose: a genuinely sorted list cannot fail this, and any
// slack would have to be guessed against a failure mode whose cost is missing
// meetings.
func provablyDescending(evidence map[int]pageDates) bool {
	if len(evidence) < 2 {
		return true
	}
	recs := make([]pageDates, 0, len(evidence))
	for _, r := range evidence {
		recs = append(recs, r)
	}
	slices.SortFunc(recs, func(a, b pageDates) int { return a.idx - b.idx })
	for i := 1; i < len(recs); i++ {
		if recs[i].newest.After(recs[i-1].oldest) {
			return false
		}
	}
	return true
}

// keep copies out the probe bodies at the given page indices, skipping ones that
// were never fetched (lo is -1 when no page was skippable).
func keep[E any](probed map[int]Page[E], pages ...int) map[int]Page[E] {
	out := make(map[int]Page[E], len(pages))
	for _, n := range pages {
		if p, ok := probed[n]; ok {
			out[n] = p
		}
	}
	return out
}
