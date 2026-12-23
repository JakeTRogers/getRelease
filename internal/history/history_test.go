package history

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JakeTRogers/getRelease/v2/internal/platform"
	"github.com/JakeTRogers/getRelease/v2/internal/semver"
)

var (
	firstInstall = time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	testNow      = time.Date(2026, time.June, 1, 12, 0, 0, 0, time.UTC)
)

// writeHistory writes pkgs as a History file in a new temporary directory and
// returns its path.
func writeHistory(t *testing.T, pkgs ...Package) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "history.json")
	data, err := json.Marshal(historyFile{Version: 1, Packages: pkgs})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// openHistory opens a History holding pkgs, on a clock fixed at testNow.
func openHistory(t *testing.T, pkgs ...Package) *History {
	t.Helper()
	h, err := Open(writeHistory(t, pkgs...), WithClock(func() time.Time { return testNow }))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return h
}

// installedFile creates a file standing for an installed Binary and returns
// its path.
func installedFile(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// unexaminablePath returns a path that cannot be examined, so that nobody can
// say whether a Binary is there. Its name is longer than any filesystem
// allows, which holds even when the tests run as root.
func unexaminablePath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), strings.Repeat("x", 300))
}

func TestRecordInstall(t *testing.T) {
	t.Parallel()

	existing := Package{
		ID: "rec1", Owner: "acme", Repo: "tool", Tag: "v1.0.0", PinLevel: PinMinor,
		Asset:        AssetInfo{Name: "tool_linux_amd64.tar.gz", URL: "https://old"},
		AssetPattern: platform.AssetPattern{Glob: "tool_linux_*", Given: true},
		Binaries:     []Binary{{Name: "tool", InstalledAs: "tool", InstallPath: "/bin/tool"}},
		OS:           "linux",
		Arch:         "amd64",
		InstalledAt:  firstInstall,
		UpdatedAt:    firstInstall,
	}
	newBinaries := []Binary{{Name: "tool", InstalledAs: "tl", InstallPath: "/opt/tl"}}

	tests := []struct {
		name    string
		history []Package
		install Install
		want    []Package
	}{
		{
			name: "first install gets an ID and both timestamps",
			install: Install{
				Host: "github.com", Owner: "acme", Repo: "tool", Tag: "v1.0.0", OS: "linux", Arch: "amd64",
				Asset: AssetInfo{Name: "tool_1.0.0_linux_amd64.tar.gz"}, Binaries: newBinaries,
			},
			want: []Package{{
				Owner: "acme", Repo: "tool", Tag: "v1.0.0", OS: "linux", Arch: "amd64",
				Asset:        AssetInfo{Name: "tool_1.0.0_linux_amd64.tar.gz"},
				AssetPattern: platform.AssetPattern{Glob: "tool_*_linux_amd64.tar.gz"},
				Binaries:     newBinaries, InstalledAt: testNow, UpdatedAt: testNow,
			}},
		},
		{
			name:    "reinstall keeps ID, InstalledAt, Pin level and given Asset pattern and refreshes the rest",
			history: []Package{existing},
			install: Install{
				Owner: "Acme", Repo: "Tool", Tag: "v1.1.0", OS: "darwin", Arch: "arm64",
				Asset:    AssetInfo{Name: "tool_darwin_arm64.tar.gz", URL: "https://new", Digest: "sha256:ab12"},
				Binaries: newBinaries,
			},
			want: []Package{{
				ID: "rec1", Owner: "Acme", Repo: "Tool", Tag: "v1.1.0", PinLevel: PinMinor,
				Asset:        AssetInfo{Name: "tool_darwin_arm64.tar.gz", URL: "https://new", Digest: "sha256:ab12"},
				AssetPattern: platform.AssetPattern{Glob: "tool_linux_*", Given: true},
				Binaries:     newBinaries, OS: "darwin", Arch: "arm64",
				InstalledAt: firstInstall, UpdatedAt: testNow,
			}},
		},
		{
			name:    "github.com is stored as the empty Host whatever its spelling",
			history: []Package{existing},
			install: Install{Host: "GitHub.com", Owner: "acme", Repo: "tool", Tag: "v1.0.0", OS: "linux", Arch: "amd64"},
			want: []Package{{
				ID: "rec1", Owner: "acme", Repo: "tool", Tag: "v1.0.0", PinLevel: PinMinor,
				AssetPattern: platform.AssetPattern{Glob: "tool_linux_*", Given: true},
				OS:           "linux", Arch: "amd64", InstalledAt: firstInstall, UpdatedAt: testNow,
			}},
		},
		{
			name:    "same owner/repo on another Host is a separate Package",
			history: []Package{existing},
			install: Install{Host: "Acme.GHE.com", Owner: "acme", Repo: "tool", Tag: "v2.0.0"},
			want: []Package{existing, {
				Host: "acme.ghe.com", Owner: "acme", Repo: "tool", Tag: "v2.0.0",
				InstalledAt: testNow, UpdatedAt: testNow,
			}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := openHistory(t, tt.history...)

			if _, err := h.RecordInstall(tt.install); err != nil {
				t.Fatalf("RecordInstall: %v", err)
			}
			reopened, err := Open(h.path)
			if err != nil {
				t.Fatalf("reopen: %v", err)
			}

			got := reopened.Packages()
			if len(got) != len(tt.want) {
				t.Fatalf("Packages = %+v, want %+v", got, tt.want)
			}
			for i := range got {
				want := tt.want[i]
				if want.ID == "" {
					if len(got[i].ID) != 8 {
						t.Errorf("Package %d ID = %q, want a generated 8-character ID", i, got[i].ID)
					}
					want.ID = got[i].ID
				}
				assertPackage(t, got[i], want)
			}
		})
	}
}

