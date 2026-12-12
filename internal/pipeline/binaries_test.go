package pipeline

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
)

func TestMapArchive(t *testing.T) {
	t.Parallel()

	foo := func(binaries ...history.Binary) history.Package {
		return history.Package{Repo: "foo", Tag: "v1.0.0", Asset: history.AssetInfo{Name: "foo-v1.0.0-linux-amd64.tar.gz"}, OS: "linux", Arch: "amd64", Binaries: binaries}
	}
	helper := func(name string) history.Binary {
		return history.Binary{Name: name, InstalledAs: "helper", InstallPath: "/usr/local/bin/helper"}
	}
	tests := []struct {
		name        string
		pkg         history.Package
		asset, tag  string
		found       []string
		wantSources []string
		wantMissing []string
	}{
		{
			name: "recorded names in a new layout",
			pkg: history.Package{Binaries: []history.Binary{
				{Name: "tool", InstalledAs: "tool", InstallPath: "/usr/local/bin/tool"},
				{Name: "helper", InstalledAs: "helper", InstallPath: "/usr/local/bin/helper"},
			}},
			asset: "tool.tar.gz", tag: "v1.0.1",
			found:       []string{"tool", "nested/helper"},
			wantSources: []string{"tool", "nested/helper"},
		},
		{
			name:  "Install-as name when the recorded name is gone",
			pkg:   history.Package{Binaries: []history.Binary{{Name: "argocd-linux-amd64", InstalledAs: "argocd", InstallPath: "/usr/local/bin/argocd"}}},
			asset: "argocd.tar.gz", tag: "v1.0.1",
			found:       []string{"argocd"},
			wantSources: []string{"argocd"},
		},
		{
			name:  "exact recorded path before a shallower basename",
			pkg:   foo(helper("extras/bin/tool")),
			asset: "foo-v1.1.0-linux-amd64.tar.gz", tag: "v1.1.0",
			found:       []string{"bin/tool", "extras/bin/tool", "helper"},
			wantSources: []string{"extras/bin/tool"},
		},
		{
			name:  "recorded basename before suggested name and Install-as name",
			pkg:   foo(helper("old/foo-linux-amd64")),
			asset: "foo-v1.1.0-linux-amd64.tar.gz", tag: "v1.1.0",
			found:       []string{"foo", "helper", "new/foo-linux-amd64"},
			wantSources: []string{"new/foo-linux-amd64"},
		},
		{
			name:  "suggested recorded name before Install-as basename",
			pkg:   foo(helper("foo-v1.0.0/foo-v1.0.0-linux-amd64")),
			asset: "foo-v1.1.0-linux-amd64.tar.gz", tag: "v1.1.0",
			found:       []string{"helper", "foo-v1.1.0/foo-v1.1.0-linux-amd64"},
			wantSources: []string{"foo-v1.1.0/foo-v1.1.0-linux-amd64"},
		},
		{
			name:  "suggested recorded name before suggested Install-as name",
			pkg:   foo(helper("foo-v1.0.0/foo-v1.0.0-linux-amd64")),
			asset: "foo-v1.1.0-linux-amd64.tar.gz", tag: "v1.1.0",
			found:       []string{"helper-linux-amd64", "foo-v1.1.0/foo-v1.1.0-linux-amd64"},
			wantSources: []string{"foo-v1.1.0/foo-v1.1.0-linux-amd64"},
		},
		{
			name:  "Install-as basename before suggested Install-as name",
			pkg:   foo(helper("old/renamed")),
			asset: "foo-v1.1.0-linux-amd64.tar.gz", tag: "v1.1.0",
			found:       []string{"helper-linux-amd64", "new/helper"},
			wantSources: []string{"new/helper"},
		},
		{
			name:  "suggested Install-as name last",
			pkg:   foo(helper("old/renamed")),
			asset: "foo-v1.1.0-linux-amd64.tar.gz", tag: "v1.1.0",
			found:       []string{"helper-linux-amd64"},
			wantSources: []string{"helper-linux-amd64"},
		},
		{
			name: "renamed Binary in a versioned directory",
			pkg: history.Package{
				Repo: "bat", Tag: "v0.25.0", Asset: history.AssetInfo{Name: "bat-v0.25.0-x86_64-unknown-linux-gnu.tar.gz"}, OS: "linux", Arch: "amd64",
				Binaries: []history.Binary{{Name: "bat-v0.25.0-x86_64-unknown-linux-gnu/bat", InstalledAs: "batold", InstallPath: "/usr/local/bin/batold"}},
			},
			asset: "bat-v0.26.1-x86_64-unknown-linux-gnu.tar.gz", tag: "v0.26.1",
			found:       []string{"bat-v0.26.1-x86_64-unknown-linux-gnu/bat"},
			wantSources: []string{"bat-v0.26.1-x86_64-unknown-linux-gnu/bat"},
		},
		{
			name:  "versioned Binary installed under a custom name",
			pkg:   foo(history.Binary{Name: "foo-v1.0.0/foo-v1.0.0-linux-amd64", InstalledAs: "myfoo", InstallPath: "/usr/local/bin/myfoo"}),
			asset: "foo-v1.1.0-linux-amd64.tar.gz", tag: "v1.1.0",
			found:       []string{"foo-v1.1.0/foo-v1.1.0-linux-amd64", "foo-v1.1.0/helper"},
			wantSources: []string{"foo-v1.1.0/foo-v1.1.0-linux-amd64"},
		},
		{
			name:  "recorded Binary missing",
			pkg:   foo(history.Binary{Name: "gone", InstalledAs: "gone", InstallPath: "/usr/local/bin/gone"}),
			asset: "foo-v1.1.0-linux-amd64.tar.gz", tag: "v1.1.0",
			found:       []string{"foo"},
			wantMissing: []string{"gone"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			placements, missing := mapArchive(tt.pkg, tt.asset, tt.tag, "/tmp/extracted", tt.found)
			if !slices.Equal(missing, tt.wantMissing) {
				t.Fatalf("mapArchive() missing = %v, want %v", missing, tt.wantMissing)
			}
			var want []placement
			for i, rel := range tt.wantSources {
				bin := tt.pkg.Binaries[i]
				bin.Name = rel
				want = append(want, placement{source: filepath.Join("/tmp/extracted", rel), binary: bin})
			}
			if !slices.Equal(placements, want) {
				t.Fatalf("mapArchive() = %+v, want %+v", placements, want)
			}
		})
	}
}

