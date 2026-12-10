package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/config"
	"github.com/JakeTRogers/getRelease/internal/github"
	"github.com/JakeTRogers/getRelease/internal/history"
	"github.com/JakeTRogers/getRelease/internal/selector"
)

func TestRunUpgradeDryRun(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
	client := &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			if owner != "cli" || repo != "tool" {
				t.Fatalf("GetLatestRelease() called with %s/%s", owner, repo)
			}
			return &github.Release{
				TagName: "v2.0.0",
				Assets: []github.Asset{{
					Name:        "tool_linux_amd64",
					DownloadURL: "https://example.invalid/tool_linux_amd64",
					Size:        2048,
				}},
			}, nil
		},
	}
	useTestCommandDeps(t, client)

	setTestConfig(filepath.Join(t.TempDir(), "downloads"), filepath.Join(t.TempDir(), "bin"))
	writeHistoryRecords(t, []history.Package{
		newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", filepath.Join(t.TempDir(), "bin", "tool")),
	})

	cmd := &cobra.Command{}
	addUpgradeFlags(cmd)
	if err := cmd.Flags().Set("dry-run", "true"); err != nil {
		t.Fatalf("set dry-run: %v", err)
	}

	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runUpgrade(cmd, []string{"tool"}); err != nil {
		t.Fatalf("runUpgrade() error: %v", err)
	}
	if !strings.Contains(out.String(), "Would upgrade cli/tool from v1.0.0 to v2.0.0") {
		t.Fatalf("runUpgrade() output = %q, want dry-run summary", out.String())
	}
}

func TestRunUpgradeDryRunUsesRecordedHost(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
	client := &fakeReleaseClient{
		getLatestRelease: func(_, _ string) (*github.Release, error) {
			return &github.Release{
				TagName: "v2.0.0",
				Assets: []github.Asset{{
					Name:        "tool_linux_amd64",
					DownloadURL: "https://acme.ghe.com/cli/tool/releases/download/v2.0.0/tool_linux_amd64",
					Size:        2048,
				}},
			}, nil
		},
	}
	useTestCommandDeps(t, client)

	var gotHost string
	newGitHubClient = func(host string) (releaseClient, error) {
		gotHost = host
		return client, nil
	}

	setTestConfig(filepath.Join(t.TempDir(), "downloads"), filepath.Join(t.TempDir(), "bin"))
	rec := newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", filepath.Join(t.TempDir(), "bin", "tool"))
	rec.Host = "acme.ghe.com"
	writeHistoryRecords(t, []history.Package{rec})

	cmd := &cobra.Command{}
	addUpgradeFlags(cmd)
	if err := cmd.Flags().Set("dry-run", "true"); err != nil {
		t.Fatalf("set dry-run: %v", err)
	}

	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runUpgrade(cmd, []string{"tool"}); err != nil {
		t.Fatalf("runUpgrade() error: %v", err)
	}
	if gotHost != "acme.ghe.com" {
		t.Fatalf("newGitHubClient host = %q, want %q", gotHost, "acme.ghe.com")
	}
	// The recorded host shows up in the release notes link.
	if !strings.Contains(out.String(), "Would upgrade acme.ghe.com/cli/tool from v1.0.0 to v2.0.0") ||
		!strings.Contains(out.String(), "Review the release notes: https://acme.ghe.com/cli/tool/releases/tag/v2.0.0") {
		t.Fatalf("runUpgrade() output = %q, want dry-run summary with enterprise host", out.String())
	}
}

func TestRunUpgradeHostFlagSelectsHostPackage(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
	client := &fakeReleaseClient{
		getLatestRelease: func(_, _ string) (*github.Release, error) {
			return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{{Name: "tool_linux_amd64"}}}, nil
		},
	}
	useTestCommandDeps(t, client)
	var gotHost string
	newGitHubClient = func(host string) (releaseClient, error) {
		gotHost = host
		return client, nil
	}
	setTestConfig(filepath.Join(t.TempDir(), "downloads"), filepath.Join(t.TempDir(), "bin"))
	public := newHistoryRecord("pub", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", "/bin/tool")
	ghe := newHistoryRecord("ghe", "cli", "tool", "v1.5.0", "tool_linux_amd64", "tool", "/ghe/tool")
	ghe.Host = "acme.ghe.com"
	writeHistoryRecords(t, []history.Package{public, ghe})

	cmd := &cobra.Command{}
	addUpgradeFlags(cmd)
	for flag, value := range map[string]string{"owner": "cli", "repo": "tool", "host": "acme.ghe.com", "dry-run": "true"} {
		if err := cmd.Flags().Set(flag, value); err != nil {
			t.Fatalf("set %s: %v", flag, err)
		}
	}
	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runUpgrade(cmd, nil); err != nil {
		t.Fatalf("runUpgrade() error: %v", err)
	}
	if gotHost != "acme.ghe.com" || !strings.Contains(out.String(), "Would upgrade acme.ghe.com/cli/tool from v1.5.0 to v2.0.0") {
		t.Fatalf("runUpgrade() host %q, output %q; want the acme.ghe.com Package upgraded", gotHost, out.String())
	}
}

