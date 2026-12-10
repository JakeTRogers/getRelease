package history

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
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

func TestSaveKeepsConcurrentInstallsOfDifferentPackages(t *testing.T) {
	t.Parallel()
	existing := Package{ID: "rec0", Owner: "acme", Repo: "old", Tag: "v1.0.0"}

	tests := []struct {
		name      string
		saveOrder []int
	}{
		{name: "first opened saves first", saveOrder: []int{0, 1}},
		{name: "second opened saves first", saveOrder: []int{1, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeHistory(t, existing)
			hs := openSame(t, path, 2)
			for i, repo := range []string{"tool", "other"} {
				if _, err := hs[i].RecordInstall(Install{Owner: "acme", Repo: repo, Tag: "v1.0.0"}); err != nil {
					t.Fatalf("RecordInstall %s: %v", repo, err)
				}
			}
			for _, i := range tt.saveOrder {
				if err := hs[i].Save(); err != nil {
					t.Fatalf("Save %d: %v", i, err)
				}
			}
			want := []string{"acme/old", "acme/other", "acme/tool"}
			if got := repos(saved(t, path)); !slices.Equal(got, want) {
				t.Errorf("saved Packages = %v, want %v", got, want)
			}
		})
	}
}

func TestSaveSamePackageLastSaveWins(t *testing.T) {
	t.Parallel()
	tool := Package{ID: "rec1", Owner: "acme", Repo: "tool", Tag: "v1.2.0", InstalledAt: firstInstall, UpdatedAt: firstInstall}
	pin := func(h *History) error { return h.SetPin(tool, PinMinor) }
	remove := func(h *History) error { return h.Remove(tool) }
	upgrade := func(tag string) func(h *History) error {
		return func(h *History) error {
			_, err := h.RecordInstall(Install{Owner: "acme", Repo: "tool", Tag: tag})
			return err
		}
	}

	tests := []struct {
		name string
		// first saves before last.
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
			name:  "upgrade keeps a Pin level saved meanwhile",
			first: pin, last: upgrade("v1.3.0"),
			want: []Package{{ID: "rec1", Owner: "acme", Repo: "tool", Tag: "v1.3.0", PinLevel: PinMinor, InstalledAt: firstInstall, UpdatedAt: testNow}},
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
			for i, h := range hs {
				if err := h.Save(); err != nil {
					t.Fatalf("Save %d: %v", i, err)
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

func TestSaveKeepsPackagesAnotherRunChanged(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// change runs in the History that saves last; the other History
		// installs acme/other and, given a path, reinstalls acme/gone there.
		change func(t *testing.T, h *History)
		want   []string
	}{
		{
			name:   "clear keeps a Package recorded meanwhile",
			change: func(_ *testing.T, h *History) { h.Clear() },
			want:   []string{"acme/other"},
		},
		{
			name:   "prune keeps a Package reinstalled meanwhile",
			change: func(_ *testing.T, h *History) { h.Prune(false) },
			want:   []string{"acme/gone", "acme/kept", "acme/other"},
		},
		{
			name: "moving a Binary keeps a Package recorded meanwhile",
			change: func(t *testing.T, h *History) {
				if _, err := h.MoveBinary("/old/kept", "/new/kept"); err != nil {
					t.Fatalf("MoveBinary: %v", err)
				}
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
			if err := hs[0].Save(); err != nil {
				t.Fatalf("Save: %v", err)
			}
			// MoveBinary saves for itself, so it runs after the other Save.
			tt.change(t, hs[1])
			if err := hs[1].Save(); err != nil {
				t.Fatalf("Save: %v", err)
			}
			if got := repos(saved(t, path)); !slices.Equal(got, tt.want) {
				t.Errorf("saved Packages = %v, want %v", got, tt.want)
			}
			if got := repos(hs[1].Packages()); !slices.Equal(got, tt.want) {
				t.Errorf("Packages after Save = %v, want what was saved, %v", got, tt.want)
			}
		})
	}
}

func TestConcurrentSavesKeepEveryPackage(t *testing.T) {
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
			if _, err := h.RecordInstall(Install{Owner: "acme", Repo: fmt.Sprintf("tool%d", i)}); err != nil {
				errs <- err
				return
			}
			errs <- h.Save()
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
