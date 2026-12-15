package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/selector"
)

// runCommand runs install or upgrade as the command line would, with flags
// set and args as its arguments, and returns what it wrote.
func runCommand(t *testing.T, upgrade bool, args []string, flags map[string]string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := &cobra.Command{}
	run := runRoot
	if upgrade {
		addUpgradeFlags(cmd)
		run = runUpgrade
	} else {
		addInstallFlags(cmd)
	}
	for name, value := range flags {
		if err := cmd.Flags().Set(name, value); err != nil {
			t.Fatalf("set %s: %v", name, err)
		}
	}
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	err = run(cmd, args)
	return out.String(), errOut.String(), err
}

// TestInstallEndToEnd is the smoke test of install: flags, the cmd seams, the
// packages module and the text report, wired together.
func TestInstallEndToEnd(t *testing.T) {
	baseDir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(baseDir, "xdg-data"))

	var workDir string
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			if owner != "cli" || repo != "tool" {
				t.Fatalf("GetLatestRelease() called with %s/%s, want cli/tool", owner, repo)
			}
			return &github.Release{TagName: "v2.0.0", Name: "Tool 2.0.0", Assets: []github.Asset{{Name: "tool_linux_amd64", Size: 2048}}}, nil
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			workDir = filepath.Dir(destPath)
			return writeDownloadedBinary(t, destPath), nil
		},
	})
	installDir := filepath.Join(baseDir, "bin")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	setTestConfig(t, filepath.Join(baseDir, "downloads"), installDir)

	out, errOut, err := runCommand(t, false, []string{"cli/tool"}, nil)
	if err != nil {
		t.Fatalf("runRoot() error: %v", err)
	}
	want := `Fetching latest release for cli/tool...
  Release: Tool 2.0.0 (v2.0.0)
  -> tool_linux_amd64 (2.0 KB, auto-selected, single match)
Downloading tool_linux_amd64...
  Downloaded 20 B
  Installing tool_linux_amd64 -> {{BIN}}/tool
  Removed download directory {{WORK}}
Installed cli/tool v2.0.0 -> {{BIN}}/tool
Review the release notes: https://github.com/cli/tool/releases/tag/v2.0.0
`
	if got := strings.NewReplacer(workDir, "{{WORK}}", installDir, "{{BIN}}").Replace(out); got != want || errOut != "" {
		t.Fatalf("stdout =\n%s\nwant\n%s\nstderr = %q, want none", got, want, errOut)
	}
	if _, err := os.Stat(filepath.Join(installDir, "tool")); err != nil {
		t.Fatalf("installed Binary missing: %v", err)
	}
	if pkgs := loadHistoryRecords(t); len(pkgs) != 1 || pkgs[0].Label() != "cli/tool" || pkgs[0].Tag != "v2.0.0" {
		t.Fatalf("History = %+v, want cli/tool at v2.0.0", pkgs)
	}
}

