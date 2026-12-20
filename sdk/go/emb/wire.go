package emb

import (
	"strings"
	"time"
)

// The response half of docs/contract.md. Fields without omitempty are written
// even when empty, as the Python runner writes them.

type wireResponse struct {
	Version        int            `json:"version"`
	Listing        *wireListing   `json:"listing,omitempty"`
	Detail         *wireDetail    `json:"detail,omitempty"`
	Attachments    []wireDocument `json:"attachments,omitzero"` // nil is omitted, empty is []
	StructureError string         `json:"structure_error,omitempty"`
}

type wireListing struct {
	Meetings   []wireRow     `json:"meetings"`
	HasNext    bool          `json:"has_next"`
	NextCursor string        `json:"next_cursor"`
	Skipped    int           `json:"skipped"`
	Problems   []wireProblem `json:"problems,omitempty"`
}

type wireProblem struct {
	Row    int    `json:"row"`
	Detail string `json:"detail"`
}

type wireRow struct {
	Location      string         `json:"location,omitempty"`
	Cancelled     bool           `json:"cancelled,omitempty"`
	NoMeetingPage bool           `json:"no_meeting_page,omitempty"`
	Title         string         `json:"title"`
	LocalStart    string         `json:"local_start"`
	DateLabel     string         `json:"date_label"`
	Key           string         `json:"key"`
	Body          string         `json:"body"`
	Detail        string         `json:"detail"`
	Documents     []wireDocument `json:"documents,omitempty"`
	Inline        *wireDetail    `json:"inline_detail,omitempty"`
	Stamp         string         `json:"stamp,omitempty"`
	Page          string         `json:"page,omitempty"`
}

type wireDetail struct {
	Title          string         `json:"title"`
	LocalStart     string         `json:"local_start"`
	Key            string         `json:"key"`
	TimeText       string         `json:"time_text"`
	Location       string         `json:"location"`
	Cancelled      bool           `json:"cancelled"`
	SourceURL      string         `json:"source_url"`
	AttachmentsURL string         `json:"attachments_url"`
	Documents      []wireDocument `json:"documents"`
}

type wireDocument struct {
	Key         string `json:"key"`
	Href        string `json:"href"`
	Label       string `json:"label"`
	Title       string `json:"title"`
	ContentType string `json:"content_type"`
	External    bool   `json:"external"`
	Kind        Kind   `json:"kind"`
	Item        string `json:"item"`
	ChangeToken string `json:"change_token"`
}

// encodeStart keeps a date-only value distinct from a known midnight.
func encodeStart(s Start) (label, local string, err error) {
	switch {
	case s.Local == "":
		return s.Label, "", nil
	case len(s.Local) == len(dateLayout):
		if _, err := time.Parse(dateLayout, s.Local); err != nil {
			return "", "", StructureErrorf("Invalid meeting date %q", s.Local)
		}
		return s.Label, s.Local, nil
	}
	t, err := parseLocalISO(s.Local)
	if err != nil {
		return "", "", err
	}
	return s.Label, t.Format(secondsLayout), nil
}

// encodeDocuments never returns nil, so "no documents" is written as [].
func encodeDocuments(docs []Document) ([]wireDocument, error) {
	out := make([]wireDocument, 0, len(docs))
	for _, d := range docs {
		if strings.TrimSpace(d.Key) == "" || strings.TrimSpace(d.Href) == "" {
			return nil, StructureErrorf("Document needs a key and an href, got key %q and href %q", d.Key, d.Href)
		}
		if d.Kind != "" && !kinds[d.Kind] {
			return nil, StructureErrorf("Document %q has unknown kind %q", d.Key, d.Kind)
		}
		out = append(out, wireDocument(d))
	}
	return out, nil
}

