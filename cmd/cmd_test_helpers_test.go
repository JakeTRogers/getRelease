package cmd

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/JakeTRogers/getRelease/internal/config"
	"github.com/JakeTRogers/getRelease/internal/github"
	"github.com/JakeTRogers/getRelease/internal/history"
	"github.com/JakeTRogers/getRelease/internal/resolve"
)

type fakeReleaseClient struct {
	getLatestRelease func(owner, repo string) (*github.Release, error)
	getReleaseByTag  func(owner, repo, tag string) (*github.Release, error)
	listReleases     func(owner, repo string, limit int) ([]github.Release, error)
	downloadAsset    func(asset github.Asset, destPath string) (int64, error)
}

func (f *fakeReleaseClient) GetLatestRelease(owner, repo string) (*github.Release, error) {
	if f.getLatestRelease == nil {
		return nil, nil
	}
	return f.getLatestRelease(owner, repo)
}

func (f *fakeReleaseClient) GetReleaseByTag(owner, repo, tag string) (*github.Release, error) {
	if f.getReleaseByTag == nil {
		return nil, nil
	}
	return f.getReleaseByTag(owner, repo, tag)
}

func (f *fakeReleaseClient) ListReleases(owner, repo string, limit int) ([]github.Release, error) {
	if f.listReleases == nil {
		return nil, nil
	}
	return f.listReleases(owner, repo, limit)
}

func (f *fakeReleaseClient) DownloadAsset(asset github.Asset, destPath string) (int64, error) {
	if f.downloadAsset == nil {
		return 0, nil
	}
	return f.downloadAsset(asset, destPath)
}

func useTestCommandDeps(t *testing.T, client releaseClient) {
	t.Helper()

	oldClient := newGitHubClient
	oldSelect := selectItems
	oldConfirm := confirmAction
	oldInstaller := newBinaryInstaller
	oldRemove := removeFile
	oldViper := cfgViper

	if client != nil {
		newGitHubClient = func(string) (releaseClient, error) {
			return client, nil
		}
	}
	selectItems = func(_ []string, _ string) (int, error) {
		return 0, nil
	}
	confirmAction = func(_ string, defaultYes bool) (bool, error) {
		return defaultYes, nil
	}
	cfgViper = viper.New()
	config.SetDefaults(cfgViper)

	t.Cleanup(func() {
		newGitHubClient = oldClient
		selectItems = oldSelect
		confirmAction = oldConfirm
		newBinaryInstaller = oldInstaller
		removeFile = oldRemove
		cfgViper = oldViper
	})
}

func setTestConfig(downloadDir, installDir string) {
	cfgViper.Set("downloadDir", downloadDir)
	cfgViper.Set("installDir", installDir)
	cfgViper.Set("installCommand", "")
	cfgViper.Set("autoExtract", false)
	// Fixture releases have zero PublishedAt, which the cooldown treats as
	// ineligible; cooldown tests opt back in explicitly.
	cfgViper.Set("cooldown", 0)
	cfgViper.Set("assetPreferences.os", "linux")
	cfgViper.Set("assetPreferences.arch", "amd64")
	cfgViper.Set("assetPreferences.formats", []string{"tar.gz", "zip"})
	cfgViper.Set("assetPreferences.excludePatterns", []string{})
}

// disabledCooldown returns cooldown settings with the cooldown off, for
// tests exercising behavior unrelated to the cooldown feature.
func disabledCooldown() resolve.Settings {
	return resolve.Settings{Now: time.Now}
}

func addRootTestFlags(cmd *cobra.Command) {
	cmd.Flags().String("owner", "", "")
	cmd.Flags().String("repo", "", "")
	cmd.Flags().String("url", "", "")
	cmd.Flags().String("host", "", "")
	cmd.Flags().String("tag", "", "")
	cmd.Flags().Bool("download-only", false, "")
	cmd.Flags().String("install-as", "", "")
	cmd.Flags().String("format", "text", "")
	cmd.Flags().Int("cooldown", 0, "")
}

func addListTestFlags(cmd *cobra.Command) {
	cmd.Flags().String("owner", "", "")
	cmd.Flags().String("repo", "", "")
	cmd.Flags().String("url", "", "")
	cmd.Flags().String("host", "", "")
	cmd.Flags().String("tag", "", "")
	cmd.Flags().Int("limit", 30, "")
	cmd.Flags().String("format", "text", "")
}

