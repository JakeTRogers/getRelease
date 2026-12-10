package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/github"
	"github.com/JakeTRogers/getRelease/internal/history"
	"github.com/JakeTRogers/getRelease/internal/selector"
)

func TestInitConfigSetsLogLevel(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "xdg-config"))
	useTestCommandDeps(t, nil)

	oldLogger := slog.Default()
	t.Cleanup(func() {
		slog.SetDefault(oldLogger)
	})

	tests := []struct {
		name        string
		verbose     string
		enableInfo  bool
		enableDebug bool
	}{
		{name: "default", verbose: "0", enableInfo: false, enableDebug: false},
		{name: "info", verbose: "1", enableInfo: true, enableDebug: false},
		{name: "debug", verbose: "2", enableInfo: true, enableDebug: true},
		{name: "extra -v stays debug", verbose: "3", enableInfo: true, enableDebug: true},
	}

	for _, tt := range tests {
		cmd := &cobra.Command{}
		cmd.Flags().Count("verbose", "")
		if err := cmd.Flags().Set("verbose", tt.verbose); err != nil {
			t.Fatalf("%s: set verbose: %v", tt.name, err)
		}

		if err := initConfig(cmd); err != nil {
			t.Fatalf("%s: initConfig() error: %v", tt.name, err)
		}

		logger := slog.Default()
		if !logger.Enabled(context.Background(), slog.LevelWarn) {
			t.Fatalf("%s: warnings disabled, want them shown at every verbosity", tt.name)
		}
		if got := logger.Enabled(context.Background(), slog.LevelInfo); got != tt.enableInfo {
			t.Fatalf("%s: info enabled = %v, want %v", tt.name, got, tt.enableInfo)
		}
		if got := logger.Enabled(context.Background(), slog.LevelDebug); got != tt.enableDebug {
			t.Fatalf("%s: debug enabled = %v, want %v", tt.name, got, tt.enableDebug)
		}
	}
}

