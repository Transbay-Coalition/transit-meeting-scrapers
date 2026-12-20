package guard

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRepositorySegmentation(t *testing.T) {
	const root = "../.."
	module, err := ModulePath(root)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	if err := goImports(root, func(string, string) { seen++ }); err != nil || seen == 0 {
		t.Fatalf("read %d imports under %s: %v", seen, root, err)
	}
	violations, err := Violations(root, module)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range violations {
		t.Error(v)
	}
}

// testdata/crossing breaks each rule once and holds imports that are allowed.
// Exactly the violations are reported.
func TestViolationsAreFound(t *testing.T) {
	got, err := Violations("testdata/crossing", "example.invalid/repo")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`cmd/tool/main.go imports "example.invalid/repo/scrapers/reaches"`,
		`host/core/core.go imports "example.invalid/repo/scrapers"`,
		`scrapers/reaches/cgo.go imports "C"`,
		`scrapers/reaches/main.go imports "example.invalid/repo/host/walker"`,
		`scrapers/reaches/main.go imports "example.invalid/repo/sdk/go/emb/internal"`,
		`scrapers/reaches/main.go imports "example.invalid/repo/sdk/python"`,
		`scrapers/reaches/main.go imports "github.com/example/dependency"`,
		`scrapers/reaches/main_test.go imports "golang.org/x/net/html"`,
	}
	slices.Sort(got)
	if len(got) != len(want) {
		t.Fatalf("got %d violations, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Errorf("violation %d: got %s, want %s", i, got[i], want[i])
		}
	}
}

// goPrograms returns the Go code blocks of a Markdown file that are whole
// files: the ones with a package clause.
func goPrograms(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var programs []string
	for _, part := range strings.Split(string(data), "```go\n")[1:] {
		block, _, closed := strings.Cut(part, "```\n")
		if !closed {
			t.Fatalf("%s has an unclosed Go block", name)
		}
		if strings.HasPrefix(block, "package ") || strings.Contains(block, "\npackage ") {
			programs = append(programs, block)
		}
	}
	return programs
}

// The SDK's example scrapers and the programs printed in the READMEs are
// written to be copied into scrapers/, so they follow the scraper import
// rule where they are.
func TestExamplesFollowScraperRules(t *testing.T) {
	const root = "../.."
	module, err := ModulePath(root)
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string][]byte{}
	files, err := filepath.Glob(filepath.Join(root, "sdk/go/emb/internal/*/*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if sources[file], err = os.ReadFile(file); err != nil {
			t.Fatal(err)
		}
	}
	examples := len(sources)
	for _, readme := range []string{"README.md", "sdk/go/README.md"} {
		for i, program := range goPrograms(t, filepath.Join(root, readme)) {
			sources[fmt.Sprintf("%s Go program %d", readme, i+1)] = []byte(program)
		}
	}
	// The example scraper, its test, the JSON example and the SDK README's
	// copies of the first two.
	if examples < 3 || len(sources)-examples < 2 {
		t.Fatalf("found %d example files and %d README programs", examples, len(sources)-examples)
	}
	for name, src := range sources {
		violations, err := ScraperViolations(name, src, module)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		for _, v := range violations {
			t.Error(v)
		}
	}
}

func TestScraperViolations(t *testing.T) {
	const src = `package main

import (
	"C"
	"strings"

	"example.invalid/repo/host/walker"
	"example.invalid/repo/sdk/go/emb"
	"github.com/PuerkitoBio/goquery"
)
`
	got, err := ScraperViolations("example.go", []byte(src), "example.invalid/repo")
	want := []string{`example.go imports "C"`, `example.go imports "example.invalid/repo/host/walker"`, `example.go imports "github.com/PuerkitoBio/goquery"`}
	if err != nil || len(got) != len(want) {
		t.Fatalf("got %v, %v", got, err)
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Errorf("violation %d: got %s, want %s", i, got[i], want[i])
		}
	}
	if _, err := ScraperViolations("broken.go", []byte("func main() {"), "example.invalid/repo"); err == nil {
		t.Error("a file that does not parse was accepted")
	}
}