func encodeRow(m Meeting) (wireRow, error) {
	label, local, err := encodeStart(m.Start)
	if err != nil {
		return wireRow{}, err
	}
	linked := strings.TrimSpace(m.Detail) != ""
	if strings.TrimSpace(m.Title) == "" || (!linked && strings.TrimSpace(m.Key) == "") {
		return wireRow{}, StructureErrorf("Listing needs a title and a detail URL or key")
	}
	row := wireRow{Title: m.Title, LocalStart: local, DateLabel: label, Key: m.Key, Body: m.Body, Detail: m.Detail, Stamp: m.Stamp, Page: m.Page}
	if m.NoMeetingPage && (m.Detail != "" || m.Page != "") {
		return wireRow{}, StructureErrorf("no_meeting_page requires a row without detail or page")
	}
	row.NoMeetingPage = m.NoMeetingPage
	if linked && m.Page != "" {
		return wireRow{}, StructureErrorf("Set page only on a row with no detail URL: a row with detail has its page read")
	}
	if !linked {
		inline, err := encodeDetail(Meeting{
			Title: m.Title, Start: m.Start, Key: m.Key, Documents: m.Documents, Location: m.Location,
			Cancelled: m.Cancelled, SourceURL: m.SourceURL, AttachmentsURL: m.AttachmentsURL,
		})
		if err != nil {
			return wireRow{}, err
		}
		row.Inline = &inline
		return row, nil
	}
	row.Location, row.Cancelled = m.Location, m.Cancelled
	if m.SourceURL != "" || m.AttachmentsURL != "" {
		return wireRow{}, StructureErrorf("Put detail fields in the detail parser, or supply a key and no detail URL")
	}
	if row.Documents, err = encodeDocuments(m.Documents); err != nil {
		return wireRow{}, err
	}
	return row, nil
}

func encodeDetail(m Meeting) (wireDetail, error) {
	label, local, err := encodeStart(m.Start)
	if err != nil {
		return wireDetail{}, err
	}
	if m.Detail != "" || m.Body != "" {
		return wireDetail{}, StructureErrorf("Set detail and body on the listing")
	}
	if m.NoMeetingPage {
		return wireDetail{}, StructureErrorf("Set no_meeting_page on the listing")
	}
	if m.Stamp != "" {
		return wireDetail{}, StructureErrorf("Set stamp on the listing")
	}
	if m.Page != "" {
		return wireDetail{}, StructureErrorf("Set page on the listing")
	}
	if m.Documents == nil {
		return wireDetail{}, StructureErrorf("Supply documents, using []emb.Document{} for a meeting without files")
	}
	docs, err := encodeDocuments(m.Documents)
	if err != nil {
		return wireDetail{}, err
	}
	return wireDetail{
		Title: m.Title, LocalStart: local, Key: m.Key, TimeText: label, Location: m.Location,
		Cancelled: m.Cancelled, SourceURL: m.SourceURL, AttachmentsURL: m.AttachmentsURL, Documents: docs,
	}, nil
}

func encodeListing(l Listing) (wireListing, error) {
	out := wireListing{
		Meetings: make([]wireRow, 0, len(l.Meetings)), HasNext: l.HasNext,
		NextCursor: l.NextCursor, Skipped: l.Skipped,
	}
	for i, m := range l.Meetings {
		row, err := encodeRow(m)
		if err != nil {
			return wireListing{}, StructureErrorf("meeting %d: %s", i+1, err)
		}
		out.Meetings = append(out.Meetings, row)
	}
	for _, p := range l.Problems {
		if p.Row < 1 {
			return wireListing{}, StructureErrorf("Problem rows count from 1, got %d", p.Row)
		}
		out.Problems = append(out.Problems, wireProblem(p))
	}
	if len(l.Meetings) == 0 && l.Skipped == 0 {
		if len(l.Problems) > 0 {
			return wireListing{}, StructureErrorf("No row could be parsed; row %d: %s", l.Problems[0].Row, l.Problems[0].Detail)
		}
		if l.HasNext {
			return wireListing{}, StructureErrorf("Empty listing with a next page")
		}
	}
	return out, nil
}
