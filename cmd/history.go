package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/config"
	"github.com/JakeTRogers/getRelease/internal/history"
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
		format, err = normalizeOutputFormat(format)
		if err != nil {
			return err
		}
		sortValue, _ := cmd.Flags().GetString("sort")
		sortBy, err := normalizeHistoryListSort(sortValue)
		if err != nil {
			return err
		}

		records := h.Packages()
		if len(records) == 0 && format == "text" {
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), "No history records found."); err != nil {
				return fmt.Errorf("writing empty history message: %w", err)
			}
			return nil
		}

		records = sortHistoryRecords(records, sortBy)
		if format == "json" {
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(records)
		}

		w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
		if _, err := fmt.Fprintln(w, "ID\tREPO\tTAG\tPIN\tBINARIES\tINSTALLED\tUPDATED"); err != nil {
			return fmt.Errorf("writing history header: %w", err)
		}
		for _, r := range records {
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
	},
}

func normalizeHistoryListSort(value string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	switch normalized {
	case historyListSortOwner, historyListSortRepo, historyListSortBinary, historyListSortInstalled, historyListSortUpdated:
		return normalized, nil
	default:
		return "", fmt.Errorf("invalid sort value %q: must be one of owner, repo, binary, installed, updated", value)
	}
}

func sortHistoryRecords(records []history.Package, sortBy string) []history.Package {
	sorted := make([]history.Package, len(records))
	copy(sorted, records)

	compare := compareHistoryRecordsByBinary
	switch sortBy {
	case historyListSortOwner:
		compare = compareHistoryRecordsByOwner
	case historyListSortRepo:
		compare = compareHistoryRecordsByRepo
	case historyListSortInstalled:
		compare = compareHistoryRecordsByInstalledAt
	case historyListSortUpdated:
		compare = compareHistoryRecordsByUpdatedAt
	}

	sort.SliceStable(sorted, func(i, j int) bool {
		return compare(sorted[i], sorted[j]) < 0
	})

	return sorted
}

func compareHistoryRecordsByOwner(left, right history.Package) int {
	if result := compareHistoryRecordOwner(left, right); result != 0 {
		return result
	}
	if result := compareHistoryRecordRepo(left, right); result != 0 {
		return result
	}
	if result := compareHistoryRecordBinary(left, right); result != 0 {
		return result
	}
	if result := compareHistoryRecordInstalledAt(left, right); result != 0 {
		return result
	}
	return compareHistoryRecordID(left, right)
}

func compareHistoryRecordsByRepo(left, right history.Package) int {
	if result := compareHistoryRecordRepo(left, right); result != 0 {
		return result
	}
	if result := compareHistoryRecordOwner(left, right); result != 0 {
		return result
	}
	if result := compareHistoryRecordBinary(left, right); result != 0 {
		return result
	}
	if result := compareHistoryRecordInstalledAt(left, right); result != 0 {
		return result
	}
	return compareHistoryRecordID(left, right)
}

func compareHistoryRecordsByBinary(left, right history.Package) int {
	if result := compareHistoryRecordBinary(left, right); result != 0 {
		return result
	}
	if result := compareHistoryRecordOwner(left, right); result != 0 {
		return result
	}
	if result := compareHistoryRecordRepo(left, right); result != 0 {
		return result
	}
	if result := compareHistoryRecordInstalledAt(left, right); result != 0 {
		return result
	}
	return compareHistoryRecordID(left, right)
}

func compareHistoryRecordsByInstalledAt(left, right history.Package) int {
	if result := compareHistoryRecordInstalledAt(left, right); result != 0 {
		return result
	}
	if result := compareHistoryRecordOwner(left, right); result != 0 {
		return result
	}
	if result := compareHistoryRecordRepo(left, right); result != 0 {
		return result
	}
	if result := compareHistoryRecordBinary(left, right); result != 0 {
		return result
	}
	return compareHistoryRecordID(left, right)
}

func compareHistoryRecordsByUpdatedAt(left, right history.Package) int {
	if result := left.UpdatedAt.Compare(right.UpdatedAt); result != 0 {
		return result
	}
	return compareHistoryRecordsByInstalledAt(left, right)
}

// historyDate formats a history timestamp as a date, or "" when unset.
func historyDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02")
}

func compareHistoryRecordOwner(left, right history.Package) int {
	return compareHistoryText(left.Owner, right.Owner)
}

