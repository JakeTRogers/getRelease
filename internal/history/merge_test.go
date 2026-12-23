package history

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/JakeTRogers/getRelease/v2/internal/platform"
)

// openSame opens n History values from the one file at path, each on a
// clock fixed at testNow.
func openSame(t *testing.T, path string, n int) []*History {
	t.Helper()
	hs := make([]*History, n)
	for i := range hs {
		h, err := Open(path, WithClock(func() time.Time { return testNow }))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		hs[i] = h
	}
	return hs
}

// saved reopens the History file at path and returns its Packages.
func saved(t *testing.T, path string) []Package {
	t.Helper()
	h, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	return h.Packages()
}

// repos returns owner/repo of each Package, sorted.
func repos(pkgs []Package) []string {
	out := make([]string, 0, len(pkgs))
	for _, p := range pkgs {
		out = append(out, p.Owner+"/"+p.Repo)
	}
	slices.Sort(out)
	return out
}

func TestConcurrentInstallsOfDifferentPackagesBothPersist(t *testing.T) {
	t.Parallel()
	existing := Package{ID: "rec0", Owner: "acme", Repo: "old", Tag: "v1.0.0"}

	tests := []struct {
		name string
		// writeOrder is the order in which the two History values, both
		// opened before either writes, record their install.
		writeOrder []int
	}{
		{name: "first opened writes first", writeOrder: []int{0, 1}},
		{name: "second opened writes first", writeOrder: []int{1, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeHistory(t, existing)
			hs := openSame(t, path, 2)
			repo := []string{"tool", "other"}
			for _, i := range tt.writeOrder {
				if _, err := hs[i].RecordInstall(Install{Owner: "acme", Repo: repo[i], Tag: "v1.0.0"}); err != nil {
					t.Fatalf("RecordInstall %s: %v", repo[i], err)
				}
			}
			want := []string{"acme/old", "acme/other", "acme/tool"}
			if got := repos(saved(t, path)); !slices.Equal(got, want) {
				t.Errorf("saved Packages = %v, want %v", got, want)
			}
		})
	}
}

func TestSamePackageLastWriteWins(t *testing.T) {
	t.Parallel()
	tool := Package{ID: "rec1", Owner: "acme", Repo: "tool", Tag: "v1.2.0", InstalledAt: firstInstall, UpdatedAt: firstInstall}
	pin := func(h *History) error { return h.SetPin(tool, PinMinor) }
	remove := func(h *History) error { return h.Remove(tool) }
	install := func(in Install) func(h *History) error {
		in.Owner, in.Repo = "acme", "tool"
		return func(h *History) error {
			_, err := h.RecordInstall(in)
			return err
		}
	}
	upgrade := func(tag string) func(h *History) error { return install(Install{Tag: tag}) }

	tests := []struct {
		name string
		// first and last each run on their own History value, both opened
		// before either writes; first writes before last.
		first, last func(h *History) error
		want        []Package
	}{
		{
			name:  "pin then remove ends removed",
			first: pin, last: remove,
			want: nil,
		},
		{
			name:  "remove then pin ends removed",
			first: remove, last: pin,
			want: nil,
		},
		{
			name:  "two upgrades keep the last tag",
			first: upgrade("v1.3.0"), last: upgrade("v1.4.0"),
			want: []Package{{ID: "rec1", Owner: "acme", Repo: "tool", Tag: "v1.4.0", InstalledAt: firstInstall, UpdatedAt: testNow}},
		},
		{
			name:  "upgrade keeps a Pin level set meanwhile",
			first: pin, last: upgrade("v1.3.0"),
			want: []Package{{ID: "rec1", Owner: "acme", Repo: "tool", Tag: "v1.3.0", PinLevel: PinMinor, InstalledAt: firstInstall, UpdatedAt: testNow}},
		},
		{
			// The Asset the upgrade installed stays, whatever the pattern
			// says of it: the next Release obeys the pattern.
			name:  "upgrade keeps an Asset pattern given meanwhile",
			first: install(Install{Tag: "v1.2.0", Asset: AssetInfo{Name: "tool-v1.2.0-linux-musl"}, GivenPattern: "*-musl"}),
			last:  install(Install{Tag: "v1.3.0", Asset: AssetInfo{Name: "tool-v1.3.0-linux-gnu"}}),
			want: []Package{{
				ID: "rec1", Owner: "acme", Repo: "tool", Tag: "v1.3.0",
				Asset: AssetInfo{Name: "tool-v1.3.0-linux-gnu"}, AssetPattern: platform.AssetPattern{Glob: "*-musl", Given: true},
				InstalledAt: firstInstall, UpdatedAt: testNow,
			}},
		},
		{
			name:  "reinstall after remove records a new Package",
			first: remove, last: upgrade("v1.3.0"),
			want: []Package{{Owner: "acme", Repo: "tool", Tag: "v1.3.0", InstalledAt: testNow, UpdatedAt: testNow}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeHistory(t, tool)
			hs := openSame(t, path, 2)
			for i, change := range []func(*History) error{tt.first, tt.last} {
				if err := change(hs[i]); err != nil {
					t.Fatalf("change %d: %v", i, err)
				}
			}
			got := saved(t, path)
			if len(got) != len(tt.want) {
				t.Fatalf("saved Packages = %+v, want %+v", got, tt.want)
			}
			for i := range got {
				if tt.want[i].ID == "" {
					if got[i].ID == "" || got[i].ID == tool.ID {
						t.Errorf("ID = %q, want a new one", got[i].ID)
					}
					got[i].ID = ""
				}
				assertPackage(t, got[i], tt.want[i])
			}
		})
	}
}

