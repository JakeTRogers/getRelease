package install

import (
	"errors"
	"io/fs"
	"os"

	"github.com/JakeTRogers/getRelease/v2/internal/shell"
)

// Remover deletes installed files. It holds the one rule for when getRelease
// deletes with sudo.
type Remover struct {
	// Command is the installCommand setting. Only Auto allows sudo.
	Command string
	// Sudo runs the rm that a direct deletion is replaced with.
	Sudo Sudo
}

// Remove deletes the file at path, or the link there rather than what it
// points at. Only when the user lacks the permission to, and Command is Auto,
// does it run `sudo rm -f` instead, where sudo is supported and on PATH. Every
// other failure is returned as it is.
//
// The -f is for a file that is already gone from a directory the user may not
// search: only rm can tell that it is, and it must not count as a failure.
func (r Remover) Remove(path string) error {
	err := os.Remove(path)
	if !errors.Is(err, fs.ErrPermission) || !IsAuto(r.Command) || !r.Sudo.Supported() || !r.Sudo.OnPath() {
		return err
	}
	return r.Sudo.RunInstead(err, "rm", "-f", path)
}

// RemoveCommand returns the command the user can run in a POSIX shell to
// delete the file at path themselves, or nothing where sudo is not supported.
func (s Sudo) RemoveCommand(path string) string {
	if !s.Supported() {
		return ""
	}
	return "sudo rm " + shell.Quote(path)
}