func TestResolveRepo(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))

	tests := []struct {
		name      string
		args      []string
		owner     string
		repo      string
		url       string
		host      string
		tag       string
		wantOwner string
		wantRepo  string
		wantHost  string
		wantTag   string
		wantErr   string
	}{
		{name: "owner repo flags default to github.com", owner: "cli", repo: "tool", wantOwner: "cli", wantRepo: "tool", wantHost: "github.com"},
		{name: "tag flag", owner: "cli", repo: "tool", tag: "v1.0.0", wantOwner: "cli", wantRepo: "tool", wantHost: "github.com", wantTag: "v1.0.0"},
		{name: "url flag", url: "https://github.com/cli/tool", wantOwner: "cli", wantRepo: "tool", wantHost: "github.com"},
		{name: "enterprise url carries its host", url: "https://acme.ghe.com/cli/tool", wantOwner: "cli", wantRepo: "tool", wantHost: "acme.ghe.com"},
		{name: "host flag targets enterprise", owner: "cli", repo: "tool", host: "acme.ghe.com", wantOwner: "cli", wantRepo: "tool", wantHost: "acme.ghe.com"},
		{name: "host flag rejects unsupported host", owner: "cli", repo: "tool", host: "github.acme.internal", wantErr: "unsupported GitHub host"},
		{name: "unsupported url host", url: "https://gitlab.com/cli/tool", wantErr: "not a supported GitHub URL"},
		{name: "missing repo", owner: "cli", wantErr: "--owner and --repo must be used together"},
		{name: "missing owner", repo: "tool", wantErr: "--owner and --repo must be used together"},
		{name: "missing all", wantErr: "specify a repository"},
		{name: "argument defaults to github.com", args: []string{"cli/tool"}, wantOwner: "cli", wantRepo: "tool", wantHost: "github.com"},
		{name: "argument with tag", args: []string{"cli/tool@v1.0.0"}, wantOwner: "cli", wantRepo: "tool", wantHost: "github.com", wantTag: "v1.0.0"},
		{name: "argument with tag flag", args: []string{"cli/tool"}, tag: "v1.0.0", wantOwner: "cli", wantRepo: "tool", wantHost: "github.com", wantTag: "v1.0.0"},
		{name: "argument with host flag", args: []string{"cli/tool"}, host: "acme.ghe.com", wantOwner: "cli", wantRepo: "tool", wantHost: "acme.ghe.com"},
		{name: "enterprise host argument with tag", args: []string{"acme.ghe.com/cli/tool@v1.0.0"}, wantOwner: "cli", wantRepo: "tool", wantHost: "acme.ghe.com", wantTag: "v1.0.0"},
		{name: "url argument", args: []string{"https://acme.ghe.com/cli/tool"}, wantOwner: "cli", wantRepo: "tool", wantHost: "acme.ghe.com"},
		{name: "invalid argument", args: []string{"cli/tool@"}, wantErr: "missing tag after @"},
		{name: "argument and owner flag", args: []string{"cli/tool"}, owner: "cli", wantErr: "not both"},
		{name: "argument and repo flag", args: []string{"cli/tool"}, repo: "tool", wantErr: "not both"},
		{name: "argument and url flag", args: []string{"cli/tool"}, url: "https://github.com/cli/tool", wantErr: "not both"},
		{name: "argument tag and tag flag", args: []string{"cli/tool@v1.0.0"}, tag: "v2.0.0", wantErr: "--tag, not both"},
		{name: "host argument and host flag", args: []string{"acme.ghe.com/cli/tool"}, host: "acme.ghe.com", wantErr: "--host cannot be used"},
	}

	for _, tt := range tests {
		cmd := &cobra.Command{}
		cmd.Flags().String("owner", "", "")
		cmd.Flags().String("repo", "", "")
		cmd.Flags().String("url", "", "")
		cmd.Flags().String("host", "", "")
		cmd.Flags().String("tag", "", "")

		for name, value := range map[string]string{"owner": tt.owner, "repo": tt.repo, "url": tt.url, "host": tt.host, "tag": tt.tag} {
			if err := cmd.Flags().Set(name, value); err != nil {
				t.Fatalf("%s: set %s: %v", tt.name, name, err)
			}
		}

		ref, err := resolveRepo(cmd, tt.args, nil)
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("%s: resolveRepo() error = %v, want substring %q", tt.name, err, tt.wantErr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: resolveRepo() error = %v", tt.name, err)
		}
		if want := (github.RepoRef{Owner: tt.wantOwner, Repo: tt.wantRepo, Host: tt.wantHost, Tag: tt.wantTag}); ref != want {
			t.Fatalf("%s: resolveRepo() = %+v, want %+v", tt.name, ref, want)
		}
	}
}

