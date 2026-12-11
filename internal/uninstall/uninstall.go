// Package uninstall performs an Uninstall: it deletes a Package's Binaries
// from disk and removes the Package from History. It checks every recorded
// install path before it deletes anything. It writes no output and reads
// nothing but what an Uninstall is given: it reports each Binary's result as
// it is produced, and returns the whole Result.
package uninstall

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"syscall"

	"github.com/JakeTRogers/getRelease/v2/internal/history"
)

// Uninstall is one Uninstall and everything it works with.
type Uninstall struct {
	// History is the opened History that the Package is removed from.
	History *history.History
	// Package is the Package to uninstall, as History resolved it.
	Package history.Package
	// Remove deletes the file or link at a path. install.Remover does it by
	// the sudo rule.
	Remove func(path string) error
	// DryRun reports what an Uninstall would do and changes nothing.
	DryRun bool
	// Report, when set, is told each Binary's result as it is produced.
	Report func(BinaryResult)
}

// Status is what an Uninstall did with one Binary.
type Status string

const (
	// Deleted: the Binary is gone from disk. When it was a link, what it
	// pointed at was left alone.
	Deleted Status = "deleted"
	// WouldDelete: a dry run would have tried to delete the Binary.
	WouldDelete Status = "would-delete"
	// Missing: the Binary is not on disk, or has no recorded path, so there
	// is nothing to delete.
	Missing Status = "missing"
	// Kept: another Package records a Binary at the same path, so the file
	// stays.
	Kept Status = "kept"
	// Failed: the Binary could not be deleted.
	Failed Status = "failed"
)

// BinaryResult is what an Uninstall did with one Binary.
type BinaryResult struct {
	// Binary is the Binary's display name.
	Binary string
	// Path is the recorded install path. It is empty when none is recorded.
	Path   string
	Status Status
	// KeptFor names the other Packages that record Path, when the Status is
	// Kept.
	KeptFor []string
	// Err says why, when the Status is Failed.
	Err error
}

// Result is what a whole Uninstall did.
type Result struct {
	// Package is the Package as History had it before the Uninstall.
	Package history.Package
	// DryRun reports that nothing was changed.
	DryRun bool
	// Removed reports that the Package was removed from History.
	Removed bool
	// Binaries holds the result for every Binary of the Package, in recorded
	// order.
	Binaries []BinaryResult
	// Err says why the Package could not be removed from History although
	// none of its Binaries failed.
	Err error
}

// BinaryFailed reports whether any Binary could not be deleted.
func (r Result) BinaryFailed() bool {
	return slices.ContainsFunc(r.Binaries, func(b BinaryResult) bool { return b.Status == Failed })
}

// Run performs the Uninstall. The error it returns is one that refuses the
// Package before anything is deleted, and comes with no Result; what happened
// after that, a failure included, is in the Result.
func (u Uninstall) Run() (Result, error) {
	for _, bin := range u.Package.Binaries {
		if err := checkPath(bin); err != nil {
			return Result{}, fmt.Errorf("%s was not uninstalled, and nothing was deleted: %w; correct the path with 'getRelease history edit', or remove the Package from history and leave its binaries on disk with 'getRelease history remove %s'",
				u.Package.Label(), err, u.History.TargetFor(u.Package))
		}
	}

	result := Result{Package: u.Package, DryRun: u.DryRun, Binaries: []BinaryResult{}}
	// A path that is recorded twice names one file, which is handled once.
	done := map[string]BinaryResult{}
	for _, bin := range u.Package.Binaries {
		res, ok := done[bin.InstallPath]
		if !ok {
			res = u.delete(bin.InstallPath)
			done[bin.InstallPath] = res
		}
		res.Binary, res.Path = bin.DisplayName(), bin.InstallPath
		result.Binaries = append(result.Binaries, res)
		if u.Report != nil {
			u.Report(res)
		}
	}

	if !u.DryRun && !result.BinaryFailed() {
		result.Err = u.History.Remove(u.Package)
		result.Removed = result.Err == nil
	}
	return result, nil
}

// checkPath refuses a Binary whose recorded path may not be deleted: one that
// fails History's check, or a directory, which os.Remove deletes when it is
// empty. A Binary with no recorded path has nothing to refuse, and one that
// cannot be examined is left for its deletion to find out about.
func checkPath(bin history.Binary) error {
	if bin.InstallPath == "" {
		return nil
	}
	if err := bin.CheckInstallPath(); err != nil {
		return err
	}
	if info, err := os.Lstat(bin.InstallPath); err == nil && info.IsDir() {
		return fmt.Errorf("binary %s: %s is a directory", bin.DisplayName(), bin.InstallPath)
	}
	return nil
}

// delete deletes the file or link at path, unless another Package needs it or
// this is a dry run.
func (u Uninstall) delete(path string) BinaryResult {
	if path == "" {
		return BinaryResult{Status: Missing}
	}
	// Lstat, unlike history.Binary.OnDisk, finds a link that leads nowhere.
	// Any other error does not show that the Binary is missing.
	if _, err := os.Lstat(path); nothingThere(err) {
		return BinaryResult{Status: Missing}
	}
	if others := u.History.OthersAt(path, u.Package); len(others) != 0 {
		labels := make([]string, len(others))
		for i, p := range others {
			labels[i] = p.Label()
		}
		return BinaryResult{Status: Kept, KeptFor: labels}
	}
	if u.DryRun {
		return BinaryResult{Status: WouldDelete}
	}
	err := u.Remove(path)
	switch {
	case nothingThere(err):
		return BinaryResult{Status: Missing}
	case err != nil:
		return BinaryResult{Status: Failed, Err: err}
	}
	return BinaryResult{Status: Deleted}
}

// nothingThere reports whether err, met looking for a file or deleting it,
// shows that there is none. A file in the place of one of its parent
// directories shows that too: the error is then ENOTDIR, except on Windows,
// where it is an fs.ErrNotExist.
func nothingThere(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}
