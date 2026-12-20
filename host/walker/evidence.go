package walker

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

// One meeting may be on rows of more than one listing. Once reconcile has
// found that the rows are one meeting, merge keeps one row with what all of
// them say:
//
//   - the stamps of every row; they are not compared, since two listings may
//     print different text for one meeting
//   - the documents of every row, unioned by key, each href resolved against
//     its own page
//   - a key that names two URLs, or two kinds, on two rows is dropped with a
//     problem, and the meeting is kept
//   - the meeting page either row names, and the listing pages of the rows
//     that name none because they or their listing set no_meeting_page
func merge(kept, a, b listingEntry) listingEntry {
	kept.stamps = slices.Clone(a.stamps)
	for _, s := range b.stamps {
		if !slices.Contains(kept.stamps, s) {
			kept.stamps = append(kept.stamps, s)
		}
	}
	kept.pageless = slices.Clone(a.pageless)
	for _, l := range b.pageless {
		if !slices.Contains(kept.pageless, l) {
			kept.pageless = append(kept.pageless, l)
		}
	}
	slices.Sort(kept.pageless)
	kept.drops = maps.Clone(a.drops)
	if kept.drops == nil {
		kept.drops = map[string]string{}
	}
	maps.Copy(kept.drops, b.drops)

	// Keep the first metadata and enrich it with a later revision. Retain
	// indices until the end so a third copy cannot undo a conflict.
	seen := map[string]int{}
	var docs []document
	for _, header := range []meeting.Header{a.Header, b.Header} {
		files, page := rowDocs(header)
		for _, d := range files {
			if _, dropped := kept.drops[d.Key]; dropped {
				continue
			}
			d.Href = resolve(page, d.Href)
			i, ok := seen[d.Key]
			if !ok {
				seen[d.Key] = len(docs)
				docs = append(docs, d)
				continue
			}
			prev := &docs[i]
			switch {
			case prev.Href != d.Href || prev.Kind != d.Kind:
				kept.drops[d.Key] = fmt.Sprintf("key %q is %s (%s) on one listing row and %s (%s) on another; dropped",
					d.Key, prev.Href, describeKind(string(prev.Kind)), d.Href, describeKind(string(d.Kind)))
			case prev.ChangeToken == "":
				prev.ChangeToken = d.ChangeToken
			case d.ChangeToken != "" && prev.ChangeToken != d.ChangeToken:
				kept.drops[d.Key] = fmt.Sprintf("key %q has conflicting change tokens on listing rows for %s; dropped", d.Key, d.Href)
			}
		}
	}
	docs = slices.DeleteFunc(docs, func(d document) bool {
		_, bad := kept.drops[d.Key]
		return bad
	})
	if len(kept.drops) == 0 {
		kept.drops = nil
	}
	dropped := slices.Sorted(maps.Keys(kept.drops))

	switch r := kept.Detail.(type) {
	case inlineRecord:
		data := *r.data
		data.Documents = docs
		if data.Documents == nil {
			data.Documents = []document{}
		}
		// A row that names the meeting page and one that names none are one
		// meeting (see sameInline): the merged row names the page.
		own := RowPage(a.Header)
		if own == "" {
			own = RowPage(b.Header)
		}
		kept.Detail = inlineRecord{page: r.page, data: &data, dropped: dropped, own: own}
	default:
		left, _ := a.Detail.(linkedRecord)
		right, _ := b.Detail.(linkedRecord)
		if docs != nil || dropped != nil || a.Detail != nil || b.Detail != nil {
			kept.Detail = linkedRecord{path: DetailPath(kept.Header), docs: docs, dropped: dropped,
				location: cmp.Or(left.location, right.location), cancelled: left.cancelled || right.cancelled}
		}
	}
	return kept
}

func describeKind(kind string) string {
	if kind == "" {
		return "no kind"
	}
	return kind
}

