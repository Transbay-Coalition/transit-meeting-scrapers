# Run every target from the repository root.
PYTHON := sdk/python/.venv/bin/python

.PHONY: setup test lint verify

# Create the Python environment the scrapers and their tests run in.
setup:
	uv sync --locked --project sdk/python

test:
	cd sdk/python && .venv/bin/python -m unittest
	PYTHONPATH=sdk/python $(PYTHON) -m unittest $(wildcard scrapers/*/test_*.py)
	# -count=1: Go's test cache does not see the Python files the replay
	# tests run, so a cached pass can hide a change to them.
	go test -count=1 ./...

lint:
	go run ./cmd/scraper lint

# make verify               replays every source
# make verify SOURCE=sfmta  replays one
verify:
	go run ./cmd/scraper verify $(SOURCE)
