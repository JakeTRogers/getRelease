package history

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// installedPath stands in summaries for the path of the fixture's installed
// Binary, which differs on every run.
const installedPath = "(installed)"

// changeFixture writes a History file holding acme/tool, whose Binary is
// recorded at /old/tool and not installed, and acme/kept, whose Binary is
// installed. It returns the file's path and the path of the installed Binary.
func changeFixture(t *testing.T) (path, kept string) {
	t.Helper()
	kept = installedFile(t, "kept")
	path = writeHistory(t,
		Package{ID: "rec1", Owner: "acme", Repo: "tool", Tag: "v1.2.0", Binaries: []Binary{{Name: "tool", InstallPath: "/old/tool"}}},
		Package{ID: "rec2", Owner: "acme", Repo: "kept", Tag: "v2.0.0", Binaries: []Binary{{Name: "kept", InstallPath: kept}}},
	)
	return path, kept
}

// summary describes each Package as "owner/repo tag pin=level paths...",
// naming the Binary installed at kept installedPath.
func summary(pkgs []Package, kept string) []string {
	out := []string{}
	for _, p := range pkgs {
		line := p.Owner + "/" + p.Repo + " " + p.Tag + " pin=" + string(p.PinLevel)
		for _, b := range p.Binaries {
			if b.InstallPath == kept {
				line += " " + installedPath
				continue
			}
			line += " " + b.InstallPath
		}
		out = append(out, line)
	}
	return out
}

// historyChanges are the operations that change History, each run on the
// History changeFixture writes, with the Packages the file holds afterwards.
var historyChanges = []struct {
	name   string
	change func(h *History) error
	want   []string
}{
	{
		name: "RecordInstall",
		change: func(h *History) error {
			_, err := h.RecordInstall(Install{Owner: "acme", Repo: "new", Tag: "v0.1.0"})
			return err
		},
		want: []string{"acme/tool v1.2.0 pin= /old/tool", "acme/kept v2.0.0 pin= (installed)", "acme/new v0.1.0 pin="},
	},
	{
		name:   "SetPin",
		change: func(h *History) error { return h.SetPin(Package{Owner: "acme", Repo: "tool"}, PinMinor) },
		want:   []string{"acme/tool v1.2.0 pin=minor /old/tool", "acme/kept v2.0.0 pin= (installed)"},
	},
	{
		name:   "Remove",
		change: func(h *History) error { return h.Remove(Package{Owner: "acme", Repo: "tool"}) },
		want:   []string{"acme/kept v2.0.0 pin= (installed)"},
	},
	{
		name:   "Clear",
		change: func(h *History) error { return h.Clear() },
		want:   []string{},
	},
	{
		name: "Prune",
		change: func(h *History) error {
			_, err := h.Prune(false)
			return err
		},
		want: []string{"acme/kept v2.0.0 pin= (installed)"},
	},
	{
		name: "MoveBinary",
		change: func(h *History) error {
			_, err := h.MoveBinary("/old/tool", "/new/tool")
			return err
		},
		want: []string{"acme/tool v1.2.0 pin= /new/tool", "acme/kept v2.0.0 pin= (installed)"},
	},
}

