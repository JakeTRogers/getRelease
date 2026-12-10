package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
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
	addUpgradeTestFlags(cmd)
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
	addUpgradeTestFlags(cmd)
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
	addUpgradeTestFlags(cmd)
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

func TestRunUpgradeAllDryRunSummary(t *testing.T) {
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			switch owner + "/" + repo {
			case "cli/updated":
				return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{{Name: "updated_linux_amd64", DownloadURL: "https://example.invalid/updated", Size: 2048}}}, nil
			case "cli/failing":
				return nil, errors.New("boom")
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
	)

	cmd := &cobra.Command{}
	var out bytes.Buffer
	var errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)

	err := runUpgradeAll(cmd, h, cfg, true, disabledCooldown())
	if err == nil || !strings.Contains(err.Error(), "completed with failures") {
		t.Fatalf("runUpgradeAll() error = %v, want failure summary", err)
	}
	if !strings.Contains(out.String(), "Summary: 3 checked, 1 would upgrade, 1 unchanged, 1 skipped (missing), 1 failed") {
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

	err := runUpgradeAll(cmd, h, cfg, true, disabledCooldown())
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

	upgraded, err := upgradeRecord(cmd, h, cfg, rec, false, disabledCooldown())
	if err != nil {
		t.Fatalf("upgradeRecord() error: %v", err)
	}
	if !upgraded {
		t.Fatal("upgradeRecord() upgraded = false, want true")
	}
	if !strings.Contains(out.String(), "Upgraded cli/tool to v1.0.1\nReview the release notes: https://github.com/cli/tool/releases/tag/v1.0.1\n") {
		t.Fatalf("upgradeRecord() output = %q, want upgrade completion", out.String())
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

func TestUpgradeRecordVersionedAssetRefreshesBinaryName(t *testing.T) {
	baseDir := t.TempDir()
	newAsset := github.Asset{
		Name:        "shfmt_v3.14.1_linux_amd64",
		DownloadURL: "https://example.invalid/shfmt_v3.14.1_linux_amd64",
		Size:        2048,
	}
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			return &github.Release{TagName: "v3.14.1", Assets: []github.Asset{newAsset}}, nil
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			return writeDownloadedBinary(t, destPath), nil
		},
	})

	installDir := filepath.Join(baseDir, "bin")
	targetPath := filepath.Join(installDir, "shfmt")
	writeExecutableFile(t, targetPath)

	rec := newHistoryRecord("rec1", "mvdan", "sh", "v3.10.0", "shfmt_v3.10.0_linux_amd64", "shfmt", targetPath)
	h := openTestHistory(t, filepath.Join(baseDir, "history.json"), rec)

	cfg := &config.AppConfig{
		DownloadDir:      baseDir,
		InstallDir:       installDir,
		AssetPreferences: config.AssetPreferences{Formats: []string{"tar.gz", "zip"}},
	}
	cmd := &cobra.Command{}
	cmd.SetOut(&bytes.Buffer{})

	upgraded, err := upgradeRecord(cmd, h, cfg, rec, false, disabledCooldown())
	if err != nil {
		t.Fatalf("upgradeRecord() error: %v", err)
	}
	if !upgraded {
		t.Fatal("upgradeRecord() upgraded = false, want true")
	}

	records := h.Packages()
	want := []history.Binary{{Name: "shfmt_v3.14.1_linux_amd64", InstalledAs: "shfmt", InstallPath: targetPath}}
	if len(records) != 1 || !reflect.DeepEqual(records[0].Binaries, want) {
		t.Fatalf("history binaries after upgrade = %+v, want %+v", records, want)
	}
}

func TestUpgradeRecordDownloadCleanup(t *testing.T) {
	for _, keep := range []bool{false, true} {
		t.Run("keepDownloads="+strconv.FormatBool(keep), func(t *testing.T) {
			baseDir := t.TempDir()
			useTestCommandDeps(t, &fakeReleaseClient{
				getLatestRelease: func(owner, repo string) (*github.Release, error) {
					return &github.Release{TagName: "v1.0.1", Assets: []github.Asset{{Name: "tool_linux_amd64"}}}, nil
				},
				downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
					return writeDownloadedBinary(t, destPath), nil
				},
			})

			targetPath := filepath.Join(baseDir, "bin", "tool")
			writeExecutableFile(t, targetPath)
			rec := newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", targetPath)
			h := openTestHistory(t, filepath.Join(baseDir, "history.json"), rec)

			downloadDir := filepath.Join(baseDir, "downloads")
			cfg := &config.AppConfig{DownloadDir: downloadDir, InstallDir: filepath.Dir(targetPath), KeepDownloads: keep}
			cmd := &cobra.Command{}
			var out bytes.Buffer
			cmd.SetOut(&out)

			if _, err := upgradeRecord(cmd, h, cfg, rec, false, disabledCooldown()); err != nil {
				t.Fatalf("upgradeRecord() error: %v", err)
			}

			kept, err := filepath.Glob(filepath.Join(downloadDir, "tool-*", "tool_linux_amd64"))
			if err != nil {
				t.Fatal(err)
			}
			reported := strings.Contains(out.String(), "Removed download directory "+downloadDir)
			if keep && (len(kept) != 1 || reported) {
				t.Fatalf("keepDownloads: kept %v, cleanup reported %v, want the download kept", kept, reported)
			}
			if !keep && (len(kept) != 0 || !reported) {
				t.Fatalf("default: kept %v, cleanup reported %v, want the download removed\n%s", kept, reported, out.String())
			}
		})
	}
}

