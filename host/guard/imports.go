package guard

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// goImports calls visit for each import of each Go file under root, with the
// file's path relative to root. It skips testdata and hidden directories.
func goImports(root string, visit func(file, importPath string)) error {
	return filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name != root && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			importPath, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			visit(filepath.ToSlash(rel), importPath)
		}
		return nil
	})
}

// allowedInScraper reports whether a Go file under scrapers/ may import
// importPath: the standard library, except cgo, and the Go SDK.
func allowedInScraper(importPath, module string) bool {
	first, _, _ := strings.Cut(importPath, "/")
	standard := !strings.Contains(first, ".") && importPath != "C"
	return standard || importPath == module+"/sdk/go/emb" || importPath == module+"/sdk/go/directed"
}

// ScraperViolations lists the imports of one Go source file that a file
// under scrapers/ may not have. It is for code that is not under scrapers/
// but is written to be copied there, such as the SDK's examples. name is
// used in the findings.
func ScraperViolations(name string, src []byte, module string) ([]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, err
		}
		if !allowedInScraper(importPath, module) {
			out = append(out, fmt.Sprintf("%s imports %q: a scraper may import only the standard library and %s/sdk/go/{emb,directed}", name, importPath, module))
		}
	}
	return out, nil
}

// Violations lists every import that crosses the segmentation of the
// repository at root, whose Go module is named module:
//
//   - a Go file under scrapers/ may import only the standard library and
//     the Go SDK packages, so a scraper cannot reach host code or bring in
//     a dependency;
//   - no Go file outside scrapers/ may import a package under scrapers/, so
//     scraper code is never linked into the host.
func Violations(root, module string) ([]string, error) {
	var out []string
	sdk, scrapers := module+"/sdk/go/{emb,directed}", module+"/scrapers"
	err := goImports(root, func(file, importPath string) {
		if strings.HasPrefix(file, "scrapers/") {
			if !allowedInScraper(importPath, module) {
				out = append(out, fmt.Sprintf("%s imports %q: a scraper may import only the standard library and %s", file, importPath, sdk))
			}
		} else if importPath == scrapers || strings.HasPrefix(importPath, scrapers+"/") {
			out = append(out, fmt.Sprintf("%s imports %q: nothing outside scrapers/ may import scraper code", file, importPath))
		}
	})
	return out, err
}

// ModulePath reads the module line of root's go.mod.
func ModulePath(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(name), nil
		}
	}
	return "", fmt.Errorf("%s/go.mod has no module line", root)
}
