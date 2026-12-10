package cmd

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/config"
	"github.com/JakeTRogers/getRelease/internal/github"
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
	addTargetFlags(upgradeCmd)
	upgradeCmd.Flags().Bool("all", false, "upgrade all installed packages still present on disk")
	upgradeCmd.Flags().Bool("dry-run", false, "show what would be upgraded")
	upgradeCmd.Flags().Int("cooldown", 0, "minimum release age in days (overrides config; 0 disables)")
	upgradeCmd.ValidArgsFunction = completeInstalledUpgradeTargets
	registerOwnerRepoHistoryCompletions(upgradeCmd, true)
	rootCmd.AddCommand(upgradeCmd)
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

	cfg, err := config.Load(cfgViper)
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}
	cds := cooldownSettings(cmd, cfg)

	if upgradeAll {
		h, err := openHistory()
		if err != nil {
			return err
		}
		return runUpgradeAll(cmd.OutOrStdout(), cmd.ErrOrStderr(), h, newUpgrader(cfg, h, cds, dryRun))
	}

	h, pkg, err := openTargetPackage(cmd, args)
	if err != nil {
		return err
	}
	_, err = newUpgrader(cfg, h, cds, dryRun).upgradeRecord(cmd.OutOrStdout(), pkg)
	return err
}

// upgrader upgrades Packages through the install pipeline.
type upgrader struct {
	pipeline pipeline.Pipeline
	cooldown resolve.Settings
	dryRun   bool
}

// newUpgrader returns an upgrader recording into h. A dry run stops once the
// Asset is chosen.
func newUpgrader(cfg *config.AppConfig, h *history.History, cds resolve.Settings, dryRun bool) upgrader {
	return upgrader{pipeline: newPipeline(cfg, h, cds), cooldown: cds, dryRun: dryRun}
}

func runUpgradeAll(out, errOut io.Writer, h *history.History, u upgrader) error {
	pkgs := h.Installed()
	skippedMissing := len(h.Packages()) - len(pkgs)
	if len(pkgs) == 0 {
		if _, err := fmt.Fprintln(out, "No installed history records found."); err != nil {
			return fmt.Errorf("writing empty upgrade history message: %w", err)
		}
		return nil
	}

	var changed int
	var unchanged int
	var failed int
	var failures []string

	for _, pkg := range pkgs {
		label := pkg.Label()
		if _, err := fmt.Fprintf(out, "==> %s\n", label); err != nil {
			return fmt.Errorf("writing upgrade header for %s: %w", label, err)
		}

		upgraded, err := u.upgradeRecord(out, pkg)
		if errors.Is(err, selector.ErrCancelled) {
			// The user cancelled a prompt: stop rather than move on to the
			// remaining packages.
			return err
		}
		if err != nil {
			failed++
			failures = append(failures, fmt.Sprintf("%s: %v", label, err))
			if _, writeErr := fmt.Fprintf(errOut, "Failed upgrading %s: %v\n", label, err); writeErr != nil {
				return fmt.Errorf("writing upgrade failure for %s: %w", label, writeErr)
			}
			if _, writeErr := fmt.Fprintln(out); writeErr != nil {
				return fmt.Errorf("writing upgrade separator: %w", writeErr)
			}
			continue
		}

		if upgraded {
			changed++
		} else {
			unchanged++
		}
		if _, err := fmt.Fprintln(out); err != nil {
			return fmt.Errorf("writing upgrade separator: %w", err)
		}
	}

	action := "upgraded"
	if u.dryRun {
		action = "would upgrade"
	}
	if _, err := fmt.Fprintf(out, "Summary: %d checked, %d %s, %d unchanged, %d skipped (missing), %d failed\n", len(pkgs), changed, action, unchanged, skippedMissing, failed); err != nil {
		return fmt.Errorf("writing upgrade summary: %w", err)
	}

	if failed > 0 {
		return fmt.Errorf("upgrade --all completed with failures:\n%s", strings.Join(failures, "\n"))
	}

	return nil
}

