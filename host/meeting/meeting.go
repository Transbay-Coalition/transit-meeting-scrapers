// Package meeting defines the neutral data types a scraper host produces:
// meetings, document references and the scrape window. Hosts are stateless
// and database-free. They report what a source publishes; the consumer
// decides what is new, changed or unchanged.
package meeting

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrListStructureMissing reports that a listing returned HTTP 200 but lacked
// the container its parser expects: the region the meeting rows live in was
// absent, not merely empty. A listing parse returns an error wrapping this
// instead of an empty, successful result, so the pass is recorded as failed
// rather than silently reporting zero meetings, which is otherwise
// indistinguishable from a quiet agency.
//
// A present-but-empty container (a real listing with no meetings in the
// window) must NOT return this. The check catches gross breakage: a site
// redesign, a moved endpoint, a block or interstitial page served as 200.
//
// The walker also returns an error that errors.Is this one for a meeting's
// own page, or its attachments page, that the parser refused. That error's
// text names the page and does not repeat this one's.
var ErrListStructureMissing = errors.New("connector: list page missing expected structure")

// SourceID identifies one configured source (for example "bart" or "sfmta").
type SourceID string

// Kind classifies an artifact.
type Kind string

const (
	KindAgenda Kind = "agenda"

	// KindMinutes is the record of the meeting it is filed under.
	// KindPriorMinutes is the record of a DIFFERENT, earlier meeting: the
	// consent-calendar item where a board approves the previous meeting's
	// minutes, which is how most agencies publish them. The two are separate
	// kinds because the difference is invisible in the bytes: a prior-minutes
	// document is genuine minutes from the right agency and roughly the right
	// period, so typing it KindMinutes reads as a correct answer to anyone
	// asking what this meeting decided. Which meeting it records goes in
	// ArtifactRef.CoversDate.
	KindMinutes      Kind = "minutes"
	KindPriorMinutes Kind = "prior_minutes"

	KindStaffReport      Kind = "staff_report"
	KindPresentation     Kind = "presentation"
	KindResolution       Kind = "resolution"
	KindMatterAttachment Kind = "matter_attachment"
	KindVideo            Kind = "video"
	KindOther            Kind = "other"
)

// Window is the scrape window. A zero To means "all upcoming".
//
// Prefilter invariant: a host that pushes a Window down into a server-side
// date filter must round the bounds OUTWARD (From down, To up) in whatever
// timezone the server compares in, and let Contains trim the superset that
// comes back. Contains is the source of truth; the server filter is only an
// optimization, and the two disagree whenever the window's bounds are not
// local midnights in the server's timezone.
//
// Rounding outward over-fetches a few rows that Contains then drops: visible,
// cheap, harmless. Rounding inward drops everything dated on the boundary day
// from the window that owns it, and since the adjacent window begins after
// that boundary the lost meetings appear in no window at all.
//
// Cost: size any page budget off the window's span (To-From, or now-From when
// To is zero), never off time.Since(From); see listwalk.CapSpan. The walker
// reads each listing in order from its first page within that budget, so a
// bounded window deeper in the past than the budget reaches fails at the page
// limit instead of paging down to it. listwalk can locate such a window in
// O(log depth) probes, but the walker does not use that seek: historical
// backfill is not in version 1 of the contract.
type Window struct {
	From time.Time // inclusive lower bound
	To   time.Time // exclusive upper bound; zero = unbounded, an incremental pass
}

// IncrementalWindow is the window of an incremental pass: bounded below, open
// above. The open upper bound is how a host tells an incremental pass from a
// bounded historical one. The caller enforces any forward cap on results.
func IncrementalWindow(from time.Time) Window { return Window{From: from} }

// Contains reports whether t falls inside the window. Zero times (unknown
// meeting dates) are treated as in-window so they are never silently dropped.
//
// This is a predicate, not a postcondition of Discover: a host may
// deliberately return results it excludes.
func (w Window) Contains(t time.Time) bool {
	if t.IsZero() {
		return true
	}
	if t.Before(w.From) {
		return false
	}
	return w.To.IsZero() || t.Before(w.To)
}

// ArtifactRef identifies and locates one artifact. No bytes.
type ArtifactRef struct {
	// DownloadRef is assigned by the host when two public references could
	// need different downloads. It belongs to this invocation only and is
	// never part of stored identity, listing evidence or serialized metadata.
	DownloadRef string `json:"-"`

	// Key is the artifact's stable identity within its meeting, used for
	// change detection across passes. Conventions: "agenda", "minutes" for
	// meeting-level documents; the platform's attachment or media ID otherwise.
	Key         string
	Kind        Kind
	URL         string
	ContentType string // hint if known ("application/pdf"); may be empty

	// ChangeToken is an opaque freshness token. Empty means unknown: URL
	// identity is the change signal instead.
	ChangeToken string

	// Title is the raw link text or attachment name, kept verbatim.
	Title string

	// ItemLabel is a best-effort agenda-item label parsed from the title
	// (for example "Item 10.1"). Empty when structured agenda items carry
	// the association instead.
	ItemLabel string

	// AgendaItemKey links this artifact to a structured agenda item
	// (AgendaItem.ExternalItemID) when the platform provides one.
	AgendaItemKey string

	// CoversDate is the date of the meeting this artifact records, when that
	// is not the meeting it is published on. Meaningful only on
	// KindPriorMinutes; ignored elsewhere.
	//
	// Zero is a real and useful answer there: it says "these are some other
	// meeting's minutes and we could not tell which". Nothing demotes a
	// KindPriorMinutes ref for lacking a date.
	CoversDate time.Time

	// External marks link-only artifacts (video): recorded, never downloaded.
	External bool
}

