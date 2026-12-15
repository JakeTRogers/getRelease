package cmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/lookup"
	"github.com/JakeTRogers/getRelease/v2/internal/packages"
)

// toolOutcome returns an Outcome of kind for cli/tool on github.com, at
// v1.0.0 before.
func toolOutcome(kind packages.Kind) packages.Outcome {
	return packages.Outcome{Kind: kind, Host: "github.com", Owner: "cli", Repo: "tool", From: "v1.0.0"}
}

func TestReporterWritesEachEventAsText(t *testing.T) {
	t.Parallel()

	release := &github.Release{TagName: "v1.2.3", Name: "Tool 1.2.3"}
	installed := toolOutcome(packages.Installed)
	installed.Release = release
	installed.Binaries = []history.Binary{{Name: "tool", InstalledAs: "tool", InstallPath: "/bin/tool"}, {Name: "toolctl", InstalledAs: "toolctl", InstallPath: "/bin/toolctl"}}
	installed.Untracked = []string{"/bin/old"}

	r := &reporter{out: &bytes.Buffer{}, errOut: &bytes.Buffer{}, heading: installHeading}
	for _, e := range []packages.Event{
		{Kind: packages.EventStarted, Host: "github.com", Owner: "cli", Repo: "tool", RequestedTag: "1.2.3"},
		{Kind: packages.EventPinLevel, PinLevel: history.PinMinor, PinRange: "within v1.2.x"},
		{Kind: packages.EventRelease, Release: release, RequestedTag: "1.2.3", Skipped: &packages.Skipped{Tag: "v1.3.0", AgeDays: 2, CooldownDays: 10}},
		{Kind: packages.EventAsset, Asset: github.Asset{Name: "tool.tar.gz", Size: 2048}, AssetChoice: packages.OnlyMatch},
		{Kind: packages.EventDownloading, Asset: github.Asset{Name: "tool.tar.gz"}},
		{Kind: packages.EventDownloaded, Path: "/work/tool.tar.gz", Size: 20},
		{Kind: packages.EventExtracted, Path: "/work/extracted"},
		{Kind: packages.EventInstalling, Binary: installed.Binaries[0]},
		{Kind: packages.EventRemoved, Path: "/work"},
		{Kind: packages.EventFinished, Outcome: installed},
	} {
		r.event(e)
	}

	wantOut := `Fetching 1.2.3 release for cli/tool...
  Pin level: minor (within v1.2.x)
  tag 1.2.3 not found, using v1.2.3
  release v1.3.0 is 2 day(s) old, cooldown is 10 days — falling back to v1.2.3
  Release: Tool 1.2.3 (v1.2.3)
  -> tool.tar.gz (2.0 KB, auto-selected, single match)
Downloading tool.tar.gz...
  Downloaded 20 B
  Extracted to /work/extracted
  Installing tool -> /bin/tool
  Removed download directory /work
Installed cli/tool v1.2.3 -> /bin/tool, /bin/toolctl
Review the release notes: https://github.com/cli/tool/releases/tag/v1.2.3
`
	wantErr := "⚠️ Note: /bin/old from the previous cli/tool install (v1.0.0) is no longer tracked; it was left in place\n"
	if got := r.out.(*bytes.Buffer).String(); got != wantOut {
		t.Errorf("stdout =\n%s\nwant\n%s", got, wantOut)
	}
	if got := r.errOut.(*bytes.Buffer).String(); got != wantErr {
		t.Errorf("stderr = %q, want %q", got, wantErr)
	}
	if err := r.finish([]packages.Outcome{installed}); err != nil {
		t.Errorf("finish() error = %v, want none", err)
	}
}

