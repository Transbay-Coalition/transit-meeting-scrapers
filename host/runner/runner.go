// Package runner starts scraper code as a local subprocess, one process per
// page. It gives the process no network policy and no isolation beyond what
// is listed on Local, so it is for development and for hosts that review
// every scraper they run.
package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/walker"
)

// Limits on one parser call. The first two are the walker's, applied here
// as well so that a runaway process is stopped instead of merely ignored.
const (
	Timeout   = walker.ParserTimeout
	MaxStdout = walker.MaxParserOutput
	MaxStderr = 64 << 10
)

// Local runs scrapers found under Root. The runtime follows from the files in
// scrapers/<name>/, never from configuration:
//
//   - parser.py: Python <Root>/sdk/python/runner.py <Root>/scrapers/<name>/parser.py
//   - main.go:   the executable <BinDir>/<name>, which the caller has built
//
// Each call gets a new empty working directory under Scratch, removed afterwards,
// the Timeout deadline, and capped output: more than MaxStdout or MaxStderr
// bytes fails the call. A non-zero exit fails the call and the error carries
// stderr.
//
// The environment is empty, with one exception for Python scrapers:
// PYTHONDONTWRITEBYTECODE=1, so that importing the SDK writes no __pycache__
// beside it. In particular there is no PATH, HOME or proxy setting.
type Local struct {
	Root   string // directory holding scrapers/ and sdk/python/
	Python string // interpreter for parser.py scrapers
	BinDir string // built Go scrapers, one executable per scraper name
	// Scratch holds each call's working directory. Empty means
	// os.TempDir().
	Scratch string

	timeout time.Duration // tests shorten the deadline
}

// FindPython locates the interpreter with the SDK's packages: SCRAPER_PYTHON
// if set, otherwise the environment `make setup` creates under root.
func FindPython(root string) (string, error) {
	python := os.Getenv("SCRAPER_PYTHON")
	if python == "" {
		python = filepath.Join(root, "sdk", "python", ".venv", "bin", "python")
	}
	if !strings.ContainsRune(python, filepath.Separator) {
		found, err := exec.LookPath(python)
		if err != nil {
			return "", fmt.Errorf("SCRAPER_PYTHON: %w", err)
		}
		python = found
	}
	if _, err := os.Stat(python); err != nil {
		return "", fmt.Errorf("no Python environment at %s: run `make setup`, or set SCRAPER_PYTHON to an interpreter with the packages in sdk/python/pyproject.toml", python)
	}
	return filepath.Abs(python)
}

func isFile(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.Mode().IsRegular()
}

// command returns the absolute argv for a scraper and whether it is Python.
func (l Local) command(scraper string) (argv []string, python bool, err error) {
	if !filepath.IsLocal(scraper) || filepath.Base(scraper) != scraper || scraper == "." {
		return nil, false, fmt.Errorf("invalid scraper name %q", scraper)
	}
	root, err := filepath.Abs(l.Root)
	if err != nil {
		return nil, false, err
	}
	dir := filepath.Join(root, "scrapers", scraper)
	script, source := filepath.Join(dir, "parser.py"), filepath.Join(dir, "main.go")
	switch py, golang := isFile(script), isFile(source); {
	case py == golang:
		return nil, false, fmt.Errorf("%s needs exactly one of parser.py or main.go", dir)
	case py:
		if l.Python == "" {
			return nil, false, fmt.Errorf("scraper %s is Python and no interpreter is configured", scraper)
		}
		interpreter, err := filepath.Abs(l.Python)
		if err != nil {
			return nil, false, err
		}
		return []string{interpreter, filepath.Join(root, "sdk", "python", "runner.py"), script}, true, nil
	}
	if l.BinDir == "" {
		return nil, false, fmt.Errorf("scraper %s is Go and no directory of built scrapers is configured", scraper)
	}
	binary, err := filepath.Abs(filepath.Join(l.BinDir, scraper))
	if err != nil {
		return nil, false, err
	}
	if _, err := os.Stat(binary); err != nil {
		return nil, false, fmt.Errorf("scraper %s is not built: %w", scraper, err)
	}
	return []string{binary}, false, nil
}

