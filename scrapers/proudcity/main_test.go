package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/emb"
)

// The pages under testdata show what the San Rafael source's fixtures do not:
// the table layout with a time column, several lists on one page, an empty
// list, an event list, a typed agenda and a meeting without files. They are
// trimmed captures of townoffairfaxca.gov, and one San Rafael page edited by
// hand.

// saved is a page under testdata as a parser is given it.
func saved(t *testing.T, name, storage string) *emb.Page {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	page, err := emb.NewPage(body, "https://townoffairfaxca.gov/", "html", map[string]any{"storage": storage})
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func TestTableLayout(t *testing.T) {
	list, err := emb.Call(listing, saved(t, "fairfax-upcoming-table.html", "fairfaxca"))
	if err != nil || len(list.Meetings) != 8 || list.HasNext || len(list.Problems) != 0 {
		t.Fatalf("got %+v, %v", list, err)
	}
	first := list.Meetings[0]
	if first.Title != "Planning Commission Meeting: December 17, 2026" ||
		first.Detail != "https://townoffairfaxca.gov/meetings/planning-commission-meeting-december-17-2026/" ||
		first.Start.Local != "2026-12-17T19:00:00" || // the day from the title, the time from its column
		first.Stamp != "agenda,agenda-packet" {
		t.Errorf("got %+v", first)
	}
	// No labels: no stamp.
	if third := list.Meetings[2]; third.Start.Local != "2027-01-20T18:30:00" || third.Stamp != "" {
		t.Errorf("got %+v", third)
	}
}

func TestTableRowWithoutTime(t *testing.T) {
	list, err := emb.Call(listing, edited(t, "fairfax-upcoming-table.html", "<div>7:00 pm</div>", ""))
	if err != nil || len(list.Meetings) != 8 || list.Meetings[0].Start.Local != "2026-12-17" {
		t.Fatalf("got %+v, %v", list, err)
	}
	// A time the parser cannot read also gives the day.
	list, err = emb.Call(listing, edited(t, "fairfax-upcoming-table.html", "<div>7:00 pm</div>", "<div>TBD</div>"))
	if err != nil || len(list.Meetings) != 8 || len(list.Problems) != 0 || list.Meetings[0].Start.Local != "2026-12-17" {
		t.Fatalf("got %+v, %v", list, err)
	}
}

// The stamp is the set of tabs, whatever order or list they are printed in.
func TestStampIsTheTabSet(t *testing.T) {
	const agenda, packet = `<td><a class='label label-primary' href='https://townoffairfaxca.gov/meetings/planning-commission-meeting-december-17-2026/#tab-agenda'><i aria-hidden='true' class='fa fa-fw fa-file-text'></i>Agenda</a></td>`,
		`<td><a class='label label-primary' href='https://townoffairfaxca.gov/meetings/planning-commission-meeting-december-17-2026/#tab-agenda-packet'><i aria-hidden='true' class='fa fa-fw fa-file-pdf-o'></i>Packet</a></td>`
	for name, page := range map[string]*emb.Page{
		"as saved":   saved(t, "fairfax-upcoming-table.html", "fairfaxca"),
		"reordered":  edited(t, "fairfax-upcoming-table.html", agenda+packet, packet+agenda),
		"repeated":   edited(t, "fairfax-upcoming-table.html", agenda+packet, agenda+packet+agenda),
		"relabelled": edited(t, "fairfax-upcoming-table.html", "</i>Packet</a>", "</i>Agenda packet</a>"),
	} {
		for range 2 {
			list, err := emb.Call(listing, page)
			if err != nil || len(list.Meetings) != 8 || list.Meetings[0].Stamp != "agenda,agenda-packet" {
				t.Errorf("%s: got %+v, %v", name, list, err)
			}
		}
	}
	// The entry layout prints no labels.
	list, err := emb.Call(listing, saved(t, "fairfax-several-lists.html", "fairfaxca"))
	if err != nil || list.Meetings[0].Stamp != "" {
		t.Errorf("got %+v, %v", list, err)
	}
}

// A label that links no tab is a document keyed by its text, and stays out of
// the stamp. Only the site and its own storage folder are downloaded.
func TestLabelLinkingAFile(t *testing.T) {
	const tab = "https://townoffairfaxca.gov/meetings/planning-commission-meeting-december-17-2026/#tab-agenda-packet'"
	for href, external := range map[string]bool{
		"https://townoffairfaxca.gov/meetings/planning-commission-meeting-december-17-2026/packet.pdf": false,
		"https://storage.googleapis.com/proudcity/fairfaxca/2026/12/packet.pdf":                        false,
		"https://storage.googleapis.com/proudcity/sanrafael/2026/12/packet.pdf":                        true,
		"https://files.example.invalid/packet.pdf":                                                     true,
	} {
		list, err := emb.Call(listing, edited(t, "fairfax-upcoming-table.html", tab, href+"'"))
		if err != nil || len(list.Meetings) != 8 || len(list.Problems) != 0 {
			t.Fatalf("%s: got %+v, %v", href, list, err)
		}
		first := list.Meetings[0]
		want := []emb.Document{{Key: "Packet", Href: href, Label: "Packet", External: external}}
		if first.Stamp != "agenda" || !slices.Equal(first.Documents, want) {
			t.Errorf("%s: stamp %q, documents %+v; want %+v", href, first.Stamp, first.Documents, want)
		}
	}
}

// edited is a page under testdata with one part replaced.
func edited(t *testing.T, name, old, replacement string) *emb.Page {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), old) {
		t.Fatalf("%s does not contain %q", name, old)
	}
	page, err := emb.NewPage([]byte(strings.Replace(string(body), old, replacement, 1)), "https://townoffairfaxca.gov/", "html", map[string]any{"storage": "fairfaxca"})
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func TestSeveralLists(t *testing.T) {
	// Coming meetings as entries, an empty list for 2027, then 2026 as a table.
	list, err := emb.Call(listing, saved(t, "fairfax-several-lists.html", "fairfaxca"))
	if err != nil || len(list.Meetings) != 3 || list.HasNext || len(list.Problems) != 0 {
		t.Fatalf("got %+v, %v", list, err)
	}
	var days []string
	for _, m := range list.Meetings {
		days = append(days, m.Start.Local)
	}
	if strings.Join(days, " ") != "2026-12-17T19:00:00 2026-12-17T19:00:00 2026-11-19T19:00:00" {
		t.Errorf("got %v", days)
	}
}

