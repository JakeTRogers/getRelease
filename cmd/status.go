package cmd

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/status"
)

// printStatus writes a status line to w.
func printStatus(w io.Writer, marker status.Marker, format string, args ...any) error {
	_, err := fmt.Fprintln(w, statusLine(w, marker, format, args...))
	return err
}

// printWaits returns what writes each Wait of a GitHub client to w, as a status
// line that says why the client waits, for how long, and which attempt comes
// next. A Wait cannot stop the run, so a failed write is not reported.
func printWaits(w io.Writer) func(github.Wait) {
	return func(wait github.Wait) {
		seconds := int(wait.Duration.Round(time.Second) / time.Second)
		_ = printStatus(w, status.Waiting, "%s, trying again in %ds (attempt %d of %d)", wait.Reason, seconds, wait.Attempt, wait.Attempts)
	}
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