func TestResolveRepoUsesHistoryHost(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))

	ghe := newHistoryRecord("id-1", "cli", "tool", "v1.0.0", "tool", "tool", "/usr/local/bin/tool")
	ghe.Host = "acme.ghe.com"
	public := newHistoryRecord("id-2", "cli", "other", "v1.0.0", "other", "other", "/usr/local/bin/other")
	writeHistoryRecords(t, []history.Package{ghe, public})

	loaded := func() *history.History {
		h, err := openHistory()
		if err != nil {
			t.Fatalf("open history: %v", err)
		}
		return h
	}
	newCmd := func(owner, repo, host string) *cobra.Command {
		cmd := &cobra.Command{}
		cmd.Flags().String("owner", owner, "")
		cmd.Flags().String("repo", repo, "")
		cmd.Flags().String("url", "", "")
		cmd.Flags().String("host", host, "")
		cmd.Flags().String("tag", "", "")
		return cmd
	}

	t.Run("recorded enterprise host used automatically", func(t *testing.T) {
		ref, err := resolveRepo(newCmd("cli", "tool", ""), nil, loaded())
		if err != nil {
			t.Fatalf("resolveRepo() error = %v", err)
		}
		if ref.Host != "acme.ghe.com" {
			t.Errorf("resolveRepo() host = %q, want %q", ref.Host, "acme.ghe.com")
		}
	})

	t.Run("recorded enterprise host used for repository argument", func(t *testing.T) {
		ref, err := resolveRepo(newCmd("", "", ""), []string{"cli/tool"}, loaded())
		if err != nil {
			t.Fatalf("resolveRepo() error = %v", err)
		}
		if ref.Host != "acme.ghe.com" {
			t.Errorf("resolveRepo() host = %q, want %q", ref.Host, "acme.ghe.com")
		}
	})

	t.Run("record without host defaults to github.com", func(t *testing.T) {
		ref, err := resolveRepo(newCmd("cli", "other", ""), nil, loaded())
		if err != nil {
			t.Fatalf("resolveRepo() error = %v", err)
		}
		if ref.Host != "github.com" {
			t.Errorf("resolveRepo() host = %q, want %q", ref.Host, "github.com")
		}
	})

	t.Run("bare owner/repo recorded on several hosts is ambiguous", func(t *testing.T) {
		both := newHistoryRecord("id-3", "cli", "dual", "v1.0.0", "dual", "dual", "/usr/local/bin/dual")
		bothGHE := both
		bothGHE.ID = "id-4"
		bothGHE.Host = "acme.ghe.com"
		writeHistoryRecords(t, []history.Package{ghe, public, both, bothGHE})

		for name, cmd := range map[string]*cobra.Command{
			"owner and repo flags": newCmd("cli", "dual", ""),
			"argument":             newCmd("", "", ""),
		} {
			var args []string
			if name == "argument" {
				args = []string{"cli/dual"}
			}
			_, err := resolveRepo(cmd, args, loaded())
			if err == nil {
				t.Fatalf("%s: resolveRepo() error = nil, want an ambiguity error", name)
			}
			for _, want := range []string{"cli/dual", "acme.ghe.com", "host/owner/repo", "--host"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%s: resolveRepo() error = %q, want it to mention %q", name, err, want)
				}
			}
		}

		for name, c := range map[string]struct {
			cmd  *cobra.Command
			args []string
			want string
		}{
			"host flag":     {newCmd("cli", "dual", "acme.ghe.com"), nil, "acme.ghe.com"},
			"host argument": {newCmd("", "", ""), []string{"github.com/cli/dual"}, "github.com"},
		} {
			ref, err := resolveRepo(c.cmd, c.args, loaded())
			if err != nil || ref.Host != c.want {
				t.Errorf("%s: resolveRepo() = host %q, err %v; want host %q", name, ref.Host, err, c.want)
			}
		}
	})

	t.Run("host flag overrides recorded host", func(t *testing.T) {
		ref, err := resolveRepo(newCmd("cli", "tool", "github.com"), nil, loaded())
		if err != nil {
			t.Fatalf("resolveRepo() error = %v", err)
		}
		if ref.Host != "github.com" {
			t.Errorf("resolveRepo() host = %q, want %q", ref.Host, "github.com")
		}
	})
}

func TestRunRootRepositoryArgumentWithTag(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))

	client := &fakeReleaseClient{
		getReleaseByTag: func(owner, repo, tag string) (*github.Release, error) {
			if owner != "cli" || repo != "tool" || tag != "v1.2.3" {
				t.Fatalf("GetReleaseByTag() called with %s/%s@%s, want cli/tool@v1.2.3", owner, repo, tag)
			}
			return &github.Release{
				TagName: "v1.2.3",
				Assets: []github.Asset{{
					Name:        "tool_linux_amd64",
					DownloadURL: "https://example.invalid/tool_linux_amd64",
				}},
			}, nil
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			return writeDownloadedBinary(t, destPath), nil
		},
	}
	useTestCommandDeps(t, client)
	setTestConfig(filepath.Join(t.TempDir(), "downloads"), filepath.Join(t.TempDir(), "bin"))

	cmd := &cobra.Command{}
	addRootTestFlags(cmd)
	if err := cmd.Flags().Set("download-only", "true"); err != nil {
		t.Fatalf("set download-only: %v", err)
	}
	if err := cmd.Flags().Set("format", "json"); err != nil {
		t.Fatalf("set format: %v", err)
	}

	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runRoot(cmd, []string{"cli/tool@v1.2.3"}); err != nil {
		t.Fatalf("runRoot() error: %v", err)
	}

	var got rootCommandResult
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal() error: %v", err)
	}
	if got.Owner != "cli" || got.Repo != "tool" || got.RequestedTag != "v1.2.3" || got.ReleaseTag != "v1.2.3" {
		t.Fatalf("runRoot() result = %+v, want cli/tool with requested and release tag v1.2.3", got)
	}
}

