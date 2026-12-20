// Package meetingscrapers carries the scraper and source catalog inside the
// Go module, so a host that pins one version gets the walker, the
// configuration and the Python sources together.
package meetingscrapers

import "embed"

// FS holds, at their repository paths: every scraper.yaml and source.yaml,
// the native kind schemas, the parser.py of each Python scraper, the main.go
// of each Go scraper, and the Python SDK with the pyproject.toml and uv.lock
// that pin its packages. Read it with host/catalog. It has no tests,
// fixtures, expectations or READMEs.
//
// A Go scraper's main.go tells the catalog that scraper's runtime. A host
// builds the scraper from the module, not from FS.
//
//go:embed scrapers/*/scraper.yaml scrapers/*/parser.py scrapers/*/main.go
//go:embed sources/*/source.yaml
//go:embed host/native/*.yaml
//go:embed sdk/python/emb.py sdk/python/directed.py sdk/python/runner.py sdk/python/pyproject.toml sdk/python/uv.lock
var FS embed.FS
