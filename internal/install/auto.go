package install

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

// Auto is the command that has NewInstaller use sudo only when the user may
// not write to the Binary's directory.
const Auto = "auto"

// IsAuto reports whether command is Auto.
func IsAuto(command string) bool {
	return strings.TrimSpace(command) == Auto
}

// AutoInstaller installs with the built-in copy, and with sudo when the user
// may not write to the target's directory.
type AutoInstaller struct {
	// Sudo runs the install command the copy is replaced with.
	Sudo Sudo
	// installed is set by ForInstalled.
	installed bool
}

// ForInstalled returns installer for putting Binaries of a Package that is
// already in History on disk, in an Upgrade or a Relocation. Changing
// installDir does not move those, so where installer would suggest that, the
// one returned suggests a Relocation instead.
func ForInstalled(installer Installer) Installer {
	auto, ok := installer.(*AutoInstaller)
	if !ok {
		return installer
	}
	return &AutoInstaller{Sudo: auto.Sudo, installed: true}
}

// elsewhere returns the command that has getRelease use a directory the user
// can write to.
func (ai *AutoInstaller) elsewhere() string {
	if ai.installed {
		return "getRelease relocate ~/.local/bin"
	}
	return "getRelease config set installDir ~/.local/bin"
}

// Install copies source to target as CopyInstaller does. Only when the user
// lacks the permission to write to target's directory does it run
// `sudo install` instead, or, without sudo on PATH, say how to use another
// directory. Every other failure is returned as it is, and so is that
// one where sudo is not supported. A missing directory that the user may not
// create is such an other failure: sudo install would not create it either.
func (ai *AutoInstaller) Install(source, target string) error {
	err := (&CopyInstaller{}).Install(source, target)
	var denied *targetDeniedError
	if !errors.As(err, &denied) || !ai.Sudo.Supported() {
		return err
	}
	// The copy cleaned its paths, so sudo is given the same ones: uncleaned,
	// they can name another file, or a directory to install into.
	source, target = filepath.Clean(source), filepath.Clean(target)
	if !ai.Sudo.OnPath() {
		return fmt.Errorf("cannot write to %s: %w; sudo is not on PATH either, so use a directory you can write to: %s", filepath.Dir(target), err, ai.elsewhere())
	}
	if sudoErr := ai.Sudo.Run("install", "-m", "755", source, target); sudoErr != nil {
		return fmt.Errorf("%w; tried because: %w", sudoErr, err)
	}
	return nil
}

// targetDeniedError is a failure to write to the directory of an install's
// target that the user lacks the permission for. It sets that failure apart
// from a lack of permission to read the source, which is not a reason to
// install with other rights.
type targetDeniedError struct {
	err error
}

func (e *targetDeniedError) Error() string { return e.err.Error() }

func (e *targetDeniedError) Unwrap() error { return e.err }

// writingTarget returns err, met writing to the directory of an install's
// target, as a targetDeniedError when it is a lack of permission.
func writingTarget(err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return &targetDeniedError{err: err}
	}
	return err
}
