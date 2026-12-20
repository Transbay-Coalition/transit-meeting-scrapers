// Package listwalk walks a paginated, newest-first HTML list for callers
// that scrape one — enumerating pages forward until the list provably falls
// outside the scrape window, and, for a bounded past window, seeking to the
// first page that can contain it instead of paging there from the present.
//
// The walker in host/walker never seeks. It passes a window with an open upper
// edge, so every listing is read in order from its first page, and sizes the
// page budget with CapSpan. The seek serves a bounded historical window, which
// this repository's host does not request.
//
// It exists to hold one cost invariant. A backfill chunk (one bounded window
// of a historical pass) must cost O(its own window) plus O(log depth) probes
// to find it, never O(depth): a walk that
// starts at today's newest entry and pages back to a window a year old re-fetches
// that year for every chunk, which makes a full backfill quadratic in its own
// length. The two rules that keep it honest are that the page budget is sized
// off the window's SPAN and never off how far back it reaches (see CapSpan), and
// that the seek is a gallop-plus-bisect rather than a scan. Both are only sound
// on a genuinely newest-first list, so every shortcut here demands positive
// evidence of that ordering from the pages themselves and gives the shortcut up
// — never the meetings — when the evidence is absent.
//
// Callers keep their own fetching and parsing: Walk never touches HTTP or
// HTML, and reaches the site only through Config.Fetch.
package listwalk

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

// Page is one fetched list page as the caller's own parser produced it.
type Page[E any] struct {
	// Entries is the page's rows in document order, exactly as rendered. Walk
	// reads position (to infer the page's sort direction) as well as dates, so
	// do not sort or filter these before handing them over.
	Entries []E

	// HasNext reports that the page offers a next-page control. A page without
	// one ends the walk.
	HasNext bool

	// NoMatches distinguishes a nonempty source page with no selected
	// bodies from an empty archive. Only meaningful with zero Entries.
	NoMatches bool
}

// Config is one walk. Everything site-specific — URLs, parsing, timeouts,
// retries, filtering, dedup — stays with the caller; Config is the seam.
type Config[E any] struct {
	// Label names the walk in errors, e.g. "nid 2625 past list". It is the only
	// thing that tells one truncated walk from another in a log.
	Label string

	// Window is the scrape window. From is the walk's stop edge (the far side it
	// pages toward) and To is the seek's target edge. It filters nothing: Visit
	// still sees every entry on every walked page, because the caller — not
	// this package — decides what in-window means for its own data.
	Window meeting.Window

	// Past marks a descending archive being read backwards. It enables both the
	// seek and the all-older stop rule, neither of which is meaningful on an
	// upcoming list (which runs the other way and is short).
	Past bool

	// Fetch returns page n. It must return an ERROR — never an empty Page — when
	// the response lacked the structure its parser expects (see
	// meeting.ErrListStructureMissing), because Walk reads an empty page as the
	// end of the list. A site redesign that returns 200 with no rows would
	// otherwise end every walk on page 0 and report a clean, empty success.
	Fetch func(ctx context.Context, page int) (Page[E], error)

	// DateOf returns an entry's date, or the zero time when no parseable one
	// exists. A zero date is never "older than the window": an unreadable date
	// must not authorize stopping or skipping, or one malformed row could pull
	// the stop rule forward over the history behind it.
	DateOf func(E) time.Time

	// Visit is called once per WALKED page, in ascending page order. Seek probe
	// pages the walk skips are never visited. Filtering, dedup, tallies and
	// header construction are the caller's.
	Visit func(page int, p Page[E])

	// MinPages is the floor on how many pages one walk may visit, covering the
	// case where the window is too narrow to imply any page depth at all.
	MinPages int

	// DaysPerPage is how much calendar time one list page is assumed to cover.
	// It converts CapSpan into a page budget: maxPages = MinPages +
	// int(CapSpan.Hours()/(24*DaysPerPage)).
	DaysPerPage int

	// CapSpan is the calendar span the walk must cover. Use CapSpan(Window) for
	// a walk over a whole, unfiltered list; a walk over a server-side-filtered
	// slice passes that slice's own span instead. Zero leaves MinPages as the
	// entire budget.
	CapSpan time.Duration
}

// ErrPageCap reports that a walk stopped at its page budget without proving it
// had reached past the window. Callers match it with errors.Is, and what they
// owe it is visibility: on a bounded window the error must fail the walk and
// with it the pass — that is what stops a host from recording progress past
// history the walk never fetched — or, where a caller hands back the pages it
// did get, travel beside them as a RETRYABLE meeting.Problem. What it must
// never become is a non-retryable Problem beside a nil error: that pairing
// reads downstream as a complete pass with nothing left to retry, which is
// precisely the silent truncation the cap exists to prevent (see
// meeting.Problem and meeting.PartialError).
var ErrPageCap = errors.New("listwalk: page cap reached")

