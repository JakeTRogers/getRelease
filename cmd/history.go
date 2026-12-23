package cmd

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/status"
)

var historyCmd = &cobra.Command{
	Use:          "history",
	Short:        "Manage install history",
	SilenceUsage: true,
}

const (
	historyListSortOwner     = "owner"
	historyListSortRepo      = "repo"
	historyListSortBinary    = "binary"
	historyListSortInstalled = "installed"
	historyListSortUpdated   = "updated"
)

var historyListCmd = &cobra.Command{
	Use:          "list",
	Short:        "List all history records",
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		h, err := openHistory()
		if err != nil {
			return err
		}

		format, _ := cmd.Flags().GetString("format")
		sortBy, _ := cmd.Flags().GetString("sort")
		pkgs := sortPackages(h.Packages(), sortBy)
		return render(cmd.OutOrStdout(), format, pkgs, func(w io.Writer) error {
			return writeHistoryTable(w, pkgs)
		})
	},
}

// writeHistoryTable writes pkgs as a table.
func writeHistoryTable(out io.Writer, pkgs []history.Package) error {
	if len(pkgs) == 0 {
		if err := printStatus(out, status.Skipped, "No history records found."); err != nil {
			return fmt.Errorf("writing empty history message: %w", err)
		}
		return nil
	}
	w := newTable(out)
	if _, err := fmt.Fprintln(w, "ID\tREPO\tTAG\tPIN\tBINARIES\tINSTALLED\tUPDATED"); err != nil {
		return fmt.Errorf("writing history header: %w", err)
	}
	for _, r := range pkgs {
		pin := "-"
		if r.PinLevel != history.PinNone {
			pin = string(r.PinLevel)
		}
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			r.ID, r.Label(), r.Tag, pin, strings.Join(r.BinaryNames(), ","), historyDate(r.InstalledAt), historyDate(r.UpdatedAt)); err != nil {
			return fmt.Errorf("writing history record %s: %w", r.ID, err)
		}
	}
	return w.Flush()
}

func sortPackages(pkgs []history.Package, sortBy string) []history.Package {
	sorted := make([]history.Package, len(pkgs))
	copy(sorted, pkgs)

	compare := comparePackagesByBinary
	switch sortBy {
	case historyListSortOwner:
		compare = comparePackagesByOwner
	case historyListSortRepo:
		compare = comparePackagesByRepo
	case historyListSortInstalled:
		compare = comparePackagesByInstalledAt
	case historyListSortUpdated:
		compare = comparePackagesByUpdatedAt
	}

	sort.SliceStable(sorted, func(i, j int) bool {
		return compare(sorted[i], sorted[j]) < 0
	})

	return sorted
}

func comparePackagesByOwner(left, right history.Package) int {
	if result := comparePackageOwner(left, right); result != 0 {
		return result
	}
	if result := comparePackageRepo(left, right); result != 0 {
		return result
	}
	if result := comparePackageBinary(left, right); result != 0 {
		return result
	}
	if result := comparePackageInstalledAt(left, right); result != 0 {
		return result
	}
	return compareRecordIDs(left, right)
}

func comparePackagesByRepo(left, right history.Package) int {
	if result := comparePackageRepo(left, right); result != 0 {
		return result
	}
	if result := comparePackageOwner(left, right); result != 0 {
		return result
	}
	if result := comparePackageBinary(left, right); result != 0 {
		return result
	}
	if result := comparePackageInstalledAt(left, right); result != 0 {
		return result
	}
	return compareRecordIDs(left, right)
}

func comparePackagesByBinary(left, right history.Package) int {
	if result := comparePackageBinary(left, right); result != 0 {
		return result
	}
	if result := comparePackageOwner(left, right); result != 0 {
		return result
	}
	if result := comparePackageRepo(left, right); result != 0 {
		return result
	}
	if result := comparePackageInstalledAt(left, right); result != 0 {
		return result
	}
	return compareRecordIDs(left, right)
}

