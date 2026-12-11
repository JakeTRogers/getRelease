package uninstall

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/history"
)

// fixture is one Uninstall of acme/tool in a temporary directory: a History
// file and the directory the recorded Binaries live in.
type fixture struct {
	t           *testing.T
	bin         string
	historyPath string
	// remove is what the Uninstall is given: os.Remove unless a test replaces
	// it.
	remove func(path string) error
	// reported are the results reported while the Uninstall ran.
	reported []BinaryResult
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	f := &fixture{t: t, bin: filepath.Join(root, "bin"), historyPath: filepath.Join(root, "data", "history.json"), remove: os.Remove}
	if err := os.Mkdir(f.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

// path returns the path of name in the directory of the Binaries.
func (f *fixture) path(name string) string { return filepath.Join(f.bin, name) }

// write puts an executable file at the path of each of names.
func (f *fixture) write(names ...string) {
	f.t.Helper()
	for _, name := range names {
		if err := os.WriteFile(f.path(name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			f.t.Fatal(err)
		}
	}
}

// record writes pkgs as the History file.
func (f *fixture) record(pkgs ...history.Package) {
	f.t.Helper()
	data, err := json.Marshal(map[string]any{"version": 1, "records": pkgs})
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(f.historyPath), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(f.historyPath, data, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// uninstall uninstalls acme/tool, the Package the History file holds.
func (f *fixture) uninstall(dryRun bool) (Result, error) {
	f.t.Helper()
	h := f.history()
	pkg, err := h.Resolve(history.Target{Owner: "acme", Repo: "tool"})
	if err != nil {
		f.t.Fatal(err)
	}
	f.reported = nil
	return Uninstall{
		History: h,
		Package: pkg,
		Remove:  f.remove,
		DryRun:  dryRun,
		Report:  func(b BinaryResult) { f.reported = append(f.reported, b) },
	}.Run()
}

// mustUninstall runs an Uninstall that must not be refused.
func (f *fixture) mustUninstall(dryRun bool) Result {
	f.t.Helper()
	result, err := f.uninstall(dryRun)
	if err != nil {
		f.t.Fatalf("Run() error: %v", err)
	}
	if len(f.reported) != len(result.Binaries) {
		f.t.Errorf("reported %+v while running, want what Run returned: %+v", f.reported, result.Binaries)
	}
	return result
}

// history opens the History file.
func (f *fixture) history() *history.History {
	f.t.Helper()
	h, err := history.Open(f.historyPath)
	if err != nil {
		f.t.Fatalf("open History: %v", err)
	}
	return h
}

// assertPackages checks which Packages the History file holds.
func (f *fixture) assertPackages(want ...string) {
	f.t.Helper()
	var got []string
	for _, p := range f.history().Packages() {
		got = append(got, p.Label())
	}
	if !slices.Equal(got, want) {
		f.t.Errorf("Packages in History = %q, want %q", got, want)
	}
}

// assertOnDisk checks which of the names in the directory of the Binaries are
// taken, links that lead nowhere included.
func (f *fixture) assertOnDisk(want ...string) {
	f.t.Helper()
	entries, err := os.ReadDir(f.bin)
	if err != nil {
		f.t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !slices.Equal(got, want) {
		f.t.Errorf("on disk = %q, want %q", got, want)
	}
}

// pkg returns the Package acme/repo with a Binary at each of paths.
func pkg(repo string, paths ...string) history.Package {
	p := history.Package{ID: repo, Owner: "acme", Repo: repo, Tag: "v1.0.0"}
	for _, path := range paths {
		name := filepath.Base(path)
		p.Binaries = append(p.Binaries, history.Binary{Name: name, InstalledAs: name, InstallPath: path})
	}
	return p
}

// assertStatuses checks the Status of each of r's Binaries.
func assertStatuses(t *testing.T, r Result, want ...Status) {
	t.Helper()
	got := make([]Status, len(r.Binaries))
	for i, b := range r.Binaries {
		got[i] = b.Status
	}
	if !slices.Equal(got, want) {
		t.Errorf("statuses = %q, want %q", got, want)
	}
}

func TestRunDeletesEveryBinaryAndForgetsThePackage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("tool", "helper", "other")
	pinned := pkg("tool", f.path("tool"), f.path("helper"))
	pinned.PinLevel = history.PinPatch
	f.record(pinned, pkg("other", f.path("other")))

	result := f.mustUninstall(false)

	assertStatuses(t, result, Deleted, Deleted)
	if got := result.Binaries[0]; got.Binary != "tool" || got.Path != f.path("tool") || got.Err != nil {
		t.Errorf("Binary = %+v, want tool at %s", got, f.path("tool"))
	}
	if !result.Removed || result.Err != nil || result.DryRun || result.Package.Label() != "acme/tool" {
		t.Errorf("result = %+v, want acme/tool removed from History", result)
	}
	f.assertOnDisk("other")
	f.assertPackages("acme/other")
}

func TestRunRefusesPackageWithAPathItMayNotDelete(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		path func(f *fixture) string
	}{
		{name: "a relative path", path: func(*fixture) string { return "bin/tool" }},
		{name: "a path that ends in the parent directory", path: func(f *fixture) string { return f.bin + "/sub/.." }},
		// os.Remove deletes an empty directory.
		{name: "an empty directory", path: func(f *fixture) string { return f.path("sub") }},
	}
	for _, tt := range tests {
		for _, dryRun := range []bool{false, true} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newFixture(t)
				f.write("first")
				if err := os.Mkdir(f.path("sub"), 0o755); err != nil {
					t.Fatal(err)
				}
				path := tt.path(f)
				f.record(pkg("tool", f.path("first"), path))

				_, err := f.uninstall(dryRun)

				for _, want := range []string{"acme/tool", path, "history edit", "history remove acme/tool"} {
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Errorf("Run() error = %v, want it to name %q", err, want)
					}
				}
				if len(f.reported) != 0 {
					t.Errorf("reported %+v, want nothing done", f.reported)
				}
				f.assertOnDisk("first", "sub")
				f.assertPackages("acme/tool")
			})
		}
	}
}

