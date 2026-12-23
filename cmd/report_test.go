package cmd

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/lookup"
	"github.com/JakeTRogers/getRelease/v2/internal/packages"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
)

// toolOutcome returns an Outcome of kind for cli/tool on github.com, at
// v1.0.0 before.
func toolOutcome(kind packages.Kind) packages.Outcome {
	return packages.Outcome{Kind: kind, Host: "github.com", Owner: "cli", Repo: "tool", From: "v1.0.0"}
}

// finished returns the Events of a Package of which only o is known.
func finished(o packages.Outcome) []packages.Event {
	return []packages.Event{
		{Kind: packages.EventStarted, Host: o.Host, Owner: o.Owner, Repo: o.Repo, From: o.From},
		{Kind: packages.EventFinished, Outcome: o},
	}
}

// stepsTo returns the Events of an Install or Upgrade to release up to the
// download of its Asset, as release resolution and the Asset choice report
// them.
func stepsTo(release *github.Release, requestedTag string, skipped *packages.Skipped) []packages.Event {
	return []packages.Event{
		{Kind: packages.EventStarted, Host: "github.com", Owner: "cli", Repo: "tool", From: "v1.0.0", RequestedTag: requestedTag},
		{Kind: packages.EventPinLevel, PinLevel: history.PinMajor, PinRange: "within v1.x"},
		{Kind: packages.EventRelease, Host: "github.com", Owner: "cli", Repo: "tool", Release: release, RequestedTag: requestedTag, Skipped: skipped},
		{Kind: packages.EventAsset, Choice: &platform.Choice{Asset: github.Asset{Name: "tool.tar.gz", Size: 2048}, How: platform.PatternMatch, Pattern: "tool-*.tar.gz"}},
	}
}

