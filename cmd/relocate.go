package cmd

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/config"
	"github.com/JakeTRogers/getRelease/v2/internal/relocate"
	"github.com/JakeTRogers/getRelease/v2/internal/status"
)

var relocateCmd = &cobra.Command{
	Use:          "relocate <dir>",
	Short:        "Move every recorded install to a new install directory",
	Args:         validateRelocateArgs,
	SilenceUsage: true,
	RunE:         runRelocate,
}

// validateRelocateArgs requires one argument, the new Install directory, and
// refuses an empty value for it, as an unset shell variable gives. Made
// absolute, that would be the current directory, which the user can name with a
// dot.
func validateRelocateArgs(cmd *cobra.Command, args []string) error {
	if err := cobra.ExactArgs(1)(cmd, args); err != nil {
		return err
	}
	if args[0] == "" {
		return errors.New("the directory argument was given an empty value; name the directory to move to, or . for the current one")
	}
	return nil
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

	installCommand := config.InstallCommand.In(cfg)
	report := &relocateReport{out: cmd.OutOrStdout(), json: format == formatJSON, errOut: cmd.ErrOrStderr()}
	result, err := relocate.Relocation{
		History:    h,
		Installer:  newBinaryInstaller(installCommand),
		Remove:     newBinaryRemover(installCommand).Remove,
		Path:       systemPath(),
		InstallDir: dir,
		DryRun:     dryRun,
		Report:     report.binary,
	}.Run()
	if err != nil {
		return err
	}

	var saveErr error
	if result.InstallDirMayChange() {
		if _, err := store.Set(config.InstallDir.Name(), dir); err != nil {
			saveErr = fmt.Errorf("saving config: %w", err)
		}
	}
	// The Binaries have moved by now, so they are reported even when the
	// config could not be saved.
	if err := errors.Join(saveErr, report.finish(result, saveErr)); err != nil {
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
	// errOut is where notes go.
	errOut io.Writer
}

// binary writes what the Relocation did with b as text. Use it as
// relocate.Relocation.Report.
func (r *relocateReport) binary(b relocate.BinaryResult) {
	if r.json {
		return
	}
	switch b.Status {
	case relocate.WouldMove:
		r.status(status.DryRun, "Would move %s: %s -> %s", b.Label(), b.From, b.To)
	case relocate.Moved:
		r.status(status.Moved, "Moved %s: %s -> %s", b.Label(), b.From, b.To)
	case relocate.InPlace:
		r.status(status.Settled, "Already in place %s: %s", b.Label(), b.From)
	case relocate.Missing:
		r.status(status.Warning, "Skipped %s: %s is missing", b.Label(), cmp.Or(b.From, "the recorded path"))
	case relocate.Conflict:
		r.status(status.Failed, "Skipped %s: conflict, %s already exists", b.Label(), b.To)
	case relocate.Invalid:
		r.status(status.Failed, "Skipped %s: %v", b.Label(), b.Err)
	case relocate.Failed:
		r.status(status.Failed, "Failed %s: %v", b.Label(), b.Err)
	case relocate.RemoveFailed:
		r.failedWithHint("remove", removalHint(b), "Moved %s: %s -> %s, but the old copy could not be removed: %v", b.Label(), b.From, b.To, b.Err)
	}
}

// finish ends the report of the Relocation that produced result: it writes
// the Result as JSON, or says as text what became of the configured Install
// directory, and notes what keeps Binaries from being run by name. saveErr is
// the error saving the config with the new Install directory, or nil when it
// was saved or was not to change. finish returns the first error writing any of
// the report but those notes.
func (r *relocateReport) finish(result relocate.Result, saveErr error) error {
	updated := result.InstallDirMayChange() && saveErr == nil
	return r.liveReport.finish(newRelocationJSON(result, updated), func() {
		switch {
		case result.DryRun:
			r.status(status.DryRun, "Would set installDir to %s", result.InstallDir)
		case !result.InstallDirMayChange():
			r.status(status.Warning, "installDir was not changed because some binaries could not be moved; fix them and run relocate again")
		case saveErr != nil:
			r.status(status.Warning, "installDir was not changed because the config could not be saved; fix that and run relocate again")
		default:
			r.status(status.Configured, "Set installDir to %s", result.InstallDir)
		}
		var notes lookupNotes
		notes.write(r.errOut, result.Lookup)
	})
}

// relocationJSON is the JSON form of a whole Relocation.
type relocationJSON struct {
	DryRun            bool                  `json:"dryRun"`
	InstallDir        string                `json:"installDir"`
	InstallDirUpdated bool                  `json:"installDirUpdated"`
	Binaries          []relocatedBinaryJSON `json:"binaries"`
	lookupJSON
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
		lookupJSON:        newLookupJSON(result.Lookup),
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
// Relocation moved but could not clean up after. It returns nothing for any
// other Binary, and on Windows.
func removalHint(b relocate.BinaryResult) string {
	if b.Status != relocate.RemoveFailed {
		return ""
	}
	return systemSudo().RemoveCommand(b.From)
}

func init() {
	rootCmd.AddCommand(relocateCmd)
	relocateCmd.Flags().Bool("dry-run", false, "show what would be moved without changing anything")
	addFormatFlag(relocateCmd, outputFormats)
}