func TestRunRootKeepsSameRepoOnOtherHostInHistory(t *testing.T) {
	baseDir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(baseDir, "xdg-data"))

	client := &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			return &github.Release{
				TagName: "v2.0.0",
				Assets:  []github.Asset{{Name: "tool_linux_amd64", DownloadURL: "https://example.invalid/tool_linux_amd64"}},
			}, nil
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
	setTestConfig(filepath.Join(baseDir, "downloads"), installDir)

	ghe := newHistoryRecord("ghe-1", "cli", "tool", "v1.0.0", "tool", "tool", "/ghe/bin/tool")
	ghe.Host = "acme.ghe.com"
	ghe.PinLevel = history.PinMinor
	writeHistoryRecords(t, []history.Package{ghe})

	cmd := &cobra.Command{}
	addRootTestFlags(cmd)
	if err := cmd.Flags().Set("host", "github.com"); err != nil {
		t.Fatalf("set host: %v", err)
	}
	cmd.SetOut(&bytes.Buffer{})

	if err := runRoot(cmd, []string{"cli/tool"}); err != nil {
		t.Fatalf("runRoot() error: %v", err)
	}

	records := loadHistoryRecords(t)
	if len(records) != 2 {
		t.Fatalf("history records = %d, want the GHE record kept and a github.com record added: %+v", len(records), records)
	}
	if records[0].Host != "acme.ghe.com" || records[0].Tag != "v1.0.0" || records[0].PinLevel != history.PinMinor {
		t.Fatalf("GHE record = %+v, want it untouched", records[0])
	}
	if records[1].Host != "" || records[1].Tag != "v2.0.0" || records[1].PinLevel != history.PinNone {
		t.Fatalf("github.com record = %+v, want a new unpinned record at v2.0.0", records[1])
	}
}