// TestReporterWritesARunAsText checks every line about one Package, by default
// and with -v.
func TestReporterWritesARunAsText(t *testing.T) {
	t.Parallel()

	release := &github.Release{TagName: "v1.2.3", Name: "Tool 1.2.3"}
	untitled := &github.Release{TagName: "v1.2.3", Name: "v1.2.3"}
	skipped := &packages.Skipped{Tag: "v1.3.0", AgeDays: 2, CooldownDays: 10}
	binary := history.Binary{Name: "tool", InstalledAs: "tool", InstallPath: "/bin/tool"}
	outcome := func(kind packages.Kind, change func(*packages.Outcome)) packages.Event {
		o := toolOutcome(kind)
		o.Release = release
		if change != nil {
			change(&o)
		}
		return packages.Event{Kind: packages.EventFinished, Outcome: o}
	}
	asset := github.Asset{Name: "tool.tar.gz", Size: 2048, Digest: "sha256:ab12"}
	downloaded := []packages.Event{
		{Kind: packages.EventDownloading, Asset: asset},
		{Kind: packages.EventDownloaded, Asset: asset, Path: "/work/tool.tar.gz", Size: 2048},
		{Kind: packages.EventExtracted, Path: "/work/extracted"},
	}
	installing := packages.Event{Kind: packages.EventInstalling, Binary: binary}
	removed := packages.Event{Kind: packages.EventRemoved, Path: "/work"}
	amd64Asset := github.Asset{Name: "tool_darwin_amd64", Size: 2048, Digest: "sha256:cd34", DownloadURL: "https://example.invalid/tool_darwin_amd64"}

	tests := []struct {
		name   string
		words  wording
		dryRun bool
		events []packages.Event
		want   string
		// wantVerbose is what -v prints.
		wantVerbose string
		wantErr     string
	}{
		{
			name:  "Install of a Fallback release",
			words: installWording,
			events: slices.Concat(stepsTo(release, "", skipped), downloaded, []packages.Event{installing, removed, outcome(packages.Installed, func(o *packages.Outcome) {
				o.Binaries = []history.Binary{binary, {Name: "toolctl", InstalledAs: "toolctl", InstallPath: "/bin/toolctl"}}
				o.Untracked = []string{"/bin/old"}
			})}),
			want: `🔄 Installing cli/tool v1.2.3
⏳ Release v1.3.0 is 2 day(s) old, cooldown is 10 days — falling back to v1.2.3
  Downloading tool.tar.gz...
  Installing tool -> /bin/tool
📦 Installed cli/tool v1.2.3 -> /bin/tool, /bin/toolctl
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`,
			wantVerbose: `🔄 Installing cli/tool v1.2.3
  Pin level: major (within v1.x)
⏳ Release v1.3.0 is 2 day(s) old, cooldown is 10 days — falling back to v1.2.3
  Release: Tool 1.2.3 (v1.2.3)
  -> tool.tar.gz (2.0 KB, matches the asset pattern tool-*.tar.gz)
  Downloading tool.tar.gz...
  Downloaded 2.0 KB
  Extracted to /work/extracted
  Installing tool -> /bin/tool
  Removed download directory /work
📦 Installed cli/tool v1.2.3 -> /bin/tool, /bin/toolctl
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`,
			wantErr: "⚠️ Note: /bin/old from the previous cli/tool install (v1.0.0) is no longer tracked; it was left in place\n",
		},
		{
			name:  "Install of an Asset GitHub reports no Digest for",
			words: installWording,
			events: []packages.Event{
				stepsTo(release, "", nil)[2],
				{Kind: packages.EventAsset, Choice: &platform.Choice{Asset: github.Asset{Name: "tool", Size: 2048}, How: platform.OnlyMatch}},
				{Kind: packages.EventDownloading, Asset: github.Asset{Name: "tool", Size: 2048}},
				{Kind: packages.EventDownloaded, Asset: github.Asset{Name: "tool", Size: 2048}, Path: "/work/tool", Size: 2048, Unchecked: true},
				installing, removed, outcome(packages.Installed, func(o *packages.Outcome) { o.Binaries = []history.Binary{binary} }),
			},
			want: `🔄 Installing cli/tool v1.2.3
  Downloading tool...
  Installing tool -> /bin/tool
📦 Installed cli/tool v1.2.3 -> /bin/tool
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`,
			wantVerbose: `🔄 Installing cli/tool v1.2.3
  Release: Tool 1.2.3 (v1.2.3)
  -> tool (2.0 KB, auto-selected, single match)
  Downloading tool...
  Downloaded 2.0 KB
  tool has no Digest, so the download was not checked
  Installing tool -> /bin/tool
  Removed download directory /work
📦 Installed cli/tool v1.2.3 -> /bin/tool
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`,
		},
		{
			name:  "Install of an Asset built for amd64 under Rosetta 2",
			words: installWording,
			events: []packages.Event{
				stepsTo(release, "", nil)[2],
				{Kind: packages.EventAsset, Choice: &platform.Choice{Asset: amd64Asset, How: platform.OnlyMatch, Rosetta: true}},
				{Kind: packages.EventDownloading, Asset: amd64Asset},
				{Kind: packages.EventDownloaded, Asset: amd64Asset, Path: "/work/tool_darwin_amd64", Size: 2048},
				installing, removed, outcome(packages.Installed, func(o *packages.Outcome) { o.Binaries = []history.Binary{binary} }),
			},
			want: `🔄 Installing cli/tool v1.2.3
⚠️ No asset for darwin/arm64 — taking tool_darwin_amd64, built for amd64, to run under Rosetta 2
  Downloading tool_darwin_amd64...
  Installing tool -> /bin/tool
📦 Installed cli/tool v1.2.3 -> /bin/tool
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`,
			wantVerbose: `🔄 Installing cli/tool v1.2.3
  Release: Tool 1.2.3 (v1.2.3)
  -> tool_darwin_amd64 (2.0 KB, auto-selected, single match)
⚠️ No asset for darwin/arm64 — taking tool_darwin_amd64, built for amd64, to run under Rosetta 2
  Downloading tool_darwin_amd64...
  Downloaded 2.0 KB
  Installing tool -> /bin/tool
  Removed download directory /work
📦 Installed cli/tool v1.2.3 -> /bin/tool
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`,
		},
		{
			name:   "dry run to an Asset built for amd64 under Rosetta 2",
			dryRun: true,
			events: []packages.Event{
				stepsTo(release, "", nil)[2],
				{Kind: packages.EventAsset, Choice: &platform.Choice{Asset: amd64Asset, How: platform.PatternMatch, Pattern: "tool_darwin_amd64", Rosetta: true}},
				outcome(packages.WouldUpgrade, func(o *packages.Outcome) { o.Choice = &platform.Choice{Asset: amd64Asset} }),
			},
			want: `🔵 Would upgrade cli/tool from v1.0.0 to v1.2.3
⚠️ No asset for darwin/arm64 — taking tool_darwin_amd64, built for amd64, to run under Rosetta 2
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`,
			wantVerbose: `🔵 Would upgrade cli/tool from v1.0.0 to v1.2.3
  Release: Tool 1.2.3 (v1.2.3)
  -> tool_darwin_amd64 (2.0 KB, matches the asset pattern tool_darwin_amd64)
⚠️ No asset for darwin/arm64 — taking tool_darwin_amd64, built for amd64, to run under Rosetta 2
  Download URL: https://example.invalid/tool_darwin_amd64
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`,
		},
		{
			name:   "Upgrade to a Release named after its tag",
			words:  upgradeWording,
			events: slices.Concat(stepsTo(untitled, "", nil), downloaded, []packages.Event{installing, removed, outcome(packages.Upgraded, nil)}),
			want: `🔄 Upgrading cli/tool to v1.2.3
  Downloading tool.tar.gz...
  Installing tool -> /bin/tool
✅ Upgraded cli/tool from v1.0.0 to v1.2.3
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`,
			wantVerbose: `🔄 Upgrading cli/tool to v1.2.3
  Pin level: major (within v1.x)
  Release: v1.2.3
  -> tool.tar.gz (2.0 KB, matches the asset pattern tool-*.tar.gz)
  Downloading tool.tar.gz...
  Downloaded 2.0 KB
  Extracted to /work/extracted
  Installing tool -> /bin/tool
  Removed download directory /work
✅ Upgraded cli/tool from v1.0.0 to v1.2.3
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`,
		},
		{
			name:  "Upgrade whose Asset pattern matched nothing",
			words: upgradeWording,
			events: slices.Concat(stepsTo(untitled, "", nil)[:3], []packages.Event{
				{Kind: packages.EventAsset, Choice: &platform.Choice{Asset: github.Asset{Name: "tool.tar.gz", Size: 2048}, How: platform.OnlyMatch}},
			}, downloaded, []packages.Event{installing, removed, outcome(packages.Upgraded, func(o *packages.Outcome) {
				o.Choice = &platform.Choice{Asset: github.Asset{Name: "tool.tar.gz"}, UnmatchedPattern: "tool-*-x86_64-unknown-linux-gnu.tar.gz"}
			})}),
			want: `🔄 Upgrading cli/tool to v1.2.3
  Downloading tool.tar.gz...
  Installing tool -> /bin/tool
✅ Upgraded cli/tool from v1.0.0 to v1.2.3
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`,
			wantVerbose: `🔄 Upgrading cli/tool to v1.2.3
  Pin level: major (within v1.x)
  Release: v1.2.3
  -> tool.tar.gz (2.0 KB, auto-selected, single match)
  Downloading tool.tar.gz...
  Downloaded 2.0 KB
  Extracted to /work/extracted
  Installing tool -> /bin/tool
  Removed download directory /work
✅ Upgraded cli/tool from v1.0.0 to v1.2.3
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`,
			wantErr: "⚠️ Note: the asset pattern tool-*-x86_64-unknown-linux-gnu.tar.gz no longer matches the asset picked from cli/tool v1.2.3: tool.tar.gz\n",
		},
		{
			name:   "download of a tag found under another spelling",
			words:  downloadWording,
			events: slices.Concat(stepsTo(release, "1.2.3", nil), downloaded, []packages.Event{outcome(packages.Downloaded, func(o *packages.Outcome) { o.DownloadPath = "/work/tool.tar.gz" })}),
			want: `🔄 Downloading cli/tool v1.2.3
  Downloading tool.tar.gz...
📥 Downloaded to /work/tool.tar.gz
`,
			wantVerbose: `🔄 Downloading cli/tool v1.2.3
  Pin level: major (within v1.x)
  tag 1.2.3 not found, using v1.2.3
  Release: Tool 1.2.3 (v1.2.3)
  -> tool.tar.gz (2.0 KB, matches the asset pattern tool-*.tar.gz)
  Downloading tool.tar.gz...
  Downloaded 2.0 KB
  Extracted to /work/extracted
📥 Downloaded to /work/tool.tar.gz
`,
		},
		{
			name:   "dry run",
			dryRun: true,
			events: append(stepsTo(release, "", nil), outcome(packages.WouldUpgrade, func(o *packages.Outcome) {
				o.Choice = &platform.Choice{Asset: github.Asset{DownloadURL: "https://example.invalid/tool"}}
			})),
			want: `🔵 Would upgrade cli/tool from v1.0.0 to v1.2.3
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`,
			wantVerbose: `🔵 Would upgrade cli/tool from v1.0.0 to v1.2.3
  Pin level: major (within v1.x)
  Release: Tool 1.2.3 (v1.2.3)
  -> tool.tar.gz (2.0 KB, matches the asset pattern tool-*.tar.gz)
  Download URL: https://example.invalid/tool
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`,
		},
		{
			name:   "dry run with a Fallback release",
			dryRun: true,
			events: append(stepsTo(untitled, "", skipped), outcome(packages.WouldUpgrade, func(o *packages.Outcome) {
				o.Choice = &platform.Choice{Asset: github.Asset{DownloadURL: "https://example.invalid/tool"}}
			})),
			want: `🔵 Would upgrade cli/tool from v1.0.0 to v1.2.3
⏳ Release v1.3.0 is 2 day(s) old, cooldown is 10 days — falling back to v1.2.3
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`,
			wantVerbose: `🔵 Would upgrade cli/tool from v1.0.0 to v1.2.3
  Pin level: major (within v1.x)
⏳ Release v1.3.0 is 2 day(s) old, cooldown is 10 days — falling back to v1.2.3
  Release: v1.2.3
  -> tool.tar.gz (2.0 KB, matches the asset pattern tool-*.tar.gz)
  Download URL: https://example.invalid/tool
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`,
		},
		{
			name:  "unchanged, with a Pin level",
			words: upgradeWording,
			events: append(stepsTo(nil, "", nil)[:2], outcome(packages.Unchanged, func(o *packages.Outcome) {
				o.Release, o.Reason = nil, packages.Pinned
			})),
			want:        "🔒 cli/tool: staying at v1.0.0, nothing newer within the Pin level\n",
			wantVerbose: "🔒 cli/tool: staying at v1.0.0, nothing newer within the Pin level\n",
		},
		{
			// The error itself is the command's, which Execute prints.
			name:  "failed with the download left on disk",
			words: upgradeWording,
			events: slices.Concat(stepsTo(untitled, "", nil)[2:], downloaded, []packages.Event{installing, outcome(packages.Failed, func(o *packages.Outcome) {
				o.DownloadPath, o.Err = "/work/tool.tar.gz", errors.New("boom")
			})}),
			want: `🔄 Upgrading cli/tool to v1.2.3
  Downloading tool.tar.gz...
  Installing tool -> /bin/tool
  The download was kept in /work
`,
			wantVerbose: `🔄 Upgrading cli/tool to v1.2.3
  Release: v1.2.3
  -> tool.tar.gz (2.0 KB, matches the asset pattern tool-*.tar.gz)
  Downloading tool.tar.gz...
  Downloaded 2.0 KB
  Extracted to /work/extracted
  Installing tool -> /bin/tool
  The download was kept in /work
`,
		},
		{
			name:  "failed while downloading",
			words: upgradeWording,
			events: append(stepsTo(untitled, "", nil)[2:3], downloaded[0], outcome(packages.Failed, func(o *packages.Outcome) {
				o.Err = errors.New("boom")
			})),
			want:        "🔄 Upgrading cli/tool to v1.2.3\n  Downloading tool.tar.gz...\n",
			wantVerbose: "🔄 Upgrading cli/tool to v1.2.3\n  Release: v1.2.3\n  Downloading tool.tar.gz...\n",
		},
		{
			name:   "failed before a Release was chosen",
			words:  upgradeWording,
			events: append(stepsTo(nil, "", nil)[:2], outcome(packages.Failed, func(o *packages.Outcome) { o.Release, o.Err = nil, errors.New("boom") })),
		},
		{
			name:        "dry run that failed after a Fallback release was chosen",
			dryRun:      true,
			events:      append(stepsTo(untitled, "", skipped)[2:3], outcome(packages.Failed, func(o *packages.Outcome) { o.Err = errors.New("boom") })),
			want:        "⏳ Release v1.3.0 is 2 day(s) old, cooldown is 10 days — falling back to v1.2.3\n",
			wantVerbose: "⏳ Release v1.3.0 is 2 day(s) old, cooldown is 10 days — falling back to v1.2.3\n  Release: v1.2.3\n",
		},
	}
	for _, tt := range tests {
		for _, verbose := range []bool{false, true} {
			name, want := tt.name, tt.want
			if verbose {
				name, want = tt.name+" with -v", tt.wantVerbose
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				var out, errOut bytes.Buffer
				r := &reporter{out: &out, errOut: &errOut, words: tt.words, dryRun: tt.dryRun, verbose: verbose}
				for _, e := range tt.events {
					r.event(e)
				}
				if out.String() != want {
					t.Errorf("stdout =\n%s\nwant\n%s", out.String(), want)
				}
				if errOut.String() != tt.wantErr {
					t.Errorf("stderr = %q, want %q", errOut.String(), tt.wantErr)
				}
			})
		}
	}
}

