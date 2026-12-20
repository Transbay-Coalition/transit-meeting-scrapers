package walker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/listwalk"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

// generated is a site with a page at every URL. The parser's response is
// computed from the URL, and fetches are counted.
type generated struct {
	respond func(u *url.URL) string
	fetched atomic.Int64
}

func (g *generated) Fetch(_ context.Context, u string) ([]byte, error) {
	g.fetched.Add(1)
	return []byte(u), nil
}

func (g *generated) Run(_ context.Context, _ string, request []byte) ([]byte, error) {
	var req struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(request, &req); err != nil {
		return nil, err
	}
	u, err := url.Parse(req.URL)
	if err != nil {
		return nil, err
	}
	return []byte(g.respond(u)), nil
}

func generate(t *testing.T, listing catalog.Listing, respond func(u *url.URL) string) (*Adapter, *generated) {
	t.Helper()
	g := &generated{respond: respond}
	c, err := New(town(listing), g, g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return c, g
}

// An archive that never ends stops at the page limit, loudly, with the rows
// it did read.
func TestListingPageLimit(t *testing.T) {
	c, g := generate(t, catalog.Listing{URL: "/list?page={page}", Body: "Council"}, func(u *url.URL) string {
		n, _ := strconv.Atoi(u.Query().Get("page"))
		day := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, 7*n).Format(time.DateOnly)
		return fmt.Sprintf(`{"version":1,"listing":{"has_next":true,"meetings":[{"title":"Council","detail":"/m/%d","local_start":%q}]}}`, n, day)
	})
	// A window this long has a span-derived budget far above the limit.
	rows, err := c.Discover(t.Context(), meeting.IncrementalWindow(time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC)))
	problems := problemsOf(t, err)
	if len(rows) != MaxListingPages || g.fetched.Load() != MaxListingPages {
		t.Errorf("read %d rows with %d requests, want %d of each", len(rows), g.fetched.Load(), MaxListingPages)
	}
	if len(problems) != 1 || !problems[0].Retryable || !strings.Contains(problems[0].Detail, fmt.Sprintf("listing page limit %d", MaxListingPages)) {
		t.Errorf("problems %+v", problems)
	}

	// With nothing read, the limit is the pass's error.
	c, _ = generate(t, catalog.Listing{URL: "/list?page={page}", Body: "Council"}, func(*url.URL) string {
		return `{"version":1,"listing":{"has_next":true,"meetings":[],"skipped":3}}`
	})
	rows, err = c.Discover(t.Context(), meeting.IncrementalWindow(time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC)))
	if !errors.Is(err, listwalk.ErrPageCap) || len(rows) != 0 {
		t.Errorf("rows %d, err %v", len(rows), err)
	}
}

func TestMeetingLimit(t *testing.T) {
	const extra = 7
	c, _ := generate(t, catalog.Listing{URL: "/list", Body: "Council"}, func(*url.URL) string {
		var rows []string
		for i := range MaxMeetings + extra {
			rows = append(rows, fmt.Sprintf(`{"title":"Council","detail":"/m/%d","local_start":"2026-03-03"}`, i))
		}
		return `{"version":1,"listing":{"has_next":false,"meetings":[` + strings.Join(rows, ",") + `]}}`
	})
	rows, err := c.Discover(t.Context(), meeting.Window{})
	problems := problemsOf(t, err)
	if len(rows) != MaxMeetings || len(problems) != 1 || !problems[0].Retryable ||
		!strings.Contains(problems[0].Detail, fmt.Sprintf("meeting limit %d reached, skipped %d meetings", MaxMeetings, extra)) {
		t.Errorf("%d rows, problems %+v", len(rows), problems)
	}
}

func TestDocumentLimit(t *testing.T) {
	const extra = 3
	c, _ := generate(t, catalog.Listing{URL: "/list", Body: "Council"}, func(u *url.URL) string {
		var docs []string
		for i := range MaxDocuments + extra {
			docs = append(docs, fmt.Sprintf(`{"key":"d%d","href":"/files/%d.pdf"}`, i, i))
		}
		return `{"version":1,"detail":{"documents":[` + strings.Join(docs, ",") + `]}}`
	})
	m, err := c.Hydrate(t.Context(), meeting.Header{SourceKey: "/m/1"})
	problems := problemsOf(t, err)
	if len(m.Artifacts) != MaxDocuments || len(problems) != 1 || problems[0].Scope != "/m/1" || problems[0].Retryable ||
		!strings.Contains(problems[0].Detail, fmt.Sprintf("document limit %d reached, dropped %d documents", MaxDocuments, extra)) {
		t.Errorf("%d artifacts, problems %+v", len(m.Artifacts), problems)
	}
}

// Detail and attachments pages share one budget per pass.
func TestFollowUpLimit(t *testing.T) {
	c, g := generate(t, catalog.Listing{URL: "/list", Body: "Council"}, func(u *url.URL) string {
		if strings.HasSuffix(u.Path, "/files") {
			return `{"version":1,"attachments":[]}`
		}
		return `{"version":1,"detail":{"documents":[],"attachments_url":"` + u.Path + `/files"}}`
	})
	for i := range MaxFollowUps / 2 {
		if _, err := c.Hydrate(t.Context(), meeting.Header{SourceKey: fmt.Sprintf("/m/%d", i)}); err != nil {
			t.Fatalf("meeting %d: %v", i, err)
		}
	}
	m, err := c.Hydrate(t.Context(), meeting.Header{SourceKey: "/m/over"})
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("follow-up page limit %d", MaxFollowUps)) || m.SourceKey != "" {
		t.Errorf("hydrate past the limit: %+v, %v", m.Header, err)
	}
	if g.fetched.Load() != MaxFollowUps {
		t.Errorf("%d requests, want %d", g.fetched.Load(), MaxFollowUps)
	}

	// The limit falling between a detail page and its attachments page
	// leaves a usable meeting and a gap.
	c, _ = generate(t, catalog.Listing{URL: "/list", Body: "Council"}, g.respond)
	c.followUps.Store(MaxFollowUps - 1)
	m, err = c.Hydrate(t.Context(), meeting.Header{SourceKey: "/m/last"})
	problems := problemsOf(t, err)
	if m.SourceKey != "/m/last" || len(problems) != 1 || problems[0].Scope != origin+"/m/last/files" || !strings.Contains(problems[0].Detail, "follow-up page limit") {
		t.Errorf("%+v, problems %+v", m.Header, problems)
	}
}
