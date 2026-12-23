package packages

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/github/githubtest"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/pipeline"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
	"github.com/JakeTRogers/getRelease/v2/internal/resolve"
	"github.com/JakeTRogers/getRelease/v2/internal/selector"
)

// toolRef names cli/tool on github.com.
var toolRef = github.RepoRef{Host: "github.com", Owner: "cli", Repo: "tool"}

func TestInstall(t *testing.T) {
	t.Parallel()

	archive := github.Asset{Name: "tool_linux_amd64.tar.gz", DownloadURL: "https://example.invalid/tool.tar.gz"}
	tests := []struct {
		name string
		// setup prepares the fixture beyond cli/tool's Releases v2.0.0 (30
		// days old) and v1.0.0 (90 days old).
		setup func(f *fixture)
		ref   github.RepoRef
		opts  InstallOptions
		want  Kind
		// wantTag is the tag of the Outcome's Release.
		wantTag string
		// wantRecorded is the tag each Package in History is at afterwards.
		wantRecorded []string
		check        func(t *testing.T, f *fixture, got Outcome)
	}{
		{
			name:         "requested tag",
			ref:          github.RepoRef{Host: "github.com", Owner: "cli", Repo: "tool", Tag: "v1.0.0"},
			want:         Installed,
			wantTag:      "v1.0.0",
			wantRecorded: []string{"v1.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				if got.RequestedTag != "v1.0.0" || !slices.Contains(f.github.Requests, "tag v1.0.0 cli/tool") {
					t.Errorf("Outcome RequestedTag = %q after %v, want v1.0.0 asked of GitHub by tag", got.RequestedTag, f.github.Requests)
				}
			},
		},
		{
			name:         "requested tag found under another spelling",
			ref:          github.RepoRef{Host: "github.com", Owner: "cli", Repo: "tool", Tag: "1.0.0"},
			want:         Installed,
			wantTag:      "v1.0.0",
			wantRecorded: []string{"v1.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				e, _ := f.event(EventRelease)
				if got.RequestedTag != "1.0.0" || e.RequestedTag != "1.0.0" || tagOf(e.Release) != "v1.0.0" {
					t.Errorf("requested %q, Release event %q for %q; want 1.0.0 resolved to v1.0.0 in both", got.RequestedTag, tagOf(e.Release), e.RequestedTag)
				}
			},
		},
		{
			name: "download only keeps the download and records nothing",
			setup: func(f *fixture) {
				f.cfg.AutoExtract = true
				f.github.Content[archive.Name] = githubtest.TarGz("tool")
				f.serve("cli/tool", github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{archive}})
			},
			ref:     toolRef,
			opts:    InstallOptions{DownloadOnly: true, InstallAs: "ignored when nothing is installed/", BinaryGlobs: []string{"ignored when nothing is installed["}},
			want:    Downloaded,
			wantTag: "v2.0.0",
			check: func(t *testing.T, f *fixture, got Outcome) {
				if !exists(got.DownloadPath) || got.DownloadRemoved || got.ExtractDir != filepath.Join(filepath.Dir(got.DownloadPath), "extracted") || !exists(filepath.Join(got.ExtractDir, "tool")) {
					t.Errorf("Outcome download = %q (removed %v) extracted to %q, want it kept and extracted beside it", got.DownloadPath, got.DownloadRemoved, got.ExtractDir)
				}
				if len(got.Binaries) != 0 || exists(f.binDir) {
					t.Errorf("Outcome Binaries = %+v, Install directory exists %v; want nothing installed", got.Binaries, exists(f.binDir))
				}
			},
		},
		{
			name: "download only leaves an archive alone without autoExtract",
			setup: func(f *fixture) {
				f.github.Content[archive.Name] = githubtest.TarGz("tool")
				f.serve("cli/tool", github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{archive}})
			},
			ref:     toolRef,
			opts:    InstallOptions{DownloadOnly: true},
			want:    Downloaded,
			wantTag: "v2.0.0",
			check: func(t *testing.T, _ *fixture, got Outcome) {
				if !exists(got.DownloadPath) || got.ExtractDir != "" {
					t.Errorf("Outcome download = %q extracted to %q, want the archive kept as it is", got.DownloadPath, got.ExtractDir)
				}
			},
		},
		{
			name: "archive installed with downloads kept",
			setup: func(f *fixture) {
				f.cfg.KeepDownloads = true
				f.github.Content[archive.Name] = githubtest.TarGz("tool-v2/tool", "tool-v2/toolctl")
				f.serve("cli/tool", github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{archive}})
			},
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v2.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				want := []history.Binary{
					{Name: "tool-v2/tool", InstalledAs: "tool", InstallPath: filepath.Join(f.binDir, "tool")},
					{Name: "tool-v2/toolctl", InstalledAs: "toolctl", InstallPath: filepath.Join(f.binDir, "toolctl")},
				}
				if !slices.Equal(got.Binaries, want) || !slices.Equal(f.prompts.asked, []string{"binaries"}) {
					t.Errorf("Outcome Binaries = %+v after prompts %v, want %+v after asking which Binaries", got.Binaries, f.prompts.asked, want)
				}
				if got.DownloadRemoved || !exists(got.DownloadPath) || !exists(got.ExtractDir) {
					t.Errorf("Outcome download removed %v, want %q and %q kept", got.DownloadRemoved, got.DownloadPath, got.ExtractDir)
				}
			},
		},
		{
			name: "Binaries a glob names installed without asking",
			setup: func(f *fixture) {
				f.github.Content[archive.Name] = githubtest.TarGz("tool-v2/tool", "tool-v2/toolctl")
				f.serve("cli/tool", github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{archive}})
			},
			ref:          toolRef,
			opts:         InstallOptions{BinaryGlobs: []string{"*ctl"}},
			want:         Installed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v2.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				want := []history.Binary{{Name: "tool-v2/toolctl", InstalledAs: "toolctl", InstallPath: filepath.Join(f.binDir, "toolctl")}}
				if !slices.Equal(got.Binaries, want) || len(f.prompts.asked) != 0 {
					t.Errorf("Outcome Binaries = %+v after prompts %v, want %+v without asking", got.Binaries, f.prompts.asked, want)
				}
			},
		},
		{
			name: "Mac with Apple silicon takes an Asset built for amd64 under Rosetta 2",
			setup: func(f *fixture) {
				f.prefs.OS, f.prefs.Arch, f.prefs.Rosetta = "darwin", "arm64", true
				f.serve("cli/tool", github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{{Name: "tool_darwin_amd64"}}})
			},
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v2.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				f.assertChoice(got, platform.Choice{Asset: github.Asset{Name: "tool_darwin_amd64"}, How: platform.OnlyMatch, Rosetta: true})
				want := []history.Binary{{Name: "tool_darwin_amd64", InstalledAs: "tool", InstallPath: filepath.Join(f.binDir, "tool")}}
				if !slices.Equal(got.Binaries, want) {
					t.Errorf("Outcome Binaries = %+v, want %+v", got.Binaries, want)
				}
				if pkg := f.recorded()[0]; pkg.OS != "darwin" || pkg.Arch != "arm64" {
					t.Errorf("recorded platform %s/%s, want the Mac's own, darwin/arm64", pkg.OS, pkg.Arch)
				}
			},
		},
		{
			name: "repository on a GitHub Enterprise Host",
			setup: func(f *fixture) {
				f.serve("acme.ghe.com/cli/tool", release("tool", "v2.0.0", 30))
			},
			ref:          github.RepoRef{Host: "acme.ghe.com", Owner: "cli", Repo: "tool"},
			want:         Installed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v2.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				if !slices.Equal(f.hosts, []string{"acme.ghe.com"}) {
					t.Errorf("clients asked for Hosts %v, want acme.ghe.com once", f.hosts)
				}
				if got.Host != "acme.ghe.com" || got.Label() != "acme.ghe.com/cli/tool" || f.recorded()[0].Host != "acme.ghe.com" {
					t.Errorf("Outcome Host = %q (%s), recorded Host %q; want acme.ghe.com", got.Host, got.Label(), f.recorded()[0].Host)
				}
			},
		},
		{
			name: "same repository on another Host keeps its own Package",
			setup: func(f *fixture) {
				f.installed(seed{host: "acme.ghe.com", owner: "cli", repo: "tool", tag: "v1.0.0", pin: history.PinMinor})
			},
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v1.0.0", "v2.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				pkgs := f.recorded()
				if pkgs[0].Host != "acme.ghe.com" || pkgs[0].PinLevel != history.PinMinor || pkgs[1].Host != "" || pkgs[1].PinLevel != history.PinNone {
					t.Errorf("History = %+v, want the acme.ghe.com Package untouched and a new unpinned one on github.com", pkgs)
				}
				if got.From != "" {
					t.Errorf("Outcome From = %q, want none: github.com had no Package", got.From)
				}
			},
		},
		{
			name: "reinstall in another capitalization updates the Package",
			setup: func(f *fixture) {
				f.installed(seed{owner: "cli", repo: "tool", tag: "v1.0.0"})
			},
			ref:          github.RepoRef{Host: "github.com", Owner: "CLI", Repo: "Tool"},
			want:         Installed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v2.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				pkg := f.recorded()[0]
				if got.From != "v1.0.0" || len(got.Untracked) != 0 {
					t.Errorf("Outcome From = %q, Untracked = %v; want from v1.0.0 with its Binary replaced", got.From, got.Untracked)
				}
				if !pkg.InstalledAt.Equal(firstInstall) || !pkg.UpdatedAt.Equal(testNow) {
					t.Errorf("recorded Package installed %v, updated %v; want the first Install kept and the update at the clock's time", pkg.InstalledAt, pkg.UpdatedAt)
				}
			},
		},
		{
			name: "Package another run changed meanwhile is reported as History replaced it",
			setup: func(f *fixture) {
				f.installed(seed{owner: "cli", repo: "tool", tag: "v1.0.0"})
				read := f.history
				// Another run puts v1.1.0 in another directory after this run
				// read History.
				other := filepath.Join(f.binDir, "other", "tool")
				if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
					f.t.Fatal(err)
				}
				if err := os.WriteFile(other, []byte("old v1.1.0"), 0o755); err != nil {
					f.t.Fatal(err)
				}
				f.installed(seed{owner: "cli", repo: "tool", tag: "v1.1.0", installPath: other})
				f.history = read
			},
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v2.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				other := filepath.Join(f.binDir, "other", "tool")
				if got.From != "v1.1.0" || !slices.Equal(got.Untracked, []string{other}) {
					t.Errorf("Outcome From = %q, Untracked = %v; want %s from v1.1.0, the Release History replaced", got.From, got.Untracked, other)
				}
			},
		},
		{
			name: "Package another run removed meanwhile has no previous Release",
			setup: func(f *fixture) {
				pkg := f.installed(seed{owner: "cli", repo: "tool", tag: "v1.0.0"})
				other, err := history.Open(f.historyPath)
				if err != nil {
					f.t.Fatal(err)
				}
				if err := other.Remove(pkg); err != nil {
					f.t.Fatal(err)
				}
			},
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v2.0.0"},
			check: func(t *testing.T, _ *fixture, got Outcome) {
				if got.From != "" || len(got.Untracked) != 0 {
					t.Errorf("Outcome From = %q, Untracked = %v; want no previous Release", got.From, got.Untracked)
				}
			},
		},
		{
			name: "Install-as name over a Package leaves its old Binary untracked",
			setup: func(f *fixture) {
				f.installed(seed{owner: "cli", repo: "tool", tag: "v1.0.0"})
			},
			ref:          toolRef,
			opts:         InstallOptions{InstallAs: "tool2"},
			want:         Installed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v2.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				old, renamed := filepath.Join(f.binDir, "tool"), filepath.Join(f.binDir, "tool2")
				if got.From != "v1.0.0" || !slices.Equal(got.Untracked, []string{old}) || !exists(old) {
					t.Errorf("Outcome From = %q, Untracked = %v; want %s from v1.0.0 left in place and untracked", got.From, got.Untracked, old)
				}
				if bins := f.recorded()[0].Binaries; len(bins) != 1 || bins[0].InstalledAs != "tool2" || bins[0].InstallPath != renamed || !exists(renamed) {
					t.Errorf("recorded Binaries = %+v, want only tool2", bins)
				}
			},
		},
		{
			name: "configured platform",
			setup: func(f *fixture) {
				f.prefs.OS, f.prefs.Arch = "linux", "arm64"
				f.serve("cli/tool", github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{{Name: "tool_linux_amd64"}, {Name: "tool_linux_arm64"}}})
			},
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v2.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				f.assertChoice(got, platform.Choice{Asset: github.Asset{Name: "tool_linux_arm64"}, How: platform.OnlyMatch})
				if pkg := f.recorded()[0]; pkg.OS != "linux" || pkg.Arch != "arm64" {
					t.Errorf("recorded platform %s/%s, want the configured one, linux/arm64", pkg.OS, pkg.Arch)
				}
			},
		},
		{
			name: "running platform when none is configured",
			setup: func(f *fixture) {
				f.prefs.OS, f.prefs.Arch = "", ""
				f.serve("cli/tool", github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{{Name: "tool_plan9_mips"}, {Name: "tool_" + runtime.GOOS + "_" + runtime.GOARCH}}})
			},
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v2.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				f.assertChoice(got, platform.Choice{Asset: github.Asset{Name: "tool_" + runtime.GOOS + "_" + runtime.GOARCH}, How: platform.OnlyMatch})
				if pkg := f.recorded()[0]; pkg.OS != runtime.GOOS || pkg.Arch != runtime.GOARCH {
					t.Errorf("recorded platform %s/%s, want the running one, %s/%s", pkg.OS, pkg.Arch, runtime.GOOS, runtime.GOARCH)
				}
			},
		},
		{
			name: "latest Release inside the Cooldown falls back",
			setup: func(f *fixture) {
				f.cfg.Cooldown = 10
				f.serve("cli/tool", release("tool", "v1.4.0", 2), release("tool", "v1.3.2", 30))
			},
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v1.3.2",
			wantRecorded: []string{"v1.3.2"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				want := Skipped{Tag: "v1.4.0", AgeDays: 2, CooldownDays: 10}
				e, _ := f.event(EventRelease)
				if got.Skipped == nil || *got.Skipped != want || e.Skipped == nil || *e.Skipped != want {
					t.Errorf("Outcome Skipped = %+v, Release event Skipped = %+v; want %+v in both", got.Skipped, e.Skipped, want)
				}
			},
		},
		{
			name: "Trusted owner skips the Cooldown",
			setup: func(f *fixture) {
				f.cfg.Cooldown, f.cfg.TrustedOwners = 10, []resolve.TrustedOwner{{Host: "github.com", Owner: "cli"}}
				f.serve("cli/tool", release("tool", "v1.4.0", 2), release("tool", "v1.3.2", 30))
			},
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v1.4.0",
			wantRecorded: []string{"v1.4.0"},
		},
		{
			name: "requested tag inside the Cooldown fails",
			setup: func(f *fixture) {
				f.cfg.Cooldown = 10
				f.serve("cli/tool", release("tool", "v1.4.0", 2), release("tool", "v1.3.2", 30))
			},
			ref:  github.RepoRef{Host: "github.com", Owner: "cli", Repo: "tool", Tag: "v1.4.0"},
			want: Failed,
			check: func(t *testing.T, f *fixture, got Outcome) {
				if got.Err == nil || !strings.Contains(got.Err.Error(), "release v1.4.0 is 2 day(s) old; cooldown is 10 days") {
					t.Errorf("Outcome Err = %v, want the Cooldown refusing v1.4.0", got.Err)
				}
				if slices.Contains(f.github.Requests, "download tool_linux_amd64") {
					t.Errorf("GitHub calls = %v, want nothing downloaded", f.github.Requests)
				}
			},
		},
		{
			name: "Asset re-uploaded inside the Cooldown fails",
			setup: func(f *fixture) {
				f.cfg.Cooldown = 10
				rel := release("tool", "v2.0.0", 30)
				rel.Assets[0].UpdatedAt = daysAgo(1)
				f.serve("cli/tool", rel)
			},
			ref:     toolRef,
			want:    Failed,
			wantTag: "v2.0.0",
			check: func(t *testing.T, f *fixture, got Outcome) {
				if got.Err == nil || !strings.Contains(got.Err.Error(), "re-uploaded asset") || got.Choice == nil {
					t.Errorf("Outcome Err = %v (Choice %+v), want the chosen Asset refused as re-uploaded", got.Err, got.Choice)
				}
				if slices.Contains(f.github.Requests, "download tool_linux_amd64") {
					t.Errorf("GitHub calls = %v, want nothing downloaded", f.github.Requests)
				}
			},
		},
		{
			name: "reinstall of the Release recorded, whose Asset GitHub now reports another Digest for, fails",
			setup: func(f *fixture) {
				f.installed(seed{owner: "cli", repo: "tool", tag: "v2.0.0", digest: githubtest.OtherDigest})
				rel := release("tool", "v2.0.0", 30)
				rel.Assets[0].Digest = githubtest.ScriptDigest
				f.serve("cli/tool", rel)
			},
			ref:          toolRef,
			want:         Failed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v2.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				if !errors.Is(got.Err, pipeline.ErrAssetReplaced) || got.Choice == nil {
					t.Errorf("Outcome Err = %v (Choice %+v), want the chosen Asset refused as replaced", got.Err, got.Choice)
				}
				if slices.Contains(f.github.Requests, "download tool_linux_amd64") {
					t.Errorf("GitHub calls = %v, want nothing downloaded", f.github.Requests)
				}
				if pkg := f.recorded()[0]; pkg.Asset.Digest != githubtest.OtherDigest || !pkg.UpdatedAt.Equal(firstInstall) {
					t.Errorf("recorded Package = %+v, want it left as the Install recorded it", pkg)
				}
			},
		},
		{
			name: "reinstall of the Release recorded, with the Digest recorded",
			setup: func(f *fixture) {
				f.installed(seed{owner: "cli", repo: "tool", tag: "v2.0.0", digest: githubtest.ScriptDigest})
				rel := release("tool", "v2.0.0", 30)
				rel.Assets[0].Digest = githubtest.ScriptDigest
				f.serve("cli/tool", rel)
			},
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v2.0.0"},
			check: func(t *testing.T, f *fixture, _ Outcome) {
				if pkg := f.recorded()[0]; pkg.Asset.Digest != githubtest.ScriptDigest || !pkg.UpdatedAt.Equal(testNow) {
					t.Errorf("recorded Package = %+v, want it installed again with its Digest", pkg)
				}
			},
		},
		{
			name: "GitHub failure",
			setup: func(f *fixture) {
				f.github.Failing["cli/tool"] = errors.New("boom")
			},
			ref:  toolRef,
			want: Failed,
			check: func(t *testing.T, _ *fixture, got Outcome) {
				if got.Err == nil || got.Err.Error() != "boom" || got.Owner != "cli" || got.Repo != "tool" {
					t.Errorf("Outcome = %s/%s: %v; want cli/tool failed with boom", got.Owner, got.Repo, got.Err)
				}
			},
		},
		{
			name: "unsupported Host",
			ref:  github.RepoRef{Host: "example.com", Owner: "cli", Repo: "tool"},
			want: Failed,
			check: func(t *testing.T, f *fixture, got Outcome) {
				if got.Err == nil || !strings.Contains(got.Err.Error(), "unsupported GitHub host") || len(f.github.Requests) != 0 {
					t.Errorf("Outcome Err = %v after calls %v, want the Host refused before any request", got.Err, f.github.Requests)
				}
			},
		},
		{
			name: "given Asset pattern picks an Asset that names no platform",
			setup: func(f *fixture) {
				f.serve("cli/tool", github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{{Name: "tool_linux_amd64"}, {Name: "tool-static"}}})
			},
			ref:          toolRef,
			opts:         InstallOptions{AssetPattern: "tool-STATIC"},
			want:         Installed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v2.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				f.assertChoice(got, platform.Choice{Asset: github.Asset{Name: "tool-static"}, How: platform.PatternMatch, Pattern: "tool-STATIC"})
				if p, want := f.recorded()[0].AssetPattern, (platform.AssetPattern{Glob: "tool-STATIC", Given: true}); p != want {
					t.Errorf("recorded Asset pattern = %+v, want %+v", p, want)
				}
			},
		},
		{
			name: "reinstall chooses by the Asset pattern given for the Package",
			setup: func(f *fixture) {
				f.installed(seed{owner: "cli", repo: "tool", tag: "v1.0.0", asset: "tool-v1-static", given: "tool-*-static"})
				f.serve("cli/tool", github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{{Name: "tool_linux_amd64"}, {Name: "tool-v2-static"}}})
			},
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v2.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				f.assertChoice(got, platform.Choice{Asset: github.Asset{Name: "tool-v2-static"}, How: platform.PatternMatch, Pattern: "tool-*-static"})
				if p, want := f.recorded()[0].AssetPattern, (platform.AssetPattern{Glob: "tool-*-static", Given: true}); p != want {
					t.Errorf("recorded Asset pattern = %+v, want %+v kept", p, want)
				}
			},
		},
		{
			name: "Asset pattern given for a reinstall replaces the Package's",
			setup: func(f *fixture) {
				f.installed(seed{owner: "cli", repo: "tool", tag: "v1.0.0", asset: "tool-v1-static", given: "tool-*-static"})
				f.serve("cli/tool", github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{{Name: "tool_linux_amd64"}, {Name: "tool-v2-static"}}})
			},
			ref:          toolRef,
			opts:         InstallOptions{AssetPattern: "tool_linux_*"},
			want:         Installed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v2.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				f.assertChoice(got, platform.Choice{Asset: github.Asset{Name: "tool_linux_amd64"}, How: platform.PatternMatch, Pattern: "tool_linux_*"})
				if p, want := f.recorded()[0].AssetPattern, (platform.AssetPattern{Glob: "tool_linux_*", Given: true}); p != want {
					t.Errorf("recorded Asset pattern = %+v, want %+v", p, want)
				}
			},
		},
		{
			name: "reinstall of a Package recorded without an Asset name asks as a new install does",
			setup: func(f *fixture) {
				pkg := f.installed(seed{owner: "cli", repo: "tool", tag: "v1.0.0"})
				pkg.Asset, pkg.AssetPattern = history.AssetInfo{}, platform.AssetPattern{}
				f.write(pkg)
				f.serve("cli/tool", github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{{Name: "tool_linux_amd64"}, {Name: "tool-extended_linux_amd64"}}})
				f.prompts.asset = 1
			},
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v2.0.0",
			wantRecorded: []string{"v2.0.0"},
			check: func(t *testing.T, f *fixture, got Outcome) {
				if !slices.Equal(f.prompts.asked, []string{"asset"}) {
					t.Errorf("asked %v, want one prompt, for the Asset", f.prompts.asked)
				}
				f.assertChoice(got, platform.Choice{Asset: github.Asset{Name: "tool-extended_linux_amd64"}, How: platform.Prompted})
				// The Asset is named now, so there is something to derive from.
				if p := f.recorded()[0].AssetPattern; p != (platform.AssetPattern{Glob: "tool-extended_linux_amd64"}) {
					t.Errorf("recorded Asset pattern = %+v, want the one derived from the Asset picked", p)
				}
			},
		},
		{
			name:    "given Asset pattern that matches nothing fails",
			ref:     toolRef,
			opts:    InstallOptions{AssetPattern: "*-musl"},
			want:    Failed,
			wantTag: "v2.0.0",
			check: func(t *testing.T, f *fixture, got Outcome) {
				want := `no matching assets for --asset "*-musl" in release v2.0.0; available: tool_linux_amd64`
				if got.Err == nil || got.Err.Error() != want || exists(f.cfg.DownloadDir) {
					t.Errorf("Outcome Err = %v, want %q before downloading", got.Err, want)
				}
			},
		},
		{
			name:    "invalid Install-as name",
			ref:     toolRef,
			opts:    InstallOptions{InstallAs: "../tool"},
			want:    Failed,
			wantTag: "v2.0.0",
			check: func(t *testing.T, f *fixture, got Outcome) {
				if got.Err == nil || !strings.Contains(got.Err.Error(), "invalid --install-as value") || exists(f.cfg.DownloadDir) {
					t.Errorf("Outcome Err = %v, want the Install-as name refused before downloading", got.Err)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.serve("cli/tool", release("tool", "v2.0.0", 30), release("tool", "v1.0.0", 90))
			if tt.setup != nil {
				tt.setup(f)
			}

			got, err := f.manager().Install(tt.ref, tt.opts)
			if err != nil {
				t.Fatalf("Install() error: %v", err)
			}
			if got.Kind != tt.want || (got.Err != nil) != (tt.want == Failed) {
				t.Fatalf("Install() Outcome = %s (%v), want %s", got.Kind, got.Err, tt.want)
			}
			if tagOf(got.Release) != tt.wantTag {
				t.Errorf("Outcome Release = %q, want %q", tagOf(got.Release), tt.wantTag)
			}
			var recorded []string
			for _, pkg := range f.recorded() {
				recorded = append(recorded, pkg.Tag)
			}
			if !slices.Equal(recorded, tt.wantRecorded) {
				t.Fatalf("History holds Packages at %v, want %v", recorded, tt.wantRecorded)
			}
			if last := f.events[len(f.events)-1]; last.Kind != EventFinished || last.Outcome.Kind != got.Kind || tagOf(last.Outcome.Release) != tagOf(got.Release) {
				t.Errorf("last event = %+v, want the Outcome reported as finished", last)
			}
			if tt.check != nil {
				tt.check(t, f, got)
			}
		})
	}
}