// TestReporterSaysHowTheAssetWasChosen checks what -v says about each way of
// choosing the Asset.
func TestReporterSaysHowTheAssetWasChosen(t *testing.T) {
	t.Parallel()

	asset := github.Asset{Name: "tool", Size: 2048}
	tests := []struct {
		choice platform.Choice
		want   string
	}{
		{choice: platform.Choice{Asset: asset, How: platform.OnlyMatch}, want: "auto-selected, single match"},
		{choice: platform.Choice{Asset: asset, How: platform.Preferred}, want: "auto-selected, preferred match"},
		{choice: platform.Choice{Asset: asset, How: platform.PatternMatch, Pattern: "tool*"}, want: "matches the asset pattern tool*"},
		{choice: platform.Choice{Asset: asset, How: platform.Prompted}, want: "selected"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			t.Parallel()

			var out bytes.Buffer
			r := &reporter{out: &out, words: installWording, verbose: true}
			r.event(stepsTo(&github.Release{TagName: "v1.2.3"}, "", nil)[2])
			r.event(packages.Event{Kind: packages.EventAsset, Choice: &tt.choice})
			if want := "\n  -> tool (2.0 KB, " + tt.want + ")\n"; !strings.HasSuffix(out.String(), want) {
				t.Errorf("stdout = %q, want it to end with %q", out.String(), want)
			}
		})
	}
}

