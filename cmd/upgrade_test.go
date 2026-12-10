package cmd

import (
	"bytes"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/config"
	"github.com/JakeTRogers/getRelease/internal/github"
	"github.com/JakeTRogers/getRelease/internal/history"
)

func TestValidateUpgradeArgs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		args      []string
		all       bool
		owner     string
		repo      string
		wantError bool
	}{
		{name: "single target", args: []string{"k9s"}},
		{name: "all without target", all: true},
		{name: "missing target", wantError: true},
		{name: "all with target", args: []string{"k9s"}, all: true, wantError: true},
		{name: "all with owner", all: true, owner: "derailed", wantError: true},
		{name: "all with repo", all: true, repo: "k9s", wantError: true},
		{name: "owner and repo without target", owner: "derailed", repo: "k9s"},
		{name: "owner without repo", owner: "derailed", wantError: true},
		{name: "repo without owner", repo: "k9s", wantError: true},
		{name: "owner and repo with target", args: []string{"k9s"}, owner: "derailed", repo: "k9s", wantError: true},
		{name: "two targets", args: []string{"k9s", "fzf"}, wantError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cmd := &cobra.Command{Use: "upgrade"}
			addUpgradeFlags(cmd)

			if err := cmd.Flags().Set("all", strconv.FormatBool(tt.all)); err != nil {
				t.Fatalf("set all flag: %v", err)
			}
			if tt.owner != "" {
				if err := cmd.Flags().Set("owner", tt.owner); err != nil {
					t.Fatalf("set owner flag: %v", err)
				}
			}
			if tt.repo != "" {
				if err := cmd.Flags().Set("repo", tt.repo); err != nil {
					t.Fatalf("set repo flag: %v", err)
				}
			}

			err := validateUpgradeArgs(cmd, tt.args)
			if (err != nil) != tt.wantError {
				t.Fatalf("validateUpgradeArgs() error = %v, wantError %v", err, tt.wantError)
			}
		})
	}
}

func TestRunUpgradeUnpinnedUsesLatestRelease(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
	client := &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			if owner != "cli" || repo != "tool" {
				t.Fatalf("GetLatestRelease() called with %s/%s", owner, repo)
			}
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
			t.Fatalf("ListReleases() should not be called for unpinned upgrades")
			return nil, nil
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
	if !strings.Contains(out.String(), "Would upgrade cli/tool from v1.0.0 to v1.0.1") {
		t.Fatalf("runUpgrade() output = %q, want dry-run summary", out.String())
	}
}

func TestUpgradeRecordPinnedWithoutEligibleReleaseIsUnchanged(t *testing.T) {
	client := &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			t.Fatalf("GetLatestRelease() should not be called for pinned upgrades")
			return nil, nil
		},
		listReleases: func(owner, repo string, limit int) ([]github.Release, error) {
			if owner != "cli" || repo != "tool" {
				t.Fatalf("ListReleases() called with %s/%s", owner, repo)
			}
			if limit != 100 {
				t.Fatalf("ListReleases() limit = %d, want 100", limit)
			}
			return []github.Release{
				{TagName: "v1.3.0"},
				{TagName: "v2.0.0"},
				{TagName: "v1.2.4", Draft: true},
				{TagName: "v1.2.5", Prerelease: true},
				{TagName: "nightly"},
			}, nil
		},
	}
	useTestCommandDeps(t, client)

	cfg := &config.AppConfig{}
	rec := newHistoryRecord("rec1", "cli", "tool", "v1.2.3", "tool_linux_amd64", "tool", filepath.Join(t.TempDir(), "bin", "tool"))
	rec.PinLevel = history.PinMinor

	cmd := &cobra.Command{}
	var out strings.Builder
	cmd.SetOut(&out)

	outcome, err := newUpgrader(cfg, openTestHistory(t, filepath.Join(t.TempDir(), "history.json")), disabledCooldown(), false).upgradePackage(cmd.OutOrStdout(), rec)
	if err != nil {
		t.Fatalf("upgradePackage() error: %v", err)
	}
	if outcome.Outcome != outcomeUnchanged {
		t.Fatalf("upgradePackage() outcome = %q, want unchanged", outcome.Outcome)
	}
	if !strings.Contains(out.String(), "Pin policy: minor (allows v1.2.x)") {
		t.Fatalf("upgradePackage() output = %q, want policy line", out.String())
	}
	if !strings.Contains(out.String(), "no newer eligible release found") {
		t.Fatalf("upgradePackage() output = %q, want unchanged message", out.String())
	}
}

