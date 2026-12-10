package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/history"
	"github.com/JakeTRogers/getRelease/internal/semver"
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
	pinCmd.Flags().String("level", string(history.PinPatch), "pin level: patch, minor, major")
	addTargetFlags(pinCmd)
	pinCmd.ValidArgsFunction = completeInstalledUpgradeTargets
	registerOwnerRepoHistoryCompletions(pinCmd, true)
	mustRegisterFlagCompletion(pinCmd, "level", completePinLevels)

	addTargetFlags(unpinCmd)
	unpinCmd.ValidArgsFunction = completeInstalledUpgradeTargets
	registerOwnerRepoHistoryCompletions(unpinCmd, true)

	rootCmd.AddCommand(pinCmd, unpinCmd)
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
	level, err := history.ParsePinLevel(levelValue)
	if err != nil {
		return err
	}

	h, pkg, err := openTargetPackage(cmd, args)
	if err != nil {
		return err
	}
	if err := h.SetPin(pkg, level); err != nil {
		return err
	}
	if err := h.Save(); err != nil {
		return fmt.Errorf("saving history: %w", err)
	}

	// SetPin has checked that minor and major pins have a semver tag; a
	// patch pin's description does not use the version.
	version, _ := semver.Parse(pkg.Tag)
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Pinned %s at %s (current %s; %s)\n", pkg.Label(), level, pkg.Tag, pinAllowanceDescription(level, version)); err != nil {
		return fmt.Errorf("writing pin confirmation: %w", err)
	}
	return nil
}

func runUnpin(cmd *cobra.Command, args []string) error {
	h, pkg, err := openTargetPackage(cmd, args)
	if err != nil {
		return err
	}

	if pkg.PinLevel == history.PinNone {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s is not pinned\n", pkg.Label()); err != nil {
			return fmt.Errorf("writing unpin status: %w", err)
		}
		return nil
	}

	if err := h.SetPin(pkg, history.PinNone); err != nil {
		return err
	}
	if err := h.Save(); err != nil {
		return fmt.Errorf("saving history: %w", err)
	}

	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Removed pin from %s; future upgrades will track the latest release\n", pkg.Label()); err != nil {
		return fmt.Errorf("writing unpin confirmation: %w", err)
	}
	return nil
}

func pinAllowanceDescription(level history.PinLevel, version semver.Version) string {
	switch level {
	case history.PinPatch:
		return "locked to exact release"
	case history.PinMinor:
		return fmt.Sprintf("allowing updates within v%d.%d.x", version.Major, version.Minor)
	case history.PinMajor:
		return fmt.Sprintf("allowing updates within v%d.x", version.Major)
	default:
		return "tracking latest release"
	}
}

func pinPolicySummary(level history.PinLevel, tag string, version semver.Version) string {
	switch level {
	case history.PinPatch:
		return fmt.Sprintf("Pin policy: patch (locked to exact release %s)", tag)
	case history.PinMinor:
		return fmt.Sprintf("Pin policy: minor (allows v%d.%d.x)", version.Major, version.Minor)
	case history.PinMajor:
		return fmt.Sprintf("Pin policy: major (allows v%d.x)", version.Major)
	default:
		return ""
	}
}
