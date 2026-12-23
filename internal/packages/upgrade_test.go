package packages

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/github/githubtest"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/history/historytest"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
	"github.com/JakeTRogers/getRelease/v2/internal/selector"
)

func TestUpgrade(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// seed is the Package to upgrade; its owner and repo default to
		// cli/tool.
		seed seed
		// forcePin is a Pin level History would refuse to set on the Package.
		// It is put on the Package handed to Upgrade, as a History file
		// edited by hand would.
		forcePin history.PinLevel
		// releases are cli/tool's Releases, most recent first.
		releases []github.Release
		cooldown int
		opts     UpgradeOptions
		want     Kind
		// wantTag is the tag of the Outcome's Release.
		wantTag    string
		wantReason Reason
		// wantRecorded is the tag the Package is at in History afterwards.
		wantRecorded string
		// wantPinRange is the range the Pin level event reports; empty means
		// no such event.
		wantPinRange string
		check        func(t *testing.T, f *fixture, got Outcome)
	}{
		{
			name:         "newer latest Release",
			seed:         seed{tag: "v1.0.0"},
			releases:     []github.Release{release("tool", "v2.0.0", 30), release("tool", "v1.0.0", 90)},
			want:         Upgraded,
			wantTag:      "v2.0.0",
			wantRecorded: "v2.0.0",
			check: func(t *testing.T, f *fixture, got Outcome) {
				path := filepath.Join(f.binDir, "tool")
				want := []history.Binary{{Name: "tool_linux_amd64", InstalledAs: "tool", InstallPath: path}}
				if !slices.Equal(got.Binaries, want) {
					t.Errorf("Outcome Binaries = %+v, want %+v", got.Binaries, want)
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != githubtest.Script {
					t.Errorf("Binary on disk = %q (%v), want the new Release's", data, err)
				}
				pkg := f.recorded()[0]
				if !pkg.InstalledAt.Equal(firstInstall) || !pkg.UpdatedAt.Equal(testNow) {
					t.Errorf("recorded Package installed %v, updated %v; want the first Install kept and the Upgrade at the clock's time", pkg.InstalledAt, pkg.UpdatedAt)
				}
				// The one Asset that matches the platform is taken; the Asset
				// pattern only settles a tie.
				f.assertChoice(got, platform.Choice{Asset: release("tool", "v2.0.0", 30).Assets[0], How: platform.OnlyMatch})
				// An Asset name without the version is its own Asset pattern.
				if got, want := pkg.AssetPattern, (platform.AssetPattern{Glob: "tool_linux_amd64"}); got != want {
					t.Errorf("recorded Asset pattern = %+v, want %+v", got, want)
				}
			},
		},
		{
			name: "Package recorded before Asset patterns settles a tie by the kind of Asset it was installed from",
			seed: seed{tag: "v1.0.0", asset: "tool-v1.0.0-x86_64-linux-static", beforePatterns: true},
			// Without the Asset pattern, the two would tie.
			releases: []github.Release{{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{
				{Name: "tool-v2.0.0-x86_64-linux"},
				{Name: "tool-v2.0.0-x86_64-linux-static"},
			}}},
			want:         Upgraded,
			wantTag:      "v2.0.0",
			wantRecorded: "v2.0.0",
			check: func(t *testing.T, f *fixture, got Outcome) {
				// The pattern is the one derived from the recorded Asset.
				f.assertChoice(got, platform.Choice{
					Asset: github.Asset{Name: "tool-v2.0.0-x86_64-linux-static"}, How: platform.PatternMatch, Pattern: "tool-*-x86_64-linux-static",
				})
				if len(f.prompts.asked) != 0 {
					t.Errorf("asked %v, want no prompt", f.prompts.asked)
				}
				want := platform.AssetPattern{Glob: "tool-*-x86_64-linux-static"}
				if got := f.recorded()[0].AssetPattern; got != want {
					t.Errorf("recorded Asset pattern = %+v, want %+v derived from the new Asset", got, want)
				}
			},
		},
		{
			name: "derived Asset pattern gives way to an Asset that ranks above the ones it matches",
			seed: seed{tag: "v1.0.0", asset: "tool-v1.0.0-x86_64-unknown-linux-musl"},
			releases: []github.Release{{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{
				{Name: "tool-v2.0.0-x86_64-unknown-linux-gnu"},
				{Name: "tool-v2.0.0-x86_64-unknown-linux-musl"},
			}}},
			want:         Upgraded,
			wantTag:      "v2.0.0",
			wantRecorded: "v2.0.0",
			check: func(t *testing.T, f *fixture, got Outcome) {
				// The ranking prefers the Asset built for glibc.
				f.assertChoice(got, platform.Choice{
					Asset: github.Asset{Name: "tool-v2.0.0-x86_64-unknown-linux-gnu"}, How: platform.Preferred, UnmatchedPattern: "tool-*-x86_64-unknown-linux-musl",
				})
				if p := f.recorded()[0].AssetPattern; p != (platform.AssetPattern{Glob: "tool-*-x86_64-unknown-linux-gnu"}) {
					t.Errorf("recorded Asset pattern = %+v, want the one derived from the new Asset", p)
				}
			},
		},
		{
			name: "Asset pattern given for the Package that matches nothing fails",
			seed: seed{tag: "v1.0.0", asset: "tool-v1.0.0-x86_64-unknown-linux-musl", given: "*-musl"},
			releases: []github.Release{{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{
				{Name: "tool-v2.0.0-x86_64-unknown-linux-gnu"},
			}}},
			want:         Failed,
			wantTag:      "v2.0.0",
			wantRecorded: "v1.0.0",
			check: func(t *testing.T, f *fixture, got Outcome) {
				want := `no matching assets for --asset "*-musl" in release v2.0.0; available: tool-v2.0.0-x86_64-unknown-linux-gnu`
				if got.Err == nil || got.Err.Error() != want || exists(f.cfg.DownloadDir) {
					t.Errorf("Outcome Err = %v, want %q before downloading", got.Err, want)
				}
				if p := f.recorded()[0].AssetPattern; p != (platform.AssetPattern{Glob: "*-musl", Given: true}) {
					t.Errorf("recorded Asset pattern = %+v, want the given one kept", p)
				}
			},
		},
		{
			name: "derived Asset pattern that matches nothing gives way to the ranking",
			seed: seed{tag: "v1.0.0", asset: "tool-v1.0.0-x86_64-unknown-linux-gnu"},
			releases: []github.Release{{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{
				{Name: "tool-v2.0.0-linux-amd64"},
			}}},
			want:         Upgraded,
			wantTag:      "v2.0.0",
			wantRecorded: "v2.0.0",
			check: func(t *testing.T, f *fixture, got Outcome) {
				f.assertChoice(got, platform.Choice{
					Asset: github.Asset{Name: "tool-v2.0.0-linux-amd64"}, How: platform.OnlyMatch, UnmatchedPattern: "tool-*-x86_64-unknown-linux-gnu",
				})
				if p := f.recorded()[0].AssetPattern; p != (platform.AssetPattern{Glob: "tool-*-linux-amd64"}) {
					t.Errorf("recorded Asset pattern = %+v, want the one derived from the new Asset", p)
				}
			},
		},
		{
			name:         "dry run changes nothing",
			seed:         seed{tag: "v1.0.0"},
			releases:     []github.Release{release("tool", "v2.0.0", 30)},
			opts:         UpgradeOptions{DryRun: true},
			want:         WouldUpgrade,
			wantTag:      "v2.0.0",
			wantRecorded: "v1.0.0",
			check: func(t *testing.T, f *fixture, got Outcome) {
				f.assertChoice(got, platform.Choice{Asset: release("tool", "v2.0.0", 30).Assets[0], How: platform.OnlyMatch})
				if got.DownloadPath != "" || len(got.Binaries) != 0 {
					t.Errorf("Outcome download %q, Binaries %+v; want the Asset chosen and nothing more", got.DownloadPath, got.Binaries)
				}
				if slices.Contains(f.github.Requests, "download tool_linux_amd64") || exists(f.cfg.DownloadDir) {
					t.Errorf("GitHub calls = %v, want nothing downloaded", f.github.Requests)
				}
			},
		},
		{
			name:         "already at the latest Release",
			seed:         seed{tag: "v2.0.0"},
			releases:     []github.Release{release("tool", "v2.0.0", 30)},
			want:         Unchanged,
			wantReason:   AlreadyNewest,
			wantRecorded: "v2.0.0",
		},
		{
			name:         "installed Release newer than the latest",
			seed:         seed{tag: "v3.0.0-rc.1"},
			releases:     []github.Release{release("tool", "v2.0.0", 30)},
			want:         Unchanged,
			wantReason:   WouldDowngrade,
			wantRecorded: "v3.0.0-rc.1",
			check: func(t *testing.T, _ *fixture, got Outcome) {
				if got.Latest != "v2.0.0" {
					t.Errorf("Outcome Latest = %q, want v2.0.0", got.Latest)
				}
			},
		},
		{
			name:         "latest Release inside the Cooldown falls back",
			seed:         seed{tag: "v1.0.0"},
			releases:     []github.Release{release("tool", "v2.0.0", 1), release("tool", "v1.5.0", 30), release("tool", "v1.0.0", 90)},
			cooldown:     10,
			want:         Upgraded,
			wantTag:      "v1.5.0",
			wantRecorded: "v1.5.0",
			check: func(t *testing.T, f *fixture, got Outcome) {
				want := Skipped{Tag: "v2.0.0", AgeDays: 1, CooldownDays: 10}
				e, _ := f.event(EventRelease)
				if got.Skipped == nil || *got.Skipped != want || e.Skipped == nil || *e.Skipped != want {
					t.Errorf("Outcome Skipped = %+v, Release event Skipped = %+v; want %+v in both", got.Skipped, e.Skipped, want)
				}
			},
		},
		{
			name:         "already at the newest Release outside the Cooldown",
			seed:         seed{tag: "v1.5.0"},
			releases:     []github.Release{release("tool", "v2.0.0", 1), release("tool", "v1.6.0", 2), release("tool", "v1.5.0", 30)},
			cooldown:     10,
			want:         Unchanged,
			wantReason:   BlockedByCooldown,
			wantRecorded: "v1.5.0",
			check: func(t *testing.T, _ *fixture, got Outcome) {
				if got.BlockedByCooldown != 2 || got.CooldownDays != 10 {
					t.Errorf("Outcome counts %d Releases blocked by a %d-day Cooldown, want 2 by 10", got.BlockedByCooldown, got.CooldownDays)
				}
			},
		},
		{
			name:         "patch Pin level locks the Package",
			seed:         seed{tag: "nightly", pin: history.PinPatch},
			releases:     []github.Release{release("tool", "v2.0.0", 30)},
			want:         Unchanged,
			wantReason:   Pinned,
			wantRecorded: "nightly",
			wantPinRange: "locked to nightly",
			check: func(t *testing.T, f *fixture, _ Outcome) {
				if len(f.github.Requests) != 0 {
					t.Errorf("GitHub calls = %v, want none for a locked Package", f.github.Requests)
				}
			},
		},
		{
			name:         "minor Pin level with every newer Release inside the Cooldown",
			seed:         seed{tag: "v1.2.3", pin: history.PinMinor},
			releases:     []github.Release{release("tool", "v1.2.5", 1), release("tool", "v1.2.4", 2), release("tool", "v1.2.3", 30)},
			cooldown:     10,
			want:         Unchanged,
			wantReason:   BlockedByCooldown,
			wantRecorded: "v1.2.3",
			wantPinRange: "within v1.2.x",
			check: func(t *testing.T, _ *fixture, got Outcome) {
				if got.BlockedByCooldown != 2 || got.CooldownDays != 10 {
					t.Errorf("Outcome counts %d Releases blocked by a %d-day Cooldown, want 2 by 10", got.BlockedByCooldown, got.CooldownDays)
				}
			},
		},
		{
			name:         "major Pin level with nothing newer in its range",
			seed:         seed{tag: "v1.2.3", pin: history.PinMajor},
			releases:     []github.Release{release("tool", "v2.0.0", 30), release("tool", "v1.2.3", 90)},
			want:         Unchanged,
			wantReason:   Pinned,
			wantRecorded: "v1.2.3",
			wantPinRange: "within v1.x",
		},
		{
			name:         "major Pin level moves within its range and is kept",
			seed:         seed{tag: "v1.2.3", pin: history.PinMajor},
			releases:     []github.Release{release("tool", "v2.0.0", 30), release("tool", "v1.3.2", 40), release("tool", "v1.2.3", 90)},
			want:         Upgraded,
			wantTag:      "v1.3.2",
			wantRecorded: "v1.3.2",
			wantPinRange: "within v1.x",
			check: func(t *testing.T, f *fixture, _ Outcome) {
				if pin := f.recorded()[0].PinLevel; pin != history.PinMajor {
					t.Errorf("recorded Pin level = %q, want major kept", pin)
				}
			},
		},
		{
			name:         "minor Pin level on a tag that is not a semantic version",
			seed:         seed{tag: "nightly"},
			forcePin:     history.PinMinor,
			releases:     []github.Release{release("tool", "v2.0.0", 30)},
			want:         Failed,
			wantRecorded: "nightly",
			check: func(t *testing.T, _ *fixture, got Outcome) {
				if !strings.Contains(got.Err.Error(), `"nightly" is not valid semver`) {
					t.Errorf("Outcome Err = %v, want the tag refused for a minor Pin level", got.Err)
				}
			},
		},
		{
			name:         "GitHub failure",
			seed:         seed{tag: "v1.0.0"},
			want:         Failed,
			wantRecorded: "v1.0.0",
			check: func(t *testing.T, _ *fixture, got Outcome) {
				if got.Err.Error() != "repository cli/tool not found" {
					t.Errorf("Outcome Err = %v, want GitHub's error", got.Err)
				}
			},
		},
		{
			name:         "recorded install path that could write outside its place",
			seed:         seed{tag: "v1.0.0", installPath: string(filepath.Separator) + filepath.Join("usr", "..")},
			releases:     []github.Release{release("tool", "v2.0.0", 30)},
			want:         Failed,
			wantTag:      "v2.0.0",
			wantRecorded: "v1.0.0",
			check: func(t *testing.T, f *fixture, got Outcome) {
				if !strings.Contains(got.Err.Error(), "invalid recorded install path") || slices.Contains(f.github.Requests, "download tool_linux_amd64") {
					t.Errorf("Outcome Err = %v after %v, want the recorded path refused before downloading", got.Err, f.github.Requests)
				}
			},
		},
		{
			name:         "Package on a GitHub Enterprise Host",
			seed:         seed{host: "acme.ghe.com", tag: "v1.0.0"},
			releases:     []github.Release{release("tool", "v2.0.0", 30)},
			opts:         UpgradeOptions{DryRun: true},
			want:         WouldUpgrade,
			wantTag:      "v2.0.0",
			wantRecorded: "v1.0.0",
			check: func(t *testing.T, f *fixture, got Outcome) {
				if !slices.Equal(f.hosts, []string{"acme.ghe.com"}) || got.Host != "acme.ghe.com" || got.Label() != "acme.ghe.com/cli/tool" {
					t.Errorf("clients asked for Hosts %v, Outcome on %q; want the Package's Host acme.ghe.com", f.hosts, got.Host)
				}
			},
		},
		{
			name:         "Package with no Binary on disk is restored by a newer Release",
			seed:         seed{tag: "v1.0.0", missing: true},
			releases:     []github.Release{release("tool", "v2.0.0", 30)},
			want:         Upgraded,
			wantTag:      "v2.0.0",
			wantRecorded: "v2.0.0",
			check: func(t *testing.T, f *fixture, _ Outcome) {
				if !exists(filepath.Join(f.binDir, "tool")) {
					t.Error("Binary missing from the Install directory, want it restored")
				}
			},
		},
		{
			name:         "Package with no Binary on disk and no newer Release stays unchanged",
			seed:         seed{tag: "v2.0.0", missing: true},
			releases:     []github.Release{release("tool", "v2.0.0", 30)},
			want:         Unchanged,
			wantReason:   AlreadyNewest,
			wantRecorded: "v2.0.0",
			check: func(t *testing.T, f *fixture, _ Outcome) {
				if exists(filepath.Join(f.binDir, "tool")) {
					t.Error("Binary in the Install directory, want it left off disk")
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.cfg.Cooldown = tt.cooldown
			tt.seed.owner, tt.seed.repo = "cli", "tool"
			pkg := f.installed(tt.seed)
			if tt.releases != nil {
				f.serve(pkg.Label(), tt.releases...)
			}
			if tt.forcePin != history.PinNone {
				pkg.PinLevel = tt.forcePin
			}

			got, err := f.manager().Upgrade(pkg, tt.opts)
			if err != nil {
				t.Fatalf("Upgrade() error: %v", err)
			}
			if got.Kind != tt.want || got.Reason != tt.wantReason || (got.Err != nil) != (tt.want == Failed) {
				t.Fatalf("Upgrade() Outcome = %s %q (%v), want %s %q", got.Kind, got.Reason, got.Err, tt.want, tt.wantReason)
			}
			if got.From != tt.seed.tag || tagOf(got.Release) != tt.wantTag {
				t.Errorf("Outcome from %q to %q, want from %q to %q", got.From, tagOf(got.Release), tt.seed.tag, tt.wantTag)
			}
			if got.Owner != "cli" || got.Repo != "tool" {
				t.Errorf("Outcome names %s/%s, want cli/tool", got.Owner, got.Repo)
			}
			if pkgs := f.recorded(); len(pkgs) != 1 || pkgs[0].Tag != tt.wantRecorded {
				t.Errorf("History = %+v, want the one Package at %s", pkgs, tt.wantRecorded)
			}

			first, last := f.events[0], f.events[len(f.events)-1]
			if first.Kind != EventStarted || first.Owner != "cli" || first.Repo != "tool" || first.From != tt.seed.tag {
				t.Errorf("first event = %+v, want cli/tool started from %s", first, tt.seed.tag)
			}
			if last.Kind != EventFinished || last.Outcome.Kind != got.Kind || last.Outcome.Reason != got.Reason {
				t.Errorf("last event = %+v, want the Outcome reported as finished", last)
			}
			pin, pinned := f.event(EventPinLevel)
			if pinned != (tt.wantPinRange != "") || pin.PinRange != tt.wantPinRange || (pinned && pin.PinLevel != pkg.PinLevel) {
				t.Errorf("Pin level event = %q %q (reported %v), want range %q", pin.PinLevel, pin.PinRange, pinned, tt.wantPinRange)
			}
			if tt.check != nil {
				tt.check(t, f, got)
			}
		})
	}
}

// TestUpgradeChoosesByTheSamePreferencesAsAnInstall checks that an Upgrade
// chooses its Asset by the Prefs that the Manager is given, as an Install does,
// except for the platform: that is the one its Package was installed for, and
// the configured one decides for an Install alone. An Upgrade that lost the
// preference a case is about would take another Asset, or find none.
func TestUpgradeChoosesByTheSamePreferencesAsAnInstall(t *testing.T) {
	t.Parallel()

	linux := platform.Info{OS: "linux", Arch: "amd64"}
	tests := []struct {
		name string
		// installedFor is the platform the Package was installed for.
		installedFor platform.Info
		prefs        platform.Prefs
		// assets are the names of the new Release's Assets.
		assets    []string
		wantAsset string
	}{
		{
			name:         "platform of the Package, not the configured one",
			installedFor: linux,
			prefs:        platform.Prefs{OS: "darwin", Arch: "arm64"},
			assets:       []string{"tool_darwin_arm64", "tool_linux_amd64"},
			wantAsset:    "tool_linux_amd64",
		},
		{
			name:         "formats",
			installedFor: linux,
			prefs:        platform.Prefs{Formats: []string{"appimage"}},
			assets:       []string{"tool_linux_amd64", "tool_linux_amd64.appimage"},
			wantAsset:    "tool_linux_amd64.appimage",
		},
		{
			name:         "exclude patterns",
			installedFor: linux,
			prefs:        platform.Prefs{ExcludePatterns: []string{"*-gnu"}},
			assets:       []string{"tool-linux-amd64-gnu", "tool-linux-amd64-musl"},
			wantAsset:    "tool-linux-amd64-musl",
		},
		{
			name:         "C library of the system",
			installedFor: linux,
			prefs:        platform.Prefs{System: platform.System{Libc: platform.Musl}},
			assets:       []string{"tool-linux-amd64-gnu", "tool-linux-amd64-musl"},
			wantAsset:    "tool-linux-amd64-musl",
		},
		{
			name:         "Rosetta 2 on the system",
			installedFor: platform.Info{OS: "darwin", Arch: "arm64"},
			prefs:        platform.Prefs{System: platform.System{Rosetta: true}},
			assets:       []string{"tool_darwin_amd64"},
			wantAsset:    "tool_darwin_amd64",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			pkg := f.installed(seed{owner: "cli", repo: "tool", tag: "v1.0.0"})
			pkg.OS, pkg.Arch = tt.installedFor.OS, tt.installedFor.Arch
			f.prefs = tt.prefs
			latest := github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30)}
			for _, name := range tt.assets {
				latest.Assets = append(latest.Assets, github.Asset{Name: name})
			}
			f.serve("cli/tool", latest)

			got, err := f.manager().Upgrade(pkg, UpgradeOptions{})
			if err != nil || got.Kind != Upgraded {
				t.Fatalf("Upgrade() = %s (%v), %v; want upgraded", got.Kind, got.Err, err)
			}
			if got.Choice.Asset.Name != tt.wantAsset {
				t.Errorf("Upgrade() took %s, want %s", got.Choice.Asset.Name, tt.wantAsset)
			}
			if recorded := f.recorded()[0]; recorded.OS != tt.installedFor.OS || recorded.Arch != tt.installedFor.Arch {
				t.Errorf("recorded platform %s/%s, want the Package's own, %s/%s", recorded.OS, recorded.Arch, tt.installedFor.OS, tt.installedFor.Arch)
			}
		})
	}
}

