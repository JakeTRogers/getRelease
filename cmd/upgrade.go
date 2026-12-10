package cmd

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/config"
	"github.com/JakeTRogers/getRelease/internal/history"
	"github.com/JakeTRogers/getRelease/internal/pipeline"
	"github.com/JakeTRogers/getRelease/internal/resolve"
	"github.com/JakeTRogers/getRelease/internal/selector"
	"github.com/JakeTRogers/getRelease/internal/semver"
)

var upgradeCmd = &cobra.Command{
	Use:   "upgrade [<target> | --owner <owner> --repo <repo> [--host <host>] | --all]",
	Short: "Upgrade a previously installed binary",
	Long: `Upgrade a previously installed Package using install history, or use --all to upgrade every installed Package still present on disk.

The target is an installed binary name, owner/repo, or host/owner/repo; --owner and --repo, with --host when needed, select it instead. When the same owner/repo is installed from several hosts, name its host.`,
	Args: validateUpgradeArgs,
	RunE: runUpgrade,
}

func init() {
	addUpgradeFlags(upgradeCmd)
	upgradeCmd.ValidArgsFunction = completeInstalledUpgradeTargets
	rootCmd.AddCommand(upgradeCmd)
}

// addUpgradeFlags registers the upgrade command's flags on cmd.
func addUpgradeFlags(cmd *cobra.Command) {
	addTargetFlags(cmd)
	cmd.Flags().Bool("all", false, "upgrade all installed packages still present on disk")
	cmd.Flags().Bool("dry-run", false, "show what would be upgraded")
	addCooldownFlag(cmd)
	addFormatFlag(cmd, outputFormats)
}

func validateUpgradeArgs(cmd *cobra.Command, args []string) error {
	upgradeAll, _ := cmd.Flags().GetBool("all")
	if !upgradeAll {
		return validateTargetArgs(cmd, args)
	}

	if len(args) != 0 {
		return errors.New("--all does not take a target argument")
	}
	for _, flag := range []string{"owner", "repo", "host"} {
		if value, _ := cmd.Flags().GetString(flag); value != "" {
			return errors.New("--all cannot be combined with --owner, --repo or --host")
		}
	}
	return nil
}

func runUpgrade(cmd *cobra.Command, args []string) error {
	upgradeAll, _ := cmd.Flags().GetBool("all")
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	format, _ := cmd.Flags().GetString("format")

	cfg, err := config.Load(cfgViper)
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}
	cooldown := cooldownPolicy(cmd, cfg)

	if upgradeAll {
		h, err := openHistory()
		if err != nil {
			return err
		}
		return runUpgradeAll(cmd.OutOrStdout(), cmd.ErrOrStderr(), format, h, newUpgrader(cfg, h, cooldown, dryRun))
	}

	h, pkg, err := openTargetPackage(cmd, args)
	if err != nil {
		return err
	}
	u := newUpgrader(cfg, h, cooldown, dryRun)
	outcome, err := u.upgradePackage(liveOutput(cmd.OutOrStdout(), format), pkg)
	if errors.Is(err, selector.ErrCancelled) {
		return err
	}
	noText := func(io.Writer) error { return nil }
	if renderErr := render(cmd.OutOrStdout(), format, []upgradeOutcome{outcome}, noText); renderErr != nil {
		return renderErr
	}
	return err
}

// liveOutput returns where text that is written as it happens goes: w for
// text output, and nowhere for JSON, which is rendered once at the end.
func liveOutput(w io.Writer, format string) io.Writer {
	if format == formatText {
		return w
	}
	return io.Discard
}

// upgrader upgrades Packages through the install pipeline.
type upgrader struct {
	pipeline pipeline.Pipeline
	cooldown resolve.Policy
	dryRun   bool
}

// newUpgrader returns an upgrader recording into h. A dry run stops once the
// Asset is chosen.
func newUpgrader(cfg *config.AppConfig, h *history.History, cooldown resolve.Policy, dryRun bool) upgrader {
	return upgrader{pipeline: newPipeline(cfg, h, cooldown), cooldown: cooldown, dryRun: dryRun}
}

// What an upgrade did to a Package, as upgrade --format json reports it.
const (
	outcomeUpgraded     = "upgraded"
	outcomeWouldUpgrade = "would-upgrade"
	outcomeUnchanged    = "unchanged"
	outcomeFailed       = "failed"
)

// Why an upgrade left a Package unchanged.
const (
	reasonAlreadyNewest  = "already-newest"
	reasonPinned         = "pinned"
	reasonCooldown       = "blocked-by-cooldown"
	reasonWouldDowngrade = "would-downgrade"
)