func TestInstallHonoursThePinLevel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// seed is the cli/tool Package in History beforehand; a zero seed
		// leaves History empty.
		seed seed
		// releases are cli/tool's Releases, most recent first.
		releases []github.Release
		cooldown int
		ref      github.RepoRef
		want     Kind
		wantTag  string
		// wantPinRange is the range of the Pin level event; empty means no
		// such event.
		wantPinRange string
		// wantPin is the Package's Pin level afterwards.
		wantPin history.PinLevel
		wantErr string
	}{
		{
			name:         "minor pin takes the newest patch Release",
			seed:         seed{owner: "cli", repo: "tool", tag: "v1.2.0", pin: history.PinMinor},
			releases:     []github.Release{release("tool", "v2.0.0", 20), release("tool", "v1.3.0", 30), release("tool", "v1.2.4", 40), release("tool", "v1.2.0", 90)},
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v1.2.4",
			wantPinRange: "within v1.2.x",
			wantPin:      history.PinMinor,
		},
		{
			name:         "patch pin reinstalls the installed Release",
			seed:         seed{owner: "cli", repo: "tool", tag: "v1.2.0", pin: history.PinPatch},
			releases:     []github.Release{release("tool", "v1.2.4", 40), release("tool", "v1.2.0", 90)},
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v1.2.0",
			wantPinRange: "locked to v1.2.0",
			wantPin:      history.PinPatch,
		},
		{
			name:         "major pin takes the newest minor Release",
			seed:         seed{owner: "cli", repo: "tool", tag: "v1.2.0", pin: history.PinMajor},
			releases:     []github.Release{release("tool", "v2.0.0", 20), release("tool", "v1.3.0", 30), release("tool", "v1.2.4", 40), release("tool", "v1.2.0", 90)},
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v1.3.0",
			wantPinRange: "within v1.x",
			wantPin:      history.PinMajor,
		},
		{
			name:         "minor pin with nothing newer in range reinstalls the installed Release",
			seed:         seed{owner: "cli", repo: "tool", tag: "v1.2.4", pin: history.PinMinor},
			releases:     []github.Release{release("tool", "v2.0.0", 20), release("tool", "v1.3.0", 30), release("tool", "v1.2.4", 40)},
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v1.2.4",
			wantPinRange: "within v1.2.x",
			wantPin:      history.PinMinor,
		},
		{
			name:         "minor pin passes over a patch Release inside the Cooldown",
			seed:         seed{owner: "cli", repo: "tool", tag: "v1.2.0", pin: history.PinMinor},
			releases:     []github.Release{release("tool", "v1.2.5", 2), release("tool", "v1.2.4", 40), release("tool", "v1.2.0", 90)},
			cooldown:     10,
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v1.2.4",
			wantPinRange: "within v1.2.x",
			wantPin:      history.PinMinor,
		},
		{
			name:         "minor pin whose only newer Release is inside the Cooldown reinstalls",
			seed:         seed{owner: "cli", repo: "tool", tag: "v1.2.4", pin: history.PinMinor},
			releases:     []github.Release{release("tool", "v1.2.5", 2), release("tool", "v1.2.4", 40)},
			cooldown:     10,
			ref:          toolRef,
			want:         Installed,
			wantTag:      "v1.2.4",
			wantPinRange: "within v1.2.x",
			wantPin:      history.PinMinor,
		},
		{
			name:         "patch pin on a Release inside the Cooldown fails",
			seed:         seed{owner: "cli", repo: "tool", tag: "v1.2.0", pin: history.PinPatch},
			releases:     []github.Release{release("tool", "v1.2.0", 2)},
			cooldown:     10,
			ref:          toolRef,
			want:         Failed,
			wantPinRange: "locked to v1.2.0",
			wantPin:      history.PinPatch,
			wantErr:      "release v1.2.0 is 2 day(s) old; cooldown is 10 days",
		},
		{
			name:     "requested tag is not limited by the Pin level, which the Package keeps",
			seed:     seed{owner: "cli", repo: "tool", tag: "v1.2.0", pin: history.PinMinor},
			releases: []github.Release{release("tool", "v2.0.0", 20), release("tool", "v1.2.4", 40), release("tool", "v1.2.0", 90)},
			ref:      github.RepoRef{Host: "github.com", Owner: "cli", Repo: "tool", Tag: "v2.0.0"},
			want:     Installed,
			wantTag:  "v2.0.0",
			wantPin:  history.PinMinor,
		},
		{
			name:     "requested tag older than a patch pin's Release",
			seed:     seed{owner: "cli", repo: "tool", tag: "v1.2.4", pin: history.PinPatch},
			releases: []github.Release{release("tool", "v1.2.4", 40), release("tool", "v1.2.0", 90)},
			ref:      github.RepoRef{Host: "github.com", Owner: "cli", Repo: "tool", Tag: "v1.2.0"},
			want:     Installed,
			wantTag:  "v1.2.0",
			wantPin:  history.PinPatch,
		},
		{
			name:     "repository with no Package installs the latest Release",
			releases: []github.Release{release("tool", "v2.0.0", 20), release("tool", "v1.2.4", 40)},
			ref:      toolRef,
			want:     Installed,
			wantTag:  "v2.0.0",
		},
		{
			name:     "Package with no Pin level installs the latest Release",
			seed:     seed{owner: "cli", repo: "tool", tag: "v1.2.0"},
			releases: []github.Release{release("tool", "v2.0.0", 20), release("tool", "v1.2.4", 40), release("tool", "v1.2.0", 90)},
			ref:      toolRef,
			want:     Installed,
			wantTag:  "v2.0.0",
		},
		{
			name:         "pinned Package found under another capitalization",
			seed:         seed{owner: "cli", repo: "tool", tag: "v1.2.0", pin: history.PinMinor},
			releases:     []github.Release{release("tool", "v2.0.0", 20), release("tool", "v1.2.4", 40), release("tool", "v1.2.0", 90)},
			ref:          github.RepoRef{Owner: "CLI", Repo: "Tool"},
			want:         Installed,
			wantTag:      "v1.2.4",
			wantPinRange: "within v1.2.x",
			wantPin:      history.PinMinor,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.cfg.Cooldown = tt.cooldown
			f.serve("cli/tool", tt.releases...)
			if tt.seed.tag != "" {
				f.installed(tt.seed)
			}

			got, err := f.manager().Install(tt.ref, InstallOptions{})
			if err != nil {
				t.Fatalf("Install() error: %v", err)
			}
			if got.Kind != tt.want || tagOf(got.Release) != tt.wantTag {
				t.Fatalf("Install() Outcome = %s of %q (%v), want %s of %q", got.Kind, tagOf(got.Release), got.Err, tt.want, tt.wantTag)
			}
			if tt.wantErr != "" && (got.Err == nil || !strings.Contains(got.Err.Error(), tt.wantErr)) {
				t.Errorf("Outcome Err = %v, want it to contain %q", got.Err, tt.wantErr)
			}
			if got.From != tt.seed.tag {
				t.Errorf("Outcome From = %q, want %q", got.From, tt.seed.tag)
			}
			if e, _ := f.event(EventPinLevel); e.PinRange != tt.wantPinRange || e.PinLevel != tt.seed.pin && tt.wantPinRange != "" {
				t.Errorf("Pin level event = %s %q, want %s %q", e.PinLevel, e.PinRange, tt.seed.pin, tt.wantPinRange)
			}

			pkgs := f.recorded()
			if len(pkgs) != 1 {
				t.Fatalf("History holds %d Packages, want 1", len(pkgs))
			}
			wantRecorded := tt.wantTag
			if tt.want == Failed {
				wantRecorded = tt.seed.tag
			}
			if pkgs[0].Tag != wantRecorded || pkgs[0].PinLevel != tt.wantPin {
				t.Errorf("recorded Package at %q pinned %q, want %q pinned %q", pkgs[0].Tag, pkgs[0].PinLevel, wantRecorded, tt.wantPin)
			}
			// GitHub finds a Release under the other spelling of its tag too.
			for _, request := range f.github.Requests {
				if strings.HasPrefix(request, "tag ") && request != "tag "+wantRecorded+" cli/tool" {
					t.Errorf("GitHub was asked %q, want the tag as it is, %s", request, wantRecorded)
				}
			}
			if tt.want == Installed {
				if data, err := os.ReadFile(filepath.Join(f.binDir, "tool")); err != nil || string(data) != githubtest.Script {
					t.Errorf("installed Binary = %q (%v), want the Release's Asset on disk", data, err)
				}
				if !pkgs[0].UpdatedAt.Equal(testNow) {
					t.Errorf("recorded Package updated %v, want %v: an Install always installs", pkgs[0].UpdatedAt, testNow)
				}
			}
		})
	}
}

