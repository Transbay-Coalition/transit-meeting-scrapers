// Command scraper checks scraper and source configuration, replays saved
// pages, and captures or inspects one page at a time.
package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/catalog"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/replay"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/runner"
	"github.com/Transbay-Coalition/transit-meeting-scrapers/host/walker"
)

const usage = `usage: scraper COMMAND [ARGUMENTS]

Run it from the repository root: go run ./cmd/scraper COMMAND

  lint                  check every scraper.yaml and source.yaml
  verify [-v] [SOURCE...]
                        lint, then replay the saved pages of each source
                        against its fixtures.yaml (default: every source)
  capture SOURCE PAGE [-n] [-file NAME | -o PATH]
                        save one page with a single GET. -n prints the URL
                        and makes no request. -o writes the page to PATH and
                        leaves fixtures/ and inventory.yaml alone
  inspect SOURCE [PAGE] [-file FILE] [-expect]
                        run the parser on one saved page and print the result

PAGE selects exactly one page:
  -listing INDEX [-seed ID] [-page N | -cursor ID] [-from DAY] [-to DAY]
  -detail PATH
  -attachments PATH

INDEX counts the source's listings from 0, in the order of scraper.yaml
with each repeated listing in the order of its param; a wrong index prints
them. N is the page number as the URL has it. DAY is YYYY-MM-DD in the
source's timezone. A listing whose URL has {seed}, {from} or {to} needs the
matching flag. A listing with range_limit: calendar_year takes days in one
calendar year. For a period listing, use -from with any day in the desired
month or year.

capture names the saved file itself unless -file gives a new name.

inspect reads the file capture saved for PAGE. -file names another one: a
file in the source's fixtures/, or with a "/" a path to any file. With
-file, PAGE defaults to -listing 0, and -seed, -from and -to may be left
out unless -expect is given. Examples:

  scraper inspect mycity -listing 1
  scraper inspect mycity -file broken.html
  scraper inspect mycity -listing 1 -file /tmp/page.html
  scraper inspect mycity -detail /meetings/7 -file ./notes/meeting.html

Python scrapers run with sdk/python/.venv/bin/python (see make setup), or
with the interpreter named by SCRAPER_PYTHON.`

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func localName(name string) bool {
	return filepath.IsLocal(name) && filepath.Base(name) == name && name != "."
}

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "lint", "verify", "capture", "inspect":
	default:
		return errors.New(usage)
	}
	// Every path below is relative. Anywhere else, an empty catalog would
	// lint cleanly and verify nothing.
	for _, dir := range []string{"scrapers", "sources"} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return fmt.Errorf("no %s/ directory here: run scraper from the repository root", dir)
		}
	}
	switch args[0] {
	case "lint":
		if len(args) != 1 {
			return errors.New(usage)
		}
		return lint(out)
	case "verify":
		return verify(ctx, args[1:], out)
	}
	return page(ctx, args, out)
}

func lint(out io.Writer) error {
	problems := catalog.Lint(os.DirFS("."), catalog.Options{Checkout: true})
	for _, p := range problems {
		fmt.Fprintln(out, p)
	}
	if len(problems) > 0 {
		return fmt.Errorf("lint: %d problems", len(problems))
	}
	c, err := catalog.Load(os.DirFS("."))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "lint: %d scrapers, %d sources, no problems\n", len(c.Scrapers), len(c.Sources))
	return err
}

