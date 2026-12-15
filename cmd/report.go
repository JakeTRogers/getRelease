package cmd

import (
	"cmp"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/packages"
)

// reporter renders Installs and Upgrades in the format a command was asked
// for. Text is written while they happen, an Event at a time; JSON is
// written once, from the Outcomes, when the run is over. Both come from what
// the packages module reports, so they cannot disagree.
type reporter struct {
	liveReport
	// errOut is where failures and notes go.
	errOut io.Writer
	// heading returns the line that opens the Install or Upgrade e starts.
	heading func(e packages.Event) string
	// all is set by upgrade --all: Packages are separated by a blank line and
	// summed up at the end, and a failed one is reported as it happens, since
	// the run goes on to the next.
	all bool
	// lookupNotes words what keeps Binaries from being run by name.
	lookupNotes lookupNotes
}

// newReporter returns a reporter writing to cmd's output in format.
func newReporter(cmd *cobra.Command, format string, heading func(packages.Event) string) *reporter {
	return &reporter{
		out:     cmd.OutOrStdout(),
		json:    format == formatJSON,
		errOut:  cmd.ErrOrStderr(),
		heading: heading,
	}
}

// installHeading opens an Install.
func installHeading(e packages.Event) string {
	return fmt.Sprintf("Fetching %s release for %s...", cmp.Or(e.RequestedTag, "latest"), e.Label())
}

// upgradeHeading opens an Upgrade.
func upgradeHeading(e packages.Event) string {
	return "==> " + e.Label()
}

// assetChoiceNotes says why each way of choosing picked the Asset.
var assetChoiceNotes = map[packages.AssetChoice]string{
	packages.OnlyMatch: "auto-selected, single match",
	packages.Preferred: "auto-selected, preferred match",
	packages.Recorded:  "same asset as the installed release",
	packages.Prompted:  "selected",
}

// event writes e as text. Use it as packages.Deps.Events.
func (r *reporter) event(e packages.Event) {
	if r.json {
		return
	}
	switch e.Kind {
	case packages.EventStarted:
		r.print(r.out, r.heading(e))
	case packages.EventPinLevel:
		r.print(r.out, "  Pin level: "+pinLevelSummary(e.PinLevel, e.PinRange))
	case packages.EventRelease:
		if e.RequestedTag != "" && e.Release.TagName != e.RequestedTag {
			r.print(r.out, fmt.Sprintf("  tag %s not found, using %s", e.RequestedTag, e.Release.TagName))
		}
		if s := e.Skipped; s != nil {
			r.print(r.out, fmt.Sprintf("  release %s is %d day(s) old, cooldown is %d days — falling back to %s", s.Tag, s.AgeDays, s.CooldownDays, e.Release.TagName))
		}
		r.print(r.out, fmt.Sprintf("  Release: %s (%s)", e.Release.DisplayName(), e.Release.TagName))
	case packages.EventAsset:
		r.print(r.out, fmt.Sprintf("  -> %s (%s, %s)", e.Asset.Name, formatBytes(e.Asset.Size), assetChoiceNotes[e.AssetChoice]))
	case packages.EventDownloading:
		r.print(r.out, fmt.Sprintf("Downloading %s...", e.Asset.Name))
	case packages.EventDownloaded:
		r.print(r.out, "  Downloaded "+formatBytes(e.Size))
	case packages.EventExtracted:
		r.print(r.out, "  Extracted to "+e.Path)
	case packages.EventInstalling:
		r.print(r.out, fmt.Sprintf("  Installing %s -> %s", e.Binary.Name, e.Binary.InstallPath))
	case packages.EventRemoved:
		r.print(r.out, "  Removed download directory "+e.Path)
	case packages.EventFinished:
		r.outcome(e.Outcome)
		if r.all {
			r.print(r.out, "")
		}
	}
}

