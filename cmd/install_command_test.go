package cmd

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/history"
)

// TestDefaultInstallCommand checks that install, upgrade and relocate use sudo
// only for a directory the user may not write to when installCommand is not
// set.
func TestDefaultInstallCommand(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file modes do not hold the user back")
	}
	commands := []struct {
		name string
		// elsewhere is what the command suggests to the user when it needs a
		// sudo that is not there.
		elsewhere string
		// run has the command put cli/tool in binDir, and returns what it
		// printed.
		run func(t *testing.T, binDir string) (string, error)
	}{
		{name: "install", elsewhere: "getRelease config set installDir ~/.local/bin", run: func(t *testing.T, _ string) (string, error) {
			out, _, err := runCommand(t, false, []string{"cli/tool"}, nil)
			return out, err
		}},
		{name: "upgrade", elsewhere: "getRelease relocate ~/.local/bin", run: func(t *testing.T, binDir string) (string, error) {
			writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", filepath.Join(binDir, "tool"))})
			out, _, err := runCommand(t, true, []string{"tool"}, nil)
			return out, err
		}},
		{name: "relocate", elsewhere: "getRelease relocate ~/.local/bin", run: func(t *testing.T, binDir string) (string, error) {
			oldPath := filepath.Join(t.TempDir(), "tool")
			writeExecutableFile(t, oldPath)
			writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", oldPath)})
			return execRelocate(t, binDir)
		}},
	}
	for _, command := range commands {
		// setup returns the directory the command is to put the Binary in.
		setup := func(t *testing.T, mode os.FileMode) (binDir string) {
			t.Helper()
			t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
			useTestCommandDeps(t, latestV2Client(t))
			binDir = filepath.Join(t.TempDir(), "bin")
			if err := os.Mkdir(binDir, mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Chmod(binDir, 0o755); err != nil {
					t.Error(err)
				}
			})
			setTestConfig(t, filepath.Join(t.TempDir(), "downloads"), binDir)
			if _, err := testConfigStore(t).Reset("installCommand"); err != nil {
				t.Fatal(err)
			}
			return binDir
		}
		checkInstalled := func(t *testing.T, binDir string) {
			t.Helper()
			path := filepath.Join(binDir, "tool")
			if _, err := os.Stat(path); err != nil {
				t.Errorf("installed Binary: %v", err)
			}
			if pkgs := loadHistoryRecords(t); len(pkgs) != 1 || pkgs[0].Binaries[0].InstallPath != path {
				t.Errorf("History = %+v, want the Binary at %s", pkgs, path)
			}
		}

		t.Run(command.name+" to a writable directory", func(t *testing.T) {
			binDir := setup(t, 0o755)

			if _, err := command.run(t, binDir); err != nil {
				t.Fatalf("error without sudo on PATH: %v", err)
			}
			checkInstalled(t, binDir)
		})

		t.Run(command.name+" to a read-only directory", func(t *testing.T) {
			binDir := setup(t, 0o555)
			ran := useTestSudo(t)

			if _, err := command.run(t, binDir); err != nil {
				t.Fatalf("error: %v", err)
			}
			checkInstalled(t, binDir)
			if len(*ran) != 1 || !strings.HasPrefix((*ran)[0], "sudo install -m 755 ") || !strings.HasSuffix((*ran)[0], " "+filepath.Join(binDir, "tool")) {
				t.Errorf("ran %q, want one sudo install -m 755 of the Binary", *ran)
			}
		})

		t.Run(command.name+" to a read-only directory without sudo", func(t *testing.T) {
			binDir := setup(t, 0o555)

			out, err := command.run(t, binDir)
			if err == nil {
				t.Fatal("error = nil, want the Binary not to be installed")
			}
			// relocate says why in its report, and the others in the error.
			if said := out + err.Error() + "\n"; !strings.Contains(said, "cannot write to "+binDir+":") || !strings.Contains(said, ": "+command.elsewhere+"\n") {
				t.Errorf("output and error = %q, want them to name %s and suggest %q", said, binDir, command.elsewhere)
			}
			if _, err := os.Lstat(filepath.Join(binDir, "tool")); err == nil {
				t.Error("the Binary is in the read-only directory")
			}
		})
	}
}
