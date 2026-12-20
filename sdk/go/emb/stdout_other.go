// The emb_no_descriptor tag lets the tests build this file on any system.

//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd) || emb_no_descriptor

package emb

import "os"

const movesDescriptor = false

// moveStdout reports that only os.Stdout can be redirected here.
func moveStdout() *os.File { return nil }