func comparePackagesByInstalledAt(left, right history.Package) int {
	if result := comparePackageInstalledAt(left, right); result != 0 {
		return result
	}
	if result := comparePackageOwner(left, right); result != 0 {
		return result
	}
	if result := comparePackageRepo(left, right); result != 0 {
		return result
	}
	if result := comparePackageBinary(left, right); result != 0 {
		return result
	}
	return compareRecordIDs(left, right)
}

func comparePackagesByUpdatedAt(left, right history.Package) int {
	if result := left.UpdatedAt.Compare(right.UpdatedAt); result != 0 {
		return result
	}
	return comparePackagesByInstalledAt(left, right)
}

// historyDate formats a history timestamp as a date, or "" when unset.
func historyDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02")
}

func comparePackageOwner(left, right history.Package) int {
	return compareHistoryText(left.Owner, right.Owner)
}

func comparePackageRepo(left, right history.Package) int {
	return compareHistoryText(left.Repo, right.Repo)
}

func comparePackageBinary(left, right history.Package) int {
	return compareHistoryText(packageBinarySortKey(left), packageBinarySortKey(right))
}

func comparePackageInstalledAt(left, right history.Package) int {
	switch {
	case left.InstalledAt.Before(right.InstalledAt):
		return -1
	case right.InstalledAt.Before(left.InstalledAt):
		return 1
	default:
		return 0
	}
}

func compareRecordIDs(left, right history.Package) int {
	return compareHistoryText(left.ID, right.ID)
}

func compareHistoryText(left, right string) int {
	if result := strings.Compare(strings.ToLower(left), strings.ToLower(right)); result != 0 {
		return result
	}

	return strings.Compare(left, right)
}

func packageBinarySortKey(pkg history.Package) string {
	return strings.Join(pkg.BinaryNames(), "\x00")
}

var historyRemoveCmd = &cobra.Command{
	Use:          "remove <id|target>",
	Short:        "Remove a Package from history by record ID or target",
	Long:         "Remove a Package from install history. Name it by its history record ID (see 'getRelease history list') or as a target: an installed binary name, owner/repo, or host/owner/repo.",
	Args:         cobra.ExactArgs(1),
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		h, err := openHistory()
		if err != nil {
			return err
		}

		pkg, ok := h.ByID(args[0])
		if !ok {
			target, err := history.ParseTarget(args[0])
			if err != nil {
				return err
			}
			if pkg, err = resolveTarget(h, target); err != nil {
				return err
			}
		}
		if err := h.Remove(pkg); err != nil {
			return err
		}
		if err := printStatus(cmd.OutOrStdout(), status.Forgotten, "Removed history record %s (%s)", pkg.ID, pkg.Label()); err != nil {
			return fmt.Errorf("writing remove confirmation: %w", err)
		}
		return nil
	},
}

var historyClearCmd = &cobra.Command{
	Use:          "clear",
	Short:        "Clear all history records",
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		force, _ := cmd.Flags().GetBool("force")
		h, err := openHistory()
		if err != nil {
			return err
		}
		n := len(h.Packages())
		if n == 0 {
			if err := printStatus(cmd.OutOrStdout(), status.Skipped, "No history records found."); err != nil {
				return fmt.Errorf("writing empty history message: %w", err)
			}
			return nil
		}

		ok, err := confirmDestructive(fmt.Sprintf("Clear all %d history records?", n), force)
		if err != nil {
			return err
		}
		if !ok {
			if err := printStatus(cmd.OutOrStdout(), status.Skipped, "Aborted."); err != nil {
				return fmt.Errorf("writing clear abort message: %w", err)
			}
			return nil
		}

		if err := h.Clear(); err != nil {
			return err
		}
		if err := printStatus(cmd.OutOrStdout(), status.Forgotten, "Cleared %d history records.", n); err != nil {
			return fmt.Errorf("writing clear confirmation: %w", err)
		}
		return nil
	},
}

