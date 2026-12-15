// Package relocate performs a Relocation: it moves every Binary recorded in
// History to a new Install directory. For each Binary it installs a new copy
// there, records the new path in History and removes the old copy. It writes
// no output and reads nothing but what a Relocation is given: it reports
// each Binary's result as it is produced, and returns the whole Result,
// which says whether the configured Install directory may now change and which
// Binaries in the new one cannot be run by name.
package relocate

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/install"
	"github.com/JakeTRogers/getRelease/v2/internal/lookup"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
)

// Relocation is one Relocation and everything it works with.
type Relocation struct {
	// History is the opened History whose Binaries are moved and whose
	// recorded paths follow them.
	History *history.History
	// Installer puts the new copy of one Binary on disk.
	Installer install.Installer
	// Remove deletes one file: the old copy of a Binary that moved, or a new
	// copy whose move could not be recorded. install.Remover does it by the
	// sudo rule.
	Remove func(path string) error
	// Path is the PATH that the Binaries in the new Install directory, or in
	// a dry run that directory, are looked up on.
	Path lookup.Path
	// InstallDir is the new Install directory, as an absolute path.
	InstallDir string
	// DryRun reports what a Relocation would do and changes nothing.
	DryRun bool
	// Report, when set, is told each Binary's result as it is produced, so a
	// caller can show a long Relocation while it runs.
	Report func(BinaryResult)
}

// Status is what a Relocation did with one Binary.
type Status string

const (
	// Moved: the Binary is in the new Install directory, History records it
	// there and the old copy is gone.
	Moved Status = "moved"
	// WouldMove: a dry run found nothing in the way of moving the Binary.
	WouldMove Status = "would-move"
	// Missing: the Binary is not on disk, so there is nothing to move. It
	// stays in History as it was.
	Missing Status = "missing"
	// InPlace: the Binary is already in the new Install directory.
	InPlace Status = "in-place"
	// Conflict: something else is already at the Binary's path in the new
	// Install directory. It is never overwritten, so the Binary stays where
	// it was.
	Conflict Status = "conflict"
	// Invalid: History cannot be trusted on the Binary: its recorded install
	// path fails History's check, or its Install-as name would place it
	// outside the new Install directory. Nothing was touched.
	Invalid Status = "invalid"
	// Failed: the Binary could not be moved. It is where it was, and so is
	// its recorded path.
	Failed Status = "failed"
	// RemoveFailed: the Binary is in the new Install directory and History
	// records it there, but the old copy at From could not be removed.
	RemoveFailed Status = "remove-failed"
)

// blocks reports whether a Binary with this Status was left outside the new
// Install directory because of a problem, so that the configured Install
// directory must not move there yet. A failed removal does not block: the
// Binary is already in place.
func (s Status) blocks() bool {
	return s == Conflict || s == Invalid || s == Failed
}

// needsAttention reports whether a Binary with this Status needs the user to
// act.
func (s Status) needsAttention() bool {
	return s.blocks() || s == RemoveFailed
}

// inInstallDir reports whether a Binary with this Status is in the new Install
// directory, or would be had this not been a dry run.
func (s Status) inInstallDir() bool {
	return s == Moved || s == RemoveFailed || s == InPlace || s == WouldMove
}

// BinaryResult is what a Relocation did with one Binary.
type BinaryResult struct {
	// Host, Owner and Repo name the Binary's Package. Host is never empty.
	Host  string
	Owner string
	Repo  string
	// Binary is the Binary's display name.
	Binary string
	// From is the install path History recorded before the Relocation.
	From string
	// To is the Binary's path in the new Install directory. It is empty when
	// the Binary has no recorded path or is Invalid.
	To     string
	Status Status
	// Err says why, when the Status is a failure.
	Err error
}

// Label names the Binary's Package for people: owner/repo, prefixed with its
// Host when that is not github.com.
func (b BinaryResult) Label() string {
	return history.PackageLabel(b.Host, b.Owner, b.Repo)
}

// stopped returns b as the result of a Binary that err stopped with status.
func (b BinaryResult) stopped(status Status, err error) BinaryResult {
	b.Status, b.Err = status, err
	return b
}