func TestRunForgetsPackageWhoseBinariesAreMissing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	noPath := pkg("tool", f.path("gone"))
	noPath.Binaries = append(noPath.Binaries, history.Binary{Name: "unrecorded"})
	f.record(noPath)

	result := f.mustUninstall(false)

	assertStatuses(t, result, Missing, Missing)
	if !result.Removed {
		t.Error("the Package stayed in History, want it removed")
	}
	f.assertPackages()
}

func TestRunCountsBinaryUnderAFileAsMissing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("file")
	f.record(pkg("tool", filepath.Join(f.path("file"), "tool")))
	f.remove = func(path string) error {
		t.Errorf("tried to delete %s, want it seen as missing", path)
		return fs.ErrPermission
	}

	assertStatuses(t, f.mustUninstall(true), Missing)
	assertStatuses(t, f.mustUninstall(false), Missing)

	f.assertOnDisk("file")
	f.assertPackages()
}

func TestRunTriesToDeleteBinaryThatCannotBeExamined(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// A name longer than any filesystem allows cannot be examined, even when
	// the tests run as root.
	unreadable := f.path(strings.Repeat("x", 300))
	f.record(pkg("tool", unreadable))
	var tried []string
	f.remove = func(path string) error {
		tried = append(tried, path)
		return nil
	}

	assertStatuses(t, f.mustUninstall(true), WouldDelete)
	assertStatuses(t, f.mustUninstall(false), Deleted)

	if !slices.Equal(tried, []string{unreadable}) {
		t.Errorf("tried to delete %q, want only %q, in the real run", tried, unreadable)
	}
	f.assertPackages()
}

func TestRunKeepsFileAnotherPackageRecords(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("shared", "tool")
	f.record(pkg("tool", f.path("shared"), f.path("tool")), pkg("fork", f.path("shared")), pkg("twin", f.bin+"/./shared"))

	result := f.mustUninstall(false)

	assertStatuses(t, result, Kept, Deleted)
	if got, want := result.Binaries[0].KeptFor, []string{"acme/fork", "acme/twin"}; !slices.Equal(got, want) {
		t.Errorf("KeptFor = %q, want %q", got, want)
	}
	if !result.Removed {
		t.Error("the Package stayed in History, want it removed")
	}
	f.assertOnDisk("shared")
	f.assertPackages("acme/fork", "acme/twin")
}