func TestUpgradeStopsOnACancelledPrompt(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	pkg := f.installed(seed{owner: "cli", repo: "tool", tag: "v1.0.0"})
	// Two equally good Assets, neither the recorded one, force a prompt.
	f.serve("cli/tool", github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{
		{Name: "tool_linux_amd64.tar.gz"},
		{Name: "tool-extended_linux_amd64.tar.gz"},
	}})
	f.prompts.err = selector.ErrCancelled

	got, err := f.manager().Upgrade(pkg, UpgradeOptions{})
	if !errors.Is(err, selector.ErrCancelled) || got.Kind != "" {
		t.Fatalf("Upgrade() = %+v, %v; want no Outcome and selector.ErrCancelled", got, err)
	}
	if _, finished := f.event(EventFinished); finished || f.recorded()[0].Tag != "v1.0.0" {
		t.Errorf("events = %v, History = %+v; want the run stopped with nothing changed", f.kinds(), f.recorded())
	}
}

func TestUpgradeAll(t *testing.T) {
	t.Parallel()

	// want is one expected Outcome.
	type want struct {
		label  string
		kind   Kind
		reason Reason
		from   string
		to     string
		err    string
	}
	seeds := []seed{
		{owner: "cli", repo: "updated", tag: "v1.0.0"},
		{owner: "cli", repo: "pinned", tag: "v1.0.0", pin: history.PinPatch},
		{host: "acme.ghe.com", owner: "cli", repo: "enterprise", tag: "v2.0.0"},
		{owner: "cli", repo: "newer", tag: "v3.0.0"},
		{owner: "cli", repo: "failing", tag: "v1.0.0"},
		{owner: "cli", repo: "missing", tag: "v1.0.0", missing: true},
		{owner: "cli", repo: "last", tag: "v1.0.0"},
	}
	tests := []struct {
		name  string
		seeds []seed
		opts  UpgradeOptions
		want  []want
		// wantRecorded is the tag each Package is at in History afterwards.
		wantRecorded []string
	}{
		{
			name:  "one Outcome per Package, continuing past a failure",
			seeds: seeds,
			want: []want{
				{label: "cli/updated", kind: Upgraded, from: "v1.0.0", to: "v2.0.0"},
				{label: "cli/pinned", kind: Unchanged, reason: Pinned, from: "v1.0.0"},
				{label: "acme.ghe.com/cli/enterprise", kind: Unchanged, reason: AlreadyNewest, from: "v2.0.0"},
				{label: "cli/newer", kind: Unchanged, reason: WouldDowngrade, from: "v3.0.0"},
				{label: "cli/failing", kind: Failed, from: "v1.0.0", err: "boom"},
				{label: "cli/missing", kind: Unchanged, reason: NoBinaryOnDisk, from: "v1.0.0"},
				{label: "cli/last", kind: Upgraded, from: "v1.0.0", to: "v2.0.0"},
			},
			wantRecorded: []string{"v2.0.0", "v1.0.0", "v2.0.0", "v3.0.0", "v1.0.0", "v1.0.0", "v2.0.0"},
		},
		{
			name:  "dry run",
			seeds: seeds,
			opts:  UpgradeOptions{DryRun: true},
			want: []want{
				{label: "cli/updated", kind: WouldUpgrade, from: "v1.0.0", to: "v2.0.0"},
				{label: "cli/pinned", kind: Unchanged, reason: Pinned, from: "v1.0.0"},
				{label: "acme.ghe.com/cli/enterprise", kind: Unchanged, reason: AlreadyNewest, from: "v2.0.0"},
				{label: "cli/newer", kind: Unchanged, reason: WouldDowngrade, from: "v3.0.0"},
				{label: "cli/failing", kind: Failed, from: "v1.0.0", err: "boom"},
				{label: "cli/missing", kind: Unchanged, reason: NoBinaryOnDisk, from: "v1.0.0"},
				{label: "cli/last", kind: WouldUpgrade, from: "v1.0.0", to: "v2.0.0"},
			},
			wantRecorded: []string{"v1.0.0", "v1.0.0", "v2.0.0", "v3.0.0", "v1.0.0", "v1.0.0", "v1.0.0"},
		},
		{
			name: "Asset pattern given for one Package that matches nothing",
			seeds: []seed{
				{owner: "cli", repo: "first", tag: "v1.0.0"},
				{owner: "cli", repo: "musl", tag: "v1.0.0", given: "*-musl"},
				{owner: "cli", repo: "last", tag: "v1.0.0"},
			},
			want: []want{
				{label: "cli/first", kind: Upgraded, from: "v1.0.0", to: "v2.0.0"},
				{label: "cli/musl", kind: Failed, from: "v1.0.0", to: "v2.0.0", err: `no matching assets for --asset "*-musl" in release v2.0.0; available: musl_linux_amd64`},
				{label: "cli/last", kind: Upgraded, from: "v1.0.0", to: "v2.0.0"},
			},
			wantRecorded: []string{"v2.0.0", "v1.0.0", "v2.0.0"},
		},
		{
			name: "empty History",
		},
		{
			name:         "only a Package with no Binary on disk",
			seeds:        []seed{{owner: "cli", repo: "missing", tag: "v1.0.0", missing: true}},
			want:         []want{{label: "cli/missing", kind: Unchanged, reason: NoBinaryOnDisk, from: "v1.0.0"}},
			wantRecorded: []string{"v1.0.0"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			for _, s := range tt.seeds {
				f.serve(f.installed(s).Label(), release(s.repo, "v2.0.0", 30))
			}
			f.github.Failing["cli/failing"] = errors.New("boom")

			outcomes, err := f.manager().UpgradeAll(tt.opts)
			if err != nil {
				t.Fatalf("UpgradeAll() error: %v", err)
			}
			var got []want
			for _, o := range outcomes {
				w := want{label: o.Label(), kind: o.Kind, reason: o.Reason, from: o.From, to: tagOf(o.Release)}
				if o.Err != nil {
					w.err = o.Err.Error()
				}
				got = append(got, w)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("UpgradeAll() Outcomes =\n%+v\nwant\n%+v", got, tt.want)
			}
			var recorded []string
			for _, pkg := range f.recorded() {
				recorded = append(recorded, pkg.Tag)
			}
			if !slices.Equal(recorded, tt.wantRecorded) {
				t.Errorf("History holds Packages at %v, want %v", recorded, tt.wantRecorded)
			}

			// Every Package is announced and finished, in History order.
			var reported []string
			for _, e := range f.events {
				switch e.Kind {
				case EventStarted:
					reported = append(reported, "started "+e.Label())
				case EventFinished:
					reported = append(reported, fmt.Sprintf("finished %s %s", e.Outcome.Label(), e.Outcome.Kind))
				}
			}
			var wantReported []string
			for _, w := range tt.want {
				wantReported = append(wantReported, "started "+w.label, fmt.Sprintf("finished %s %s", w.label, w.kind))
			}
			if !slices.Equal(reported, wantReported) {
				t.Errorf("events =\n%v\nwant\n%v", reported, wantReported)
			}
		})
	}
}