func TestInstallFailsWhenThePinLevelHasNoRangeFromTheInstalledRelease(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.serve("cli/tool", release("tool", "v1.2.4", 40), release("tool", "nightly", 50), release("tool", "v1.2.0", 90))
	f.installed(seed{owner: "cli", repo: "tool", tag: "v1.2.0", pin: history.PinMinor})
	m := f.manager()

	// A requested tag moves the Package off semantic versions and keeps its
	// Pin level.
	nightly := github.RepoRef{Host: "github.com", Owner: "cli", Repo: "tool", Tag: "nightly"}
	if got, err := m.Install(nightly, InstallOptions{}); err != nil || got.Kind != Installed {
		t.Fatalf("Install(nightly) = %s (%v), %v; want installed", got.Kind, got.Err, err)
	}

	got, err := m.Install(toolRef, InstallOptions{})
	if err != nil {
		t.Fatalf("Install() error: %v", err)
	}
	if got.Kind != Failed || got.Err == nil || !strings.Contains(got.Err.Error(), `"nightly" is not valid semver and cannot be pinned to minor`) {
		t.Errorf("Install() Outcome = %s (%v), want failed: a minor Pin level has no range from nightly", got.Kind, got.Err)
	}
	if pkg := f.recorded()[0]; pkg.Tag != "nightly" || pkg.PinLevel != history.PinMinor {
		t.Errorf("recorded Package at %q pinned %q, want it left at nightly pinned minor", pkg.Tag, pkg.PinLevel)
	}
}

