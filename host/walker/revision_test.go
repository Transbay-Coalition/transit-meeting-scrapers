package walker

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
)

func TestMergeRevisionTokens(t *testing.T) {
	const bare = `{"key":"agenda","href":"/a"}`
	const versioned = `{"key":"agenda","href":"/a","change_token":"2"}`
	const other = `{"key":"agenda","href":"/a","change_token":"1"}`
	row := func(file string) string {
		return listingOf(`{"title":"Council","detail":"/event","local_start":"2026-01-28","documents":[` + file + `]}`)
	}
	for _, tc := range []struct {
		name, first, second, detail, attachments string
		conflict                                 bool
	}{
		{"first row", versioned, bare, bare, bare, false},
		{"second row", bare, versioned, bare, bare, false},
		{"detail", bare, bare, versioned, bare, false},
		{"attachments", bare, bare, bare, versioned, false},
		{"row conflict", versioned, other, versioned, bare, true},
		{"detail conflict", versioned, bare, other, bare, true},
		{"attachment conflict", bare, bare, versioned, other, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := walk(t, twoLists(), map[string]string{
				"/upcoming": row(tc.first), "/archive": row(tc.second),
				"/event": `{"version":1,"detail":{"documents":[` + tc.detail + `],"attachments_url":"/items"}}`,
				"/items": `{"version":1,"attachments":[` + tc.attachments + `]}`,
			})
			headers, err := c.Discover(t.Context(), year2026)
			p := problemsOf(t, err)
			if len(headers) != 1 {
				t.Fatalf("headers %v, %v", headers, err)
			}
			m, err := c.Hydrate(t.Context(), headers[0])
			p = append(p, problemsOf(t, err)...)
			if tc.conflict {
				if len(m.Artifacts) != 0 || len(p) != 1 || !strings.Contains(p[0].Detail, "conflicting change tokens") {
					t.Fatalf("%+v, %v", m.Artifacts, p)
				}
			} else if len(p) != 0 || len(m.Artifacts) != 1 || m.Artifacts[0].ChangeToken != "2" {
				t.Fatalf("%+v, %v", m.Artifacts, p)
			}
		})
	}
}

func TestAuditPreservesRevisionEvidence(t *testing.T) {
	c, _ := auditWalk(t, auditLead, map[string]string{
		"/list": listingOf(`{"title":"Council","key":"k","local_start":"2026-03-11T06:00:00","page":"/p","inline_detail":{"documents":[{"key":"a","href":"/a"}]}}`),
		"/p":    `{"version":1,"detail":{"documents":[{"key":"a","href":"/a","change_token":"2"}]}}`,
	})
	rows, err := c.Discover(t.Context(), auditWindow)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	m, err := c.Hydrate(t.Context(), rows[0])
	if p := problemsOf(t, err); len(p) != 1 || !strings.Contains(p[0].Detail, "change token") || len(m.Artifacts) != 1 || m.Artifacts[0].ChangeToken != "2" {
		t.Fatalf("audit returned %+v, %v", m, err)
	}
}

func TestDetailFailureKeepsOnlyTrustedFields(t *testing.T) {
	for _, tc := range []struct {
		name, field        string
		listingOnly, retry bool
	}{
		{"unavailable", "", true, true},
		{"key mismatch", `"key":"different"`, true, false},
		{"source_url", `"source_url":"javascript:void(0)"`, false, false},
		{"attachments_url", `"attachments_url":"https://outside.invalid/"`, false, false},
		{"local_start", `"local_start":"bad date"`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pages := map[string]string{"/list": listingOf(`{"title":"Council","detail":"/7","local_start":"2026-01-28","cancelled":true,"location":"Hall","documents":[{"key":"agenda","href":"/a"}]}`)}
			if tc.field != "" {
				pages["/7"] = fmt.Sprintf(`{"version":1,"detail":{%s,"documents":[{"key":"packet","href":"/p"}]}}`, tc.field)
			}
			c, s := walk(t, town(catalog.Listing{URL: "/list", Body: "Council"}), pages)
			headers, err := c.Discover(t.Context(), year2026)
			if err != nil || len(headers) != 1 {
				t.Fatal(headers, err)
			}
			m, err := c.Hydrate(t.Context(), headers[0])
			p := problemsOf(t, err)
			if len(p) != 1 || p[0].Retryable != tc.retry || (tc.field != "" && !strings.Contains(p[0].Detail, tc.name)) {
				t.Fatalf("problems %+v", p)
			}
			files := artifactURLs(m)
			if m.ListingOnly != tc.listingOnly || m.Status != "cancelled" || m.Location != "Hall" || m.StartUTC != headers[0].StartUTC || files["agenda"] != origin+"/a" ||
				(files["packet"] != "") == tc.listingOnly || len(s.hits) != 2 {
				t.Fatalf("got %+v requests %v", m, s.hits)
			}
		})
	}
}