func TestOnlyAnEmptyList(t *testing.T) {
	page, err := emb.NewPage([]byte(`<div class="widget_proud_meeting_teaser_list"><h2 class="proud-widget-title">2027 Meetings</h2>
		<p>Sorry no content could be found.</p></div>`), "https://townoffairfaxca.gov/", "html", nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := emb.Call(listing, page)
	if err != nil || len(list.Meetings) != 0 {
		t.Errorf("got %+v, %v", list, err)
	}
}

func TestBrokenListAmongSeveral(t *testing.T) {
	for name, page := range map[string]*emb.Page{
		// The other two lists still have rows.
		`Meeting list "2027 Meetings" has no rows and no empty state`: edited(t, "fairfax-several-lists.html",
			"<p>Sorry no content could be found.</p>", "<p>Coming soon.</p>"),
		"Expected no pager on a page of 3 meeting lists": edited(t, "fairfax-several-lists.html",
			"</tbody></table></div>", `</tbody></table></div><ul class="pager"><li class="next"><a href="?tlpage=2">Next</a></li></ul>`),
	} {
		list, err := emb.Call(listing, page)
		var changed *emb.StructureError
		if !errors.As(err, &changed) || changed.Message != name {
			t.Errorf("want %q, got %+v, %v", name, list, err)
		}
	}
}

func TestEventListIsNotAMeetingList(t *testing.T) {
	list, err := emb.Call(listing, saved(t, "fairfax-event-list.html", "fairfaxca"))
	var changed *emb.StructureError
	if !errors.As(err, &changed) || !strings.Contains(changed.Message, "Expected a meeting list") {
		t.Errorf("got %+v, %v", list, err)
	}
}

func TestUnreadableEntryIsARowProblem(t *testing.T) {
	list, err := emb.Call(listing, saved(t, "sanrafael-entry-without-year.html", "sanrafael"))
	if err != nil || len(list.Meetings) != 2 || len(list.Problems) != 1 || list.Problems[0].Row != 3 {
		t.Errorf("got %+v, %v", list, err)
	}
}

func TestTypedAgenda(t *testing.T) {
	for storage, external := range map[string]bool{"fairfaxca": false, "sanrafael": true} {
		m, err := emb.Call(detail, saved(t, "fairfax-meeting-agenda-typed.html", storage))
		if err != nil || m.Start.Local != "2026-12-17T19:00:00" || len(m.Documents) != 1 {
			t.Fatalf("got %+v, %v", m, err)
		}
		packet := m.Documents[0]
		if packet.Key != "agenda-packet" || packet.Kind != emb.KindAgenda || packet.External != external ||
			packet.Href != "https://storage.googleapis.com/proudcity/fairfaxca/2026/12/2_12-17-26_pcagenda.dft_-4de78f6a.pdf" {
			t.Errorf("storage %s: got %+v", storage, packet)
		}
	}
}

func TestMeetingWithoutFiles(t *testing.T) {
	m, err := emb.Call(detail, saved(t, "fairfax-meeting-no-files.html", "fairfaxca"))
	if err != nil || m.Start.Local != "2027-01-20T18:30:00" || m.Location != "Fairfax Women’s Club" || len(m.Documents) != 0 {
		t.Errorf("got %+v, %v", m, err)
	}
}
