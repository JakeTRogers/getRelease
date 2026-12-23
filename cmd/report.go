package cmd

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/packages"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
	"github.com/JakeTRogers/getRelease/v2/internal/status"
)

// reporter renders Installs and Upgrades in the format a command was asked
// for. Text is written while they happen, an Event at a time; JSON is
// written once, from the Outcomes, when the run is over. Both come from what
// the packages module reports, so they cannot disagree.
type reporter struct {
	liveReport
	// errOut is where failures and notes go.
	errOut io.Writer
	// words word what the command does to each Package.
	words wording
	// dryRun leaves the opening line out, since a dry run starts nothing.
	dryRun bool
	// verbose adds the details of each step.
	verbose bool
	// several is set for a run over several Packages, as upgrade --all and an
	// install of several repositories are: Packages are set apart and summed
	// up at the end, and a failed one is reported as it happens, since the run
	// goes on to the next.
	several bool
	// lookupNotes words what keeps Binaries from being run by name.
	lookupNotes lookupNotes

	// headed is set once the current Package has a headline.
	headed bool
	// waiting holds the lines about the current Package that go under its first
	// headline, until it has one.
	waiting []string
	// last is how much the last Package with a headline takes.
	last extent
}

// extent is how many lines a Package takes.
type extent int

const (
	noLine extent = iota
	oneLine
	severalLines
)

// newReporter returns a reporter writing to cmd's output in format, with
// words for what the command does to each Package.
func newReporter(cmd *cobra.Command, format string, words wording) *reporter {
	return &reporter{
		out:     cmd.OutOrStdout(),
		json:    format == formatJSON,
		errOut:  cmd.ErrOrStderr(),
		words:   words,
		verbose: verbosity(cmd) >= verboseSteps,
	}
}

// wording words what a command does to each Package: install, download or
// upgrade it.
type wording struct {
	// opening words the line that opens the Install or Upgrade of the
	// repository label to the Release tagged tag.
	opening func(label, tag string) string
	// doing names what the command does to a Package in the line about one
	// that failed in a run over several, as in "Failed upgrading cli/tool".
	doing string
	// summary sums up the Outcomes of a run over several Packages.
	summary func(outcomes []packages.Outcome) string
	// failures heads the error that a run over several Packages ends with when
	// any failed, above the line that names each one.
	failures string
}

var (
	// installWording words an install, and downloadWording one with
	// --download-only.
	installWording = wording{
		opening:  func(label, tag string) string { return "Installing " + label + " " + tag },
		doing:    "installing",
		summary:  installSummary("installed"),
		failures: "install completed with failures",
	}
	downloadWording = wording{
		opening:  func(label, tag string) string { return "Downloading " + label + " " + tag },
		doing:    "downloading",
		summary:  installSummary("downloaded"),
		failures: "download completed with failures",
	}
	// upgradeWording words an upgrade.
	upgradeWording = wording{
		opening:  func(label, tag string) string { return "Upgrading " + label + " to " + tag },
		doing:    "upgrading",
		summary:  upgradeSummary,
		failures: "upgrade --all completed with failures",
	}
)

// assetChoiceNotes says why each way of choosing picked the Asset. The note
// for PatternMatch is followed by the Asset pattern.
var assetChoiceNotes = map[platform.HowChosen]string{
	platform.OnlyMatch:    "auto-selected, single match",
	platform.Preferred:    "auto-selected, preferred match",
	platform.PatternMatch: "matches the asset pattern",
	platform.Prompted:     "selected",
}

// event writes e as text. Use it as packages.Deps.Events.
func (r *reporter) event(e packages.Event) {
	if r.json {
		return
	}
	switch e.Kind {
	case packages.EventStarted:
		// Nothing is written yet: a Package that turns out to be unchanged
		// gets one line, which says so.
		r.headed, r.waiting = false, nil
	case packages.EventPinLevel:
		r.detail("Pin level: %s", pinLevelSummary(e.PinLevel, e.PinRange))
	case packages.EventRelease:
		if !r.dryRun {
			r.headline(r.out, severalLines, status.Started, "%s", r.words.opening(e.Label(), e.Release.TagName))
		}
		if e.RequestedTag != "" && e.Release.TagName != e.RequestedTag {
			r.detail("tag %s not found, using %s", e.RequestedTag, e.Release.TagName)
		}
		if s := e.Skipped; s != nil {
			r.under(statusLine(r.out, status.Cooldown, "Release %s is %d day(s) old, cooldown is %d days — falling back to %s", s.Tag, s.AgeDays, s.CooldownDays, e.Release.TagName))
		}
		r.detail("Release: %s", releaseSummary(e.Release))
	case packages.EventAsset:
		c := e.Choice
		note := assetChoiceNotes[c.How]
		if c.How == platform.PatternMatch {
			note += " " + c.Pattern
		}
		r.detail("-> %s (%s, %s)", c.Asset.Name, formatBytes(c.Asset.Size), note)
		if c.Rosetta {
			r.under(statusLine(r.out, status.Warning, "No asset for darwin/arm64 — taking %s, built for amd64, to run under Rosetta 2", c.Asset.Name))
		}
	case packages.EventDownloading:
		r.step("Downloading %s...", e.Asset.Name)
	case packages.EventDownloaded:
		r.detail("Downloaded %s", formatBytes(e.Size))
		if e.Unchecked {
			r.detail("%s has no Digest, so the download was not checked", e.Asset.Name)
		}
	case packages.EventExtracted:
		r.detail("Extracted to %s", e.Path)
	case packages.EventInstalling:
		r.step("Installing %s -> %s", e.Binary.Name, e.Binary.InstallPath)
	case packages.EventRemoved:
		r.detail("Removed download directory %s", e.Path)
	case packages.EventFinished:
		r.outcome(e.Outcome)
	}
}