func addUpgradeTestFlags(cmd *cobra.Command) {
	cmd.Flags().Bool("all", false, "")
	addTargetFlags(cmd)
	cmd.Flags().Bool("dry-run", false, "")
	cmd.Flags().Int("cooldown", 0, "")
}

func addPinTestFlags(cmd *cobra.Command) {
	cmd.Flags().String("level", string(history.PinPatch), "")
	addTargetFlags(cmd)
}

func addUnpinTestFlags(cmd *cobra.Command) {
	addTargetFlags(cmd)
}

func writeDownloadedBinary(t *testing.T, destPath string) int64 {
	t.Helper()

	data := []byte("#!/bin/sh\necho test\n")
	if err := os.WriteFile(destPath, data, 0o755); err != nil {
		t.Fatalf("write downloaded binary: %v", err)
	}
	return int64(len(data))
}

func historyPathForTest(t *testing.T) string {
	t.Helper()

	path, err := config.HistoryFilePath()
	if err != nil {
		t.Fatalf("history file path: %v", err)
	}
	return path
}

// writeHistoryRecords writes records to the History file exactly as given,
// IDs and timestamps included, and returns its path.
func writeHistoryRecords(t *testing.T, records []history.Package) string {
	t.Helper()

	path := historyPathForTest(t)
	writeHistoryFile(t, path, records)
	return path
}

// openTestHistory writes records to a History file at path and opens it.
func openTestHistory(t *testing.T, path string, records ...history.Package) *history.History {
	t.Helper()

	writeHistoryFile(t, path, records)
	h, err := history.Open(path)
	if err != nil {
		t.Fatalf("open history: %v", err)
	}
	return h
}

func writeHistoryFile(t *testing.T, path string, records []history.Package) {
	t.Helper()

	if records == nil {
		records = []history.Package{}
	}
	data, err := json.Marshal(map[string]any{"version": 1, "records": records})
	if err != nil {
		t.Fatalf("marshal history: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create history dir: %v", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write history: %v", err)
	}
}

func loadHistoryRecords(t *testing.T) []history.Package {
	t.Helper()

	h, err := history.Open(historyPathForTest(t))
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	return h.Packages()
}

func newHistoryRecord(id, owner, repo, tag, binaryName, installedAs, installPath string) history.Package {
	return history.Package{
		ID:          id,
		Owner:       owner,
		Repo:        repo,
		Tag:         tag,
		Asset:       history.AssetInfo{Name: binaryName, URL: "https://example.invalid/download"},
		Binaries:    []history.Binary{{Name: binaryName, InstalledAs: installedAs, InstallPath: installPath}},
		OS:          "linux",
		Arch:        "amd64",
		InstalledAt: time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC),
	}
}

func writeExecutableFile(t *testing.T, path string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create executable dir: %v", err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write executable file: %v", err)
	}
}

// setCommandFlag sets a flag on a shared command and restores its default when
// the test ends, so package-level commands do not leak state between tests.
func setCommandFlag(t *testing.T, cmd *cobra.Command, name, value string) {
	t.Helper()
	flag := cmd.Flags().Lookup(name)
	if flag == nil {
		t.Fatalf("%s has no flag %q", cmd.CommandPath(), name)
	}
	if err := flag.Value.Set(value); err != nil {
		t.Fatalf("set %s: %v", name, err)
	}
	t.Cleanup(func() {
		if err := flag.Value.Set(flag.DefValue); err != nil {
			t.Errorf("reset %s: %v", name, err)
		}
		flag.Changed = false
	})
}

// writeTarGz writes a .tar.gz archive at destPath containing files, each with
// mode 0755, and returns its size.
func writeTarGz(t *testing.T, destPath string, files map[string][]byte) int64 {
	t.Helper()
	f, err := os.Create(destPath)
	if err != nil {
		t.Fatalf("create archive: %v", err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content))}); err != nil {
			t.Fatalf("write tar header: %v", err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatalf("write tar entry: %v", err)
		}
	}
	for _, closer := range []interface{ Close() error }{tw, gz, f} {
		if err := closer.Close(); err != nil {
			t.Fatalf("close archive: %v", err)
		}
	}
	info, err := os.Stat(destPath)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}
