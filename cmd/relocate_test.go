package cmd

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/config"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/relocate"
)

// relocated returns the result of a Binary of acme/tool on github.com with
// status, recorded at /old/tool and bound for /new/tool.
func relocated(status relocate.Status) relocate.BinaryResult {
	return relocate.BinaryResult{Host: "github.com", Owner: "acme", Repo: "tool", Binary: "tool", From: "/old/tool", To: "/new/tool", Status: status}
}

func TestRelocateReportWritesEachBinaryAsText(t *testing.T) {
	t.Parallel()

	with := func(b relocate.BinaryResult, change func(*relocate.BinaryResult)) relocate.BinaryResult {
		change(&b)
		return b
	}
	tests := []struct {
		name   string
		binary relocate.BinaryResult
		want   string
	}{
		{name: "would move", binary: relocated(relocate.WouldMove), want: "Would move acme/tool: /old/tool -> /new/tool\n"},
		{name: "moved", binary: relocated(relocate.Moved), want: "Moved acme/tool: /old/tool -> /new/tool\n"},
		{
			name:   "moved, on another Host",
			binary: with(relocated(relocate.Moved), func(b *relocate.BinaryResult) { b.Host = "acme.ghe.com" }),
			want:   "Moved acme.ghe.com/acme/tool: /old/tool -> /new/tool\n",
		},
		{
			name:   "in place",
			binary: with(relocated(relocate.InPlace), func(b *relocate.BinaryResult) { b.From = b.To }),
			want:   "Already in place acme/tool: /new/tool\n",
		},
		{name: "missing", binary: relocated(relocate.Missing), want: "Skipped acme/tool: /old/tool is missing\n"},
		{
			name:   "missing, with no recorded path",
			binary: with(relocated(relocate.Missing), func(b *relocate.BinaryResult) { b.From, b.To = "", "" }),
			want:   "Skipped acme/tool: the recorded path is missing\n",
		},
		{name: "conflict", binary: relocated(relocate.Conflict), want: "Skipped acme/tool: conflict, /new/tool already exists\n"},
		{
			name: "invalid",
			binary: with(relocated(relocate.Invalid), func(b *relocate.BinaryResult) {
				b.From, b.To, b.Err = "bin/tool", "", errors.New(`binary tool: invalid recorded install path "bin/tool": not absolute`)
			}),
			want: "Skipped acme/tool: binary tool: invalid recorded install path \"bin/tool\": not absolute\n",
		},
		{
			name:   "failed",
			binary: with(relocated(relocate.Failed), func(b *relocate.BinaryResult) { b.Err = errors.New("installing /new/tool: permission denied") }),
			want:   "Failed acme/tool: installing /new/tool: permission denied\n",
		},
		{
			name:   "old copy not removed",
			binary: with(relocated(relocate.RemoveFailed), func(b *relocate.BinaryResult) { b.Err = fs.ErrPermission }),
			want:   "Moved acme/tool: /old/tool -> /new/tool, but the old copy could not be removed: permission denied\n  remove it yourself: sudo rm /old/tool\n",
		},
		{
			name: "old copy not removed, at a path that needs quoting",
			binary: with(relocated(relocate.RemoveFailed), func(b *relocate.BinaryResult) {
				b.From, b.Err = "/old/my tool's/tool", fs.ErrPermission
			}),
			want: "Moved acme/tool: /old/my tool's/tool -> /new/tool, but the old copy could not be removed: permission denied\n  remove it yourself: sudo rm '/old/my tool'\\''s/tool'\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			r := &relocateReport{liveReport{out: &out}}

			r.binary(tt.binary)

			if got := out.String(); got != tt.want {
				t.Errorf("output = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRelocateReportSumsUpAsText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		result  relocate.Result
		updated bool
		want    string
	}{
		{name: "installDir set", result: relocate.Result{InstallDir: "/new"}, updated: true, want: "Set installDir to /new\n"},
		{name: "dry run", result: relocate.Result{InstallDir: "/new", DryRun: true}, want: "Would set installDir to /new\n"},
		{
			name:   "blocked",
			result: relocate.Result{InstallDir: "/new", Binaries: []relocate.BinaryResult{relocated(relocate.Conflict)}},
			want:   "installDir was not changed because some binaries could not be moved; fix them and run relocate again\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			r := &relocateReport{liveReport{out: &out}}

			if err := r.finish(tt.result, tt.updated); err != nil {
				t.Fatalf("finish() error = %v", err)
			}
			if got := out.String(); got != tt.want {
				t.Errorf("output = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRelocateReportWritesJSONOnceAtTheEnd(t *testing.T) {
	t.Parallel()

	enterprise := relocated(relocate.Moved)
	enterprise.Host = "acme.ghe.com"
	failed := relocated(relocate.Failed)
	failed.Err = errors.New("installing /new/tool: permission denied")
	notRemoved := relocated(relocate.RemoveFailed)
	notRemoved.From, notRemoved.Err = "/old/my tools/tool", fs.ErrPermission
	invalid := relocated(relocate.Invalid)
	invalid.To, invalid.Err = "", errors.New("not absolute")
	result := relocate.Result{InstallDir: "/new", Binaries: []relocate.BinaryResult{enterprise, failed, notRemoved, invalid}}
	var out bytes.Buffer
	r := &relocateReport{liveReport{out: &out, json: true}}

	for _, b := range result.Binaries {
		r.binary(b)
	}
	if out.Len() != 0 {
		t.Errorf("wrote %q before the Relocation was over, want JSON written once", out.String())
	}
	if err := r.finish(result, false); err != nil {
		t.Fatalf("finish() error = %v", err)
	}

	want := `{
  "dryRun": false,
  "installDir": "/new",
  "installDirUpdated": false,
  "binaries": [
    {
      "package": "acme.ghe.com/acme/tool",
      "binary": "tool",
      "from": "/old/tool",
      "to": "/new/tool",
      "status": "moved"
    },
    {
      "package": "acme/tool",
      "binary": "tool",
      "from": "/old/tool",
      "to": "/new/tool",
      "status": "failed",
      "error": "installing /new/tool: permission denied"
    },
    {
      "package": "acme/tool",
      "binary": "tool",
      "from": "/old/my tools/tool",
      "to": "/new/tool",
      "status": "remove-failed",
      "error": "permission denied",
      "hint": "sudo rm '/old/my tools/tool'"
    },
    {
      "package": "acme/tool",
      "binary": "tool",
      "from": "/old/tool",
      "to": "",
      "status": "invalid",
      "error": "not absolute"
    }
  ]
}
`
	if got := out.String(); got != want {
		t.Errorf("output =\n%s\nwant\n%s", got, want)
	}
}

func TestRelocateReportReturnsTheFirstWriteError(t *testing.T) {
	t.Parallel()
	r := &relocateReport{liveReport{out: failingWriter{}}}

	r.binary(relocated(relocate.Moved))

	if err := r.finish(relocate.Result{InstallDir: "/new"}, true); err == nil || !strings.Contains(err.Error(), "writing output") {
		t.Errorf("finish() error = %v, want the error writing the Binary's result", err)
	}
}

// setupRelocate isolates History and config in temp directories and returns
// the old install directory (where recorded binaries live) and a new one that
// does not exist yet.
func setupRelocate(t *testing.T) (oldDir, newDir string) {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
	useTestCommandDeps(t, nil)

	root := t.TempDir()
	oldDir = filepath.Join(root, "old")
	newDir = filepath.Join(root, "new")
	setTestConfig(t, t.TempDir(), oldDir)
	return oldDir, newDir
}

func execRelocate(t *testing.T, dir string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	relocateCmd.SetOut(&out)
	err := relocateCmd.RunE(relocateCmd, []string{dir})
	return out.String(), err
}

func TestRelocateMovesBinariesAndSetsInstallDir(t *testing.T) {
	oldDir, newDir := setupRelocate(t)
	oldPath, newPath := filepath.Join(oldDir, "tool"), filepath.Join(newDir, "tool")
	writeExecutableFile(t, oldPath)
	writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "acme", "tool", "v1.0.0", "tool", "tool", oldPath)})

	out, err := execRelocate(t, newDir)
	if err != nil {
		t.Fatalf("relocate error: %v\noutput: %s", err, out)
	}

	want := "Moved acme/tool: " + oldPath + " -> " + newPath + "\nSet installDir to " + newDir + "\n"
	if out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Errorf("new copy: %v", err)
	}
	if _, err := os.Lstat(oldPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("old copy still there (%v), want it removed", err)
	}
	if got := loadHistoryRecords(t)[0].Binaries[0].InstallPath; got != newPath {
		t.Errorf("recorded install path = %q, want %q", got, newPath)
	}
	if !strings.Contains(configFileContents(t), "installDir: "+newDir) {
		t.Errorf("config file does not set installDir to %s:\n%s", newDir, configFileContents(t))
	}
	if got := config.InstallDir.In(loadTestConfig(t)); got != newDir {
		t.Errorf("configured installDir = %q, want %q", got, newDir)
	}
}

func TestRelocateKeepsInstallDirWhenBinaryIsBlocked(t *testing.T) {
	oldDir, newDir := setupRelocate(t)
	oldPath := filepath.Join(oldDir, "tool")
	writeExecutableFile(t, oldPath)
	writeExecutableFile(t, filepath.Join(newDir, "tool"))
	writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "acme", "tool", "v1.0.0", "tool", "tool", oldPath)})
	setCommandFlag(t, relocateCmd, "format", "json")

	out, err := execRelocate(t, newDir)
	if err == nil || err.Error() != "some binaries were not relocated" {
		t.Fatalf("relocate error = %v, want the Binaries that need attention to fail the command\noutput: %s", err, out)
	}

	if !strings.Contains(out, `"installDirUpdated": false`) || !strings.Contains(out, `"status": "conflict"`) {
		t.Errorf("output does not report the conflict and the unchanged installDir:\n%s", out)
	}
	if got := config.InstallDir.In(loadTestConfig(t)); got != oldDir {
		t.Errorf("configured installDir = %q, want it left at %q", got, oldDir)
	}
}

