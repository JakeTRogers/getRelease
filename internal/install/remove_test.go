package install

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// deniedFile returns the path of a file the user may not delete, because
// they may not write to its directory.
func deniedFile(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a user whom directory permissions stop")
	}
	path := writeSource(t)
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Error(err)
		}
	})
	return path
}

func TestRemoverDeletesWithoutSudoWhereTheUserCanWrite(t *testing.T) {
	t.Parallel()
	sudo := &fakeSudo{goos: "linux"}
	path := writeSource(t)

	if err := (Remover{Command: Auto, Sudo: sudo.sudo()}).Remove(path); err != nil {
		t.Fatalf("Remove() error: %v", err)
	}

	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("file still there (%v), want it deleted", err)
	}
	if len(sudo.ran) != 0 {
		t.Errorf("ran %q, want no sudo", sudo.ran)
	}
}

func TestRemoverUsesSudoOnlyByTheSudoRule(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		command string
		goos    string
		missing bool
		want    bool
	}{
		{name: "auto on Linux", command: "auto", goos: "linux", want: true},
		{name: "auto on macOS", command: " auto ", goos: "darwin", want: true},
		{name: "auto on Windows", command: "auto", goos: "windows"},
		{name: "auto without sudo on PATH", command: "auto", goos: "linux", missing: true},
		{name: "empty", command: "", goos: "linux"},
		{name: "custom", command: "sudo install {source} {target}", goos: "linux"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sudo := &fakeSudo{goos: tt.goos, missing: tt.missing}
			path := deniedFile(t)

			err := Remover{Command: tt.command, Sudo: sudo.sudo()}.Remove(path)

			if tt.want {
				if want := []string{"sudo", "rm", "-f", path}; err != nil || len(sudo.ran) != 1 || !slices.Equal(sudo.ran[0], want) {
					t.Errorf("Remove() error = %v, ran %q; want only %q", err, sudo.ran, want)
				}
				return
			}
			if !errors.Is(err, fs.ErrPermission) || len(sudo.ran) != 0 {
				t.Errorf("Remove() error = %v, ran %q; want the lack of permission and no sudo", err, sudo.ran)
			}
		})
	}
}

func TestRemoverNeverUsesSudoForAnotherFailure(t *testing.T) {
	t.Parallel()
	sudo := &fakeSudo{goos: "linux"}
	// Deleting a directory that is not empty fails for anyone.
	dir := filepath.Dir(writeSource(t))

	err := Remover{Command: Auto, Sudo: sudo.sudo()}.Remove(dir)

	if err == nil || errors.Is(err, fs.ErrPermission) {
		t.Errorf("Remove() error = %v, want one that is not a lack of permission", err)
	}
	if len(sudo.ran) != 0 {
		t.Errorf("ran %q, want no sudo", sudo.ran)
	}
}

func TestRemoverReportsAFailureOfSudo(t *testing.T) {
	t.Parallel()
	refused := errors.New("a password is required")
	sudo := &fakeSudo{goos: "linux", err: refused}

	err := Remover{Command: Auto, Sudo: sudo.sudo()}.Remove(deniedFile(t))

	if !errors.Is(err, refused) {
		t.Errorf("Remove() error = %v, want sudo's: %v", err, refused)
	}
}

func TestRemoveCommandIsWhatTheUserCanRun(t *testing.T) {
	t.Parallel()
	tests := []struct {
		goos, path, want string
	}{
		{goos: "linux", path: "/usr/local/bin/tool", want: "sudo rm /usr/local/bin/tool"},
		{goos: "darwin", path: "/my tool's/tool", want: `sudo rm '/my tool'\''s/tool'`},
		{goos: "windows", path: `C:\bin\tool.exe`, want: ""},
	}
	for _, tt := range tests {
		if got := (Sudo{GOOS: tt.goos}).RemoveCommand(tt.path); got != tt.want {
			t.Errorf("RemoveCommand(%q) on %s = %q, want %q", tt.path, tt.goos, got, tt.want)
		}
	}
}