// rowDocs returns the documents a row names and the page their hrefs are
// relative to. A linked row's hrefs are already absolute.
func rowDocs(h meeting.Header) ([]document, *url.URL) {
	switch r := h.Detail.(type) {
	case inlineRecord:
		return r.data.Documents, r.page
	case linkedRecord:
		return r.docs, nil
	}
	return nil, nil
}

func resolve(page *url.URL, href string) string {
	if page == nil {
		return href
	}
	u, err := page.Parse(href)
	if err != nil {
		return href
	}
	return u.String()
}

// droppedKeys are the document keys merge dropped for naming two URLs.
func droppedKeys(h meeting.Header) []string {
	switch r := h.Detail.(type) {
	case inlineRecord:
		return r.dropped
	case linkedRecord:
		return r.dropped
	}
	return nil
}

// evidenceVersion changes when what Evidence covers changes, so that a stored
// value from another version never equals a new one.
const evidenceVersion = "3"
const inlineEvidenceVersion = "2" // Inline rows already covered the page, cancellation and location.

// evidence is the hash of what a merged row says about its meeting: title,
// body, start, page, location, cancellation, documents and stamps. A consumer reads the meeting
// sooner when it changes. It covers nothing the walker derives from the clock.
func evidence(e listingEntry) string {
	type doc struct {
		Key, URL, Kind, Label, Title, ContentType, Item, ChangeToken string
		External                                                     bool
	}
	row := struct {
		Title, Body, Start  string
		DateOnly, Cancelled bool
		// An inline row's other fields: the row stands for the meeting's
		// page, or the meeting has none.
		InlineTitle, InlineStart, Location, TimeText, SourceURL, AttachmentsURL, Page string
		Documents                                                                     []doc
		Stamps                                                                        []string
	}{Title: e.Title, Body: e.Body, DateOnly: e.dateOnly, Stamps: slices.Sorted(slices.Values(e.stamps))}
	if !e.StartUTC.IsZero() {
		row.Start = e.StartUTC.UTC().Format(time.RFC3339)
	}
	version := evidenceVersion
	if r, ok := e.Detail.(inlineRecord); ok {
		version = inlineEvidenceVersion
		row.Cancelled = r.data.Cancelled
		row.InlineTitle, row.InlineStart, row.Page = r.data.Title, r.data.LocalStart, r.own
		row.Location, row.TimeText = r.data.Location, r.data.TimeText
		if r.data.SourceURL != "" {
			row.SourceURL = resolve(r.page, r.data.SourceURL)
		}
		if r.data.AttachmentsURL != "" {
			row.AttachmentsURL = resolve(r.page, r.data.AttachmentsURL)
		}
	} else {
		linked, _ := e.Detail.(linkedRecord)
		row.Page = DetailPath(e.Header)
		row.Location, row.Cancelled = linked.location, linked.cancelled
	}
	docs, page := rowDocs(e.Header)
	for _, d := range docs {
		row.Documents = append(row.Documents, doc{Key: d.Key, URL: resolve(page, d.Href), Kind: string(d.Kind),
			Label: d.Label, Title: d.Title, ContentType: d.ContentType, Item: d.Item, ChangeToken: d.ChangeToken, External: d.External})
	}
	// The order of a row's documents is not news.
	slices.SortStableFunc(row.Documents, func(x, y doc) int { return strings.Compare(x.Key, y.Key) })
	data, err := json.Marshal(row)
	if err != nil {
		panic(err) // a struct of strings and bools always encodes
	}
	sum := sha256.Sum256(data)
	return version + ":" + hex.EncodeToString(sum[:])
}

// noFetch reports whether reading the meeting of this row makes no request:
// the row is complete in itself, names no attachments page, is not flagged
// for a check of its meeting page and wants no video feed.
func (c *Adapter) noFetch(h meeting.Header) bool {
	r, ok := h.Detail.(inlineRecord)
	if !ok || r.data.AttachmentsURL != "" || r.audit {
		return false
	}
	if c.cfg.GranicusByDate == "" {
		return true
	}
	m, err := c.resolveDetail(h, r.page, r.data)
	return err == nil && !c.wantsFeed(m.confirmedDate, m.StartUTC)
}