// TestUpgradeEndToEnd is the smoke test of upgrade: the Target flags choose
// the Package, --cooldown reaches the Cooldown, the configured token reaches
// the GitHub client, and the Outcome is printed as JSON.
func TestUpgradeEndToEnd(t *testing.T) {
	baseDir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(baseDir, "xdg-data"))

	client := latestV2Client(t)
	useTestCommandDeps(t, client)
	var hosts, tokens []string
	newGitHubClient = func(host, configToken string) (releaseClient, error) {
		hosts = append(hosts, host)
		tokens = append(tokens, configToken)
		return client, nil
	}
	installDir := filepath.Join(baseDir, "bin")
	setTestConfig(t, filepath.Join(baseDir, "downloads"), installDir)
	setConfig(t, "cooldown", "10")
	setConfig(t, "token", "config-token")

	publicPath, ghePath := filepath.Join(installDir, "tool"), filepath.Join(installDir, "ghe-tool")
	writeExecutableFile(t, publicPath)
	writeExecutableFile(t, ghePath)
	public := newHistoryRecord("pub", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", publicPath)
	ghe := newHistoryRecord("ghe", "cli", "tool", "v1.5.0", "tool_linux_amd64", "ghe-tool", ghePath)
	ghe.Host = "acme.ghe.com"
	writeHistoryRecords(t, []history.Package{public, ghe})

	out, errOut, err := runCommand(t, true, nil, map[string]string{"owner": "cli", "repo": "tool", "host": "acme.ghe.com", "cooldown": "0", "format": "json"})
	if err != nil {
		t.Fatalf("runUpgrade() error: %v", err)
	}
	var got []map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("output is not a JSON array: %v\n%s", err, out)
	}
	if len(got) != 1 || got[0]["outcome"] != "upgraded" || got[0]["label"] != "acme.ghe.com/cli/tool" || got[0]["from"] != "v1.5.0" || got[0]["to"] != "v2.0.0" || errOut != "" {
		t.Fatalf("output = %s\nstderr = %q; want the acme.ghe.com Package upgraded from v1.5.0 to v2.0.0", out, errOut)
	}
	if len(hosts) != 1 || hosts[0] != "acme.ghe.com" {
		t.Fatalf("clients asked for Hosts %v, want acme.ghe.com", hosts)
	}
	if len(tokens) != 1 || tokens[0] != "config-token" {
		t.Fatalf("clients given %d tokens, want the one configured token", len(tokens))
	}
	pkgs := loadHistoryRecords(t)
	if len(pkgs) != 2 || pkgs[0].Tag != "v1.0.0" || pkgs[1].Tag != "v2.0.0" {
		t.Fatalf("History = %+v, want only the acme.ghe.com Package upgraded", pkgs)
	}
}

