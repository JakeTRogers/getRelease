package history

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/JakeTRogers/getRelease/v2/internal/platform"
)

// Binary records a single installed binary from an asset.
type Binary struct {
	Name        string `json:"name"`        // original name in archive
	InstalledAs string `json:"installedAs"` // name on disk (may differ if renamed)
	InstallPath string `json:"installPath"` // absolute path where installed
}

// DisplayName returns the Binary's Install-as name, or its original name when
// no Install-as name is recorded.
func (b Binary) DisplayName() string {
	if b.InstalledAs != "" {
		return b.InstalledAs
	}
	return b.Name
}

// Installed reports whether the Binary is still on disk at its recorded
// install path, as OnDisk does. A Binary that cannot be examined counts as
// not installed.
func (b Binary) Installed() bool {
	onDisk, _ := b.OnDisk()
	return onDisk
}

// OnDisk reports whether the Binary's recorded install path, followed through
// links, names a file. It is the one "still installed" rule. A Binary with no
// recorded path, with nothing at it, or with a link there that leads nowhere
// is not on disk. A path that cannot be examined for another reason, such as
// a directory that may not be read, is an error: the Binary may well be
// there.
func (b Binary) OnDisk() (bool, error) {
	if b.InstallPath == "" {
		return false, nil
	}
	_, err := os.Stat(b.InstallPath)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// ErrInvalidInstallPath reports a Binary whose recorded install path is not
// absolute or whose base name is not a valid Install-as name.
var ErrInvalidInstallPath = errors.New("invalid recorded install path")

// CheckInstallPath refuses a Binary whose recorded install path could have a
// file written or looked up outside its place: the path must be absolute and
// its base name a valid Install-as name. It is the one check of a recorded
// path, made before anything is written there or moved from there: History
// is a plain file, so what it records is not trusted. The error wraps
// ErrInvalidInstallPath.
func (b Binary) CheckInstallPath() error {
	if !filepath.IsAbs(b.InstallPath) {
		return fmt.Errorf("binary %s: %w %q: not absolute", b.DisplayName(), ErrInvalidInstallPath, b.InstallPath)
	}
	if _, err := platform.ValidateInstallName(filepath.Base(b.InstallPath)); err != nil {
		return fmt.Errorf("binary %s: %w %q: invalid Install-as name: %w", b.DisplayName(), ErrInvalidInstallPath, b.InstallPath, err)
	}
	return nil
}