var historyPruneCmd = &cobra.Command{
	Use:          "prune",
	Short:        "Remove records for binaries no longer on disk",
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		dryRun, _ := cmd.Flags().GetBool("dry-run")
		h, err := openHistory()
		if err != nil {
			return err
		}

		pruned, err := h.Prune(dryRun)
		if err != nil {
			return err
		}
		write := writePrune
		if dryRun {
			write = writePruneDryRun
		}
		if err := write(cmd.OutOrStdout(), pruned.Packages); err != nil {
			return err
		}
		return writePruneNotes(cmd.ErrOrStderr(), pruned.Unexamined)
	},
}

// writePrune reports the Packages history prune removed.
func writePrune(w io.Writer, pruned []history.Package) error {
	if len(pruned) == 0 {
		if err := printStatus(w, status.Skipped, "No history records to prune."); err != nil {
			return fmt.Errorf("writing prune empty message: %w", err)
		}
		return nil
	}
	if err := printStatus(w, status.Forgotten, "Removed %d history record(s).", len(pruned)); err != nil {
		return fmt.Errorf("writing prune summary: %w", err)
	}
	return writePruneRows(w, pruned)
}

// writePruneDryRun reports the Packages history prune would remove.
func writePruneDryRun(w io.Writer, pruned []history.Package) error {
	if len(pruned) == 0 {
		if err := printStatus(w, status.Skipped, "No history records would be pruned."); err != nil {
			return fmt.Errorf("writing prune dry-run empty message: %w", err)
		}
		return nil
	}
	if err := printStatus(w, status.DryRun, "The following records would be removed:"); err != nil {
		return fmt.Errorf("writing prune dry-run header: %w", err)
	}
	if err := writePruneRows(w, pruned); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(w); err != nil {
		return fmt.Errorf("writing prune dry-run summary: %w", err)
	}
	if err := printStatus(w, status.DryRun, "%d record(s) would be removed.", len(pruned)); err != nil {
		return fmt.Errorf("writing prune dry-run summary: %w", err)
	}
	return nil
}

// writePruneNotes says which Binaries history prune keeps a Package for because
// they could not be examined, and why.
func writePruneNotes(w io.Writer, unexamined []history.Unexamined) error {
	for _, u := range unexamined {
		if err := printStatus(w, status.Warning, "Note: %s stays in history because a binary could not be checked: %v", u.Package.Label(), u.Err); err != nil {
			return fmt.Errorf("writing prune note on %s: %w", u.Package.Label(), err)
		}
	}
	return nil
}

// writePruneRows lists pruned Packages, one per line.
func writePruneRows(w io.Writer, pruned []history.Package) error {
	for _, p := range pruned {
		if _, err := fmt.Fprintf(w, "%s\t%s\n", p.ID, p.Label()); err != nil {
			return fmt.Errorf("writing prune row %s: %w", p.ID, err)
		}
	}
	return nil
}

var historyEditCmd = &cobra.Command{
	Use:          "edit",
	Short:        "Open history file in $VISUAL or $EDITOR",
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		path, err := historyFilePath()
		if err != nil {
			return fmt.Errorf("resolve history path: %w", err)
		}
		// Start from a valid empty History rather than an empty file, which
		// would fail to load if the editor exits without saving.
		if err := history.EnsureFile(path); err != nil {
			return fmt.Errorf("create history file: %w", err)
		}
		return openInEditor(path)
	},
}

var historyPathCmd = &cobra.Command{
	Use:          "path",
	Short:        "Print history file path",
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		path, err := historyFilePath()
		if err != nil {
			return fmt.Errorf("resolve history path: %w", err)
		}
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), path); err != nil {
			return fmt.Errorf("writing history path: %w", err)
		}
		return nil
	},
}

func init() {
	historyCmd.AddCommand(historyListCmd, historyRemoveCmd, historyClearCmd, historyPruneCmd, historyEditCmd, historyPathCmd)
	addFormatFlag(historyListCmd, outputFormats)
	addEnumFlag(historyListCmd, "sort", "sort by", historyListSortKeys)
	historyClearCmd.Flags().Bool("force", false, "skip confirmation prompt")
	historyPruneCmd.Flags().Bool("dry-run", false, "show what would be pruned without removing")
	historyRemoveCmd.ValidArgsFunction = completeHistoryRemoveTargets
	rootCmd.AddCommand(historyCmd)
}
