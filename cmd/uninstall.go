package cmd

import (
	"cmp"
	"errors"
	"strings"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/config"
	"github.com/JakeTRogers/getRelease/v2/internal/uninstall"
)

var uninstallCmd = &cobra.Command{
	Use:   "uninstall [<target> | --owner <owner> --repo <repo> [--host <host>]]",
	Short: "Delete an installed Package's binaries and remove it from history",
	Long: `Delete an installed Package's binaries from disk and remove the Package from history. A binary that another Package installed too is kept.

The target is an installed binary name, owner/repo, or host/owner/repo; --owner and --repo, with --host when needed, select it instead. When the same owner/repo is installed from several hosts, name its host.

When you lack permission to delete a binary and installCommand is auto, it is deleted with sudo rm -f, except on Windows. There is no confirmation prompt; use --dry-run to see what would be deleted.`,
	Args: validateTargetArgs,
	RunE: runUninstall,
}

func init() {
	addUninstallFlags(uninstallCmd)
	uninstallCmd.ValidArgsFunction = completeInstalledTargets
	rootCmd.AddCommand(uninstallCmd)
}

// addUninstallFlags registers the uninstall command's flags on cmd.
func addUninstallFlags(cmd *cobra.Command) {
	addTargetFlags(cmd)
	cmd.Flags().Bool("dry-run", false, "show what would be deleted without changing anything")
	addFormatFlag(cmd, outputFormats)
}

// runUninstall performs an Uninstall of the Package the command's Target
// names through the uninstall module, and reports it.
func runUninstall(cmd *cobra.Command, args []string) error {
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	format, _ := cmd.Flags().GetString("format")
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	h, pkg, err := openTargetPackage(cmd, args)
	if err != nil {
		return err
	}

	report := &uninstallReport{liveReport{out: cmd.OutOrStdout(), json: format == formatJSON}}
	result, err := uninstall.Uninstall{
		History: h,
		Package: pkg,
		Remove:  newBinaryRemover(config.InstallCommand.In(cfg)).Remove,
		DryRun:  dryRun,
		Report:  report.binary,
	}.Run()
	if err != nil {
		return err
	}
	if err := report.finish(result); err != nil {
		return errors.Join(result.Err, err)
	}
	if result.BinaryFailed() {
		return errors.New("some binaries were not deleted")
	}
	return result.Err
}

// uninstallReport renders an Uninstall in the format the command was asked
// for. Text is written while it happens, a Binary at a time; JSON is written
// once, from the Result, when it is over.
type uninstallReport struct {
	liveReport
}

// binary writes what the Uninstall did with b as text. Use it as
// uninstall.Uninstall.Report.
func (r *uninstallReport) binary(b uninstall.BinaryResult) {
	if r.json {
		return
	}
	switch b.Status {
	case uninstall.Deleted:
		r.printf("Deleted %s: %s\n", b.Binary, b.Path)
	case uninstall.WouldDelete:
		r.printf("Would delete %s: %s\n", b.Binary, b.Path)
	case uninstall.Missing:
		r.printf("Skipped %s: %s is missing\n", b.Binary, cmp.Or(b.Path, "the recorded path"))
	case uninstall.Kept:
		r.printf("Kept %s: %s also belongs to %s\n", b.Binary, b.Path, strings.Join(b.KeptFor, ", "))
	case uninstall.Failed:
		r.printf("Failed %s: %v\n", b.Binary, b.Err)
		if hint := deletionHint(b); hint != "" {
			r.printf("  delete it yourself: %s\n", hint)
		}
	}
}

// finish ends the report of the Uninstall that produced result: it writes the
// Result as JSON, or says as text what became of the Package. It returns the
// first error writing any of the report.
func (r *uninstallReport) finish(result uninstall.Result) error {
	return r.liveReport.finish(newUninstallJSON(result), func() {
		label := result.Package.Label()
		switch {
		case result.DryRun:
			r.printf("Would remove %s from history\n", label)
		case result.Removed:
			r.printf("Removed %s from history\n", label)
		case result.BinaryFailed():
			r.printf("%s stays in history because some binaries could not be deleted; fix them and run uninstall again\n", label)
		default:
			r.printf("%s stays in history because history could not be saved; fix that and run uninstall again\n", label)
		}
	})
}

// uninstallJSON is the JSON form of a whole Uninstall.
type uninstallJSON struct {
	DryRun bool `json:"dryRun"`
	// Package names the Package: owner/repo, prefixed with its Host when that
	// is not github.com.
	Package            string                `json:"package"`
	RemovedFromHistory bool                  `json:"removedFromHistory"`
	Binaries           []uninstallBinaryJSON `json:"binaries"`
}

// uninstallBinaryJSON is the JSON form of what an Uninstall did with one
// Binary.
type uninstallBinaryJSON struct {
	Binary string `json:"binary"`
	Path   string `json:"path"`
	Status string `json:"status"`
	// KeptFor names the other Packages the file was kept for.
	KeptFor []string `json:"keptFor,omitempty"`
	Error   string   `json:"error,omitempty"`
	// Hint is a command the user can run to finish a step uninstall could not.
	Hint string `json:"hint,omitempty"`
}

// newUninstallJSON returns the JSON form of result.
func newUninstallJSON(result uninstall.Result) uninstallJSON {
	view := uninstallJSON{
		DryRun:             result.DryRun,
		Package:            result.Package.Label(),
		RemovedFromHistory: result.Removed,
		Binaries:           make([]uninstallBinaryJSON, len(result.Binaries)),
	}
	for i, b := range result.Binaries {
		entry := uninstallBinaryJSON{Binary: b.Binary, Path: b.Path, Status: string(b.Status), KeptFor: b.KeptFor, Hint: deletionHint(b)}
		if b.Err != nil {
			entry.Error = b.Err.Error()
		}
		view.Binaries[i] = entry
	}
	return view
}

// deletionHint returns the command that deletes a Binary an Uninstall could
// not. It returns nothing for any other Binary, and on Windows.
func deletionHint(b uninstall.BinaryResult) string {
	if b.Status != uninstall.Failed {
		return ""
	}
	return systemSudo().RemoveCommand(b.Path)
}
