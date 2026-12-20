package walker

import (
	"errors"
	"strings"
	"testing"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

func TestParserProtocol(t *testing.T) {
	for _, tc := range []struct{ parser, data string }{
		{"listing", `{"version":1,"listing":{"meetings":[],"has_next":false}}`},
		{"listing", `{"version":1,"listing":{"meetings":[],"skipped":3,"has_next":true}}`},
		{"detail", `{"version":1,"detail":{"documents":[]}}`},
		{"attachments", `{"version":1,"attachments":[]}`},
		// An optional string sent empty reads as absent.
		{"listing", `{"version":1,"structure_error":"","listing":{"meetings":[],"has_next":false,"next_cursor":""}}`},
		{"detail", `{"version":1,"detail":{"documents":[],"key":"","title":"","local_start":"","attachments_url":""}}`},
		{"listing", `{"version":1,"listing":{"meetings":[{"title":"A","detail":"/a"}],"has_next":false,"problems":[{"row":2,"detail":"Missing a[href]"}]}}`},
		{"listing", `{"version":1,"listing":{"meetings":[],"skipped":1,"has_next":false,"problems":[{"row":2,"detail":"Missing a[href]"}]}}`},
		{"listing", `{"version":1,"listing":{"meetings":[{"title":"A","detail":"/a","documents":[{"key":"agenda","href":"/a.pdf"}]}],"has_next":false}}`},
	} {
		if _, err := decode(tc.parser, []byte(tc.data)); err != nil {
			t.Errorf("valid empty %s: %v", tc.parser, err)
		}
	}
	for _, tc := range []struct{ parser, data string }{
		{"listing", `not JSON`},
		{"listing", `{"version":2,"listing":{"meetings":[],"has_next":false}}`},
		{"listing", `{"version":1,"listing":{"meetings":[]}}`},
		{"listing", `{"version":1,"listing":{"has_next":false}}`},
		{"listing", `{"version":1,"listing":{"meetings":[],"has_next":true}}`},
		{"detail", `{"version":1,"detail":{}}`},
		{"detail", `{"version":1,"listing":{"meetings":[],"has_next":false}}`},
		{"detail", `{"version":1,"detail":{"documents":[]}} {}`},
		{"attachments", `{"version":1,"attachments":null}`},
		{"detail", `{"version":1,"detail":{"documents":[]},"attachments":[]}`},
		// A field the contract does not define is a typo, not an absent value.
		{"listing", `{"version":1,"listing":{"meetings":[],"has_next":false},"warnings":[]}`},
		{"listing", `{"version":1,"listing":{"meetings":[],"has_next":false,"nextCursor":"7"}}`},
		{"listing", `{"version":1,"listing":{"meetings":[{"title":"A","detail":"/a","start":"2026-01-01"}],"has_next":false}}`},
		{"detail", `{"version":1,"detail":{"documents":[{"key":"a","href":"/a","url":"/a"}]}}`},
		{"detail", `{"version":1,"detail":{"documents":[],"canceled":true}}`},
		{"attachments", `{"version":1,"attachments":[{"key":"a","href":"/a","type":"agenda"}]}`},
		// A field name is matched exactly, capitals included.
		{"listing", `{"Version":1,"listing":{"meetings":[],"has_next":false}}`},
		{"listing", `{"version":1,"Listing":{"meetings":[],"has_next":false}}`},
		{"listing", `{"version":1,"listing":{"meetings":[],"Has_Next":false,"has_next":false}}`},
		{"listing", `{"version":1,"listing":{"meetings":[],"has_next":false,"Next_Cursor":""}}`},
		{"listing", `{"version":1,"listing":{"meetings":[{"title":"A","detail":"/a","Local_Start":"2026-01-01"}],"has_next":false}}`},
		{"listing", `{"version":1,"listing":{"meetings":[{"title":"A","detail":"/a","documents":[{"key":"a","href":"/a","Kind":"agenda"}]}],"has_next":false}}`},
		{"listing", `{"version":1,"listing":{"meetings":[{"title":"A","key":"a","inline_detail":{"documents":[],"Cancelled":true}}],"has_next":false}}`},
		{"listing", `{"version":1,"listing":{"meetings":[{"title":"A","detail":"/a"}],"has_next":false,"problems":[{"row":1,"Detail":"x","detail":"x"}]}}`},
		{"detail", `{"version":1,"detail":{"Documents":[]}}`},
		{"detail", `{"version":1,"detail":{"documents":[],"TITLE":"Council"}}`},
		{"attachments", `{"version":1,"attachments":[{"key":"a","Href":"/b","href":"/a"}]}`},
		{"attachments", `{"version":1,"Attachments":[]}`},
		// null is never a value.
		{"detail", `{"version":1,"detail":{"documents":[],"title":null}}`},
		{"listing", `{"version":1,"listing":{"meetings":[],"has_next":false,"next_cursor":null}}`},
		{"listing", `{"version":1,"listing":{"meetings":[{"title":"A","detail":"/a","inline_detail":null}],"has_next":false}}`},
		{"listing", `{"version":1,"structure_error":null,"listing":{"meetings":[],"has_next":false}}`},
		{"attachments", `{"version":1,"attachments":[null]}`},
		// skipped is a count.
		{"listing", `{"version":1,"listing":{"meetings":[],"has_next":false,"skipped":-1}}`},
		{"listing", `{"version":1,"listing":{"meetings":[],"has_next":false,"skipped":1.5}}`},
		{"listing", `{"version":1,"listing":{"meetings":[],"has_next":false,"skipped":"3"}}`},
		// A problem names a row, counted from 1, and says what is wrong.
		{"listing", `{"version":1,"listing":{"meetings":[{"title":"A","detail":"/a"}],"has_next":false,"problems":[{"row":0,"detail":"x"}]}}`},
		{"listing", `{"version":1,"listing":{"meetings":[{"title":"A","detail":"/a"}],"has_next":false,"problems":[{"row":1,"detail":" "}]}}`},
		{"listing", `{"version":1,"listing":{"meetings":[{"title":"A","detail":"/a"}],"has_next":false,"problems":[{"row":1}]}}`},
		{"listing", `{"version":1,"listing":{"meetings":[{"title":"A","detail":"/a"}],"has_next":false,"problems":["row 1"]}}`},
	} {
		if _, err := decode(tc.parser, []byte(tc.data)); err == nil {
			t.Errorf("accepted invalid %s output %s", tc.parser, tc.data)
		}
	}
	// The finding names the field and how it is spelt.
	_, err := decode("listing", []byte(`{"version":1,"listing":{"meetings":[{"title":"A","detail":"/a","Local_Start":"2026-01-01"}],"has_next":false}}`))
	if err == nil || !strings.Contains(err.Error(), `unknown field response.listing.meetings[0].Local_Start`) || !strings.Contains(err.Error(), `"local_start"`) {
		t.Errorf("a field in the wrong case: %v", err)
	}
	if _, err = decode("detail", []byte(`{"version":1,"detail":{"documents":[],"canceled":true}}`)); err == nil || !strings.Contains(err.Error(), "unknown field response.detail.canceled") {
		t.Errorf("an unknown field: %v", err)
	}
	for _, data := range []string{
		`{"version":1,"structure_error":"missing view"}`,
		`{"version":1,"listing":{"meetings":[],"has_next":true}}`,
		// Every row failed: the page changed, not one row.
		`{"version":1,"listing":{"meetings":[],"has_next":false,"problems":[{"row":1,"detail":"Missing a[href]"}]}}`,
	} {
		if _, err := decode("listing", []byte(data)); !errors.Is(err, meeting.ErrListStructureMissing) {
			t.Errorf("%s: want a structure error, got %v", data, err)
		}
	}
}

// A saved page counts each row that breaks what its listing states about
// meeting pages, with the rows the parser could not read, as a walk reports
// them.
func TestCountListingAppliesTheMeetingPageRule(t *testing.T) {
	noPage := strings.Replace(inlineWithPage(`""`), `"page":"",`, ``, 1)
	unreadable := `"problems":[{"row":2,"detail":"Missing a[href]"}]`
	for name, tc := range map[string]struct {
		rows     []string
		declared bool
		problems string // the parser's own, as listing JSON
		want     int
	}{
		"no page, undeclared":      {[]string{noPage}, false, "", 1},
		"no page, declared":        {[]string{noPage}, true, "", 0},
		"page, undeclared":         {[]string{inlineWithPage(`"/v1/Events/7"`)}, false, "", 0},
		"page, declared":           {[]string{inlineWithPage(`"/v1/Events/7"`)}, true, "", 1},
		"detail, declared":         {[]string{linked("/m/1", "2026-12-17")}, true, "", 1},
		"detail, undeclared":       {[]string{linked("/m/1", "2026-12-17")}, false, "", 0},
		"two rows, one breaks it":  {[]string{inlineWithPage(`"/v1/Events/7"`), noPage}, false, "", 1},
		"two rows, both break it":  {[]string{noPage, noPage}, false, "", 2},
		"with an unreadable row":   {[]string{noPage}, false, unreadable, 2},
		"only an unreadable row":   {[]string{linked("/m/1", "2026-12-17")}, false, unreadable, 1},
		"declared and unreadable":  {[]string{noPage}, true, unreadable, 1},
		"a page that names a page": {[]string{inlineWithPage(`"/v1/Events/7"`)}, false, unreadable, 1},
	} {
		body := `{"version":1,"listing":{"has_next":false,"meetings":[` + strings.Join(tc.rows, ",") + `]`
		if tc.problems != "" {
			body += "," + tc.problems
		}
		body += `}}`
		c, _ := walk(t, town(catalog.Listing{URL: "/list", Body: "Council", NoMeetingPage: tc.declared}), map[string]string{"": body})
		got, err := c.CountListing(t.Context(), "listing", []byte("saved"))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got.Meetings != len(tc.rows) || got.Problems != tc.want {
			t.Errorf("%s: counted %+v, want %d rows and %d problems", name, got, len(tc.rows), tc.want)
		}
	}
}
