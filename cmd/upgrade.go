package cmd

import (
	"errors"
	"slices"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/packages"
)

var upgradeCmd = &cobra.Command{
	Use:   "upgrade [<target> | --owner <owner> --repo <repo> [--host <host>] | --all]",
	Short: "Upgrade a previously installed binary",
	Long: `Upgrade a previously installed Package using install history, or use --all to upgrade every installed Package, except those whose binaries are all gone from disk.

The target is an installed binary name, owner/repo, or host/owner/repo; --owner and --repo, with --host when needed, select it instead. When the same owner/repo is installed from several hosts, name its host.`,
	Args: validateUpgradeArgs,
	RunE: runUpgrade,
}

func init() {
	addUpgradeFlags(upgradeCmd)
	upgradeCmd.ValidArgsFunction = completeInstalledTargets
	rootCmd.AddCommand(upgradeCmd)
}

// addUpgradeFlags registers the upgrade command's flags on cmd.
func addUpgradeFlags(cmd *cobra.Command) {
	addTargetFlags(cmd)
	cmd.Flags().Bool("all", false, "upgrade all installed packages, except those whose binaries are all gone from disk")
	cmd.Flags().Bool("dry-run", false, "show what would be upgraded")
	cmd.Flags().Bool("exit-code", false, "with --dry-run, exit with status 3 if any package would be upgraded")
	addCooldownFlag(cmd)
	addFormatFlag(cmd, outputFormats)
}

// validateUpgradeArgs requires one Target, given as validateTargetArgs says, or
// --all without one, once checkFlagValues has passed the flags.
func validateUpgradeArgs(cmd *cobra.Command, args []string) error {
	if err := checkFlagValues(cmd); err != nil {
		return err
	}

	dryRun, _ := cmd.Flags().GetBool("dry-run")
	if exitCode, _ := cmd.Flags().GetBool("exit-code"); exitCode && !dryRun {
		return errors.New("--exit-code must be used with --dry-run")
	}

	upgradeAll, _ := cmd.Flags().GetBool("all")
	if !upgradeAll {
		_, err := targetFromArgs(cmd, args)
		return err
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

// runUpgrade upgrades the Package its Target names, or every Package in
// History with --all, through the packages module and reports each Outcome.
func runUpgrade(cmd *cobra.Command, args []string) error {
	all, _ := cmd.Flags().GetBool("all")
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	exitCode, _ := cmd.Flags().GetBool("exit-code")
	format, _ := cmd.Flags().GetString("format")
	opts := packages.UpgradeOptions{DryRun: dryRun}

	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	report := newReporter(cmd, format, upgradeWording)
	report.dryRun = dryRun

	if all {
		h, err := openHistory()
		if err != nil {
			return err
		}
		report.several = true
		outcomes, err := newManager(cmd, cfg, h, report.event).UpgradeAll(opts)
		if err != nil {
			// The user cancelled a prompt: nothing more is reported.
			return err
		}
		return finishUpgrade(report, outcomes, exitCode)
	}

	h, pkg, err := openTargetPackage(cmd, args)
	if err != nil {
		return err
	}
	outcome, err := newManager(cmd, cfg, h, report.event).Upgrade(pkg, opts)
	if err != nil {
		return err
	}
	return finishUpgrade(report, []packages.Outcome{outcome}, exitCode)
}

// finishUpgrade ends the report of outcomes and returns the error the upgrade
// ends with: the one report.finish returns, or else, with exitCode,
// errWouldUpgrade when a Package would upgrade.
func finishUpgrade(report *reporter, outcomes []packages.Outcome, exitCode bool) error {
	if err := report.finish(outcomes); err != nil || !exitCode {
		return err
	}
	if slices.ContainsFunc(outcomes, func(o packages.Outcome) bool { return o.Kind == packages.WouldUpgrade }) {
		return errWouldUpgrade
	}
	return nil
}