// TestReporterSaysWhyAPackageIsUnchanged checks that each Reason gets one line,
// which names the Package.
func TestReporterSaysWhyAPackageIsUnchanged(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(*packages.Outcome)
		want   string
	}{
		{
			name:   "already newest",
			change: func(o *packages.Outcome) { o.Reason = packages.AlreadyNewest },
			want:   "✓  cli/tool: already at the latest release (v1.0.0)\n",
		},
		{
			name:   "would downgrade",
			change: func(o *packages.Outcome) { o.Reason, o.Latest = packages.WouldDowngrade, "v0.9.0" },
			want:   "✓  cli/tool: v1.0.0 is newer than the latest release (v0.9.0), not downgrading\n",
		},
		{
			name: "blocked by the Cooldown",
			change: func(o *packages.Outcome) {
				o.Reason, o.BlockedByCooldown, o.CooldownDays = packages.BlockedByCooldown, 2, 10
			},
			want: "⏳ cli/tool: staying at v1.0.0, 2 newer releases inside the 10-day cooldown\n",
		},
		{
			name: "blocked by the Cooldown from one Release",
			change: func(o *packages.Outcome) {
				o.Reason, o.BlockedByCooldown, o.CooldownDays = packages.BlockedByCooldown, 1, 10
			},
			want: "⏳ cli/tool: staying at v1.0.0, 1 newer release inside the 10-day cooldown\n",
		},
		{
			name:   "pinned",
			change: func(o *packages.Outcome) { o.Reason = packages.Pinned },
			want:   "🔒 cli/tool: staying at v1.0.0, nothing newer within the Pin level\n",
		},
		{
			name:   "no Binary on disk, on another Host",
			change: func(o *packages.Outcome) { o.Host, o.Reason = "acme.ghe.com", packages.NoBinaryOnDisk },
			want:   "⚠️ acme.ghe.com/cli/tool: no Binary on disk; run getRelease acme.ghe.com/cli/tool to install it again\n",
		},
		{
			name:   "a Reason no message names",
			change: func(o *packages.Outcome) { o.Reason = "held-back" },
			want:   "⚪ cli/tool: staying at v1.0.0\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			o := toolOutcome(packages.Unchanged)
			tt.change(&o)
			var out, errOut bytes.Buffer
			r := &reporter{out: &out, errOut: &errOut, words: upgradeWording, several: true}
			for _, e := range finished(o) {
				r.event(e)
			}
			if out.String() != tt.want || errOut.Len() != 0 {
				t.Errorf("stdout = %q, stderr = %q; want %q and nothing", out.String(), errOut.String(), tt.want)
			}
		})
	}
}

