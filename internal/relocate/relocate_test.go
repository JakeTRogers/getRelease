package relocate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/history/historytest"
	"github.com/JakeTRogers/getRelease/v2/internal/install"
	"github.com/JakeTRogers/getRelease/v2/internal/lookup"
	"github.com/JakeTRogers/getRelease/v2/internal/lookup/lookuptest"
)

const script = "#!/bin/sh\nexit 0\n"

// fixture is one Relocation in a temporary directory: a History file, an
// old directory the recorded Binaries live in, and a new Install directory
// that does not exist yet.
type fixture struct {
	t      *testing.T
	oldDir string
	newDir string
	// otherDir is for files getRelease did not install. It does not exist
	// yet either.
	otherDir    string
	historyPath string
	// installer and remove are what the Relocation is given: a copying
	// installer and os.Remove unless a test replaces them.
	installer install.Installer
	remove    func(path string) error
	// path holds the directories on PATH, first to last: the new Install
	// directory, unless a test changes it.
	path []string
	// reported are the results reported while the Relocation ran.
	reported []BinaryResult
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	return &fixture{
		t:           t,
		oldDir:      filepath.Join(root, "old"),
		newDir:      filepath.Join(root, "new"),
		otherDir:    filepath.Join(root, "other"),
		historyPath: filepath.Join(root, "data", "history.json"),
		installer:   &install.CopyInstaller{},
		remove:      os.Remove,
		path:        []string{filepath.Join(root, "new")},
	}
}

// old returns the path of name in the old directory, new its path in the new
// Install directory and other its path in the directory of other files.
func (f *fixture) old(name string) string   { return filepath.Join(f.oldDir, name) }
func (f *fixture) new(name string) string   { return filepath.Join(f.newDir, name) }
func (f *fixture) other(name string) string { return filepath.Join(f.otherDir, name) }

// record writes pkgs as the History file.
func (f *fixture) record(pkgs ...history.Package) {
	f.t.Helper()
	historytest.Write(f.t, f.historyPath, pkgs...)
}

// relocate runs a Relocation into the new Install directory over the History
// file as it is now.
func (f *fixture) relocate(dryRun bool) (Result, error) {
	f.t.Helper()
	h, err := history.Open(f.historyPath)
	if err != nil {
		f.t.Fatalf("open History: %v", err)
	}
	f.reported = nil
	return Relocation{
		History:    h,
		Installer:  f.installer,
		Remove:     f.remove,
		Path:       lookuptest.Path(f.path...),
		InstallDir: f.newDir,
		DryRun:     dryRun,
		Report:     func(b BinaryResult) { f.reported = append(f.reported, b) },
	}.Run()
}

// mustRelocate runs a Relocation that must not fail as a whole.
func (f *fixture) mustRelocate(dryRun bool) Result {
	f.t.Helper()
	result, err := f.relocate(dryRun)
	if err != nil {
		f.t.Fatalf("Run() error: %v", err)
	}
	if !slices.EqualFunc(f.reported, result.Binaries, sameResult) {
		f.t.Errorf("reported %+v while running, want what Run returned: %+v", f.reported, result.Binaries)
	}
	return result
}

// sameResult compares two results, their errors by message.
func sameResult(a, b BinaryResult) bool {
	aErr, bErr := "", ""
	if a.Err != nil {
		aErr = a.Err.Error()
	}
	if b.Err != nil {
		bErr = b.Err.Error()
	}
	a.Err, b.Err = nil, nil
	return a == b && aErr == bErr
}

// recordedPaths returns the install path of every Binary in the History
// file, in recorded order.
func (f *fixture) recordedPaths() []string {
	f.t.Helper()
	h, err := history.Open(f.historyPath)
	if err != nil {
		f.t.Fatalf("reopen History: %v", err)
	}
	var paths []string
	for _, pkg := range h.Packages() {
		for _, bin := range pkg.Binaries {
			paths = append(paths, bin.InstallPath)
		}
	}
	return paths
}

// assertRecorded checks the install paths the History file holds.
func (f *fixture) assertRecorded(want ...string) {
	f.t.Helper()
	if got := f.recordedPaths(); !slices.Equal(got, want) {
		f.t.Errorf("recorded install paths = %q, want %q", got, want)
	}
}

// pkg returns the Package owner/repo with one Binary, name, recorded at
// path.
func pkg(owner, repo, name, path string) history.Package {
	return history.Package{
		ID:       owner + "-" + repo,
		Owner:    owner,
		Repo:     repo,
		Tag:      "v1.0.0",
		Binaries: []history.Binary{{Name: name, InstalledAs: name, InstallPath: path}},
	}
}