func TestRecordInstallSettlesTheAssetPattern(t *testing.T) {
	t.Parallel()

	// before is the Package that an earlier install from asset left, with
	// pattern.
	before := func(asset string, pattern platform.AssetPattern) []Package {
		return []Package{{ID: "rec1", Owner: "acme", Repo: "tool", Tag: "v1.0.0", Asset: AssetInfo{Name: asset}, AssetPattern: pattern}}
	}
	tests := []struct {
		name    string
		history []Package
		// given is the glob the user gave for the install.
		given string
		want  platform.AssetPattern
	}{
		{
			name: "first install has the one derived from its Asset",
			want: platform.AssetPattern{Glob: "tool-*-linux-amd64"},
		},
		{
			name:  "first install has the one given for it",
			given: "TOOL-*-linux-*",
			want:  platform.AssetPattern{Glob: "TOOL-*-linux-*", Given: true},
		},
		{
			name:    "reinstall keeps the one given for the Package",
			history: before("tool-v1.0.0-linux-amd64", platform.AssetPattern{Glob: "tool-*", Given: true}),
			want:    platform.AssetPattern{Glob: "tool-*", Given: true},
		},
		{
			name:    "one given for the reinstall replaces the one given for the Package",
			history: before("tool-v1.0.0-linux-amd64", platform.AssetPattern{Glob: "other-*", Given: true}),
			given:   "tool-*",
			want:    platform.AssetPattern{Glob: "tool-*", Given: true},
		},
		{
			name:    "upgrade has the one derived from its new Asset",
			history: before("tool-v1.0.0-linux-amd64", platform.AssetPattern{}),
			want:    platform.AssetPattern{Glob: "tool-*-linux-amd64"},
		},
		{
			name:    "upgrade to another kind of Asset replaces the one derived before",
			history: before("tool-v1.0.0-linux-x86_64-gnu", platform.AssetPattern{Glob: "tool-*-linux-x86_64-gnu"}),
			want:    platform.AssetPattern{Glob: "tool-*-linux-amd64"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := openHistory(t, tt.history...)

			recorded, err := h.RecordInstall(Install{
				Owner: "acme", Repo: "tool", Tag: "v2.0.0",
				Asset: AssetInfo{Name: "tool-v2.0.0-linux-amd64"}, GivenPattern: tt.given,
			})
			if err != nil {
				t.Fatalf("RecordInstall: %v", err)
			}
			// Reading the file derives a pattern that is missing from it, so only
			// the Package that RecordInstall returns shows that it recorded one.
			if got := recorded.Package.AssetPattern; got != tt.want {
				t.Errorf("recorded Asset pattern = %+v, want %+v", got, tt.want)
			}
			if got := saved(t, h.path)[0].AssetPattern; got != tt.want {
				t.Errorf("Asset pattern read back = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestRecordInstallRejectsUnsupportedHost(t *testing.T) {
	t.Parallel()
	h := openHistory(t)
	if _, err := h.RecordInstall(Install{Host: "example.com", Owner: "acme", Repo: "tool"}); err == nil {
		t.Fatal("RecordInstall with an unsupported Host returned nil error")
	}
	if got := h.Packages(); len(got) != 0 {
		t.Fatalf("Packages = %+v, want none", got)
	}
}

func TestRecordInstallReportsPreviousInstall(t *testing.T) {
	t.Parallel()
	kept := installedFile(t, "kept")
	stale := installedFile(t, "stale")
	unexaminable := unexaminablePath(t)
	h := openHistory(t, Package{
		ID: "rec1", Owner: "acme", Repo: "tool", Tag: "v1.0.0",
		Binaries: []Binary{
			{Name: "kept", InstallPath: kept},
			{Name: "stale", InstallPath: stale},
			{Name: "gone", InstallPath: filepath.Join(t.TempDir(), "gone")},
			{Name: "unexaminable", InstallPath: unexaminable},
			{Name: "unrecorded"},
		},
	})

	got, err := h.RecordInstall(Install{Owner: "acme", Repo: "tool", Tag: "v1.1.0", Binaries: []Binary{{Name: "kept", InstallPath: kept}}})
	if err != nil {
		t.Fatalf("RecordInstall: %v", err)
	}
	if got.Previous == nil || got.Previous.Tag != "v1.0.0" {
		t.Fatalf("Previous = %+v, want the v1.0.0 install", got.Previous)
	}
	if want := []string{stale, unexaminable}; !slices.Equal(got.Untracked, want) {
		t.Errorf("Untracked = %v, want %v", got.Untracked, want)
	}
	if got.Package.Tag != "v1.1.0" || got.Package.ID != "rec1" {
		t.Errorf("Package = %+v, want rec1 at v1.1.0", got.Package)
	}

	first, err := openHistory(t).RecordInstall(Install{Owner: "acme", Repo: "tool"})
	if err != nil {
		t.Fatalf("RecordInstall first install: %v", err)
	}
	if first.Previous != nil || first.Untracked != nil {
		t.Errorf("first install result = %+v, want no previous install", first)
	}
}

func assertPackage(t *testing.T, got, want Package) {
	t.Helper()
	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("Package =\n  %s\nwant\n  %s", gotJSON, wantJSON)
	}
}

func TestParseTarget(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in      string
		want    Target
		wantErr bool
	}{
		{in: "fzf", want: Target{Binary: "fzf"}},
		{in: "junegunn/fzf", want: Target{Owner: "junegunn", Repo: "fzf"}},
		{in: "acme.ghe.com/acme/tool", want: Target{Host: "acme.ghe.com", Owner: "acme", Repo: "tool"}},
		{in: "GitHub.com/junegunn/fzf", want: Target{Host: "github.com", Owner: "junegunn", Repo: "fzf"}},
		{in: "", wantErr: true},
		{in: "junegunn/", wantErr: true},
		{in: "junegunn/fzf@v1.0.0", wantErr: true},
		{in: "example.com/acme/tool", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			t.Parallel()
			got, err := ParseTarget(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParseTarget(%q) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("ParseTarget(%q) = %+v, want %+v", tt.in, got, tt.want)
			}
		})
	}
}

func TestRepoTarget(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name              string
		host, owner, repo string
		want              Target
		wantErr           bool
	}{
		{name: "owner and repo", owner: "acme", repo: "tool", want: Target{Owner: "acme", Repo: "tool"}},
		{name: "with Host", host: "ACME.ghe.com", owner: "acme", repo: "tool", want: Target{Host: "acme.ghe.com", Owner: "acme", Repo: "tool"}},
		{name: "unsupported Host", host: "example.com", owner: "acme", repo: "tool", wantErr: true},
		{name: "missing repo", owner: "acme", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := RepoTarget(tt.host, tt.owner, tt.repo)
			if (err != nil) != tt.wantErr {
				t.Fatalf("RepoTarget error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("RepoTarget = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestResolve(t *testing.T) {
	t.Parallel()
	pkgs := []Package{
		{ID: "gh", Owner: "acme", Repo: "tool", Binaries: []Binary{{Name: "tool_linux", InstalledAs: "tool"}}},
		{ID: "ghe", Host: "acme.ghe.com", Owner: "acme", Repo: "tool", Binaries: []Binary{{Name: "tool", InstalledAs: "tool"}}},
		{ID: "fzf", Owner: "JuneGunn", Repo: "FZF", Binaries: []Binary{{Name: "fzf"}}},
		{ID: "bat", Owner: "sharkdp", Repo: "bat", Binaries: []Binary{{Name: "bat-x86_64", InstalledAs: "bat"}}},
	}

	tests := []struct {
		name           string
		target         Target
		wantID         string
		wantAmbiguous  AmbiguityKind
		wantCandidates []string
		wantNotFound   bool
	}{
		{name: "binary by original name", target: Target{Binary: "fzf"}, wantID: "fzf"},
		{name: "binary by Install-as name", target: Target{Binary: "bat"}, wantID: "bat"},
		{name: "binary by original name when renamed", target: Target{Binary: "bat-x86_64"}, wantID: "bat"},
		{name: "owner/repo ignores case", target: Target{Owner: "junegunn", Repo: "fzf"}, wantID: "fzf"},
		{name: "host/owner/repo ignores case", target: Target{Host: "ACME.GHE.COM", Owner: "Acme", Repo: "Tool"}, wantID: "ghe"},
		{name: "github.com/owner/repo", target: Target{Host: "github.com", Owner: "acme", Repo: "tool"}, wantID: "gh"},
		{
			name: "binary in several Packages", target: Target{Binary: "tool"},
			wantAmbiguous: AmbiguousBinary, wantCandidates: []string{"gh", "ghe"},
		},
		{
			name: "owner/repo on several Hosts", target: Target{Owner: "acme", Repo: "tool"},
			wantAmbiguous: AmbiguousRepo, wantCandidates: []string{"gh", "ghe"},
		},
		{name: "unknown binary", target: Target{Binary: "missing"}, wantNotFound: true},
		{name: "unknown owner/repo", target: Target{Owner: "acme", Repo: "missing"}, wantNotFound: true},
		{name: "owner/repo on another Host", target: Target{Host: "other.ghe.com", Owner: "junegunn", Repo: "fzf"}, wantNotFound: true},
		{name: "binary name is exact", target: Target{Binary: "FZF"}, wantNotFound: true},
	}

	h := openHistory(t, pkgs...)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := h.Resolve(tt.target)

			if tt.wantNotFound != errors.Is(err, ErrNotFound) {
				t.Fatalf("Resolve error = %v, want ErrNotFound %v", err, tt.wantNotFound)
			}
			if ambiguous, ok := errors.AsType[*AmbiguousError](err); ok {
				if ambiguous.Kind != tt.wantAmbiguous {
					t.Errorf("Kind = %v, want %v", ambiguous.Kind, tt.wantAmbiguous)
				}
				var ids []string
				for _, c := range ambiguous.Candidates {
					ids = append(ids, c.ID)
				}
				if !slices.Equal(ids, tt.wantCandidates) {
					t.Errorf("Candidates = %v, want %v", ids, tt.wantCandidates)
				}
				return
			}
			if tt.wantAmbiguous != 0 {
				t.Fatalf("Resolve error = %v, want *AmbiguousError", err)
			}
			if tt.wantNotFound {
				return
			}
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if got.ID != tt.wantID {
				t.Errorf("Resolve = %s, want %s", got.ID, tt.wantID)
			}
		})
	}
}

func TestResolveBinaryNameWithoutExe(t *testing.T) {
	t.Parallel()
	bat := Package{Owner: "sharkdp", Repo: "bat", Binaries: []Binary{{Name: "bat.exe", InstalledAs: "bat.exe"}}}
	renamed := Package{Owner: "sharkdp", Repo: "bat", Binaries: []Binary{{Name: "bat-x64.exe", InstalledAs: "bat.exe"}}}
	upper := Package{Owner: "acme", Repo: "tool", Binaries: []Binary{{Name: "TOOL.EXE"}}}
	exact := Package{Owner: "ops", Repo: "cat", Binaries: []Binary{{Name: "bat"}}}
	fork := Package{Owner: "fork", Repo: "bat", Binaries: []Binary{{Name: "bat.exe"}}}

	tests := []struct {
		name          string
		packages      []Package
		target        string
		want          string
		wantAmbiguous []string
	}{
		{name: "without .exe", packages: []Package{bat}, target: "bat", want: "sharkdp/bat"},
		{name: "full name", packages: []Package{bat}, target: "bat.exe", want: "sharkdp/bat"},
		{name: "original name without .exe", packages: []Package{renamed}, target: "bat-x64", want: "sharkdp/bat"},
		{name: "full original name", packages: []Package{renamed}, target: "bat-x64.exe", want: "sharkdp/bat"},
		{name: "Install-as name without .exe", packages: []Package{renamed}, target: "bat", want: "sharkdp/bat"},
		{name: "full Install-as name", packages: []Package{renamed}, target: "bat.exe", want: "sharkdp/bat"},
		{name: "case of .exe is ignored", packages: []Package{upper}, target: "TOOL", want: "acme/tool"},
		{name: "case of the rest is not", packages: []Package{upper}, target: "tool"},
		{name: "exact match wins", packages: []Package{bat, exact}, target: "bat", want: "ops/cat"},
		{name: "full name beside an exact match", packages: []Package{exact, bat}, target: "bat.exe", want: "sharkdp/bat"},
		{name: "several Packages", packages: []Package{bat, fork}, target: "bat", wantAmbiguous: []string{"sharkdp/bat", "fork/bat"}},
		{name: "part of a name", packages: []Package{bat}, target: "ba"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := openHistory(t, tt.packages...).Resolve(Target{Binary: tt.target})

			if tt.wantAmbiguous != nil {
				ambiguous, ok := errors.AsType[*AmbiguousError](err)
				if !ok || ambiguous.Kind != AmbiguousBinary || !slices.Equal(ambiguous.Targets, tt.wantAmbiguous) {
					t.Fatalf("Resolve error = %v, want a binary name that is ambiguous between %v", err, tt.wantAmbiguous)
				}
				return
			}
			if tt.want == "" {
				want := fmt.Sprintf("no Package in History for %q; use 'getRelease history list' to see installed Packages", tt.target)
				if !errors.Is(err, ErrNotFound) || err.Error() != want {
					t.Fatalf("Resolve error = %v, want %s", err, want)
				}
				return
			}
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if got.Label() != tt.want {
				t.Errorf("Resolve = %s, want %s", got.Label(), tt.want)
			}
		})
	}
}

func TestAmbiguousErrorNamesCopyPasteableTargets(t *testing.T) {
	t.Parallel()
	h := openHistory(t,
		Package{ID: "gh", Owner: "acme", Repo: "tool", Binaries: []Binary{{Name: "tool"}}},
		Package{ID: "ghe", Host: "acme.ghe.com", Owner: "acme", Repo: "tool", Binaries: []Binary{{Name: "tool"}}},
		Package{ID: "other", Owner: "ops", Repo: "tool", Binaries: []Binary{{Name: "tool"}}},
	)

	tests := []struct {
		name   string
		target Target
		want   []string
	}{
		// acme/tool alone would be ambiguous, so it is named with its Host.
		{name: "binary", target: Target{Binary: "tool"}, want: []string{"github.com/acme/tool", "acme.ghe.com/acme/tool", "ops/tool"}},
		{name: "owner/repo", target: Target{Owner: "acme", Repo: "tool"}, want: []string{"github.com/acme/tool", "acme.ghe.com/acme/tool"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := h.Resolve(tt.target)
			var ambiguous *AmbiguousError
			if !errors.As(err, &ambiguous) {
				t.Fatalf("Resolve error = %v, want *AmbiguousError", err)
			}
			if !slices.Equal(ambiguous.Targets, tt.want) {
				t.Errorf("Targets = %v, want %v", ambiguous.Targets, tt.want)
			}
			for _, target := range ambiguous.Targets {
				parsed, err := ParseTarget(target)
				if err != nil {
					t.Fatalf("ParseTarget(%q): %v", target, err)
				}
				if _, err := h.Resolve(parsed); err != nil {
					t.Errorf("Resolve(%q) = %v, want one Package", target, err)
				}
			}
		})
	}
}

func TestResolvedPackageDoesNotAliasHistory(t *testing.T) {
	t.Parallel()
	h := openHistory(t, Package{ID: "rec1", Owner: "acme", Repo: "tool", Binaries: []Binary{{Name: "tool", InstallPath: "/bin/tool"}}})

	resolved, err := h.Resolve(Target{Binary: "tool"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	resolved.Binaries[0].InstallPath = "/changed"
	listed := h.Packages()
	listed[0].Binaries[0].InstallPath = "/changed"

	if got := h.Packages()[0].Binaries[0].InstallPath; got != "/bin/tool" {
		t.Fatalf("InstallPath in History = %q after changing returned copies, want /bin/tool", got)
	}
}

func TestSetPin(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		tag     string
		from    PinLevel
		level   PinLevel
		wantErr bool
	}{
		{name: "minor on a semver tag", tag: "v1.2.3", level: PinMinor},
		{name: "major on a semver tag", tag: "v1.2.3", level: PinMajor},
		{name: "patch on any tag", tag: "nightly", level: PinPatch},
		{name: "unpin", tag: "nightly", from: PinPatch, level: PinNone},
		{name: "minor needs a semver tag", tag: "nightly", level: PinMinor, wantErr: true},
		{name: "unknown level", tag: "v1.2.3", level: PinLevel("latest"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := openHistory(t, Package{ID: "rec1", Owner: "acme", Repo: "tool", Tag: tt.tag, PinLevel: tt.from, UpdatedAt: firstInstall})
			p := h.Packages()[0]

			err := h.SetPin(p, tt.level)
			if (err != nil) != tt.wantErr {
				t.Fatalf("SetPin error = %v, wantErr %v", err, tt.wantErr)
			}
			want := tt.level
			wantUpdated := testNow
			if tt.wantErr {
				want, wantUpdated = tt.from, firstInstall
			}
			got := h.Packages()[0]
			if got.PinLevel != want || !got.UpdatedAt.Equal(wantUpdated) {
				t.Errorf("Pin level, UpdatedAt = %q, %v; want %q, %v", got.PinLevel, got.UpdatedAt, want, wantUpdated)
			}
		})
	}
}

func TestPinLevelRange(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		level   PinLevel
		tag     string
		want    string
		wantErr bool
	}{
		{name: "patch locks to the tag", level: PinPatch, tag: "v1.4.2", want: "locked to v1.4.2"},
		{name: "patch accepts any tag", level: PinPatch, tag: "nightly", want: "locked to nightly"},
		{name: "minor allows the minor line", level: PinMinor, tag: "v1.4.2", want: "within v1.4.x"},
		{name: "major allows the major line", level: PinMajor, tag: "1.4.2", want: "within v1.x"},
		{name: "no Pin level allows any Release", level: PinNone, tag: "nightly", want: "any release"},
		{name: "minor needs a semver tag", level: PinMinor, tag: "nightly", wantErr: true},
		{name: "major needs a semver tag", level: PinMajor, tag: "v1.4.2-rc.1", wantErr: true},
		{name: "unknown level", level: PinLevel("latest"), tag: "v1.4.2", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := tt.level.Range(tt.tag)
			if (err != nil) != tt.wantErr || (err == nil && got.String() != tt.want) {
				t.Fatalf("PinLevel(%q).Range(%q) = %q, %v; want %q, error %v", tt.level, tt.tag, got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestPinRangeAllows(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		level PinLevel
		// allowed and refused are the versions a Package at v1.4.2 may and
		// may not move to.
		allowed []string
		refused []string
	}{
		{name: "patch allows nothing", level: PinPatch, refused: []string{"v1.4.3", "v1.5.0", "v2.0.0", "v1.4.2"}},
		{name: "minor allows newer patch releases", level: PinMinor, allowed: []string{"v1.4.3", "v1.4.10"}, refused: []string{"v1.5.0", "v2.0.0", "v1.4.2", "v1.4.1"}},
		{name: "major allows newer minor and patch releases", level: PinMajor, allowed: []string{"v1.4.3", "v1.5.0"}, refused: []string{"v2.0.0", "v1.4.2", "v1.3.9", "v0.9.0"}},
		{name: "no Pin level allows any Release", level: PinNone, allowed: []string{"v1.4.3", "v2.0.0", "v1.4.2", "v0.9.0"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r, err := tt.level.Range("v1.4.2")
			if err != nil {
				t.Fatalf("Range error: %v", err)
			}
			for want, tags := range map[bool][]string{true: tt.allowed, false: tt.refused} {
				for _, tag := range tags {
					version, err := semver.Parse(tag)
					if err != nil {
						t.Fatal(err)
					}
					if got := r.Allows(version); got != want {
						t.Errorf("Allows(%s) = %v, want %v", tag, got, want)
					}
				}
			}
		})
	}
}

func TestPinLevelsSayWhatEachAllows(t *testing.T) {
	t.Parallel()
	want := []struct {
		level   PinLevel
		summary string
	}{
		{PinPatch, "lock to the current exact release"},
		{PinMinor, "allow patch updates within the current minor"},
		{PinMajor, "allow minor and patch updates within the current major"},
	}

	levels := PinLevels()

	if len(levels) != len(want) {
		t.Fatalf("PinLevels() = %q, want %d levels", levels, len(want))
	}
	for i, w := range want {
		if levels[i] != w.level || levels[i].Summary() != w.summary {
			t.Errorf("PinLevels()[%d] = %q, which says %q; want %q, %q", i, levels[i], levels[i].Summary(), w.level, w.summary)
		}
	}
}

func TestSetPinUnknownPackage(t *testing.T) {
	t.Parallel()
	h := openHistory(t)
	if err := h.SetPin(Package{ID: "gone", Owner: "acme", Repo: "tool"}, PinPatch); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetPin error = %v, want ErrNotFound", err)
	}
}

func TestRemoveAndByID(t *testing.T) {
	t.Parallel()
	h := openHistory(t,
		Package{ID: "rec1", Owner: "acme", Repo: "tool"},
		Package{ID: "rec2", Owner: "ops", Repo: "helper"},
	)

	p, ok := h.ByID("rec1")
	if !ok || p.Label() != "acme/tool" {
		t.Fatalf("ByID(rec1) = %+v, %v; want acme/tool", p, ok)
	}
	if _, ok := h.ByID("missing"); ok {
		t.Fatal("ByID(missing) found a Package")
	}

	if err := h.Remove(p); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := h.Remove(p); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Remove again error = %v, want ErrNotFound", err)
	}
	if got := h.Packages(); len(got) != 1 || got[0].ID != "rec2" {
		t.Fatalf("Packages after Remove = %+v, want only rec2", got)
	}
}

func TestInstalledAndPrune(t *testing.T) {
	t.Parallel()
	present := Binary{InstallPath: installedFile(t, "present")}
	missing := Binary{InstallPath: filepath.Join(t.TempDir(), "missing")}
	dangling := Binary{InstallPath: filepath.Join(t.TempDir(), "dangling")}
	if err := os.Symlink(missing.InstallPath, dangling.InstallPath); err != nil {
		t.Fatal(err)
	}
	underFile := Binary{InstallPath: filepath.Join(present.InstallPath, "tool")}
	unexaminable := Binary{InstallPath: unexaminablePath(t)}
	other := Binary{InstallPath: unexaminablePath(t)}
	pkgs := []Package{
		{ID: "installed", Owner: "a", Repo: "installed", Binaries: []Binary{missing, present}},
		{ID: "missing", Owner: "a", Repo: "missing", Binaries: []Binary{missing}},
		{ID: "dangling", Owner: "a", Repo: "dangling", Binaries: []Binary{dangling}},
		{ID: "under-a-file", Owner: "a", Repo: "under-a-file", Binaries: []Binary{underFile}},
		{ID: "no-path", Owner: "a", Repo: "no-path", Binaries: []Binary{{Name: "tool"}}},
		{ID: "no-binaries", Owner: "a", Repo: "no-binaries"},
		{ID: "unexaminable", Owner: "a", Repo: "unexaminable", Binaries: []Binary{unexaminable, other}},
		{ID: "missing-unexaminable", Owner: "a", Repo: "missing-unexaminable", Binaries: []Binary{missing, unexaminable}},
		{ID: "installed-unexaminable", Owner: "a", Repo: "installed-unexaminable", Binaries: []Binary{unexaminable, present}},
	}
	installed := []string{"installed", "unexaminable", "missing-unexaminable", "installed-unexaminable"}

	tests := []struct {
		name   string
		dryRun bool
		want   []string
	}{
		{name: "dry run leaves History alone", dryRun: true, want: ids(pkgs)},
		{name: "prune removes Packages not installed", want: installed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := openHistory(t, pkgs...)

			if got := ids(h.Installed()); !slices.Equal(got, installed) {
				t.Errorf("Installed = %v, want %v", got, installed)
			}
			pruned, err := h.Prune(tt.dryRun)
			if err != nil {
				t.Fatalf("Prune: %v", err)
			}
			if got, want := ids(pruned.Packages), []string{"missing", "dangling", "under-a-file", "no-path", "no-binaries"}; !slices.Equal(got, want) {
				t.Errorf("Prune removed %v, want %v", got, want)
			}
			// A Package with a Binary on disk is kept for that one, whatever
			// becomes of its others.
			want := []string{
				"unexaminable " + unexaminable.InstallPath,
				"unexaminable " + other.InstallPath,
				"missing-unexaminable " + unexaminable.InstallPath,
			}
			if got := unexamined(t, pruned); !slices.Equal(got, want) {
				t.Errorf("Prune kept for a Binary it could not examine:\n%v\nwant\n%v", got, want)
			}
			if got := ids(h.Packages()); !slices.Equal(got, tt.want) {
				t.Errorf("Packages after Prune = %v, want %v", got, tt.want)
			}
		})
	}
}

// unexamined returns, for each Binary that Prune could not examine, the ID of
// its Package and the path that the error saying why names.
func unexamined(t *testing.T, pruned Pruned) []string {
	t.Helper()
	out := []string{}
	for _, u := range pruned.Unexamined {
		why, ok := errors.AsType[*fs.PathError](u.Err)
		if !ok {
			t.Errorf("Prune says of a Binary of %s it could not examine: %v, want an error naming its path", u.Package.ID, u.Err)
			continue
		}
		out = append(out, u.Package.ID+" "+why.Path)
	}
	return out
}

func TestBinaryOnDisk(t *testing.T) {
	t.Parallel()
	file := installedFile(t, "tool")
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "gone"), dangling); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		path string
		// want is what OnDisk reports, with an error when wantErr is set.
		want    bool
		wantErr bool
		// wantInstalled is whether the Binary counts as still installed.
		wantInstalled bool
	}{
		{name: "a file", path: file, want: true, wantInstalled: true},
		{name: "a link to a file", path: link, want: true, wantInstalled: true},
		{name: "no recorded path"},
		{name: "nothing at the path", path: filepath.Join(dir, "gone")},
		{name: "a link to nothing", path: dangling},
		{name: "a path that cannot be examined", path: unexaminablePath(t), wantErr: true, wantInstalled: true},
		{name: "a file in the place of its directory", path: filepath.Join(file, "tool"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			bin := Binary{InstallPath: tt.path}

			got, err := bin.OnDisk()
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("OnDisk() = %v, %v; want %v, error %v", got, err, tt.want, tt.wantErr)
			}
			if installed := bin.Installed(); installed != tt.wantInstalled {
				t.Errorf("Installed() = %v, want %v", installed, tt.wantInstalled)
			}
		})
	}
}