// TestRunUpgradeStopsOnCorruptHistoryBeforeDownloading checks that upgrade
// reads History before reaching GitHub, so a History file that cannot be
// read stops it with nothing downloaded, installed or saved.
func TestRunUpgradeStopsOnCorruptHistoryBeforeDownloading(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		flags map[string]string
	}{
		{name: "target", args: []string{"tool"}},
		{name: "owner and repo flags", flags: map[string]string{"owner": "cli", "repo": "tool"}},
		{name: "all", flags: map[string]string{"all": "true"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseDir := t.TempDir()
			t.Setenv("XDG_DATA_HOME", filepath.Join(baseDir, "xdg-data"))
			useTestCommandDeps(t, nil)
			newGitHubClient = func(string) (releaseClient, error) {
				t.Fatal("newGitHubClient() called, want the run stopped before reaching GitHub")
				return nil, nil
			}
			setTestConfig(filepath.Join(baseDir, "downloads"), filepath.Join(baseDir, "bin"))
			historyPath := historyPathForTest(t)
			if err := os.MkdirAll(filepath.Dir(historyPath), 0o755); err != nil {
				t.Fatal(err)
			}
			corrupt := []byte("{not json")
			if err := os.WriteFile(historyPath, corrupt, 0o644); err != nil {
				t.Fatal(err)
			}

			cmd := &cobra.Command{}
			addUpgradeFlags(cmd)
			for flag, value := range tt.flags {
				if err := cmd.Flags().Set(flag, value); err != nil {
					t.Fatalf("set %s: %v", flag, err)
				}
			}
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})

			err := runUpgrade(cmd, tt.args)
			if _, ok := errors.AsType[*json.SyntaxError](err); !ok {
				t.Fatalf("runUpgrade() error = %v, want the History parse failure", err)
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

func TestRunUpgradeAllDryRunSummary(t *testing.T) {
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			switch owner + "/" + repo {
			case "cli/updated":
				return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{{Name: "updated_linux_amd64", DownloadURL: "https://example.invalid/updated", Size: 2048}}}, nil
			case "cli/failing":
				return nil, errors.New("boom")
			case "cli/unsafe":
				return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{{Name: "unsafe_linux_amd64"}}}, nil
			default:
				return nil, errors.New("unexpected repo")
			}
		},
	})

	cfg := &config.AppConfig{AssetPreferences: config.AssetPreferences{Formats: []string{"tar.gz", "zip"}}}
	currentPath := filepath.Join(t.TempDir(), "bin", "current")
	updatedPath := filepath.Join(t.TempDir(), "bin", "updated")
	failingPath := filepath.Join(t.TempDir(), "bin", "failing")
	writeExecutableFile(t, currentPath)
	writeExecutableFile(t, updatedPath)
	writeExecutableFile(t, failingPath)

	h := openTestHistory(t, filepath.Join(t.TempDir(), "history.json"),
		func() history.Package {
			rec := newHistoryRecord("rec1", "cli", "current", "v1.0.0", "current_linux_amd64", "current", currentPath)
			rec.PinLevel = history.PinPatch
			return rec
		}(),
		newHistoryRecord("rec2", "cli", "updated", "v1.0.0", "updated_linux_amd64", "updated", updatedPath),
		newHistoryRecord("rec3", "cli", "failing", "v1.0.0", "failing_linux_amd64", "failing", failingPath),
		newHistoryRecord("rec4", "cli", "missing", "v1.0.0", "missing_linux_amd64", "missing", filepath.Join(t.TempDir(), "bin", "missing")),
		// A recorded path naming the parent directory must not be written to.
		newHistoryRecord("rec5", "cli", "unsafe", "v1.0.0", "unsafe_linux_amd64", "..", t.TempDir()+string(filepath.Separator)+".."),
	)

	cmd := &cobra.Command{}
	var out bytes.Buffer
	var errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)

	err := runUpgradeAll(cmd.OutOrStdout(), cmd.ErrOrStderr(), formatText, h, newUpgrader(cfg, h, disabledCooldown(), true))
	if err == nil || !strings.Contains(err.Error(), "completed with failures") {
		t.Fatalf("runUpgradeAll() error = %v, want failure summary", err)
	}
	if !strings.Contains(out.String(), "Summary: 4 checked, 1 would upgrade, 1 unchanged, 1 skipped (missing), 2 failed") {
		t.Fatalf("runUpgradeAll() output = %q, want summary", out.String())
	}
	if !strings.Contains(out.String(), "==> cli/current\n") {
		t.Fatalf("runUpgradeAll() output = %q, want clickable releases header", out.String())
	}
	if !strings.Contains(out.String(), "Pin policy: patch (locked to exact release v1.0.0)") {
		t.Fatalf("runUpgradeAll() output = %q, want patch pin policy", out.String())
	}
	if !strings.Contains(errOut.String(), "Failed upgrading cli/failing: boom") {
		t.Fatalf("runUpgradeAll() stderr = %q, want failure line", errOut.String())
	}
	if !strings.Contains(errOut.String(), "Failed upgrading cli/unsafe: binary ..: invalid recorded install path") {
		t.Fatalf("runUpgradeAll() stderr = %q, want the unsafe recorded path refused", errOut.String())
	}
}

