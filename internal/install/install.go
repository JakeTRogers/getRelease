// Package install provides binary installation via configurable commands.
package install

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"github.com/JakeTRogers/getRelease/v2/internal/shell"
)

// Installer installs a binary from source to target, creating target's
// directory when it is missing.
type Installer interface {
	Install(source, target string) error
}

// CommandInstaller executes a configured command template to perform installation.
// The template may include the placeholders {source} and {target} which will be
// substituted with the validated, absolute paths.
type CommandInstaller struct {
	// Command is the command template to run, for example:
	//   "sudo install -m 755 {source} {target}"
	Command string
}

// Install runs the configured command with {source} and {target} substituted.
// It performs strict path validation and uses os/exec without shell interpretation.
// The target's directory is created first when it is missing.
func (ci *CommandInstaller) Install(source, target string) error {
	slog.Debug("CommandInstaller.Install starting", "command", ci.Command, "source", source, "target", target)
	if strings.TrimSpace(ci.Command) == "" {
		return fmt.Errorf("command installer: no command configured")
	}

	src, err := validatePath(source)
	if err != nil {
		return fmt.Errorf("invalid source: %w", err)
	}
	tgt, err := validatePath(target)
	if err != nil {
		return fmt.Errorf("invalid target: %w", err)
	}

	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("stat source: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("source is a directory")
	}

	tokens := strings.Fields(ci.Command)
	if len(tokens) == 0 {
		return fmt.Errorf("command installer: empty command template")
	}

	for i, tok := range tokens {
		tok = strings.ReplaceAll(tok, "{source}", src)
		tok = strings.ReplaceAll(tok, "{target}", tgt)
		tokens[i] = tok
	}

	// A command that runs as another user may reach or create a directory
	// getRelease cannot, as `sudo install -D` does, so a directory that could
	// not be created only matters when the command fails too.
	dirErr := createDir(filepath.Dir(tgt))
	if errors.Is(dirErr, errNotDirectory) {
		return dirErr
	}

	err = execute(tokens...)
	if err != nil && dirErr != nil {
		err = fmt.Errorf("%w; %w", err, dirErr)
	}
	return err
}

// execute runs argv without a shell and waits for it to end. The error of a
// command that fails holds the command and its output.
func execute(argv ...string) error {
	line := strings.Join(argv, " ")
	slog.Debug("executing command", "argv", line)
	out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput()
	output := strings.TrimSpace(string(out))
	if err != nil {
		return fmt.Errorf("execute command %q: %w (output: %s)", line, err, output)
	}

	slog.Debug("command completed", "output", output)
	return nil
}

// CopyInstaller copies the file from source to target and sets mode 0755.
// It never uses sudo.
type CopyInstaller struct{}

// Install creates target's directory when it is missing, copies the source
// file to a temporary file beside target and renames that into place with
// mode 0755. Replacing the directory entry rather than rewriting target works
// while the old binary is running (an in-place write fails with "text file
// busy" on Linux), and a failed copy leaves the existing target untouched
// instead of truncated.
func (ci *CopyInstaller) Install(source, target string) (err error) {
	slog.Debug("CopyInstaller.Install starting", "source", source, "target", target)

	src, err := validatePath(source)
	if err != nil {
		return fmt.Errorf("invalid source: %w", err)
	}
	tgt, err := validatePath(target)
	if err != nil {
		return fmt.Errorf("invalid target: %w", err)
	}

	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("stat source: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("source is a directory")
	}

	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open source: %w", err)
	}
	defer func() {
		if cerr := in.Close(); cerr != nil {
			slog.Warn("closing source file failed", "source", src, "err", cerr)
		}
	}()

	if err := createDir(filepath.Dir(tgt)); err != nil {
		// A directory the user may not even look for can be there all the
		// same, so what they lack is the permission to write to it.
		if _, statErr := os.Stat(filepath.Dir(tgt)); errors.Is(statErr, fs.ErrPermission) {
			return writingTarget(err)
		}
		return err
	}

	// The temp file must be in the target's directory so the rename stays on
	// one filesystem and is atomic.
	tmp, err := os.CreateTemp(filepath.Dir(tgt), "."+filepath.Base(tgt)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", writingTarget(err))
	}
	tmpPath := tmp.Name()
	defer func() {
		if err != nil {
			if rerr := os.Remove(tmpPath); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
				err = errors.Join(err, fmt.Errorf("remove temp file: %w", rerr))
			}
		}
	}()

	if _, err := io.Copy(tmp, in); err != nil {
		return fmt.Errorf("copy data: %w", errors.Join(err, tmp.Close()))
	}
	if err := tmp.Chmod(0o755); err != nil {
		return fmt.Errorf("chmod temp file: %w", errors.Join(err, tmp.Close()))
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, tgt); err != nil {
		return fmt.Errorf("replace target: %w", writingTarget(err))
	}

	slog.Debug("CopyInstaller completed", "target", tgt)
	return nil
}