// A Binary that cannot be examined may well be there, so UpgradeAll tries its
// Package as Upgrade does, and does not take it for one with no Binary on disk.
func TestUpgradeAllTriesAPackageWhoseBinaryCannotBeExamined(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// newest is the newest Release there is; the Package is at v1.0.0.
		newest     string
		opts       UpgradeOptions
		want       Kind
		wantReason Reason
	}{
		{name: "its Binary cannot be replaced", newest: "v2.0.0", want: Failed},
		{name: "in a dry run", newest: "v2.0.0", opts: UpgradeOptions{DryRun: true}, want: WouldUpgrade},
		{name: "no newer Release", newest: "v1.0.0", want: Unchanged, wantReason: AlreadyNewest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			path := historytest.UnexaminablePath(t)
			f.serve(f.installed(seed{owner: "cli", repo: "tool", tag: "v1.0.0", installPath: path}).Label(), release("tool", tt.newest, 30))

			outcomes, err := f.manager().UpgradeAll(tt.opts)
			if err != nil {
				t.Fatalf("UpgradeAll() error: %v", err)
			}
			if len(outcomes) != 1 {
				t.Fatalf("UpgradeAll() Outcomes = %+v, want one", outcomes)
			}
			got := outcomes[0]
			if got.Kind != tt.want || got.Reason != tt.wantReason {
				t.Errorf("Outcome = %s, Reason %q; want %s, %q", got.Kind, got.Reason, tt.want, tt.wantReason)
			}
			if (got.Err != nil) != (tt.want == Failed) || got.Err != nil && !strings.Contains(got.Err.Error(), path) {
				t.Errorf("Outcome Err = %v, want one naming the Binary's path only when it failed", got.Err)
			}
			if tag := f.recorded()[0].Tag; tag != "v1.0.0" {
				t.Errorf("History holds the Package at %s, want v1.0.0", tag)
			}
		})
	}
}

