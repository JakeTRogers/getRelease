package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/selector"
)

// setupUninstall isolates History and config in temp directories and puts each
// of names on disk. It returns the directory they are in.
func setupUninstall(t *testing.T, names ...string) (binDir string) {
	t.Helper()
	useTestCommandDeps(t, nil)
	binDir = filepath.Join(t.TempDir(), "bin")
	for _, name := range names {
		writeExecutableFile(t, filepath.Join(binDir, name))
	}
	return binDir
}

// execUninstall runs uninstall as the command line would, with flags set and
// args as its arguments, and returns its output with binDir as {{BIN}}.
func execUninstall(t *testing.T, binDir string, args []string, flags map[string]string) (string, error) {
	t.Helper()
	cmd := &cobra.Command{}
	addUninstallFlags(cmd)
	for name, value := range flags {
		if err := cmd.Flags().Set(name, value); err != nil {
			t.Fatalf("set %s: %v", name, err)
		}
	}
	var out bytes.Buffer
	cmd.SetOut(&out)
	err := uninstallCmd.Args(cmd, args)
	if err == nil {
		err = runUninstall(cmd, args)
	}
	return strings.ReplaceAll(out.String(), binDir, "{{BIN}}"), err
}

// toolWith returns the Package acme/tool with a Binary in binDir for each of
// names.
func toolWith(binDir string, names ...string) history.Package {
	pkg := newHistoryRecord("a1", "acme", "tool", "v1.0.0", names[0], names[0], filepath.Join(binDir, names[0]))
	for _, name := range names[1:] {
		pkg.Binaries = append(pkg.Binaries, history.Binary{Name: name, InstalledAs: name, InstallPath: filepath.Join(binDir, name)})
	}
	return pkg
}

func assertGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s still there (%v), want it deleted", path, err)
	}
}

func assertThere(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("want %s left alone: %v", path, err)
	}
}

func TestUninstallTakesEveryTargetForm(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		flags map[string]string
	}{
		{name: "binary name", args: []string{"tool"}},
		{name: "owner/repo", args: []string{"acme/tool"}},
		{name: "host/owner/repo", args: []string{"acme.ghe.com/acme/tool"}},
		{name: "--owner and --repo", flags: map[string]string{"owner": "acme", "repo": "tool"}},
		{name: "--owner, --repo and --host", flags: map[string]string{"owner": "acme", "repo": "tool", "host": "acme.ghe.com"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			binDir := setupUninstall(t, "tool", "helper")
			pkg := toolWith(binDir, "tool", "helper")
			pkg.Host = "acme.ghe.com"
			pkg.PinLevel = history.PinPatch
			writeHistoryRecords(t, []history.Package{pkg})

			out, err := execUninstall(t, binDir, tt.args, tt.flags)
			if err != nil {
				t.Fatalf("uninstall error: %v\noutput: %s", err, out)
			}

			want := "🗑️ Deleted tool: {{BIN}}/tool\n🗑️ Deleted helper: {{BIN}}/helper\n🗑️ Removed acme.ghe.com/acme/tool from history\n"
			if out != want {
				t.Errorf("output = %q, want %q", out, want)
			}
			assertGone(t, filepath.Join(binDir, "tool"))
			assertGone(t, filepath.Join(binDir, "helper"))
			if pkgs := loadHistoryRecords(t); len(pkgs) != 0 {
				t.Errorf("History = %+v, want it empty", pkgs)
			}
		})
	}
}

func TestUninstallFindsABinaryWithoutItsExe(t *testing.T) {
	binDir := setupUninstall(t, "tool.exe")
	writeHistoryRecords(t, []history.Package{toolWith(binDir, "tool.exe")})

	out, err := execUninstall(t, binDir, []string{"tool"}, nil)
	if err != nil {
		t.Fatalf("uninstall error: %v\noutput: %s", err, out)
	}
	assertGone(t, filepath.Join(binDir, "tool.exe"))
	if pkgs := loadHistoryRecords(t); len(pkgs) != 0 {
		t.Errorf("History = %+v, want it empty", pkgs)
	}
}