// upgradeRecord upgrades the Package pkg, reporting on w. It reports
// whether pkg was (or, in a dry run, would be) upgraded.
func (u upgrader) upgradeRecord(w io.Writer, pkg history.Package) (bool, error) {
	// Target the host the package was originally installed from (empty
	// means github.com).
	client, err := newGitHubClient(pkg.Host)
	if err != nil {
		return false, err
	}
	release, unchanged, err := resolveUpgradeRelease(w, resolve.New(client, u.cooldown), pkg)
	if err != nil || unchanged {
		return false, err
	}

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
		return false, err
	}
	if progress.err != nil {
		return false, progress.err
	}

	notes := githubReleasePageURL(pkg.Host, pkg.Owner, pkg.Repo, release)
	var lines []string
	if u.dryRun {
		lines = []string{
			fmt.Sprintf("Would upgrade %s from %s to %s", pkg.Label(), pkg.Tag, release.TagName),
			"Download URL: " + result.Asset.DownloadURL,
		}
	} else {
		lines = []string{fmt.Sprintf("Upgraded %s to %s", pkg.Label(), release.TagName)}
	}
	lines = append(lines, "Review the release notes: "+notes)
	for _, line := range lines {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return false, fmt.Errorf("writing upgrade summary: %w", err)
		}
	}
	return true, nil
}

// resolveUpgradeRelease resolves the Release to upgrade rec to and reports
// the decision on w. It returns unchanged when rec stays at its Release.
func resolveUpgradeRelease(w io.Writer, resolver resolve.Resolver, rec history.Package) (release *github.Release, unchanged bool, err error) {
	resolution, err := resolver.Upgrade(rec)
	if err != nil {
		return nil, false, err
	}

	if rec.PinLevel != history.PinNone {
		// Pin levels other than patch have already proved semver-parsable;
		// a patch pin's summary does not use the version.
		version, _ := semver.Parse(rec.Tag)
		slog.Info("pin policy active", "owner", rec.Owner, "repo", rec.Repo, "level", rec.PinLevel, "tag", rec.Tag, "allowance", pinAllowanceDescription(rec.PinLevel, version))
		if _, err := fmt.Fprintln(w, pinPolicySummary(rec.PinLevel, rec.Tag, version)); err != nil {
			return nil, false, fmt.Errorf("writing pin policy message: %w", err)
		}
	}

	if u := resolution.Unchanged; u != nil {
		if msg := unchangedMessage(rec.Tag, u); msg != "" {
			if _, err := fmt.Fprintln(w, msg); err != nil {
				return nil, false, fmt.Errorf("writing unchanged upgrade message: %w", err)
			}
		}
		return nil, true, nil
	}

	if skipped := resolution.Fallback; skipped != nil {
		if _, err := fmt.Fprintln(w, fallbackMessage(skipped, resolution.Release.TagName)); err != nil {
			return nil, false, fmt.Errorf("writing cooldown fallback message: %w", err)
		}
	}
	return resolution.Release, false, nil
}

// unchangedMessage explains why a Package at currentTag is not upgraded, or
// returns "" when the pin policy summary already says it.
func unchangedMessage(currentTag string, u *resolve.Unchanged) string {
	switch u.Reason {
	case resolve.AlreadyLatest:
		return fmt.Sprintf("Already at latest version (%s)", currentTag)
	case resolve.NewerThanLatest:
		return fmt.Sprintf("Installed %s is newer than the latest release (%s); not downgrading", currentTag, u.Latest)
	case resolve.NewestEligible:
		return fmt.Sprintf("latest %s is in the %d-day cooldown; already at newest eligible version (%s)", u.Latest, u.CooldownDays, currentTag)
	case resolve.NoNewerAllowed:
		if u.BlockedByCooldown > 0 {
			return fmt.Sprintf("no newer eligible release found (%d blocked by %d-day cooldown)", u.BlockedByCooldown, u.CooldownDays)
		}
		return "no newer eligible release found"
	default:
		return ""
	}
}