// TestReporterSetsPackagesApart checks where upgrade --all puts blank lines:
// around a Package that takes several lines, and before the summary.
func TestReporterSetsPackagesApart(t *testing.T) {
	t.Parallel()

	unchanged := toolOutcome(packages.Unchanged)
	unchanged.Reason = packages.AlreadyNewest
	failed := toolOutcome(packages.Failed)
	failed.Err = errors.New("boom")
	upgraded := toolOutcome(packages.Upgraded)
	upgraded.Release = &github.Release{TagName: "v1.2.3"}
	upgrade := append(stepsTo(upgraded.Release, "", nil), packages.Event{Kind: packages.EventFinished, Outcome: upgraded})

	// One buffer for both streams, as on a terminal.
	var out bytes.Buffer
	r := &reporter{out: &out, errOut: &out, words: upgradeWording, several: true}
	for _, events := range [][]packages.Event{upgrade, upgrade, finished(unchanged), finished(failed), finished(unchanged), upgrade, finished(unchanged)} {
		for _, e := range events {
			r.event(e)
		}
	}
	if err := r.finish([]packages.Outcome{upgraded, upgraded, unchanged, failed, unchanged, upgraded, unchanged}); err == nil {
		t.Error("finish() error = nil, want the failure")
	}

	const (
		upgradeText = `🔄 Upgrading cli/tool to v1.2.3
✅ Upgraded cli/tool from v1.0.0 to v1.2.3
📰 Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`
		unchangedText = "✓  cli/tool: already at the latest release (v1.0.0)\n"
	)
	want := upgradeText + "\n" + upgradeText + "\n" +
		unchangedText + "🔴 Failed upgrading cli/tool: boom\n" + unchangedText + "\n" +
		upgradeText + "\n" + unchangedText + "\n" +
		"📊 Summary: 7 checked, 3 upgraded, 3 unchanged, 1 failed\n"
	if out.String() != want {
		t.Errorf("output =\n%s\nwant\n%s", out.String(), want)
	}
}

// TestReporterSaysWhatFailedInARunOverSeveral checks that a run over several
// Packages names a failure, as it happens and on stderr, by what the run does.
func TestReporterSaysWhatFailedInARunOverSeveral(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		words wording
		want  string
	}{
		{name: "upgrade --all", words: upgradeWording, want: "🔴 Failed upgrading cli/tool: boom\n"},
		{name: "install of several", words: installWording, want: "🔴 Failed installing cli/tool: boom\n"},
		{name: "download of several", words: downloadWording, want: "🔴 Failed downloading cli/tool: boom\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			failed := toolOutcome(packages.Failed)
			failed.Err = errors.New("boom")
			var out, errOut bytes.Buffer
			r := &reporter{out: &out, errOut: &errOut, words: tt.words, several: true}
			for _, e := range finished(failed) {
				r.event(e)
			}
			if errOut.String() != tt.want || out.Len() != 0 {
				t.Errorf("stderr = %q, stdout = %q; want %q and nothing", errOut.String(), out.String(), tt.want)
			}
		})
	}
}

// TestReporterSetsAFailureOverSeveralLinesApart checks that upgrade --all puts
// blank lines around a failure whose error spans several lines, as one that
// quotes an HTTP response body can, and only one when that body ends in a
// newline.
func TestReporterSetsAFailureOverSeveralLinesApart(t *testing.T) {
	t.Parallel()

	const unchangedText = "✓  cli/tool: already at the latest release (v1.0.0)\n"
	tests := []struct {
		name string
		err  string
		want string
	}{
		{
			name: "several lines",
			err:  "unexpected status 502: <html>\n</html>",
			want: unchangedText + "\n🔴 Failed upgrading cli/tool: unexpected status 502: <html>\n</html>\n\n" + unchangedText,
		},
		{
			name: "several lines and a newline at the end",
			err:  "unexpected status 502: <html>\r\n</html>\r\n",
			want: unchangedText + "\n🔴 Failed upgrading cli/tool: unexpected status 502: <html>\r\n</html>\n\n" + unchangedText,
		},
		{
			name: "one line and a newline at the end",
			err:  "unexpected status 502: Bad Gateway\n",
			want: unchangedText + "🔴 Failed upgrading cli/tool: unexpected status 502: Bad Gateway\n" + unchangedText,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			unchanged := toolOutcome(packages.Unchanged)
			unchanged.Reason = packages.AlreadyNewest
			failed := toolOutcome(packages.Failed)
			failed.Err = errors.New(tt.err)

			// One buffer for both streams, as on a terminal.
			var out bytes.Buffer
			r := &reporter{out: &out, errOut: &out, words: upgradeWording, several: true}
			for _, e := range slices.Concat(finished(unchanged), finished(failed), finished(unchanged)) {
				r.event(e)
			}
			if out.String() != tt.want {
				t.Errorf("output =\n%q\nwant\n%q", out.String(), tt.want)
			}
		})
	}
}