func TestUninstallTakesNoRecordID(t *testing.T) {
	binDir := setupUninstall(t, "tool")
	writeHistoryRecords(t, []history.Package{toolWith(binDir, "tool")})

	if _, err := execUninstall(t, binDir, []string{"a1"}, nil); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("uninstall error = %v, want %v", err, history.ErrNotFound)
	}
	assertThere(t, filepath.Join(binDir, "tool"))
}

func TestUninstallAsksWhichPackageABinaryNameMeans(t *testing.T) {
	setup := func(t *testing.T) string {
		binDir := setupUninstall(t, "tool", "fork-tool")
		fork := newHistoryRecord("b2", "fork", "tool", "v1.0.0", "tool", "tool", filepath.Join(binDir, "fork-tool"))
		writeHistoryRecords(t, []history.Package{toolWith(binDir, "tool"), fork})
		return binDir
	}

	t.Run("on a terminal", func(t *testing.T) {
		binDir := setup(t)
		selectItems = func([]string, string) (int, error) { return 1, nil }

		if out, err := execUninstall(t, binDir, []string{"tool"}, nil); err != nil || !strings.HasSuffix(out, "🗑️ Removed fork/tool from history\n") {
			t.Errorf("uninstall error = %v, output %q; want the chosen fork/tool uninstalled", err, out)
		}
		assertThere(t, filepath.Join(binDir, "tool"))
		assertGone(t, filepath.Join(binDir, "fork-tool"))
	})

	t.Run("without one", func(t *testing.T) {
		binDir := setup(t)
		selectItems = func([]string, string) (int, error) { return 0, selector.ErrNotInteractive }

		_, err := execUninstall(t, binDir, []string{"tool"}, nil)
		if _, ok := errors.AsType[*history.AmbiguousError](err); !ok {
			t.Errorf("uninstall error = %v, want the ambiguity", err)
		}
		assertThere(t, filepath.Join(binDir, "tool"))
		assertThere(t, filepath.Join(binDir, "fork-tool"))
	})
}

func TestUninstallRefusedIsAnErrorInBothFormats(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			binDir := setupUninstall(t, "tool")
			pkg := toolWith(binDir, "tool", "helper")
			pkg.Binaries[1].InstallPath = "bin/helper"
			writeHistoryRecords(t, []history.Package{pkg})

			out, err := execUninstall(t, binDir, []string{"acme/tool"}, map[string]string{"format": format})
			if err == nil || !strings.Contains(err.Error(), `"bin/helper"`) || out != "" {
				t.Errorf("uninstall error = %v, output %q; want only an error that names the path", err, out)
			}
			assertThere(t, filepath.Join(binDir, "tool"))
			if pkgs := loadHistoryRecords(t); len(pkgs) != 1 {
				t.Errorf("History = %+v, want it unchanged", pkgs)
			}
		})
	}
}

func TestUninstallFollowsTheSudoRule(t *testing.T) {
	setup := func(t *testing.T, installCommand string) (binDir, path string) {
		t.Helper()
		binDir = setupUninstall(t, "tool")
		writeHistoryRecords(t, []history.Package{toolWith(binDir, "tool")})
		makeReadOnly(t, binDir)
		setConfig(t, "installCommand", installCommand)
		return binDir, filepath.Join(binDir, "tool")
	}

	t.Run("auto runs sudo rm", func(t *testing.T) {
		binDir, path := setup(t, "auto")
		ran := useTestSudo(t)

		if out, err := execUninstall(t, binDir, []string{"tool"}, nil); err != nil {
			t.Fatalf("uninstall error: %v\noutput: %s", err, out)
		}

		if len(*ran) != 1 || !strings.HasPrefix((*ran)[0], "sudo rm ") || !strings.HasSuffix((*ran)[0], " "+path) {
			t.Errorf("ran %q, want one sudo rm of %s", *ran, path)
		}
		assertGone(t, path)
		if pkgs := loadHistoryRecords(t); len(pkgs) != 0 {
			t.Errorf("History = %+v, want it empty", pkgs)
		}
	})

	const (
		failed = "🔴 Failed tool: remove {{BIN}}/tool: permission denied\n"
		hint   = "  delete it yourself: sudo rm {{BIN}}/tool\n"
		stays  = "⚠️ acme/tool stays in history because some binaries could not be deleted; fix them and run uninstall again\n"
	)
	for _, tt := range []struct {
		name           string
		installCommand string
		sudo           func(t *testing.T)
		want           string
	}{
		{name: "auto without sudo on PATH", installCommand: "auto", sudo: func(*testing.T) {}, want: failed + hint + stays},
		{name: "empty", want: failed + hint + stays},
		{name: "custom", installCommand: "sudo install {source} {target}", want: failed + hint + stays},
		{name: "auto on Windows", installCommand: "auto", sudo: useWindowsSudo, want: failed + stays},
	} {
		t.Run(tt.name+" never runs it", func(t *testing.T) {
			binDir, path := setup(t, tt.installCommand)
			ran := &[]string{}
			if tt.sudo != nil {
				tt.sudo(t)
			} else {
				ran = useTestSudo(t)
			}

			out, err := execUninstall(t, binDir, []string{"tool"}, nil)
			if err == nil || err.Error() != "some binaries were not deleted" {
				t.Errorf("uninstall error = %v, want the Binary that is left to fail the command", err)
			}
			if out != tt.want {
				t.Errorf("output = %q, want %q", out, tt.want)
			}
			if len(*ran) != 0 {
				t.Errorf("ran %q, want no sudo", *ran)
			}
			assertThere(t, path)
			if pkgs := loadHistoryRecords(t); len(pkgs) != 1 {
				t.Errorf("History = %+v, want the Package still there", pkgs)
			}
		})
	}
}

