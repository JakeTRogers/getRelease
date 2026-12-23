package cmd

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/github/githubtest"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
)

// TestDefaultInstallCommand checks that install, upgrade and relocate use sudo
// only for a directory the user may not write to when installCommand is not
// set.
func TestDefaultInstallCommand(t *testing.T) {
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
			out, _, err := execRelocate(t, binDir)
			return out, err
		}},
	}
	for _, command := range commands {
		// setup returns the directory the command is to put the Binary in.
		setup := func(t *testing.T) (binDir string) {
			t.Helper()
			useTestCommandDeps(t, toolAtV2("tool_linux_amd64"))
			binDir = filepath.Join(t.TempDir(), "bin")
			if err := os.Mkdir(binDir, 0o755); err != nil {
				t.Fatal(err)
			}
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
			binDir := setup(t)

			if _, err := command.run(t, binDir); err != nil {
				t.Fatalf("error without sudo on PATH: %v", err)
			}
			checkInstalled(t, binDir)
		})

		t.Run(command.name+" to a read-only directory", func(t *testing.T) {
			binDir := setup(t)
			makeReadOnly(t, binDir)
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
			binDir := setup(t)
			makeReadOnly(t, binDir)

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

// zipOfPlainFile returns a zip archive that holds a script at path, and does
// not mark it as executable.
func zipOfPlainFile(t *testing.T, path string) []byte {
	t.Helper()

	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	w, err := zw.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(githubtest.Script)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}

// TestInstallCommandThatKeepsTheMode checks that install and upgrade leave a
// Binary that can be run when installCommand copies or links the file without
// setting its mode, from an Asset that does not say it is executable.
func TestInstallCommandThatKeepsTheMode(t *testing.T) {
	assets := []struct{ name, asset string }{
		{name: "bare binary", asset: "tool_linux_amd64"},
		{name: "zip", asset: "tool_linux_amd64.zip"},
	}
	runs := []struct {
		name    string
		upgrade bool
		args    []string
	}{
		{name: "install", args: []string{"cli/tool"}},
		{name: "upgrade", upgrade: true, args: []string{"tool"}},
	}
	for _, command := range []string{"cp {source} {target}", "ln -s {source} {target}"} {
		for _, asset := range assets {
			for _, run := range runs {
				t.Run(run.name+" of a "+asset.name+" with "+command, func(t *testing.T) {
					gh := toolAtV2(asset.asset)
					gh.Content = map[string][]byte{"tool_linux_amd64.zip": zipOfPlainFile(t, "tool")}
					useTestCommandDeps(t, gh)
					binDir := t.TempDir()
					setTestConfig(t, filepath.Join(t.TempDir(), "downloads"), binDir)
					setConfig(t, "installCommand", command)
					// A link leads to the download.
					setConfig(t, "keepDownloads", "true")
					path := filepath.Join(binDir, "tool")
					if run.upgrade {
						// The Binary itself is gone, since ln -s refuses to
						// replace one that is there.
						writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "cli", "tool", "v1.0.0", asset.asset, "tool", path)})
					}

					if _, _, err := runCommand(t, run.upgrade, run.args, nil); err != nil {
						t.Fatalf("error = %v, want the Binary installed", err)
					}
					assertExecutable(t, path)
				})
			}
		}
	}
}

// TestInstallCommandOverABinaryNobodyMayRun checks that install and upgrade
// make a Binary executable that installCommand leaves without an executable
// bit, as cp does with one it writes over, for those who may read it. They
// leave alone a mode with such a bit.
func TestInstallCommandOverABinaryNobodyMayRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no mode that says who may run a file")
	}
	modes := []struct {
		name, command string
		before, want  os.FileMode
	}{
		{name: "cp over a file all may read", command: "cp {source} {target}", before: 0o644, want: 0o755},
		{name: "cp over a file its owner may read", command: "cp {source} {target}", before: 0o600, want: 0o700},
		{name: "cp over a file its owner may run", command: "cp {source} {target}", before: 0o744, want: 0o744},
		{name: "a command that sets the mode", command: "install -m 700 {source} {target}", before: 0o644, want: 0o700},
	}
	runs := []struct {
		name    string
		upgrade bool
		args    []string
	}{
		{name: "reinstall", args: []string{"cli/tool"}},
		{name: "upgrade", upgrade: true, args: []string{"tool"}},
	}
	for _, mode := range modes {
		for _, run := range runs {
			t.Run(run.name+" with "+mode.name, func(t *testing.T) {
				useTestCommandDeps(t, toolAtV2("tool_linux_amd64"))
				binDir := t.TempDir()
				setTestConfig(t, filepath.Join(t.TempDir(), "downloads"), binDir)
				setConfig(t, "installCommand", mode.command)
				path := filepath.Join(binDir, "tool")
				writeExecutableFile(t, path)
				if err := os.Chmod(path, mode.before); err != nil {
					t.Fatal(err)
				}
				writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", path)})

				if _, _, err := runCommand(t, run.upgrade, run.args, nil); err != nil {
					t.Fatalf("error = %v, want the Binary installed", err)
				}
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				if got := info.Mode().Perm(); got != mode.want {
					t.Errorf("mode of the Binary = %v, want %v", got, mode.want)
				}
				if tag := loadHistoryRecords(t)[0].Tag; tag != "v2.0.0" {
					t.Errorf("History has cli/tool at %s, want v2.0.0", tag)
				}
			})
		}
	}
}

