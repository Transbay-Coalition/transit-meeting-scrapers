package walker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
)

func TestInvalidInventory(t *testing.T) {
	dir := t.TempDir()
	for _, data := range []string{
		"pages: {}\nheaders: {}",
		"pages: {}\n---\npages: {}",
		"pages: null",
		"pages: {'': file}",
		"pages: {/a: ../escape}",
		"pages: {/a: one, /a: two}",
	} {
		if err := os.WriteFile(filepath.Join(dir, "inventory.yaml"), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadInventory(dir); err == nil {
			t.Errorf("accepted %s", data)
		}
	}
}

// inspect -expect drafts a problem for each row that breaks the meeting-page
// rule, as for each unreadable row. Each problem a walk of the page reports is
// matched by a drafted entry, as fixtures.yaml matches them, so the draft is
// what replay would otherwise list as unexpected.
func TestInspectDraftsMeetingPageProblems(t *testing.T) {
	noPage := strings.Replace(inlineWithPage(`""`), `"page":"",`, ``, 1)
	for name, tc := range map[string]struct {
		rows     []string // the second breaks the rule, the first does not
		declared bool
	}{
		"a row with no page":                             {[]string{linked("/m/1", "2026-12-17"), noPage}, false},
		"a row with a page on a no_meeting_page listing": {[]string{strings.Replace(noPage, `"key":"/v1/Events/7"`, `"key":"other"`, 1), inlineWithPage(`"/v1/Events/7"`)}, true},
	} {
		body := `{"version":1,"listing":{"has_next":false,"meetings":[` + strings.Join(tc.rows, ",") + `],
			"problems":[{"row":4,"detail":"Missing a[href]"}]}}`
		c, _ := walk(t, town(catalog.Listing{URL: "/list", Body: "Council", NoMeetingPage: tc.declared}), map[string]string{"/list": body})
		_, err := c.Discover(t.Context(), year2026)
		reported := problemsOf(t, err)
		target, err := c.SelectFixture(FixtureSelection{Listing: 0, Page: -1})
		if err != nil {
			t.Fatal(err)
		}
		draft, err := c.InspectFixture(t.Context(), target, "list.json", []byte(origin+"/list"), true)
		if err != nil {
			t.Fatal(err)
		}
		var drafted struct {
			Problems []struct {
				Scope  string `yaml:"scope"`
				Detail string `yaml:"detail"`
			} `yaml:"problems"`
		}
		if err := yaml.Unmarshal(draft, &drafted); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, draft)
		}
		// The unreadable row and the row that breaks the rule.
		if len(reported) != 2 || len(drafted.Problems) != 2 {
			t.Fatalf("%s: reported %+v, drafted %+v", name, reported, drafted.Problems)
		}
		for _, p := range reported {
			found := false
			for _, d := range drafted.Problems {
				found = found || (strings.Contains(p.Scope, d.Scope) && strings.Contains(p.Detail, d.Detail))
			}
			if !found {
				t.Errorf("%s: no drafted entry matches the reported problem %s: %s\n%s", name, p.Scope, p.Detail, draft)
			}
		}
	}
}
