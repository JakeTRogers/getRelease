package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/config"
	"github.com/JakeTRogers/getRelease/internal/github"
	"github.com/JakeTRogers/getRelease/internal/history"
	"github.com/JakeTRogers/getRelease/internal/resolve"
)

func TestCooldownSettingsFlagPrecedence(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		hasFlag   bool
		flagValue string
		wantDays  int
	}{
		{name: "config value when flag unset", hasFlag: true, wantDays: 10},
		{name: "explicit flag zero disables", hasFlag: true, flagValue: "0", wantDays: 0},
		{name: "flag overrides config", hasFlag: true, flagValue: "3", wantDays: 3},
		{name: "config value on command without flag", wantDays: 10},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cmd := &cobra.Command{}
			if tt.hasFlag {
				cmd.Flags().Int("cooldown", 0, "")
			}
			if tt.flagValue != "" {
				if err := cmd.Flags().Set("cooldown", tt.flagValue); err != nil {
					t.Fatalf("set cooldown: %v", err)
				}
			}

			got := cooldownSettings(cmd, &config.AppConfig{Cooldown: 10, TrustedOwners: []string{"OwnerX"}})
			if got.Days != tt.wantDays {
				t.Fatalf("cooldownSettings() days = %d, want %d", got.Days, tt.wantDays)
			}
			if want := []resolve.TrustedOwner{{Host: "github.com", Owner: "OwnerX"}}; len(got.TrustedOwners) != 1 || got.TrustedOwners[0] != want[0] {
				t.Fatalf("cooldownSettings() trusted owners = %+v, want %+v", got.TrustedOwners, want)
			}
		})
	}
}

// newCooldownRootFixture builds a fake client whose latest release v1.4.0 is 2
// days old and whose list contains an eligible v1.3.2 released 30 days ago.
func newCooldownRootFixture(t *testing.T) *fakeReleaseClient {
	t.Helper()

	freshRelease := github.Release{
		TagName:     "v1.4.0",
		PublishedAt: time.Now().Add(-2 * 24 * time.Hour),
		Assets: []github.Asset{{
			Name:        "tool_linux_amd64",
			DownloadURL: "https://example.invalid/v1.4.0/tool_linux_amd64",
		}},
	}
	oldRelease := github.Release{
		TagName:     "v1.3.2",
		PublishedAt: time.Now().Add(-30 * 24 * time.Hour),
		Assets: []github.Asset{{
			Name:        "tool_linux_amd64",
			DownloadURL: "https://example.invalid/v1.3.2/tool_linux_amd64",
		}},
	}

	return &fakeReleaseClient{
		getLatestRelease: func(_, _ string) (*github.Release, error) {
			rel := freshRelease
			return &rel, nil
		},
		getReleaseByTag: func(_, _, _ string) (*github.Release, error) {
			rel := freshRelease
			return &rel, nil
		},
		listReleases: func(_, _ string, _ int) ([]github.Release, error) {
			return []github.Release{freshRelease, oldRelease}, nil
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			return writeDownloadedBinary(t, destPath), nil
		},
	}
}

func setupCooldownRootTest(t *testing.T, client releaseClient, cooldownDays int) *cobra.Command {
	t.Helper()

	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
	useTestCommandDeps(t, client)

	installDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatalf("create install dir: %v", err)
	}
	setTestConfig(filepath.Join(t.TempDir(), "downloads"), installDir)
	cfgViper.Set("cooldown", cooldownDays)

	cmd := &cobra.Command{}
	addRootTestFlags(cmd)
	if err := cmd.Flags().Set("owner", "cli"); err != nil {
		t.Fatalf("set owner: %v", err)
	}
	if err := cmd.Flags().Set("repo", "tool"); err != nil {
		t.Fatalf("set repo: %v", err)
	}
	return cmd
}

