package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/status"
)

var pinCmd = &cobra.Command{
	Use:   "pin [<target> | --owner <owner> --repo <repo> [--host <host>]]",
	Short: "Pin an installed Package to its current patch, minor, or major line",
	Long: `Pin a previously installed Package so future upgrades stay within the selected semver ceiling.
The default level, patch, locks the Package to its current exact release.

The target is an installed binary name, owner/repo, or host/owner/repo; --owner and --repo, with --host when needed, select it instead. When the same owner/repo is installed from several hosts, name its host.`,
	Args: validateTargetArgs,
	RunE: runPin,
}

var unpinCmd = &cobra.Command{
	Use:   "unpin [<target> | --owner <owner> --repo <repo> [--host <host>]]",
	Short: "Remove the Pin level from an installed Package",
	Args:  validateTargetArgs,
	RunE:  runUnpin,
}

func init() {
	addPinFlags(pinCmd)
	pinCmd.ValidArgsFunction = completeInstalledTargets

	addTargetFlags(unpinCmd)
	unpinCmd.ValidArgsFunction = completeInstalledTargets

	rootCmd.AddCommand(pinCmd, unpinCmd)
}

// addPinFlags registers the pin command's flags on cmd.
func addPinFlags(cmd *cobra.Command) {
	addEnumFlag(cmd, "level", "pin level", pinLevels)
	addTargetFlags(cmd)
}

// openTargetPackage opens History and resolves the Package the command's
// Target names.
func openTargetPackage(cmd *cobra.Command, args []string) (*history.History, history.Package, error) {
	target, err := targetFromArgs(cmd, args)
	if err != nil {
		return nil, history.Package{}, err
	}
	h, err := openHistory()
	if err != nil {
		return nil, history.Package{}, err
	}
	pkg, err := resolveTarget(h, target)
	if err != nil {
		return nil, history.Package{}, err
	}
	return h, pkg, nil
}

func runPin(cmd *cobra.Command, args []string) error {
	levelValue, _ := cmd.Flags().GetString("level")
	level := history.PinLevel(levelValue)

	h, pkg, err := openTargetPackage(cmd, args)
	if err != nil {
		return err
	}
	if err := h.SetPin(pkg, level); err != nil {
		return err
	}
	allowed, err := level.Range(pkg.Tag)
	if err != nil {
		return err
	}
	if err := printStatus(cmd.OutOrStdout(), status.PinChanged, "Pinned %s at %s", pkg.Label(), pinLevelSummary(level, allowed.String())); err != nil {
		return fmt.Errorf("writing pin confirmation: %w", err)
	}
	return nil
}

// pinLevelSummary names a Pin level with the range it allows, as
// a history.PinRange describes it: "minor (within v1.4.x)".
func pinLevelSummary(level history.PinLevel, allowed string) string {
	return fmt.Sprintf("%s (%s)", level, allowed)
}

func runUnpin(cmd *cobra.Command, args []string) error {
	h, pkg, err := openTargetPackage(cmd, args)
	if err != nil {
		return err
	}

	if pkg.PinLevel == history.PinNone {
		if err := printStatus(cmd.OutOrStdout(), status.Skipped, "%s is not pinned", pkg.Label()); err != nil {
			return fmt.Errorf("writing unpin status: %w", err)
		}
		return nil
	}

	if err := h.SetPin(pkg, history.PinNone); err != nil {
		return err
	}

	if err := printStatus(cmd.OutOrStdout(), status.PinChanged, "Removed pin from %s; future upgrades will track the latest release", pkg.Label()); err != nil {
		return fmt.Errorf("writing unpin confirmation: %w", err)
	}
	return nil
}