// headline writes to w a status line that says what starts for the current
// Package, or what came of it. The first about a Package heads the rest: the
// lines that waited go under it, and a blank line before it sets a Package of
// a run over several that takes several lines apart from its neighbors. lines is
// how many the Package takes, apart from any that waited and from line breaks
// in the text itself: an error can quote an HTTP response body, which may also
// end in a newline that is not worth a blank line.
func (r *reporter) headline(w io.Writer, lines extent, marker status.Marker, format string, args ...any) {
	text := strings.TrimRight(fmt.Sprintf(format, args...), "\r\n")
	if !r.headed {
		if len(r.waiting) > 0 || strings.Contains(text, "\n") {
			lines = severalLines
		}
		if r.several && r.last != noLine && max(r.last, lines) == severalLines {
			r.line(r.out, "")
		}
		r.headed, r.last = true, lines
	}
	r.statusTo(w, marker, "%s", text)
	r.writeWaiting()
}

// under writes text as a line under the current Package's first headline, or
// has it wait until there is one.
func (r *reporter) under(text string) {
	if !r.headed {
		r.waiting = append(r.waiting, text)
		return
	}
	r.line(r.out, text)
}

// writeWaiting writes the lines that waited.
func (r *reporter) writeWaiting() {
	for _, text := range r.waiting {
		r.line(r.out, text)
	}
	r.waiting = nil
}

// step writes a line about one step of an Install or Upgrade, plain and
// indented.
func (r *reporter) step(format string, args ...any) {
	r.under("  " + fmt.Sprintf(format, args...))
}

// detail writes a step line that only -v prints.
func (r *reporter) detail(format string, args ...any) {
	if r.verbose {
		r.step(format, args...)
	}
}

// releaseSummary names rel by its tag, and by its own name when that is
// different.
func releaseSummary(rel *github.Release) string {
	if name := rel.DisplayName(); name != rel.TagName {
		return fmt.Sprintf("%s (%s)", name, rel.TagName)
	}
	return rel.TagName
}

// outcome writes what an Install or Upgrade did.
func (r *reporter) outcome(o packages.Outcome) {
	switch o.Kind {
	case packages.Installed:
		paths := make([]string, len(o.Binaries))
		for i, bin := range o.Binaries {
			paths[i] = bin.InstallPath
		}
		r.headline(r.out, severalLines, status.Installed, "Installed %s %s -> %s", o.Label(), o.Release.TagName, strings.Join(paths, ", "))
		r.releaseNotes(o)
	case packages.Upgraded:
		r.headline(r.out, severalLines, status.Upgraded, "Upgraded %s from %s to %s", o.Label(), o.From, o.Release.TagName)
		r.releaseNotes(o)
	case packages.Downloaded:
		r.headline(r.out, severalLines, status.Downloaded, "Downloaded to %s", o.DownloadPath)
	case packages.WouldUpgrade:
		r.headline(r.out, severalLines, status.DryRun, "Would upgrade %s from %s to %s", o.Label(), o.From, o.Release.TagName)
		r.detail("Download URL: %s", o.Choice.Asset.DownloadURL)
		r.releaseNotes(o)
	case packages.Unchanged:
		r.waiting = nil
		marker, why := unchangedMessage(o)
		r.headline(r.out, oneLine, marker, "%s: %s", o.Label(), why)
	case packages.Failed:
		if o.DownloadPath != "" {
			r.step("The download was kept in %s", filepath.Dir(o.DownloadPath))
		}
		if o.Release == nil {
			r.waiting = nil
		}
		// The one failure of a single Install or Upgrade is the command's
		// error, which Execute prints after the lines that waited.
		if r.several {
			r.headline(r.errOut, oneLine, status.Failed, "Failed %s %s: %v", r.words.doing, o.Label(), o.Err)
		}
		r.writeWaiting()
	}
	if c := o.Choice; c != nil && c.UnmatchedPattern != "" {
		r.statusTo(r.errOut, status.Warning, "Note: the asset pattern %s no longer matches the asset picked from %s %s: %s", c.UnmatchedPattern, o.Label(), o.Release.TagName, c.Asset.Name)
	}
	for _, path := range o.Untracked {
		r.statusTo(r.errOut, status.Warning, "Note: %s from the previous %s install (%s) is no longer tracked; it was left in place", path, o.Label(), o.From)
	}
	r.lookupNotes.write(r.errOut, o.Lookup)
}