// TestBinaryThatCannotBeMadeExecutable checks that install and upgrade fail
// when installCommand leaves a Binary that nobody may run and that getRelease
// may not change the mode of, and show the command that does.
func TestBinaryThatCannotBeMadeExecutable(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has a file whose mode nobody can change")
	}
	runs := []struct {
		name    string
		upgrade bool
		args    []string
		before  []history.Package
	}{
		{name: "install", args: []string{"cli/tool"}},
		{name: "upgrade", upgrade: true, args: []string{"tool"}, before: []history.Package{newHistoryRecord("a1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", "")}},
	}
	for _, run := range runs {
		t.Run(run.name, func(t *testing.T) {
			useTestCommandDeps(t, toolAtV2("tool_linux_amd64"))
			binDir := filepath.Join(t.TempDir(), "my tools")
			path := filepath.Join(binDir, "tool")
			setTestConfig(t, filepath.Join(t.TempDir(), "downloads"), binDir)
			// Even root may not change the mode of this file, which is 444.
			setConfig(t, "installCommand", "ln -sf /proc/self/status {target}")
			for i := range run.before {
				run.before[i].Binaries[0].InstallPath = path
			}
			writeHistoryRecords(t, run.before)

			out, errOut, err := runCommand(t, run.upgrade, run.args, nil)

			want := "making " + path + " executable: operation not permitted; make it executable yourself: sudo chmod 555 '" + path + "'"
			if err == nil || !strings.HasSuffix(err.Error(), want) {
				t.Errorf("error = %v, want it to end with %q", err, want)
			}
			if said := out + errOut; strings.Contains(said, "Installed ") || strings.Contains(said, "Upgraded ") {
				t.Errorf("stdout:\n%s\nstderr:\n%s\nwant no success reported", out, errOut)
			}
			if after := loadHistoryRecords(t); len(after) != len(run.before) || len(after) != 0 && after[0].Tag != "v1.0.0" {
				t.Errorf("History = %+v, want it left as it was", after)
			}
		})
	}
}

// TestUpgradeMakesTheFileItInstalledExecutable checks that an upgrade changes
// the mode of the file that installCommand wrote, where the recorded path could
// be taken for that of another file: installCommand is given it cleaned.
func TestUpgradeMakesTheFileItInstalledExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no mode that says who may run a file")
	}
	useTestCommandDeps(t, toolAtV2("tool_linux_amd64"))
	binDir, otherDir := t.TempDir(), t.TempDir()
	setTestConfig(t, filepath.Join(t.TempDir(), "downloads"), binDir)
	setConfig(t, "installCommand", "cp {source} {target}")
	installed, other := filepath.Join(binDir, "tool"), filepath.Join(otherDir, "tool")
	for _, path := range []string{installed, other} {
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.Mkdir(filepath.Join(otherDir, "sub"), 0o755), os.Symlink(filepath.Join(otherDir, "sub"), filepath.Join(binDir, "link"))); err != nil {
		t.Fatal(err)
	}
	writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", binDir+"/link/../tool")})

	if _, _, err := runCommand(t, true, []string{"tool"}, nil); err != nil {
		t.Fatalf("error = %v, want the Binary installed", err)
	}
	assertExecutable(t, installed)
	info, err := os.Stat(other)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o644 {
		t.Errorf("mode of the other file = %v, want it left at %v", got, os.FileMode(0o644))
	}
}