func TestRunUpgradeAllStopsWhenCancelled(t *testing.T) {
	var checked []string
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			checked = append(checked, repo)
			// Two equally preferred assets and no exact name match force a prompt.
			return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{
				{Name: repo + "_linux_amd64.tar.gz"},
				{Name: repo + "-extended_linux_amd64.tar.gz"},
			}}, nil
		},
	})
	selectItems = func([]string, string) (int, error) {
		return -1, selector.ErrCancelled
	}

	cfg := &config.AppConfig{AssetPreferences: config.AssetPreferences{Formats: []string{"tar.gz", "zip"}}}
	var records []history.Package
	for _, repo := range []string{"first", "second"} {
		path := filepath.Join(t.TempDir(), "bin", repo)
		writeExecutableFile(t, path)
		records = append(records, newHistoryRecord("rec-"+repo, "cli", repo, "v1.0.0", "legacy-name", repo, path))
	}
	h := openTestHistory(t, filepath.Join(t.TempDir(), "history.json"), records...)

	cmd := &cobra.Command{}
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})

	err := runUpgradeAll(cmd.OutOrStdout(), cmd.ErrOrStderr(), formatText, h, newUpgrader(cfg, h, disabledCooldown(), true))
	if !errors.Is(err, selector.ErrCancelled) {
		t.Fatalf("runUpgradeAll() error = %v, want selector.ErrCancelled", err)
	}
	if !reflect.DeepEqual(checked, []string{"first"}) {
		t.Fatalf("checked repos = %v, want only [first] before stopping", checked)
	}
}

func TestUpgradeRecordInstallsBinaryAndUpdatesHistory(t *testing.T) {
	baseDir := t.TempDir()
	client := &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			return &github.Release{
				TagName: "v1.0.1",
				Assets: []github.Asset{{
					Name:        "tool_linux_amd64",
					DownloadURL: "https://example.invalid/tool_linux_amd64",
					Size:        2048,
				}},
			}, nil
		},
		listReleases: func(owner, repo string, limit int) ([]github.Release, error) {
			return []github.Release{{
				TagName: "v1.0.1",
				Assets: []github.Asset{{
					Name:        "tool_linux_amd64",
					DownloadURL: "https://example.invalid/tool_linux_amd64",
					Size:        2048,
				}},
			}}, nil
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			return writeDownloadedBinary(t, destPath), nil
		},
	}
	useTestCommandDeps(t, client)

	installDir := filepath.Join(baseDir, "bin")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatalf("create install dir: %v", err)
	}
	targetPath := filepath.Join(installDir, "tool")
	writeExecutableFile(t, targetPath)

	rec := newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", targetPath)
	rec.PinLevel = history.PinMinor
	storePath := filepath.Join(baseDir, "history.json")
	h := openTestHistory(t, storePath, rec)

	cfg := &config.AppConfig{
		DownloadDir: baseDir,
		InstallDir:  installDir,
		AssetPreferences: config.AssetPreferences{
			Formats: []string{"tar.gz", "zip"},
		},
	}

	cmd := &cobra.Command{}
	var out bytes.Buffer
	cmd.SetOut(&out)

	outcome, err := newUpgrader(cfg, h, disabledCooldown(), false).upgradePackage(cmd.OutOrStdout(), rec)
	if err != nil {
		t.Fatalf("upgradePackage() error: %v", err)
	}
	if outcome.Outcome != outcomeUpgraded {
		t.Fatalf("upgradePackage() outcome = %q, want upgraded", outcome.Outcome)
	}
	if !strings.Contains(out.String(), "Upgraded cli/tool to v1.0.1\nReview the release notes: https://github.com/cli/tool/releases/tag/v1.0.1\n") {
		t.Fatalf("upgradePackage() output = %q, want upgrade completion", out.String())
	}

	if _, err := os.Stat(targetPath); err != nil {
		t.Fatalf("upgraded binary missing: %v", err)
	}
	reloaded, err := history.Open(storePath)
	if err != nil {
		t.Fatalf("reload history: %v", err)
	}
	records := reloaded.Packages()
	if len(records) != 1 || records[0].Tag != "v1.0.1" {
		t.Fatalf("history records after upgrade = %+v, want updated tag", records)
	}
	if records[0].PinLevel != history.PinMinor {
		t.Fatalf("history pin level after upgrade = %q, want %q", records[0].PinLevel, history.PinMinor)
	}
}
