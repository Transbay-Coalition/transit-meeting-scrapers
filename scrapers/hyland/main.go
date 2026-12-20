package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/directed"
)

type portalClient interface {
	Get(string) (directed.Response, error)
	PostForm(string, url.Values) (directed.Response, error)
	Capture(string) (directed.Response, error)
}

func main() {
	directed.Main(func(client *directed.Client, start directed.Start) (directed.Result, error) {
		return run(client, start)
	})
}

func run(client portalClient, start directed.Start) (directed.Result, error) {
	var result directed.Result
	slug, _ := start.Params["client"].(string)
	root := strings.TrimRight(start.BaseURL, "/") + "/" + slug
	meetingsURL := root + "/Meetings"
	// The host keeps the anti-forgery cookie in its per-run session.
	formPage, err := successful(client.Get(meetingsURL))
	if err != nil {
		return result, fmt.Errorf("fetching meetings form: %w", err)
	}
	token, err := parseVerificationToken(bytes.NewReader(formPage.Body))
	if err != nil {
		return result, err
	}
	pacific, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		return result, err
	}
	form := url.Values{
		verificationTokenName:      {token},
		"Keywords":                 {""},
		"DateRangeOptionID":        {"11"},
		"DateRangeCustomStartDate": {start.From.In(pacific).Format("1/2/2006")},
		"DateRangeCustomEndDate":   {start.Through.In(pacific).Format("1/2/2006")},
	}
	// Parameters arrive as JSON values from the host.
	ids, _ := start.Params["meeting_type_ids"].([]any)
	for _, id := range ids {
		form.Add("MeetingTypeIDs", fmt.Sprint(id))
	}
	listing, err := successful(client.PostForm(meetingsURL, form))
	if err != nil {
		return result, fmt.Errorf("searching meetings: %w", err)
	}
	rows, gaps, err := parseListing(bytes.NewReader(listing.Body))
	if err != nil {
		return result, err
	}
	result.Complete = len(gaps) == 0
	result.Problems = gaps
	for _, row := range rows {
		if row.StartUTC.Before(start.From) || row.StartUTC.After(start.Through) {
			continue
		}
		meeting := fromListing(start.BaseURL, root, row)
		future := row.StartUTC.After(start.Now)
		// Include eligibility to check minutes so crossing the meeting time
		// triggers a probe even when all listing fields remain stable.
		facts, _ := json.Marshal(struct {
			Row    meetingRow
			Future bool
		}{row, future})
		meeting.Evidence = fmt.Sprintf("%x", sha256.Sum256(facts))
		hint := start.Hints[meeting.Key]
		if len(meeting.Problems) == 0 && !hint.CheckedAt.IsZero() && !hint.Due && !hint.Retry && hint.Evidence == meeting.Evidence {
			result.Seen = append(result.Seen, meeting.Key)
			continue
		}
		if !future {
			checkMinutes(client, root, &meeting)
		}
		result.Meetings = append(result.Meetings, meeting)
	}
	return result, nil
}

func fromListing(baseURL, root string, row meetingRow) directed.Meeting {
	key := strconv.Itoa(row.MeetingID)
	meeting := directed.Meeting{
		Key: key, Body: row.Name, BodyKey: row.Name, Title: row.Name,
		Start: row.StartUTC, StartLocal: row.StartLocal, Status: "scheduled",
		URL: root + "/Meetings/ViewMeeting?id=" + key + "&doctype=1",
	}
	if row.Cancelled {
		meeting.Status = "cancelled"
	}
	for _, link := range []struct {
		href, key, kind, title, docType string
	}{
		{row.AgendaHref, "agenda", "agenda", "Agenda", "Agenda"},
		{row.PacketHref, "packet", "staff_report", "Agenda Packet", "AgendaPacket"},
	} {
		if link.href == "" {
			continue
		}
		public := resolve(baseURL, link.href)
		if public == nil || public.Query().Get("meetingId") != key {
			meeting.Problems = append(meeting.Problems, directed.Problem{Scope: link.key, Detail: "invalid document link or meeting ID"})
			continue
		}
		meeting.Documents = append(meeting.Documents, directed.Document{
			Key: link.key, Kind: link.kind, Title: link.title, ContentType: "application/pdf",
			URL:      public.String(),
			FetchURL: viewDocumentURL(root, path.Base(public.Path), link.docType, public.Query().Get("meetingId")),
		})
	}
	return meeting
}

func resolve(baseURL, href string) *url.URL {
	if href == "" {
		return nil
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return nil
	}
	link, err := base.Parse(href)
	if err != nil || link.Host != base.Host || link.Scheme != base.Scheme {
		return nil
	}
	return link
}

func viewDocumentURL(root, filename, docType, key string) string {
	return root + "/Documents/ViewDocument/" + url.PathEscape(filename) +
		"?meetingId=" + url.QueryEscape(key) + "&documentType=" + docType +
		"&itemId=0&publishId=0&isSection=false"
}

func successful(response directed.Response, err error) (directed.Response, error) {
	if err == nil && (response.Status < 200 || response.Status >= 300) {
		err = fmt.Errorf("unexpected HTTP status %d", response.Status)
	}
	return response, err
}

func checkMinutes(client portalClient, root string, meeting *directed.Meeting) {
	fetchURL := viewDocumentURL(root, "minutes.pdf", "Minutes", meeting.Key)
	response, err := successful(client.Capture(fetchURL))
	if err != nil {
		meeting.Problems = append(meeting.Problems, directed.Problem{
			Scope: "minutes", Detail: "probing minutes: " + err.Error(), Retryable: true,
		})
		return
	}
	// A 200 response can contain an HTML error page labeled as a PDF.
	if !bytes.HasPrefix(response.Body, []byte("%PDF")) {
		return
	}
	if response.Capture == "" {
		meeting.Problems = append(meeting.Problems, directed.Problem{
			Scope: "minutes", Detail: "host did not capture the minutes PDF", Retryable: true,
		})
		return
	}
	meeting.Documents = append(meeting.Documents, directed.Document{
		Key: "minutes", Kind: "minutes", Title: "Minutes", ContentType: "application/pdf",
		URL:      root + "/Documents/Downloadfile/minutes.pdf?documentType=2&meetingId=" + meeting.Key,
		FetchURL: fetchURL, Capture: response.Capture,
	})
}
