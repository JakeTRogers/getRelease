package install

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeSudo stands in for the system's sudo, so that no test runs the real
// one. It records each command it is asked to run and fails it with err.
type fakeSudo struct {
	goos    string
	missing bool
	err     error
	ran     [][]string
}

// sudo returns the Sudo that f stands in for.
func (f *fakeSudo) sudo() Sudo {
	return Sudo{
		GOOS: f.goos,
		LookPath: func(file string) (string, error) {
			if f.missing {
				return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
			}
			return "/usr/bin/" + file, nil
		},
		Exec: func(argv ...string) error {
			f.ran = append(f.ran, argv)
			return f.err
		},
	}
}

func TestAutoInstallerCopiesWithoutSudoWhereTheUserCanWrite(t *testing.T) {
	t.Parallel()
	sudo := &fakeSudo{goos: "linux", missing: true}
	target := filepath.Join(t.TempDir(), "tool")

	if err := (&AutoInstaller{Sudo: sudo.sudo()}).Install(writeSource(t), target); err != nil {
		t.Fatalf("Install() error: %v", err)
	}

	if got, err := os.ReadFile(target); err != nil || string(got) != "new" {
		t.Errorf("target = %q, %v; want the source's contents", got, err)
	}
	if len(sudo.ran) != 0 {
		t.Errorf("sudo ran %q, want it left alone", sudo.ran)
	}
}

// deniedTarget returns a path in a directory the user may not write to.
func deniedTarget(t *testing.T) string {
	t.Helper()
	return filepath.Join(readOnlyDir(t), "tool")
}

// unreachableTarget returns a path in a directory the user may not even look
// for, as /root/bin is for anyone but root.
func unreachableTarget(t *testing.T) string {
	t.Helper()
	parent := readOnlyDir(t)
	if err := os.Chmod(parent, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(parent, 0o755); err != nil {
			t.Error(err)
		}
	})
	return filepath.Join(parent, "bin", "tool")
}

func TestAutoInstallerUsesSudoWhereTheUserMayNotWrite(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		goos   string
		target func(t *testing.T) string
	}{
		{name: "read-only directory on Linux", goos: "linux", target: deniedTarget},
		{name: "read-only directory on macOS", goos: "darwin", target: deniedTarget},
		{name: "directory the user cannot reach", goos: "linux", target: unreachableTarget},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sudo := &fakeSudo{goos: tt.goos}
			source, target := writeSource(t), tt.target(t)

			if err := (&AutoInstaller{Sudo: sudo.sudo()}).Install(source, target); err != nil {
				t.Fatalf("Install() error: %v", err)
			}

			want := []string{"sudo", "install", "-m", "755", source, target}
			if len(sudo.ran) != 1 || !slices.Equal(sudo.ran[0], want) {
				t.Errorf("ran %q, want only %q", sudo.ran, want)
			}
		})
	}
}

// TestAutoInstallerGivesSudoTheCleanedPaths checks that sudo installs to the
// path the copy was denied, whatever form the path was given in.
func TestAutoInstallerGivesSudoTheCleanedPaths(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// uncleaned returns another form of path.
		uncleaned func(t *testing.T, path string) string
	}{
		{
			name:      "a trailing separator",
			uncleaned: func(_ *testing.T, path string) string { return path + "/" },
		},
		{
			name: "a link followed by ..",
			uncleaned: func(t *testing.T, path string) string {
				dir := t.TempDir()
				if err := os.Symlink(t.TempDir(), filepath.Join(dir, "link")); err != nil {
					t.Fatal(err)
				}
				up := strings.Repeat("/..", strings.Count(dir, "/")+1)
				return dir + "/link" + up + path
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sudo := &fakeSudo{goos: "linux"}
			source, target := writeSource(t), deniedTarget(t)

			if err := (&AutoInstaller{Sudo: sudo.sudo()}).Install(tt.uncleaned(t, source), tt.uncleaned(t, target)); err != nil {
				t.Fatalf("Install() error: %v", err)
			}

			want := []string{"sudo", "install", "-m", "755", source, target}
			if len(sudo.ran) != 1 || !slices.Equal(sudo.ran[0], want) {
				t.Errorf("ran %q, want only %q", sudo.ran, want)
			}
		})
	}
}

func TestAutoInstallerReportsAFailureOfSudo(t *testing.T) {
	t.Parallel()
	refused := errors.New("a password is required")
	sudo := &fakeSudo{goos: "linux", err: refused}

	err := (&AutoInstaller{Sudo: sudo.sudo()}).Install(writeSource(t), deniedTarget(t))

	if !errors.Is(err, refused) {
		t.Errorf("Install() error = %v, want sudo's: %v", err, refused)
	}
}