func TestRelocateDryRunWritesNoConfig(t *testing.T) {
	oldDir, newDir := setupRelocate(t)
	oldPath := filepath.Join(oldDir, "tool")
	writeExecutableFile(t, oldPath)
	writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "acme", "tool", "v1.0.0", "tool", "tool", oldPath)})
	setCommandFlag(t, relocateCmd, "dry-run", "true")
	configBefore := configFileContents(t)

	out, err := execRelocate(t, newDir)
	if err != nil {
		t.Fatalf("relocate error: %v\noutput: %s", err, out)
	}

	want := "Would move acme/tool: " + oldPath + " -> " + filepath.Join(newDir, "tool") + "\nWould set installDir to " + newDir + "\n"
	if out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	if got := configFileContents(t); got != configBefore {
		t.Errorf("dry run wrote config:\n%s\nwant it left as:\n%s", got, configBefore)
	}
}

func TestRelocateRejectsFileAsDirectory(t *testing.T) {
	_, newDir := setupRelocate(t)
	writeExecutableFile(t, newDir)
	configBefore := configFileContents(t)

	out, err := execRelocate(t, newDir)
	if err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Fatalf("relocate error = %v, want it to refuse a file\noutput: %s", err, out)
	}

	if got := configFileContents(t); out != "" || got != configBefore {
		t.Errorf("output %q, config %q; want nothing written", out, got)
	}
}

