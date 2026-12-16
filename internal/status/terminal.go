package status

import (
	"io"
	"os"
)

// IsTerminal reports whether w is a terminal that shows status lines in color.
// A Windows console does so only once it is told to handle escape sequences, so
// IsTerminal tells it to.
func IsTerminal(w io.Writer) bool {
	file, ok := w.(*os.File)
	return ok && handlesEscapes(file)
}
