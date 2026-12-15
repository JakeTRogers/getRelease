package cmd

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/JakeTRogers/getRelease/v2/internal/lookup"
	"github.com/JakeTRogers/getRelease/v2/internal/status"
)

// lookupNotes words what a lookup on PATH found as notes. The zero value is
// ready to use; use one for a whole run.
type lookupNotes struct {
	// noted holds the directories already said not to be on PATH.
	noted map[string]bool
}

// write writes the notes on found to w, a line each. The command did its work
// whether or not a note can be written, so a failed write is not reported.
func (n *lookupNotes) write(w io.Writer, found lookup.Findings) {
	for _, line := range n.lines(found) {
		_ = printStatus(w, status.Warning, "%s", line)
	}
}

// lines returns the notes on found: one for each Shadowed Binary, and one for
// each directory that is not on PATH and that no earlier call has noted.
func (n *lookupNotes) lines(found lookup.Findings) []string {
	var lines []string
	for _, s := range found.Shadowed {
		lines = append(lines, fmt.Sprintf("Note: %s on your PATH is %s, not %s", s.Name, s.By, s.InstallPath))
	}
	for _, path := range found.NotOnPath {
		dir := filepath.Dir(path)
		if n.noted[dir] {
			continue
		}
		if n.noted == nil {
			n.noted = map[string]bool{}
		}
		n.noted[dir] = true
		lines = append(lines, fmt.Sprintf("Note: %s is not on your PATH; add it to run what is installed there by name", dir))
	}
	return lines
}

// lookupJSON is the JSON form of what a lookup on PATH found. Embed it in the
// object that reports on the Binaries.
type lookupJSON struct {
	Shadowed []shadowedJSON `json:"shadowed,omitempty"`
	// NotOnPath holds the install paths of the Binaries that are not on PATH.
	NotOnPath []string `json:"notOnPath,omitempty"`
}

// shadowedJSON is the JSON form of a Shadowed Binary.
type shadowedJSON struct {
	InstallPath string `json:"installPath"`
	// By is the file the Binary's name leads to instead.
	By string `json:"by"`
}

// newLookupJSON returns the JSON form of found.
func newLookupJSON(found lookup.Findings) lookupJSON {
	view := lookupJSON{NotOnPath: found.NotOnPath}
	for _, s := range found.Shadowed {
		view.Shadowed = append(view.Shadowed, shadowedJSON{InstallPath: s.InstallPath, By: s.By})
	}
	return view
}
