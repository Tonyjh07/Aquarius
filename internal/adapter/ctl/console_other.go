//go:build !windows

package ctl

import "io"

func newConsoleWriter(w io.Writer) io.Writer { return w }

func decodeConsoleBytes(b []byte, _ bool) string { return string(b) }

func stdinIsConsole(io.Reader) bool { return false }