func TestChangeKeepsPackagesAnotherRunChanged(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// change runs in the History that writes last; the other History,
		// opened at the same time, has by then installed acme/other and
		// reinstalled acme/gone.
		change func(h *History) error
		want   []string
	}{
		{
			name:   "clear keeps a Package recorded meanwhile",
			change: func(h *History) error { return h.Clear() },
			want:   []string{"acme/other"},
		},
		{
			name: "prune keeps a Package reinstalled meanwhile",
			change: func(h *History) error {
				_, err := h.Prune(false)
				return err
			},
			want: []string{"acme/gone", "acme/kept", "acme/other"},
		},
		{
			name: "moving a Binary keeps a Package recorded meanwhile",
			change: func(h *History) error {
				_, err := h.MoveBinary("/missing/gone", "/new/gone")
				return err
			},
			want: []string{"acme/gone", "acme/kept", "acme/other"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			kept := installedFile(t, "kept")
			path := writeHistory(t,
				Package{ID: "rec1", Owner: "acme", Repo: "kept", Binaries: []Binary{{Name: "kept", InstallPath: kept}}},
				Package{ID: "rec2", Owner: "acme", Repo: "gone", Binaries: []Binary{{Name: "gone", InstallPath: "/missing/gone"}}},
			)
			hs := openSame(t, path, 2)
			if _, err := hs[0].RecordInstall(Install{Owner: "acme", Repo: "other"}); err != nil {
				t.Fatal(err)
			}
			if _, err := hs[0].RecordInstall(Install{Owner: "acme", Repo: "gone", Binaries: []Binary{{Name: "gone", InstallPath: installedFile(t, "gone")}}}); err != nil {
				t.Fatal(err)
			}
			if err := tt.change(hs[1]); err != nil {
				t.Fatalf("change: %v", err)
			}
			if got := repos(saved(t, path)); !slices.Equal(got, tt.want) {
				t.Errorf("saved Packages = %v, want %v", got, tt.want)
			}
			if got := repos(hs[1].Packages()); !slices.Equal(got, tt.want) {
				t.Errorf("Packages after the change = %v, want what was written, %v", got, tt.want)
			}
		})
	}
}

// What Prune reports has to be what it wrote, although another run changed
// History since this one read it.
func TestPruneReportsWhatItFindsWhenItWrites(t *testing.T) {
	t.Parallel()
	installed := installedFile(t, "tool")
	unexaminable := unexaminablePath(t)
	const missing = "/missing/tool"

	tests := []struct {
		name string
		// before is where the Binary of acme/tool was when Prune read
		// History, and after where another run has put it since; empty means
		// the other run removed acme/tool.
		before, after string
		wantRemoved   []string
		// wantUnexamined is what unexamined returns.
		wantUnexamined []string
		want           []string
	}{
		{name: "a missing Binary is back", before: missing, after: installed, wantRemoved: []string{"acme/gone"}, want: []string{"acme/tool"}},
		{
			name: "a missing Binary can no longer be examined", before: missing, after: unexaminable,
			wantRemoved: []string{"acme/gone"}, wantUnexamined: []string{"rec1 " + unexaminable}, want: []string{"acme/tool"},
		},
		{name: "a Binary that could not be examined is missing", before: unexaminable, after: missing, wantRemoved: []string{"acme/gone", "acme/tool"}},
		{name: "a Binary that could not be examined is there", before: unexaminable, after: installed, wantRemoved: []string{"acme/gone"}, want: []string{"acme/tool"}},
		{name: "the Package is no longer in History", before: missing, wantRemoved: []string{"acme/gone"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tool := Package{ID: "rec1", Owner: "acme", Repo: "tool", Binaries: []Binary{{Name: "tool", InstallPath: tt.before}}}
			gone := Package{ID: "rec2", Owner: "acme", Repo: "gone", Binaries: []Binary{{Name: "gone", InstallPath: "/missing/gone"}}}
			path := writeHistory(t, tool, gone)
			hs := openSame(t, path, 2)
			var err error
			if tt.after == "" {
				err = hs[0].Remove(tool)
			} else {
				_, err = hs[0].RecordInstall(Install{Owner: "acme", Repo: "tool", Binaries: []Binary{{Name: "tool", InstallPath: tt.after}}})
			}
			if err != nil {
				t.Fatalf("other run: %v", err)
			}

			pruned, err := hs[1].Prune(false)
			if err != nil {
				t.Fatalf("Prune: %v", err)
			}
			if got := repos(pruned.Packages); !slices.Equal(got, tt.wantRemoved) {
				t.Errorf("Prune removed %v, want %v", got, tt.wantRemoved)
			}
			if got := unexamined(t, pruned); !slices.Equal(got, tt.wantUnexamined) {
				t.Errorf("Prune kept %v for a Binary it could not examine, want %v", got, tt.wantUnexamined)
			}
			if got := repos(saved(t, path)); !slices.Equal(got, tt.want) {
				t.Errorf("saved Packages = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestConcurrentRunsKeepEveryPackage(t *testing.T) {
	t.Parallel()
	const runs = 8
	path := writeHistory(t)

	var wg sync.WaitGroup
	errs := make(chan error, runs)
	for i := range runs {
		wg.Go(func() {
			h, err := Open(path)
			if err != nil {
				errs <- err
				return
			}
			_, err = h.RecordInstall(Install{Owner: "acme", Repo: fmt.Sprintf("tool%d", i)})
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("run failed: %v", err)
		}
	}

	want := make([]string, runs)
	for i := range want {
		want[i] = fmt.Sprintf("acme/tool%d", i)
	}
	if got := repos(saved(t, path)); !slices.Equal(got, want) {
		t.Errorf("saved Packages = %v, want %v", got, want)
	}
}