// outcome writes what an Install or Upgrade did.
func (r *reporter) outcome(o packages.Outcome) {
	notes := "Review the release notes: " + githubReleasePageURL(o.Host, o.Owner, o.Repo, o.Release)
	switch o.Kind {
	case packages.Installed:
		paths := make([]string, len(o.Binaries))
		for i, bin := range o.Binaries {
			paths[i] = bin.InstallPath
		}
		r.print(r.out, fmt.Sprintf("Installed %s %s -> %s", o.Label(), o.Release.TagName, strings.Join(paths, ", ")), notes)
	case packages.Upgraded:
		r.print(r.out, fmt.Sprintf("Upgraded %s from %s to %s", o.Label(), o.From, o.Release.TagName), notes)
	case packages.Downloaded:
		r.print(r.out, "Downloaded to "+o.DownloadPath)
	case packages.WouldUpgrade:
		r.print(r.out, fmt.Sprintf("Would upgrade %s from %s to %s", o.Label(), o.From, o.Release.TagName), "Download URL: "+o.Asset.DownloadURL, notes)
	case packages.Unchanged:
		r.print(r.out, unchangedMessage(o))
	case packages.Failed:
		// The one failure of a single Install or Upgrade is the command's
		// error, which Execute prints.
		if r.all {
			r.print(r.errOut, fmt.Sprintf("Failed upgrading %s: %v", o.Label(), o.Err))
		}
	}
	for _, path := range o.Untracked {
		r.print(r.errOut, fmt.Sprintf("Note: %s from the previous %s install (%s) is no longer tracked; it was left in place", path, o.Label(), o.From))
	}
	r.lookupNotes.write(r.errOut, o.Lookup)
}

// unchangedMessage says why an Upgrade left o's Package at its Release. A
// Reason it has no message for is not explained as another one.
func unchangedMessage(o packages.Outcome) string {
	switch o.Reason {
	case packages.AlreadyNewest:
		return fmt.Sprintf("Already at the latest release (%s)", o.From)
	case packages.WouldDowngrade:
		return fmt.Sprintf("Installed %s is newer than the latest release (%s); not downgrading", o.From, o.Latest)
	case packages.BlockedByCooldown:
		return fmt.Sprintf("Staying at %s: %d newer release(s) inside the %d-day cooldown", o.From, o.BlockedByCooldown, o.CooldownDays)
	case packages.NoBinaryOnDisk:
		return fmt.Sprintf("No Binary on disk; run getRelease %s to install it again", o.Label())
	case packages.Pinned:
		return fmt.Sprintf("Staying at %s: nothing newer within the Pin level", o.From)
	default:
		return "Staying at " + o.From
	}
}

// print writes each line to w, keeping the first error.
func (r *reporter) print(w io.Writer, lines ...string) {
	for _, line := range lines {
		r.printfTo(w, "%s\n", line)
	}
}

// finish ends the report of a run that produced outcomes: it writes them as
// a JSON array, or sums up upgrade --all as text. It returns the error the
// command ends with: the first error writing any of the report but the
// lookupNotes, or else the failure among outcomes.
func (r *reporter) finish(outcomes []packages.Outcome) error {
	views := make([]outcomeJSON, len(outcomes))
	for i, o := range outcomes {
		views[i] = newOutcomeJSON(o)
	}
	err := r.liveReport.finish(views, func() {
		if r.all {
			r.print(r.out, summary(outcomes))
		}
	})
	if err != nil {
		return err
	}
	return failure(outcomes, r.all)
}

// summary counts the Outcomes of upgrade --all by kind.
func summary(outcomes []packages.Outcome) string {
	if len(outcomes) == 0 {
		return "No Packages in History."
	}
	counts := map[packages.Kind]int{}
	missing := 0
	for _, o := range outcomes {
		counts[o.Kind]++
		if o.Reason == packages.NoBinaryOnDisk {
			missing++
		}
	}
	// A run is a dry run or not, so only one of the two is ever counted.
	changed, action := counts[packages.Upgraded], "upgraded"
	if n := counts[packages.WouldUpgrade]; n > 0 {
		changed, action = n, "would upgrade"
	}
	line := fmt.Sprintf("Summary: %d checked, %d %s, %d unchanged, %d failed", len(outcomes), changed, action, counts[packages.Unchanged], counts[packages.Failed])
	if missing > 0 {
		line += fmt.Sprintf(" (%d unchanged with no Binary on disk)", missing)
	}
	return line
}