func TestMapRawAsset(t *testing.T) {
	t.Parallel()

	tool := history.Binary{Name: "tool", InstalledAs: "tool", InstallPath: "/usr/local/bin/tool"}
	helper := history.Binary{Name: "helper", InstalledAs: "helper", InstallPath: "/usr/local/bin/helper"}
	shfmt := history.Binary{Name: "shfmt_v3.10.0_linux_amd64", InstalledAs: "shfmt_v3.10.0", InstallPath: "/usr/local/bin/shfmt_v3.10.0"}
	tests := []struct {
		name        string
		binaries    []history.Binary
		asset       string
		want        []history.Binary
		wantMissing []string
	}{
		{
			name:     "one recorded Binary replaced whatever the Asset is called",
			binaries: []history.Binary{shfmt},
			asset:    "shfmt_v3.14.1_linux_amd64",
			want:     []history.Binary{{Name: "shfmt_v3.14.1_linux_amd64", InstalledAs: "shfmt_v3.10.0", InstallPath: "/usr/local/bin/shfmt_v3.10.0"}},
		},
		{
			name:        "several recorded Binaries must match by name",
			binaries:    []history.Binary{tool, helper},
			asset:       "tool",
			want:        []history.Binary{tool},
			wantMissing: []string{"helper"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			placements, missing := mapRawAsset(history.Package{Binaries: tt.binaries}, github.Asset{Name: tt.asset}, "/tmp/"+tt.asset)
			if !slices.Equal(missing, tt.wantMissing) {
				t.Fatalf("mapRawAsset() missing = %v, want %v", missing, tt.wantMissing)
			}
			var want []placement
			for _, bin := range tt.want {
				want = append(want, placement{source: "/tmp/" + tt.asset, binary: bin})
			}
			if !slices.Equal(placements, want) {
				t.Fatalf("mapRawAsset() = %+v, want %+v", placements, want)
			}
		})
	}
}
