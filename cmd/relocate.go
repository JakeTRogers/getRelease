package cmd

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/config"
	"github.com/JakeTRogers/getRelease/internal/relocate"
)

var relocateCmd = &cobra.Command{
	Use:          "relocate <dir>",
	Short:        "Move every recorded install to a new install directory",
	Args:         cobra.ExactArgs(1),
	SilenceUsage: true,
	RunE:         runRelocate,
}

// runRelocate performs a Relocation to the directory args names through the
// relocate module, reports it, and makes that directory the configured
// Install directory when the module says it may change.
func runRelocate(cmd *cobra.Command, args []string) error {
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	format, _ := cmd.Flags().GetString("format")
	dir, err := config.ExpandPath(args[0])
	if err != nil {
		return fmt.Errorf("expanding %s: %w", args[0], err)
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return fmt.Errorf("resolving %s: %w", args[0], err)
	}

	store, err := openConfig()
	if err != nil {
		return err
	}
	cfg, err := effectiveConfig(store)
	if err != nil {
		return err
	}
	h, err := openHistory()
	if err != nil {
		return err
	}

	report := &relocateReport{liveReport{out: cmd.OutOrStdout(), json: format == formatJSON}}
	result, err := relocate.Relocation{
		History:    h,
		Installer:  newBinaryInstaller(config.InstallCommand.In(cfg)),
		Remove:     os.Remove,
		InstallDir: dir,
		DryRun:     dryRun,
		Report:     report.binary,
	}.Run()
	if err != nil {
		return err
	}

	updated := result.InstallDirMayChange()
	if updated {
		if _, err := store.Set(config.InstallDir.Name(), dir); err != nil {
			return fmt.Errorf("saving config: %w", err)
		}
	}
	if err := report.finish(result, updated); err != nil {
		return err
	}
	if result.NeedsAttention() {
		return errors.New("some binaries were not relocated")
	}
	return nil
}

// relocateReport renders a Relocation in the format the command was asked
// for. Text is written while it happens, a Binary at a time; JSON is written
// once, from the Result, when it is over.
type relocateReport struct {
	liveReport
}

// binary writes what the Relocation did with b as text. Use it as
// relocate.Relocation.Report.
func (r *relocateReport) binary(b relocate.BinaryResult) {
	if r.json {
		return
	}
	switch b.Status {
	case relocate.WouldMove:
		r.printf("Would move %s: %s -> %s\n", b.Label(), b.From, b.To)
	case relocate.Moved:
		r.printf("Moved %s: %s -> %s\n", b.Label(), b.From, b.To)
	case relocate.InPlace:
		r.printf("Already in place %s: %s\n", b.Label(), b.From)
	case relocate.Missing:
		r.printf("Skipped %s: %s is missing\n", b.Label(), cmp.Or(b.From, "the recorded path"))
	case relocate.Conflict:
		r.printf("Skipped %s: conflict, %s already exists\n", b.Label(), b.To)
	case relocate.Invalid:
		r.printf("Skipped %s: %v\n", b.Label(), b.Err)
	case relocate.Failed:
		r.printf("Failed %s: %v\n", b.Label(), b.Err)
	case relocate.RemoveFailed:
		r.printf("Moved %s: %s -> %s, but the old copy could not be removed: %v\n  remove it yourself: %s\n", b.Label(), b.From, b.To, b.Err, removalHint(b))
	}
}

// finish ends the report of the Relocation that produced result: it writes
// the Result as JSON, or says as text what became of the configured Install
// directory, which updated reports was set. It returns the first error
// writing any of the report.
func (r *relocateReport) finish(result relocate.Result, updated bool) error {
	return r.liveReport.finish(newRelocationJSON(result, updated), func() {
		switch {
		case result.DryRun:
			r.printf("Would set installDir to %s\n", result.InstallDir)
		case updated:
			r.printf("Set installDir to %s\n", result.InstallDir)
		default:
			r.printf("installDir was not changed because some binaries could not be moved; fix them and run relocate again\n")
		}
	})
}

// relocationJSON is the JSON form of a whole Relocation.
type relocationJSON struct {
	DryRun            bool                  `json:"dryRun"`
	InstallDir        string                `json:"installDir"`
	InstallDirUpdated bool                  `json:"installDirUpdated"`
	Binaries          []relocatedBinaryJSON `json:"binaries"`
}

// relocatedBinaryJSON is the JSON form of what a Relocation did with one
// Binary.
type relocatedBinaryJSON struct {
	// Package names the Binary's Package: owner/repo, prefixed with its Host
	// when that is not github.com.
	Package string `json:"package"`
	Binary  string `json:"binary"`
	From    string `json:"from"`
	To      string `json:"to"`
	Status  string `json:"status"`
	Error   string `json:"error,omitempty"`
	// Hint is a command the user can run to finish a step relocate could not.
	Hint string `json:"hint,omitempty"`
}

// newRelocationJSON returns the JSON form of result. updated reports whether
// the configured Install directory was set.
func newRelocationJSON(result relocate.Result, updated bool) relocationJSON {
	view := relocationJSON{
		DryRun:            result.DryRun,
		InstallDir:        result.InstallDir,
		InstallDirUpdated: updated,
		Binaries:          make([]relocatedBinaryJSON, len(result.Binaries)),
	}
	for i, b := range result.Binaries {
		entry := relocatedBinaryJSON{Package: b.Label(), Binary: b.Binary, From: b.From, To: b.To, Status: string(b.Status), Hint: removalHint(b)}
		if b.Err != nil {
			entry.Error = b.Err.Error()
		}
		view.Binaries[i] = entry
	}
	return view
}

// removalHint returns the command that removes the old copy of a Binary a
// Relocation moved but could not clean up after, or nothing for any other
// Binary.
func removalHint(b relocate.BinaryResult) string {
	if b.Status != relocate.RemoveFailed {
		return ""
	}
	return "sudo rm " + shellQuote(b.From)
}

// shellQuote quotes s for a POSIX shell unless it is already safe.
func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@%+=:,./-") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func init() {
	rootCmd.AddCommand(relocateCmd)
	relocateCmd.Flags().Bool("dry-run", false, "show what would be moved without changing anything")
	addFormatFlag(relocateCmd, outputFormats)
}
