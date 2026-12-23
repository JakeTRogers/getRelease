package history

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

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

// Installed reports whether the Binary counts as still installed. It is the
// one "still installed" rule: a Binary that OnDisk finds does, and so does one
// for which OnDisk returns an error, since it may well be there. The exception
// is the error for a file in the place of one of the Binary's parent
// directories, which shows that the Binary is gone.
func (b Binary) Installed() bool {
	installed, _ := b.examine()
	return installed
}

// examine applies the rule of Installed. For a Binary that counts as still
// installed only because it cannot be examined, it also returns the error that
// says why.
func (b Binary) examine() (installed bool, err error) {
	onDisk, err := b.OnDisk()
	if errors.Is(err, syscall.ENOTDIR) {
		return false, nil
	}
	return onDisk || err != nil, err
}

// OnDisk reports whether the Binary's recorded install path, followed through
// links, names a file. A Binary with no recorded path, with nothing at it, or
// with a link there that leads nowhere is not on disk. A path that cannot be
// examined for another reason is an error, such as one in a directory that may
// not be read. So is one with a file in the place of a parent directory, except
// on Windows, where nothing is at it. Installed says what an error means for
// the Binary.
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