func TestRunDeletesLinksAndNotWhatTheyPointAt(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("real")
	if err := os.Mkdir(f.path("realdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{"dangling": f.path("nowhere"), "dir": f.path("realdir"), "file": f.path("real")}
	for name, target := range links {
		if err := os.Symlink(target, f.path(name)); err != nil {
			t.Fatal(err)
		}
	}
	f.record(pkg("tool", f.path("dangling"), f.path("dir"), f.path("file")))

	result := f.mustUninstall(false)

	assertStatuses(t, result, Deleted, Deleted, Deleted)
	f.assertOnDisk("real", "realdir")
	f.assertPackages()
}

func TestRunAgainFinishesAfterPartialFailure(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("first", "second", "third")
	f.record(pkg("tool", f.path("first"), f.path("second"), f.path("third")))
	before, err := os.ReadFile(f.historyPath)
	if err != nil {
		t.Fatal(err)
	}
	f.remove = func(path string) error {
		if filepath.Base(path) == "second" {
			return fs.ErrPermission
		}
		return os.Remove(path)
	}

	result := f.mustUninstall(false)

	assertStatuses(t, result, Deleted, Failed, Deleted)
	if err := result.Binaries[1].Err; !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Err = %v, want the remover's error", err)
	}
	if result.Removed {
		t.Error("the Package was removed from History, want it kept")
	}
	f.assertOnDisk("second")
	if after, err := os.ReadFile(f.historyPath); err != nil || string(after) != string(before) {
		t.Errorf("History = %s (%v), want it unchanged", after, err)
	}

	f.remove = os.Remove
	result = f.mustUninstall(false)

	assertStatuses(t, result, Missing, Deleted, Missing)
	f.assertOnDisk()
	f.assertPackages()
}

func TestRunDryRunChangesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("shared", "tool")
	f.record(pkg("tool", f.path("tool"), f.path("gone"), f.path("shared")), pkg("fork", f.path("shared")))
	f.remove = func(path string) error {
		t.Errorf("deleted %s in a dry run", path)
		return nil
	}

	result := f.mustUninstall(true)

	assertStatuses(t, result, WouldDelete, Missing, Kept)
	if !result.DryRun || result.Removed || result.BinaryFailed() {
		t.Errorf("result = %+v, want a dry run that removed nothing and needs nothing", result)
	}
	f.assertOnDisk("shared", "tool")
	f.assertPackages("acme/tool", "acme/fork")
}

func TestRunHandlesFileRecordedTwiceOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("tool")
	f.record(pkg("tool", f.path("tool"), f.path("tool")))
	tries := 0
	f.remove = func(string) error {
		tries++
		return fs.ErrPermission
	}

	assertStatuses(t, f.mustUninstall(false), Failed, Failed)

	if tries != 1 {
		t.Errorf("tried to delete the file %d times, want once", tries)
	}
}

func TestRunReportsHistoryThatCannotBeSaved(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("tool")
	f.record(pkg("tool", f.path("tool")))
	// Another run leaves History unreadable while the Binary is deleted.
	f.remove = func(path string) error {
		return errors.Join(os.Remove(path), os.WriteFile(f.historyPath, []byte("not JSON"), 0o644))
	}

	result := f.mustUninstall(false)

	assertStatuses(t, result, Deleted)
	if result.Removed || result.Err == nil {
		t.Errorf("result = %+v, want the error saving History", result)
	}
}

func TestRunCountsBinaryDeletedMeanwhileAsMissing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("tool")
	f.record(pkg("tool", f.path("tool")))
	f.remove = func(path string) error { return errors.Join(os.Remove(path), os.Remove(path)) }

	result := f.mustUninstall(false)

	assertStatuses(t, result, Missing)
	f.assertPackages()
}