// Result is what a whole Relocation did.
type Result struct {
	// InstallDir is the new Install directory.
	InstallDir string
	// DryRun reports that nothing was changed.
	DryRun bool
	// Binaries holds the result for every Binary in History, in recorded
	// order.
	Binaries []BinaryResult
	// Lookup is what keeps the Binaries in the new Install directory from
	// being run by name: those that are Shadowed or not on PATH. A dry run
	// looks only for that directory on PATH: without it, every Binary that
	// would be there is not on PATH, and none is ever Shadowed.
	Lookup lookup.Findings
}

// InstallDirMayChange reports whether the configured Install directory should
// now become InstallDir.
func (r Result) InstallDirMayChange() bool {
	return !r.DryRun && !slices.ContainsFunc(r.Binaries, func(b BinaryResult) bool { return b.Status.blocks() })
}

// NeedsAttention reports whether any Binary needs the user to act.
func (r Result) NeedsAttention() bool {
	return slices.ContainsFunc(r.Binaries, func(b BinaryResult) bool { return b.Status.needsAttention() })
}

// pathsInInstallDir returns the paths of the Binaries that are in the new
// Install directory, or would be after a dry run. A file that several Packages
// share is in it once.
func (r Result) pathsInInstallDir() []string {
	var paths []string
	for _, b := range r.Binaries {
		if b.Status.inInstallDir() && !slices.Contains(paths, b.To) {
			paths = append(paths, b.To)
		}
	}
	return paths
}

// Run performs the Relocation. The error it returns is one that stops the
// Relocation before any Binary is looked at, and comes with no Result; what
// happened to each Binary, a failure included, is in the Result.
func (r Relocation) Run() (Result, error) {
	if err := r.prepareInstallDir(); err != nil {
		return Result{}, err
	}
	result := Result{InstallDir: r.InstallDir, DryRun: r.DryRun, Binaries: []BinaryResult{}}
	run := running{Relocation: r, moved: map[string]string{}}
	// The Packages are the ones History held when the Relocation started: a
	// move repoints the Binaries of later Packages too.
	for _, pkg := range r.History.Packages() {
		for _, bin := range pkg.Binaries {
			res := run.relocate(pkg, bin)
			result.Binaries = append(result.Binaries, res)
			if r.Report != nil {
				r.Report(res)
			}
		}
	}
	// A later move can remove the file that Shadowed an earlier Binary, so
	// nothing is looked up before every move is over.
	result.Lookup = r.lookUp(result.pathsInInstallDir())
	return result, nil
}

// lookUp returns what keeps the Binaries at installPaths, in the new Install
// directory, from being run by name. In a dry run they are not all there to
// look up yet, so it only finds out whether that directory is on PATH.
func (r Relocation) lookUp(installPaths []string) lookup.Findings {
	switch {
	case !r.DryRun:
		return r.Path.Check(installPaths)
	case r.Path.Lacks(r.InstallDir):
		return lookup.Findings{NotOnPath: installPaths}
	default:
		return lookup.Findings{}
	}
}

// prepareInstallDir makes sure the new Install directory is a directory,
// creating it unless this is a dry run.
func (r Relocation) prepareInstallDir() error {
	info, err := os.Stat(r.InstallDir)
	switch {
	case err == nil && !info.IsDir():
		return fmt.Errorf("%s is not a directory", r.InstallDir)
	case err == nil || r.DryRun:
		return nil
	}
	if err := os.MkdirAll(r.InstallDir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", r.InstallDir, err)
	}
	return nil
}

// running is one Relocation while it runs.
type running struct {
	Relocation
	// moved maps the old path of each file moved so far, or that a dry run
	// would have moved, to its new path. Packages that installed the same
	// name share one file, and History repoints every Binary recorded at a
	// path at once, so the Binaries that come later follow the file instead
	// of looking for it where it no longer is.
	moved map[string]string
}

