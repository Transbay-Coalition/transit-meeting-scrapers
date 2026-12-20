# Instructions for AI coding agents

Read [README.md](README.md) for how the repository works and
[CONTRIBUTING.md](CONTRIBUTING.md) for the rules. Before starting a connector, check
[agency coverage](docs/coverage.md) and [existing work](CONTRIBUTING.md#coordinate-a-new-connector).

**Code must be reliable, well tested and reasonably legible to merge.** Cover likely
failure cases with offline tests and make site-specific assumptions clear.

- Make no request to an agency's website, with any tool. The one exception is a single
  `go run ./cmd/scraper capture ...` command that the human explicitly asked you to run.
- Never loop, script or retry a `capture`. If it fails, report the error and stop.
- Keep changes under `scrapers/` and `sources/` in separate pull requests from changes
  to other paths. See [Review](CONTRIBUTING.md#review).
- Ask before adding dependencies, as described in [CONTRIBUTING.md](CONTRIBUTING.md).
- Run `make verify` and, for code changes, `make test`. Report the results.
- Explain what you changed and why. The human who submits the change must understand every
  line of it.
