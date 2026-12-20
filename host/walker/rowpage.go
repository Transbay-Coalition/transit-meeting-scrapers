package walker

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

// RowPageCheck is what the meeting page a complete row names shows that the
// row does not.
type RowPageCheck struct {
	// URL is the meeting page read.
	URL string
	// Documents is how many documents the page has.
	Documents int
	// Missing are the page's documents whose key the meeting lacks, on the
	// row and on its attachments page, resolved against the page.
	Missing []meeting.ArtifactRef
	// Matching files for which the checked page supplies a publisher
	// revision the row lacks. Use the usual document merge on a live audit.
	revisions []meeting.ArtifactRef
	// Problems name each thing the page shows that the row does not, and
	// each of the page's documents that could not be recorded. None is
	// retryable: the same pages give the same answer.
	Problems []meeting.Problem
}

// CheckRowPage reads the meeting page a complete row names, with the detail
// parser, and compares it with the meeting the row gives: its title, start,
// status, location, attachments page, and the documents of the row and of
// its attachments page. It compares only what the parsers return. The reads
// are follow-up pages, within MaxFollowUps: the row's attachments page, if
// it names one, and the meeting page.
//
// Hydrate makes the same comparison for a row Discover flagged, with the
// attachments page it already read, and replay makes it for each saved
// meeting page, so the two cannot disagree on what a difference is.
func (c *Adapter) CheckRowPage(ctx context.Context, h meeting.Header) (RowPageCheck, error) {
	row, ok := h.Detail.(inlineRecord)
	if !ok || row.own == "" {
		return RowPageCheck{}, fmt.Errorf("%s: the row names no meeting page", h.SourceKey)
	}
	mine, err := c.resolveDetail(h, row.page, row.data)
	if err != nil {
		return RowPageCheck{}, err
	}
	if err := c.readAttachments(ctx, &mine); err != nil {
		return RowPageCheck{}, err
	}
	return c.checkRowPage(ctx, h, mine)
}

// checkRowPage reads the meeting page row h names and compares it with mine,
// the row's meeting with the documents of its attachments page.
func (c *Adapter) checkRowPage(ctx context.Context, h meeting.Header, mine resolvedDetail) (RowPageCheck, error) {
	u, err := c.base.Parse(RowPage(h))
	if err != nil {
		return RowPageCheck{}, err
	}
	raw, final, err := c.followUp(ctx, u.String())
	if err != nil {
		return RowPageCheck{}, err
	}
	result, err := c.parse(ctx, "detail", final.String(), raw)
	if err != nil {
		return RowPageCheck{}, err
	}
	// The page is read as the row's meeting: its start and title are
	// resolved against the row's, as a linked meeting's page is against its
	// row.
	theirs, err := c.resolveDetail(mine.Header, final, result.Detail)
	if err != nil {
		return RowPageCheck{}, answerError{err}
	}
	return c.compareRowPage(h.SourceKey, mine, theirs, u), nil
}

