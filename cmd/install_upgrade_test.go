package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
	"github.com/JakeTRogers/getRelease/v2/internal/selector"
)

// runCommand runs install or upgrade as the command line would, with flags
// set and args as its arguments, and returns what it wrote.
func runCommand(t *testing.T, upgrade bool, args []string, flags map[string]string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err = runCommandTo(t, &out, &errOut, upgrade, args, flags)
	return out.String(), errOut.String(), err
}

// runCommandTo is runCommand writing to stdout and stderr.
func runCommandTo(t *testing.T, stdout, stderr io.Writer, upgrade bool, args []string, flags map[string]string) error {
	t.Helper()
	cmd := &cobra.Command{}
	run := runRoot
	if upgrade {
		addUpgradeFlags(cmd)
		run = runUpgrade
	} else {
		addInstallFlags(cmd)
	}
	cmd.Flags().Count("verbose", "")
	for name, value := range flags {
		if err := cmd.Flags().Set(name, value); err != nil {
			t.Fatalf("set %s: %v", name, err)
		}
	}
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	startLog(t, cmd)
	return run(cmd, args)
}

// withFlag returns flags with name set to value too.
func withFlag(flags map[string]string, name, value string) map[string]string {
	with := map[string]string{name: value}
	maps.Copy(with, flags)
	return with
}