func TestInstallRecordsGitHubsSpellingOfTheRepository(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                string
		ref                 github.RepoRef
		htmlURL             string
		wantOwner, wantRepo string
	}{
		{
			name:      "adopts GitHub's spelling",
			ref:       github.RepoRef{Host: "github.com", Owner: "JuneGunn", Repo: "FZF"},
			htmlURL:   "https://github.com/junegunn/fzf/releases/tag/v2.0.0",
			wantOwner: "junegunn", wantRepo: "fzf",
		},
		{
			name:      "on a GitHub Enterprise Host",
			ref:       github.RepoRef{Host: "acme.ghe.com", Owner: "JUNEGUNN", Repo: "Fzf"},
			htmlURL:   "https://acme.ghe.com/junegunn/fzf/releases/tag/v2.0.0",
			wantOwner: "junegunn", wantRepo: "fzf",
		},
		{
			name:      "keeps the requested name when the Release belongs to another repository",
			ref:       github.RepoRef{Host: "github.com", Owner: "junegunn", Repo: "fzf"},
			htmlURL:   "https://github.com/new-owner/new-name/releases/tag/v2.0.0",
			wantOwner: "junegunn", wantRepo: "fzf",
		},
		{
			name:      "keeps the requested name without a URL",
			ref:       github.RepoRef{Host: "github.com", Owner: "JuneGunn", Repo: "Fzf"},
			wantOwner: "JuneGunn", wantRepo: "Fzf",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			rel := release("fzf", "v2.0.0", 30)
			rel.HTMLURL = tt.htmlURL
			f.serve(history.PackageLabel(tt.ref.Host, "junegunn", "fzf"), rel)

			got, err := f.manager().Install(tt.ref, InstallOptions{})
			if err != nil || got.Kind != Installed {
				t.Fatalf("Install() = %s (%v), %v; want installed", got.Kind, got.Err, err)
			}
			pkg := f.recorded()[0]
			if got.Owner != tt.wantOwner || got.Repo != tt.wantRepo || pkg.Owner != tt.wantOwner || pkg.Repo != tt.wantRepo {
				t.Errorf("Outcome names %s/%s, History %s/%s; want %s/%s in both", got.Owner, got.Repo, pkg.Owner, pkg.Repo, tt.wantOwner, tt.wantRepo)
			}
			if e, _ := f.event(EventRelease); e.Host != tt.ref.Host || e.Owner != tt.wantOwner || e.Repo != tt.wantRepo {
				t.Errorf("Release event names %s/%s/%s, want %s/%s/%s", e.Host, e.Owner, e.Repo, tt.ref.Host, tt.wantOwner, tt.wantRepo)
			}
		})
	}
}