// capped keeps the first limit bytes. One byte more stops the process.
type capped struct {
	buf   bytes.Buffer
	limit int
	over  bool
	stop  func()
}

var errOutputLimit = errors.New("output limit exceeded")

func (c *capped) Write(p []byte) (int, error) {
	if room := c.limit - c.buf.Len(); len(p) > room {
		c.buf.Write(p[:room])
		c.over = true
		c.stop()
		return room, errOutputLimit
	}
	return c.buf.Write(p)
}

// Run writes request to the scraper's stdin and returns its stdout.
func (l Local) Run(ctx context.Context, scraper string, request []byte) ([]byte, error) {
	argv, python, err := l.command(scraper)
	if err != nil {
		return nil, err
	}
	scratch, err := os.MkdirTemp(l.Scratch, "scraper-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(scratch)

	timeout := l.timeout
	if timeout == 0 {
		timeout = Timeout
	}
	run, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(run, argv[0], argv[1:]...)
	cmd.Dir = scratch
	cmd.Env = []string{} // nil would inherit this process's environment
	if python {
		cmd.Env = []string{"PYTHONDONTWRITEBYTECODE=1"}
	}
	cmd.Stdin = bytes.NewReader(request)
	stdout := &capped{limit: MaxStdout, stop: cancel}
	stderr := &capped{limit: MaxStderr, stop: cancel}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// A grandchild holding the pipes open must not outlive the deadline.
	cmd.WaitDelay = time.Second
	err = cmd.Run()
	switch {
	case stdout.over:
		return nil, fmt.Errorf("scraper %s wrote more than %d bytes to stdout", scraper, MaxStdout)
	case stderr.over:
		return nil, fmt.Errorf("scraper %s wrote more than %d bytes to stderr", scraper, MaxStderr)
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case run.Err() != nil:
		return nil, fmt.Errorf("scraper %s gave no response within %s: %w", scraper, timeout, run.Err())
	case err != nil:
		return nil, fmt.Errorf("scraper %s: %w: %s", scraper, err, bytes.TrimSpace(stderr.buf.Bytes()))
	}
	return stdout.buf.Bytes(), nil
}

// Build compiles the named Go scrapers into binDir, where Local looks for
// them. root is a directory holding scrapers/, such as a checkout ("" is the
// current directory), or a
// module path such as github.com/Transbay-Coalition/transit-meeting-scrapers: then each scraper is
// built by its import path, <root>/scrapers/<name>, in the module of the
// current directory, which must require that module. It runs the go
// command, so it is for development and CI; a deployed host ships
// executables built ahead of time.
func Build(ctx context.Context, root, binDir string, scrapers ...string) error {
	bin, err := filepath.Abs(binDir)
	if err != nil {
		return err
	}
	dir, prefix := root, "./scrapers/"
	if info, err := os.Stat(root); root != "" && (err != nil || !info.IsDir()) {
		if !modulePath.MatchString(root) {
			return fmt.Errorf("%q is neither a directory nor a module path", root)
		}
		dir, prefix = "", root+"/scrapers/"
	}
	for _, name := range scrapers {
		if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
			return fmt.Errorf("invalid scraper name %q", name)
		}
		cmd := exec.CommandContext(ctx, "go", "build", "-o", filepath.Join(bin, name), prefix+name)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("go build %s%s: %w\n%s", prefix, name, err, bytes.TrimSpace(out))
		}
	}
	return nil
}

// modulePath is the shape of a Go module path: slash-separated elements
// that do not start with a dot, a slash or a hyphen.
var modulePath = regexp.MustCompile(`^[A-Za-z0-9_~+][A-Za-z0-9._~+-]*(/[A-Za-z0-9_~+][A-Za-z0-9._~+-]*)*$`)