func compareHistoryRecordRepo(left, right history.Package) int {
	return compareHistoryText(left.Repo, right.Repo)
}

func compareHistoryRecordBinary(left, right history.Package) int {
	return compareHistoryText(historyRecordBinarySortKey(left), historyRecordBinarySortKey(right))
}

func compareHistoryRecordInstalledAt(left, right history.Package) int {
	switch {
	case left.InstalledAt.Before(right.InstalledAt):
		return -1
	case right.InstalledAt.Before(left.InstalledAt):
		return 1
	default:
		return 0
	}
}

func compareHistoryRecordID(left, right history.Package) int {
	return compareHistoryText(left.ID, right.ID)
}

func compareHistoryText(left, right string) int {
	if result := strings.Compare(strings.ToLower(left), strings.ToLower(right)); result != 0 {
		return result
	}

	return strings.Compare(left, right)
}

func historyRecordBinarySortKey(rec history.Package) string {
	return strings.Join(rec.BinaryNames(), "\x00")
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
		if err := h.Save(); err != nil {
			return fmt.Errorf("saving history: %w", err)
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Removed history record %s (%s)\n", pkg.ID, pkg.Label()); err != nil {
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
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), "No history records found."); err != nil {
				return fmt.Errorf("writing empty history message: %w", err)
			}
			return nil
		}

		ok, err := confirmDestructive(fmt.Sprintf("Clear all %d history records?", n), force)
		if err != nil {
			return err
		}
		if !ok {
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Aborted."); err != nil {
				return fmt.Errorf("writing clear abort message: %w", err)
			}
			return nil
		}

		h.Clear()
		if err := h.Save(); err != nil {
			return fmt.Errorf("clearing history: %w", err)
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Cleared %d history records.\n", n); err != nil {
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

		pruned := h.Prune(dryRun)
		if dryRun {
			return writePruneDryRun(cmd.OutOrStdout(), pruned)
		}
		if len(pruned) == 0 {
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), "No history records to prune."); err != nil {
				return fmt.Errorf("writing prune empty message: %w", err)
			}
			return nil
		}
		if err := h.Save(); err != nil {
			return fmt.Errorf("saving history: %w", err)
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Removed %d history record(s).\n", len(pruned)); err != nil {
			return fmt.Errorf("writing prune summary: %w", err)
		}
		return writePruneRows(cmd.OutOrStdout(), pruned)
	},
}

// writePruneDryRun reports the Packages history prune would remove.
func writePruneDryRun(w io.Writer, pruned []history.Package) error {
	if len(pruned) == 0 {
		if _, err := fmt.Fprintln(w, "No history records would be pruned."); err != nil {
			return fmt.Errorf("writing prune dry-run empty message: %w", err)
		}
		return nil
	}
	if _, err := fmt.Fprintln(w, "The following records would be removed:"); err != nil {
		return fmt.Errorf("writing prune dry-run header: %w", err)
	}
	if err := writePruneRows(w, pruned); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "\n%d record(s) would be removed.\n", len(pruned)); err != nil {
		return fmt.Errorf("writing prune dry-run summary: %w", err)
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
		path, err := config.HistoryFilePath()
		if err != nil {
			return fmt.Errorf("resolve history path: %w", err)
		}
		// Create a valid empty history rather than an empty file, which
		// would fail to load if the editor exits without saving.
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			h, err := history.Open(path)
			if err != nil {
				return fmt.Errorf("create history file: %w", err)
			}
			if err := h.Save(); err != nil {
				return fmt.Errorf("create history file: %w", err)
			}
		}
		return openInEditor(path)
	},
}

var historyPathCmd = &cobra.Command{
	Use:          "path",
	Short:        "Print history file path",
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		path, err := config.HistoryFilePath()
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
	historyListCmd.Flags().String("format", "text", "output format: text, json")
	historyListCmd.Flags().String("sort", historyListSortBinary, "sort by: owner, repo, binary, installed, updated")
	mustRegisterFlagCompletion(historyListCmd, "sort", completeHistoryListSortValues)
	mustRegisterFlagCompletion(historyListCmd, "format", completeOutputFormatValues)
	historyClearCmd.Flags().Bool("force", false, "skip confirmation prompt")
	historyPruneCmd.Flags().Bool("dry-run", false, "show what would be pruned without removing")
	historyRemoveCmd.ValidArgsFunction = completeHistoryRemoveTargets
	rootCmd.AddCommand(historyCmd)
}