// setupReadOnlyOldCopy records a Binary in a directory the user may not
// change, and returns its path and the new directory to relocate to.
func setupReadOnlyOldCopy(t *testing.T) (oldPath, newDir string) {
	t.Helper()
	oldDir, newDir := setupRelocate(t)
	oldPath = filepath.Join(oldDir, "tool")
	writeExecutableFile(t, oldPath)
	writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "acme", "tool", "v1.0.0", "tool", "tool", oldPath)})
	makeReadOnly(t, oldDir)
	return oldPath, newDir
}

func TestRelocateRemovesOldCopyWithSudo(t *testing.T) {
	oldPath, newDir := setupReadOnlyOldCopy(t)
	setConfig(t, "installCommand", "auto")
	ran := useTestSudo(t)

	out, err := execRelocate(t, newDir)
	if err != nil {
		t.Fatalf("relocate error: %v\noutput: %s", err, out)
	}

	if want := []string{"sudo rm -f " + oldPath}; !slices.Equal(*ran, want) {
		t.Errorf("ran %q, want %q", *ran, want)
	}
	if _, err := os.Lstat(oldPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("old copy still there (%v), want it removed", err)
	}
	if want := "Moved acme/tool: " + oldPath + " -> " + filepath.Join(newDir, "tool") + "\n"; !strings.HasPrefix(out, want) {
		t.Errorf("output = %q, want it to start with %q", out, want)
	}
}