// TestReporterPutsAFailedDryRunAboveItsDetails checks that upgrade --all
// --dry-run names a Package that fails once its Release is known before it
// writes what led up to the failure, each line on its own stream.
func TestReporterPutsAFailedDryRunAboveItsDetails(t *testing.T) {
	t.Parallel()

	release := &github.Release{TagName: "v1.2.3"}
	skipped := &packages.Skipped{Tag: "v1.3.0", AgeDays: 2, CooldownDays: 10}
	unchanged := toolOutcome(packages.Unchanged)
	unchanged.Reason = packages.AlreadyNewest

	const (
		unchangedText = "✓  cli/tool: already at the latest release (v1.0.0)\n"
		failedText    = "🔴 Failed upgrading cli/tool: boom\n"
		fallbackText  = "⏳ Release v1.3.0 is 2 day(s) old, cooldown is 10 days — falling back to v1.2.3\n"
	)
	tests := []struct {
		name    string
		skipped *packages.Skipped
		verbose bool
		// want is what a terminal shows, and wantOut what of it is on stdout.
		want    string
		wantOut string
	}{
		{
			name:    "nothing but the failure",
			want:    unchangedText + failedText + unchangedText,
			wantOut: unchangedText + unchangedText,
		},
		{
			name:    "a Fallback release",
			skipped: skipped,
			want:    unchangedText + "\n" + failedText + fallbackText + "\n" + unchangedText,
			wantOut: unchangedText + "\n" + fallbackText + "\n" + unchangedText,
		},
		{
			name:    "the details of -v",
			verbose: true,
			want: unchangedText + "\n" + failedText + `  Pin level: major (within v1.x)
  Release: v1.2.3
  -> tool.tar.gz (2.0 KB, matches the asset pattern tool-*.tar.gz)
` + "\n" + unchangedText,
			wantOut: unchangedText + "\n" + `  Pin level: major (within v1.x)
  Release: v1.2.3
  -> tool.tar.gz (2.0 KB, matches the asset pattern tool-*.tar.gz)
` + "\n" + unchangedText,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var out, errOut, terminal bytes.Buffer
			r := &reporter{out: io.MultiWriter(&out, &terminal), errOut: io.MultiWriter(&errOut, &terminal), dryRun: true, verbose: tt.verbose, words: upgradeWording, several: true}
			failed := toolOutcome(packages.Failed)
			failed.Release, failed.Skipped, failed.Err = release, tt.skipped, errors.New("boom")
			failure := append(stepsTo(release, "", tt.skipped), packages.Event{Kind: packages.EventFinished, Outcome: failed})
			for _, e := range slices.Concat(finished(unchanged), failure, finished(unchanged)) {
				r.event(e)
			}
			if terminal.String() != tt.want {
				t.Errorf("output =\n%s\nwant\n%s", terminal.String(), tt.want)
			}
			if out.String() != tt.wantOut || errOut.String() != failedText {
				t.Errorf("stdout =\n%s\nwant\n%s\nstderr = %q, want %q", out.String(), tt.wantOut, errOut.String(), failedText)
			}
		})
	}
}

// TestReporterNotesWhatKeepsBinariesFromBeingRunByName checks the notes on
// Binaries that are Shadowed or not on PATH: each Shadowed Binary gets one, and
// each directory that is not on PATH gets one however many Packages of the run
// are in it.
func TestReporterNotesWhatKeepsBinariesFromBeingRunByName(t *testing.T) {
	t.Parallel()

	upgraded := func(found lookup.Findings) packages.Event {
		o := toolOutcome(packages.Upgraded)
		o.Release, o.Lookup = &github.Release{TagName: "v2.0.0"}, found
		return packages.Event{Kind: packages.EventFinished, Outcome: o}
	}
	var out, errOut bytes.Buffer
	r := &reporter{out: &out, errOut: &errOut, words: upgradeWording, several: true}
	r.event(upgraded(lookup.Findings{
		Shadowed: []lookup.Shadowed{
			{Name: "bat", InstallPath: "/root/.local/bin/bat", By: "/usr/bin/bat"},
			{Name: "fd", InstallPath: "/root/.local/bin/fd.exe", By: "/usr/bin/fd.cmd"},
		},
		NotOnPath: []string{"/root/.local/bin/gh", "/root/.local/bin/ghx", "/opt/tools/fzf"},
	}))
	r.event(upgraded(lookup.Findings{
		Shadowed:  []lookup.Shadowed{{Name: "rg", InstallPath: "/root/.local/bin/rg", By: "/usr/bin/rg"}},
		NotOnPath: []string{"/root/.local/bin/jq", "/opt/more/yq"},
	}))

	want := `⚠️ Note: bat on your PATH is /usr/bin/bat, not /root/.local/bin/bat
⚠️ Note: fd on your PATH is /usr/bin/fd.cmd, not /root/.local/bin/fd.exe
⚠️ Note: /root/.local/bin is not on your PATH; add it to run what is installed there by name
⚠️ Note: /opt/tools is not on your PATH; add it to run what is installed there by name
⚠️ Note: rg on your PATH is /usr/bin/rg, not /root/.local/bin/rg
⚠️ Note: /opt/more is not on your PATH; add it to run what is installed there by name
`
	if got := errOut.String(); got != want {
		t.Errorf("stderr =\n%s\nwant\n%s", got, want)
	}
	if strings.Contains(out.String(), "Note:") {
		t.Errorf("stdout =\n%s\nwant no note", out.String())
	}
}

