package cmd

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/config"
	"github.com/JakeTRogers/getRelease/internal/packages"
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

// runUpgrade upgrades the Package its Target names, or every Package in
// History with --all, through the packages module and reports each Outcome.
func runUpgrade(cmd *cobra.Command, args []string) error {
	all, _ := cmd.Flags().GetBool("all")
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	format, _ := cmd.Flags().GetString("format")
	opts := packages.UpgradeOptions{DryRun: dryRun}

	cfg, err := config.Load(cfgViper)
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}
	report := newReporter(cmd, format, upgradeHeading)

	if all {
		h, err := openHistory()
		if err != nil {
			return err
		}
		report.all = true
		outcomes, err := newManager(cmd, cfg, h, report.event).UpgradeAll(opts)
		if err != nil {
			// The user cancelled a prompt: nothing more is reported.
			return err
		}
		return report.finish(outcomes)
	}

	h, pkg, err := openTargetPackage(cmd, args)
	if err != nil {
		return err
	}
	outcome, err := newManager(cmd, cfg, h, report.event).Upgrade(pkg, opts)
	if err != nil {
		return err
	}
	return report.finish([]packages.Outcome{outcome})
}
