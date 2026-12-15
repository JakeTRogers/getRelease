package cmd

import (
	"fmt"
	"io"
	"os"

	"github.com/JakeTRogers/getRelease/v2/internal/status"
)

// printStatus writes a status line to w.
func printStatus(w io.Writer, marker status.Marker, format string, args ...any) error {
	_, err := fmt.Fprintln(w, statusLine(w, marker, format, args...))
	return err
}

// statusLine returns the text that format and args make as a status line for
// w: after marker and, where w shows color, in marker's color.
func statusLine(w io.Writer, marker status.Marker, format string, args ...any) string {
	return marker.Line(fmt.Sprintf(format, args...), showsColor(w))
}

// showsColor reports whether a status line written to w is in color: when w
// is a terminal, unless the environment says not to with NO_COLOR, or with a
// TERM that cannot. An empty NO_COLOR counts as not set, as no-color.org has
// it.
func showsColor(w io.Writer) bool {
	return os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" && isTerminal(w)
}