func TestRunRootInstallsBinaryAndUpdatesHistory(t *testing.T) {
	baseDir := t.TempDir()
	xdgData := filepath.Join(baseDir, "xdg-data")
	t.Setenv("XDG_DATA_HOME", xdgData)

	client := &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			return &github.Release{
				TagName: "v2.0.0",
				Name:    "Tool 2.0.0",
				Assets: []github.Asset{{
					Name:        "tool_linux_amd64",
					DownloadURL: "https://example.invalid/tool_linux_amd64",
				}},
			}, nil
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			return writeDownloadedBinary(t, destPath), nil
		},
	}
	useTestCommandDeps(t, client)

	workDir := filepath.Join(baseDir, "downloads")
	installDir := filepath.Join(baseDir, "bin")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatalf("create install dir: %v", err)
	}
	setTestConfig(workDir, installDir)

	cmd := &cobra.Command{}
	addRootTestFlags(cmd)
	if err := cmd.Flags().Set("owner", "cli"); err != nil {
		t.Fatalf("set owner: %v", err)
	}
	if err := cmd.Flags().Set("repo", "tool"); err != nil {
		t.Fatalf("set repo: %v", err)
	}

	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runRoot(cmd, nil); err != nil {
		t.Fatalf("runRoot() error: %v", err)
	}

	installedPath := filepath.Join(installDir, "tool")
	if _, err := os.Stat(installedPath); err != nil {
		t.Fatalf("installed file missing: %v", err)
	}
	// Each step is printed as it happens, ahead of the summary.
	wantSteps := "  -> tool_linux_amd64 (0 B, auto-selected, single match)\n" +
		"Downloading tool_linux_amd64...\n" +
		"  Downloaded 20 B\n" +
		"  Installing tool_linux_amd64 -> " + filepath.Join(installDir, "tool") + "\n" +
		"  Removed download directory " + workDir
	if !strings.Contains(out.String(), wantSteps) {
		t.Fatalf("runRoot() output = %q, want the steps %q", out.String(), wantSteps)
	}
	if !strings.Contains(out.String(), "History updated: cli/tool v2.0.0") {
		t.Fatalf("runRoot() output = %q, want history update message", out.String())
	}
	if !strings.Contains(out.String(), "Removed download directory "+workDir) {
		t.Fatalf("runRoot() output = %q, want download cleanup message", out.String())
	}
	if entries, err := os.ReadDir(workDir); err != nil || len(entries) != 0 {
		t.Fatalf("download dir entries = %v (err: %v), want the work dir removed", entries, err)
	}
	if !strings.Contains(out.String(), "Review the release notes: https://github.com/cli/tool/releases/tag/v2.0.0") {
		t.Fatalf("runRoot() output = %q, want release notes link", out.String())
	}

	records := loadHistoryRecords(t)
	if len(records) != 1 {
		t.Fatalf("history records = %d, want 1", len(records))
	}
	if records[0].Owner != "cli" || records[0].Repo != "tool" || records[0].Tag != "v2.0.0" {
		t.Fatalf("history record = %+v, want updated release metadata", records[0])
	}
	if len(records[0].Binaries) != 1 || records[0].Binaries[0].InstalledAs != "tool" {
		t.Fatalf("history binaries = %+v, want installed binary entry", records[0].Binaries)
	}
	if records[0].Host != "" {
		t.Fatalf("history record host = %q, want empty for github.com", records[0].Host)
	}
}

func TestRunRootRecordsEnterpriseHostInHistory(t *testing.T) {
	baseDir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(baseDir, "xdg-data"))

	client := &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			return &github.Release{
				TagName: "v2.0.0",
				Assets: []github.Asset{{
					Name:        "tool_linux_amd64",
					DownloadURL: "https://acme.ghe.com/cli/tool/releases/download/v2.0.0/tool_linux_amd64",
				}},
			}, nil
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			return writeDownloadedBinary(t, destPath), nil
		},
	}
	useTestCommandDeps(t, client)

	var gotHost string
	newGitHubClient = func(host string) (releaseClient, error) {
		gotHost = host
		return client, nil
	}

	installDir := filepath.Join(baseDir, "bin")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatalf("create install dir: %v", err)
	}
	setTestConfig(filepath.Join(baseDir, "downloads"), installDir)

	cmd := &cobra.Command{}
	addRootTestFlags(cmd)
	if err := cmd.Flags().Set("owner", "cli"); err != nil {
		t.Fatalf("set owner: %v", err)
	}
	if err := cmd.Flags().Set("repo", "tool"); err != nil {
		t.Fatalf("set repo: %v", err)
	}
	if err := cmd.Flags().Set("host", "acme.ghe.com"); err != nil {
		t.Fatalf("set host: %v", err)
	}

	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runRoot(cmd, nil); err != nil {
		t.Fatalf("runRoot() error: %v", err)
	}

	if gotHost != "acme.ghe.com" {
		t.Fatalf("newGitHubClient host = %q, want %q", gotHost, "acme.ghe.com")
	}
	if !strings.Contains(out.String(), "Review the release notes: https://acme.ghe.com/cli/tool/releases/tag/v2.0.0") {
		t.Fatalf("runRoot() output = %q, want enterprise release notes link", out.String())
	}

	records := loadHistoryRecords(t)
	if len(records) != 1 {
		t.Fatalf("history records = %d, want 1", len(records))
	}
	if records[0].Host != "acme.ghe.com" {
		t.Fatalf("history record host = %q, want %q", records[0].Host, "acme.ghe.com")
	}
}