// TestInstallAndUpgradeSayWhatTypingABinarysNameRuns checks that install and
// upgrade look the Binaries they put on disk up on PATH, say what is wrong as
// notes on stderr or as JSON, and succeed all the same. Two Packages, cli/tool
// and cli/other, are at v1.0.0 in the Install directory, and v2.0.0 is out.
func TestInstallAndUpgradeSayWhatTypingABinarysNameRuns(t *testing.T) {
	const (
		shadowedNote  = "Note: tool on your PATH is {{OTHER}}/tool, not {{BIN}}/tool\n"
		notOnPathNote = "Note: {{BIN}} is not on your PATH; add it to run what is installed there by name\n"
	)
	// found is the part of a JSON Outcome that a lookup on PATH fills in.
	type found struct {
		Shadowed  []map[string]string `json:"shadowed"`
		NotOnPath []string            `json:"notOnPath"`
	}
	tests := []struct {
		name    string
		upgrade bool
		args    []string
		flags   map[string]string
		// path holds the directories on PATH: BIN is the Install directory,
		// and OTHER holds another file named tool.
		path       []string
		wantStderr string
		// wantJSON is what each Outcome found, with --format json.
		wantJSON []found
	}{
		{name: "install of a Shadowed Binary", args: []string{"cli/tool"}, path: []string{"{{OTHER}}", "{{BIN}}"}, wantStderr: shadowedNote},
		{name: "install of a Shadowed Binary off PATH", args: []string{"cli/tool"}, path: []string{"{{OTHER}}"}, wantStderr: shadowedNote},
		{name: "install off PATH", args: []string{"cli/tool"}, wantStderr: notOnPathNote},
		{name: "install that comes first on PATH", args: []string{"cli/tool"}, path: []string{"{{BIN}}", "{{OTHER}}"}},
		{name: "download only", args: []string{"cli/tool"}, flags: map[string]string{"download-only": "true"}},
		{name: "upgrade of a Shadowed Binary", upgrade: true, args: []string{"cli/tool"}, path: []string{"{{OTHER}}", "{{BIN}}"}, wantStderr: shadowedNote},
		{name: "upgrade off PATH", upgrade: true, args: []string{"cli/tool"}, wantStderr: notOnPathNote},
		{name: "upgrade dry run", upgrade: true, args: []string{"cli/tool"}, flags: map[string]string{"dry-run": "true"}},
		{name: "upgrade --all off PATH", upgrade: true, flags: map[string]string{"all": "true"}, wantStderr: notOnPathNote},
		{
			name: "install as JSON", args: []string{"cli/tool"}, flags: map[string]string{"format": "json"}, path: []string{"{{OTHER}}", "{{BIN}}"},
			wantJSON: []found{{Shadowed: []map[string]string{{"installPath": "{{BIN}}/tool", "by": "{{OTHER}}/tool"}}}},
		},
		{
			name: "upgrade --all as JSON", upgrade: true, flags: map[string]string{"all": "true", "format": "json"},
			wantJSON: []found{{NotOnPath: []string{"{{BIN}}/tool"}}, {NotOnPath: []string{"{{BIN}}/other"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseDir := t.TempDir()
			t.Setenv("XDG_DATA_HOME", filepath.Join(baseDir, "xdg-data"))
			useTestCommandDeps(t, latestV2Client(t))
			binDir, otherDir := filepath.Join(baseDir, "bin"), filepath.Join(baseDir, "other")
			setTestConfig(t, filepath.Join(baseDir, "downloads"), binDir)
			writeExecutableFile(t, filepath.Join(otherDir, "tool"))
			var pkgs []history.Package
			for _, repo := range []string{"tool", "other"} {
				path := filepath.Join(binDir, repo)
				writeExecutableFile(t, path)
				pkgs = append(pkgs, newHistoryRecord(repo, "cli", repo, "v1.0.0", "tool_linux_amd64", repo, path))
			}
			writeHistoryRecords(t, pkgs)
			placeholders := strings.NewReplacer("{{BIN}}", binDir, "{{OTHER}}", otherDir)
			var dirs []string
			for _, dir := range tt.path {
				dirs = append(dirs, placeholders.Replace(dir))
			}
			usePath(dirs...)

			out, errOut, err := runCommand(t, tt.upgrade, tt.args, tt.flags)
			if err != nil {
				t.Fatalf("error = %v, want the command to succeed", err)
			}
			if want := placeholders.Replace(tt.wantStderr); errOut != want {
				t.Errorf("stderr =\n%s\nwant\n%s", errOut, want)
			}
			if strings.Contains(out, "Note:") {
				t.Errorf("stdout =\n%s\nwant no note", out)
			}
			if tt.wantJSON == nil {
				return
			}
			var got []found
			if err := json.Unmarshal([]byte(strings.NewReplacer(binDir, "{{BIN}}", otherDir, "{{OTHER}}").Replace(out)), &got); err != nil {
				t.Fatalf("output is not a JSON array: %v\n%s", err, out)
			}
			if !reflect.DeepEqual(got, tt.wantJSON) {
				t.Errorf("JSON Outcomes found %+v, want %+v", got, tt.wantJSON)
			}
		})
	}
}

// TestInstallAndUpgradeExitStatus checks how install, upgrade and upgrade
// --all end: with status 2 and nothing more reported when a prompt is
// cancelled, and with status 1, after reporting the Outcome, when one failed.
func TestInstallAndUpgradeExitStatus(t *testing.T) {
	tests := []struct {
		name    string
		upgrade bool
		args    []string
		flags   map[string]string
	}{
		{name: "install", args: []string{"cli/tool"}, flags: map[string]string{}},
		{name: "upgrade", upgrade: true, args: []string{"tool"}, flags: map[string]string{}},
		{name: "upgrade --all", upgrade: true, flags: map[string]string{"all": "true"}},
	}
	for _, tt := range tests {
		setup := func(t *testing.T, client *fakeReleaseClient) {
			t.Helper()
			t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
			useTestCommandDeps(t, client)
			binDir := filepath.Join(t.TempDir(), "bin")
			setTestConfig(t, filepath.Join(t.TempDir(), "downloads"), binDir)
			path := filepath.Join(binDir, "tool")
			writeExecutableFile(t, path)
			writeHistoryRecords(t, []history.Package{newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "legacy-name", "tool", path)})
			tt.flags["format"] = "json"
		}

		t.Run(tt.name+" with a cancelled prompt", func(t *testing.T) {
			setup(t, &fakeReleaseClient{
				// Two equally good Assets, neither the recorded one, force a
				// prompt.
				getLatestRelease: func(_, _ string) (*github.Release, error) {
					return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{
						{Name: "tool_linux_amd64.tar.gz"},
						{Name: "tool-extended_linux_amd64.tar.gz"},
					}}, nil
				},
			})
			selectItems = func([]string, string) (int, error) { return -1, selector.ErrCancelled }

			out, _, err := runCommand(t, tt.upgrade, tt.args, tt.flags)
			if code := reportError(io.Discard, err); code != exitCancelled {
				t.Fatalf("exit status = %d for error %v, want %d", code, err, exitCancelled)
			}
			if out != "" {
				t.Fatalf("output = %q, want nothing after a cancelled prompt", out)
			}
		})

		t.Run(tt.name+" with a failed Outcome", func(t *testing.T) {
			setup(t, &fakeReleaseClient{
				getLatestRelease: func(_, _ string) (*github.Release, error) { return nil, errors.New("boom") },
			})

			out, _, err := runCommand(t, tt.upgrade, tt.args, tt.flags)
			var stderr bytes.Buffer
			if code := reportError(&stderr, err); code != 1 || !strings.Contains(stderr.String(), "boom") {
				t.Fatalf("exit status = %d, stderr = %q; want 1 and the failure", code, stderr.String())
			}
			var got []map[string]any
			if err := json.Unmarshal([]byte(out), &got); err != nil || len(got) != 1 || got[0]["outcome"] != "failed" || got[0]["error"] != "boom" {
				t.Fatalf("output = %s (%v), want the failed Outcome reported", out, err)
			}
		})
	}
}

