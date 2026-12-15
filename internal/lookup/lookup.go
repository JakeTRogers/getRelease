// Package lookup finds out what typing a Binary's name runs: the Binary, a
// different file that comes first on PATH, or nothing.
package lookup

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Path is the PATH commands are found on. Its fields are what it needs of the
// system, so that a test can stand in for them instead of reading the real
// PATH.
type Path struct {
	// GOOS is the operating system, as Go names it.
	GOOS string
	// LookPath finds a command on PATH, as exec.LookPath does.
	LookPath func(file string) (string, error)
	// Dirs are the entries of PATH, first to last.
	Dirs []string
}

// SystemPath returns the PATH of the system getRelease runs on.
func SystemPath() Path {
	return Path{GOOS: runtime.GOOS, LookPath: exec.LookPath, Dirs: filepath.SplitList(os.Getenv("PATH"))}
}

// Shadowed is a Binary whose name leads to a different file on PATH.
type Shadowed struct {
	// Name is what the user types to run the Binary.
	Name string
	// InstallPath is where the Binary is.
	InstallPath string
	// By is the file that Name leads to instead.
	By string
}

// Findings is what keeps Binaries from being run by name.
type Findings struct {
	// Shadowed are the Binaries whose name leads to a different file.
	Shadowed []Shadowed
	// NotOnPath are the install paths of the Binaries that are not on PATH.
	// Check lists those whose name leads to nothing. A caller that uses Lacks
	// instead lists those that would be in a directory PATH lacks, whatever
	// their names lead to.
	NotOnPath []string
}

// Check looks up the name of the Binary at each of installPaths on PATH, and
// returns what it found for each one that typing its name would not run. Files
// are compared rather than paths, so a link to the Binary is as good as the
// Binary. It leaves out a Binary it cannot be sure about: one that cannot be
// examined itself, or whose name leads to a file that cannot be, or to one
// relative to the current directory.
func (p Path) Check(installPaths []string) Findings {
	var f Findings
	for _, installPath := range installPaths {
		binary, err := os.Stat(installPath)
		if err != nil {
			continue
		}
		name := p.command(installPath)
		by, err := p.LookPath(name)
		if errors.Is(err, exec.ErrNotFound) {
			f.NotOnPath = append(f.NotOnPath, installPath)
			continue
		}
		if err != nil { // exec.ErrDot, for a file relative to the current directory
			continue
		}
		found, err := os.Stat(by)
		if err != nil || os.SameFile(binary, found) {
			continue
		}
		f.Shadowed = append(f.Shadowed, Shadowed{Name: name, InstallPath: installPath, By: by})
	}
	return f
}

// Lacks reports whether dir, an absolute path, is not on PATH. It is for a
// directory that Binaries are still to be put in, when there is nothing for
// Check to look up. A directory that can be examined is compared with those on
// PATH, so a link to it counts. One that cannot be, such as one that does not
// exist yet, can only be compared by its path.
func (p Path) Lacks(dir string) bool {
	want, err := os.Stat(dir)
	examined := err == nil
	return !slices.ContainsFunc(p.Dirs, func(entry string) bool {
		// An entry that is empty or relative is another directory each time
		// the current one changes.
		if !filepath.IsAbs(entry) {
			return false
		}
		if examined {
			found, err := os.Stat(entry)
			return err == nil && os.SameFile(want, found)
		}
		return p.samePath(dir, entry)
	})
}

// samePath reports whether a and b are the same path, which on Windows they are
// whatever their case.
func (p Path) samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if p.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// command returns what the user types to run the file at installPath: its name,
// which on Windows needs no .exe. A lookup of the name without .exe finds what
// the shell would there, such as a bat.cmd that comes first on PATH.
func (p Path) command(installPath string) string {
	name := filepath.Base(installPath)
	if ext := filepath.Ext(name); p.GOOS == "windows" && strings.EqualFold(ext, ".exe") {
		return strings.TrimSuffix(name, ext)
	}
	return name
}