func TestCanonicalRepoName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                 string
		owner, repo, htmlURL string
		wantOwner, wantRepo  string
	}{
		{
			name: "adopts GitHub spelling", owner: "JuneGunn", repo: "FZF",
			htmlURL:   "https://github.com/junegunn/fzf/releases/tag/v0.74.4",
			wantOwner: "junegunn", wantRepo: "fzf",
		},
		{
			name: "enterprise host", owner: "ACME", repo: "Tool",
			htmlURL:   "https://acme.ghe.com/acme/tool/releases/tag/v1.0.0",
			wantOwner: "acme", wantRepo: "tool",
		},
		{
			name: "keeps requested name for a different repository", owner: "old-owner", repo: "old-name",
			htmlURL:   "https://github.com/new-owner/new-name/releases/tag/v1.0.0",
			wantOwner: "old-owner", wantRepo: "old-name",
		},
		{
			name: "keeps requested name without a URL", owner: "Cli", repo: "Tool",
			wantOwner: "Cli", wantRepo: "Tool",
		},
	}
	for _, tt := range tests {
		gotOwner, gotRepo := canonicalRepoName(tt.owner, tt.repo, &github.Release{HTMLURL: tt.htmlURL})
		if gotOwner != tt.wantOwner || gotRepo != tt.wantRepo {
			t.Errorf("%s: canonicalRepoName() = %s/%s, want %s/%s", tt.name, gotOwner, gotRepo, tt.wantOwner, tt.wantRepo)
		}
	}
}

func TestRunRootMixedCaseReinstallUpdatesExistingRecord(t *testing.T) {
	baseDir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(baseDir, "xdg-data"))

	client := &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			return &github.Release{
				TagName: "v2.0.0",
				HTMLURL: "https://github.com/cli/tool/releases/tag/v2.0.0",
				Assets: []github.Asset{{
					Name:        "tool_linux_amd64",
					DownloadURL: "https://example.invalid/tool_linux_amd64",
				}},
			}, nil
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
	setTestConfig(filepath.Join(baseDir, "downloads"), installDir)
	writeHistoryRecords(t, []history.Package{
		newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", filepath.Join(installDir, "tool")),
	})

	cmd := &cobra.Command{}
	addRootTestFlags(cmd)
	if err := cmd.Flags().Set("owner", "CLI"); err != nil {
		t.Fatalf("set owner: %v", err)
	}
	if err := cmd.Flags().Set("repo", "Tool"); err != nil {
		t.Fatalf("set repo: %v", err)
	}
	cmd.SetOut(&bytes.Buffer{})
	var errOut bytes.Buffer
	cmd.SetErr(&errOut)

	if err := runRoot(cmd, nil); err != nil {
		t.Fatalf("runRoot() error: %v", err)
	}
	if errOut.Len() != 0 {
		t.Fatalf("stderr = %q, want no untracked-binary note when reinstalling the same binary", errOut.String())
	}

	records := loadHistoryRecords(t)
	if len(records) != 1 {
		t.Fatalf("history records = %d, want 1 (no case-variant duplicate): %+v", len(records), records)
	}
	if records[0].ID != "rec1" || records[0].Owner != "cli" || records[0].Repo != "tool" || records[0].Tag != "v2.0.0" {
		t.Fatalf("history record = %+v, want rec1 cli/tool at v2.0.0", records[0])
	}
}