// Identity is the artifact's identity within its meeting: Key when the host
// supplies one, the URL otherwise.
//
// Deriving it from Key rather than the URL is what makes a document survive a
// site changing how it renders the same link. One site served a meeting's
// documents as both /media/45486/download and /index%2ephp/media/45486/download
// across consecutive passes; the media id is identical in both, the URL is not.
func (a ArtifactRef) Identity() string {
	if a.Key != "" {
		return a.Key
	}
	return a.URL
}

// Header is the cheap, list-level view of a meeting from Discover.
type Header struct {
	// SourceKey is the meeting's stable identity within the source.
	SourceKey string

	// BodyKey is the body's identity within the source; Body is a display
	// attribute of that identity. A key coarser than the name, one key
	// covering several real bodies, collapses them into a single row. Where a
	// source publishes no per-body id, derive the key from the name with
	// NormalizeBodyName so the two cannot disagree.
	Body    string // display name of the board or committee
	BodyKey string // stable body id (a platform id; a name slug otherwise)

	Title      string
	StartUTC   time.Time // zero if TBD or unknown
	StartLocal string    // raw published date/time string, verbatim

	// ChangeHint is an event-level token letting the consumer skip Hydrate
	// when unchanged. Empty means "always hydrate".
	ChangeHint string

	// Evidence is opaque text that changes when the listing shows something
	// new about the meeting. A consumer may read sooner when it changes; an
	// unchanged value is never a reason to skip a read.
	Evidence string

	// NoFetch reports that Hydrate for this header makes no request: the
	// listing already gave everything Hydrate returns.
	NoFetch bool

	// Artifacts holds top-level refs when the list call already provides
	// them; nil otherwise.
	Artifacts []ArtifactRef

	// Detail is a host-private handle passed back to Hydrate.
	Detail any
}

// DisplayBodyName is the stored form of a body's display name: whitespace runs
// collapsed to single spaces and the ends trimmed. strings.Fields rather than a
// regexp because it treats U+00A0 as space, and HTML parsers decode &nbsp; into
// names verbatim.
func DisplayBodyName(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// NormalizeBodyName reduces a display name to its canonical form: lowercase,
// with every run of non-alphanumerics folded to a single hyphen. Two names that
// differ only in punctuation, case, or spacing ("Citizens' Advisory Council"
// and "Citizens Advisory Council") share one canonical form.
func NormalizeBodyName(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	dash := false
	for _, r := range strings.ToLower(DisplayBodyName(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		default:
			dash = true
		}
	}
	return b.String()
}

// AgendaItem is one structured agenda item, for platforms that publish them.
type AgendaItem struct {
	ExternalItemID string
	AgendaNumber   string // "10.1"
	Sequence       int
	Title          string
	ActionName     string
	MatterID       string
	MatterFile     string
	MatterType     string
	MatterStatus   string
	IsHeader       bool // section-header row (null matter fields)
	Raw            json.RawMessage
}

// Meeting is the fully hydrated view. Still no artifact bytes.
type Meeting struct {
	Header

	// ListingOnly marks a linked meeting whose detail was unavailable or
	// belonged to another meeting. Store the verified row and its files
	// without clearing prior detail fields or certifying a complete read.
	ListingOnly bool

	TimeZone  string // IANA zone the local strings are in, e.g. "America/Los_Angeles"
	Location  string
	SourceURL string // canonical human-facing page
	Status    string // "scheduled", "cancelled"

	Artifacts []ArtifactRef // complete set
	Items     []AgendaItem  // structured agenda items; nil when not published

	// Raw is the normalized payload kept for reparse-without-refetch.
	Raw json.RawMessage

	// RawBlob carries a bulky original payload (a meeting page's HTML) that
	// the consumer may store separately. Nil when Raw suffices.
	RawBlob []byte
}

// Problem is one component of a multi-part call that did not complete,
// leaving the returned result known-incomplete. Most calls fan out (per
// listing, per page, per attachment index), and "some parts failed" is neither
// total success nor total failure. Reporting it is what keeps a gap from being
// invisible.
type Problem struct {
	// Scope names the piece that is missing, specifically enough to act on.
	Scope string `json:"scope"`

	// Detail is the human-readable cause.
	Detail string `json:"detail"`

	// Retryable is true when repeating the same call could plausibly fill the
	// gap (a 500, a timeout, a rate-limit trip) and false when it
	// deterministically could not.
	Retryable bool `json:"retryable"`
}

// PartialError reports a usable but known-incomplete result. Discover and
// Hydrate return it alongside a populated result: the headers or meeting are
// good as far as they go, and Problems says what is missing.
//
// It is an error rather than an extra return value on purpose. A caller that
// does not know about partial results treats it as a plain failure, which is
// the safe direction to be wrong in. Callers that do know use errors.As to
// keep the result and record the gap.
type PartialError struct {
	Problems []Problem
}

func (e *PartialError) Error() string {
	parts := make([]string, 0, len(e.Problems))
	for _, p := range e.Problems {
		parts = append(parts, p.Scope+": "+p.Detail)
	}
	return fmt.Sprintf("incomplete result (%d problems): %s", len(e.Problems), strings.Join(parts, "; "))
}

// Partial wraps problems into a *PartialError, or returns nil when there are
// none, so a caller can end with `return result, meeting.Partial(probs)`.
func Partial(problems []Problem) error {
	if len(problems) == 0 {
		return nil
	}
	return &PartialError{Problems: problems}
}
