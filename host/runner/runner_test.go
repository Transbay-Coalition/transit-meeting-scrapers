package runner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The test binary doubles as the scraper process. The runner passes no
// environment, so the behaviour is chosen by the name it is started under.
func TestMain(m *testing.M) {
	switch filepath.Base(os.Args[0]) {
	case "directed-fixture", "directed-incomplete", "directed-twice", "directed-oversize", "directed-hangs":
		if err := directedChild(); err != nil {
			os.Stderr.WriteString(err.Error())
			os.Exit(1)
		}
	case "report":
		stdin, _ := io.ReadAll(os.Stdin)
		cwd, _ := os.Getwd()
		entries, _ := os.ReadDir(cwd)
		json.NewEncoder(os.Stdout).Encode(report{Args: os.Args[1:], Dir: cwd, Entries: len(entries), Env: os.Environ(), Stdin: string(stdin)})
	case "fail":
		os.Stderr.WriteString("Traceback: missing table\n")
		os.Exit(3)
	case "flood":
		os.Stdout.Write(make([]byte, MaxStdout+1))
	case "exact":
		os.Stdout.Write(make([]byte, MaxStdout))
		os.Stderr.Write(make([]byte, MaxStderr))
	case "noisy":
		os.Stderr.Write(make([]byte, MaxStderr+1))
		os.Stdout.WriteString("{}")
	case "hang":
		time.Sleep(time.Minute)
	default:
		os.Exit(m.Run())
	}
	os.Exit(0)
}

type report struct {
	Args    []string
	Dir     string
	Entries int
	Env     []string
	Stdin   string
}