func TestInstallStopsOnACancelledPrompt(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	// Two equally good Assets force a prompt.
	f.serve("cli/tool", github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{
		{Name: "tool_linux_amd64.tar.gz"},
		{Name: "tool-extended_linux_amd64.tar.gz"},
	}})
	f.prompts.err = fmt.Errorf("asking: %w", selector.ErrCancelled)

	got, err := f.manager().Install(toolRef, InstallOptions{})
	if !errors.Is(err, selector.ErrCancelled) {
		t.Fatalf("Install() error = %v, want selector.ErrCancelled", err)
	}
	if got.Kind != "" {
		t.Errorf("Install() Outcome = %+v, want none: a cancelled prompt is not an Outcome", got)
	}
	if _, finished := f.event(EventFinished); finished || exists(f.cfg.DownloadDir) || len(f.recorded()) != 0 {
		t.Errorf("events = %v, download directory exists %v, History = %+v; want the run stopped with nothing done", f.kinds(), exists(f.cfg.DownloadDir), f.recorded())
	}
}

func TestInstallAll(t *testing.T) {
	t.Parallel()

	// want is one expected Outcome.
	type want struct {
		label string
		kind  Kind
		to    string
		err   string
	}
	f := newFixture(t)
	f.serve("cli/tool", release("tool", "v2.0.0", 30), release("tool", "v1.0.0", 90))
	f.serve("cli/other", release("other", "v3.0.0", 30))
	f.github.Failing["cli/failing"] = errors.New("boom")

	outcomes, err := f.manager().InstallAll([]github.RepoRef{
		{Host: "github.com", Owner: "cli", Repo: "tool", Tag: "v1.0.0"},
		{Host: "github.com", Owner: "cli", Repo: "failing"},
		{Host: "github.com", Owner: "cli", Repo: "other"},
	}, InstallOptions{})
	if err != nil {
		t.Fatalf("InstallAll() error: %v", err)
	}

	var got []want
	for _, o := range outcomes {
		w := want{label: o.Label(), kind: o.Kind, to: tagOf(o.Release)}
		if o.Err != nil {
			w.err = o.Err.Error()
		}
		got = append(got, w)
	}
	wantOutcomes := []want{
		{label: "cli/tool", kind: Installed, to: "v1.0.0"},
		{label: "cli/failing", kind: Failed, err: "boom"},
		{label: "cli/other", kind: Installed, to: "v3.0.0"},
	}
	if !slices.Equal(got, wantOutcomes) {
		t.Fatalf("InstallAll() Outcomes =\n%+v\nwant\n%+v", got, wantOutcomes)
	}
	var recorded []string
	for _, pkg := range f.recorded() {
		recorded = append(recorded, pkg.Label()+"@"+pkg.Tag)
	}
	if want := []string{"cli/tool@v1.0.0", "cli/other@v3.0.0"}; !slices.Equal(recorded, want) {
		t.Errorf("History holds %v, want %v", recorded, want)
	}

	// Each repository is announced and finished before the next starts.
	var reported []string
	for _, e := range f.events {
		switch e.Kind {
		case EventStarted:
			reported = append(reported, "started "+e.Label())
		case EventFinished:
			reported = append(reported, fmt.Sprintf("finished %s %s", e.Outcome.Label(), e.Outcome.Kind))
		}
	}
	wantReported := []string{
		"started cli/tool", "finished cli/tool installed",
		"started cli/failing", "finished cli/failing failed",
		"started cli/other", "finished cli/other installed",
	}
	if !slices.Equal(reported, wantReported) {
		t.Errorf("events =\n%v\nwant\n%v", reported, wantReported)
	}
}