func TestReporterWritesEachOutcomeAsText(t *testing.T) {
	t.Parallel()

	release := &github.Release{TagName: "v2.0.0", HTMLURL: "https://acme.ghe.com/cli/tool/releases/v2"}
	with := func(o packages.Outcome, change func(*packages.Outcome)) packages.Outcome {
		change(&o)
		return o
	}
	tests := []struct {
		name    string
		outcome packages.Outcome
		all     bool
		wantOut string
		wantErr string
	}{
		{
			name: "upgraded",
			outcome: with(toolOutcome(packages.Upgraded), func(o *packages.Outcome) {
				o.Host, o.Release = "acme.ghe.com", release
			}),
			wantOut: "Upgraded acme.ghe.com/cli/tool from v1.0.0 to v2.0.0\nReview the release notes: https://acme.ghe.com/cli/tool/releases/v2\n",
		},
		{
			name: "downloaded",
			outcome: with(toolOutcome(packages.Downloaded), func(o *packages.Outcome) {
				o.Release, o.DownloadPath = release, "/work/tool.tar.gz"
			}),
			wantOut: "Downloaded to /work/tool.tar.gz\n",
		},
		{
			name: "would upgrade",
			outcome: with(toolOutcome(packages.WouldUpgrade), func(o *packages.Outcome) {
				o.Release, o.Asset = &github.Release{TagName: "v2.0.0"}, &github.Asset{DownloadURL: "https://example.invalid/tool"}
			}),
			wantOut: "Would upgrade cli/tool from v1.0.0 to v2.0.0\nDownload URL: https://example.invalid/tool\nReview the release notes: https://github.com/cli/tool/releases/tag/v2.0.0\n",
		},
		{
			name:    "unchanged, already newest",
			outcome: with(toolOutcome(packages.Unchanged), func(o *packages.Outcome) { o.Reason = packages.AlreadyNewest }),
			wantOut: "Already at the latest release (v1.0.0)\n",
		},
		{
			name: "unchanged, would downgrade",
			outcome: with(toolOutcome(packages.Unchanged), func(o *packages.Outcome) {
				o.Reason, o.Latest = packages.WouldDowngrade, "v0.9.0"
			}),
			wantOut: "Installed v1.0.0 is newer than the latest release (v0.9.0); not downgrading\n",
		},
		{
			name: "unchanged, blocked by the Cooldown",
			outcome: with(toolOutcome(packages.Unchanged), func(o *packages.Outcome) {
				o.Reason, o.BlockedByCooldown, o.CooldownDays = packages.BlockedByCooldown, 2, 10
			}),
			wantOut: "Staying at v1.0.0: 2 newer release(s) inside the 10-day cooldown\n",
		},
		{
			name:    "unchanged, pinned",
			outcome: with(toolOutcome(packages.Unchanged), func(o *packages.Outcome) { o.Reason = packages.Pinned }),
			wantOut: "Staying at v1.0.0: nothing newer within the Pin level\n",
		},
		{
			name:    "unchanged, for a reason no message names",
			outcome: with(toolOutcome(packages.Unchanged), func(o *packages.Outcome) { o.Reason = "held-back" }),
			wantOut: "Staying at v1.0.0\n",
		},
		{
			name:    "unchanged, no Binary on disk",
			outcome: with(toolOutcome(packages.Unchanged), func(o *packages.Outcome) { o.Reason = packages.NoBinaryOnDisk }),
			all:     true,
			wantOut: "No Binary on disk; run getRelease cli/tool to install it again\n\n",
		},
		{
			name:    "unchanged, no Binary on disk, on another Host",
			outcome: with(toolOutcome(packages.Unchanged), func(o *packages.Outcome) { o.Host, o.Reason = "acme.ghe.com", packages.NoBinaryOnDisk }),
			all:     true,
			wantOut: "No Binary on disk; run getRelease acme.ghe.com/cli/tool to install it again\n\n",
		},
		{
			name:    "failed alone is left to the command's error",
			outcome: with(toolOutcome(packages.Failed), func(o *packages.Outcome) { o.Err = errors.New("boom") }),
		},
		{
			name:    "failed among all Packages is reported as it happens",
			outcome: with(toolOutcome(packages.Failed), func(o *packages.Outcome) { o.Err = errors.New("boom") }),
			all:     true,
			wantOut: "\n",
			wantErr: "Failed upgrading cli/tool: boom\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var out, errOut bytes.Buffer
			r := &reporter{out: &out, errOut: &errOut, heading: upgradeHeading, all: tt.all}
			r.event(packages.Event{Kind: packages.EventFinished, Outcome: tt.outcome})
			if out.String() != tt.wantOut || errOut.String() != tt.wantErr {
				t.Fatalf("stdout = %q, stderr = %q; want %q, %q", out.String(), errOut.String(), tt.wantOut, tt.wantErr)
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
	r := &reporter{out: &out, errOut: &errOut, heading: upgradeHeading, all: true}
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

	tests := []struct {
		name     string
		outcomes []packages.Outcome
		all      bool
		json     bool
		wantOut  string
		// wantErr is the message of the error the command ends with.
		wantErr string
	}{
		{name: "one Outcome", outcomes: []packages.Outcome{upgraded}},
		{name: "one failure is the command's error", outcomes: []packages.Outcome{failed}, wantErr: "boom"},
		{
			name:     "upgrade --all sums up",
			outcomes: []packages.Outcome{upgraded, unchanged, missing, upgraded},
			all:      true,
			wantOut:  "Summary: 4 checked, 2 upgraded, 2 unchanged, 0 failed (1 unchanged with no Binary on disk)\n",
		},
		{
			name:     "upgrade --all dry run names every failure",
			outcomes: []packages.Outcome{wouldUpgrade, failed, unchanged, failedToo},
			all:      true,
			wantOut:  "Summary: 4 checked, 1 would upgrade, 1 unchanged, 2 failed\n",
			wantErr:  "upgrade --all completed with failures:\ncli/tool: boom\ncli/other: bang",
		},
		{name: "upgrade --all with an empty History", all: true, wantOut: "No Packages in History.\n"},
		{name: "JSON with an empty History", all: true, json: true, wantOut: "[]\n"},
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
			r := &reporter{out: &out, json: tt.json, errOut: &errOut, heading: upgradeHeading, all: tt.all}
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
		Asset:        &github.Asset{Name: "tool_linux_amd64.tar.gz", DownloadURL: "https://example.invalid/tool.tar.gz", Size: 21},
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
		DownloadRemoved: true,
	}

	var out bytes.Buffer
	r := &reporter{out: &out, json: true, errOut: &out, all: true, heading: upgradeHeading}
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
      "download_count": 0,
      "created_at": "0001-01-01T00:00:00Z",
      "updated_at": "0001-01-01T00:00:00Z"
    },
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

	r := &reporter{out: failingWriter{}, errOut: failingWriter{}, heading: upgradeHeading, all: true}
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
	const upgradedText = "Upgraded cli/tool from v1.0.0 to v2.0.0\nReview the release notes: https://github.com/cli/tool/releases/tag/v2.0.0\n"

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
			wantOut: upgradedText + "\nSummary: 1 checked, 1 upgraded, 0 unchanged, 0 failed\n",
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
			r := &reporter{out: &out, errOut: failingWriter{}, heading: upgradeHeading, all: true}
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
