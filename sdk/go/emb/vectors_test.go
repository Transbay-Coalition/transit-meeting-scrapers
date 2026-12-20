package emb

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The shapes of sdk/testdata/README.md.

type vector struct {
	Name      string          `json:"name"`
	Role      string          `json:"role"`
	Input     json.RawMessage `json:"input"`
	Want      json.RawMessage `json:"want"`
	WantError string          `json:"want_error"`
}

type vectorStart struct {
	Local string `json:"local"`
	Label string `json:"label"`
	iso   string
}

func (s *vectorStart) UnmarshalJSON(data []byte) error {
	if json.Unmarshal(data, &s.iso) == nil {
		return nil
	}
	type plain vectorStart
	return strict(data, (*plain)(s))
}

type vectorDocument struct {
	Key         string `json:"key"`
	Href        string `json:"href"`
	Label       string `json:"label"`
	Title       string `json:"title"`
	ContentType string `json:"content_type"`
	External    bool   `json:"external"`
	Kind        string `json:"kind"`
	Item        string `json:"item"`
	ChangeToken string `json:"change_token"`
}

type vectorMeeting struct {
	NoMeetingPage  bool              `json:"no_meeting_page"`
	Title          string            `json:"title"`
	Start          *vectorStart      `json:"start"`
	Body           string            `json:"body"`
	Detail         string            `json:"detail"`
	Key            string            `json:"key"`
	Documents      *[]vectorDocument `json:"documents"`
	Location       string            `json:"location"`
	Cancelled      bool              `json:"cancelled"`
	SourceURL      string            `json:"source_url"`
	AttachmentsURL string            `json:"attachments_url"`
	Stamp          string            `json:"stamp"`
	Page           string            `json:"page"`
}

type vectorListing struct {
	Meetings   []vectorMeeting `json:"meetings"`
	HasNext    bool            `json:"has_next"`
	NextCursor string          `json:"next_cursor"`
	Skipped    int             `json:"skipped"`
	Problems   []struct {
		Row    int    `json:"row"`
		Detail string `json:"detail"`
	} `json:"problems"`
}

func strict(data []byte, v any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(v)
}

func (d vectorDocument) build() Document {
	return Document{
		Key: d.Key, Href: d.Href, Label: d.Label, Title: d.Title, ContentType: d.ContentType,
		External: d.External, Kind: Kind(d.Kind), Item: d.Item, ChangeToken: d.ChangeToken,
	}
}

func (m vectorMeeting) build() Meeting {
	out := Meeting{
		Title: m.Title, Body: m.Body, Detail: m.Detail, Key: m.Key, Location: m.Location,
		Cancelled: m.Cancelled, SourceURL: m.SourceURL, AttachmentsURL: m.AttachmentsURL, Stamp: m.Stamp, Page: m.Page, NoMeetingPage: m.NoMeetingPage,
	}
	switch {
	case m.Start == nil:
	case m.Start.iso != "":
		out.Start = Start{Local: m.Start.iso, Label: m.Start.iso}
	default:
		out.Start = Start{Local: m.Start.Local, Label: m.Start.Label}
	}
	if m.Documents != nil {
		out.Documents = []Document{}
		for _, d := range *m.Documents {
			out.Documents = append(out.Documents, d.build())
		}
	}
	return out
}

// scraperFor returns a scraper whose parser for the vector's role returns the
// value the vector describes.
func scraperFor(t *testing.T, v vector) Scraper {
	t.Helper()
	switch v.Role {
	case "listing":
		var in vectorListing
		if err := strict(v.Input, &in); err != nil {
			t.Fatal(err)
		}
		out := Listing{HasNext: in.HasNext, NextCursor: in.NextCursor, Skipped: in.Skipped}
		for _, m := range in.Meetings {
			out.Meetings = append(out.Meetings, m.build())
		}
		for _, p := range in.Problems {
			out.Problems = append(out.Problems, Problem{Row: p.Row, Detail: p.Detail})
		}
		return Scraper{Listing: func(*Page) (Listing, error) { return out, nil }}
	case "detail":
		var in vectorMeeting
		if err := strict(v.Input, &in); err != nil {
			t.Fatal(err)
		}
		return Scraper{Detail: func(*Page) (Meeting, error) { return in.build(), nil }}
	case "attachments":
		var in []vectorDocument
		if err := strict(v.Input, &in); err != nil {
			t.Fatal(err)
		}
		var out []Document
		for _, d := range in {
			out = append(out, d.build())
		}
		return Scraper{Attachments: func(*Page) ([]Document, error) { return out, nil }}
	}
	t.Fatalf("unknown role %q", v.Role)
	return Scraper{}
}

func TestSharedVectors(t *testing.T) {
	paths, err := filepath.Glob("../../testdata/*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no vectors in sdk/testdata")
	}
	for _, path := range paths {
		t.Run(strings.TrimSuffix(filepath.Base(path), ".json"), func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var v vector
			if err := strict(data, &v); err != nil {
				t.Fatal(err)
			}
			if v.Name != strings.TrimSuffix(filepath.Base(path), ".json") {
				t.Errorf("name %q does not match the file name", v.Name)
			}
			if (v.Want == nil) == (v.WantError == "") {
				t.Fatal("a vector has exactly one of want and want_error")
			}
			got := runRequest(t, scraperFor(t, v), map[string]any{
				"version": 1, "parser": v.Role, "format": "html", "row_facts": true,
			}, "<html></html>")
			if v.WantError != "" {
				if got.status != 0 || !strings.Contains(got.response.StructureError, v.WantError) {
					t.Fatalf("got status %d, stdout %s, stderr %s; want a structure_error containing %q",
						got.status, got.stdout, got.stderr, v.WantError)
				}
				return
			}
			if got.status != 0 {
				t.Fatalf("status %d: %s", got.status, got.stderr)
			}
			var gotJSON, wantJSON any
			if err := json.Unmarshal([]byte(got.stdout), &gotJSON); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(v.Want, &wantJSON); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(gotJSON, wantJSON) {
				want, _ := json.Marshal(wantJSON)
				t.Errorf("wire output differs\n got: %s\nwant: %s", got.stdout, want)
			}
		})
	}
}