func TestInstallAllStopsOnACancelledPrompt(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.serve("cli/first", release("first", "v2.0.0", 30))
	for _, repo := range []string{"second", "third"} {
		// Two equally good Assets force a prompt.
		f.serve("cli/"+repo, github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{
			{Name: repo + "_linux_amd64.tar.gz"},
			{Name: repo + "-extended_linux_amd64.tar.gz"},
		}})
	}
	f.prompts.err = selector.ErrCancelled

	var refs []github.RepoRef
	for _, repo := range []string{"first", "second", "third"} {
		refs = append(refs, github.RepoRef{Host: "github.com", Owner: "cli", Repo: repo})
	}
	outcomes, err := f.manager().InstallAll(refs, InstallOptions{})
	if !errors.Is(err, selector.ErrCancelled) {
		t.Fatalf("InstallAll() error = %v, want selector.ErrCancelled", err)
	}
	if len(outcomes) != 1 || outcomes[0].Label() != "cli/first" || outcomes[0].Kind != Installed {
		t.Errorf("InstallAll() Outcomes = %+v, want only cli/first, installed before the prompt", outcomes)
	}
	if want := []string{"latest cli/first", "download first_linux_amd64", "latest cli/second"}; !slices.Equal(f.github.Requests, want) {
		t.Errorf("GitHub calls = %v, want %v: nothing after the cancelled prompt", f.github.Requests, want)
	}
	if recorded := f.recorded(); len(recorded) != 1 || recorded[0].Label() != "cli/first" {
		t.Errorf("History = %+v, want only cli/first", recorded)
	}
}

