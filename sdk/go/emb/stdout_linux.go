package emb

import "syscall"

// Not every Linux architecture has dup2.
func dup2(from, to int) error { return syscall.Dup3(from, to, 0) }