func TestRunRootCooldownFallsBackToOlderRelease(t *testing.T) {
	cmd := setupCooldownRootTest(t, newCooldownRootFixture(t), 10)

	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runRoot(cmd, nil); err != nil {
		t.Fatalf("runRoot() error: %v", err)
	}
	// The fallback note belongs under the heading, before the chosen release.
	wantHeading := "Fetching latest release for cli/tool...\n" +
		"  release v1.4.0 is 2 day(s) old, cooldown is 10 days — falling back to v1.3.2\n" +
		"  Release: v1.3.2 (v1.3.2)\n"
	if !strings.HasPrefix(out.String(), wantHeading) {
		t.Fatalf("runRoot() output = %q, want it to start with %q", out.String(), wantHeading)
	}

	records := loadHistoryRecords(t)
	if len(records) != 1 || records[0].Tag != "v1.3.2" {
		t.Fatalf("history records = %+v, want single v1.3.2 install", records)
	}
}

func TestRunRootCooldownTrustedOwnerScopedToHost(t *testing.T) {
	tests := []struct {
		name    string
		trusted []string
		wantErr string
	}{
		{name: "bare entry does not trust ghe owner", trusted: []string{"cli"}, wantErr: `add "acme.ghe.com/cli" to trustedOwners`},
		{name: "host/owner entry trusts ghe owner", trusted: []string{"acme.ghe.com/cli"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := setupCooldownRootTest(t, newCooldownRootFixture(t), 10)
			cfgViper.Set("trustedOwners", tt.trusted)
			for flag, value := range map[string]string{"host": "acme.ghe.com", "tag": "v1.4.0"} {
				if err := cmd.Flags().Set(flag, value); err != nil {
					t.Fatalf("set %s: %v", flag, err)
				}
			}
			cmd.SetOut(&bytes.Buffer{})

			err := runRoot(cmd, nil)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("runRoot() error = %v, want cooldown block with hint %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("runRoot() error: %v", err)
			}
			records := loadHistoryRecords(t)
			if len(records) != 1 || records[0].Tag != "v1.4.0" || records[0].Host != "acme.ghe.com" {
				t.Fatalf("history records = %+v, want fresh v1.4.0 install from acme.ghe.com", records)
			}
		})
	}
}

func TestRunRootCooldownBlocksReuploadedAsset(t *testing.T) {
	client := newCooldownRootFixture(t)
	client.getLatestRelease = func(_, _ string) (*github.Release, error) {
		return &github.Release{
			TagName:     "v1.3.2",
			PublishedAt: time.Now().Add(-30 * 24 * time.Hour),
			Assets: []github.Asset{{
				Name:        "tool_linux_amd64",
				DownloadURL: "https://example.invalid/tool_linux_amd64",
				UpdatedAt:   time.Now().Add(-1 * 24 * time.Hour),
			}},
		}, nil
	}
	cmd := setupCooldownRootTest(t, client, 10)
	cmd.SetOut(&bytes.Buffer{})

	err := runRoot(cmd, nil)
	if err == nil || !strings.Contains(err.Error(), "tampering") || !strings.Contains(err.Error(), "tool_linux_amd64") {
		t.Fatalf("runRoot() error = %v, want asset tamper refusal", err)
	}
	if len(loadHistoryRecords(t)) != 0 {
		t.Fatal("history records exist, want none after blocked install")
	}
}

func TestRunRootCooldownFallbackJSONReport(t *testing.T) {
	cmd := setupCooldownRootTest(t, newCooldownRootFixture(t), 10)
	if err := cmd.Flags().Set("format", "json"); err != nil {
		t.Fatalf("set format: %v", err)
	}
	if err := cmd.Flags().Set("download-only", "true"); err != nil {
		t.Fatalf("set download-only: %v", err)
	}

	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runRoot(cmd, nil); err != nil {
		t.Fatalf("runRoot() error: %v", err)
	}

	var got rootCommandResult
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal() error: %v", err)
	}
	if got.ReleaseTag != "v1.3.2" {
		t.Fatalf("runRoot() releaseTag = %q, want fallback v1.3.2", got.ReleaseTag)
	}
	if got.Cooldown == nil || got.Cooldown.SkippedTag != "v1.4.0" || got.Cooldown.Days != 10 || got.Cooldown.SkippedAgeDays != 2 {
		t.Fatalf("runRoot() cooldown report = %+v, want skipped v1.4.0 details", got.Cooldown)
	}
}