// upgradeOutcome is what upgrade did to one Package: the JSON form of
// upgrade's result.
type upgradeOutcome struct {
	Host  string `json:"host"`
	Owner string `json:"owner"`
	Repo  string `json:"repo"`
	Label string `json:"label"`
	From  string `json:"from"`
	// To is the Release upgraded to, the current one when unchanged, and
	// empty when the upgrade failed before a Release was resolved.
	To      string `json:"to,omitempty"`
	Outcome string `json:"outcome"`
	// Reason says why an unchanged Package was not upgraded.
	Reason string `json:"reason,omitempty"`
	// BlockedByCooldown counts, when Reason is blocked-by-cooldown, the
	// Releases the Cooldown kept out.
	BlockedByCooldown int `json:"blockedByCooldown,omitempty"`
	// Error is why the upgrade failed.
	Error string `json:"error,omitempty"`
	// Cooldown is set when a Fallback release replaced a Release inside
	// the Cooldown.
	Cooldown *cooldownReport `json:"cooldown,omitempty"`
	// Binaries are the Binaries an upgraded Package installed.
	Binaries []history.Binary `json:"binaries,omitempty"`
}

// upgradeAllReport is what upgrade --all did.
type upgradeAllReport struct {
	outcomes []upgradeOutcome
	// missing counts the Packages skipped because none of their Binaries
	// is on disk.
	missing int
	dryRun  bool
}

// runUpgradeAll upgrades every installed Package. Text is written to out and
// errOut as each Package is upgraded; JSON is rendered once all are
// considered. A cancelled prompt stops it, rendering nothing more.
func runUpgradeAll(out, errOut io.Writer, format string, h *history.History, u upgrader) error {
	report, err := upgradeAll(liveOutput(out, format), liveOutput(errOut, format), h, u)
	if errors.Is(err, selector.ErrCancelled) {
		return err
	}
	if renderErr := render(out, format, report.outcomes, report.writeSummary); renderErr != nil {
		return renderErr
	}
	return err
}

func upgradeAll(out, errOut io.Writer, h *history.History, u upgrader) (upgradeAllReport, error) {
	pkgs := h.Installed()
	report := upgradeAllReport{outcomes: []upgradeOutcome{}, missing: len(h.Packages()) - len(pkgs), dryRun: u.dryRun}

	var failures []string
	for _, pkg := range pkgs {
		label := pkg.Label()
		if _, err := fmt.Fprintf(out, "==> %s\n", label); err != nil {
			return report, fmt.Errorf("writing upgrade header for %s: %w", label, err)
		}

		outcome, err := u.upgradePackage(out, pkg)
		if errors.Is(err, selector.ErrCancelled) {
			// The user cancelled a prompt: stop rather than move on to the
			// remaining packages.
			return report, err
		}
		report.outcomes = append(report.outcomes, outcome)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", label, err))
			if _, writeErr := fmt.Fprintf(errOut, "Failed upgrading %s: %v\n", label, err); writeErr != nil {
				return report, fmt.Errorf("writing upgrade failure for %s: %w", label, writeErr)
			}
		}
		if _, err := fmt.Fprintln(out); err != nil {
			return report, fmt.Errorf("writing upgrade separator: %w", err)
		}
	}

	if len(failures) > 0 {
		return report, fmt.Errorf("upgrade --all completed with failures:\n%s", strings.Join(failures, "\n"))
	}
	return report, nil
}

// writeSummary writes the counts of each outcome as text.
func (r upgradeAllReport) writeSummary(w io.Writer) error {
	if len(r.outcomes) == 0 {
		if _, err := fmt.Fprintln(w, "No installed Packages in History."); err != nil {
			return fmt.Errorf("writing empty upgrade history message: %w", err)
		}
		return nil
	}

	counts := map[string]int{}
	for _, o := range r.outcomes {
		counts[o.Outcome]++
	}
	action := "upgraded"
	if r.dryRun {
		action = "would upgrade"
	}
	changed := counts[outcomeUpgraded] + counts[outcomeWouldUpgrade]
	if _, err := fmt.Fprintf(w, "Summary: %d checked, %d %s, %d unchanged, %d skipped (missing), %d failed\n", len(r.outcomes), changed, action, counts[outcomeUnchanged], r.missing, counts[outcomeFailed]); err != nil {
		return fmt.Errorf("writing upgrade summary: %w", err)
	}
	return nil
}