// releaseNotes writes where to read about o's Release.
func (r *reporter) releaseNotes(o packages.Outcome) {
	r.under(statusLine(r.out, status.ReleaseNotes, "Review the release notes: %s", githubReleasePageURL(o.Host, o.Owner, o.Repo, o.Release)))
}

// unchangedMessage says why an Upgrade left o's Package at its Release, and
// with which Marker. A Reason it has no message for is not explained as
// another one.
func unchangedMessage(o packages.Outcome) (status.Marker, string) {
	switch o.Reason {
	case packages.AlreadyNewest:
		return status.Settled, fmt.Sprintf("already at the latest release (%s)", o.From)
	case packages.WouldDowngrade:
		return status.Settled, fmt.Sprintf("%s is newer than the latest release (%s), not downgrading", o.From, o.Latest)
	case packages.BlockedByCooldown:
		newer := "newer releases"
		if o.BlockedByCooldown == 1 {
			newer = "newer release"
		}
		return status.Cooldown, fmt.Sprintf("staying at %s, %d %s inside the %d-day cooldown", o.From, o.BlockedByCooldown, newer, o.CooldownDays)
	case packages.NoBinaryOnDisk:
		return status.Warning, fmt.Sprintf("no Binary on disk; run getRelease %s to install it again", o.Label())
	case packages.Pinned:
		return status.HeldByPin, fmt.Sprintf("staying at %s, nothing newer within the Pin level", o.From)
	default:
		return status.Skipped, "staying at " + o.From
	}
}

// finish ends the report of a run that produced outcomes: it writes them as
// a JSON array, or sums up a run over several Packages as text. It returns
// the error the command ends with: the first error writing any of the report
// but the lookupNotes, or else the failure among outcomes.
func (r *reporter) finish(outcomes []packages.Outcome) error {
	views := make([]outcomeJSON, len(outcomes))
	for i, o := range outcomes {
		views[i] = newOutcomeJSON(o)
	}
	err := r.liveReport.finish(views, func() {
		switch {
		case !r.several:
		case len(outcomes) == 0:
			r.status(status.Skipped, "No Packages in History.")
		default:
			r.line(r.out, "")
			r.status(status.Summary, "%s", r.words.summary(outcomes))
		}
	})
	if err != nil {
		return err
	}
	return r.failure(outcomes)
}

// installSummary returns how an install of several repositories is summed
// up. done says what came of each that did not fail: installed, or downloaded.
func installSummary(done string) func([]packages.Outcome) string {
	return func(outcomes []packages.Outcome) string {
		failed := 0
		for _, o := range outcomes {
			if o.Kind == packages.Failed {
				failed++
			}
		}
		return fmt.Sprintf("Summary: %d repositories, %d %s, %d failed", len(outcomes), len(outcomes)-failed, done, failed)
	}
}

// upgradeSummary counts the Outcomes of upgrade --all by kind.
func upgradeSummary(outcomes []packages.Outcome) string {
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
// Upgrade, and for a run over several Packages, one error naming each Package
// that failed.
func (r *reporter) failure(outcomes []packages.Outcome) error {
	var failures []string
	for _, o := range outcomes {
		if o.Kind != packages.Failed {
			continue
		}
		if !r.several {
			return o.Err
		}
		failures = append(failures, fmt.Sprintf("%s: %v", o.Label(), o.Err))
	}
	if len(failures) == 0 {
		return nil
	}
	return fmt.Errorf("%s:\n%s", r.words.failures, strings.Join(failures, "\n"))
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
	Cooldown *cooldownJSON `json:"cooldown,omitempty"`
	Asset    *github.Asset `json:"asset,omitempty"`
	// Rosetta is set when Asset is built for amd64 and runs under Rosetta 2
	// on a Mac with Apple silicon.
	Rosetta bool `json:"rosetta,omitempty"`
	// UnmatchedAssetPattern is the Package's derived Asset pattern when it
	// does not match Asset, which was picked as for a new install.
	UnmatchedAssetPattern string           `json:"unmatchedAssetPattern,omitempty"`
	DownloadPath          string           `json:"downloadPath,omitempty"`
	DownloadSize          int64            `json:"downloadSize,omitempty"`
	ExtractDir            string           `json:"extractDir,omitempty"`
	DownloadRemoved       bool             `json:"downloadRemoved,omitempty"`
	Binaries              []history.Binary `json:"binaries,omitempty"`
	Untracked             []string         `json:"untracked,omitempty"`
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
	if c := o.Choice; c != nil {
		view.Asset, view.Rosetta, view.UnmatchedAssetPattern = &c.Asset, c.Rosetta, c.UnmatchedPattern
	}
	return view
}