// compareRowPage lists what the page shows and the meeting does not. A
// document key either side dropped for naming two files is left out: it
// stays dropped.
func (c *Adapter) compareRowPage(key string, mine, theirs resolvedDetail, page *url.URL) RowPageCheck {
	check := RowPageCheck{URL: page.String(), Documents: len(theirs.docs.order)}
	differ := func(scope, format string, args ...any) {
		check.Problems = append(check.Problems, meeting.Problem{Scope: scope,
			Detail: fmt.Sprintf("the row was returned as complete, but its meeting page %s ", page) + fmt.Sprintf(format, args...)})
	}
	// A field the page leaves out shows nothing. The page's title and start
	// stand in for the row's only when the page gives one (resolveDetail), so
	// an equal value there is one the page left out or one that agrees; a
	// day on the row's own day agrees with the row's time.
	field := key + " meeting page"
	if theirs.Title != mine.Title {
		differ(field, "has title %q and the row %q; the row's is kept", theirs.Title, mine.Title)
	}
	if !theirs.StartUTC.Equal(mine.StartUTC) {
		differ(field, "starts at %s and the row at %s; the row's is kept",
			describeInstant(theirs.StartUTC, theirs.dateOnly, c.loc), describeInstant(mine.StartUTC, mine.dateOnly, c.loc))
	}
	if theirs.Status == "cancelled" && mine.Status != "cancelled" {
		differ(field, "has status %s and the row %s; the row's is kept", theirs.Status, mine.Status)
	}
	if theirs.Location != "" && theirs.Location != mine.Location {
		differ(field, "has location %q and the row %q; the row's is kept", theirs.Location, mine.Location)
	}
	switch {
	case theirs.extra == nil:
	case mine.extra == nil:
		differ(field, "names attachments page %s and the row does not; it is not read", theirs.extra)
	case theirs.extra.String() != mine.extra.String():
		differ(field, "names attachments page %s and the row %s; the row's is read", theirs.extra, mine.extra)
	}
	// Where the meeting has a document: on the row, or on its attachments
	// page.
	from := func(doc string) (where, kept string) {
		if mine.extra != nil && mine.docs.seenOn[doc] == mine.extra.String() {
			return "the row's attachments page " + mine.extra.String(), "the attachments page's"
		}
		return "the row", "the row's"
	}
	lacks := "the row does not"
	if mine.extra != nil {
		lacks = "neither the row nor its attachments page does"
	}
	for _, doc := range theirs.docs.order {
		if theirs.docs.conflict[doc] || mine.docs.conflict[doc] {
			continue
		}
		ref := theirs.docs.refs[doc]
		switch have, found := mine.docs.refs[doc]; {
		case !found:
			check.Missing = append(check.Missing, ref)
			// The meeting may lack the key only because its attachments
			// page was not read, or because the row or that page gave it
			// with a document that was dropped. Either is reported on its
			// own, and says nothing about the row's claim.
			if !mine.attachmentsUnread && !mine.docs.rejected[doc] {
				differ(key+" document "+doc, "has document %q at %s (%s) and %s", doc, ref.URL, describeKind(string(ref.Kind)), lacks)
			}
		case have.URL != ref.URL || have.Kind != ref.Kind:
			where, kept := from(doc)
			differ(key+" document "+doc, "has document %q at %s (%s) and %s at %s (%s); %s is kept",
				doc, ref.URL, describeKind(string(ref.Kind)), where, have.URL, describeKind(string(have.Kind)), kept)
		case ref.ChangeToken != "" && have.ChangeToken != ref.ChangeToken:
			check.revisions = append(check.revisions, ref)
			differ(key+" document "+doc, "has a change token for %q that the row does not supply", doc)
		}
	}
	// A key the page names twice is the page's own problem.
	check.Problems = append(check.Problems, theirs.docs.problems...)
	return check
}

// audit checks the meeting page a flagged row names, during Hydrate, against
// m: the row's meeting with the documents of its attachments page. It adds to
// m's documents each one the page has and the meeting lacks. Revision
// conflicts follow the usual rule. A failed check leaves the meeting as
// the row gave it, with a problem. It is not retryable when the parser
// answered and the answer is wrong for good: a structure error, a response
// the host cannot accept, or a meeting that does not resolve. Anything else,
// such as a fetch that failed or a parser that crashed or ran out of time, is
// retryable.
func (c *Adapter) audit(ctx context.Context, h meeting.Header, m resolvedDetail) ([]meeting.Problem, error) {
	check, err := c.checkRowPage(ctx, h, m)
	if err != nil {
		if c.stop(ctx, err) {
			return nil, err
		}
		return []meeting.Problem{{Scope: h.SourceKey + " meeting page", Retryable: !errors.As(err, new(answerError)),
			Detail: fmt.Sprintf("the row was returned as complete, and its meeting page was not checked: %v", err)}}, nil
	}
	// Missing holds only keys the meeting lacks, so each one is new.
	for _, ref := range check.Missing {
		m.docs.add(ref, check.URL)
	}
	for _, ref := range check.revisions {
		m.docs.add(ref, check.URL)
	}
	return check.Problems, nil
}