func TestBinaryCheckInstallPath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		path    string
		wantErr string
	}{
		{name: "an absolute path to a plain name", path: "/opt/bin/tool"},
		{name: "a relative path", path: "bin/tool", wantErr: "not absolute"},
		{name: "no path", wantErr: "not absolute"},
		{name: "the parent directory as the name", path: "/opt/bin/..", wantErr: "invalid Install-as name"},
		{name: "a control character in the name", path: "/opt/to\x01ol", wantErr: "invalid Install-as name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := Binary{Name: "tool_linux", InstalledAs: "tool", InstallPath: tt.path}.CheckInstallPath()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("CheckInstallPath() error = %v, want none", err)
				}
				return
			}
			if !errors.Is(err, ErrInvalidInstallPath) || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("CheckInstallPath() error = %v, want %v saying %q", err, ErrInvalidInstallPath, tt.wantErr)
			}
			if !strings.Contains(err.Error(), "binary tool") {
				t.Errorf("CheckInstallPath() error = %v, want it to name the Binary", err)
			}
		})
	}
}

func TestClear(t *testing.T) {
	t.Parallel()
	h := openHistory(t,
		Package{ID: "rec1", Owner: "acme", Repo: "tool"},
		Package{ID: "rec2", Owner: "acme", Repo: "other"},
		Package{ID: "rec3", Owner: "acme", Repo: "third"},
	)
	if err := h.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	reopened, err := Open(h.path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if got := reopened.Packages(); len(got) != 0 {
		t.Fatalf("Packages after Clear = %+v, want none", got)
	}
}

func TestMoveBinary(t *testing.T) {
	t.Parallel()
	shared := Package{ID: "rec1", Owner: "acme", Repo: "tool", UpdatedAt: firstInstall, Binaries: []Binary{{Name: "tool", InstallPath: "/old/tool"}, {Name: "x", InstallPath: "/old/x"}}}
	alias := Package{ID: "rec2", Owner: "ops", Repo: "tool", UpdatedAt: firstInstall, Binaries: []Binary{{Name: "tool", InstallPath: "/old/tool"}}}

	tests := []struct {
		name      string
		from      string
		wantMoved bool
		wantPaths [][]string
	}{
		{name: "every Binary at the path follows it", from: "/old/tool", wantMoved: true, wantPaths: [][]string{{"/new/tool", "/old/x"}, {"/new/tool"}}},
		{name: "unrecorded path", from: "/old/other", wantPaths: [][]string{{"/old/tool", "/old/x"}, {"/old/tool"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := openHistory(t, shared, alias)

			moved, err := h.MoveBinary(tt.from, "/new/tool")
			if err != nil {
				t.Fatalf("MoveBinary: %v", err)
			}
			if moved != tt.wantMoved {
				t.Errorf("MoveBinary moved = %v, want %v", moved, tt.wantMoved)
			}
			reopened, err := Open(h.path)
			if err != nil {
				t.Fatalf("reopen: %v", err)
			}
			for i, p := range reopened.Packages() {
				var paths []string
				for _, b := range p.Binaries {
					paths = append(paths, b.InstallPath)
				}
				if !slices.Equal(paths, tt.wantPaths[i]) {
					t.Errorf("%s install paths = %v, want %v", p.ID, paths, tt.wantPaths[i])
				}
				if !p.UpdatedAt.Equal(firstInstall) {
					t.Errorf("%s UpdatedAt = %v, want it unchanged", p.ID, p.UpdatedAt)
				}
			}
		})
	}
}

func TestOthersAt(t *testing.T) {
	t.Parallel()
	at := func(owner, repo, host string, paths ...string) Package {
		p := Package{Owner: owner, Repo: repo, Host: host}
		for _, path := range paths {
			p.Binaries = append(p.Binaries, Binary{Name: "tool", InstallPath: path})
		}
		return p
	}
	h := openHistory(t,
		at("acme", "tool", "", "/bin/tool", "/bin/own"),
		at("ops", "fork", "", "/bin/other", "/bin/./tool"),
		at("acme", "tool", "acme.ghe.com", "/bin/tool"),
		at("ops", "unrecorded", "", ""),
	)
	tests := []struct {
		name string
		path string
		of   Package
		want []string
	}{
		{name: "other Packages that record the path", path: "/bin/tool", of: at("acme", "tool", ""), want: []string{"ops/fork", "acme.ghe.com/acme/tool"}},
		{name: "the same Package in another case", path: "/bin/own", of: at("Acme", "Tool", "GitHub.com")},
		{name: "another Host in another case", path: "/bin/tool", of: at("ACME", "tool", "Acme.GHE.com"), want: []string{"acme/tool", "ops/fork"}},
		{name: "no Package at the path", path: "/bin/none", of: at("acme", "tool", "")},
		{name: "no path", path: "", of: at("acme", "tool", "")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, p := range h.OthersAt(tt.path, tt.of) {
				got = append(got, p.Label())
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("OthersAt(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

// TestOthersAtFollowsLinksInTheDirectory checks that two paths are the same
// when they name one directory entry, and not when one entry links to the
// other.
func TestOthersAtFollowsLinksInTheDirectory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	bin, alias := filepath.Join(root, "bin"), filepath.Join(root, "bin-alias")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "tool"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{alias: bin, filepath.Join(bin, "link"): "tool"} {
		if err := os.Symlink(to, link); err != nil {
			t.Skipf("cannot create a link: %v", err)
		}
	}
	at := func(repo, path string) Package {
		return Package{Owner: "acme", Repo: repo, Binaries: []Binary{{Name: "tool", InstallPath: path}}}
	}
	h := openHistory(t,
		at("direct", filepath.Join(bin, "tool")),
		at("aliased", filepath.Join(alias, "tool")),
		at("linked", filepath.Join(bin, "link")),
	)
	tests := []struct {
		name string
		path string
		of   string
		want []string
	}{
		{name: "another Package through a linked directory", path: filepath.Join(bin, "tool"), of: "direct", want: []string{"acme/aliased"}},
		{name: "from the linked directory", path: filepath.Join(alias, "tool"), of: "aliased", want: []string{"acme/direct"}},
		{name: "a link to another Package's Binary", path: filepath.Join(bin, "link"), of: "linked"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, p := range h.OthersAt(tt.path, Package{Owner: "acme", Repo: tt.of}) {
				got = append(got, p.Label())
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("OthersAt(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func TestLabel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		host     string
		want     string
		wantHost string
	}{
		{host: "", want: "acme/tool", wantHost: "github.com"},
		{host: "github.com", want: "acme/tool", wantHost: "github.com"},
		{host: "GitHub.com", want: "acme/tool", wantHost: "github.com"},
		{host: "Acme.GHE.com", want: "acme.ghe.com/acme/tool", wantHost: "acme.ghe.com"},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			t.Parallel()
			if got := (Package{Host: tt.host, Owner: "acme", Repo: "tool"}).Label(); got != tt.want {
				t.Errorf("Label = %q, want %q", got, tt.want)
			}
			// A repository that has no Package yet is named the same way.
			if got := PackageLabel(tt.host, "acme", "tool"); got != tt.want {
				t.Errorf("PackageLabel = %q, want %q", got, tt.want)
			}
			if got := EffectiveHost(tt.host); got != tt.wantHost {
				t.Errorf("EffectiveHost = %q, want %q", got, tt.wantHost)
			}
		})
	}
}

func TestBinaryNames(t *testing.T) {
	t.Parallel()
	p := Package{Binaries: []Binary{
		{Name: "tool_linux_amd64", InstalledAs: "tool"},
		{Name: "Helper"},
		{Name: "tool", InstalledAs: "tool"},
		{},
		{Name: "alpha"},
	}}
	if got, want := p.BinaryNames(), []string{"alpha", "Helper", "tool"}; !slices.Equal(got, want) {
		t.Errorf("BinaryNames = %v, want %v", got, want)
	}
}

func TestOpen(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		data    string
		want    []Package
		wantErr bool
	}{
		{name: "missing file is empty", want: []Package{}},
		{name: "unknown version", data: `{"version":99,"records":[]}`, wantErr: true},
		{name: "not JSON", data: `{`, wantErr: true},
		{
			name: "malformed Package is skipped",
			data: `{"version":1,"records":[{"id":"1","owner":"ok","repo":"r"}, 123]}`,
			want: []Package{{ID: "1", Owner: "ok", Repo: "r"}},
		},
		{
			name: "invalid Pin level is cleared",
			data: `{"version":1,"records":[{"id":"1","owner":"ok","repo":"r","pinLevel":"bogus"}]}`,
			want: []Package{{ID: "1", Owner: "ok", Repo: "r"}},
		},
		{
			name: "Asset with its Digest",
			data: `{"version":1,"records":[{"id":"1","owner":"ok","repo":"r","asset":{"name":"r_linux_amd64","url":"https://u","digest":"sha256:ab12"}}]}`,
			want: []Package{{
				ID: "1", Owner: "ok", Repo: "r", Asset: AssetInfo{Name: "r_linux_amd64", URL: "https://u", Digest: "sha256:ab12"},
				AssetPattern: platform.AssetPattern{Glob: "r_linux_amd64"},
			}},
		},
		{
			name: "Asset pattern the user gave",
			data: `{"version":1,"records":[{"id":"1","owner":"ok","repo":"r","assetPattern":{"glob":"r-*-musl.tar.gz","given":true}}]}`,
			want: []Package{{ID: "1", Owner: "ok", Repo: "r", AssetPattern: platform.AssetPattern{Glob: "r-*-musl.tar.gz", Given: true}}},
		},
		{
			name: "Asset pattern derived for an Asset recorded before Asset patterns were",
			data: `{"version":1,"records":[{"id":"1","owner":"ok","repo":"r","tag":"v1.2.0","asset":{"name":"r-1.2.0-linux-amd64.tar.gz","url":"https://u"}}]}`,
			want: []Package{{
				ID: "1", Owner: "ok", Repo: "r", Tag: "v1.2.0", Asset: AssetInfo{Name: "r-1.2.0-linux-amd64.tar.gz", URL: "https://u"},
				AssetPattern: platform.AssetPattern{Glob: "r-*-linux-amd64.tar.gz"},
			}},
		},
		{
			name: "no Asset pattern for a Package recorded without an Asset name",
			data: `{"version":1,"records":[{"id":"1","owner":"ok","repo":"r","tag":"v1.2.0","assetPattern":{"glob":"","given":true}}]}`,
			want: []Package{{ID: "1", Owner: "ok", Repo: "r", Tag: "v1.2.0"}},
		},
		{
			name: "Asset pattern without a glob counts as missing",
			data: `{"version":1,"records":[{"id":"1","owner":"ok","repo":"r","asset":{"name":"r_linux_amd64","url":"https://u"},"assetPattern":{"glob":"","given":true}}]}`,
			want: []Package{{
				ID: "1", Owner: "ok", Repo: "r", Asset: AssetInfo{Name: "r_linux_amd64", URL: "https://u"},
				AssetPattern: platform.AssetPattern{Glob: "r_linux_amd64"},
			}},
		},
		{
			name: "Asset recorded before Digests were",
			data: `{"version":1,"records":[{"id":"1","owner":"ok","repo":"r","asset":{"name":"r_linux_amd64","url":"https://u"}}]}`,
			want: []Package{{
				ID: "1", Owner: "ok", Repo: "r", Asset: AssetInfo{Name: "r_linux_amd64", URL: "https://u"},
				AssetPattern: platform.AssetPattern{Glob: "r_linux_amd64"},
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "history.json")
			if tt.data != "" {
				if err := os.WriteFile(path, []byte(tt.data), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			h, err := Open(path)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Open error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			got := h.Packages()
			if len(got) != len(tt.want) {
				t.Fatalf("Packages = %+v, want %+v", got, tt.want)
			}
			for i := range got {
				assertPackage(t, got[i], tt.want[i])
			}
		})
	}
}

func TestGenerateID(t *testing.T) {
	t.Parallel()
	id := GenerateID()
	if len(id) != 8 {
		t.Fatalf("GenerateID length = %d; want 8", len(id))
	}
	if _, err := hex.DecodeString(id); err != nil {
		t.Fatalf("GenerateID not hex: %v", err)
	}
}

func ids(pkgs []Package) []string {
	out := []string{}
	for _, p := range pkgs {
		out = append(out, p.ID)
	}
	return out
}