func TestReporterFinish(t *testing.T) {
	t.Parallel()

	upgraded := toolOutcome(packages.Upgraded)
	wouldUpgrade := toolOutcome(packages.WouldUpgrade)
	unchanged := toolOutcome(packages.Unchanged)
	missing := toolOutcome(packages.Unchanged)
	missing.Reason = packages.NoBinaryOnDisk
	failed := toolOutcome(packages.Failed)
	failed.Err = errors.New("boom")
	failedToo := failed
	failedToo.Repo, failedToo.Err = "other", errors.New("bang")
	installed := toolOutcome(packages.Installed)
	downloaded := toolOutcome(packages.Downloaded)

	tests := []struct {
		name     string
		outcomes []packages.Outcome
		// words, with several, word a run over several Packages.
		words   wording
		several bool
		json    bool
		wantOut string
		// wantErr is the message of the error the command ends with.
		wantErr string
	}{
		{name: "one Outcome", outcomes: []packages.Outcome{upgraded}},
		{name: "one failure is the command's error", outcomes: []packages.Outcome{failed}, wantErr: "boom"},
		{
			name:     "upgrade --all sums up",
			outcomes: []packages.Outcome{upgraded, unchanged, missing, upgraded},
			words:    upgradeWording, several: true,
			wantOut: "\n📊 Summary: 4 checked, 2 upgraded, 2 unchanged, 0 failed (1 unchanged with no Binary on disk)\n",
		},
		{
			name:     "upgrade --all dry run names every failure",
			outcomes: []packages.Outcome{wouldUpgrade, failed, unchanged, failedToo},
			words:    upgradeWording, several: true,
			wantOut: "\n📊 Summary: 4 checked, 1 would upgrade, 1 unchanged, 2 failed\n",
			wantErr: "upgrade --all completed with failures:\ncli/tool: boom\ncli/other: bang",
		},
		{
			name:     "install of several sums up and names every failure",
			outcomes: []packages.Outcome{installed, failed, installed, failedToo},
			words:    installWording, several: true,
			wantOut: "\n📊 Summary: 4 repositories, 2 installed, 2 failed\n",
			wantErr: "install completed with failures:\ncli/tool: boom\ncli/other: bang",
		},
		{
			name:     "download of several",
			outcomes: []packages.Outcome{downloaded, downloaded},
			words:    downloadWording, several: true,
			wantOut: "\n📊 Summary: 2 repositories, 2 downloaded, 0 failed\n",
		},
		{
			name:     "download of several that failed",
			outcomes: []packages.Outcome{failed, failedToo},
			words:    downloadWording, several: true,
			wantOut: "\n📊 Summary: 2 repositories, 0 downloaded, 2 failed\n",
			wantErr: "download completed with failures:\ncli/tool: boom\ncli/other: bang",
		},
		{name: "upgrade --all with an empty History", words: upgradeWording, several: true, wantOut: "⚪ No Packages in History.\n"},
		{name: "JSON with an empty History", words: upgradeWording, several: true, json: true, wantOut: "[]\n"},
		{
			name:     "JSON failure is rendered and is the command's error",
			outcomes: []packages.Outcome{failed},
			json:     true,
			wantOut: `[
  {
    "outcome": "failed",
    "host": "github.com",
    "owner": "cli",
    "repo": "tool",
    "label": "cli/tool",
    "from": "v1.0.0",
    "error": "boom"
  }
]
`,
			wantErr: "boom",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var out, errOut bytes.Buffer
			r := &reporter{out: &out, json: tt.json, errOut: &errOut, words: tt.words, several: tt.several}
			err := r.finish(tt.outcomes)
			if (err == nil) != (tt.wantErr == "") || (err != nil && err.Error() != tt.wantErr) {
				t.Errorf("finish() error = %v, want %q", err, tt.wantErr)
			}
			if out.String() != tt.wantOut || errOut.Len() != 0 {
				t.Errorf("stdout = %q, stderr = %q; want %q and nothing", out.String(), errOut.String(), tt.wantOut)
			}
		})
	}
}

