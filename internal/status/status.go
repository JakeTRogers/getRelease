// Package status renders status lines: the lines of text output that say what
// a command did or would do. Each starts with a Marker, an emoji that says
// which kind of line it is, and takes that Marker's color.
package status

import (
	"fmt"
	"strings"
)

// Marker is what a kind of status line looks like.
type Marker struct {
	// symbol is what the line starts with, two columns wide.
	symbol string
	color  color
}

// color is one of the terminal's own ANSI colors, as the number that selects
// it as the text color. The terminal's theme says what it looks like.
type color int

const (
	red    color = 31
	green  color = 32
	yellow color = 33
	blue   color = 34
)

// The table of Markers. Each is declared here once, with its symbol and its
// color, and the variable it is assigned to is how a command names it.
var (
	// Installed: an Install succeeded.
	Installed = Marker{"📦", green}
	// Upgraded: an Upgrade succeeded.
	Upgraded = Marker{"✅", green}
	// Uninstalled: an Uninstall deleted a Binary, or removed its Package from
	// History.
	Uninstalled = Marker{"🗑️", green}
	// Downloaded: a download-only run is finished.
	Downloaded = Marker{"📥", green}
	// Moved: a Relocation moved a Binary.
	Moved = Marker{"🚚", green}
	// PinChanged: a Pin level was set or removed.
	PinChanged = Marker{"📌", green}
	// Configured: the config was changed.
	Configured = Marker{"🔧", green}
	// Forgotten: Packages were removed from History alone.
	Forgotten = Marker{"🧹", green}

	// Cooldown: the Cooldown held a Release back, or had a Fallback release
	// used instead.
	Cooldown = Marker{"⏳", yellow}
	// Waiting: getRelease waits before it tries a request to GitHub again.
	Waiting = Marker{"⏳", yellow}
	// HeldByPin: the Pin level held a Package back.
	HeldByPin = Marker{"🔒", yellow}
	// Warning: something the user may want to act on, though the command goes
	// on.
	Warning = Marker{"⚠️", yellow}
	// Skipped: something was left out, or there was nothing to do.
	Skipped = Marker{"⚪", yellow}

	// Failed: something failed.
	Failed = Marker{"🔴", red}

	// Started: an Install, Upgrade or download starts.
	Started = Marker{"🔄", blue}
	// ReleaseNotes: where to read the release notes.
	ReleaseNotes = Marker{"📰", blue}
	// DryRun: what a command would do without its --dry-run.
	DryRun = Marker{"🔵", blue}
	// Summary: the totals of a run over every Package.
	Summary = Marker{"📊", blue}

	// Settled: all is as it should be, so there is nothing to act on. Its
	// symbol is one column wide, where an emoji is two, so a space makes up
	// for it.
	Settled = Marker{symbol: "✓ "}
)

// Line returns text as a status line, without a newline at the end. Text over
// several lines has m on the first only. When colored is set, each line that
// is not empty is in m's color and ends with a reset, so that a pager or a
// search that shows only some of them shows those in color too.
func (m Marker) Line(text string, colored bool) string {
	text = m.symbol + " " + text
	if !colored || m.color == 0 {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if line != "" {
			lines[i] = fmt.Sprintf("\x1b[%dm%s\x1b[0m", m.color, line)
		}
	}
	return strings.Join(lines, "\n")
}