// TestInstallAndUpgradeStopOnUnreadableHistory checks that History is read
// before anything else, so a History file that cannot be read stops the run
// with nothing downloaded, installed or written.
func TestInstallAndUpgradeStopOnUnreadableHistory(t *testing.T) {
	tests := []struct {
		name    string
		upgrade bool
		args    []string
		flags   map[string]string
	}{
		{name: "install", args: []string{"cli/tool"}},
		{name: "install naming its Host", args: []string{"github.com/cli/tool"}, flags: map[string]string{"download-only": "true"}},
		{name: "upgrade", upgrade: true, args: []string{"tool"}},
		{name: "upgrade --all", upgrade: true, flags: map[string]string{"all": "true"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseDir := t.TempDir()
			t.Setenv("XDG_DATA_HOME", filepath.Join(baseDir, "xdg-data"))
			useTestCommandDeps(t, nil)
			newGitHubClient = func(string, string) (releaseClient, error) {
				t.Fatal("newGitHubClient() called, want the run stopped before reaching GitHub")
				return nil, nil
			}
			setTestConfig(t, filepath.Join(baseDir, "downloads"), filepath.Join(baseDir, "bin"))
			historyPath := historyPathForTest(t)
			if err := os.MkdirAll(filepath.Dir(historyPath), 0o755); err != nil {
				t.Fatal(err)
			}
			corrupt := []byte("{not json")
			if err := os.WriteFile(historyPath, corrupt, 0o644); err != nil {
				t.Fatal(err)
			}

			_, _, err := runCommand(t, tt.upgrade, tt.args, tt.flags)
			if _, ok := errors.AsType[*json.SyntaxError](err); !ok {
				t.Fatalf("error = %v, want the History parse failure", err)
			}
			for _, dir := range []string{"downloads", "bin"} {
				if _, err := os.Stat(filepath.Join(baseDir, dir)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("%s exists (stat err: %v), want nothing written", dir, err)
				}
			}
			if data, err := os.ReadFile(historyPath); err != nil || !bytes.Equal(data, corrupt) {
				t.Errorf("History file = %q (%v), want it unchanged", data, err)
			}
		})
	}
}