// staticReleaseClient serves the latest release and a release list.
func staticReleaseClient(latest github.Release, list ...github.Release) *fakeReleaseClient {
	return &fakeReleaseClient{
		getLatestRelease: func(_, _ string) (*github.Release, error) {
			rel := latest
			return &rel, nil
		},
		listReleases: func(_, _ string, _ int) ([]github.Release, error) {
			return list, nil
		},
	}
}

func TestResolveUpgradeReleaseRendersDecision(t *testing.T) {
	t.Parallel()

	ago := func(days int) time.Time { return time.Now().Add(-time.Duration(days) * 24 * time.Hour) }
	fresh := github.Release{TagName: "v1.4.0", PublishedAt: ago(2)}
	old := github.Release{TagName: "v1.3.2", PublishedAt: ago(30)}

	tests := []struct {
		name       string
		rec        history.Package
		client     *fakeReleaseClient
		wantTag    string
		wantOutput string
	}{
		{
			name:       "already latest",
			rec:        history.Package{Owner: "cli", Repo: "tool", Tag: "v1.3.2"},
			client:     staticReleaseClient(old),
			wantOutput: "Already at latest version (v1.3.2)\n",
		},
		{
			name:       "installed newer than latest",
			rec:        history.Package{Owner: "cli", Repo: "tool", Tag: "v2.0.0-rc.1"},
			client:     staticReleaseClient(old),
			wantOutput: "Installed v2.0.0-rc.1 is newer than the latest release (v1.3.2); not downgrading\n",
		},
		{
			name:       "fallback release",
			rec:        history.Package{Owner: "cli", Repo: "tool", Tag: "v1.2.0"},
			client:     staticReleaseClient(fresh, fresh, old),
			wantTag:    "v1.3.2",
			wantOutput: "release v1.4.0 is 2 day(s) old, cooldown is 10 days — falling back to v1.3.2\n",
		},
		{
			name:       "already at newest eligible",
			rec:        history.Package{Owner: "cli", Repo: "tool", Tag: "v1.3.2"},
			client:     staticReleaseClient(fresh, fresh, old),
			wantOutput: "latest v1.4.0 is in the 10-day cooldown; already at newest eligible version (v1.3.2)\n",
		},
		{
			name:       "patch pin",
			rec:        history.Package{Owner: "cli", Repo: "tool", Tag: "latest", PinLevel: history.PinPatch},
			client:     &fakeReleaseClient{},
			wantOutput: "Pin policy: patch (locked to exact release latest)\n",
		},
		{
			name:       "minor pin blocked by cooldown",
			rec:        history.Package{Owner: "cli", Repo: "tool", Tag: "v1.2.3", PinLevel: history.PinMinor},
			client:     staticReleaseClient(github.Release{}, github.Release{TagName: "v1.2.5", PublishedAt: ago(1)}),
			wantOutput: "Pin policy: minor (allows v1.2.x)\nno newer eligible release found (1 blocked by 10-day cooldown)\n",
		},
		{
			name:       "major pin without newer release",
			rec:        history.Package{Owner: "cli", Repo: "tool", Tag: "v1.2.3", PinLevel: history.PinMajor},
			client:     staticReleaseClient(github.Release{}),
			wantOutput: "Pin policy: major (allows v1.x)\nno newer eligible release found\n",
		},
		{
			name:       "major pin upgrade",
			rec:        history.Package{Owner: "cli", Repo: "tool", Tag: "v1.2.3", PinLevel: history.PinMajor},
			client:     staticReleaseClient(github.Release{}, old),
			wantTag:    "v1.3.2",
			wantOutput: "Pin policy: major (allows v1.x)\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var out bytes.Buffer
			resolver := resolve.New(tt.client, resolve.Settings{Days: 10, Now: time.Now})
			release, unchanged, err := resolveUpgradeRelease(&out, resolver, tt.rec)
			if err != nil {
				t.Fatalf("resolveUpgradeRelease() error: %v", err)
			}
			gotTag := ""
			if release != nil {
				gotTag = release.TagName
			}
			if gotTag != tt.wantTag || unchanged != (tt.wantTag == "") {
				t.Fatalf("resolveUpgradeRelease() = (%q, unchanged %v), want %q", gotTag, unchanged, tt.wantTag)
			}
			if out.String() != tt.wantOutput {
				t.Fatalf("resolveUpgradeRelease() output = %q, want %q", out.String(), tt.wantOutput)
			}
		})
	}
}