func TestUpgradeRecordPinnedReleaseSelection(t *testing.T) {
	tests := []struct {
		name           string
		level          history.PinLevel
		releases       []github.Release
		wantTag        string
		wantPolicyLine string
	}{
		{
			name:  "minor selects highest eligible patch",
			level: history.PinMinor,
			releases: []github.Release{
				{TagName: "v2.0.0"},
				{TagName: "v1.3.0"},
				{TagName: "v1.2.4", Assets: []github.Asset{{Name: "tool_linux_amd64", DownloadURL: "https://example.invalid/tool-124", Size: 124}}},
				{TagName: "v1.2.9", Assets: []github.Asset{{Name: "tool_linux_amd64", DownloadURL: "https://example.invalid/tool-129", Size: 129}}},
				{TagName: "latest"},
				{TagName: "v1.2.10-rc1"},
			},
			wantTag:        "v1.2.9",
			wantPolicyLine: "Pin policy: minor (allows v1.2.x)",
		},
		{
			name:  "major selects highest eligible minor",
			level: history.PinMajor,
			releases: []github.Release{
				{TagName: "v2.0.0"},
				{TagName: "v1.9.1", Assets: []github.Asset{{Name: "tool_linux_amd64", DownloadURL: "https://example.invalid/tool-191", Size: 191}}},
				{TagName: "v1.4.0", Assets: []github.Asset{{Name: "tool_linux_amd64", DownloadURL: "https://example.invalid/tool-140", Size: 140}}},
				{TagName: "v1.9.2", Draft: true},
				{TagName: "v1.8.9", Prerelease: true},
			},
			wantTag:        "v1.9.1",
			wantPolicyLine: "Pin policy: major (allows v1.x)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeReleaseClient{
				getLatestRelease: func(owner, repo string) (*github.Release, error) {
					t.Fatalf("GetLatestRelease() should not be called for pinned upgrades")
					return nil, nil
				},
				listReleases: func(owner, repo string, limit int) ([]github.Release, error) {
					if owner != "cli" || repo != "tool" {
						t.Fatalf("ListReleases() called with %s/%s", owner, repo)
					}
					if limit != 100 {
						t.Fatalf("ListReleases() limit = %d, want 100", limit)
					}
					return tt.releases, nil
				},
			}
			useTestCommandDeps(t, client)

			cfg := &config.AppConfig{AssetPreferences: config.AssetPreferences{Formats: []string{"tar.gz", "zip"}}}
			rec := newHistoryRecord("rec1", "cli", "tool", "v1.2.3", "tool_linux_amd64", "tool", filepath.Join(t.TempDir(), "bin", "tool"))
			rec.PinLevel = tt.level

			cmd := &cobra.Command{}
			addUpgradeFlags(cmd)
			if err := cmd.Flags().Set("dry-run", "true"); err != nil {
				t.Fatalf("set dry-run: %v", err)
			}

			var out strings.Builder
			cmd.SetOut(&out)

			outcome, err := newUpgrader(cfg, openTestHistory(t, filepath.Join(t.TempDir(), "history.json")), disabledCooldown(), true).upgradePackage(cmd.OutOrStdout(), rec)
			if err != nil {
				t.Fatalf("upgradePackage() error: %v", err)
			}
			if outcome.Outcome != outcomeWouldUpgrade {
				t.Fatalf("upgradePackage() outcome = %q, want would-upgrade", outcome.Outcome)
			}
			if !strings.Contains(out.String(), tt.wantPolicyLine) {
				t.Fatalf("upgradePackage() output = %q, want policy line %q", out.String(), tt.wantPolicyLine)
			}
			if !strings.Contains(out.String(), "to "+tt.wantTag) {
				t.Fatalf("upgradePackage() output = %q, want upgrade target %q", out.String(), tt.wantTag)
			}
		})
	}
}

func TestUpgradeRecordPatchPinIsUnchanged(t *testing.T) {
	client := &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			t.Fatalf("GetLatestRelease() should not be called for patch pin")
			return nil, nil
		},
		listReleases: func(owner, repo string, limit int) ([]github.Release, error) {
			t.Fatalf("ListReleases() should not be called for patch pin")
			return nil, nil
		},
	}
	useTestCommandDeps(t, client)

	cfg := &config.AppConfig{}
	rec := newHistoryRecord("rec1", "cli", "tool", "v1.2.3", "tool_linux_amd64", "tool", filepath.Join(t.TempDir(), "bin", "tool"))
	rec.PinLevel = history.PinPatch

	cmd := &cobra.Command{}
	var out strings.Builder
	cmd.SetOut(&out)

	outcome, err := newUpgrader(cfg, openTestHistory(t, filepath.Join(t.TempDir(), "history.json")), disabledCooldown(), false).upgradePackage(cmd.OutOrStdout(), rec)
	if err != nil {
		t.Fatalf("upgradePackage() error: %v", err)
	}
	if outcome.Outcome != outcomeUnchanged {
		t.Fatalf("upgradePackage() outcome = %q, want unchanged", outcome.Outcome)
	}
	if !strings.Contains(out.String(), "Pin policy: patch (locked to exact release v1.2.3)") {
		t.Fatalf("upgradePackage() output = %q, want patch policy", out.String())
	}
}