// TestAutoInstallerShowsHowToCreateAMissingDirectory checks that a directory
// that is missing is not taken for one that `sudo install` can write to.
func TestAutoInstallerShowsHowToCreateAMissingDirectory(t *testing.T) {
	t.Parallel()
	for name, missing := range map[string]bool{"with sudo": false, "without sudo": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			sudo := &fakeSudo{goos: "linux", missing: missing}
			dir := filepath.Join(readOnlyDir(t), "bin")

			err := (&AutoInstaller{Sudo: sudo.sudo()}).Install(writeSource(t), filepath.Join(dir, "tool"))

			if err == nil || !strings.HasPrefix(err.Error(), "creating directory "+dir+": ") || !strings.HasSuffix(err.Error(), "create it yourself: sudo mkdir -p "+dir) {
				t.Errorf("Install() error = %v, want only that %s cannot be created, and the command that does", err, dir)
			}
			if len(sudo.ran) != 0 {
				t.Errorf("ran %q, want no sudo", sudo.ran)
			}
		})
	}
}

// The user cannot tell whether a directory they may not look for is there, so
// sudo is tried, and its failure comes with how to create the directory.
func TestAutoInstallerShowsHowToCreateADirectorySudoDoesNotFind(t *testing.T) {
	t.Parallel()
	notFound := errors.New("install: cannot create regular file: No such file or directory")
	sudo := &fakeSudo{goos: "linux", err: notFound}
	target := unreachableTarget(t)

	err := (&AutoInstaller{Sudo: sudo.sudo()}).Install(writeSource(t), target)

	if want := "sudo mkdir -p " + filepath.Dir(target); !errors.Is(err, notFound) || !strings.Contains(err.Error(), want) {
		t.Errorf("Install() error = %v, want sudo's failure and %q", err, want)
	}
}

func TestAutoInstallerWithoutSudoSaysHowToUseAnotherDirectory(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// installer returns the Installer under test, made from auto.
		installer func(auto Installer) Installer
		want      string
	}{
		{
			name:      "for a first Install",
			installer: func(auto Installer) Installer { return auto },
			want:      ": getRelease config set installDir ~/.local/bin",
		},
		{name: "for a Binary that is already installed", installer: ForInstalled, want: ": getRelease relocate ~/.local/bin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sudo := &fakeSudo{goos: "linux", missing: true}
			target := deniedTarget(t)

			err := tt.installer(&AutoInstaller{Sudo: sudo.sudo()}).Install(writeSource(t), target)

			if !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("Install() error = %v, want a lack of permission", err)
			}
			if !strings.HasPrefix(err.Error(), "cannot write to "+filepath.Dir(target)+": ") || !strings.HasSuffix(err.Error(), tt.want) {
				t.Errorf("Install() error = %q, want it to name %s and end in %q", err, filepath.Dir(target), tt.want)
			}
			if len(sudo.ran) != 0 {
				t.Errorf("ran %q, want nothing without sudo on PATH", sudo.ran)
			}
		})
	}
}

func TestForInstalledLeavesOtherInstallersAlone(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"", "cp {source} {target}"} {
		if inst := NewInstaller(command, Sudo{}); ForInstalled(inst) != inst {
			t.Errorf("ForInstalled() of the Installer for %q is another one, want the same", command)
		}
	}
}

// TestAutoInstallerReturnsTheErrorOfTheCopy covers the failures that sudo is
// no answer to: the error is the one the built-in copy alone gives.
func TestAutoInstallerReturnsTheErrorOfTheCopy(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		goos  string
		setup func(t *testing.T) (source, target string)
		want  error
	}{
		{
			name:  "no permission, on Windows",
			goos:  "windows",
			setup: func(t *testing.T) (string, string) { return writeSource(t), deniedTarget(t) },
			want:  fs.ErrPermission,
		},
		{
			name: "no permission to read the source",
			goos: "linux",
			setup: func(t *testing.T) (string, string) {
				readOnlyDir(t) // skips where file modes stop nobody
				source := writeSource(t)
				if err := os.Chmod(source, 0); err != nil {
					t.Fatal(err)
				}
				return source, filepath.Join(t.TempDir(), "tool")
			},
			want: fs.ErrPermission,
		},
		{
			name: "a directory in the target's place",
			goos: "linux",
			setup: func(t *testing.T) (string, string) {
				target := filepath.Join(t.TempDir(), "tool")
				if err := os.Mkdir(target, 0o755); err != nil {
					t.Fatal(err)
				}
				return writeSource(t), target
			},
			want: fs.ErrExist,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sudo := &fakeSudo{goos: tt.goos}
			source, target := tt.setup(t)

			err := (&AutoInstaller{Sudo: sudo.sudo()}).Install(source, target)

			if !errors.Is(err, tt.want) {
				t.Errorf("Install() error = %v, want %v", err, tt.want)
			}
			if err != nil && strings.Contains(err.Error(), "installDir") {
				t.Errorf("Install() error = %q, want no advice on installDir", err)
			}
			if len(sudo.ran) != 0 {
				t.Errorf("ran %q, want no sudo", sudo.ran)
			}
		})
	}
}