// NewInstaller returns the Installer for command: an AutoInstaller when it is
// Auto, a CopyInstaller when it is empty, and otherwise a CommandInstaller with
// command as its template. Only an AutoInstaller has a use for sudo.
func NewInstaller(command string, sudo Sudo) Installer {
	switch {
	case IsAuto(command):
		return &AutoInstaller{Sudo: sudo}
	case strings.TrimSpace(command) == "":
		return &CopyInstaller{}
	}
	return &CommandInstaller{Command: command}
}

// errNotDirectory is in the error createDir returns when something other than
// a directory is in the way.
var errNotDirectory = errors.New("is not a directory")

// createDir creates dir, parents included, unless it is there. Its error says
// what is in the way, or shows the command that creates dir.
func createDir(dir string) error {
	err := os.MkdirAll(dir, 0o755)
	if err == nil {
		return nil
	}
	if path := nonDirectory(dir); path != "" {
		return fmt.Errorf("%s %w", path, errNotDirectory)
	}
	// The *fs.PathError may name a parent of dir, so only its cause is kept.
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		err = pathErr.Err
	}
	return fmt.Errorf("creating directory %s: %w; create it yourself: %s", dir, err, createDirCommand(dir))
}

// createDirCommand returns the command the user can run to create dir,
// parents included.
func createDirCommand(dir string) string {
	if !SystemSudo().Supported() {
		return `mkdir "` + dir + `"`
	}
	return "sudo mkdir -p " + shell.Quote(dir)
}

// EnsureExecutable gives the file an Installer put at path an executable bit
// when it has none, for each of those who may read it: a command such as cp
// keeps the mode of a file it writes over. A mode with such a bit is left as it
// is, and so is a file that cannot be examined, as when a command run with sudo
// put it in a directory the user may not enter. Windows has no such bit. When
// the mode cannot be changed, the error shows the command that does.
func EnsureExecutable(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	// The Installers cleaned the path, and uncleaned it can name another file.
	path = filepath.Clean(path)
	info, err := os.Stat(path)
	if err != nil {
		slog.Debug("cannot tell whether the installed file is executable", "path", path, "err", err)
		return nil
	}
	mode := info.Mode()
	if !mode.IsRegular() || mode&0o111 != 0 {
		return nil
	}
	mode |= (mode & 0o444) >> 2
	err = os.Chmod(path, mode)
	// The message names path already, so only the cause is kept.
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		err = pathErr.Err
	}
	if err != nil {
		return fmt.Errorf("making %s executable: %w; make it executable yourself: sudo chmod %o %s", path, err, mode.Perm(), shell.Quote(path))
	}
	return nil
}

// nonDirectory returns what keeps dir from being a directory: dir itself or
// the nearest parent that exists, when that is a file or a link that leads
// nowhere. It returns nothing when that is a directory.
func nonDirectory(dir string) string {
	for {
		info, err := os.Stat(dir)
		if err == nil {
			if info.IsDir() {
				return ""
			}
			return dir
		}
		if _, lerr := os.Lstat(dir); lerr == nil && errors.Is(err, fs.ErrNotExist) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// validatePath ensures the provided path is absolute, contains no control
// characters or null bytes, and does not contain any ".." elements after
// cleaning. It returns the cleaned path on success.
func validatePath(p string) (string, error) {
	if p == "" {
		return "", fmt.Errorf("path is empty")
	}
	if strings.IndexByte(p, 0) != -1 {
		return "", fmt.Errorf("path contains null byte")
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("path contains control character")
		}
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("path must be absolute")
	}
	clean := filepath.Clean(p)
	if slices.Contains(strings.Split(clean, string(os.PathSeparator)), "..") {
		return "", fmt.Errorf("path must not contain .. elements")
	}
	return clean, nil
}