// setupCooldownUpgradeTest swaps in client and a fresh test config, applies
// configure to cfgViper, and returns the loaded config, a command capturing
// output in out, and an empty History. It swaps package-level seams, so
// callers must run serially.
func setupCooldownUpgradeTest(t *testing.T, client releaseClient, configure func()) (*config.AppConfig, *cobra.Command, *bytes.Buffer, *history.History) {
	t.Helper()

	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
	useTestCommandDeps(t, client)
	setTestConfig(filepath.Join(t.TempDir(), "downloads"), filepath.Join(t.TempDir(), "bin"))
	configure()
	cfg, err := config.Load(cfgViper)
	if err != nil {
		t.Fatalf("config.Load() error: %v", err)
	}

	cmd := &cobra.Command{}
	var out bytes.Buffer
	cmd.SetOut(&out)
	return cfg, cmd, &out, openTestHistory(t, filepath.Join(t.TempDir(), "history.json"))
}

func TestUpgradeRecordCooldownTrustedOwnerScopedToHost(t *testing.T) {
	tests := []struct {
		name         string
		host         string
		wantFallback bool
	}{
		{name: "github.com package trusted by bare entry", host: "", wantFallback: false},
		{name: "ghe package not trusted by bare entry", host: "acme.ghe.com", wantFallback: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, cmd, out, store := setupCooldownUpgradeTest(t, newCooldownRootFixture(t), func() {
				cfgViper.Set("cooldown", 10)
				cfgViper.Set("trustedOwners", []string{"cli"})
			})
			rec := newHistoryRecord("id-1", "cli", "tool", "v1.2.0", "tool_linux_amd64", "tool", "/usr/local/bin/tool")
			rec.Host = tt.host

			if _, err := upgradeRecord(cmd, store, cfg, rec, true, cooldownSettings(cmd, cfg)); err != nil {
				t.Fatalf("upgradeRecord() error: %v", err)
			}
			if got := strings.Contains(out.String(), "falling back to v1.3.2"); got != tt.wantFallback {
				t.Fatalf("upgradeRecord() output = %q, want cooldown fallback = %v", out.String(), tt.wantFallback)
			}
		})
	}
}

func TestUpgradeRecordCooldownBlocksReuploadedAsset(t *testing.T) {
	client := &fakeReleaseClient{
		getLatestRelease: func(_, _ string) (*github.Release, error) {
			return &github.Release{
				TagName:     "v1.3.2",
				PublishedAt: time.Now().Add(-30 * 24 * time.Hour),
				Assets: []github.Asset{{
					Name:        "tool_linux_amd64",
					DownloadURL: "https://example.invalid/tool_linux_amd64",
					UpdatedAt:   time.Now().Add(-1 * 24 * time.Hour),
				}},
			}, nil
		},
	}
	cfg, cmd, _, store := setupCooldownUpgradeTest(t, client, func() {})
	rec := newHistoryRecord("id-1", "cli", "tool", "v1.2.0", "tool_linux_amd64", "tool", "/usr/local/bin/tool")

	// Dry-run must also refuse: the check runs before the dry-run branch.
	_, err := upgradeRecord(cmd, store, cfg, rec, true, resolve.Settings{Days: 10, Now: time.Now})
	if err == nil || !strings.Contains(err.Error(), "tampering") {
		t.Fatalf("upgradeRecord() error = %v, want asset tamper refusal", err)
	}
}