// failure returns the error a command ends with when an Outcome is failed,
// so that it exits with status 1: the failure itself for one Install or
// Upgrade, and for upgrade --all one error naming each Package that failed.
func failure(outcomes []packages.Outcome, all bool) error {
	var failures []string
	for _, o := range outcomes {
		if o.Kind != packages.Failed {
			continue
		}
		if !all {
			return o.Err
		}
		failures = append(failures, fmt.Sprintf("%s: %v", o.Label(), o.Err))
	}
	if len(failures) == 0 {
		return nil
	}
	return fmt.Errorf("upgrade --all completed with failures:\n%s", strings.Join(failures, "\n"))
}

// outcomeJSON is the JSON form of an Outcome: one element of the array that
// install and upgrade print with --format json.
type outcomeJSON struct {
	Outcome string `json:"outcome"`
	Host    string `json:"host"`
	Owner   string `json:"owner"`
	Repo    string `json:"repo"`
	Label   string `json:"label"`
	// From is the Release the Package was at before.
	From string `json:"from,omitempty"`
	// To is the Release installed, upgraded to, downloaded, or that a dry
	// run would upgrade to.
	To           string `json:"to,omitempty"`
	ReleaseName  string `json:"releaseName,omitempty"`
	RequestedTag string `json:"requestedTag,omitempty"`
	// Reason says why an unchanged Package was not upgraded.
	Reason string `json:"reason,omitempty"`
	// BlockedByCooldown counts, when Reason is blocked-by-cooldown, the
	// Releases the Cooldown kept out.
	BlockedByCooldown int `json:"blockedByCooldown,omitempty"`
	// Error is why the Install or Upgrade failed.
	Error string `json:"error,omitempty"`
	// Cooldown is set when a Fallback release replaced a Release inside the
	// Cooldown.
	Cooldown        *cooldownJSON    `json:"cooldown,omitempty"`
	Asset           *github.Asset    `json:"asset,omitempty"`
	DownloadPath    string           `json:"downloadPath,omitempty"`
	DownloadSize    int64            `json:"downloadSize,omitempty"`
	ExtractDir      string           `json:"extractDir,omitempty"`
	DownloadRemoved bool             `json:"downloadRemoved,omitempty"`
	Binaries        []history.Binary `json:"binaries,omitempty"`
	Untracked       []string         `json:"untracked,omitempty"`
	lookupJSON
}

// cooldownJSON is the too-young Release a Fallback release replaced.
type cooldownJSON struct {
	Days           int    `json:"days"`
	SkippedTag     string `json:"skippedTag"`
	SkippedAgeDays int    `json:"skippedAgeDays"`
}

// newOutcomeJSON returns the JSON form of o.
func newOutcomeJSON(o packages.Outcome) outcomeJSON {
	view := outcomeJSON{
		Outcome:           string(o.Kind),
		Host:              o.Host,
		Owner:             o.Owner,
		Repo:              o.Repo,
		Label:             o.Label(),
		From:              o.From,
		RequestedTag:      o.RequestedTag,
		Reason:            string(o.Reason),
		BlockedByCooldown: o.BlockedByCooldown,
		Asset:             o.Asset,
		DownloadPath:      o.DownloadPath,
		DownloadSize:      o.DownloadSize,
		ExtractDir:        o.ExtractDir,
		DownloadRemoved:   o.DownloadRemoved,
		Binaries:          o.Binaries,
		Untracked:         o.Untracked,
		lookupJSON:        newLookupJSON(o.Lookup),
	}
	if o.Release != nil {
		view.To, view.ReleaseName = o.Release.TagName, o.Release.DisplayName()
	}
	if o.Err != nil {
		view.Error = o.Err.Error()
	}
	if s := o.Skipped; s != nil {
		view.Cooldown = &cooldownJSON{Days: s.CooldownDays, SkippedTag: s.Tag, SkippedAgeDays: s.AgeDays}
	}
	return view
}