func TestFailedChangeLeavesHistoryAsItWas(t *testing.T) {
	t.Parallel()
	unchanged := []string{"acme/tool v1.2.0 pin= /old/tool", "acme/kept v2.0.0 pin= (installed)"}

	failures := []struct {
		name string
		// arrange makes every write to the History file at path fail.
		arrange func(t *testing.T, path string)
		// wantErr is the error the change must wrap; nil accepts any.
		wantErr error
		// fileReadable says whether the file can still be reopened.
		fileReadable bool
	}{
		{
			name:         "the lock is held past the timeout",
			arrange:      func(t *testing.T, path string) { holdLock(t, path) },
			wantErr:      ErrLocked,
			fileReadable: true,
		},
		{
			name: "the file cannot be read",
			arrange: func(t *testing.T, path string) {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0o755); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, failure := range failures {
		for _, tt := range historyChanges {
			t.Run(tt.name+" when "+failure.name, func(t *testing.T) {
				t.Parallel()
				path, kept := changeFixture(t)
				clock := &fakeClock{t: testNow}
				h, err := Open(path, WithClock(clock.now), withLockTiming(fakeLockTiming(clock)))
				if err != nil {
					t.Fatalf("Open: %v", err)
				}
				failure.arrange(t, path)

				err = tt.change(h)
				if err == nil || (failure.wantErr != nil && !errors.Is(err, failure.wantErr)) {
					t.Fatalf("%s error = %v, want the write failure (%v)", tt.name, err, failure.wantErr)
				}
				if got := summary(h.Packages(), kept); !slices.Equal(got, unchanged) {
					t.Errorf("Packages() after the failure =\n  %q\nwant them unchanged,\n  %q", got, unchanged)
				}
				if !failure.fileReadable {
					return
				}
				if got := summary(saved(t, path), kept); !slices.Equal(got, unchanged) {
					t.Errorf("Packages in the file after the failure =\n  %q\nwant them unchanged,\n  %q", got, unchanged)
				}
			})
		}
	}
}

func TestRecordInstallReportsThePackageItReplacedOnDisk(t *testing.T) {
	t.Parallel()
	tool := Package{ID: "rec1", Owner: "acme", Repo: "tool", Tag: "v1.0.0", Binaries: []Binary{{Name: "tool", InstallPath: "/gone/tool"}}}

	tests := []struct {
		name string
		// history is what both History values read when they open.
		history []Package
		// meanwhile runs on the other History value, after both opened and
		// before RecordInstall; it gets the path of an installed Binary.
		meanwhile func(h *History, installed string) error
		// wantPrevious is the tag of Recorded.Previous; empty means none.
		wantPrevious string
		// wantUntracked says whether the Binary the other run installed is
		// reported as no longer tracked.
		wantUntracked bool
	}{
		{
			name:    "upgraded by another run meanwhile",
			history: []Package{tool},
			meanwhile: func(h *History, installed string) error {
				_, err := h.RecordInstall(Install{Owner: "acme", Repo: "tool", Tag: "v1.1.0", Binaries: []Binary{{Name: "extra", InstallPath: installed}}})
				return err
			},
			wantPrevious:  "v1.1.0",
			wantUntracked: true,
		},
		{
			name:         "removed by another run meanwhile",
			history:      []Package{tool},
			meanwhile:    func(h *History, _ string) error { return h.Remove(tool) },
			wantPrevious: "",
		},
		{
			name: "first installed by another run meanwhile",
			meanwhile: func(h *History, installed string) error {
				_, err := h.RecordInstall(Install{Owner: "acme", Repo: "tool", Tag: "v0.9.0", Binaries: []Binary{{Name: "extra", InstallPath: installed}}})
				return err
			},
			wantPrevious:  "v0.9.0",
			wantUntracked: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			installed := installedFile(t, "extra")
			path := writeHistory(t, tt.history...)
			hs := openSame(t, path, 2)
			if err := tt.meanwhile(hs[1], installed); err != nil {
				t.Fatalf("other run: %v", err)
			}

			got, err := hs[0].RecordInstall(Install{Owner: "acme", Repo: "tool", Tag: "v1.2.0", Binaries: []Binary{{Name: "tool", InstallPath: "/bin/tool"}}})
			if err != nil {
				t.Fatalf("RecordInstall: %v", err)
			}
			previous := ""
			if got.Previous != nil {
				previous = got.Previous.Tag
			}
			if previous != tt.wantPrevious {
				t.Errorf("Previous tag = %q, want %q, the Package on disk when RecordInstall wrote", previous, tt.wantPrevious)
			}
			var wantUntracked []string
			if tt.wantUntracked {
				wantUntracked = []string{installed}
			}
			if !slices.Equal(got.Untracked, wantUntracked) {
				t.Errorf("Untracked = %v, want %v", got.Untracked, wantUntracked)
			}
			if got.Package.Tag != "v1.2.0" {
				t.Errorf("Package tag = %q, want v1.2.0", got.Package.Tag)
			}
		})
	}
}

func TestPruneDryRunWritesNothing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// removed says whether the History file is deleted after it is read.
		removed bool
	}{
		{name: "an existing file keeps its bytes"},
		{name: "a file removed since it was read is not created", removed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path, _ := changeFixture(t)
			h := openSame(t, path, 1)[0]
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if tt.removed {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}

			pruned, err := h.Prune(true)
			if err != nil {
				t.Fatalf("Prune: %v", err)
			}
			if got, want := repos(pruned.Packages), []string{"acme/tool"}; !slices.Equal(got, want) {
				t.Errorf("Prune = %v, want %v", got, want)
			}
			entries, err := os.ReadDir(filepath.Dir(path))
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			if tt.removed {
				if len(names) != 0 {
					t.Fatalf("History directory holds %v after a dry run, want nothing created", names)
				}
				return
			}
			if want := []string{"history.json"}; !slices.Equal(names, want) {
				t.Errorf("History directory holds %v after a dry run, want %v", names, want)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(after, before) {
				t.Errorf("History file after a dry run =\n%s\nwant it untouched:\n%s", after, before)
			}
		})
	}
}

