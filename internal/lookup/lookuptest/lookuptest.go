// Package lookuptest stands in for the PATH that Binaries are looked up on in
// the tests of other packages.
package lookuptest

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/JakeTRogers/getRelease/v2/internal/lookup"
)

// Path returns a PATH on Linux whose entries are dirs, first to last. A lookup
// on it finds any file of the name, executable or not.
func Path(dirs ...string) lookup.Path {
	return lookup.Path{
		GOOS: "linux",
		LookPath: func(file string) (string, error) {
			for _, dir := range dirs {
				path := filepath.Join(dir, file)
				if _, err := os.Stat(path); err == nil {
					return path, nil
				}
			}
			return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
		},
		Dirs: dirs,
	}
}