func TestRunRootReportsBinariesNoLongerTracked(t *testing.T) {
	baseDir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(baseDir, "xdg-data"))

	client := &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			return &github.Release{
				TagName: "v2.0.0",
				Assets: []github.Asset{{
					Name:        "tool_linux_amd64",
					DownloadURL: "https://example.invalid/tool_linux_amd64",
				}},
			}, nil
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			return writeDownloadedBinary(t, destPath), nil
		},
	}
	useTestCommandDeps(t, client)

	installDir := filepath.Join(baseDir, "bin")
	oldPath := filepath.Join(installDir, "tool")
	writeExecutableFile(t, oldPath)
	setTestConfig(filepath.Join(baseDir, "downloads"), installDir)
	writeHistoryRecords(t, []history.Package{
		newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", oldPath),
	})

	cmd := &cobra.Command{}
	addRootTestFlags(cmd)
	for flag, value := range map[string]string{"owner": "cli", "repo": "tool", "install-as": "tool2", "format": "json"} {
		if err := cmd.Flags().Set(flag, value); err != nil {
			t.Fatalf("set %s: %v", flag, err)
		}
	}
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)

	if err := runRoot(cmd, nil); err != nil {
		t.Fatalf("runRoot() error: %v", err)
	}

	var result rootCommandResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("decode JSON output: %v\n%s", err, out.String())
	}
	if want := []string{oldPath}; !reflect.DeepEqual(result.Untracked, want) {
		t.Fatalf("result.Untracked = %v, want %v", result.Untracked, want)
	}
	wantNote := "Note: " + oldPath + " from the previous cli/tool install (v1.0.0) is no longer tracked; it was left in place"
	if !strings.Contains(errOut.String(), wantNote) {
		t.Fatalf("stderr = %q, want %q", errOut.String(), wantNote)
	}
	if _, err := os.Stat(oldPath); err != nil {
		t.Fatalf("previous binary should be left in place: %v", err)
	}

	records := loadHistoryRecords(t)
	if len(records) != 1 || len(records[0].Binaries) != 1 || records[0].Binaries[0].InstalledAs != "tool2" {
		t.Fatalf("history = %+v, want one record tracking tool2", records)
	}
}

func TestRunRootCancelledSelectionReturnsError(t *testing.T) {
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(owner, repo string) (*github.Release, error) {
			return &github.Release{
				TagName: "v1.0.0",
				Assets: []github.Asset{
					{Name: "tool_linux_amd64.tar.gz"},
					{Name: "tool-extended_linux_amd64.tar.gz"},
				},
			}, nil
		},
		downloadAsset: func(github.Asset, string) (int64, error) {
			t.Fatal("DownloadAsset() should not be called after a cancelled selection")
			return 0, nil
		},
	})
	selectItems = func([]string, string) (int, error) {
		return -1, selector.ErrCancelled
	}

	baseDir := t.TempDir()
	setTestConfig(filepath.Join(baseDir, "downloads"), filepath.Join(baseDir, "bin"))

	cmd := &cobra.Command{}
	addRootTestFlags(cmd)
	if err := cmd.Flags().Set("owner", "cli"); err != nil {
		t.Fatalf("set owner: %v", err)
	}
	if err := cmd.Flags().Set("repo", "tool"); err != nil {
		t.Fatalf("set repo: %v", err)
	}
	cmd.SetOut(&bytes.Buffer{})

	if err := runRoot(cmd, nil); !errors.Is(err, selector.ErrCancelled) {
		t.Fatalf("runRoot() error = %v, want selector.ErrCancelled", err)
	}
}

