package cmd

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/config"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/lookup"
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
		{name: "would move", binary: relocated(relocate.WouldMove), want: "🔵 Would move acme/tool: /old/tool -> /new/tool\n"},
		{name: "moved", binary: relocated(relocate.Moved), want: "🚚 Moved acme/tool: /old/tool -> /new/tool\n"},
		{
			name:   "moved, on another Host",
			binary: with(relocated(relocate.Moved), func(b *relocate.BinaryResult) { b.Host = "acme.ghe.com" }),
			want:   "🚚 Moved acme.ghe.com/acme/tool: /old/tool -> /new/tool\n",
		},
		{
			name:   "in place",
			binary: with(relocated(relocate.InPlace), func(b *relocate.BinaryResult) { b.From = b.To }),
			want:   "✓  Already in place acme/tool: /new/tool\n",
		},
		{name: "missing", binary: relocated(relocate.Missing), want: "⚠️ Skipped acme/tool: /old/tool is missing\n"},
		{
			name:   "missing, with no recorded path",
			binary: with(relocated(relocate.Missing), func(b *relocate.BinaryResult) { b.From, b.To = "", "" }),
			want:   "⚠️ Skipped acme/tool: the recorded path is missing\n",
		},
		{name: "conflict", binary: relocated(relocate.Conflict), want: "🔴 Skipped acme/tool: conflict, /new/tool already exists\n"},
		{
			name: "invalid",
			binary: with(relocated(relocate.Invalid), func(b *relocate.BinaryResult) {
				b.From, b.To, b.Err = "bin/tool", "", errors.New(`binary tool: invalid recorded install path "bin/tool": not absolute`)
			}),
			want: "🔴 Skipped acme/tool: binary tool: invalid recorded install path \"bin/tool\": not absolute\n",
		},
		{
			name:   "failed",
			binary: with(relocated(relocate.Failed), func(b *relocate.BinaryResult) { b.Err = errors.New("installing /new/tool: permission denied") }),
			want:   "🔴 Failed acme/tool: installing /new/tool: permission denied\n",
		},
		{
			name:   "old copy not removed",
			binary: with(relocated(relocate.RemoveFailed), func(b *relocate.BinaryResult) { b.Err = fs.ErrPermission }),
			want:   "🔴 Moved acme/tool: /old/tool -> /new/tool, but the old copy could not be removed: permission denied\n  remove it yourself: sudo rm /old/tool\n",
		},
		{
			name: "old copy not removed, at a path that needs quoting",
			binary: with(relocated(relocate.RemoveFailed), func(b *relocate.BinaryResult) {
				b.From, b.Err = "/old/my tool's/tool", fs.ErrPermission
			}),
			want: "🔴 Moved acme/tool: /old/my tool's/tool -> /new/tool, but the old copy could not be removed: permission denied\n  remove it yourself: sudo rm '/old/my tool'\\''s/tool'\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			r := &relocateReport{out: &out}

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
		saveErr error
		want    string
	}{
		{name: "installDir set", result: relocate.Result{InstallDir: "/new"}, want: "🔧 Set installDir to /new\n"},
		{name: "dry run", result: relocate.Result{InstallDir: "/new", DryRun: true}, want: "🔵 Would set installDir to /new\n"},
		{
			name:   "blocked",
			result: relocate.Result{InstallDir: "/new", Binaries: []relocate.BinaryResult{relocated(relocate.Conflict)}},
			want:   "⚠️ installDir was not changed because some binaries could not be moved; fix them and run relocate again\n",
		},
		{
			name:    "config not saved, with an old copy not removed",
			result:  relocate.Result{InstallDir: "/new", Binaries: []relocate.BinaryResult{relocated(relocate.RemoveFailed)}},
			saveErr: fs.ErrPermission,
			want:    "⚠️ installDir was not changed because the config could not be saved; fix that and run relocate again\n",
		},
		{
			name: "Binaries Shadowed and not on PATH",
			result: relocate.Result{InstallDir: "/new", Lookup: lookup.Findings{
				Shadowed:  []lookup.Shadowed{{Name: "bat", InstallPath: "/new/bat", By: "/usr/bin/bat"}, {Name: "fd", InstallPath: "/new/fd", By: "/opt/fd"}},
				NotOnPath: []string{"/new/gh", "/new/jq"},
			}},
			want: `🔧 Set installDir to /new
⚠️ Note: bat on your PATH is /usr/bin/bat, not /new/bat
⚠️ Note: fd on your PATH is /opt/fd, not /new/fd
⚠️ Note: /new is not on your PATH; add it to run what is installed there by name
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			// One buffer for both, as on a terminal.
			r := &relocateReport{out: &out, errOut: &out}

			if err := r.finish(tt.result, tt.saveErr); err != nil {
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
	result := relocate.Result{
		InstallDir: "/new",
		Binaries:   []relocate.BinaryResult{enterprise, failed, notRemoved, invalid},
		Lookup: lookup.Findings{
			Shadowed:  []lookup.Shadowed{{Name: "tool", InstallPath: "/new/tool.exe", By: "/usr/bin/tool.cmd"}},
			NotOnPath: []string{"/new/toolctl", "/new/toold"},
		},
	}
	var out, errOut bytes.Buffer
	r := &relocateReport{out: &out, errOut: &errOut, json: true}

	for _, b := range result.Binaries {
		r.binary(b)
	}
	if out.Len() != 0 {
		t.Errorf("wrote %q before the Relocation was over, want JSON written once", out.String())
	}
	if err := r.finish(result, nil); err != nil {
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
  ],
  "shadowed": [
    {
      "installPath": "/new/tool.exe",
      "by": "/usr/bin/tool.cmd"
    }
  ],
  "notOnPath": [
    "/new/toolctl",
    "/new/toold"
  ]
}
`
	if got := out.String(); got != want {
		t.Errorf("output =\n%s\nwant\n%s", got, want)
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr = %q, want no note", errOut.String())
	}
}

func TestRelocateReportReturnsTheFirstWriteError(t *testing.T) {
	t.Parallel()
	r := &relocateReport{out: failingWriter{}}

	r.binary(relocated(relocate.Moved))

	if err := r.finish(relocate.Result{InstallDir: "/new"}, nil); err == nil || !strings.Contains(err.Error(), "writing output") {
		t.Errorf("finish() error = %v, want the error writing the Binary's result", err)
	}
}

// setupRelocate isolates History and config in temp directories and returns
// the old install directory (where recorded binaries live) and a new one that
// does not exist yet.
func setupRelocate(t *testing.T) (oldDir, newDir string) {
	t.Helper()
	useTestCommandDeps(t, nil)

	root := t.TempDir()
	oldDir = filepath.Join(root, "old")
	newDir = filepath.Join(root, "new")
	setTestConfig(t, t.TempDir(), oldDir)
	// Left set, these would take what a later test has the root command write.
	t.Cleanup(func() {
		relocateCmd.SetOut(nil)
		relocateCmd.SetErr(nil)
	})
	return oldDir, newDir
}

func execRelocate(t *testing.T, dir string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	relocateCmd.SetOut(&out)
	relocateCmd.SetErr(&errOut)
	err = relocateCmd.RunE(relocateCmd, []string{dir})
	return out.String(), errOut.String(), err
}

func TestRelocateMovesBinariesAndSetsInstallDir(t *testing.T) {
	oldDir, newDir := setupRelocate(t)

	assertRelocates(t, newDir, oldDir, newDir)
}

// TestRelocateTakesADotForTheCurrentDirectory checks that the current directory
// can still be named, now that an empty argument is refused.
func TestRelocateTakesADotForTheCurrentDirectory(t *testing.T) {
	oldDir, newDir := setupRelocate(t)
	if err := os.Mkdir(newDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(newDir)

	assertRelocates(t, ".", oldDir, newDir)
}

// assertRelocates records a Binary in oldDir and checks that relocate, given
// arg, moves it to newDir and makes that the configured Install directory. It
// runs the root command, so that arg is validated as the user's would be.
func assertRelocates(t *testing.T, arg, oldDir, newDir string) {
	t.Helper()
	oldPath, newPath := filepath.Join(oldDir, "tool"), filepath.Join(newDir, "tool")
	usePath(newDir)
	writeExecutableFile(t, oldPath)
	writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "acme", "tool", "v1.0.0", "tool", "tool", oldPath)})

	out, err := executeRoot(t, "relocate", arg)
	if err != nil {
		t.Fatalf("getRelease relocate %s error: %v\noutput: %s", arg, err, out)
	}

	want := "🚚 Moved acme/tool: " + oldPath + " -> " + newPath + "\n🔧 Set installDir to " + newDir + "\n"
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

	out, _, err := execRelocate(t, newDir)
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