// A Binary that an earlier run deleted from a directory the user may not
// search does not look missing, and must not keep the next run from finishing.
func TestUninstallAgainFinishesWhereTheUserMayNotSearch(t *testing.T) {
	binDir := setupUninstall(t, "tool", "helper")
	writeHistoryRecords(t, []history.Package{toolWith(binDir, "tool", "helper")})
	makeReadOnly(t, binDir)
	if err := os.Chmod(binDir, 0); err != nil {
		t.Fatal(err)
	}
	setConfig(t, "installCommand", "auto")
	useTestSudo(t)
	working := systemSudo()
	refusing := working
	refusing.Exec = func(argv ...string) error {
		if filepath.Base(argv[len(argv)-1]) == "helper" {
			return errors.New("a password is required")
		}
		return working.Exec(argv...)
	}

	useSudo(refusing)
	if out, err := execUninstall(t, binDir, []string{"tool"}, nil); err == nil || !strings.HasPrefix(out, "🗑️ Deleted tool: {{BIN}}/tool\n🔴 Failed helper: ") {
		t.Fatalf("first uninstall error = %v, output %q; want only helper to fail", err, out)
	}
	useSudo(working)
	out, err := execUninstall(t, binDir, []string{"tool"}, nil)
	if err != nil {
		t.Fatalf("second uninstall error: %v\noutput: %s", err, out)
	}

	if err := os.Chmod(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	assertGone(t, filepath.Join(binDir, "tool"))
	assertGone(t, filepath.Join(binDir, "helper"))
	if pkgs := loadHistoryRecords(t); len(pkgs) != 0 {
		t.Errorf("History = %+v, want it empty", pkgs)
	}
}

func TestUninstallSkipsWhatIsMissingOrShared(t *testing.T) {
	binDir := setupUninstall(t, "shared")
	pkg := toolWith(binDir, "shared", "gone")
	pkg.Binaries = append(pkg.Binaries, history.Binary{Name: "unrecorded"})
	fork := newHistoryRecord("b2", "fork", "tool", "v1.0.0", "shared", "shared", filepath.Join(binDir, "shared"))
	writeHistoryRecords(t, []history.Package{pkg, fork})

	out, err := execUninstall(t, binDir, []string{"acme/tool"}, nil)
	if err != nil {
		t.Fatalf("uninstall error: %v\noutput: %s", err, out)
	}

	want := "⚪ Kept shared: {{BIN}}/shared also belongs to fork/tool\n" +
		"⚠️ Skipped gone: {{BIN}}/gone is missing\n" +
		"⚠️ Skipped unrecorded: the recorded path is missing\n" +
		"🗑️ Removed acme/tool from history\n"
	if out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	assertThere(t, filepath.Join(binDir, "shared"))
	if pkgs := loadHistoryRecords(t); len(pkgs) != 1 || pkgs[0].ID != "b2" {
		t.Errorf("History = %+v, want only fork/tool", pkgs)
	}
}

func TestUninstallDryRunChangesNothing(t *testing.T) {
	binDir := setupUninstall(t, "tool")
	writeHistoryRecords(t, []history.Package{toolWith(binDir, "tool")})
	makeReadOnly(t, binDir)
	setConfig(t, "installCommand", "auto")
	ran := useTestSudo(t)

	out, err := execUninstall(t, binDir, []string{"tool"}, map[string]string{"dry-run": "true"})
	if err != nil {
		t.Fatalf("uninstall error: %v\noutput: %s", err, out)
	}

	if want := "🔵 Would delete tool: {{BIN}}/tool\n🔵 Would remove acme/tool from history\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	if len(*ran) != 0 {
		t.Errorf("ran %q, want no sudo", *ran)
	}
	assertThere(t, filepath.Join(binDir, "tool"))
	if pkgs := loadHistoryRecords(t); len(pkgs) != 1 {
		t.Errorf("History = %+v, want it unchanged", pkgs)
	}
}

