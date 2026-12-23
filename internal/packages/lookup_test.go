package packages

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/github/githubtest"
	"github.com/JakeTRogers/getRelease/v2/internal/lookup"
)

// TestOutcomeSaysWhatTypingABinarysNameRuns checks that the Binaries an
// Install or Upgrade put on disk are looked up on PATH, and no others.
func TestOutcomeSaysWhatTypingABinarysNameRuns(t *testing.T) {
	t.Parallel()

	install := func(opts InstallOptions) func(*fixture) (Outcome, error) {
		return func(f *fixture) (Outcome, error) { return f.manager().Install(toolRef, opts) }
	}
	upgradeFrom := func(tag string, opts UpgradeOptions) func(*fixture) (Outcome, error) {
		return func(f *fixture) (Outcome, error) {
			return f.manager().Upgrade(f.installed(seed{owner: "cli", repo: "tool", tag: tag}), opts)
		}
	}
	shadowed := func(binary, other string) lookup.Findings {
		return lookup.Findings{Shadowed: []lookup.Shadowed{{Name: "tool", InstallPath: binary, By: other}}}
	}
	notOnPath := func(binary, _ string) lookup.Findings {
		return lookup.Findings{NotOnPath: []string{binary}}
	}
	nothing := func(string, string) lookup.Findings { return lookup.Findings{} }

	tests := []struct {
		name string
		// run installs or upgrades cli/tool, whose latest Release is v2.0.0.
		run func(f *fixture) (Outcome, error)
		// otherFirst puts a directory with another file named tool first on
		// PATH; offPath leaves the Install directory off it.
		otherFirst, offPath bool
		wantKind            Kind
		// want is the Outcome's Lookup, when the Binary is installed as tool
		// at binary and the other file is at other.
		want func(binary, other string) lookup.Findings
	}{
		{name: "Install of a Shadowed Binary", run: install(InstallOptions{}), otherFirst: true, wantKind: Installed, want: shadowed},
		{name: "Install of a Shadowed Binary off PATH", run: install(InstallOptions{}), otherFirst: true, offPath: true, wantKind: Installed, want: shadowed},
		{name: "Install off PATH", run: install(InstallOptions{}), offPath: true, wantKind: Installed, want: notOnPath},
		{name: "Install on PATH", run: install(InstallOptions{}), wantKind: Installed, want: nothing},
		{name: "Install under a name nothing else has", run: install(InstallOptions{InstallAs: "tool2"}), otherFirst: true, wantKind: Installed, want: nothing},
		{name: "Upgrade of a Shadowed Binary", run: upgradeFrom("v1.0.0", UpgradeOptions{}), otherFirst: true, wantKind: Upgraded, want: shadowed},
		{name: "Upgrade off PATH", run: upgradeFrom("v1.0.0", UpgradeOptions{}), offPath: true, wantKind: Upgraded, want: notOnPath},
		{name: "download only", run: install(InstallOptions{DownloadOnly: true}), otherFirst: true, wantKind: Downloaded, want: nothing},
		{name: "dry run", run: upgradeFrom("v1.0.0", UpgradeOptions{DryRun: true}), otherFirst: true, wantKind: WouldUpgrade, want: nothing},
		{name: "unchanged", run: upgradeFrom("v2.0.0", UpgradeOptions{}), otherFirst: true, wantKind: Unchanged, want: nothing},
		{
			name: "failed once the Binary is on disk",
			run: func(f *fixture) (Outcome, error) {
				m := f.manager()
				// Recording reads History again, and cannot.
				if err := os.WriteFile(f.historyPath, []byte("{"), 0o644); err != nil {
					f.t.Fatal(err)
				}
				o, err := m.Install(toolRef, InstallOptions{})
				if !exists(filepath.Join(f.binDir, "tool")) {
					f.t.Error("no Binary on disk, want the Install to fail after putting it there")
				}
				return o, err
			},
			otherFirst: true,
			wantKind:   Failed,
			want:       nothing,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.serve("cli/tool", release("tool", "v2.0.0", 30))
			other := filepath.Join(t.TempDir(), "tool")
			if err := os.WriteFile(other, []byte(githubtest.Script), 0o755); err != nil {
				t.Fatal(err)
			}
			f.path = nil
			if tt.otherFirst {
				f.path = append(f.path, filepath.Dir(other))
			}
			if !tt.offPath {
				f.path = append(f.path, f.binDir)
			}

			got, err := tt.run(f)
			if err != nil || got.Kind != tt.wantKind {
				t.Fatalf("Outcome = %s (%v), %v; want %s", got.Kind, got.Err, err, tt.wantKind)
			}
			want := tt.want(filepath.Join(f.binDir, "tool"), other)
			if !reflect.DeepEqual(got.Lookup, want) {
				t.Errorf("Outcome Lookup = %+v, want %+v", got.Lookup, want)
			}
			if e, _ := f.event(EventFinished); !reflect.DeepEqual(e.Outcome.Lookup, want) {
				t.Errorf("EventFinished Lookup = %+v, want %+v", e.Outcome.Lookup, want)
			}
		})
	}
}
