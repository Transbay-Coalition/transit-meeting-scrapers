package runner

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/sdk/go/directed"
)

func directedChild() error {
	switch filepath.Base(os.Args[0]) {
	case "directed-fixture":
		return directed.Serve(os.Stdin, os.Stdout, func(client *directed.Client, start directed.Start) (directed.Result, error) {
			res, err := client.Get(start.BaseURL + "/list")
			if err != nil || string(res.Body) != "hidden=value" {
				return directed.Result{}, fmt.Errorf("GET got %+v, %v", res, err)
			}
			if _, err := client.PostForm(start.BaseURL+"/query", url.Values{"hidden": {"value"}}); err == nil || err.Error() != "try next path" {
				return directed.Result{}, fmt.Errorf("POST got %v", err)
			}
			res, err = client.Capture(start.BaseURL + "/file")
			if err != nil || res.Capture != "fixture-file" {
				return directed.Result{}, fmt.Errorf("capture got %+v, %v", res, err)
			}
			return directed.Result{Complete: true, Seen: []string{"meeting"}}, nil
		})
	}
	if _, err := directed.ReadFrame(bufio.NewReader(os.Stdin), directed.MaxInputFrame); err != nil {
		return err
	}
	var output string
	switch filepath.Base(os.Args[0]) {
	case "directed-incomplete":
		output = `{"result":{"meetings":[]}}`
	case "directed-twice":
		output = "{\"result\":{\"complete\":true}}\n{\"result\":{\"complete\":true}}"
	case "directed-oversize":
		output = strings.Repeat("x", directed.MaxOutputFrame)
	case "directed-hangs":
		time.Sleep(time.Minute)
	}
	_, err := fmt.Fprintln(os.Stdout, output)
	return err
}

func TestDirectedExchange(t *testing.T) {
	l := site(t, "directed-fixture")
	start := directed.Start{BaseURL: "https://example.org", MaxRequests: 3}
	var calls int
	fetch := func(_ context.Context, request directed.Request) (directed.Response, error) {
		calls++
		if request.ID != calls {
			t.Fatalf("request ID %d, want %d", request.ID, calls)
		}
		switch calls {
		case 1:
			if request.Method != "GET" || request.URL != start.BaseURL+"/list" || request.Capture {
				t.Fatalf("unexpected listing request %+v", request)
			}
			return directed.Response{Body: []byte("hidden=value")}, nil
		case 2:
			if request.Method != "POST" || request.URL != start.BaseURL+"/query" || url.Values(request.Form).Get("hidden") != "value" {
				t.Fatalf("unexpected form request %+v", request)
			}
			return directed.Response{Error: "try next path"}, nil
		case 3:
			if request.Method != "GET" || request.URL != start.BaseURL+"/file" || !request.Capture {
				t.Fatalf("unexpected capture request %+v", request)
			}
			return directed.Response{Capture: "fixture-file"}, nil
		default:
			return directed.Response{}, errors.New("unexpected request")
		}
	}
	got, err := l.RunDirected(t.Context(), "directed-fixture", start, fetch)
	if err != nil || !got.Complete || len(got.Seen) != 1 || got.Seen[0] != "meeting" || calls != 3 {
		t.Fatalf("result %+v, calls %d, error %v", got, calls, err)
	}

	start.MaxRequests = 0
	if _, err := l.RunDirected(t.Context(), "directed-fixture", start, fetch); err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("expected request budget error, got %v", err)
	}
	start.MaxRequests = 3
	fatal := errors.New("host failed")
	_, err = l.RunDirected(t.Context(), "directed-fixture", start, func(context.Context, directed.Request) (directed.Response, error) {
		return directed.Response{}, fatal
	})
	if !errors.Is(err, fatal) {
		t.Fatalf("expected fatal fetch error, got %v", err)
	}
}

func TestDirectedProtocolFailure(t *testing.T) {
	l := site(t, "directed-incomplete", "directed-twice", "directed-oversize", "directed-hangs")
	fetch := func(context.Context, directed.Request) (directed.Response, error) {
		return directed.Response{}, errors.New("unexpected request")
	}
	for name, want := range map[string]string{
		"directed-incomplete": "complete",
		"directed-twice":      "after the directed result",
		"directed-oversize":   "size limit",
	} {
		if _, err := l.RunDirected(t.Context(), name, directed.Start{}, fetch); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", name, err, want)
		}
	}
	l.timeout = 100 * time.Millisecond
	if _, err := l.RunDirected(t.Context(), "directed-hangs", directed.Start{}, fetch); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expected deadline exceeded, got %v", err)
	}
}
