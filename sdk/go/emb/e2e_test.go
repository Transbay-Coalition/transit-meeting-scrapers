package emb

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// buildScraper compiles one of the scrapers under internal/.
func buildScraper(t *testing.T, name string, flags ...string) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), name)
	args := append(append([]string{"build", "-o", binary}, flags...), "./internal/"+name)
	if out, err := exec.Command("go", args...).CombinedOutput(); err != nil {
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return binary
}

// runScraper starts the scraper as the host does: one request on standard
// input, the page in a file the request names.
func runScraper(t *testing.T, binary, dir, request string, env ...string) result {
	t.Helper()
	in, err := os.Open(filepath.Join(dir, request))
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(binary)
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = dir, in, &stdout, &stderr
	cmd.Env = append(os.Environ(), env...)
	err = cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return result{status: cmd.ProcessState.ExitCode(), stdout: stdout.String(), stderr: stderr.String()}
}

func sameJSON(t *testing.T, got, want []byte) bool {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("output is not one JSON value: %v\n%s", err, got)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(g, w)
}

// Each testdata/SCRAPER/NAME.request.json has the response that example
// scraper must give in NAME.response.json.
func TestExampleScrapers(t *testing.T) {
	for _, scraper := range []string{"example", "jsonexample"} {
		binary := buildScraper(t, scraper)
		dir := filepath.Join("testdata", scraper)
		requests, err := filepath.Glob(filepath.Join(dir, "*.request.json"))
		if err != nil || len(requests) == 0 {
			t.Fatalf("no requests in %s: %v", dir, err)
		}
		for _, request := range requests {
			name := strings.TrimSuffix(filepath.Base(request), ".request.json")
			t.Run(scraper+"/"+name, func(t *testing.T) {
				want, err := os.ReadFile(filepath.Join(dir, name+".response.json"))
				if err != nil {
					t.Fatal(err)
				}
				got := runScraper(t, binary, dir, filepath.Base(request))
				if got.status != 0 || got.stderr != "" {
					t.Fatalf("status %d, stderr %q", got.status, got.stderr)
				}
				if !sameJSON(t, []byte(got.stdout), want) {
					t.Errorf("response differs\n got: %swant: %s", got.stdout, want)
				}
			})
		}
	}
}

func TestRunKeepsStandardOutputClean(t *testing.T) {
	dir := filepath.Join("testdata", "noisy")
	// Built a second time as on a system where Run can only replace os.Stdout.
	for _, build := range []struct {
		name        string
		flags       []string
		descriptors bool
	}{
		{"descriptor moved", nil, movesDescriptor},
		{"os.Stdout only", []string{"-tags", "emb_no_descriptor"}, false},
	} {
		binary := buildScraper(t, "noisy", build.flags...)
		noise := []string{"noise from fmt.Println\n", "noise shaped like a response"}
		env := "EMB_TEST_DESCRIPTOR_NOISE="
		if build.descriptors {
			noise = append(noise, "noise from a writer created before main\n", "noise written to descriptor 1\n")
			env += "1"
		}
		for _, tc := range []struct {
			request string
			status  int
			stdout  string
			stderr  string
		}{
			{"listing.request.json", 0, `{"version":1,"listing":{"meetings":[{"title":"Council","local_start":"","date_label":"","key":"","body":"","detail":"/meetings/1"}],"has_next":false,"next_cursor":"","skipped":0}}` + "\n", ""},
			{"structure_error.request.json", 0, `{"version":1,"structure_error":"Missing table.meetings"}` + "\n", ""},
			{"error.request.json", 1, "", "emb: detail failed for another reason\n"},
			{"panic.request.json", 2, "", "index out of range"},
			{"page.html", 1, "", "emb: reading the request"},
		} {
			got := runScraper(t, binary, dir, tc.request, env)
			if got.status != tc.status || got.stdout != tc.stdout || !strings.Contains(got.stderr, tc.stderr) {
				t.Errorf("%s, %s: got status %d, stdout %q, stderr %q", build.name, tc.request, got.status, got.stdout, got.stderr)
			}
			for _, line := range noise {
				if tc.request != "page.html" && !strings.Contains(got.stderr, line) {
					t.Errorf("%s, %s: stderr lacks %q: %q", build.name, tc.request, line, got.stderr)
				}
			}
		}
		if got := runScraper(t, binary, dir, "panic.request.json", env); !strings.Contains(got.stderr, "main.attachments(") {
			t.Errorf("%s: a panic does not name the scraper's code: %s", build.name, got.stderr)
		}
	}
}

// The complete scrapers in the README are the example scrapers the tests run.
func TestReadmeExamples(t *testing.T) {
	readme, err := os.ReadFile(filepath.Join("..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	var blocks []string
	for _, part := range strings.Split(string(readme), "```go\n")[1:] {
		block, _, closed := strings.Cut(part, "```\n")
		if !closed {
			t.Fatal("README.md has an unclosed Go block")
		}
		blocks = append(blocks, block)
	}
	source := func(scraper, file string) string {
		data, err := os.ReadFile(filepath.Join("internal", scraper, file))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if len(blocks) == 0 || blocks[0] != source("example", "main.go") {
		t.Error("the first Go block of README.md differs from internal/example/main.go")
	}
	foundJSON, foundTest := false, false
	for _, block := range blocks {
		if strings.Contains(block, "emb.CursorListing(") {
			foundJSON = strings.HasSuffix(source("jsonexample", "main.go"), "\n\n"+block)
		}
		if strings.Contains(block, "emb.NewPage(") {
			foundTest = block == source("example", "main_test.go")
		}
		// A scraper may import only the standard library and emb, so an
		// example must not need goquery by name.
		if strings.Contains(block, "goquery") {
			t.Errorf("a Go block of README.md names goquery:\n%s", block)
		}
	}
	if !foundJSON {
		t.Error("the JSON example of README.md differs from the end of internal/jsonexample/main.go")
	}
	if !foundTest {
		t.Error("the test example of README.md differs from internal/example/main_test.go")
	}
}