// site lays out a root with the named Go scrapers built as stubs.
func site(t *testing.T, scrapers ...string) Local {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root, bin := t.TempDir(), t.TempDir()
	for _, name := range scrapers {
		dir := filepath.Join(root, "scrapers", name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(self, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	return Local{Root: root, BinDir: bin}
}

func TestExecutableScraper(t *testing.T) {
	t.Setenv("SCRAPER_TEST_CANARY", "inherited")
	l := site(t, "report")
	out, err := l.Run(t.Context(), "report", []byte(`{"version":1}`))
	if err != nil {
		t.Fatal(err)
	}
	var got report
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if len(got.Args) != 0 || got.Stdin != `{"version":1}` {
		t.Errorf("args %q, stdin %q", got.Args, got.Stdin)
	}
	if len(got.Env) != 0 {
		t.Errorf("a Go scraper must start with an empty environment, got %q", got.Env)
	}
	here, _ := os.Getwd()
	if got.Dir == "" || got.Dir == here || got.Entries != 0 {
		t.Errorf("working directory %q with %d entries, want a new empty one", got.Dir, got.Entries)
	}
	if _, err := os.Stat(got.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("working directory %s was left behind: %v", got.Dir, err)
	}
	again, err := l.Run(t.Context(), "report", nil)
	var second report
	if err != nil || json.Unmarshal(again, &second) != nil || second.Dir == got.Dir {
		t.Errorf("second call reused the working directory %q: %v", second.Dir, err)
	}
}

// Scratch moves each call's working directory, and it is still removed.
func TestScratchDirectory(t *testing.T) {
	l := site(t, "report")
	scratch, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l.Scratch = scratch
	out, err := l.Run(t.Context(), "report", nil)
	var got report
	if err != nil || json.Unmarshal(out, &got) != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if filepath.Dir(got.Dir) != scratch || got.Entries != 0 {
		t.Errorf("working directory %q, want a new empty one in %s", got.Dir, scratch)
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Errorf("left %v in the scratch directory: %v", entries, err)
	}
}

func TestPythonScraper(t *testing.T) {
	t.Setenv("HOME", "/home/example")
	l := site(t, "report")
	dir := filepath.Join(l.Root, "scrapers", "council")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "parser.py"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Run(t.Context(), "council", nil); err == nil || !strings.Contains(err.Error(), "no interpreter") {
		t.Fatalf("ran a Python scraper without an interpreter: %v", err)
	}
	// The stub stands in for the interpreter and reports how it was started.
	l.Python = filepath.Join(l.BinDir, "report")
	out, err := l.Run(t.Context(), "council", []byte("request"))
	if err != nil {
		t.Fatal(err)
	}
	var got report
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	root, _ := filepath.Abs(l.Root)
	want := []string{filepath.Join(root, "sdk", "python", "runner.py"), filepath.Join(root, "scrapers", "council", "parser.py")}
	if !reflect.DeepEqual(got.Args, want) || got.Stdin != "request" {
		t.Errorf("args %q, want %q", got.Args, want)
	}
	if !reflect.DeepEqual(got.Env, []string{"PYTHONDONTWRITEBYTECODE=1"}) {
		t.Errorf("environment %q", got.Env)
	}
}

func TestRuntimeFollowsFiles(t *testing.T) {
	l := site(t, "report", "unbuilt")
	if err := os.Remove(filepath.Join(l.BinDir, "unbuilt")); err != nil {
		t.Fatal(err)
	}
	both := filepath.Join(l.Root, "scrapers", "report", "parser.py")
	if err := os.MkdirAll(filepath.Join(l.Root, "scrapers", "empty"), 0755); err != nil {
		t.Fatal(err)
	}
	for scraper, problem := range map[string]string{
		"empty":       "exactly one",
		"absent":      "exactly one",
		"unbuilt":     "not built",
		"../report":   "invalid scraper name",
		"a/b":         "invalid scraper name",
		"":            "invalid scraper name",
		".":           "invalid scraper name",
		"/bin/sh":     "invalid scraper name",
		"report/../x": "invalid scraper name",
	} {
		if _, err := l.Run(t.Context(), scraper, nil); err == nil || !strings.Contains(err.Error(), problem) {
			t.Errorf("%q: want %q, got %v", scraper, problem, err)
		}
	}
	if err := os.WriteFile(both, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Run(t.Context(), "report", nil); err == nil || !strings.Contains(err.Error(), "exactly one") {
		t.Errorf("ran a scraper with both parser.py and main.go: %v", err)
	}
}

func TestFailuresAndLimits(t *testing.T) {
	l := site(t, "fail", "flood", "noisy", "exact", "hang")
	_, err := l.Run(t.Context(), "fail", nil)
	if err == nil || !strings.Contains(err.Error(), "exit status 3") || !strings.Contains(err.Error(), "Traceback: missing table") {
		t.Errorf("non-zero exit lost its status or stderr: %v", err)
	}
	if _, err := l.Run(t.Context(), "flood", nil); err == nil || !strings.Contains(err.Error(), "stdout") {
		t.Errorf("accepted oversized stdout: %v", err)
	}
	if _, err := l.Run(t.Context(), "noisy", nil); err == nil || !strings.Contains(err.Error(), "stderr") {
		t.Errorf("accepted oversized stderr: %v", err)
	}
	if out, err := l.Run(t.Context(), "exact", nil); err != nil || len(out) != MaxStdout {
		t.Errorf("output exactly at the limits: %d bytes, %v", len(out), err)
	}

	l.timeout = 200 * time.Millisecond
	start := time.Now()
	_, err = l.Run(t.Context(), "hang", nil)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "no response") || time.Since(start) > 10*time.Second {
		t.Errorf("deadline not enforced: %v after %s", err, time.Since(start))
	}

	l.timeout = 0
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(200*time.Millisecond, cancel)
	if _, err = l.Run(ctx, "hang", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("caller's cancellation: %v", err)
	}
}

func TestFindPython(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SCRAPER_PYTHON", "")
	if _, err := FindPython(root); err == nil || !strings.Contains(err.Error(), "make setup") {
		t.Fatalf("a missing environment must say how to create it: %v", err)
	}
	venv := filepath.Join(root, "sdk", "python", ".venv", "bin")
	if err := os.MkdirAll(venv, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(venv, "python"), nil, 0755); err != nil {
		t.Fatal(err)
	}
	if got, err := FindPython(root); err != nil || got != filepath.Join(venv, "python") {
		t.Fatalf("default environment: %q, %v", got, err)
	}
	other := filepath.Join(root, "python3")
	t.Setenv("SCRAPER_PYTHON", other)
	if _, err := FindPython(root); err == nil {
		t.Fatal("accepted a SCRAPER_PYTHON that does not exist")
	}
	if err := os.WriteFile(other, nil, 0755); err != nil {
		t.Fatal(err)
	}
	if got, err := FindPython(root); err != nil || got != other {
		t.Fatalf("SCRAPER_PYTHON: %q, %v", got, err)
	}
}

// Build and Local together: a Go scraper compiled on demand answers a request.
func TestBuildGoScraper(t *testing.T) {
	root, bin := t.TempDir(), filepath.Join(t.TempDir(), "bin")
	files := map[string]string{
		"go.mod": "module example.invalid/scrapers\n\ngo 1.21\n",
		"scrapers/echo/main.go": `package main

import (
	"io"
	"os"
)

func main() {
	os.Stdout.WriteString("echo:")
	io.Copy(os.Stdout, os.Stdin)
}
`,
		"scrapers/broken/main.go": "package main\n\nfunc main() { undefined() }\n",
	}
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := Build(t.Context(), root, bin, "echo"); err != nil {
		t.Fatal(err)
	}
	out, err := Local{Root: root, BinDir: bin}.Run(t.Context(), "echo", []byte("request"))
	if err != nil || string(out) != "echo:request" {
		t.Fatalf("built scraper answered %q, %v", out, err)
	}
	if err := Build(t.Context(), root, bin, "broken"); err == nil || !strings.Contains(err.Error(), "undefined") {
		t.Errorf("a compile error must be reported with the compiler's output: %v", err)
	}
	if err := Build(t.Context(), root, bin, "../echo"); err == nil {
		t.Error("built a path outside scrapers/")
	}

	// "" is the current directory, as before.
	t.Chdir(root)
	if err := Build(t.Context(), "", filepath.Join(t.TempDir(), "bin"), "echo"); err != nil {
		t.Fatal(err)
	}

	// With only the module at hand, a scraper is built by its import path
	// in the current directory's module.
	moduleBin := filepath.Join(t.TempDir(), "bin")
	if err := Build(t.Context(), "example.invalid/scrapers", moduleBin, "echo"); err != nil {
		t.Fatal(err)
	}
	out, err = Local{Root: root, BinDir: moduleBin}.Run(t.Context(), "echo", []byte("request"))
	if err != nil || string(out) != "echo:request" {
		t.Fatalf("scraper built by import path answered %q, %v", out, err)
	}
	if err := Build(t.Context(), "example.invalid/scrapers", moduleBin, "broken"); err == nil || !strings.Contains(err.Error(), "example.invalid/scrapers/scrapers/broken") {
		t.Errorf("a compile error must name the package: %v", err)
	}
	for _, bad := range []string{"./missing", "/missing/checkout", "example.invalid/../scrapers"} {
		if err := Build(t.Context(), bad, moduleBin, "echo"); err == nil || !strings.Contains(err.Error(), "neither a directory nor a module path") {
			t.Errorf("root %q: %v", bad, err)
		}
	}
}
