package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/config"
	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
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

// useTestCommandDeps swaps the seams of deps.go for the test: prompts that
// take their default, client as the GitHub client when it is not nil, and a
// config file of the test's own with no environment over it.
func useTestCommandDeps(t *testing.T, client releaseClient) {
	t.Helper()

	oldClient := newGitHubClient
	oldSelect := selectItems
	oldConfirm := confirmAction
	oldInstaller := newBinaryInstaller
	oldConfig := openConfig

	if client != nil {
		newGitHubClient = func(string, string) (releaseClient, error) {
			return client, nil
		}
	}
	selectItems = func(_ []string, _ string) (int, error) {
		return 0, nil
	}
	confirmAction = func(_ string, defaultYes bool) (bool, error) {
		return defaultYes, nil
	}
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	openConfig = func() (*config.Store, error) {
		return config.Open(configPath, func(string) (string, bool) { return "", false })
	}

	t.Cleanup(func() {
		newGitHubClient = oldClient
		selectItems = oldSelect
		confirmAction = oldConfirm
		newBinaryInstaller = oldInstaller
		openConfig = oldConfig
	})
}

// testConfigStore opens the config the commands under test read.
func testConfigStore(t *testing.T) *config.Store {
	t.Helper()

	store, err := openConfig()
	if err != nil {
		t.Fatalf("open config: %v", err)
	}
	return store
}

// setConfig sets a config key for the commands under test, as `config set`
// would.
func setConfig(t *testing.T, key, value string) {
	t.Helper()

	if _, err := testConfigStore(t).Set(key, value); err != nil {
		t.Fatalf("set config: %v", err)
	}
}

// writeConfigFile makes content the config file of the commands under test.
// It is for a file setConfig cannot produce: one holding a value `config set`
// rejects, or one that cannot be parsed.
func writeConfigFile(t *testing.T, content string) {
	t.Helper()

	if err := os.WriteFile(testConfigStore(t).Path(), []byte(content), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}
}

// loadTestConfig returns the effective config the commands under test read.
func loadTestConfig(t *testing.T) *config.Config {
	t.Helper()

	cfg, err := testConfigStore(t).Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	return cfg
}

// configFileContents returns what the config file of the commands under test
// holds, or nothing when there is no file.
func configFileContents(t *testing.T) string {
	t.Helper()

	data, err := os.ReadFile(testConfigStore(t).Path())
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatalf("read config file: %v", err)
	}
	return string(data)
}

func setTestConfig(t *testing.T, downloadDir, installDir string) {
	t.Helper()

	setConfig(t, "downloadDir", downloadDir)
	setConfig(t, "installDir", installDir)
	setConfig(t, "installCommand", "")
	setConfig(t, "autoExtract", "false")
	// Fixture releases have zero PublishedAt, which the cooldown treats as
	// ineligible; cooldown tests opt back in explicitly.
	setConfig(t, "cooldown", "0")
	setConfig(t, "assetPreferences.os", "linux")
	setConfig(t, "assetPreferences.arch", "amd64")
	setConfig(t, "assetPreferences.formats", "tar.gz,zip")
	setConfig(t, "assetPreferences.excludePatterns", "")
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
