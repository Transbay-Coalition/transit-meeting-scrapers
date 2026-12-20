package walker

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/meeting"
)

type redirectedSite struct {
	*scripted
	final map[string]string
}

func (s redirectedSite) FetchPage(ctx context.Context, u string) ([]byte, string, error) {
	s.hits = append(s.hits, u)
	final := s.final[u]
	if final == "" {
		final = u
	}
	return []byte(u), final, ctx.Err()
}

func TestRedirectPageResolution(t *testing.T) {
	site := redirectedSite{
		scripted: &scripted{pages: map[string]string{
			origin + "/archive/index/": `{"version":1,"listing":{"has_next":false,"meetings":[{"title":"Council","local_start":"2026-01-10","detail":"event?id=7","documents":[{"key":"notice","href":"notice.pdf"}]}]}}`,
			origin + "/events/7/":      `{"version":1,"detail":{"documents":[{"key":"agenda","href":"packet.pdf"}],"attachments_url":"downloads"}}`,
			origin + "/downloads/7/":   `{"version":1,"attachments":[{"key":"minutes","href":"minutes.pdf"}]}`,
		}},
		final: map[string]string{
			origin + "/list":                     origin + "/archive/index/",
			origin + "/archive/index/event?id=7": origin + "/events/7/",
			origin + "/events/7/downloads":       "https://EXAMPLE.invalid:443/downloads/7/#files",
		},
	}
	cfg := town(catalog.Listing{URL: "/list", Body: "Council"})
	c, err := New(cfg, site, site, Options{})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := c.Discover(t.Context(), meeting.Window{})
	if err != nil || len(rows) != 1 {
		t.Fatalf("discovery: %+v, %v", rows, err)
	}
	if rows[0].SourceKey != "/archive/index/event?id=7" || DetailPath(rows[0]) != rows[0].SourceKey {
		t.Fatalf("requested identity changed: %+v", rows[0])
	}
	m, err := c.Hydrate(t.Context(), rows[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(m.RawBlob) != origin+"/archive/index/event?id=7" {
		t.Fatalf("response bytes changed: %q", m.RawBlob)
	}
	var urls []string
	for _, doc := range m.Artifacts {
		urls = append(urls, doc.URL)
	}
	if !slices.Equal(urls, []string{origin + "/archive/index/notice.pdf", origin + "/events/7/packet.pdf", origin + "/downloads/7/minutes.pdf"}) {
		t.Fatalf("relative links: %v", urls)
	}
	if !slices.Equal(site.hits, []string{origin + "/list", origin + "/archive/index/event?id=7", origin + "/events/7/downloads"}) {
		t.Fatalf("request addresses: %v", site.hits)
	}
	site.final[origin+"/list"] = "https://unapproved.invalid/archive/index/"
	if _, err := c.Discover(t.Context(), meeting.Window{}); err == nil || !strings.Contains(err.Error(), "outside the approved origin") {
		t.Fatalf("unapproved redirect: %v", err)
	}
}

type responseFetcher func(context.Context, string) ([]byte, error)

func (f responseFetcher) Fetch(ctx context.Context, u string) ([]byte, error) {
	return f(ctx, u)
}

func TestFollowUpCache(t *testing.T) {
	offline := errors.New("offline")
	calls := map[string]int{}
	var large = make([]byte, maxFollowUpBytes+1)
	fetcher := responseFetcher(func(ctx context.Context, u string) ([]byte, error) {
		calls[u]++
		switch u {
		case origin + "/outage":
			return nil, offline
		case origin + "/large":
			return large, nil
		default:
			return []byte(u), nil
		}
	})
	newPass := func() *Adapter {
		return &Adapter{base: &url.URL{Scheme: "https", Host: "example.invalid"}, fetcher: fetcher}
	}
	c := newPass()
	for range 2 {
		for _, path := range []string{"/shared?a=1", "/shared?a=2", "/outage", "/large"} {
			body, _, err := c.followUp(t.Context(), origin+path)
			switch path {
			case "/outage":
				if !errors.Is(err, offline) {
					t.Fatalf("outage: %v", err)
				}
			case "/large":
				if err != nil || len(body) != len(large) {
					t.Fatalf("large response: %d bytes, %v", len(body), err)
				}
			default:
				if err != nil || string(body) != origin+path {
					t.Fatalf("query response: %q, %v", body, err)
				}
			}
		}
	}
	if c.FollowUpUses() != 8 || calls[origin+"/shared?a=1"] != 1 || calls[origin+"/shared?a=2"] != 1 ||
		calls[origin+"/outage"] != 1 || calls[origin+"/large"] != 2 {
		t.Fatalf("logical uses %d, physical calls %v", c.FollowUpUses(), calls)
	}
	if _, _, err := newPass().followUp(t.Context(), origin+"/outage"); !errors.Is(err, offline) || calls[origin+"/outage"] != 2 {
		t.Fatalf("new pass reused a failure: %v, %v", err, calls)
	}
	if body, _, err := c.followUp(t.Context(), "https://EXAMPLE.invalid:443/shared?a=1#other"); err != nil ||
		string(body) != origin+"/shared?a=1" || calls[origin+"/shared?a=1"] != 1 {
		t.Fatalf("equivalent request did not reuse the response: %q, %v, %v", body, err, calls)
	}
	c.followUps.Store(MaxFollowUps)
	if _, _, err := c.followUp(t.Context(), origin+"/shared?a=1"); err == nil {
		t.Fatal("cache hit bypassed the logical traversal limit")
	}
}

func TestFollowUpCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	c := &Adapter{base: &url.URL{Scheme: "https", Host: "example.invalid"}, fetcher: responseFetcher(func(ctx context.Context, _ string) ([]byte, error) {
		calls++
		if calls == 1 {
			cancel()
		}
		return []byte("ok"), ctx.Err()
	})}
	u := origin + "/shared"
	if _, _, err := c.followUp(ctx, u); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled fetch: %v", err)
	}
	if raw, _, err := c.followUp(t.Context(), u); err != nil || string(raw) != "ok" || calls != 2 {
		t.Fatalf("cancellation leaked to later caller: %q, %v, %d calls", raw, err, calls)
	}
	if _, _, err := c.followUp(ctx, u); !errors.Is(err, context.Canceled) || calls != 2 {
		t.Fatalf("canceled cache hit: %v, %d calls", err, calls)
	}
}

