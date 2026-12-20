// Package emb is the helper library for scrapers written in Go.
//
// A scraper is a program run once per saved page. Its main calls Run with the
// parser functions; Run reads the host's request, calls the matching parser and
// writes the response. The wire protocol is docs/contract.md.
//
// Parser functions report a page that lacks the expected structure by
// returning a *StructureError. Every helper in this package that can fail on
// page content returns one.
package emb

import (
	"errors"
	"fmt"
	"strings"
)

// StructureError says the page lacks the structure the parser expects.
// Return it instead of an empty result: an empty result reads as an agency
// with no meetings.
type StructureError struct {
	Message string
}

func (e *StructureError) Error() string { return e.Message }

// StructureErrorf returns a *StructureError with a formatted message.
func StructureErrorf(format string, args ...any) error {
	return &StructureError{Message: fmt.Sprintf(format, args...)}
}

func isStructureError(err error) bool {
	var target *StructureError
	return errors.As(err, &target)
}

// messageOf returns the text of a structure error for the wire. The host
// rejects a blank one, so an error without a message gets a fixed text.
func messageOf(err error) string {
	if message := err.Error(); strings.TrimSpace(message) != "" {
		return message
	}
	return "structure error"
}

// SkipRow is returned by a row parser for a row it recognizes and
// deliberately excludes, such as another body's meeting. The listing helpers
// count it in Listing.Skipped.
var SkipRow = errors.New("skip this row")

// stop carries an error from Must or Check up to the helper that called the
// parser.
type stop struct{ err error }

// usage is a mistake in the scraper's code, not in the page.
type usage string

// Must returns v when err is nil. Otherwise it ends the current parser
// function with err, exactly as if that function had returned err. It only
// works in code called by Run, Call, HTMLListing or CursorListing, on the
// same goroutine.
//
//	link := emb.Must(emb.Require(row, "a[href]"))
func Must[T any](v T, err error) T {
	Check(err)
	return v
}

// Check is Must for a call that returns only an error.
func Check(err error) {
	if err != nil {
		panic(stop{err})
	}
}

// catch runs a parser function and turns a Must or Check stop into its error.
// Any other panic continues.
func catch[T any](f func() (T, error)) (v T, err error) {
	defer func() {
		if r := recover(); r != nil {
			s, ok := r.(stop)
			if !ok {
				panic(r)
			}
			var zero T
			v, err = zero, s.err
		}
	}()
	return f()
}
