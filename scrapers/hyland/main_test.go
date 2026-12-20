package main

import (
	"errors"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/directed"
)

type fixtureClient struct {
	t      *testing.T
	probes []string
}

func (c *fixtureClient) file(name string) directed.Response {
	body, err := os.ReadFile("../../sources/samtrans/fixtures/" + name)
	if err != nil {
		c.t.Fatal(err)
	}
	return directed.Response{Status: 200, Body: body}
}

func (c *fixtureClient) Get(_ string) (directed.Response, error) {
	return c.file("form.html"), nil
}

func (c *fixtureClient) PostForm(_ string, form url.Values) (directed.Response, error) {
	if form.Get("DateRangeCustomStartDate") != "1/7/2026" ||
		form.Get("DateRangeCustomEndDate") != "7/8/2026" ||
		form.Get("MeetingTypeIDs") != "101" ||
		form.Get(verificationTokenName) != "offline-token" {
		c.t.Fatalf("search form = %v", form)
	}
	return c.file("listing.html"), nil
}

func (c *fixtureClient) Capture(rawURL string) (directed.Response, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		c.t.Fatal(err)
	}
	key := u.Query().Get("meetingId")
	c.probes = append(c.probes, key)
	switch key {
	case "1602":
		resp := c.file("minutes-prefix.txt")
		resp.Capture = "captured"
		return resp, nil
	case "1617":
		return directed.Response{}, errors.New("probe timeout")
	default:
		return c.file("minutes-absent.html"), nil
	}
}

func TestRunChecksOnlyEligibleMeetings(t *testing.T) {
	start := directed.Start{
		BaseURL: "https://smctd.hylandcloud.com",
		From:    time.Date(2026, 1, 7, 22, 0, 0, 0, time.UTC),
		Through: time.Date(2026, 7, 8, 21, 0, 0, 0, time.UTC),
		Now:     time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
		Params:  map[string]any{"client": "SamTrans", "meeting_type_ids": []any{float64(101)}},
	}
	client := &fixtureClient{t: t}
	first, err := run(client, start)
	if err != nil || !first.Complete || len(first.Meetings) != 4 {
		t.Fatalf("first = %+v, error = %v", first, err)
	}
	if want := []string{"1602", "1603", "1617"}; !reflect.DeepEqual(client.probes, want) {
		t.Fatalf("probed %v, want %v", client.probes, want)
	}
	start.Hints = map[string]directed.Hint{}
	for _, meeting := range first.Meetings {
		hint := directed.Hint{CheckedAt: start.Now, Evidence: meeting.Evidence}
		hint.Retry = len(meeting.Problems) > 0
		hint.Due = meeting.Key == "1603"
		start.Hints[meeting.Key] = hint
		switch meeting.Key {
		case "1602":
			if len(meeting.Documents) != 3 {
				t.Fatalf("expected captured minutes, got %v", meeting.Documents)
			}
			minutes := meeting.Documents[2]
			if minutes.Capture != "captured" ||
				!strings.Contains(minutes.URL, "/Downloadfile/") ||
				!strings.Contains(minutes.FetchURL, "/ViewDocument/") {
				t.Fatalf("minutes = %+v", minutes)
			}
		case "1617":
			if len(meeting.Problems) != 1 || !meeting.Problems[0].Retryable || len(meeting.Documents) != 2 {
				t.Fatalf("expected a partial meeting after timeout, got %+v", meeting)
			}
		default:
			if len(meeting.Documents) != 2 || len(meeting.Problems) != 0 {
				t.Fatalf("expected listing-only document links, got %+v", meeting)
			}
		}
	}
	start.Now = start.Through
	client.probes = nil
	next, err := run(client, start)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"1672", "1603", "1617"}; !reflect.DeepEqual(client.probes, want) {
		t.Fatalf("probed %v after meeting start, want %v", client.probes, want)
	}
	if !reflect.DeepEqual(next.Seen, []string{"1602"}) {
		t.Fatalf("seen = %v, want [1602]", next.Seen)
	}

	// A narrower instant range on the same local days still gets identical
	// portal rows back, so the scraper must trim both endpoints itself.
	start.From = start.From.Add(time.Nanosecond)
	start.Through = start.Through.Add(-time.Nanosecond)
	client.probes = nil
	narrower, err := run(client, start)
	if err != nil || len(narrower.Meetings) != 2 || len(narrower.Seen) != 0 {
		t.Fatalf("narrower result = %+v, error = %v", narrower, err)
	}
	if want := []string{"1603", "1617"}; !reflect.DeepEqual(client.probes, want) {
		t.Fatalf("probed %v after narrowing, want %v", client.probes, want)
	}
}

func TestListingRequiresResultsMarkup(t *testing.T) {
	if _, _, err := parseListing(strings.NewReader("<html><title>Server error</title></html>")); err == nil {
		t.Fatal("accepted an unrelated page as an empty result")
	}
	if rows, _, err := parseListing(strings.NewReader(`<div id="footer-results-message"></div>`)); err != nil || len(rows) != 0 {
		t.Fatalf("empty result = %v, error = %v", rows, err)
	}
}

func TestMalformedRowDoesNotEraseOtherMeetings(t *testing.T) {
	rows, gaps, err := parseListing(strings.NewReader(`<table>
 <tr class="meeting-row" data-meeting-id="7"><td data-sortable-type="mtgName">Board</td></tr>
 <tr class="meeting-row cancelled" data-meeting-id="9"><td data-sortable-type="mtgName">Finance</td><td data-sortable-type="mtgTime" data-sortable-data="1767823200">1/7/2026</td></tr></table>`))
	if err != nil || len(gaps) != 1 || len(rows) != 1 || rows[0].MeetingID != 9 || !rows[0].Cancelled {
		t.Fatalf("rows=%v gaps=%v err=%v", rows, gaps, err)
	}
}