// TestInstallEndToEnd is the smoke test of install: flags, the cmd seams, the
// packages module and the text report, wired together.
func TestInstallEndToEnd(t *testing.T) {
	baseDir := t.TempDir()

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
	want := `🔄 Installing cli/tool v2.0.0
  Downloading tool_linux_amd64...
  Installing tool_linux_amd64 -> {{BIN}}/tool
📦 Installed cli/tool v2.0.0 -> {{BIN}}/tool
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v2.0.0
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

// TestInstallOnMuslChoosesTheMuslBuild checks that the C library of the system
// reaches the choice of the Asset: on Linux with musl, an Install takes the
// musl build over the glibc one it takes elsewhere.
func TestInstallOnMuslChoosesTheMuslBuild(t *testing.T) {
	baseDir := t.TempDir()
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(_, _ string) (*github.Release, error) {
			return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{
				{Name: "tool-x86_64-unknown-linux-gnu"},
				{Name: "tool-x86_64-unknown-linux-musl"},
			}}, nil
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			return writeDownloadedBinary(t, destPath), nil
		},
	})
	systemLibc = func() platform.Libc { return platform.Musl }
	setTestConfig(t, filepath.Join(baseDir, "downloads"), filepath.Join(baseDir, "bin"))

	if _, _, err := runCommand(t, false, []string{"cli/tool"}, nil); err != nil {
		t.Fatalf("runRoot() error: %v", err)
	}
	if pkgs := loadHistoryRecords(t); len(pkgs) != 1 || pkgs[0].Asset.Name != "tool-x86_64-unknown-linux-musl" {
		t.Fatalf("History = %+v, want cli/tool installed from tool-x86_64-unknown-linux-musl", pkgs)
	}
}

// TestInstallChoosesByTheConfiguredPreferences checks that the configured
// formats and exclude patterns reach the choice of the Asset. Without the
// formats, the first Asset here would do, and without the exclude patterns the
// second.
func TestInstallChoosesByTheConfiguredPreferences(t *testing.T) {
	client := latestV2Client(t)
	client.getLatestRelease = func(_, _ string) (*github.Release, error) {
		return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{
			{Name: "tool_linux_amd64.tar.gz"},
			{Name: "tool-debug_linux_amd64.zip"},
			{Name: "tool_linux_amd64.zip"},
		}}, nil
	}
	useTestCommandDeps(t, client)
	setTestConfig(t, t.TempDir(), t.TempDir())
	setConfig(t, "assetPreferences.formats", "zip,tar.gz")
	setConfig(t, "assetPreferences.excludePatterns", "*-debug_*")

	out, _, err := runCommand(t, false, []string{"cli/tool"}, map[string]string{"download-only": "true"})
	if err != nil {
		t.Fatalf("runRoot() error: %v", err)
	}
	if want := "\n  Downloading tool_linux_amd64.zip...\n"; !strings.Contains(out, want) {
		t.Errorf("stdout =\n%s\nwant it to hold %s", out, want)
	}
}

// severalRepositories are the arguments of an install of several
// repositories, as setupSeveralInstalls serves them: one that installs, one
// that fails and one that installs the tag it names.
var severalRepositories = []string{"cli/tool", "cli/broken", "cli/other@v1.0.0"}

// setupSeveralInstalls serves every repository's latest Release at v2.0.0 and
// every tag asked for, each with one raw Asset named after the repository,
// but fails every request about cli/broken. It returns the Install directory.
func setupSeveralInstalls(t *testing.T) (binDir string) {
	t.Helper()
	release := func(repo, tag string) (*github.Release, error) {
		if repo == "broken" {
			return nil, errors.New("boom")
		}
		return &github.Release{TagName: tag, Assets: []github.Asset{{Name: repo + "_linux_amd64", Size: 2048}}}, nil
	}
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(_, repo string) (*github.Release, error) { return release(repo, "v2.0.0") },
		getReleaseByTag:  func(_, repo, tag string) (*github.Release, error) { return release(repo, tag) },
		downloadAsset:    func(_ github.Asset, destPath string) (int64, error) { return writeDownloadedBinary(t, destPath), nil },
	})
	binDir = filepath.Join(t.TempDir(), "bin")
	setTestConfig(t, filepath.Join(t.TempDir(), "downloads"), binDir)
	return binDir
}

// assertSeveralInstalled checks that the run of severalRepositories ended with
// the one failure, and that History holds the other two.
func assertSeveralInstalled(t *testing.T, err error) {
	t.Helper()
	if err == nil || err.Error() != "install completed with failures:\ncli/broken: boom" {
		t.Errorf("runRoot() error = %v, want the one failure", err)
	}
	var recorded []string
	for _, pkg := range loadHistoryRecords(t) {
		recorded = append(recorded, pkg.Label()+"@"+pkg.Tag)
	}
	if want := []string{"cli/tool@v2.0.0", "cli/other@v1.0.0"}; !slices.Equal(recorded, want) {
		t.Errorf("History holds %v, want %v", recorded, want)
	}
}

// TestInstallOfSeveralRepositoriesEndToEnd checks that an install of several
// repositories installs each in turn, goes on past one that fails, and sums
// them up, as upgrade --all does.
func TestInstallOfSeveralRepositoriesEndToEnd(t *testing.T) {
	binDir := setupSeveralInstalls(t)
	// One stream for both, as on a terminal.
	var out bytes.Buffer

	err := runCommandTo(t, &out, &out, false, severalRepositories, nil)
	assertSeveralInstalled(t, err)
	want := `🔄 Installing cli/tool v2.0.0
  Downloading tool_linux_amd64...
  Installing tool_linux_amd64 -> {{BIN}}/tool
📦 Installed cli/tool v2.0.0 -> {{BIN}}/tool
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v2.0.0

🔴 Failed installing cli/broken: boom

🔄 Installing cli/other v1.0.0
  Downloading other_linux_amd64...
  Installing other_linux_amd64 -> {{BIN}}/other
📦 Installed cli/other v1.0.0 -> {{BIN}}/other
📰 Review the release notes: https://github.com/cli/other/releases/tag/v1.0.0

📊 Summary: 3 repositories, 2 installed, 1 failed
`
	if got := strings.ReplaceAll(out.String(), binDir, "{{BIN}}"); got != want {
		t.Errorf("output =\n%s\nwant\n%s", got, want)
	}
}

// TestInstallOfSeveralRepositoriesAsJSON checks that an install of several
// repositories prints one array, with an Outcome for each in the order named.
func TestInstallOfSeveralRepositoriesAsJSON(t *testing.T) {
	setupSeveralInstalls(t)

	out, _, err := runCommand(t, false, severalRepositories, map[string]string{"format": "json"})
	assertSeveralInstalled(t, err)
	type outcome struct{ Outcome, Label, To, RequestedTag, Error string }
	var got []outcome
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("output = %s, want one JSON array: %v", out, err)
	}
	want := []outcome{
		{Outcome: "installed", Label: "cli/tool", To: "v2.0.0"},
		{Outcome: "failed", Label: "cli/broken", Error: "boom"},
		{Outcome: "installed", Label: "cli/other", To: "v1.0.0", RequestedTag: "v1.0.0"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Outcomes =\n%+v\nwant\n%+v", got, want)
	}
}

// TestInstallOfSeveralRepositoriesChecksEveryArgumentFirst checks that every
// repository of an install of several is named on its Host before any is
// installed, so one that cannot be stops the run with nothing downloaded,
// installed or recorded.
func TestInstallOfSeveralRepositoriesChecksEveryArgumentFirst(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		flags   map[string]string
		wantErr string
	}{
		{name: "not a repository", args: []string{"cli/tool", "typo"}, wantErr: `invalid repository "typo"`},
		{
			name:    "host flag with a repository that names its own",
			args:    []string{"cli/tool", "acme.ghe.com/cli/other"},
			flags:   map[string]string{"host": "acme.ghe.com"},
			wantErr: `--host cannot be used with "acme.ghe.com/cli/other", which names its own host`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseDir := t.TempDir()
			useTestCommandDeps(t, nil)
			newGitHubClient = func(string, string, func(github.Wait)) (releaseClient, error) {
				t.Fatal("newGitHubClient() called, want the run stopped before reaching GitHub")
				return nil, nil
			}
			setTestConfig(t, filepath.Join(baseDir, "downloads"), filepath.Join(baseDir, "bin"))

			_, _, err := runCommand(t, false, tt.args, tt.flags)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want %q", err, tt.wantErr)
			}
			for _, dir := range []string{"downloads", "bin"} {
				if _, err := os.Stat(filepath.Join(baseDir, dir)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("%s exists (stat err: %v), want nothing written", dir, err)
				}
			}
			if pkgs := loadHistoryRecords(t); len(pkgs) != 0 {
				t.Errorf("History = %+v, want nothing recorded", pkgs)
			}
		})
	}
}

// TestInstallOnAppleSiliconUnderRosetta checks that whether Rosetta 2 is
// installed reaches the choice of the Asset: a Mac with Apple silicon takes an
// Asset built for amd64, when there is no other, only with Rosetta 2, and says
// so.
func TestInstallOnAppleSiliconUnderRosetta(t *testing.T) {
	tests := []struct {
		name    string
		rosetta bool
		// want is stdout, with {{BIN}} for the Install directory.
		want    string
		wantErr string
	}{
		{
			name:    "with Rosetta 2",
			rosetta: true,
			want: `🔄 Installing cli/tool v2.0.0
⚠️ No asset for darwin/arm64 — taking tool_darwin_amd64, built for amd64, to run under Rosetta 2
  Downloading tool_darwin_amd64...
  Installing tool_darwin_amd64 -> {{BIN}}/tool
📦 Installed cli/tool v2.0.0 -> {{BIN}}/tool
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v2.0.0
`,
		},
		{
			name:    "without Rosetta 2",
			wantErr: "no matching assets for darwin/arm64 (without Rosetta 2) in release v2.0.0; available: tool_darwin_amd64, tool_linux_arm64",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseDir := t.TempDir()
			useTestCommandDeps(t, &fakeReleaseClient{
				getLatestRelease: func(_, _ string) (*github.Release, error) {
					return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{{Name: "tool_darwin_amd64"}, {Name: "tool_linux_arm64"}}}, nil
				},
				downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
					return writeDownloadedBinary(t, destPath), nil
				},
			})
			systemRosetta = func() bool { return tt.rosetta }
			installDir := filepath.Join(baseDir, "bin")
			setTestConfig(t, filepath.Join(baseDir, "downloads"), installDir)
			setConfig(t, "assetPreferences.os", "darwin")
			setConfig(t, "assetPreferences.arch", "arm64")

			out, _, err := runCommand(t, false, []string{"cli/tool"}, nil)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("runRoot() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("runRoot() error: %v", err)
			}
			if got := strings.ReplaceAll(out, installDir, "{{BIN}}"); got != tt.want {
				t.Errorf("stdout =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// setupUpgradeAll records a Package for each way an Upgrade can go, and returns
// the Install directory. A Release that is out is named after its tag.
func setupUpgradeAll(t *testing.T) (binDir string) {
	t.Helper()
	daysAgo := func(days int) time.Time { return time.Now().Add(-time.Duration(days)*24*time.Hour - time.Hour) }
	release := func(tag string, age int) github.Release {
		return github.Release{TagName: tag, Name: tag, PublishedAt: daysAgo(age), Assets: []github.Asset{{
			Name: "tool_linux_amd64", Size: 2048, DownloadURL: "https://example.invalid/" + tag,
		}}}
	}
	// releases holds each repository's, most recent first.
	releases := map[string][]github.Release{
		"current":  {release("v1.0.0", 30)},
		"ahead":    {release("v0.9.0", 30)},
		"waiting":  {release("v1.2.0", 1), release("v1.1.0", 2), release("v1.0.0", 30)},
		"fallback": {release("v1.2.0", 2), release("v1.1.0", 20), release("v1.0.0", 30)},
		"pinned":   {release("v2.0.0", 20), release("v1.0.0", 30)},
		"upgraded": {release("v2.0.0", 20), release("v1.0.0", 30)},
	}
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(_, repo string) (*github.Release, error) {
			if repo == "broken" {
				return nil, errors.New("boom")
			}
			return &releases[repo][0], nil
		},
		listReleases:  func(_, repo string, _ int) ([]github.Release, error) { return releases[repo], nil },
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) { return writeDownloadedBinary(t, destPath), nil },
	})
	binDir = filepath.Join(t.TempDir(), "bin")
	setTestConfig(t, filepath.Join(t.TempDir(), "downloads"), binDir)
	setConfig(t, "cooldown", "10")
	var pkgs []history.Package
	for _, repo := range []string{"current", "ahead", "upgraded", "waiting", "pinned", "gone", "broken", "fallback"} {
		path := filepath.Join(binDir, repo)
		if repo != "gone" {
			writeExecutableFile(t, path)
		}
		pkg := newHistoryRecord(repo, "cli", repo, "v1.0.0", "tool_linux_amd64", repo, path)
		if repo == "pinned" {
			pkg.PinLevel = history.PinMinor
		}
		pkgs = append(pkgs, pkg)
	}
	writeHistoryRecords(t, pkgs)
	return binDir
}

// TestUpgradeAllEndToEnd checks what upgrade --all prints on a terminal: one
// line for each Package that is unchanged, and each status line in the color of
// its marker.
func TestUpgradeAllEndToEnd(t *testing.T) {
	const (
		red, green, yellow, blue, reset = "\x1b[31m", "\x1b[32m", "\x1b[33m", "\x1b[34m", "\x1b[0m"
		notes                           = blue + "📰 Review the release notes: https://github.com/cli/"
	)
	tests := []struct {
		name  string
		flags map[string]string
		want  string
	}{
		{
			name: "upgrade",
			want: "✓  cli/current: already at the latest release (v1.0.0)\n" +
				"✓  cli/ahead: v1.0.0 is newer than the latest release (v0.9.0), not downgrading\n" +
				"\n" +
				blue + "🔄 Upgrading cli/upgraded to v2.0.0" + reset + "\n" +
				"  Downloading tool_linux_amd64...\n" +
				"  Installing tool_linux_amd64 -> {{BIN}}/upgraded\n" +
				green + "✅ Upgraded cli/upgraded from v1.0.0 to v2.0.0" + reset + "\n" +
				notes + "upgraded/releases/tag/v2.0.0" + reset + "\n" +
				"\n" +
				yellow + "⏳ cli/waiting: staying at v1.0.0, 2 newer releases inside the 10-day cooldown" + reset + "\n" +
				yellow + "🔒 cli/pinned: staying at v1.0.0, nothing newer within the Pin level" + reset + "\n" +
				yellow + "⚠️ cli/gone: no Binary on disk; run getRelease cli/gone to install it again" + reset + "\n" +
				red + "🔴 Failed upgrading cli/broken: boom" + reset + "\n" +
				"\n" +
				blue + "🔄 Upgrading cli/fallback to v1.1.0" + reset + "\n" +
				yellow + "⏳ Release v1.2.0 is 2 day(s) old, cooldown is 10 days — falling back to v1.1.0" + reset + "\n" +
				"  Downloading tool_linux_amd64...\n" +
				"  Installing tool_linux_amd64 -> {{BIN}}/fallback\n" +
				green + "✅ Upgraded cli/fallback from v1.0.0 to v1.1.0" + reset + "\n" +
				notes + "fallback/releases/tag/v1.1.0" + reset + "\n" +
				"\n" +
				blue + "📊 Summary: 8 checked, 2 upgraded, 5 unchanged, 1 failed (1 unchanged with no Binary on disk)" + reset + "\n",
		},
		{
			name:  "verbose dry run",
			flags: map[string]string{"dry-run": "true", "verbose": "1"},
			want: "✓  cli/current: already at the latest release (v1.0.0)\n" +
				"✓  cli/ahead: v1.0.0 is newer than the latest release (v0.9.0), not downgrading\n" +
				"\n" +
				blue + "🔵 Would upgrade cli/upgraded from v1.0.0 to v2.0.0" + reset + "\n" +
				"  Release: v2.0.0\n" +
				"  -> tool_linux_amd64 (2.0 KB, auto-selected, single match)\n" +
				"  Download URL: https://example.invalid/v2.0.0\n" +
				notes + "upgraded/releases/tag/v2.0.0" + reset + "\n" +
				"\n" +
				yellow + "⏳ cli/waiting: staying at v1.0.0, 2 newer releases inside the 10-day cooldown" + reset + "\n" +
				yellow + "🔒 cli/pinned: staying at v1.0.0, nothing newer within the Pin level" + reset + "\n" +
				yellow + "⚠️ cli/gone: no Binary on disk; run getRelease cli/gone to install it again" + reset + "\n" +
				red + "🔴 Failed upgrading cli/broken: boom" + reset + "\n" +
				"\n" +
				blue + "🔵 Would upgrade cli/fallback from v1.0.0 to v1.1.0" + reset + "\n" +
				yellow + "⏳ Release v1.2.0 is 2 day(s) old, cooldown is 10 days — falling back to v1.1.0" + reset + "\n" +
				"  Release: v1.1.0\n" +
				"  -> tool_linux_amd64 (2.0 KB, auto-selected, single match)\n" +
				"  Download URL: https://example.invalid/v1.1.0\n" +
				notes + "fallback/releases/tag/v1.1.0" + reset + "\n" +
				"\n" +
				blue + "📊 Summary: 8 checked, 2 would upgrade, 5 unchanged, 1 failed (1 unchanged with no Binary on disk)" + reset + "\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			binDir := setupUpgradeAll(t)
			// One stream for both, as on a terminal.
			var out bytes.Buffer
			useTerminals(t, &out)

			err := runCommandTo(t, &out, &out, true, nil, withFlag(tt.flags, "all", "true"))
			if err == nil || err.Error() != "upgrade --all completed with failures:\ncli/broken: boom" {
				t.Errorf("runUpgrade() error = %v, want the one failure", err)
			}
			if got := strings.ReplaceAll(out.String(), binDir, "{{BIN}}"); got != tt.want {
				t.Errorf("output =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// TestVerboseLeavesJSONAlone checks that -v and -vv add nothing to the JSON on
// stdout.
func TestVerboseLeavesJSONAlone(t *testing.T) {
	setupUpgradeAll(t)
	flags := map[string]string{"all": "true", "dry-run": "true", "format": "json"}

	want, _, err := runCommand(t, true, nil, flags)
	if err == nil || !json.Valid([]byte(want)) {
		t.Fatalf("output = %s (%v), want JSON and the failure in it", want, err)
	}
	for _, verbose := range []string{"1", "2"} {
		if got, _, _ := runCommand(t, true, nil, withFlag(flags, "verbose", verbose)); got != want {
			t.Errorf("output with verbosity %s =\n%s\nwant\n%s", verbose, got, want)
		}
	}
}

// TestFailedInstallSaysWhereTheDownloadIs checks that only a run that failed
// after its download names the directory the download is in: once, on stdout, as
// text or as the JSON's downloadPath, and not in the error.
func TestFailedInstallSaysWhereTheDownloadIs(t *testing.T) {
	tests := []struct {
		name string
		// digest is the Digest GitHub reports for the Asset; empty means none.
		digest string
		// download is what downloading the Asset does.
		download func(t *testing.T, destPath string) (int64, error)
		wantErr  string
		// wantKept is how many download directories the run names.
		wantKept int
	}{
		{
			name: "a download that cannot be installed",
			download: func(_ *testing.T, destPath string) (int64, error) {
				return 4, os.WriteFile(destPath, []byte("text"), 0o644)
			},
			wantErr:  "does not look like an executable",
			wantKept: 1,
		},
		{
			name:   "a download that does not match its Digest",
			digest: "sha256:" + strings.Repeat("0", 64),
			download: func(t *testing.T, destPath string) (int64, error) {
				return writeDownloadedBinary(t, destPath), nil
			},
			wantErr:  "does not match its Digest",
			wantKept: 1,
		},
		{
			name: "an Install that History cannot record",
			download: func(t *testing.T, destPath string) (int64, error) {
				writeUnreadableHistory(t)
				return writeDownloadedBinary(t, destPath), nil
			},
			wantErr:  "recording the install: ",
			wantKept: 1,
		},
		{
			name:     "a download that failed",
			download: func(*testing.T, string) (int64, error) { return 0, errors.New("connection reset") },
			wantErr:  "connection reset",
		},
	}
	for _, tt := range tests {
		// run fails to install cli/tool, and returns what it wrote to stdout.
		run := func(t *testing.T, flags map[string]string) (out, downloadDir string) {
			t.Helper()
			client := latestV2Client(t)
			latest := client.getLatestRelease
			client.getLatestRelease = func(owner, repo string) (*github.Release, error) {
				rel, err := latest(owner, repo)
				if err == nil {
					rel.Assets[0].Digest = tt.digest
				}
				return rel, err
			}
			client.downloadAsset = func(_ github.Asset, destPath string) (int64, error) { return tt.download(t, destPath) }
			useTestCommandDeps(t, client)
			downloadDir = t.TempDir()
			setTestConfig(t, downloadDir, t.TempDir())

			out, _, err := runCommand(t, false, []string{"cli/tool"}, flags)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("runRoot() error = %v, want %q", err, tt.wantErr)
			}
			if strings.Contains(err.Error(), downloadDir) {
				t.Errorf("runRoot() error = %v, want only stdout to say where the download is", err)
			}
			return out, downloadDir
		}

		t.Run(tt.name, func(t *testing.T) {
			out, downloadDir := run(t, nil)
			if got := strings.Count(out, "The download was kept in "); got != tt.wantKept {
				t.Fatalf("stdout names %d downloads kept, want %d:\n%s", got, tt.wantKept, out)
			}
			if tt.wantKept == 0 {
				return
			}
			_, kept, _ := strings.Cut(out, "\n  The download was kept in ")
			kept = strings.TrimSpace(kept)
			if _, err := os.Stat(filepath.Join(kept, "tool_linux_amd64")); err != nil || filepath.Dir(kept) != downloadDir {
				t.Errorf("stdout says the download was kept in %q (%v), want its directory under %s", kept, err, downloadDir)
			}
		})

		t.Run(tt.name+" as JSON", func(t *testing.T) {
			out, downloadDir := run(t, map[string]string{"format": "json"})
			var got []struct{ Outcome, DownloadPath string }
			if err := json.Unmarshal([]byte(out), &got); err != nil || len(got) != 1 || got[0].Outcome != "failed" {
				t.Fatalf("output = %s (%v), want the failed Outcome", out, err)
			}
			path := got[0].DownloadPath
			if tt.wantKept == 0 {
				if path != "" {
					t.Errorf("downloadPath = %q, want none", path)
				}
				return
			}
			if _, err := os.Stat(path); err != nil || filepath.Dir(filepath.Dir(path)) != downloadDir {
				t.Errorf("downloadPath = %q (%v), want the download in a directory under %s", path, err, downloadDir)
			}
		})
	}
}

// TestInstallSaysWhatItInstallsBeforeItAsksForAPassword checks that the line
// naming the Binary is written when sudo starts, not when it is done.
func TestInstallSaysWhatItInstallsBeforeItAsksForAPassword(t *testing.T) {
	useTestCommandDeps(t, latestV2Client(t))
	binDir := t.TempDir()
	setTestConfig(t, t.TempDir(), binDir)
	setConfig(t, "installCommand", "auto")
	makeReadOnly(t, binDir)
	useTestSudo(t)
	var out bytes.Buffer
	sudo := systemSudo()
	run := sudo.Exec
	sudo.Exec = func(argv ...string) error {
		if want := "  Installing tool_linux_amd64 -> " + filepath.Join(binDir, "tool") + "\n"; !strings.HasSuffix(out.String(), want) {
			t.Errorf("stdout when sudo runs = %q, want it to end with %q", out.String(), want)
		}
		return run(argv...)
	}
	useSudo(sudo)

	if err := runCommandTo(t, &out, &out, false, []string{"cli/tool"}, nil); err != nil {
		t.Fatalf("runRoot() error: %v", err)
	}
	if !strings.Contains(out.String(), "📦 Installed cli/tool v2.0.0") {
		t.Errorf("stdout = %q, want the Binary installed", out.String())
	}
}

// TestInstallChoosesBinariesWithoutAPrompt checks that --binary, given once or
// more, chooses which Binaries of an archive an install puts on disk without
// asking, and that the install fails, naming the Binaries found, when a glob
// matches none of them. The archive holds tool-v2/tool and tool-v2/toolctl.
func TestInstallChoosesBinariesWithoutAPrompt(t *testing.T) {
	tests := []struct {
		name string
		// globs are the --binary values, in order.
		globs []string
		// want are the Install-as names of the Binaries installed.
		want    []string
		wantErr string
	}{
		{name: "one glob", globs: []string{"toolctl"}, want: []string{"toolctl"}},
		{name: "repeated", globs: []string{"tool", "toolctl"}, want: []string{"tool", "toolctl"}},
		{name: "every Binary", globs: []string{"*"}, want: []string{"tool", "toolctl"}},
		{
			name: "glob that matches no Binary", globs: []string{"tool", "toolx"},
			wantErr: `no matching binaries for --binary "toolx" in tool_linux_amd64.tar.gz; found: tool, toolctl`,
		},
		{name: "comma inside a glob", globs: []string{"tool,toolctl"}, wantErr: `for --binary "tool,toolctl" in`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTestCommandDeps(t, &fakeReleaseClient{
				getLatestRelease: func(_, _ string) (*github.Release, error) {
					return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{{Name: "tool_linux_amd64.tar.gz"}}}, nil
				},
				downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
					return writeDownloadedArchive(t, destPath, "tool-v2/tool", "tool-v2/toolctl"), nil
				},
			})
			confirmAction = func(prompt string, _ bool) (bool, error) {
				t.Errorf("asked %q, want no prompt", prompt)
				return true, nil
			}
			selectItems = func(_ []string, prompt string) (int, error) {
				t.Errorf("asked %q, want no prompt", prompt)
				return 0, nil
			}
			binDir := filepath.Join(t.TempDir(), "bin")
			setTestConfig(t, t.TempDir(), binDir)

			args := []string{"cli/tool"}
			for _, glob := range tt.globs {
				args = append(args, "--binary", glob)
			}
			_, err := executeRoot(t, args...)
			if (err != nil) != (tt.wantErr != "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("getRelease %q error = %v, want %q", args, err, tt.wantErr)
			}
			var installed []string
			entries, _ := os.ReadDir(binDir)
			for _, entry := range entries {
				installed = append(installed, entry.Name())
			}
			if !slices.Equal(installed, tt.want) {
				t.Errorf("installed %v, want %v", installed, tt.want)
			}
		})
	}
}

// TestAssetPatternGivenWithAssetIsKeptForUpgrades checks that --asset picks the
// Asset of an install without a prompt, even one that names no platform, and
// that the Package's upgrades keep to it: one fails, changing nothing, rather
// than take another kind of Asset from a Release with none it matches.
func TestAssetPatternGivenWithAssetIsKeptForUpgrades(t *testing.T) {
	var latest github.Release
	var downloaded []string
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(_, _ string) (*github.Release, error) {
			rel := latest
			return &rel, nil
		},
		downloadAsset: func(asset github.Asset, destPath string) (int64, error) {
			downloaded = append(downloaded, asset.Name)
			return writeDownloadedBinary(t, destPath), nil
		},
	})
	selectItems = func(_ []string, prompt string) (int, error) {
		t.Errorf("asked %q, want no prompt", prompt)
		return 0, nil
	}
	setTestConfig(t, t.TempDir(), filepath.Join(t.TempDir(), "bin"))
	release := func(tag string, names ...string) github.Release {
		rel := github.Release{TagName: tag}
		for _, name := range names {
			rel.Assets = append(rel.Assets, github.Asset{Name: name})
		}
		return rel
	}
	given := platform.AssetPattern{Glob: "tool-*-static", Given: true}

	latest = release("v1.0.0", "tool_linux_amd64", "tool-v1.0.0-static")
	if _, err := executeRoot(t, "cli/tool", "--asset", "tool-*-static"); err != nil {
		t.Fatalf("install error: %v", err)
	}
	if pkgs := loadHistoryRecords(t); len(pkgs) != 1 || pkgs[0].Asset.Name != "tool-v1.0.0-static" || pkgs[0].AssetPattern != given {
		t.Fatalf("History after the install = %+v, want tool-v1.0.0-static recorded with the Asset pattern %+v", pkgs, given)
	}

	latest = release("v2.0.0", "tool_linux_amd64", "tool-v2.0.0-static")
	if _, _, err := runCommand(t, true, []string{"tool"}, nil); err != nil {
		t.Fatalf("first upgrade error: %v", err)
	}
	if pkgs := loadHistoryRecords(t); len(pkgs) != 1 || pkgs[0].Asset.Name != "tool-v2.0.0-static" || pkgs[0].AssetPattern != given {
		t.Fatalf("History after the first upgrade = %+v, want tool-v2.0.0-static recorded with the Asset pattern %+v", pkgs, given)
	}

	latest = release("v3.0.0", "tool_linux_amd64")
	_, _, err := runCommand(t, true, []string{"tool"}, nil)
	if want := `no matching assets for --asset "tool-*-static" in release v3.0.0; available: tool_linux_amd64`; err == nil || err.Error() != want {
		t.Fatalf("second upgrade error = %v, want %q", err, want)
	}
	if pkgs := loadHistoryRecords(t); len(pkgs) != 1 || pkgs[0].Tag != "v2.0.0" {
		t.Errorf("History after the failed upgrade = %+v, want the Package left at v2.0.0", pkgs)
	}
	if want := []string{"tool-v1.0.0-static", "tool-v2.0.0-static"}; !slices.Equal(downloaded, want) {
		t.Errorf("downloaded %v, want %v", downloaded, want)
	}
}

// TestUpgradeEndToEnd is the smoke test of upgrade: the Target flags choose
// the Package, --cooldown reaches the Cooldown, the configured token reaches
// the GitHub client, and the Outcome is printed as JSON.
func TestUpgradeEndToEnd(t *testing.T) {
	baseDir := t.TempDir()

	client := latestV2Client(t)
	useTestCommandDeps(t, client)
	var hosts, tokens []string
	newGitHubClient = func(host, configToken string, _ func(github.Wait)) (releaseClient, error) {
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
	tests := []struct {
		name    string
		upgrade bool
		args    []string
		flags   map[string]string
		// path holds the directories on PATH, as lookupDirs names them.
		path       []string
		wantStderr string
		// wantJSON is what each Outcome found, with --format json.
		wantJSON any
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
			wantJSON: []foundJSON{{Shadowed: []map[string]string{{"installPath": "{{BIN}}/tool", "by": "{{OTHER}}/tool"}}}},
		},
		{
			name: "upgrade --all as JSON", upgrade: true, flags: map[string]string{"all": "true", "format": "json"},
			wantJSON: []foundJSON{{NotOnPath: []string{"{{BIN}}/tool"}}, {NotOnPath: []string{"{{BIN}}/other"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseDir := t.TempDir()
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
			dirs := lookupDirs{"{{BIN}}": binDir, "{{OTHER}}": otherDir}
			dirs.usePath(tt.path...)

			out, errOut, err := runCommand(t, tt.upgrade, tt.args, tt.flags)
			if err != nil {
				t.Fatalf("error = %v, want the command to succeed", err)
			}
			dirs.assertReport(t, out, errOut, tt.wantStderr, tt.wantJSON)
		})
	}
}

// TestAssetPromptNamesItsPackage checks that the question which Asset to
// download says what for, under the name the Outcome has: a dry run has written
// nothing about the Package by then.
func TestAssetPromptNamesItsPackage(t *testing.T) {
	tests := []struct {
		name    string
		upgrade bool
		args    []string
		flags   map[string]string
		want    []string
	}{
		{name: "install", args: []string{"github.com/CLI/Tool"}, want: []string{"Select an asset to download for cli/tool"}},
		{
			name: "install of several", args: []string{"github.com/CLI/Tool", "acme.ghe.com/cli/tool"},
			want: []string{"Select an asset to download for cli/tool", "Select an asset to download for acme.ghe.com/cli/tool"},
		},
		{
			name: "upgrade --all --dry-run", upgrade: true, flags: map[string]string{"all": "true", "dry-run": "true"},
			want: []string{"Select an asset to download for cli/tool", "Select an asset to download for acme.ghe.com/cli/tool"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := latestV2Client(t)
			client.getLatestRelease = func(_, _ string) (*github.Release, error) {
				// Two equally good Assets force a prompt.
				return &github.Release{TagName: "v2.0.0", HTMLURL: "https://github.com/cli/tool/releases/tag/v2.0.0", Assets: []github.Asset{
					{Name: "tool_linux_amd64"},
					{Name: "tool-extended_linux_amd64"},
				}}, nil
			}
			useTestCommandDeps(t, client)
			binDir := filepath.Join(t.TempDir(), "bin")
			setTestConfig(t, t.TempDir(), binDir)
			path := filepath.Join(binDir, "tool")
			writeExecutableFile(t, path)
			public := newHistoryRecord("pub", "cli", "tool", "v1.0.0", "legacy-name", "tool", path)
			ghe := public
			ghe.ID, ghe.Host = "ghe", "acme.ghe.com"
			writeHistoryRecords(t, []history.Package{public, ghe})
			var prompts []string
			selectItems = func(_ []string, prompt string) (int, error) {
				prompts = append(prompts, prompt)
				return 0, nil
			}

			if _, _, err := runCommand(t, tt.upgrade, tt.args, tt.flags); err != nil {
				t.Fatalf("error = %v, want the command to succeed", err)
			}
			if !slices.Equal(prompts, tt.want) {
				t.Errorf("prompts = %q, want %q", prompts, tt.want)
			}
		})
	}
}

// TestInstallAndUpgradeExitStatus checks how install, an install of several
// repositories, upgrade and upgrade --all end: with status 2 and nothing more
// reported when a prompt is cancelled, and with status 1, after reporting the
// Outcomes, when one failed.
func TestInstallAndUpgradeExitStatus(t *testing.T) {
	tests := []struct {
		name    string
		upgrade bool
		args    []string
		flags   map[string]string
		// labels names the Package of each Outcome, in order.
		labels []string
	}{
		{name: "install", args: []string{"cli/tool"}, flags: map[string]string{}, labels: []string{"cli/tool"}},
		{name: "install of several", args: []string{"cli/tool", "cli/other"}, flags: map[string]string{}, labels: []string{"cli/tool", "cli/other"}},
		{name: "upgrade", upgrade: true, args: []string{"tool"}, flags: map[string]string{}, labels: []string{"cli/tool"}},
		{name: "upgrade --all", upgrade: true, flags: map[string]string{"all": "true"}, labels: []string{"cli/tool"}},
	}
	for _, tt := range tests {
		setup := func(t *testing.T, client *fakeReleaseClient) {
			t.Helper()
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
			if err := json.Unmarshal([]byte(out), &got); err != nil || len(got) != len(tt.labels) {
				t.Fatalf("output = %s (%v), want an Outcome for each of %v", out, err, tt.labels)
			}
			for i, o := range got {
				if o["label"] != tt.labels[i] || o["outcome"] != "failed" || o["error"] != "boom" {
					t.Errorf("Outcome %d = %v, want %s failed with boom", i, o, tt.labels[i])
				}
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
			useTestCommandDeps(t, nil)
			newGitHubClient = func(string, string, func(github.Wait)) (releaseClient, error) {
				t.Fatal("newGitHubClient() called, want the run stopped before reaching GitHub")
				return nil, nil
			}
			setTestConfig(t, filepath.Join(baseDir, "downloads"), filepath.Join(baseDir, "bin"))
			corrupt := writeUnreadableHistory(t)

			_, _, err := runCommand(t, tt.upgrade, tt.args, tt.flags)
			if _, ok := errors.AsType[*json.SyntaxError](err); !ok {
				t.Fatalf("error = %v, want the History parse failure", err)
			}
			for _, dir := range []string{"downloads", "bin"} {
				if _, err := os.Stat(filepath.Join(baseDir, dir)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("%s exists (stat err: %v), want nothing written", dir, err)
				}
			}
			if data, err := os.ReadFile(historyPathForTest(t)); err != nil || !bytes.Equal(data, corrupt) {
				t.Errorf("History file = %q (%v), want it unchanged", data, err)
			}
		})
	}
}