func TestRunRootReportsAlternateTagSpelling(t *testing.T) {
	baseDir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(baseDir, "xdg-data"))
	useTestCommandDeps(t, &fakeReleaseClient{
		// The client resolved the requested "1.2.3" to the "v1.2.3" tag.
		getReleaseByTag: func(_, _, tag string) (*github.Release, error) {
			return &github.Release{TagName: "v" + tag, Assets: []github.Asset{{
				Name:        "tool_linux_amd64",
				DownloadURL: "https://example.invalid/tool_linux_amd64",
			}}}, nil
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			return writeDownloadedBinary(t, destPath), nil
		},
	})
	installDir := filepath.Join(baseDir, "bin")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	setTestConfig(filepath.Join(baseDir, "downloads"), installDir)

	cmd := &cobra.Command{}
	addRootTestFlags(cmd)
	for flag, value := range map[string]string{"owner": "cli", "repo": "tool", "tag": "1.2.3"} {
		if err := cmd.Flags().Set(flag, value); err != nil {
			t.Fatalf("set %s: %v", flag, err)
		}
	}
	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runRoot(cmd, nil); err != nil {
		t.Fatalf("runRoot() error: %v", err)
	}
	if !strings.Contains(out.String(), "Fetching 1.2.3 release for cli/tool...\n  tag 1.2.3 not found, using v1.2.3\n") {
		t.Fatalf("runRoot() output = %q, want tag fallback note under the heading", out.String())
	}
	if records := loadHistoryRecords(t); len(records) != 1 || records[0].Tag != "v1.2.3" {
		t.Fatalf("history = %+v, want the resolved tag v1.2.3 recorded", records)
	}
}

func TestRunRootNormalizesPlatformOverrides(t *testing.T) {
	baseDir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(baseDir, "xdg-data"))
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(_, _ string) (*github.Release, error) {
			return &github.Release{TagName: "v1.0.0", Assets: []github.Asset{
				{Name: "tool_linux_amd64", DownloadURL: "https://example.invalid/amd64"},
				{Name: "tool_linux_arm64", DownloadURL: "https://example.invalid/arm64"},
			}}, nil
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			return writeDownloadedBinary(t, destPath), nil
		},
	})
	installDir := filepath.Join(baseDir, "bin")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	setTestConfig(filepath.Join(baseDir, "downloads"), installDir)
	cfgViper.Set("assetPreferences.os", "Linux")
	cfgViper.Set("assetPreferences.arch", "aarch64")

	cmd := &cobra.Command{}
	addRootTestFlags(cmd)
	for flag, value := range map[string]string{"owner": "cli", "repo": "tool"} {
		if err := cmd.Flags().Set(flag, value); err != nil {
			t.Fatalf("set %s: %v", flag, err)
		}
	}
	cmd.SetOut(&bytes.Buffer{})

	if err := runRoot(cmd, nil); err != nil {
		t.Fatalf("runRoot() error: %v", err)
	}
	records := loadHistoryRecords(t)
	if len(records) != 1 || records[0].Asset.Name != "tool_linux_arm64" || records[0].OS != "linux" || records[0].Arch != "arm64" {
		t.Fatalf("history = %+v, want the arm64 asset recorded as linux/arm64", records)
	}
}

func TestRunRootStopsOnUnreadableHistoryBeforeDownloading(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		flags map[string]string
	}{
		{name: "bare owner/repo", args: []string{"cli/tool"}},
		{name: "host flag", args: []string{"cli/tool"}, flags: map[string]string{"host": "github.com"}},
		{name: "repository URL", flags: map[string]string{"url": "https://github.com/cli/tool"}},
		{name: "download only", args: []string{"github.com/cli/tool"}, flags: map[string]string{"download-only": "true"}},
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
			if err := os.WriteFile(historyPath, []byte("{not json"), 0o644); err != nil {
				t.Fatal(err)
			}

			cmd := &cobra.Command{}
			addRootTestFlags(cmd)
			for flag, value := range tt.flags {
				if err := cmd.Flags().Set(flag, value); err != nil {
					t.Fatalf("set %s: %v", flag, err)
				}
			}
			cmd.SetOut(&bytes.Buffer{})

			err := runRoot(cmd, tt.args)
			if err == nil || !strings.Contains(err.Error(), "loading history") {
				t.Fatalf("runRoot() error = %v, want the History load failure", err)
			}
			for _, dir := range []string{"downloads", "bin"} {
				if _, err := os.Stat(filepath.Join(baseDir, dir)); !os.IsNotExist(err) {
					t.Errorf("%s exists (stat err: %v), want nothing written", dir, err)
				}
			}
		})
	}
}