// cacheDir holds Go scrapers built on demand, one directory per checkout.
var cacheDir = func() (string, error) {
	root, err := os.Getwd()
	if err != nil {
		return "", err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(cache, "meeting-scrapers", fmt.Sprintf("%x", sum[:6])), nil
}

// localRunner prepares what the given scrapers need to run here: the Python
// environment for parser.py, a fresh build for main.go.
func localRunner(ctx context.Context, scrapers ...catalog.Resolved) (runner.Local, error) {
	local := runner.Local{Root: "."}
	var build []string
	for _, s := range scrapers {
		switch s.Runtime {
		case catalog.Python:
			if local.Python == "" {
				python, err := runner.FindPython(".")
				if err != nil {
					return local, err
				}
				local.Python = python
			}
		case catalog.Go:
			if !slices.Contains(build, s.Scraper) {
				build = append(build, s.Scraper)
			}
		default:
			return local, fmt.Errorf("scrapers/%s needs exactly one of parser.py or main.go", s.Scraper)
		}
	}
	if len(build) > 0 {
		cache, err := cacheDir()
		if err != nil {
			return local, err
		}
		local.BinDir = filepath.Join(cache, "bin")
		if err := runner.Build(ctx, ".", local.BinDir, build...); err != nil {
			return local, err
		}
	}
	return local, nil
}

func verify(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("scraper verify", flag.ContinueOnError)
	verbose := fs.Bool("v", false, "print the checked meetings and their documents")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := lint(out); err != nil {
		return err
	}
	c, err := catalog.Load(os.DirFS("."))
	if err != nil {
		return err
	}
	ids := fs.Args()
	if len(ids) == 0 {
		ids = c.SourceIDs()
	}
	var sources []catalog.Resolved
	for _, id := range ids {
		cfg, err := c.Resolve(id)
		if err != nil {
			return err
		}
		if cfg.Native {
			fmt.Fprintf(out, "%-12s replay is not available here: the source runs on the host's native kind %q\n", id, cfg.Scraper)
			continue
		}
		sources = append(sources, cfg)
	}
	local, err := localRunner(ctx, sources...)
	if err != nil {
		return err
	}
	failed := 0
	for _, cfg := range sources {
		dir := filepath.Join("sources", cfg.ID)
		if cfg.Mode == catalog.ModeDirected {
			result, err := replay.VerifyDirected(ctx, cfg, dir, local)
			if err != nil {
				failed++
				fmt.Fprintf(out, "FAIL %s: %v\n", cfg.ID, err)
				continue
			}
			fmt.Fprintf(out, "%-12s ok: %d meetings, %d seen, %d problems, complete=%t\n",
				cfg.ID, len(result.Meetings), len(result.Seen), len(result.Problems), result.Complete)
			continue
		}
		opts := replay.Options{Source: cfg, Dir: dir, Runner: local}
		if *verbose {
			opts.Log = out
		}
		report := replay.Verify(ctx, opts)
		if err := report.Err(); err != nil {
			failed++
			fmt.Fprintf(out, "FAIL %s\n", err)
			continue
		}
		extra := ""
		if n := report.Accepted; n > 0 {
			extra = fmt.Sprintf(", %d accepted pages", n)
		}
		if n := len(report.Problems); n > 0 {
			extra += fmt.Sprintf(", %d expected problems", n)
		}
		fmt.Fprintf(out, "%-12s ok: %d meetings, %d records checked (%d inline), %d rejections%s; requests: %d listing pages, max %d follow-ups per meeting, %d total fetches including audits\n",
			cfg.ID, report.Meetings, report.Records, report.Inline, report.Rejected, extra, report.Listings, report.PerMeeting, report.PhysicalRequests)
	}
	if failed > 0 {
		return fmt.Errorf("verify: %d of %d sources failed", failed, len(sources))
	}
	return nil
}

// The walker is only for resolving the page's address and for local parsing.
// Only the explicitly selected capture below may access the network.
type offline struct{}

func (offline) Fetch(context.Context, string) ([]byte, error) {
	return nil, errors.New("fixture parser cannot fetch pages")
}

// capture runs no parser, so it needs neither Python nor a build.
type noParser struct{}

func (noParser) Run(context.Context, string, []byte) ([]byte, error) {
	return nil, errors.New("capture runs no parser")
}

func page(ctx context.Context, args []string, out io.Writer) error {
	if len(args) < 2 || !localName(args[1]) {
		return errors.New(usage)
	}
	fs := flag.NewFlagSet("scraper "+args[0], flag.ContinueOnError)
	var s walker.FixtureSelection
	fs.IntVar(&s.Listing, "listing", -1, "zero-based listing index")
	fs.IntVar(&s.Page, "page", -1, "zero-based page number")
	fs.StringVar(&s.Seed, "seed", "", "configured listing seed")
	fs.StringVar(&s.Cursor, "cursor", "", "one cursor value")
	fs.StringVar(&s.From, "from", "", "day for {from} or calendar period, as YYYY-MM-DD")
	fs.StringVar(&s.To, "to", "", "day for {to}, as YYYY-MM-DD")
	fs.StringVar(&s.Detail, "detail", "", "detail path")
	fs.StringVar(&s.Attachments, "attachments", "", "attachment index path")
	file := fs.String("file", "", "capture: a new fixture filename; inspect: a fixture filename or a path")
	expect := fs.Bool("expect", false, "inspect: print a sample YAML expectation for review")
	dry := fs.Bool("n", false, "capture: print the URL that would be fetched and make no request")
	output := fs.String("o", "", "capture: write the page to this path, outside fixtures/ and inventory.yaml")
	if err := fs.Parse(args[2:]); err != nil {
		return err
	}
	inspect := args[0] == "inspect"
	if fs.NArg() != 0 || (*expect && !inspect) || (*dry && inspect) || (!inspect && *file != "" && !localName(*file)) ||
		(*output != "" && (inspect || *file != "")) {
		return errors.New(usage)
	}
	if inspect && *file != "" && s.Listing == -1 && s.Detail == "" && s.Attachments == "" {
		s.Listing = 0
	}
	c, err := catalog.Load(os.DirFS("."))
	if err != nil {
		return err
	}
	cfg, err := c.Resolve(args[1])
	if err != nil {
		return err
	}
	if cfg.Native {
		return fmt.Errorf("source %s runs on the host's native kind %q: there is no page parser here to %s for", cfg.ID, cfg.Scraper, args[0])
	}
	if cfg.Mode == catalog.ModeDirected {
		return fmt.Errorf("source %s uses directed mode; replay its trace with scraper verify %s", cfg.ID, cfg.ID)
	}
	var parser walker.Runner = noParser{}
	if inspect {
		if parser, err = localRunner(ctx, cfg); err != nil {
			return err
		}
		if *file != "" && !*expect {
			standIns(cfg, &s)
		}
	}
	// capture and inspect address one page and never walk, so the forward
	// limit goes unused. New requires one for {to} or calendar periods.
	w, err := walker.New(cfg, parser, offline{}, walker.Options{Forward: time.Hour})
	if err != nil {
		return err
	}
	target, err := w.SelectFixture(s)
	if err != nil {
		return err
	}
	dir := filepath.Join("sources", cfg.ID)
	fixtures := filepath.Join(dir, "fixtures")
	inventory, err := walker.ReadInventory(dir)
	if errors.Is(err, os.ErrNotExist) {
		inventory = walker.Inventory{Pages: map[string]string{}}
	} else if err != nil {
		return err
	}
	pages := inventory.Pages
	route := target.URL.RequestURI()
	current := pages[route]
	if current == "" {
		current = pages[target.URL.String()]
	}
	if !inspect {
		if *dry {
			_, err := fmt.Fprintf(out, "GET %s\n", target.URL)
			if err == nil && current != "" {
				_, err = fmt.Fprintf(out, "already captured in %s\n", filepath.Join(fixtures, current))
			}
			return err
		}
		if *output != "" {
			return captureTo(ctx, target, *output, out)
		}
		if current != "" {
			return fmt.Errorf("%s already captured in %s", route, current)
		}
		if *file != "" {
			if _, err := os.Lstat(filepath.Join(fixtures, *file)); !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("expected a new fixture filename, got %q", *file)
			}
		}
		return capture(ctx, dir, fixtures, inventory, target, *file, out)
	}
	if *file == "" {
		*file = current
	}
	if *file == "" {
		return fmt.Errorf("no saved response for %s in %s: capture it, or name a file with -file", route, filepath.Join(dir, "inventory.yaml"))
	}
	// A bare name is a fixture of this source. Anything with a separator is
	// a path to any file.
	saved := filepath.Join(fixtures, *file)
	if strings.ContainsAny(*file, `/\`) {
		saved = *file
	}
	data, err := os.ReadFile(saved)
	if err != nil {
		return err
	}
	result, err := w.InspectFixture(ctx, target, filepath.Base(saved), data, *expect)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, strings.TrimSpace(string(result)))
	return err
}

// standIns fills the parts of a listing's URL that inspect was not given,
// so a parser can be run on a file without spelling out where it came from:
// the first seed and today's local date for range or period placeholders.
func standIns(cfg catalog.Resolved, s *walker.FixtureSelection) {
	if s.Listing < 0 || s.Listing >= len(cfg.Listings) {
		return
	}
	url := cfg.Listings[s.Listing].URL
	if s.Seed == "" && strings.Contains(url, "{seed}") && len(cfg.Seeds) > 0 {
		s.Seed = cfg.Seeds[0]
	}
	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		return // New reports the timezone error.
	}
	today := time.Now().In(loc).Format(time.DateOnly)
	if s.From == "" && (strings.Contains(url, "{from}") || cfg.Listings[s.Listing].CalendarPeriod() != "") {
		s.From = today
	}
	if s.To == "" && strings.Contains(url, "{to}") {
		s.To = today
	}
}

func capture(ctx context.Context, dir, fixtures string, inventory walker.Inventory, target walker.FixtureTarget, file string, out io.Writer) error {
	route := target.URL.RequestURI()
	body, ext, err := download(ctx, target)
	if err != nil {
		return err
	}
	if file == "" {
		digest := sha256.Sum256([]byte(route))
		file = fmt.Sprintf("%s-%x%s", target.Stage, digest[:6], ext)
	}
	if err = os.MkdirAll(fixtures, 0755); err != nil {
		return err
	}
	name := filepath.Join(fixtures, file)
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	// The mode is set outright: these files are committed, whatever the
	// umask of the shell that captured them.
	_, writeErr := f.Write(body)
	if err = errors.Join(writeErr, f.Chmod(0644), f.Close()); err == nil {
		inventory.Pages[route] = file
		err = saveInventory(dir, inventory)
	}
	if err != nil {
		os.Remove(name)
		return err
	}
	_, err = fmt.Fprintf(out, "%s -> %s\n", route, name)
	return err
}

// captureTo writes one page to path, which must not exist, and records it
// nowhere: an exploratory capture.
func captureTo(ctx context.Context, target walker.FixtureTarget, path string, out io.Writer) error {
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("-o: expected a new file, got %q", path)
	}
	body, _, err := download(ctx, target)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(body)
	if err = errors.Join(writeErr, f.Close()); err != nil {
		os.Remove(path)
		return err
	}
	_, err = fmt.Fprintf(out, "%s -> %s\n", target.URL.RequestURI(), path)
	return err
}

// Replace the inventory only after a complete response has been saved.
func saveInventory(dir string, inventory walker.Inventory) error {
	b, err := yaml.Marshal(inventory)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".inventory-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(b)
	// A temporary file is created readable by its owner only.
	if err = errors.Join(writeErr, tmp.Chmod(0644), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, "inventory.yaml"))
}

// Single GET, no redirects, retries, traversal, or artifact requests.
func download(ctx context.Context, target walker.FixtureTarget) ([]byte, string, error) {
	const limit = 8 << 20
	switch strings.ToLower(path.Ext(target.URL.Path)) {
	case ".pdf", ".mp3", ".mp4", ".doc", ".docx", ".ppt", ".pptx", ".xls", ".xlsx", ".zip":
		return nil, "", fmt.Errorf("expected a page, got an artifact URL %s", target.URL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.URL.String(), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "meeting-scrapers fixture capture")
	req.Header.Set("Accept", "text/html, application/xhtml+xml, application/json")
	client := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		location := res.Header.Get("Location")
		if to, err := target.URL.Parse(location); err == nil && location != "" {
			location = to.String()
		}
		return nil, "", fmt.Errorf("%s: %s, Location: %s\n"+
			"capture does not follow redirects. If the site answers on another origin, base_url or the source's params should name that origin. "+
			"If only the path differs, capture the path it redirects to", target.URL, res.Status, location)
	}
	if res.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("%s: %s", target.URL, res.Status)
	}
	media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	var ext string
	switch media {
	case "text/html", "application/xhtml+xml":
		ext = ".html"
	case "application/json":
		ext = ".json"
	default:
		return nil, "", fmt.Errorf("expected HTML or JSON, got %q", media)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, "", err
	}
	if len(body) == 0 || len(body) > limit {
		return nil, "", fmt.Errorf("expected 1 to %d response bytes", limit)
	}
	return body, ext, nil
}