// TestRelocateLeavesTheModeOfTheOriginalAlone checks that a Relocation does not
// make a Binary executable before installCommand has it, as an Install does: it
// is an installed file, which stays where it is when the move fails.
func TestRelocateLeavesTheModeOfTheOriginalAlone(t *testing.T) {
	oldDir, newDir := setupRelocate(t)
	setConfig(t, "installCommand", "ln -s {source} {target}")
	oldPath := filepath.Join(oldDir, "tool")
	writeExecutableFile(t, oldPath)
	if err := os.Chmod(oldPath, 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "acme", "tool", "v1.0.0", "tool", "tool", oldPath)})

	if out, _, err := execRelocate(t, newDir); err == nil {
		t.Fatalf("relocate error = nil, want the link to the old copy refused\noutput: %s", out)
	}
	after, err := os.Stat(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	if after.Mode() != before.Mode() {
		t.Errorf("mode of %s = %v, want it left at %v", oldPath, after.Mode(), before.Mode())
	}
}

// TestRelocateReportsBinariesWhenConfigCannotBeSaved checks that a Relocation
// whose config cannot be saved still reports the Binaries it moved, fails with
// the config error, and is finished by relocate once the config can be written.
func TestRelocateReportsBinariesWhenConfigCannotBeSaved(t *testing.T) {
	tests := []struct {
		format    string
		want      string
		wantAgain string
	}{
		{
			format: "text",
			want: `🚚 Moved acme/tool: {{OLD}}/tool -> {{NEW}}/tool
⚠️ installDir was not changed because the config could not be saved; fix that and run relocate again
`,
			wantAgain: `✓  Already in place acme/tool: {{NEW}}/tool
🔧 Set installDir to {{NEW}}
`,
		},
		{
			format: "json",
			want: `{
  "dryRun": false,
  "installDir": "{{NEW}}",
  "installDirUpdated": false,
  "binaries": [
    {
      "package": "acme/tool",
      "binary": "tool",
      "from": "{{OLD}}/tool",
      "to": "{{NEW}}/tool",
      "status": "moved"
    }
  ]
}
`,
			wantAgain: `{
  "dryRun": false,
  "installDir": "{{NEW}}",
  "installDirUpdated": true,
  "binaries": [
    {
      "package": "acme/tool",
      "binary": "tool",
      "from": "{{NEW}}/tool",
      "to": "{{NEW}}/tool",
      "status": "in-place"
    }
  ]
}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.format, func(t *testing.T) {
			oldDir, newDir := setupRelocate(t)
			usePath(newDir)
			oldPath, newPath := filepath.Join(oldDir, "tool"), filepath.Join(newDir, "tool")
			writeExecutableFile(t, oldPath)
			writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "acme", "tool", "v1.0.0", "tool", "tool", oldPath)})
			setCommandFlag(t, relocateCmd, "format", tt.format)
			configDir := filepath.Dir(testConfigStore(t).Path())
			makeReadOnly(t, configDir)
			placeholders := strings.NewReplacer(oldDir, "{{OLD}}", newDir, "{{NEW}}")

			out, _, err := execRelocate(t, newDir)
			if err == nil || !strings.HasPrefix(err.Error(), "saving config: ") {
				t.Errorf("relocate error = %v, want the error saving the config", err)
			}
			if got := placeholders.Replace(out); got != tt.want {
				t.Errorf("output =\n%s\nwant\n%s", got, tt.want)
			}
			if got := loadHistoryRecords(t)[0].Binaries[0].InstallPath; got != newPath {
				t.Errorf("recorded install path = %q, want %q", got, newPath)
			}
			if got := config.InstallDir.In(loadTestConfig(t)); got != oldDir {
				t.Errorf("configured installDir = %q, want it left at %q", got, oldDir)
			}

			if err := os.Chmod(configDir, 0o755); err != nil {
				t.Fatal(err)
			}
			out, _, err = execRelocate(t, newDir)
			if err != nil {
				t.Errorf("relocate again error = %v, want it to succeed", err)
			}
			if got := placeholders.Replace(out); got != tt.wantAgain {
				t.Errorf("output again =\n%s\nwant\n%s", got, tt.wantAgain)
			}
			if got := config.InstallDir.In(loadTestConfig(t)); got != newDir {
				t.Errorf("configured installDir after running again = %q, want %q", got, newDir)
			}
		})
	}
}

func TestRelocateDryRunWritesNoConfig(t *testing.T) {
	oldDir, newDir := setupRelocate(t)
	oldPath := filepath.Join(oldDir, "tool")
	writeExecutableFile(t, oldPath)
	writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "acme", "tool", "v1.0.0", "tool", "tool", oldPath)})
	setCommandFlag(t, relocateCmd, "dry-run", "true")
	configBefore := configFileContents(t)

	out, _, err := execRelocate(t, newDir)
	if err != nil {
		t.Fatalf("relocate error: %v\noutput: %s", err, out)
	}

	want := "🔵 Would move acme/tool: " + oldPath + " -> " + filepath.Join(newDir, "tool") + "\n🔵 Would set installDir to " + newDir + "\n"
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

	out, _, err := execRelocate(t, newDir)
	if err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Fatalf("relocate error = %v, want it to refuse a file\noutput: %s", err, out)
	}

	if got := configFileContents(t); out != "" || got != configBefore {
		t.Errorf("output %q, config %q; want nothing written", out, got)
	}
}

// TestRelocateRefusesAnEmptyArgument gives relocate an empty value for the
// directory, as an unset shell variable does, which it once took for the current
// one. The command fails, saying that the argument was empty, and does nothing.
func TestRelocateRefusesAnEmptyArgument(t *testing.T) {
	for _, flags := range [][]string{nil, {"--dry-run"}, {"--format", "json"}, {"--dry-run", "--format", "json"}} {
		args := append([]string{"relocate", ""}, flags...)
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			oldDir, _ := setupRelocate(t)
			oldPath, cwd := filepath.Join(oldDir, "tool"), t.TempDir()
			t.Chdir(cwd)
			writeExecutableFile(t, oldPath)
			historyPath := writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "acme", "tool", "v1.0.0", "tool", "tool", oldPath)})
			historyBefore, err := os.ReadFile(historyPath)
			if err != nil {
				t.Fatal(err)
			}
			configBefore := configFileContents(t)

			out, err := executeRoot(t, args...)
			if err == nil || !strings.HasPrefix(err.Error(), "the directory argument was given an empty value") {
				t.Errorf("getRelease %q error = %v, want one that says the directory argument was given an empty value", args, err)
			}
			if status, _ := exitStatus(err); status != 1 {
				t.Errorf("exit status = %d, want 1", status)
			}
			if out != "" {
				t.Errorf("output = %q, want none", out)
			}
			if _, err := os.Stat(oldPath); err != nil {
				t.Errorf("the recorded Binary: %v", err)
			}
			if entries, err := os.ReadDir(cwd); err != nil || len(entries) != 0 {
				t.Errorf("the current directory has %v (error: %v), want nothing put there", entries, err)
			}
			if after, err := os.ReadFile(historyPath); err != nil || !bytes.Equal(after, historyBefore) {
				t.Errorf("History = %s (error: %v), want it left at %s", after, err, historyBefore)
			}
			if got := configFileContents(t); got != configBefore {
				t.Errorf("config =\n%s\nwant it left at\n%s", got, configBefore)
			}
		})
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

	out, _, err := execRelocate(t, newDir)
	if err != nil {
		t.Fatalf("relocate error: %v\noutput: %s", err, out)
	}

	if want := []string{"sudo rm -f " + oldPath}; !slices.Equal(*ran, want) {
		t.Errorf("ran %q, want %q", *ran, want)
	}
	if _, err := os.Lstat(oldPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("old copy still there (%v), want it removed", err)
	}
	if want := "🚚 Moved acme/tool: " + oldPath + " -> " + filepath.Join(newDir, "tool") + "\n"; !strings.HasPrefix(out, want) {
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

			out, _, err := execRelocate(t, newDir)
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

	out, _, err := execRelocate(t, newDir)
	if err == nil || !strings.HasPrefix(out, "🔴 Failed acme/tool: saving history") {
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

// TestRelocateSaysWhatTypingABinarysNameRuns checks that relocate and its dry
// run say what keeps the Binaries in the new Install directory from being run by
// name, as notes on stderr or as JSON, and succeed all the same. Two Packages,
// acme/tool and acme/other, are in the old directory.
func TestRelocateSaysWhatTypingABinarysNameRuns(t *testing.T) {
	tests := []struct {
		name  string
		flags map[string]string
		// path holds the directories on PATH, as lookupDirs names them. {{OLD}}
		// is the old directory.
		path       []string
		wantStderr string
		// wantJSON is what was found, with --format json.
		wantJSON any
	}{
		{name: "on PATH", path: []string{"{{BIN}}", "{{OTHER}}"}},
		{name: "off PATH", path: []string{"{{OLD}}"}, wantStderr: notOnPathNote},
		{name: "a Shadowed Binary", path: []string{"{{OTHER}}", "{{BIN}}"}, wantStderr: shadowedNote},
		{name: "a Shadowed Binary, and another off PATH", path: []string{"{{OTHER}}"}, wantStderr: shadowedNote + notOnPathNote},
		{name: "dry run on PATH", flags: map[string]string{"dry-run": "true"}, path: []string{"{{OTHER}}", "{{BIN}}"}},
		{name: "dry run off PATH", flags: map[string]string{"dry-run": "true"}, path: []string{"{{OTHER}}"}, wantStderr: notOnPathNote},
		{name: "on PATH, as JSON", flags: map[string]string{"format": "json"}, path: []string{"{{BIN}}"}, wantJSON: foundJSON{}},
		{
			name: "a Shadowed Binary, and another off PATH, as JSON", flags: map[string]string{"format": "json"}, path: []string{"{{OTHER}}"},
			wantJSON: foundJSON{Shadowed: []map[string]string{{"installPath": "{{BIN}}/tool", "by": "{{OTHER}}/tool"}}, NotOnPath: []string{"{{BIN}}/other"}},
		},
		{
			name: "dry run off PATH, as JSON", flags: map[string]string{"format": "json", "dry-run": "true"}, path: []string{"{{OTHER}}"},
			wantJSON: foundJSON{NotOnPath: []string{"{{BIN}}/tool", "{{BIN}}/other"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldDir, newDir := setupRelocate(t)
			otherDir := t.TempDir()
			writeExecutableFile(t, filepath.Join(otherDir, "tool"))
			var pkgs []history.Package
			for _, name := range []string{"tool", "other"} {
				path := filepath.Join(oldDir, name)
				writeExecutableFile(t, path)
				pkgs = append(pkgs, newHistoryRecord(name, "acme", name, "v1.0.0", name, name, path))
			}
			writeHistoryRecords(t, pkgs)
			for name, value := range tt.flags {
				setCommandFlag(t, relocateCmd, name, value)
			}
			dirs := lookupDirs{"{{OLD}}": oldDir, "{{BIN}}": newDir, "{{OTHER}}": otherDir}
			dirs.usePath(tt.path...)

			out, errOut, err := execRelocate(t, newDir)
			if err != nil {
				t.Errorf("relocate error = %v, want it to succeed", err)
			}
			dirs.assertReport(t, out, errOut, tt.wantStderr, tt.wantJSON)
		})
	}
}

// TestRelocateAgainRepeatsNotesUntilTheyAreFixed checks relocate on a Binary
// that stays in place.
func TestRelocateAgainRepeatsNotesUntilTheyAreFixed(t *testing.T) {
	oldDir, newDir := setupRelocate(t)
	oldPath, newPath := filepath.Join(oldDir, "tool"), filepath.Join(newDir, "tool")
	writeExecutableFile(t, oldPath)
	writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "acme", "tool", "v1.0.0", "tool", "tool", oldPath)})
	elsewhere := t.TempDir()
	writeExecutableFile(t, filepath.Join(elsewhere, "tool"))
	if _, _, err := execRelocate(t, newDir); err != nil {
		t.Fatalf("relocate error: %v", err)
	}

	runs := []struct {
		path       []string
		wantStderr string
	}{
		{path: nil, wantStderr: "⚠️ Note: " + newDir + " is not on your PATH; add it to run what is installed there by name\n"},
		{path: []string{elsewhere, newDir}, wantStderr: "⚠️ Note: tool on your PATH is " + filepath.Join(elsewhere, "tool") + ", not " + newPath + "\n"},
		{path: []string{newDir, elsewhere}},
	}
	for _, run := range runs {
		usePath(run.path...)

		out, errOut, err := execRelocate(t, newDir)
		if err != nil || !strings.HasPrefix(out, "✓  Already in place acme/tool: "+newPath+"\n") {
			t.Errorf("with PATH %q: relocate error = %v, stdout = %q; want the Binary left in place", run.path, err, out)
		}
		if errOut != run.wantStderr {
			t.Errorf("with PATH %q: stderr = %q, want %q", run.path, errOut, run.wantStderr)
		}
	}
}

// relocate succeeds when the notes are all it cannot write.
func TestRelocateSucceedsWhenNotesCannotBeWritten(t *testing.T) {
	oldDir, newDir := setupRelocate(t)
	oldPath := filepath.Join(oldDir, "tool")
	writeExecutableFile(t, oldPath)
	writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "acme", "tool", "v1.0.0", "tool", "tool", oldPath)})
	usePath()
	var out bytes.Buffer
	relocateCmd.SetOut(&out)
	relocateCmd.SetErr(failingWriter{})

	if err := relocateCmd.RunE(relocateCmd, []string{newDir}); err != nil {
		t.Errorf("relocate error = %v, want it to succeed", err)
	}
	if want := "🚚 Moved acme/tool: " + oldPath + " -> " + filepath.Join(newDir, "tool") + "\n🔧 Set installDir to " + newDir + "\n"; out.String() != want {
		t.Errorf("stdout = %q, want %q", out.String(), want)
	}
}

// When the config cannot be saved and the report cannot be written either,
// relocate returns both errors, whether or not a Binary needs attention too.
func TestRelocateReturnsBothConfigAndWriteErrors(t *testing.T) {
	_, newDir := setupReadOnlyOldCopy(t)
	makeReadOnly(t, filepath.Dir(testConfigStore(t).Path()))
	relocateCmd.SetOut(failingWriter{})
	relocateCmd.SetErr(io.Discard)

	err := relocateCmd.RunE(relocateCmd, []string{newDir})

	if err == nil || !strings.HasPrefix(err.Error(), "saving config: ") || !strings.HasSuffix(err.Error(), "\nwriting output: disk full") {
		t.Errorf("relocate error = %v, want the errors saving the config and writing the report", err)
	}
}

// An old copy that cannot be deleted and comes first on PATH Shadows the new
// one. relocate says so beside how to delete it, and fails as it does without
// the note.
func TestRelocateNotesOldCopyThatShadowsTheNewOne(t *testing.T) {
	oldPath, newDir := setupReadOnlyOldCopy(t)
	usePath(filepath.Dir(oldPath), newDir)

	out, errOut, err := execRelocate(t, newDir)
	if err == nil || err.Error() != "some binaries were not relocated" {
		t.Errorf("relocate error = %v, want the old copy to fail the command", err)
	}
	if !strings.Contains(out, "\n  remove it yourself: sudo rm "+oldPath+"\n") {
		t.Errorf("stdout does not say how to delete the old copy:\n%s", out)
	}
	if want := "⚠️ Note: tool on your PATH is " + oldPath + ", not " + filepath.Join(newDir, "tool") + "\n"; errOut != want {
		t.Errorf("stderr = %q, want %q", errOut, want)
	}
}