func TestSharedAttachmentsPreserveMeetingResults(t *testing.T) {
	for _, failed := range []bool{false, true} {
		name := "success"
		if failed {
			name = "partial"
		}
		t.Run(name, func(t *testing.T) {
			pages := map[string]string{
				"/a": `{"version":1,"detail":{"documents":[{"key":"agenda","href":"/a.pdf"}],"attachments_url":"/shared"}}`,
				"/b": `{"version":1,"detail":{"documents":[{"key":"agenda","href":"/b.pdf"}],"attachments_url":"/shared"}}`,
			}
			if !failed {
				pages["/shared"] = `{"version":1,"attachments":[{"key":"minutes","href":"/minutes.pdf"}]}`
			}
			c, site := walk(t, town(catalog.Listing{URL: "/list", Body: "Council"}), pages)
			for _, path := range []string{"/a", "/b"} {
				m, err := c.Hydrate(t.Context(), meeting.Header{SourceKey: path})
				wantDocs := 2
				if failed {
					wantDocs = 1
					problems := problemsOf(t, err)
					if len(problems) != 1 || problems[0].Scope != origin+"/shared" || !problems[0].Retryable {
						t.Fatalf("%s: expected independently reported attachment gap, got %+v", path, problems)
					}
				} else if err != nil {
					t.Fatal(err)
				}
				if m.SourceKey != path || len(m.Artifacts) != wantDocs || m.Artifacts[0].URL != origin+path+".pdf" {
					t.Fatalf("%s: meeting %s, documents %v", path, m.SourceKey, m.Artifacts)
				}
				if !failed && m.Artifacts[1].URL != origin+"/minutes.pdf" {
					t.Fatalf("%s: shared document URL %s", path, m.Artifacts[1].URL)
				}
			}
			if c.FollowUpUses() != 4 || !slices.Equal(site.hits, []string{origin + "/a", origin + "/shared", origin + "/b"}) {
				t.Fatalf("logical uses %d, physical requests %v", c.FollowUpUses(), site.hits)
			}
		})
	}
}

type followWaitContext struct {
	context.Context
	waiting chan struct{}
}

func (ctx followWaitContext) Done() <-chan struct{} {
	close(ctx.waiting)
	return ctx.Context.Done()
}

func TestFollowUpWaiterCanCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls atomic.Int64
	started := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	c := &Adapter{base: &url.URL{Scheme: "https", Host: "example.invalid"}, fetcher: responseFetcher(func(_ context.Context, _ string) ([]byte, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return []byte("ok"), nil
	})}
	u := origin + "/shared"
	first := make(chan error, 1)
	go func() {
		_, _, err := c.followUp(t.Context(), u)
		first <- err
	}()
	<-started

	second := make(chan error, 1)
	waiter := followWaitContext{Context: ctx, waiting: make(chan struct{})}
	go func() {
		_, _, err := c.followUp(waiter, u)
		second <- err
	}()
	<-waiter.waiting
	cancel()
	if err := <-second; !errors.Is(err, context.Canceled) || calls.Load() != 1 {
		t.Fatalf("canceled waiter: %v, %d calls", err, calls.Load())
	}
	// Release only after the canceled waiter returns.
	release <- struct{}{}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.followUp(t.Context(), u); err != nil || calls.Load() != 1 {
		t.Fatalf("waiter cancellation discarded shared response: %v, %d calls", err, calls.Load())
	}
}