// writeBinary writes an executable file at path, creating its directory.
func writeBinary(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// assertExists checks whether anything, a dangling link included, is at
// path.
func assertExists(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Lstat(path)
	if got := err == nil; got != want {
		t.Errorf("%s exists = %v, want %v", path, got, want)
	}
}

// installerFunc is an installer made of a function.
type installerFunc func(source, target string) error

func (fn installerFunc) Install(source, target string) error { return fn(source, target) }

// statuses returns the Status of each of r's Binaries.
func statuses(r Result) []Status {
	out := make([]Status, len(r.Binaries))
	for i, b := range r.Binaries {
		out[i] = b.Status
	}
	return out
}

func TestRunMovesRecordedBinaries(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeBinary(t, f.old("tool"))
	f.record(pkg("acme", "tool", "tool", f.old("tool")))

	result := f.mustRelocate(false)

	want := []BinaryResult{{Host: "github.com", Owner: "acme", Repo: "tool", Binary: "tool", From: f.old("tool"), To: f.new("tool"), Status: Moved}}
	if !slices.EqualFunc(result.Binaries, want, sameResult) {
		t.Errorf("Binaries = %+v, want %+v", result.Binaries, want)
	}
	if data, err := os.ReadFile(f.new("tool")); err != nil || string(data) != script {
		t.Errorf("new copy = %q (%v), want the Binary", data, err)
	}
	assertExists(t, f.old("tool"), false)
	f.assertRecorded(f.new("tool"))
	if result.InstallDir != f.newDir || result.DryRun {
		t.Errorf("result names %q, dry run %v; want %q, a real run", result.InstallDir, result.DryRun, f.newDir)
	}
	if !result.InstallDirMayChange() || result.NeedsAttention() {
		t.Errorf("InstallDirMayChange() = %v, NeedsAttention() = %v; want true, false", result.InstallDirMayChange(), result.NeedsAttention())
	}
}

func TestRunSkipsBinariesNotOnDisk(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// path returns the recorded path of the Binary that is not on disk.
		path func(t *testing.T, f *fixture) string
	}{
		{name: "nothing at the recorded path", path: func(_ *testing.T, f *fixture) string { return f.old("gone") }},
		{name: "no recorded path", path: func(*testing.T, *fixture) string { return "" }},
		{name: "a link that leads nowhere", path: func(t *testing.T, f *fixture) string {
			if err := os.MkdirAll(f.oldDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(f.oldDir, "removed-download"), f.old("gone")); err != nil {
				t.Fatal(err)
			}
			return f.old("gone")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			writeBinary(t, f.old("present"))
			gone := tt.path(t, f)
			f.record(pkg("acme", "gone", "gone", gone), pkg("acme", "present", "present", f.old("present")))

			result := f.mustRelocate(false)

			if got, want := statuses(result), []Status{Missing, Moved}; !slices.Equal(got, want) {
				t.Errorf("statuses = %v, want %v", got, want)
			}
			if got := result.Binaries[0]; got.From != gone || got.Err != nil {
				t.Errorf("missing Binary = %+v, want it reported from %q without an error", got, gone)
			}
			f.assertRecorded(gone, f.new("present"))
			assertExists(t, f.new("gone"), false)
			if !result.InstallDirMayChange() || result.NeedsAttention() {
				t.Errorf("InstallDirMayChange() = %v, NeedsAttention() = %v; want a missing Binary not to block", result.InstallDirMayChange(), result.NeedsAttention())
			}
		})
	}
}

// assertBlocked checks that result keeps the Install directory where it is
// and asks for the user's attention.
func assertBlocked(t *testing.T, result Result) {
	t.Helper()
	if result.InstallDirMayChange() || !result.NeedsAttention() {
		t.Errorf("InstallDirMayChange() = %v, NeedsAttention() = %v; want false, true", result.InstallDirMayChange(), result.NeedsAttention())
	}
}

func TestRunFailsBinaryThatCannotBeExamined(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// A name longer than any filesystem allows cannot be examined, even when
	// the tests run as root.
	unreadable := f.old(strings.Repeat("x", 300))
	if err := os.MkdirAll(f.oldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	f.record(pkg("acme", "tool", "tool", unreadable))

	result := f.mustRelocate(false)

	if got := result.Binaries[0]; got.Status != Failed || got.Err == nil {
		t.Errorf("Binary = %+v, want status %s with the error examining it", got, Failed)
	}
	f.assertRecorded(unreadable)
	assertBlocked(t, result)
}

// Looking for a Binary fails when a file is in the place of its directory. The
// Relocation reports that, although the Binary counts as gone everywhere else.
func TestRunFailsBinaryUnderAFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeBinary(t, f.old("file"))
	underFile := filepath.Join(f.old("file"), "tool")
	f.record(pkg("acme", "tool", "tool", underFile))

	result := f.mustRelocate(false)

	if got := result.Binaries[0]; got.Status != Failed || got.Err == nil {
		t.Errorf("Binary = %+v, want status %s with the error examining it", got, Failed)
	}
	f.assertRecorded(underFile)
	assertBlocked(t, result)
}