// relocate moves one Binary.
func (r running) relocate(pkg history.Package, bin history.Binary) BinaryResult {
	res := BinaryResult{
		Host:   pkg.EffectiveHost(),
		Owner:  pkg.Owner,
		Repo:   pkg.Repo,
		Binary: bin.DisplayName(),
		From:   bin.InstallPath,
	}
	if bin.InstallPath == "" {
		res.Status = Missing
		return res
	}
	// History is a plain file, so what it records is not trusted: neither
	// the path the Binary is moved from, nor the name it is moved to.
	if err := bin.CheckInstallPath(); err != nil {
		return res.stopped(Invalid, err)
	}
	if to, ok := r.moved[res.From]; ok {
		res.To, res.Status = to, r.movedStatus()
		return res
	}
	recorded := cmp.Or(bin.InstalledAs, filepath.Base(bin.InstallPath))
	name, err := platform.ValidateInstallName(recorded)
	if err != nil {
		return res.stopped(Invalid, fmt.Errorf("invalid Install-as name %q: %w", recorded, err))
	}
	res.To = filepath.Join(r.InstallDir, name)

	onDisk, err := bin.OnDisk()
	if err != nil {
		return res.stopped(Failed, err)
	}
	if !onDisk {
		res.Status = Missing
		return res
	}
	if res.From == res.To {
		res.Status = InPlace
		return res
	}
	if r.taken(res.To) {
		res.Status = Conflict
		return res
	}
	if r.DryRun {
		r.moved[res.From] = res.To
		res.Status = WouldMove
		return res
	}
	return r.move(res)
}

// movedStatus is the Status of a Binary whose file went to the new Install
// directory, or would in a dry run.
func (r running) movedStatus() Status {
	if r.DryRun {
		return WouldMove
	}
	return Moved
}

// taken reports whether something is at path, a link that leads nowhere
// included, or would be once the moves a dry run has planned were made.
func (r running) taken(path string) bool {
	if _, err := os.Lstat(path); err == nil {
		return true
	}
	for _, to := range r.moved {
		if to == path {
			return true
		}
	}
	return false
}

// move installs the new copy of the Binary res describes, records its new
// path in History and removes the old copy.
func (r running) move(res BinaryResult) BinaryResult {
	old, err := os.Lstat(res.From)
	if err != nil {
		return res.stopped(Failed, err)
	}
	// Install from the file a linked Binary points at, so an installer that
	// links, such as `ln -s {source} {target}`, does not link to the old
	// link that is about to be removed.
	source, err := filepath.EvalSymlinks(res.From)
	if err != nil {
		return res.stopped(Failed, fmt.Errorf("resolving %s: %w", res.From, err))
	}
	if err := install.ForInstalled(r.Installer).Install(source, res.To); err != nil {
		return res.stopped(Failed, fmt.Errorf("installing %s: %w", res.To, err))
	}
	if err := checkIndependentCopy(res.To, old); err != nil {
		return r.undo(res, err)
	}
	// History is saved before the old copy goes, so a Relocation that stops
	// here leaves a Binary that History still finds.
	recorded, err := r.History.MoveBinary(res.From, res.To)
	if err != nil {
		return r.undo(res, err)
	}
	if !recorded {
		return r.undo(res, errors.New("the Binary is no longer in History"))
	}
	r.moved[res.From] = res.To
	if err := r.Remove(res.From); err != nil {
		return res.stopped(RemoveFailed, err)
	}
	res.Status = Moved
	return res
}

// checkIndependentCopy reports an error unless the new copy at to is usable
// and will stay usable once the old file, described by old, is removed: a
// symbolic link that resolves to that file would be left dangling.
func checkIndependentCopy(to string, old fs.FileInfo) error {
	target, err := os.Stat(to)
	if err != nil {
		return fmt.Errorf("the new copy is not usable: %w", err)
	}
	link, err := os.Lstat(to)
	if err != nil {
		return fmt.Errorf("the new copy is not usable: %w", err)
	}
	if link.Mode()&fs.ModeSymlink != 0 && os.SameFile(target, old) {
		return errors.New("installCommand linked the new copy to the old one instead of copying it, so removing the old copy would break it; use an installCommand that copies")
	}
	return nil
}

// undo removes the new copy of a Binary whose move cause stopped, so that
// running the Relocation again starts clean instead of finding a Conflict.
func (r running) undo(res BinaryResult, cause error) BinaryResult {
	if err := r.Remove(res.To); err != nil && !errors.Is(err, fs.ErrNotExist) {
		cause = fmt.Errorf("%w; the new copy at %s could not be removed: %w", cause, res.To, err)
	}
	return res.stopped(Failed, cause)
}