func TestRelocateKeepsOldCopyItMayNotRemove(t *testing.T) {
	tests := []struct {
		name           string
		installCommand string
		sudo           func(t *testing.T)
		wantHint       bool
	}{
		{name: "empty installCommand", sudo: func(t *testing.T) { useTestSudo(t) }, wantHint: true},
		{name: "no sudo on PATH", installCommand: "auto", sudo: func(*testing.T) {}, wantHint: true},
		{name: "Windows", installCommand: "auto", sudo: useWindowsSudo},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldPath, newDir := setupReadOnlyOldCopy(t)
			setConfig(t, "installCommand", tt.installCommand)
			tt.sudo(t)

			out, err := execRelocate(t, newDir)
			if err == nil {
				t.Errorf("relocate error = nil, want the old copy to fail the command")
			}

			if _, err := os.Lstat(oldPath); err != nil {
				t.Errorf("old copy: %v", err)
			}
			if !strings.Contains(out, "but the old copy could not be removed") {
				t.Errorf("output does not report the old copy:\n%s", out)
			}
			if got := strings.Contains(out, "\n  remove it yourself: sudo rm "+oldPath+"\n"); got != tt.wantHint || !tt.wantHint && strings.Contains(out, "sudo") {
				t.Errorf("output shows the sudo rm command = %v, want %v:\n%s", got, tt.wantHint, out)
			}
		})
	}
}

// A move that cannot be recorded in History is undone, with sudo when the new
// copy is where only sudo can delete it.
func TestRelocateUndoesMoveWithSudo(t *testing.T) {
	oldDir, newDir := setupRelocate(t)
	oldPath, newPath := filepath.Join(oldDir, "tool"), filepath.Join(newDir, "tool")
	writeExecutableFile(t, oldPath)
	historyPath := writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "acme", "tool", "v1.0.0", "tool", "tool", oldPath)})
	if err := os.Mkdir(newDir, 0o755); err != nil {
		t.Fatal(err)
	}
	makeReadOnly(t, newDir)
	makeReadOnly(t, filepath.Dir(historyPath))
	setConfig(t, "installCommand", "auto")
	ran := useTestSudo(t)

	out, err := execRelocate(t, newDir)
	if err == nil || !strings.HasPrefix(out, "Failed acme/tool: saving history") {
		t.Fatalf("relocate error = %v, output %q; want the move to fail on History", err, out)
	}

	if want := []string{"sudo install -m 755 " + oldPath + " " + newPath, "sudo rm -f " + newPath}; !slices.Equal(*ran, want) {
		t.Errorf("ran %q, want %q", *ran, want)
	}
	if _, err := os.Lstat(newPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("new copy still there (%v), want the move undone", err)
	}
	if _, err := os.Lstat(oldPath); err != nil {
		t.Errorf("old copy: %v", err)
	}
}