func TestRunRefusesBinariesHistoryCannotBeTrustedOn(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// binary returns the recorded Binary, given the path of a file that
		// is on disk.
		binary  func(f *fixture, onDisk string) history.Binary
		wantErr string
	}{
		{
			name: "a relative install path",
			binary: func(*fixture, string) history.Binary {
				return history.Binary{Name: "tool", InstalledAs: "tool", InstallPath: "testdata/tool"}
			},
			wantErr: "not absolute",
		},
		{
			name: "an install path that ends in the parent directory",
			binary: func(f *fixture, _ string) history.Binary {
				return history.Binary{Name: "tool", InstalledAs: "tool", InstallPath: f.oldDir + "/sub/.."}
			},
			wantErr: "invalid Install-as name",
		},
		{
			name: "an Install-as name that leaves the new Install directory",
			binary: func(_ *fixture, onDisk string) history.Binary {
				return history.Binary{Name: "tool", InstalledAs: "../escaped", InstallPath: onDisk}
			},
			wantErr: `invalid Install-as name "../escaped"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			writeBinary(t, f.old("tool"))
			writeBinary(t, filepath.Join(f.oldDir, "sub", "keep"))
			f.installer = installerFunc(func(source, target string) error {
				t.Errorf("installed %s at %s, want nothing installed", source, target)
				return nil
			})
			bin := tt.binary(f, f.old("tool"))
			untrusted := pkg("acme", "tool", "tool", "")
			untrusted.Binaries = []history.Binary{bin}
			f.record(untrusted)

			result := f.mustRelocate(false)

			got := result.Binaries[0]
			if got.Status != Invalid || got.To != "" || got.From != bin.InstallPath {
				t.Errorf("Binary = %+v, want status %s from %q with no destination", got, Invalid, bin.InstallPath)
			}
			if got.Err == nil || !strings.Contains(got.Err.Error(), tt.wantErr) {
				t.Errorf("Err = %v, want it to say %q", got.Err, tt.wantErr)
			}
			assertExists(t, filepath.Join(filepath.Dir(f.newDir), "escaped"), false)
			assertExists(t, f.old("tool"), true)
			f.assertRecorded(bin.InstallPath)
			assertBlocked(t, result)
		})
	}
}

func TestRunNeverOverwritesWhatIsAtTheNewPath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		dryRun bool
		// occupy puts something at path, and unchanged checks it is still
		// what was put there.
		occupy    func(t *testing.T, path string)
		unchanged func(t *testing.T, path string)
	}{
		{name: "another file", occupy: writeOther, unchanged: assertOther},
		{name: "another file, in a dry run", dryRun: true, occupy: writeOther, unchanged: assertOther},
		{
			name: "a link that leads nowhere",
			occupy: func(t *testing.T, path string) {
				if err := os.Symlink(path+".gone", path); err != nil {
					t.Fatal(err)
				}
			},
			unchanged: func(t *testing.T, path string) {
				if got, err := os.Readlink(path); err != nil || got != path+".gone" {
					t.Errorf("link at %s points at %q (%v), want it untouched", path, got, err)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			writeBinary(t, f.old("tool"))
			f.record(pkg("acme", "tool", "tool", f.old("tool")))
			if err := os.MkdirAll(f.newDir, 0o755); err != nil {
				t.Fatal(err)
			}
			tt.occupy(t, f.new("tool"))

			result := f.mustRelocate(tt.dryRun)

			if got := result.Binaries[0]; got.Status != Conflict || got.To != f.new("tool") {
				t.Errorf("Binary = %+v, want status %s at %s", got, Conflict, f.new("tool"))
			}
			tt.unchanged(t, f.new("tool"))
			assertExists(t, f.old("tool"), true)
			f.assertRecorded(f.old("tool"))
			assertBlocked(t, result)
		})
	}
}

// writeOther writes a file that is not the Binary at path, and assertOther
// checks it is still there.
func writeOther(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("something else"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func assertOther(t *testing.T, path string) {
	t.Helper()
	if data, err := os.ReadFile(path); err != nil || string(data) != "something else" {
		t.Errorf("%s = %q (%v), want the file that was there", path, data, err)
	}
}

func TestRunLeavesBinariesAlreadyInPlace(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeBinary(t, f.new("tool"))
	f.record(pkg("acme", "tool", "tool", f.new("tool")))
	f.installer = installerFunc(func(source, target string) error {
		t.Errorf("installed %s at %s, want nothing installed", source, target)
		return nil
	})

	result := f.mustRelocate(false)

	if got := result.Binaries[0]; got.Status != InPlace || got.From != f.new("tool") || got.To != f.new("tool") {
		t.Errorf("Binary = %+v, want status %s at %s", got, InPlace, f.new("tool"))
	}
	assertExists(t, f.new("tool"), true)
	f.assertRecorded(f.new("tool"))
	if !result.InstallDirMayChange() || result.NeedsAttention() {
		t.Errorf("InstallDirMayChange() = %v, NeedsAttention() = %v; want true, false", result.InstallDirMayChange(), result.NeedsAttention())
	}
}

// failingFor returns a copying installer that fails for the Binary called
// name.
func failingFor(name string) install.Installer {
	return installerFunc(func(source, target string) error {
		if filepath.Base(target) == name {
			return errors.New("permission denied")
		}
		return (&install.CopyInstaller{}).Install(source, target)
	})
}

func TestRunKeepsBinaryThatCannotBeInstalledAndGoesOn(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeBinary(t, f.old("bad"))
	writeBinary(t, f.old("good"))
	f.record(pkg("acme", "bad", "bad", f.old("bad")), pkg("acme", "good", "good", f.old("good")))
	f.installer = failingFor("bad")

	result := f.mustRelocate(false)

	if got, want := statuses(result), []Status{Failed, Moved}; !slices.Equal(got, want) {
		t.Errorf("statuses = %v, want %v", got, want)
	}
	if err := result.Binaries[0].Err; err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("Err = %v, want the installer's error", err)
	}
	assertExists(t, f.old("bad"), true)
	assertExists(t, f.new("bad"), false)
	assertExists(t, f.old("good"), false)
	assertExists(t, f.new("good"), true)
	f.assertRecorded(f.old("bad"), f.new("good"))
	assertBlocked(t, result)
}

func TestRunAgainFinishesAfterPartialFailure(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeBinary(t, f.old("bad"))
	writeBinary(t, f.old("good"))
	f.record(pkg("acme", "bad", "bad", f.old("bad")), pkg("acme", "good", "good", f.old("good")))
	f.installer = failingFor("bad")
	assertBlocked(t, f.mustRelocate(false))
	f.installer = &install.CopyInstaller{}

	result := f.mustRelocate(false)

	if got, want := statuses(result), []Status{Moved, InPlace}; !slices.Equal(got, want) {
		t.Errorf("statuses = %v, want %v", got, want)
	}
	assertExists(t, f.old("bad"), false)
	assertExists(t, f.old("good"), false)
	f.assertRecorded(f.new("bad"), f.new("good"))
	if !result.InstallDirMayChange() || result.NeedsAttention() {
		t.Errorf("InstallDirMayChange() = %v, NeedsAttention() = %v; want true, false", result.InstallDirMayChange(), result.NeedsAttention())
	}
}

func TestRunRefusesNewCopyLinkedToTheOldOne(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeBinary(t, f.old("tool"))
	f.record(pkg("acme", "tool", "tool", f.old("tool")))
	f.installer = installerFunc(os.Symlink)

	result := f.mustRelocate(false)

	got := result.Binaries[0]
	if got.Status != Failed || got.Err == nil || !strings.Contains(got.Err.Error(), "instead of copying it") {
		t.Errorf("Binary = %+v, want status %s explaining the rejected link", got, Failed)
	}
	assertExists(t, f.old("tool"), true)
	assertExists(t, f.new("tool"), false)
	f.assertRecorded(f.old("tool"))
	assertBlocked(t, result)
}

func TestRunRelinksLinkedBinaryToWhatItPointsAt(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	download := filepath.Join(t.TempDir(), "download", "tool")
	writeBinary(t, download)
	if err := os.MkdirAll(f.oldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(download, f.old("tool")); err != nil {
		t.Fatal(err)
	}
	f.record(pkg("acme", "tool", "tool", f.old("tool")))
	f.installer = installerFunc(os.Symlink)

	result := f.mustRelocate(false)

	if got := statuses(result); !slices.Equal(got, []Status{Moved}) {
		t.Errorf("statuses = %v, want the linked Binary moved: %v", got, result.Binaries[0].Err)
	}
	assertExists(t, f.old("tool"), false)
	want, err := filepath.EvalSymlinks(download)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(f.new("tool")); err != nil || got != want {
		t.Errorf("new link points at %q (%v), want %q", got, err, want)
	}
	f.assertRecorded(f.new("tool"))
}

func TestRunKeepsOldCopyThatCannotBeRemoved(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeBinary(t, f.old("tool"))
	f.record(pkg("acme", "tool", "tool", f.old("tool")))
	f.remove = func(string) error { return fs.ErrPermission }

	result := f.mustRelocate(false)

	got := result.Binaries[0]
	if got.Status != RemoveFailed || !errors.Is(got.Err, fs.ErrPermission) || got.From != f.old("tool") {
		t.Errorf("Binary = %+v, want status %s from %s with the remover's error", got, RemoveFailed, f.old("tool"))
	}
	assertExists(t, f.old("tool"), true)
	assertExists(t, f.new("tool"), true)
	f.assertRecorded(f.new("tool"))
	if !result.InstallDirMayChange() || !result.NeedsAttention() {
		t.Errorf("InstallDirMayChange() = %v, NeedsAttention() = %v; want true, true: the Binary is in place, and its old copy needs removing", result.InstallDirMayChange(), result.NeedsAttention())
	}
}

func TestRunRecordsTheMoveBeforeRemovingTheOldCopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeBinary(t, f.old("tool"))
	f.record(pkg("acme", "tool", "tool", f.old("tool")))
	var removed []string
	f.remove = func(path string) error {
		removed = append(removed, path)
		if got := f.recordedPaths(); !slices.Equal(got, []string{f.new("tool")}) {
			t.Errorf("History file records %q when %s is removed, want the new path already saved", got, path)
		}
		return os.Remove(path)
	}

	f.mustRelocate(false)

	if !slices.Equal(removed, []string{f.old("tool")}) {
		t.Errorf("removed %q, want only the old copy", removed)
	}
}

func TestRunUndoesNewCopyWhenTheMoveCannotBeRecorded(t *testing.T) {
	t.Parallel()

	// breakHistory returns a copying installer that leaves the History file
	// unreadable, so the move that follows cannot be recorded.
	breakHistory := func(t *testing.T, f *fixture) install.Installer {
		return installerFunc(func(source, target string) error {
			if err := os.WriteFile(f.historyPath, []byte("not JSON"), 0o644); err != nil {
				t.Error(err)
			}
			return (&install.CopyInstaller{}).Install(source, target)
		})
	}

	t.Run("the new copy is removed", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		writeBinary(t, f.old("tool"))
		f.record(pkg("acme", "tool", "tool", f.old("tool")))
		f.installer = breakHistory(t, f)

		result := f.mustRelocate(false)

		if got := result.Binaries[0]; got.Status != Failed || got.Err == nil {
			t.Errorf("Binary = %+v, want status %s with the error recording the move", got, Failed)
		}
		assertExists(t, f.old("tool"), true)
		assertExists(t, f.new("tool"), false)
		assertBlocked(t, result)
	})

	t.Run("a new copy that cannot be removed is reported", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		writeBinary(t, f.old("tool"))
		f.record(pkg("acme", "tool", "tool", f.old("tool")))
		f.installer = breakHistory(t, f)
		f.remove = func(string) error { return fs.ErrPermission }

		result := f.mustRelocate(false)

		got := result.Binaries[0]
		if got.Status != Failed || got.Err == nil || !strings.Contains(got.Err.Error(), "the new copy at "+f.new("tool")+" could not be removed") {
			t.Errorf("Binary = %+v, want status %s saying the new copy is still there", got, Failed)
		}
		assertExists(t, f.old("tool"), true)
		assertBlocked(t, result)
	})

	t.Run("another run removed the Package meanwhile", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		writeBinary(t, f.old("first"))
		writeBinary(t, f.old("second"))
		first, second := pkg("acme", "first", "first", f.old("first")), pkg("acme", "second", "second", f.old("second"))
		f.record(first, second)
		// While the first Binary is installed, another run removes the
		// second Package from History.
		f.installer = installerFunc(func(source, target string) error {
			if filepath.Base(target) == "first" {
				f.record(first)
			}
			return (&install.CopyInstaller{}).Install(source, target)
		})

		result := f.mustRelocate(false)

		if got, want := statuses(result), []Status{Moved, Failed}; !slices.Equal(got, want) {
			t.Errorf("statuses = %v, want %v", got, want)
		}
		if err := result.Binaries[1].Err; err == nil || !strings.Contains(err.Error(), "no longer in History") {
			t.Errorf("Err = %v, want it to say the Binary is no longer in History", err)
		}
		assertExists(t, f.old("second"), true)
		assertExists(t, f.new("second"), false)
		f.assertRecorded(f.new("first"))
		assertBlocked(t, result)
	})
}

// untouched returns an installer and a remover that fail the test when they
// are used.
func untouched(t *testing.T) (install.Installer, func(string) error) {
	installer := installerFunc(func(source, target string) error {
		t.Errorf("installed %s at %s, want nothing installed", source, target)
		return nil
	})
	remove := func(path string) error {
		t.Errorf("removed %s, want nothing removed", path)
		return nil
	}
	return installer, remove
}

func TestRunDryRunChangesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeBinary(t, f.old("tool"))
	f.record(pkg("acme", "tool", "tool", f.old("tool")))
	f.installer, f.remove = untouched(t)

	result := f.mustRelocate(true)

	want := []BinaryResult{{Host: "github.com", Owner: "acme", Repo: "tool", Binary: "tool", From: f.old("tool"), To: f.new("tool"), Status: WouldMove}}
	if !slices.EqualFunc(result.Binaries, want, sameResult) {
		t.Errorf("Binaries = %+v, want %+v", result.Binaries, want)
	}
	assertExists(t, f.newDir, false)
	assertExists(t, f.old("tool"), true)
	f.assertRecorded(f.old("tool"))
	if !result.DryRun || result.InstallDirMayChange() || result.NeedsAttention() {
		t.Errorf("DryRun = %v, InstallDirMayChange() = %v, NeedsAttention() = %v; want true, false, false", result.DryRun, result.InstallDirMayChange(), result.NeedsAttention())
	}
}

func TestRunReportsBinariesThatWouldShareANewPath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		dryRun bool
		want   []Status
	}{
		{name: "a real run", want: []Status{Moved, Conflict}},
		{name: "a dry run", dryRun: true, want: []Status{WouldMove, Conflict}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			writeBinary(t, f.old("a/tool"))
			writeBinary(t, f.old("b/tool"))
			f.record(pkg("acme", "first", "tool", f.old("a/tool")), pkg("acme", "second", "tool", f.old("b/tool")))

			result := f.mustRelocate(tt.dryRun)

			if got := statuses(result); !slices.Equal(got, tt.want) {
				t.Errorf("statuses = %v, want %v", got, tt.want)
			}
			assertExists(t, f.old("b/tool"), true)
			assertBlocked(t, result)
		})
	}
}

// sharing returns two Packages, the same repository on two Hosts, that
// installed the same name and so share the one file at path.
func sharing(path string) []history.Package {
	enterprise := pkg("acme", "tool", "tool", path)
	enterprise.ID = "enterprise"
	enterprise.Host = "acme.ghe.com"
	return []history.Package{pkg("acme", "tool", "tool", path), enterprise}
}

func TestRunMovesFileSharedByBinariesOnce(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		dryRun bool
		want   Status
		// wantRecorded is where History records both Binaries afterwards.
		wantRecorded func(f *fixture) string
		wantInstalls int
	}{
		{name: "a real run", want: Moved, wantRecorded: func(f *fixture) string { return f.new("tool") }, wantInstalls: 1},
		{name: "a dry run", dryRun: true, want: WouldMove, wantRecorded: func(f *fixture) string { return f.old("tool") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			writeBinary(t, f.old("tool"))
			f.record(sharing(f.old("tool"))...)
			installs := 0
			f.installer = installerFunc(func(source, target string) error {
				installs++
				return (&install.CopyInstaller{}).Install(source, target)
			})

			result := f.mustRelocate(tt.dryRun)

			want := []BinaryResult{
				{Host: "github.com", Owner: "acme", Repo: "tool", Binary: "tool", From: f.old("tool"), To: f.new("tool"), Status: tt.want},
				{Host: "acme.ghe.com", Owner: "acme", Repo: "tool", Binary: "tool", From: f.old("tool"), To: f.new("tool"), Status: tt.want},
			}
			if !slices.EqualFunc(result.Binaries, want, sameResult) {
				t.Errorf("Binaries = %+v, want %+v", result.Binaries, want)
			}
			if got := result.Binaries[1].Label(); got != "acme.ghe.com/acme/tool" {
				t.Errorf("Label() = %q, want the Package named with its Host", got)
			}
			if installs != tt.wantInstalls {
				t.Errorf("installed %d time(s), want %d", installs, tt.wantInstalls)
			}
			f.assertRecorded(tt.wantRecorded(f), tt.wantRecorded(f))
			if result.NeedsAttention() || result.InstallDirMayChange() == tt.dryRun {
				t.Errorf("NeedsAttention() = %v, InstallDirMayChange() = %v; want false, %v", result.NeedsAttention(), result.InstallDirMayChange(), !tt.dryRun)
			}
		})
	}
}

func TestRunWithEmptyHistoryLetsTheInstallDirChange(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	result := f.mustRelocate(false)

	if result.Binaries == nil || len(result.Binaries) != 0 {
		t.Errorf("Binaries = %#v, want an empty list", result.Binaries)
	}
	if info, err := os.Stat(f.newDir); err != nil || !info.IsDir() {
		t.Errorf("new Install directory = %v (%v), want it created", info, err)
	}
	if !result.InstallDirMayChange() || result.NeedsAttention() {
		t.Errorf("InstallDirMayChange() = %v, NeedsAttention() = %v; want true, false", result.InstallDirMayChange(), result.NeedsAttention())
	}
}

func TestRunRefusesFileAsTheInstallDir(t *testing.T) {
	t.Parallel()

	for _, dryRun := range []bool{false, true} {
		t.Run(fmt.Sprintf("dry run %v", dryRun), func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			writeBinary(t, f.old("tool"))
			f.record(pkg("acme", "tool", "tool", f.old("tool")))
			writeBinary(t, f.newDir)
			f.installer, f.remove = untouched(t)

			result, err := f.relocate(dryRun)

			if err == nil || !strings.Contains(err.Error(), "not a directory") {
				t.Fatalf("Run() error = %v, want it to say %s is not a directory", err, f.newDir)
			}
			if len(f.reported) != 0 || len(result.Binaries) != 0 {
				t.Errorf("reported %+v, returned %+v; want no Binary looked at", f.reported, result)
			}
			assertExists(t, f.old("tool"), true)
			f.assertRecorded(f.old("tool"))
		})
	}
}

func TestRunFailsBinaryWhoseInstallerLeavesNoNewCopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeBinary(t, f.old("tool"))
	f.record(pkg("acme", "tool", "tool", f.old("tool")))
	f.installer = installerFunc(func(string, string) error { return nil })

	result := f.mustRelocate(false)

	got := result.Binaries[0]
	if got.Status != Failed || got.Err == nil || !strings.Contains(got.Err.Error(), "the new copy is not usable") {
		t.Errorf("Binary = %+v, want status %s saying the new copy is not usable", got, Failed)
	}
	if got.Err != nil && strings.Contains(got.Err.Error(), "could not be removed") {
		t.Errorf("Err = %v, want no complaint about removing a copy that was never there", got.Err)
	}
	assertExists(t, f.old("tool"), true)
	f.assertRecorded(f.old("tool"))
	assertBlocked(t, result)
}

// TestRunSaysWhatTypingABinarysNameRuns checks that the Binaries that are in
// the new Install directory when a Relocation ends are looked up on PATH, and
// no others.
func TestRunSaysWhatTypingABinarysNameRuns(t *testing.T) {
	t.Parallel()

	// recorded puts the Binary tool at path and in History, and another file
	// named tool in otherDir, which comes first on PATH.
	recorded := func(t *testing.T, f *fixture, path string) {
		writeBinary(t, path)
		f.record(pkg("acme", "tool", "tool", path))
		writeBinary(t, f.other("tool"))
		f.path = []string{f.otherDir, f.newDir}
	}
	shadowedBy := func(by func(f *fixture) string) func(*fixture) lookup.Findings {
		return func(f *fixture) lookup.Findings {
			return lookup.Findings{Shadowed: []lookup.Shadowed{{Name: "tool", InstallPath: f.new("tool"), By: by(f)}}}
		}
	}
	byOther := shadowedBy(func(f *fixture) string { return f.other("tool") })
	nothing := func(*fixture) lookup.Findings { return lookup.Findings{} }

	tests := []struct {
		name string
		// arrange sets up History, the files on disk and PATH.
		arrange      func(t *testing.T, f *fixture)
		wantStatuses []Status
		want         func(f *fixture) lookup.Findings
	}{
		{
			name:         "moved, and another file comes first",
			arrange:      func(t *testing.T, f *fixture) { recorded(t, f, f.old("tool")) },
			wantStatuses: []Status{Moved},
			want:         byOther,
		},
		{
			name: "moved off PATH, where another file is",
			arrange: func(t *testing.T, f *fixture) {
				recorded(t, f, f.old("tool"))
				f.path = []string{f.otherDir}
			},
			wantStatuses: []Status{Moved},
			want:         byOther,
		},
		{
			name: "moved to a directory on PATH",
			arrange: func(t *testing.T, f *fixture) {
				recorded(t, f, f.old("tool"))
				f.path = []string{f.newDir, f.otherDir}
			},
			wantStatuses: []Status{Moved},
			want:         nothing,
		},
		{
			name:         "already in place, and another file comes first",
			arrange:      func(t *testing.T, f *fixture) { recorded(t, f, f.new("tool")) },
			wantStatuses: []Status{InPlace},
			want:         byOther,
		},
		{
			name: "the old copy cannot be removed, and comes first",
			arrange: func(t *testing.T, f *fixture) {
				recorded(t, f, f.old("tool"))
				f.remove = func(string) error { return fs.ErrPermission }
				f.path = []string{f.oldDir, f.newDir}
			},
			wantStatuses: []Status{RemoveFailed},
			want:         shadowedBy(func(f *fixture) string { return f.old("tool") }),
		},
		{
			name: "a conflict with what is in the new Install directory",
			arrange: func(t *testing.T, f *fixture) {
				recorded(t, f, f.old("tool"))
				writeBinary(t, f.new("tool"))
			},
			wantStatuses: []Status{Conflict},
			want:         nothing,
		},
		{
			name: "missing, where the new Install directory has a file of that name",
			arrange: func(t *testing.T, f *fixture) {
				recorded(t, f, f.old("tool"))
				writeBinary(t, f.new("tool"))
				if err := os.Remove(f.old("tool")); err != nil {
					t.Fatal(err)
				}
			},
			wantStatuses: []Status{Missing},
			want:         nothing,
		},
		{
			name: "failed, leaving a copy in the new Install directory",
			arrange: func(t *testing.T, f *fixture) {
				recorded(t, f, f.old("tool"))
				f.installer = installerFunc(func(_, target string) error {
					writeBinary(t, target)
					return errors.New("installed, and then failed")
				})
			},
			wantStatuses: []Status{Failed},
			want:         nothing,
		},
		{
			// The second Binary was recorded under another name than its
			// Install-as name, so its old copy Shadows the first until it
			// moves too.
			name: "another file comes first until a later move removes it",
			arrange: func(t *testing.T, f *fixture) {
				writeBinary(t, f.old("a/tool"))
				writeBinary(t, f.old("b/tool"))
				renamed := pkg("acme", "renamed", "renamed", f.old("b/tool"))
				f.record(pkg("acme", "tool", "tool", f.old("a/tool")), renamed)
				f.path = []string{f.old("b"), f.newDir}
			},
			wantStatuses: []Status{Moved, Moved},
			want:         nothing,
		},
		{
			name: "two Binaries moved off PATH",
			arrange: func(t *testing.T, f *fixture) {
				writeBinary(t, f.old("tool"))
				writeBinary(t, f.old("other"))
				f.record(pkg("acme", "tool", "tool", f.old("tool")), pkg("acme", "other", "other", f.old("other")))
				f.path = nil
			},
			wantStatuses: []Status{Moved, Moved},
			want: func(f *fixture) lookup.Findings {
				return lookup.Findings{NotOnPath: []string{f.new("tool"), f.new("other")}}
			},
		},
		{
			name: "a file that two Packages share, and another file comes first",
			arrange: func(t *testing.T, f *fixture) {
				recorded(t, f, f.old("tool"))
				f.record(sharing(f.old("tool"))...)
			},
			wantStatuses: []Status{Moved, Moved},
			want:         byOther,
		},
		{
			name: "a file that two Packages share, off PATH",
			arrange: func(t *testing.T, f *fixture) {
				writeBinary(t, f.new("tool"))
				f.record(sharing(f.new("tool"))...)
				f.path = nil
			},
			wantStatuses: []Status{InPlace, InPlace},
			want:         func(f *fixture) lookup.Findings { return lookup.Findings{NotOnPath: []string{f.new("tool")}} },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			tt.arrange(t, f)

			result := f.mustRelocate(false)

			if got := statuses(result); !slices.Equal(got, tt.wantStatuses) {
				t.Errorf("statuses = %v, want %v", got, tt.wantStatuses)
			}
			if want := tt.want(f); !reflect.DeepEqual(result.Lookup, want) {
				t.Errorf("Lookup = %+v, want %+v", result.Lookup, want)
			}
		})
	}
}

// TestRunDryRunSaysWhetherTheInstallDirIsOnPath checks that a dry run, with no
// Binaries in the new Install directory to look up yet, looks for the directory
// itself on PATH, and never reports a Binary as Shadowed.
func TestRunDryRunSaysWhetherTheInstallDirIsOnPath(t *testing.T) {
	t.Parallel()

	notOnPath := func(names ...string) func(*fixture) []string {
		return func(f *fixture) []string {
			var paths []string
			for _, name := range names {
				paths = append(paths, f.new(name))
			}
			return paths
		}
	}
	tests := []struct {
		name string
		// arrange sets up History, the files on disk and PATH. Nothing is on
		// PATH until it puts it there.
		arrange      func(t *testing.T, f *fixture)
		wantStatuses []Status
		// wantNotOnPath is all that is found.
		wantNotOnPath func(f *fixture) []string
	}{
		{
			name: "a directory that does not exist yet",
			arrange: func(t *testing.T, f *fixture) {
				writeBinary(t, f.old("tool"))
				f.record(pkg("acme", "tool", "tool", f.old("tool")))
			},
			wantStatuses:  []Status{WouldMove},
			wantNotOnPath: notOnPath("tool"),
		},
		{
			name: "a directory that cannot be examined, under a regular file",
			arrange: func(t *testing.T, f *fixture) {
				writeBinary(t, f.old("tool"))
				f.record(pkg("acme", "tool", "tool", f.old("tool")))
				f.newDir = f.old("tool/bin")
			},
			wantStatuses:  []Status{WouldMove},
			wantNotOnPath: notOnPath("tool"),
		},
		{
			name: "a directory with a Binary in it, where another file has its name",
			arrange: func(t *testing.T, f *fixture) {
				writeBinary(t, f.old("tool"))
				writeBinary(t, f.new("other"))
				f.record(pkg("acme", "tool", "tool", f.old("tool")), pkg("acme", "other", "other", f.new("other")))
				writeBinary(t, f.other("other"))
				f.path = []string{f.otherDir}
			},
			wantStatuses:  []Status{WouldMove, InPlace},
			wantNotOnPath: notOnPath("tool", "other"),
		},
		{
			name: "a file that two Packages share",
			arrange: func(t *testing.T, f *fixture) {
				writeBinary(t, f.old("tool"))
				f.record(sharing(f.old("tool"))...)
			},
			wantStatuses:  []Status{WouldMove, WouldMove},
			wantNotOnPath: notOnPath("tool"),
		},
		{
			name: "a directory on PATH that does not exist yet",
			arrange: func(t *testing.T, f *fixture) {
				writeBinary(t, f.old("tool"))
				f.record(pkg("acme", "tool", "tool", f.old("tool")))
				f.path = []string{f.oldDir, f.newDir}
			},
			wantStatuses:  []Status{WouldMove},
			wantNotOnPath: notOnPath(),
		},
		{
			name: "a directory on PATH through a link, where another file comes first",
			arrange: func(t *testing.T, f *fixture) {
				writeBinary(t, f.new("tool"))
				f.record(pkg("acme", "tool", "tool", f.new("tool")))
				writeBinary(t, f.other("tool"))
				link := filepath.Join(t.TempDir(), "link")
				if err := os.Symlink(f.newDir, link); err != nil {
					t.Fatal(err)
				}
				f.path = []string{f.otherDir, link}
			},
			wantStatuses:  []Status{InPlace},
			wantNotOnPath: notOnPath(),
		},
		{
			name: "no Binary that would be in the directory",
			arrange: func(t *testing.T, f *fixture) {
				writeBinary(t, f.old("tool"))
				writeBinary(t, f.new("tool"))
				f.record(pkg("acme", "gone", "gone", f.old("gone")), pkg("acme", "tool", "tool", f.old("tool")))
			},
			wantStatuses:  []Status{Missing, Conflict},
			wantNotOnPath: notOnPath(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.path = nil
			tt.arrange(t, f)

			result := f.mustRelocate(true)

			if got := statuses(result); !slices.Equal(got, tt.wantStatuses) {
				t.Errorf("statuses = %v, want %v", got, tt.wantStatuses)
			}
			if want := (lookup.Findings{NotOnPath: tt.wantNotOnPath(f)}); !reflect.DeepEqual(result.Lookup, want) {
				t.Errorf("Lookup = %+v, want %+v", result.Lookup, want)
			}
		})
	}
}