func TestInstallReportsEachStepAsItHappens(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	archive := github.Asset{Name: "tool_linux_amd64.tar.gz", Size: 2048}
	f.github.Content[archive.Name] = githubtest.TarGz("tool")
	f.serve("cli/tool", github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{archive}})

	got, err := f.manager().Install(github.RepoRef{Host: "github.com", Owner: "cli", Repo: "tool", Tag: "v2.0.0"}, InstallOptions{})
	if err != nil || got.Kind != Installed {
		t.Fatalf("Install() = %s (%v), %v; want installed", got.Kind, got.Err, err)
	}

	want := []EventKind{EventStarted, EventRelease, EventAsset, EventDownloading, EventDownloaded, EventExtracted, EventInstalling, EventRemoved, EventFinished}
	if !slices.Equal(f.kinds(), want) {
		t.Fatalf("events = %v, want %v", f.kinds(), want)
	}
	workDir := filepath.Dir(got.DownloadPath)
	checks := []struct {
		kind EventKind
		ok   func(e Event) bool
	}{
		{EventStarted, func(e Event) bool {
			return e.Host == "github.com" && e.Owner == "cli" && e.Repo == "tool" && e.Label() == "cli/tool" && e.RequestedTag == "v2.0.0" && e.From == ""
		}},
		{EventRelease, func(e Event) bool {
			return tagOf(e.Release) == "v2.0.0" && e.RequestedTag == "v2.0.0" && e.Skipped == nil
		}},
		{EventAsset, func(e Event) bool {
			return e.Choice != nil && *e.Choice == platform.Choice{Asset: archive, How: platform.OnlyMatch}
		}},
		{EventDownloading, func(e Event) bool { return e.Asset.Name == archive.Name }},
		{EventDownloaded, func(e Event) bool {
			return e.Asset == archive && e.Path == got.DownloadPath && e.Size == got.DownloadSize && e.Size > 0
		}},
		{EventExtracted, func(e Event) bool { return e.Path == filepath.Join(workDir, "extracted") }},
		{EventInstalling, func(e Event) bool {
			return e.Binary == history.Binary{Name: "tool", InstalledAs: "tool", InstallPath: filepath.Join(f.binDir, "tool")}
		}},
		{EventRemoved, func(e Event) bool { return e.Path == workDir }},
		{EventFinished, func(e Event) bool { return e.Outcome.Kind == Installed && e.Outcome.DownloadRemoved }},
	}
	for _, c := range checks {
		if e, _ := f.event(c.kind); !c.ok(e) {
			t.Errorf("event %v = %+v, want what the step did", c.kind, e)
		}
	}
}