// TestReporterJSON pins the JSON form of an Outcome, which install and
// upgrade share, byte for byte.
func TestReporterJSON(t *testing.T) {
	t.Parallel()

	installed := packages.Outcome{
		Kind:         packages.Installed,
		Host:         "github.com",
		Owner:        "cli",
		Repo:         "tool",
		From:         "v1.0.0",
		Release:      &github.Release{TagName: "v1.5.0", Name: "Tool 1.5"},
		RequestedTag: "1.5.0",
		Skipped:      &packages.Skipped{Tag: "v2.0.0", AgeDays: 1, CooldownDays: 10},
		Choice: &platform.Choice{
			Asset: github.Asset{Name: "tool_linux_amd64.tar.gz", DownloadURL: "https://example.invalid/tool.tar.gz", Size: 21, Digest: "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"},
			// A reinstall whose derived Asset pattern matched nothing.
			UnmatchedPattern: "tool_*_linux_x86_64.tar.gz",
		},
		DownloadPath: "/work/tool_linux_amd64.tar.gz",
		DownloadSize: 21,
		ExtractDir:   "/work/extracted",
		Binaries:     []history.Binary{{Name: "tool", InstalledAs: "tool2", InstallPath: "/bin/tool2"}},
		Untracked:    []string{"/bin/tool"},
		Lookup: lookup.Findings{
			Shadowed:  []lookup.Shadowed{{Name: "tool2", InstallPath: "/bin/tool2.exe", By: "/usr/bin/tool2.cmd"}},
			NotOnPath: []string{"/bin/toolctl", "/bin/toold"},
		},
	}
	unchanged := packages.Outcome{
		Kind: packages.Unchanged, Host: "acme.ghe.com", Owner: "cli", Repo: "tool", From: "v1.2.3",
		Reason: packages.BlockedByCooldown, BlockedByCooldown: 2, CooldownDays: 10,
	}
	upgraded := packages.Outcome{
		Kind: packages.Upgraded, Host: "github.com", Owner: "cli", Repo: "other", From: "v1.0.0",
		Release:         &github.Release{TagName: "v2.0.0"},
		Choice:          &platform.Choice{Asset: github.Asset{Name: "other_darwin_amd64", Size: 34}, Rosetta: true},
		DownloadRemoved: true,
	}

	var out bytes.Buffer
	r := &reporter{out: &out, json: true, errOut: &out, words: upgradeWording, several: true}
	// JSON is written once, at the end: events write nothing.
	r.event(packages.Event{Kind: packages.EventStarted, Host: "github.com", Owner: "cli", Repo: "tool"})
	r.event(packages.Event{Kind: packages.EventFinished, Outcome: installed})
	if out.Len() != 0 {
		t.Fatalf("events wrote %q, want nothing before the JSON", out.String())
	}
	if err := r.finish([]packages.Outcome{installed, unchanged, upgraded}); err != nil {
		t.Fatalf("finish() error: %v", err)
	}

	want := `[
  {
    "outcome": "installed",
    "host": "github.com",
    "owner": "cli",
    "repo": "tool",
    "label": "cli/tool",
    "from": "v1.0.0",
    "to": "v1.5.0",
    "releaseName": "Tool 1.5",
    "requestedTag": "1.5.0",
    "cooldown": {
      "days": 10,
      "skippedTag": "v2.0.0",
      "skippedAgeDays": 1
    },
    "asset": {
      "name": "tool_linux_amd64.tar.gz",
      "browser_download_url": "https://example.invalid/tool.tar.gz",
      "url": "",
      "size": 21,
      "content_type": "",
      "digest": "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
      "download_count": 0,
      "created_at": "0001-01-01T00:00:00Z",
      "updated_at": "0001-01-01T00:00:00Z"
    },
    "unmatchedAssetPattern": "tool_*_linux_x86_64.tar.gz",
    "downloadPath": "/work/tool_linux_amd64.tar.gz",
    "downloadSize": 21,
    "extractDir": "/work/extracted",
    "binaries": [
      {
        "name": "tool",
        "installedAs": "tool2",
        "installPath": "/bin/tool2"
      }
    ],
    "untracked": [
      "/bin/tool"
    ],
    "shadowed": [
      {
        "installPath": "/bin/tool2.exe",
        "by": "/usr/bin/tool2.cmd"
      }
    ],
    "notOnPath": [
      "/bin/toolctl",
      "/bin/toold"
    ]
  },
  {
    "outcome": "unchanged",
    "host": "acme.ghe.com",
    "owner": "cli",
    "repo": "tool",
    "label": "acme.ghe.com/cli/tool",
    "from": "v1.2.3",
    "reason": "blocked-by-cooldown",
    "blockedByCooldown": 2
  },
  {
    "outcome": "upgraded",
    "host": "github.com",
    "owner": "cli",
    "repo": "other",
    "label": "cli/other",
    "from": "v1.0.0",
    "to": "v2.0.0",
    "releaseName": "v2.0.0",
    "asset": {
      "name": "other_darwin_amd64",
      "browser_download_url": "",
      "url": "",
      "size": 34,
      "content_type": "",
      "download_count": 0,
      "created_at": "0001-01-01T00:00:00Z",
      "updated_at": "0001-01-01T00:00:00Z"
    },
    "rosetta": true,
    "downloadRemoved": true
  }
]
`
	if out.String() != want {
		t.Fatalf("JSON =\n%s\nwant\n%s", out.String(), want)
	}
}

// failingWriter fails every write.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestReporterReturnsTheFirstWriteError(t *testing.T) {
	t.Parallel()

	r := &reporter{out: failingWriter{}, errOut: failingWriter{}, words: upgradeWording, several: true}
	r.event(packages.Event{Kind: packages.EventStarted, Host: "github.com", Owner: "cli", Repo: "tool"})
	r.event(packages.Event{Kind: packages.EventFinished, Outcome: toolOutcome(packages.Unchanged)})
	if err := r.finish(nil); err == nil || err.Error() != "writing output: disk full" {
		t.Fatalf("finish() error = %v, want the write failure", err)
	}
}

// TestReporterNotesThatCannotBeWritten checks which notes end the command with
// an error, and cut its report short, when stderr cannot be written to.
func TestReporterNotesThatCannotBeWritten(t *testing.T) {
	t.Parallel()

	upgraded := toolOutcome(packages.Upgraded)
	upgraded.Release = &github.Release{TagName: "v2.0.0"}
	const upgradedText = "✅ Upgraded cli/tool from v1.0.0 to v2.0.0\n📰 Review the release notes: https://github.com/cli/tool/releases/tag/v2.0.0\n"

	tests := []struct {
		name string
		// note gives the Outcome what the note is on.
		note    func(o *packages.Outcome)
		wantOut string
		wantErr string
	}{
		{
			name: "what keeps Binaries from being run by name",
			note: func(o *packages.Outcome) {
				o.Lookup = lookup.Findings{
					Shadowed:  []lookup.Shadowed{{Name: "bat", InstallPath: "/root/.local/bin/bat", By: "/usr/bin/bat"}},
					NotOnPath: []string{"/root/.local/bin/fd"},
				}
			},
			wantOut: upgradedText + "\n📊 Summary: 1 checked, 1 upgraded, 0 unchanged, 0 failed\n",
		},
		{
			name:    "a Binary that is no longer tracked",
			note:    func(o *packages.Outcome) { o.Untracked = []string{"/bin/old"} },
			wantOut: upgradedText,
			wantErr: "writing output: disk full",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			o := upgraded
			tt.note(&o)
			var out bytes.Buffer
			r := &reporter{out: &out, errOut: failingWriter{}, words: upgradeWording, several: true}
			r.event(packages.Event{Kind: packages.EventFinished, Outcome: o})
			err := r.finish([]packages.Outcome{o})
			if (err == nil) != (tt.wantErr == "") || (err != nil && err.Error() != tt.wantErr) {
				t.Errorf("finish() error = %v, want %q", err, tt.wantErr)
			}
			if out.String() != tt.wantOut {
				t.Errorf("stdout = %q, want %q", out.String(), tt.wantOut)
			}
		})
	}
}