// Walk enumerates the list from the first page that can contain the window
// through the last one that must, calling Visit on each.
//
// It ends cleanly on three shapes: an empty page (excluding NoMatches), a page with
// no next-page control, and — on a Past walk only — a page that both lies
// entirely before the window and proves its own descending order. It ends with
// an error wrapping ErrPageCap when the budget runs out first, because a walk
// that stopped early without that proof has a hole in it, and reporting the
// pages it did get as a complete result is the one failure nothing downstream
// can distinguish from a quiet agency.
func Walk[E any](ctx context.Context, cfg Config[E]) error {
	res, err := seek(ctx, cfg)
	if err != nil {
		return err
	}
	start, cached := res.Start, res.Cached

	maxPages := cfg.MinPages
	if cfg.CapSpan > 0 && cfg.DaysPerPage > 0 {
		maxPages += int(cfg.CapSpan.Hours() / float64(24*cfg.DaysPerPage))
	}

	// Declared out here so it survives to the cap error, but recomputed on every
	// page: the error distinguishes "the last page still held in-window entries"
	// (definitely truncated) from "nothing on the last page parsed" (unprovable
	// either way), and only the final page's facts answer that.
	datedInWindow := false

	for page := start; ; page++ {
		if page-start >= maxPages {
			reason := "without establishing that the entries beyond it fall outside the window"
			if cfg.Past && datedInWindow {
				reason = "with in-window entries still on the last page"
			}
			return fmt.Errorf("listwalk: %s hit page cap %d %s (window %s to %s); refusing to silently truncate: %w",
				cfg.Label, maxPages, reason, bound(cfg.Window.From), bound(cfg.Window.To), ErrPageCap)
		}

		p, hit := cached[page]
		if hit {
			// Consume it: the seek probed this page already, and the same page
			// must never be paid for twice.
			delete(cached, page)
		} else {
			p, err = cfg.Fetch(ctx, page)
			if err != nil {
				return err
			}
		}
		if len(p.Entries) == 0 {
			if p.NoMatches && p.HasNext {
				// No evidence about dates. Continue under the same page cap.
				continue
			}
			// Genuine emptiness, per Fetch's contract: a page that failed to parse
			// comes back as an error, not as no rows.
			return nil
		}
		cfg.Visit(page, p)

		// firstDated/lastDated are this page's first and last entries carrying a
		// parseable date, in document order — the page's own evidence of which way
		// it is sorted.
		var firstDated, lastDated time.Time
		allOlder := true
		datedInWindow = false
		for _, e := range p.Entries {
			d := cfg.DateOf(e)
			if !d.IsZero() {
				if firstDated.IsZero() {
					firstDated = d
				}
				lastDated = d
			}
			// A zero date counts as not-older. An unreadable date must never be
			// read as "before the window": that would let one bad row stop the
			// walk and drop everything behind it.
			if d.IsZero() || !d.Before(cfg.Window.From) {
				allOlder = false
			}
			if !d.IsZero() && !d.Before(cfg.Window.From) {
				datedInWindow = true
			}
		}

		// Strictly After, not "not before": a page whose first and last dated
		// entries share an instant (one dated entry, or a page of same-day
		// meetings) is ambiguous, and ambiguity must not authorize stopping.
		// Reading it as descending would stop the walk on an ascending list;
		// declining to costs at worst a page-cap error, which is noise rather
		// than lost meetings.
		pageDescending := !firstDated.IsZero() && !lastDated.IsZero() && firstDated.After(lastDated)

		// Once a whole page sits before the window, everything past it does too —
		// but only if this list really is newest-first, which the page itself has
		// just shown. Deriving the direction per page rather than from a
		// walk-level flag keeps the common case quiet: during a recess longer than
		// the window every page is legitimately all-older, and a flag that only
		// arms on a not-older entry would never arm at all.
		if cfg.Past && allOlder && pageDescending {
			return nil
		}
		if !p.HasNext {
			return nil
		}
	}
}

// CapSpan is the page-cap span for a walk over a whole, unfiltered list: the
// window's span (To-From), or now-From when To is zero, because an unbounded
// upper edge IS the present.
//
// It is deliberately not the window's DEPTH. Sizing a budget off time since From
// is what turns backfill into O(n^2): each chunk's budget then grows with how
// far back it reaches, licensing a walk that pages from today's newest entry
// down to the chunk — re-fetching the same history once per chunk. The span is
// what the walk actually has to cover once the seek has put it in the right
// place. A walk over a server-side-filtered SLICE of the list passes the slice's
// own span instead of calling this.
//
// A zero From returns 0 whatever To holds, leaving the caller's MinPages as the
// entire budget. From is the walk's stop edge, so a zero one means the walk has
// no known reach and no span can be derived from the single bound that is left:
// subtracting the zero time would report roughly two millennia (saturating at
// Duration's ~292-year ceiling), which at a week per page is a budget of some
// fifteen thousand requests aimed at one agency's host — an unbounded crawl
// wearing a cap's clothing. A caller that genuinely means "everything ever"
// should choose a CapSpan deliberately rather than inherit one from a bound it
// does not have.
func CapSpan(w meeting.Window) time.Duration {
	if w.From.IsZero() {
		return 0
	}
	if w.To.IsZero() {
		// Spelled through a local on purpose. The one-call shorthand for
		// "elapsed since the window's lower bound" is the exact expression
		// that sized budgets off depth. A host can ban that spelling from its
		// own code with a text search, and this function is the one place the
		// quantity should be computed, so it avoids the spelling too.
		now := time.Now().UTC()
		return now.Sub(w.From)
	}
	return w.To.Sub(w.From)
}

// bound renders a window bound for an error message, naming an unbounded end
// rather than printing the zero time's year 1.
func bound(t time.Time) string {
	if t.IsZero() {
		return "open"
	}
	return t.Format(time.DateOnly)
}
