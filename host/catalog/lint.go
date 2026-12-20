package catalog

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Options selects what Lint can expect to find under the root.
type Options struct {
	// Checkout says the root is a working tree, so each source's fixtures,
	// expectations and README must be present, and Go scraper sources can be
	// read. Leave it false for the embedded catalog, which carries
	// configuration and Python sources only.
	Checkout bool
}

// Lint reports every finding under the root, in a stable order. An empty
// result means every source resolves. It reads files only: no parser runs
// and no name is looked up.
func Lint(fsys fs.FS, opts Options) []Problem {
	c, problems := load(fsys)
	report := func(rule, file, format string, args ...any) {
		problems = append(problems, Problem{Rule: rule, Path: file, Detail: fmt.Sprintf(format, args...)})
	}
	// A wrong working directory must not read as a clean catalog.
	if len(c.Scrapers)+len(c.Sources)+len(problems) == 0 {
		report(RuleLayout, ".", "no scrapers/ or sources/ here; run from the repository root")
	}

	// Every scraper and source directory documents itself. The embedded
	// catalog carries no READMEs.
	readme := func(dir string) {
		if !exists(fsys, path.Join(dir, "README.md")) {
			report(RuleLayout, dir, "needs a README.md")
		}
	}

	used := map[string]bool{}
	first := map[string]string{}
	for _, id := range c.SourceIDs() {
		r, found := c.resolve(id)
		problems = append(problems, found...)
		used[r.Scraper] = true
		file := path.Join(sourcesDir, id, "source.yaml")
		if len(found) == 0 {
			key := r.Scraper + " " + canonical(r.Params)
			if other, dup := first[key]; dup {
				report(RuleDuplicate, file, "same scraper and params as source %q", other)
			} else {
				first[key] = id
			}
		}
		if opts.Checkout {
			readme(path.Join(sourcesDir, id))
			for _, detail := range sourceFileProblems(fsys, path.Join(sourcesDir, id), r) {
				report(RuleFiles, path.Join(sourcesDir, id), "%s", detail)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.Scrapers)) {
		s := c.Scrapers[name]
		dir := path.Join(scrapersDir, name)
		if opts.Checkout {
			readme(dir)
		}
		if s.Runtime == "" {
			report(RuleRuntime, dir, "a scraper directory holds exactly one of parser.py or main.go")
		}
		if !used[name] && c.unread == 0 {
			report(RuleUnused, dir, "no source uses this scraper, so nothing replays it")
		}
		for _, detail := range parserProblems(fsys, dir, s, opts) {
			report(RuleParser, dir, "%s", detail)
		}
	}
	slices.SortFunc(problems, func(a, b Problem) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Detail, b.Detail))
	})
	return slices.Compact(problems)
}

// canonical renders params so that two sources asking for the same things
// compare equal: keys in order, list items in order.
func canonical(params map[string]any) string {
	sorted := map[string]any{}
	for name, value := range params {
		switch v := value.(type) {
		case []string:
			value = slices.Sorted(slices.Values(v))
		case []int:
			value = slices.Sorted(slices.Values(v))
		}
		sorted[name] = value
	}
	out, _ := json.Marshal(sorted)
	return string(out)
}

// sourceFileProblems checks what a source needs besides source.yaml. A
// source on a contributed scraper is proven by replay, so it needs saved
// pages and expectations. A source on a native kind cannot be replayed here,
// so its README must link the public pages that justify its settings.
func sourceFileProblems(fsys fs.FS, dir string, r Resolved) []string {
	var out []string
	if r.Native {
		// A missing README is a layout problem.
		readme, err := fs.ReadFile(fsys, path.Join(dir, "README.md"))
		if err == nil && !strings.Contains(string(readme), "https://") {
			out = append(out, "README.md must link the public pages that justify the settings")
		}
		return out
	}
	if r.Mode == ModeDirected {
		if !exists(fsys, path.Join(dir, "directed.json")) {
			return []string{"missing directed.json"}
		}
		return nil
	}
	for _, name := range []string{"inventory.yaml", "fixtures.yaml"} {
		if !exists(fsys, path.Join(dir, name)) {
			out = append(out, "missing "+name)
		}
	}
	entries, err := fs.ReadDir(fsys, path.Join(dir, "fixtures"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		out = append(out, err.Error())
	}
	if !slices.ContainsFunc(entries, func(e fs.DirEntry) bool {
		return e.Type().IsRegular() && !strings.HasPrefix(e.Name(), ".")
	}) {
		out = append(out, "fixtures/ needs at least one saved page")
	}
	return out
}

// parserProblems checks that each listing parser a scraper names is defined.
// It reads the source text and runs nothing.
func parserProblems(fsys fs.FS, dir string, s *Scraper, opts Options) []string {
	var names []string
	if s.Mode == ModeDirected && s.Runtime == Python {
		names = append(names, "run")
	}
	for _, l := range s.Listings {
		if !slices.Contains(names, l.ParserName()) {
			names = append(names, l.ParserName())
		}
	}
	var out []string
	switch s.Runtime {
	case Python:
		code, err := fs.ReadFile(fsys, path.Join(dir, "parser.py"))
		if err != nil {
			return []string{err.Error()}
		}
		for _, name := range names {
			if !regexp.MustCompile(`(?m)^def[ \t]+` + regexp.QuoteMeta(name) + `[ \t]*\(`).Match(code) {
				out = append(out, fmt.Sprintf("parser.py defines no top-level function %q", name))
			}
		}
	case Go:
		// The default parser is wired by the SDK without naming it. Other
		// names must appear as string literals. Only a checkout holds every
		// Go file.
		if !opts.Checkout {
			return nil
		}
		var code []byte
		files, _ := fs.Glob(fsys, path.Join(dir, "*.go"))
		for _, file := range files {
			if data, err := fs.ReadFile(fsys, file); err == nil && !strings.HasSuffix(file, "_test.go") {
				code = append(code, data...)
			}
		}
		for _, name := range names {
			if name != "listing" && !strings.Contains(string(code), `"`+name+`"`) {
				out = append(out, fmt.Sprintf("no Go file registers a listing parser named %q", name))
			}
		}
	}
	return out
}