func TestChangeWithNothingToChangeWritesNothing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(h *History) error
	}{
		{name: "Clear of an empty History", change: func(h *History) error { return h.Clear() }},
		{
			name: "Prune with every Package installed",
			change: func(h *History) error {
				_, err := h.Prune(false)
				return err
			},
		},
		{
			name: "MoveBinary of a path that is not recorded",
			change: func(h *History) error {
				_, err := h.MoveBinary("/old/tool", "/new/tool")
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			h, err := Open(filepath.Join(dir, "history.json"))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}

			if err := tt.change(h); err != nil {
				t.Fatalf("change: %v", err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Errorf("History directory holds %d entries, first %s; want nothing created", len(entries), entries[0].Name())
			}
		})
	}
}

func TestEnsureFile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// dir is where the History file goes, under a temporary directory.
		dir string
		// existing is the file's content beforehand; empty means no file.
		existing string
	}{
		{name: "no file gets an empty History"},
		{name: "a missing directory is created", dir: "data/getRelease"},
		{name: "an existing History is left alone", existing: `{"version":1,"records":[{"id":"rec1","owner":"acme","repo":"tool"}]}`},
		{name: "a file that does not parse is left for the editor", existing: `{`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), tt.dir, "history.json")
			if tt.existing != "" {
				if err := os.WriteFile(path, []byte(tt.existing), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			if err := EnsureFile(path); err != nil {
				t.Fatalf("EnsureFile: %v", err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("History file after EnsureFile: %v", err)
			}
			if tt.existing != "" {
				if string(got) != tt.existing {
					t.Errorf("History file = %s, want it left as %s", got, tt.existing)
				}
				return
			}
			if pkgs := saved(t, path); len(pkgs) != 0 {
				t.Errorf("Packages in the new History file = %+v, want none", pkgs)
			}
		})
	}
}

func TestEveryChangeIsOnDiskWhenItReturns(t *testing.T) {
	t.Parallel()
	for _, tt := range historyChanges {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path, kept := changeFixture(t)
			h := openSame(t, path, 1)[0]

			if err := tt.change(h); err != nil {
				t.Fatalf("%s: %v", tt.name, err)
			}
			if got := summary(saved(t, path), kept); !slices.Equal(got, tt.want) {
				t.Errorf("Packages in the reopened file =\n  %q\nwant\n  %q", got, tt.want)
			}
			if got := summary(h.Packages(), kept); !slices.Equal(got, tt.want) {
				t.Errorf("Packages() =\n  %q\nwant what was written,\n  %q", got, tt.want)
			}
		})
	}
}