func TestUpgradeRecordKeepsDownloadWhenHistorySaveFails(t *testing.T) {
	baseDir := t.TempDir()
	var assetPath string
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			return &github.Release{TagName: "v1.0.1", Assets: []github.Asset{{Name: "tool_linux_amd64.tar.gz"}}}, nil
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			assetPath = destPath
			return writeTarGz(t, destPath, map[string][]byte{"tool": []byte("#!/bin/sh\nexit 0\n")}), nil
		},
	})

	targetPath := filepath.Join(baseDir, "bin", "tool")
	writeExecutableFile(t, targetPath)
	rec := newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool_linux_amd64.tar.gz", "tool", targetPath)
	storePath := filepath.Join(baseDir, "history.json")
	h := openTestHistory(t, storePath, rec)
	if err := os.Remove(storePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(storePath, 0o755); err != nil {
		t.Fatalf("block history file: %v", err)
	}

	cfg := &config.AppConfig{DownloadDir: filepath.Join(baseDir, "downloads"), InstallDir: filepath.Dir(targetPath)}
	cmd := &cobra.Command{}
	var out bytes.Buffer
	cmd.SetOut(&out)

	upgraded, err := upgradeRecord(cmd, h, cfg, rec, false, disabledCooldown())
	if err == nil || !strings.Contains(err.Error(), "saving history:") {
		t.Fatalf("upgradeRecord() error = %v, want history save failure", err)
	}
	if upgraded {
		t.Fatal("upgradeRecord() upgraded = true, want false on history save failure")
	}
	for _, path := range []string{assetPath, filepath.Join(filepath.Dir(assetPath), extractedDirName, "tool"), targetPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("recovery file %s missing after history save failure: %v", path, err)
		}
	}
	if strings.Contains(out.String(), "Removed download directory") || strings.Contains(out.String(), "Upgraded cli/tool") {
		t.Fatalf("upgradeRecord() output = %q, want no cleanup or success message", out.String())
	}
}

func TestUpgradeRecordAlreadyLatestAndFallbackAssetSelection(t *testing.T) {
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			switch repo {
			case "current":
				return &github.Release{TagName: "v1.0.0", Assets: []github.Asset{{Name: "current_linux_amd64"}}}, nil
			case "fallback":
				return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{
					{Name: "fallback_linux_amd64.zip", DownloadURL: "https://example.invalid/fallback.zip", Size: 1024},
					{Name: "fallback_linux_amd64.tar.gz", DownloadURL: "https://example.invalid/fallback.tar.gz", Size: 2048},
				}}, nil
			default:
				return nil, errors.New("unexpected repo")
			}
		},
	})

	cfg := &config.AppConfig{AssetPreferences: config.AssetPreferences{Formats: []string{"tar.gz", "zip"}}}
	cmd := &cobra.Command{}

	var out bytes.Buffer
	cmd.SetOut(&out)
	current := newHistoryRecord("rec1", "cli", "current", "v1.0.0", "current_linux_amd64", "current", filepath.Join(t.TempDir(), "bin", "current"))
	upgraded, err := upgradeRecord(cmd, openTestHistory(t, filepath.Join(t.TempDir(), "history.json")), cfg, current, true, disabledCooldown())
	if err != nil {
		t.Fatalf("upgradeRecord() current error: %v", err)
	}
	if upgraded {
		t.Fatal("upgradeRecord() current upgraded = true, want false")
	}
	if !strings.Contains(out.String(), "Already at latest version (v1.0.0)") {
		t.Fatalf("upgradeRecord() current output = %q, want already latest message", out.String())
	}

	out.Reset()
	fallback := newHistoryRecord("rec2", "cli", "fallback", "v1.0.0", "legacy-name", "fallback", filepath.Join(t.TempDir(), "bin", "fallback"))
	upgraded, err = upgradeRecord(cmd, openTestHistory(t, filepath.Join(t.TempDir(), "history.json")), cfg, fallback, true, disabledCooldown())
	if err != nil {
		t.Fatalf("upgradeRecord() fallback error: %v", err)
	}
	if !upgraded {
		t.Fatal("upgradeRecord() fallback upgraded = false, want true")
	}
	if !strings.Contains(out.String(), "Asset: fallback_linux_amd64.tar.gz") {
		t.Fatalf("upgradeRecord() fallback output = %q, want preferred fallback asset", out.String())
	}
}

func TestPreferredUpgradePath(t *testing.T) {
	shallow := preferredUpgradePath("/tmp/extracted/tool", "/tmp/extracted/nested/tool")
	if shallow != "/tmp/extracted/tool" {
		t.Fatalf("preferredUpgradePath() = %q, want shallower path", shallow)
	}

	if got := preferredUpgradePath("/tmp/extracted/nested/tool", "/tmp/extracted/tool"); got != "" {
		t.Fatalf("preferredUpgradePath() = %q, want empty string for deeper path", got)
	}
}
