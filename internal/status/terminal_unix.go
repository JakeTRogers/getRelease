//go:build !windows

package status

import (
	"os"

	"github.com/mattn/go-isatty"
)

// handlesEscapes reports whether file is a terminal.
func handlesEscapes(file *os.File) bool {
	return isatty.IsTerminal(file.Fd())
}