// A file in the place of a Binary's directory shows that the Binary is gone,
// so UpgradeAll leaves its Package alone.
func TestUpgradeAllTakesABinaryUnderAFileAsGone(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	if err := os.WriteFile(f.binDir, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	f.serve(f.installed(seed{owner: "cli", repo: "tool", tag: "v1.0.0", installPath: filepath.Join(f.binDir, "tool")}).Label(), release("tool", "v2.0.0", 30))

	outcomes, err := f.manager().UpgradeAll(UpgradeOptions{})
	if err != nil {
		t.Fatalf("UpgradeAll() error: %v", err)
	}
	if len(outcomes) != 1 || outcomes[0].Kind != Unchanged || outcomes[0].Reason != NoBinaryOnDisk {
		t.Errorf("UpgradeAll() Outcomes = %+v, want one %s, %q", outcomes, Unchanged, NoBinaryOnDisk)
	}
}

func TestUpgradeAllStopsOnACancelledPrompt(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.installed(seed{owner: "cli", repo: "first", tag: "v2.0.0"})
	f.serve("cli/first", release("first", "v2.0.0", 30))
	for _, repo := range []string{"second", "third"} {
		f.installed(seed{owner: "cli", repo: repo, tag: "v1.0.0"})
		// Two equally good Assets, neither the recorded one, force a prompt.
		f.serve("cli/"+repo, github.Release{TagName: "v2.0.0", PublishedAt: daysAgo(30), Assets: []github.Asset{
			{Name: repo + "_linux_amd64.tar.gz"},
			{Name: repo + "-extended_linux_amd64.tar.gz"},
		}})
	}
	f.prompts.err = selector.ErrCancelled

	outcomes, err := f.manager().UpgradeAll(UpgradeOptions{})
	if !errors.Is(err, selector.ErrCancelled) {
		t.Fatalf("UpgradeAll() error = %v, want selector.ErrCancelled", err)
	}
	if len(outcomes) != 1 || outcomes[0].Label() != "cli/first" || outcomes[0].Kind != Unchanged {
		t.Errorf("UpgradeAll() Outcomes = %+v, want only cli/first, finished before the prompt", outcomes)
	}
	if want := []string{"latest cli/first", "latest cli/second"}; !slices.Equal(f.github.Requests, want) {
		t.Errorf("GitHub calls = %v, want %v: nothing after the cancelled prompt", f.github.Requests, want)
	}
	if !slices.Equal(f.prompts.asked, []string{"asset"}) {
		t.Errorf("prompts = %v, want one", f.prompts.asked)
	}
}