func TestUninstallWritesJSON(t *testing.T) {
	setup := func(t *testing.T) string {
		binDir := setupUninstall(t, "tool", "shared")
		pkg := toolWith(binDir, "tool", "shared")
		fork := newHistoryRecord("b2", "fork", "tool", "v1.0.0", "shared", "shared", filepath.Join(binDir, "shared"))
		writeHistoryRecords(t, []history.Package{pkg, fork})
		return binDir
	}
	const kept = `,
    {
      "binary": "shared",
      "path": "{{BIN}}/shared",
      "status": "kept",
      "keptFor": [
        "fork/tool"
      ]
    }
  ]
}
`
	tests := []struct {
		name     string
		readOnly bool
		dryRun   string
		wantErr  bool
		want     string
	}{
		{name: "success", dryRun: "false", want: `{
  "dryRun": false,
  "package": "acme/tool",
  "removedFromHistory": true,
  "binaries": [
    {
      "binary": "tool",
      "path": "{{BIN}}/tool",
      "status": "deleted"
    }` + kept},
		{name: "partial failure", readOnly: true, dryRun: "false", wantErr: true, want: `{
  "dryRun": false,
  "package": "acme/tool",
  "removedFromHistory": false,
  "binaries": [
    {
      "binary": "tool",
      "path": "{{BIN}}/tool",
      "status": "failed",
      "error": "remove {{BIN}}/tool: permission denied",
      "hint": "sudo rm {{BIN}}/tool"
    }` + kept},
		{name: "dry run", dryRun: "true", want: `{
  "dryRun": true,
  "package": "acme/tool",
  "removedFromHistory": false,
  "binaries": [
    {
      "binary": "tool",
      "path": "{{BIN}}/tool",
      "status": "would-delete"
    }` + kept},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			binDir := setup(t)
			if tt.readOnly {
				makeReadOnly(t, binDir)
			}

			out, err := execUninstall(t, binDir, []string{"acme/tool"}, map[string]string{"format": "json", "dry-run": tt.dryRun})

			if (err != nil) != tt.wantErr {
				t.Errorf("uninstall error = %v, want an error %v", err, tt.wantErr)
			}
			if out != tt.want {
				t.Errorf("output =\n%s\nwant\n%s", out, tt.want)
			}
			if !json.Valid([]byte(out)) {
				t.Error("output is not valid JSON")
			}
		})
	}
}

func TestUninstallReportsHistoryItCannotSave(t *testing.T) {
	binDir := setupUninstall(t, "tool")
	historyPath := writeHistoryRecords(t, []history.Package{toolWith(binDir, "tool")})
	makeReadOnly(t, filepath.Dir(historyPath))

	out, err := execUninstall(t, binDir, []string{"tool"}, nil)

	if err == nil || !strings.Contains(err.Error(), "saving history") {
		t.Errorf("uninstall error = %v, want the error saving History", err)
	}
	if want := "🗑️ Deleted tool: {{BIN}}/tool\n⚠️ acme/tool stays in history because history could not be saved; fix that and run uninstall again\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}