func TestInstallPutsTheLatestReleaseOnDiskAndRecordsThePackage(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	latest := release("tool", "v2.0.0", 30)
	latest.Name = "Tool 2.0.0"
	f.serve("cli/tool", latest, release("tool", "v1.0.0", 90))

	got, err := f.manager().Install(github.RepoRef{Host: "github.com", Owner: "cli", Repo: "tool"}, InstallOptions{})
	if err != nil {
		t.Fatalf("Install() error: %v", err)
	}

	installPath := filepath.Join(f.binDir, "tool")
	if got.Kind != Installed || got.Err != nil {
		t.Fatalf("Install() Outcome = %s (%v), want installed", got.Kind, got.Err)
	}
	if got.Host != "github.com" || got.Owner != "cli" || got.Repo != "tool" || got.Label() != "cli/tool" {
		t.Errorf("Outcome names %s/%s/%s (%s), want github.com/cli/tool", got.Host, got.Owner, got.Repo, got.Label())
	}
	if got.From != "" || tagOf(got.Release) != "v2.0.0" || got.Release.Name != "Tool 2.0.0" || got.RequestedTag != "" || got.Skipped != nil {
		t.Errorf("Outcome from %q to %+v (requested %q, skipped %+v), want a first Install of the latest Release v2.0.0", got.From, got.Release, got.RequestedTag, got.Skipped)
	}
	wantBinaries := []history.Binary{{Name: "tool_linux_amd64", InstalledAs: "tool", InstallPath: installPath}}
	if !slices.Equal(got.Binaries, wantBinaries) {
		t.Errorf("Outcome Binaries = %+v, want %+v", got.Binaries, wantBinaries)
	}
	if got.Choice == nil || got.Choice.Asset != latest.Assets[0] || got.DownloadSize != int64(len(githubtest.Script)) {
		t.Errorf("Outcome Choice = %+v (%d bytes), want tool_linux_amd64 (%d bytes)", got.Choice, got.DownloadSize, len(githubtest.Script))
	}
	if data, err := os.ReadFile(installPath); err != nil || string(data) != githubtest.Script {
		t.Errorf("installed Binary = %q (%v), want the downloaded script", data, err)
	}

	// The one clock names the work directory, which is removed once the
	// Binary is installed.
	workDir := filepath.Dir(got.DownloadPath)
	if filepath.Dir(workDir) != f.cfg.DownloadDir || !strings.HasPrefix(filepath.Base(workDir), "tool-20260701T120000-") {
		t.Errorf("Outcome DownloadPath = %q, want it in a work directory named for the clock under %q", got.DownloadPath, f.cfg.DownloadDir)
	}
	if !got.DownloadRemoved || exists(workDir) {
		t.Errorf("Outcome DownloadRemoved = %v, work directory exists %v; want it removed", got.DownloadRemoved, exists(workDir))
	}

	pkgs := f.recorded()
	if len(pkgs) != 1 {
		t.Fatalf("History = %+v, want one Package", pkgs)
	}
	pkg := pkgs[0]
	if pkg.Host != "" || pkg.Owner != "cli" || pkg.Repo != "tool" || pkg.Tag != "v2.0.0" || pkg.OS != "linux" || pkg.Arch != "amd64" {
		t.Errorf("recorded Package = %+v, want cli/tool v2.0.0 for linux/amd64 on github.com", pkg)
	}
	if !slices.Equal(pkg.Binaries, wantBinaries) || pkg.Asset.Name != "tool_linux_amd64" {
		t.Errorf("recorded Binaries = %+v from Asset %q, want %+v from tool_linux_amd64", pkg.Binaries, pkg.Asset.Name, wantBinaries)
	}
	if !pkg.InstalledAt.Equal(testNow) || !pkg.UpdatedAt.Equal(testNow) {
		t.Errorf("recorded Package installed %v, updated %v; want both at the clock's %v", pkg.InstalledAt, pkg.UpdatedAt, testNow)
	}
}