// upgradePackage upgrades the Package pkg, writing text on w as it goes, and
// returns what it did. A failed upgrade's outcome is returned with its error.
func (u upgrader) upgradePackage(w io.Writer, pkg history.Package) (upgradeOutcome, error) {
	outcome := upgradeOutcome{Host: pkg.EffectiveHost(), Owner: pkg.Owner, Repo: pkg.Repo, Label: pkg.Label(), From: pkg.Tag}
	fail := func(err error) (upgradeOutcome, error) {
		outcome.Outcome, outcome.Error = outcomeFailed, err.Error()
		return outcome, err
	}

	// Target the host the package was originally installed from (empty
	// means github.com).
	client, err := newGitHubClient(pkg.Host)
	if err != nil {
		return fail(err)
	}
	resolution, err := resolveUpgradeRelease(w, resolve.New(client, u.cooldown), pkg)
	if err != nil {
		return fail(err)
	}
	if unchanged := resolution.Unchanged; unchanged != nil {
		report := reportUnchanged(pkg.Tag, unchanged)
		outcome.To, outcome.Outcome = pkg.Tag, outcomeUnchanged
		outcome.Reason, outcome.BlockedByCooldown = report.reason, report.blocked
		return outcome, nil
	}
	release := resolution.Release
	outcome.To = release.TagName
	outcome.Cooldown = newCooldownReport(resolution.Fallback)

	req := pipeline.Request{
		Client:  client,
		Host:    pkg.Host,
		Owner:   pkg.Owner,
		Repo:    pkg.Repo,
		Release: release,
		OS:      pkg.OS,
		Arch:    pkg.Arch,
		Upgrade: &pkg,
	}
	if u.dryRun {
		req.Until = pipeline.Chosen
	}
	progress := &progressPrinter{w: w}
	p := u.pipeline
	p.Progress = progress.step
	result, err := p.Run(req)
	if err != nil {
		return fail(err)
	}
	if progress.err != nil {
		return fail(progress.err)
	}

	notes := githubReleasePageURL(pkg.Host, pkg.Owner, pkg.Repo, release)
	var lines []string
	if u.dryRun {
		outcome.Outcome = outcomeWouldUpgrade
		lines = []string{
			fmt.Sprintf("Would upgrade %s from %s to %s", pkg.Label(), pkg.Tag, release.TagName),
			"Download URL: " + result.Asset.DownloadURL,
		}
	} else {
		outcome.Outcome, outcome.Binaries = outcomeUpgraded, result.Binaries
		lines = []string{fmt.Sprintf("Upgraded %s to %s", pkg.Label(), release.TagName)}
	}
	lines = append(lines, "Review the release notes: "+notes)
	for _, line := range lines {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return fail(fmt.Errorf("writing upgrade summary: %w", err))
		}
	}
	return outcome, nil
}

// resolveUpgradeRelease resolves the Release to upgrade rec to and reports
// the decision on w.
func resolveUpgradeRelease(w io.Writer, resolver resolve.Resolver, rec history.Package) (resolve.Resolution, error) {
	resolution, err := resolver.Upgrade(rec)
	if err != nil {
		return resolution, err
	}

	if rec.PinLevel != history.PinNone {
		// Pin levels other than patch have already proved semver-parsable;
		// a patch pin's summary does not use the version.
		version, _ := semver.Parse(rec.Tag)
		slog.Info("pin policy active", "owner", rec.Owner, "repo", rec.Repo, "level", rec.PinLevel, "tag", rec.Tag, "allowance", pinAllowanceDescription(rec.PinLevel, version))
		if _, err := fmt.Fprintln(w, pinPolicySummary(rec.PinLevel, rec.Tag, version)); err != nil {
			return resolution, fmt.Errorf("writing pin policy message: %w", err)
		}
	}

	if u := resolution.Unchanged; u != nil {
		if msg := reportUnchanged(rec.Tag, u).message; msg != "" {
			if _, err := fmt.Fprintln(w, msg); err != nil {
				return resolution, fmt.Errorf("writing unchanged upgrade message: %w", err)
			}
		}
		return resolution, nil
	}

	if skipped := resolution.Fallback; skipped != nil {
		if _, err := fmt.Fprintln(w, fallbackMessage(skipped, resolution.Release.TagName)); err != nil {
			return resolution, fmt.Errorf("writing cooldown fallback message: %w", err)
		}
	}
	return resolution, nil
}

// unchangedReport is how upgrade reports a Package it leaves at its current
// Release.
type unchangedReport struct {
	// reason is the JSON reason.
	reason string
	// blocked counts the Releases the Cooldown kept out, when reason is
	// reasonCooldown.
	blocked int
	// message is the text line, or "" when the Pin level summary already
	// says it.
	message string
}

// reportUnchanged says why u leaves a Package at currentTag where it is.
func reportUnchanged(currentTag string, u *resolve.Unchanged) unchangedReport {
	switch u.Reason {
	case resolve.AlreadyLatest:
		return unchangedReport{reason: reasonAlreadyNewest, message: fmt.Sprintf("Already at the latest release (%s)", currentTag)}
	case resolve.NewerThanLatest:
		return unchangedReport{reason: reasonWouldDowngrade, message: fmt.Sprintf("Installed %s is newer than the latest release (%s); not downgrading", currentTag, u.Latest)}
	case resolve.NewestEligible:
		return unchangedReport{reason: reasonCooldown, blocked: u.BlockedByCooldown, message: fmt.Sprintf("latest %s is in the %d-day cooldown; already at the newest eligible release (%s)", u.Latest, u.CooldownDays, currentTag)}
	case resolve.NoNewerAllowed:
		if u.BlockedByCooldown > 0 {
			return unchangedReport{reason: reasonCooldown, blocked: u.BlockedByCooldown, message: fmt.Sprintf("no newer eligible release found (%d blocked by %d-day cooldown)", u.BlockedByCooldown, u.CooldownDays)}
		}
		return unchangedReport{reason: reasonPinned, message: "no newer eligible release found"}
	default:
		return unchangedReport{reason: reasonPinned}
	}
}
