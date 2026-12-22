package platform

import (
	"slices"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
)

func TestShouldSkipAsset(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		want bool
	}{
		{"checksums.sha256", true},
		{"app.sha512", true},
		{"signature.sig", true},
		{"release.asc", true},
		{"metadata.json", true},
		{"notes.txt", true},
		{"app.sbom", true},
		{"kind-linux-amd64.sha256sum", true},
		{"watchexec-2.7.4-x86_64-unknown-linux-gnu.tar.xz.b3", true},
		{"zig-linux-x86_64.tar.xz.minisig", true},
		{"nvim-linux-x86_64.appimage.zsync", true},
		{"rust-analyzer-linux-x64.vsix", true},
		{"deno-x86_64-unknown-linux-gnu.from-2.9.6.bsdiff", true},
		{"nvim-linux-x86_64.appimage", false},
		{"app_linux_amd64.tar.gz", false},
		{"app_darwin_arm64.zip", false},
		{"app_windows_amd64.exe", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := ShouldSkipAsset(tt.name); got != tt.want {
				t.Errorf("ShouldSkipAsset(%q) = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}

func TestMatchesExcludePattern(t *testing.T) {
	t.Parallel()

	patterns := []string{"*.deb", "*.rpm", "*.msi"}

	tests := []struct {
		name string
		want bool
	}{
		{"app_amd64.deb", true},
		{"app_amd64.rpm", true},
		{"app_amd64.msi", true},
		{"app_linux_amd64.tar.gz", false},
		{"app.zip", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := MatchesExcludePattern(tt.name, patterns); got != tt.want {
				t.Errorf("MatchesExcludePattern(%q) = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}

func TestContainsKeyword(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		asset    string
		keywords []string
		want     bool
	}{
		{"linux match", "k9s_Linux_amd64.tar.gz", []string{"linux"}, true},
		{"darwin match", "k9s_Darwin_arm64.tar.gz", []string{"darwin"}, true},
		{"windows match", "k9s_Windows_amd64.zip", []string{"windows"}, true},
		{"amd64 match", "k9s_Linux_amd64.tar.gz", []string{"amd64", "x86_64"}, true},
		{"x86_64 match", "k9s_Linux_x86_64.tar.gz", []string{"amd64", "x86_64"}, true},
		{"no match", "k9s_FreeBSD_amd64.tar.gz", []string{"linux"}, false},
		// win should NOT match darwin (word boundary check)
		{"win should not match darwin", "k9s_Darwin_arm64.tar.gz", []string{"win"}, false},
		// "win" does NOT match "Windows" at word boundary (followed by 'd');
		// in practice, OSKeywords sends both "windows" and "win"
		{"win does not match windows", "k9s_Windows_amd64.zip", []string{"win"}, false},
		// A keyword inside a word does not hide a delimited one after it.
		{"delimited match after one inside a word", "linuxkit-linux-amd64", []string{"linux"}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := ContainsKeyword(tt.asset, tt.keywords); got != tt.want {
				t.Errorf("ContainsKeyword(%q, %v) = %v, want %v", tt.asset, tt.keywords, got, tt.want)
			}
		})
	}
}

func TestFormatScore(t *testing.T) {
	t.Parallel()

	formats := []string{"tar.gz", "zip"}

	tests := []struct {
		name  string
		asset string
		want  int
	}{
		{"tar.gz gets highest", "app.tar.gz", 2},
		{"zip gets second", "app.zip", 1},
		{"unknown gets zero", "app.deb", 0},
		{"raw binary gets zero", "app", 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := FormatScore(tt.asset, formats); got != tt.want {
				t.Errorf("FormatScore(%q) = %d, want %d", tt.asset, got, tt.want)
			}
		})
	}
}

func TestMatchAssets(t *testing.T) {
	t.Parallel()

	allAssets := []github.Asset{
		{Name: "app_linux_amd64.tar.gz", DownloadURL: "https://example.com/app_linux_amd64.tar.gz"},
		{Name: "app_linux_amd64.zip", DownloadURL: "https://example.com/app_linux_amd64.zip"},
		{Name: "app_linux_amd64.deb", DownloadURL: "https://example.com/app_linux_amd64.deb"},
		{Name: "app_linux_arm64.tar.gz", DownloadURL: "https://example.com/app_linux_arm64.tar.gz"},
		{Name: "app_darwin_arm64.tar.gz", DownloadURL: "https://example.com/app_darwin_arm64.tar.gz"},
		{Name: "app_windows_amd64.zip", DownloadURL: "https://example.com/app_windows_amd64.zip"},
		{Name: "checksums.sha256", DownloadURL: "https://example.com/checksums.sha256"},
		{Name: "app_freebsd_amd64.tar.gz", DownloadURL: "https://example.com/app_freebsd_amd64.tar.gz"},
	}

	tests := []struct {
		name            string
		osName          string
		arch            string
		formats         []string
		excludePatterns []string
		wantCount       int
		wantFirstName   string
	}{
		{
			name:            "linux amd64 default formats",
			osName:          "linux",
			arch:            "amd64",
			formats:         []string{"tar.gz", "zip"},
			excludePatterns: []string{"*.deb"},
			wantCount:       2,
			wantFirstName:   "app_linux_amd64.tar.gz",
		},
		{
			name:            "linux arm64",
			osName:          "linux",
			arch:            "arm64",
			formats:         []string{"tar.gz"},
			excludePatterns: nil,
			wantCount:       1,
			wantFirstName:   "app_linux_arm64.tar.gz",
		},
		{
			name:            "darwin arm64",
			osName:          "darwin",
			arch:            "arm64",
			formats:         []string{"tar.gz"},
			excludePatterns: nil,
			wantCount:       1,
			wantFirstName:   "app_darwin_arm64.tar.gz",
		},
		{
			name:            "linux amd64 no excludes",
			osName:          "linux",
			arch:            "amd64",
			formats:         []string{"tar.gz", "zip"},
			excludePatterns: nil,
			wantCount:       3,
			wantFirstName:   "app_linux_amd64.tar.gz",
		},
		{
			name:            "no matches freebsd arm64",
			osName:          "freebsd",
			arch:            "arm64",
			formats:         []string{"tar.gz"},
			excludePatterns: nil,
			wantCount:       0,
		},
		{
			name:            "windows amd64",
			osName:          "windows",
			arch:            "amd64",
			formats:         []string{"zip"},
			excludePatterns: nil,
			wantCount:       1,
			wantFirstName:   "app_windows_amd64.zip",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := MatchAssets(allAssets, tt.osName, tt.arch, tt.formats, tt.excludePatterns)
			if len(got) != tt.wantCount {
				names := make([]string, len(got))
				for i, a := range got {
					names[i] = a.Name
				}
				t.Fatalf("MatchAssets() returned %d assets %v, want %d", len(got), names, tt.wantCount)
			}
			if tt.wantCount > 0 && got[0].Name != tt.wantFirstName {
				t.Errorf("MatchAssets() first asset = %q, want %q", got[0].Name, tt.wantFirstName)
			}
		})
	}
}

func TestMatchAssets_PrefersGNUOverMusl(t *testing.T) {
	t.Parallel()

	assets := []github.Asset{
		{Name: "bat-v0.26.1-x86_64-unknown-linux-musl.tar.gz"},
		{Name: "bat-v0.26.1-x86_64-unknown-linux-gnu.tar.gz"},
	}

	got := MatchAssets(assets, "linux", "amd64", []string{"tar.gz"}, nil)
	if len(got) != 2 {
		t.Fatalf("MatchAssets() returned %d assets, want 2", len(got))
	}
	if got[0].Name != "bat-v0.26.1-x86_64-unknown-linux-gnu.tar.gz" {
		t.Fatalf("MatchAssets() first asset = %q, want GNU asset first", got[0].Name)
	}
}

func TestChooseAsset(t *testing.T) {
	t.Parallel()

	linux := Prefs{OS: "linux", Arch: "amd64", Formats: []string{"tar.gz", "zip"}}
	muslLinux := Prefs{OS: "linux", Arch: "amd64", Libc: Musl, Formats: []string{"tar.gz", "zip"}}
	appleSilicon := Prefs{OS: "darwin", Arch: "arm64", Formats: []string{"tar.gz", "zip"}}
	appleSiliconWithRosetta := Prefs{OS: "darwin", Arch: "arm64", Rosetta: true, Formats: []string{"tar.gz", "zip"}}
	tests := []struct {
		name           string
		assets         []string
		prefs          Prefs
		recorded       string
		wantBest       string
		wantCandidates []string
	}{
		{
			name:           "single match",
			assets:         []string{"tool_linux_amd64.tar.gz", "tool_darwin_arm64.tar.gz", "checksums.txt"},
			prefs:          linux,
			wantBest:       "tool_linux_amd64.tar.gz",
			wantCandidates: []string{"tool_linux_amd64.tar.gz"},
		},
		{
			name:           "preferred format wins",
			assets:         []string{"tool_linux_amd64.zip", "tool_linux_amd64.tar.gz"},
			prefs:          linux,
			wantBest:       "tool_linux_amd64.tar.gz",
			wantCandidates: []string{"tool_linux_amd64.tar.gz", "tool_linux_amd64.zip"},
		},
		{
			name:           "GNU libc preferred over musl",
			assets:         []string{"bat-v0.26.1-x86_64-unknown-linux-musl.tar.gz", "bat-v0.26.1-x86_64-unknown-linux-gnu.tar.gz"},
			prefs:          Prefs{OS: "linux", Arch: "amd64", Formats: []string{"tar.gz"}},
			wantBest:       "bat-v0.26.1-x86_64-unknown-linux-gnu.tar.gz",
			wantCandidates: []string{"bat-v0.26.1-x86_64-unknown-linux-gnu.tar.gz", "bat-v0.26.1-x86_64-unknown-linux-musl.tar.gz"},
		},
		{
			name:           "musl build chosen over a glibc build on a musl system",
			assets:         []string{"bat-v0.26.1-x86_64-unknown-linux-gnu.tar.gz", "bat-v0.26.1-x86_64-unknown-linux-musl.tar.gz"},
			prefs:          muslLinux,
			wantBest:       "bat-v0.26.1-x86_64-unknown-linux-musl.tar.gz",
			wantCandidates: []string{"bat-v0.26.1-x86_64-unknown-linux-musl.tar.gz"},
		},
		{
			name:           "musl build ranks above one that names no C library on a musl system",
			assets:         []string{"mise-v2026.1.0-linux-x64.tar.gz", "mise-v2026.1.0-linux-x64-musl.tar.gz"},
			prefs:          muslLinux,
			wantBest:       "mise-v2026.1.0-linux-x64-musl.tar.gz",
			wantCandidates: []string{"mise-v2026.1.0-linux-x64-musl.tar.gz", "mise-v2026.1.0-linux-x64.tar.gz"},
		},
		{
			name:           "build that names no C library qualifies on a musl system",
			assets:         []string{"fzf-0.66.0-linux_amd64.tar.gz", "fzf-0.66.0-darwin_arm64.tar.gz"},
			prefs:          muslLinux,
			wantBest:       "fzf-0.66.0-linux_amd64.tar.gz",
			wantCandidates: []string{"fzf-0.66.0-linux_amd64.tar.gz"},
		},
		{
			name:   "only glibc builds match nothing on a musl system",
			assets: []string{"tool-x86_64-unknown-linux-gnu.tar.gz", "tool-x86_64-linux-glibc.tar.gz", "tool-aarch64-unknown-linux-musl.tar.gz"},
			prefs:  muslLinux,
		},
		{
			name:           "musl system takes a gnu build for another OS",
			assets:         []string{"tool-x86_64-pc-windows-gnu.zip", "tool-x86_64-unknown-linux-musl.tar.gz"},
			prefs:          Prefs{OS: "windows", Arch: "amd64", Libc: Musl, Formats: []string{"zip"}},
			wantBest:       "tool-x86_64-pc-windows-gnu.zip",
			wantCandidates: []string{"tool-x86_64-pc-windows-gnu.zip"},
		},
		{
			name:           "equal scores are ambiguous",
			assets:         []string{"app_linux_amd64.tar.gz", "tool_linux_amd64.tar.gz"},
			prefs:          linux,
			wantCandidates: []string{"app_linux_amd64.tar.gz", "tool_linux_amd64.tar.gz"},
		},
		{
			name:   "no match",
			assets: []string{"tool_darwin_arm64.zip"},
			prefs:  linux,
		},
		{
			name:     "recorded Asset name wins over a preferred match",
			assets:   []string{"tool_linux_amd64.tar.gz", "tool-custom-build"},
			prefs:    linux,
			recorded: "tool-custom-build",
			wantBest: "tool-custom-build",
		},
		{
			name:           "recorded Asset name gone falls back to matching",
			assets:         []string{"tool_linux_amd64.zip", "tool_linux_amd64.tar.gz"},
			prefs:          linux,
			recorded:       "tool_v1_linux_amd64.tar.gz",
			wantBest:       "tool_linux_amd64.tar.gz",
			wantCandidates: []string{"tool_linux_amd64.tar.gz", "tool_linux_amd64.zip"},
		},
		{
			name:           "recorded glibc Asset passed over on a musl system",
			assets:         []string{"tool-x86_64-unknown-linux-gnu.tar.gz", "tool-x86_64-unknown-linux-musl.tar.gz"},
			prefs:          muslLinux,
			recorded:       "tool-x86_64-unknown-linux-gnu.tar.gz",
			wantBest:       "tool-x86_64-unknown-linux-musl.tar.gz",
			wantCandidates: []string{"tool-x86_64-unknown-linux-musl.tar.gz"},
		},
		{
			name:     "excluded pattern removes a match",
			assets:   []string{"tool_linux_amd64.tar.gz", "tool-debug_linux_amd64.tar.gz"},
			prefs:    Prefs{OS: "linux", Arch: "amd64", Formats: []string{"tar.gz"}, ExcludePatterns: []string{"*debug*"}},
			wantBest: "tool_linux_amd64.tar.gz", wantCandidates: []string{"tool_linux_amd64.tar.gz"},
		},
		{
			name:           "universal Asset for macOS matches Apple silicon",
			assets:         []string{"tool_darwin_all.tar.gz", "tool_linux_arm64.tar.gz"},
			prefs:          appleSilicon,
			wantBest:       "tool_darwin_all.tar.gz",
			wantCandidates: []string{"tool_darwin_all.tar.gz"},
		},
		{
			name:           "universal Asset of a project whose name holds all",
			assets:         []string{"firewall_darwin_all.tar.gz"},
			prefs:          appleSilicon,
			wantBest:       "firewall_darwin_all.tar.gz",
			wantCandidates: []string{"firewall_darwin_all.tar.gz"},
		},
		{
			name:           "Asset for Apple silicon ranks above a universal one in a preferred format",
			assets:         []string{"tool_darwin_all.tar.gz", "tool_darwin_arm64.zip"},
			prefs:          appleSilicon,
			wantBest:       "tool_darwin_arm64.zip",
			wantCandidates: []string{"tool_darwin_arm64.zip", "tool_darwin_all.tar.gz"},
		},
		{
			name:           "Asset for an Intel Mac ranks above a universal one",
			assets:         []string{"tool-macos-universal2.tar.gz", "tool_darwin_arm64.zip", "tool-macos-x86_64.zip"},
			prefs:          Prefs{OS: "darwin", Arch: "amd64", Formats: []string{"tar.gz", "zip"}},
			wantBest:       "tool-macos-x86_64.zip",
			wantCandidates: []string{"tool-macos-x86_64.zip", "tool-macos-universal2.tar.gz"},
		},
		{
			name:   "Asset that names amd64 is not universal, and not taken without Rosetta 2",
			assets: []string{"all-tools_darwin_amd64.tar.gz"},
			prefs:  appleSilicon,
		},
		{
			name:           "Asset built for amd64 under Rosetta 2 when nothing runs on Apple silicon",
			assets:         []string{"tool_darwin_amd64.zip", "tool_linux_arm64.tar.gz", "tool_darwin_amd64.tar.gz"},
			prefs:          appleSiliconWithRosetta,
			wantBest:       "tool_darwin_amd64.tar.gz",
			wantCandidates: []string{"tool_darwin_amd64.tar.gz", "tool_darwin_amd64.zip"},
		},
		{
			name:           "universal Asset ranks above one built for amd64 under Rosetta 2",
			assets:         []string{"tool_darwin_amd64.tar.gz", "tool_darwin_all.zip"},
			prefs:          appleSiliconWithRosetta,
			wantBest:       "tool_darwin_all.zip",
			wantCandidates: []string{"tool_darwin_all.zip"},
		},
		{
			name:           "recorded Asset built for amd64 gives way to one for Apple silicon",
			assets:         []string{"tool_darwin_amd64.tar.gz", "tool_darwin_arm64.zip"},
			prefs:          appleSiliconWithRosetta,
			recorded:       "tool_darwin_amd64.tar.gz",
			wantBest:       "tool_darwin_arm64.zip",
			wantCandidates: []string{"tool_darwin_arm64.zip"},
		},
		{
			name:     "recorded Asset built for amd64 stays while nothing runs on Apple silicon",
			assets:   []string{"tool_darwin_amd64.tar.gz", "tool-extra_darwin_amd64.tar.gz"},
			prefs:    appleSiliconWithRosetta,
			recorded: "tool-extra_darwin_amd64.tar.gz",
			wantBest: "tool-extra_darwin_amd64.tar.gz",
		},
		{
			name:     "recorded Asset built for amd64 is not taken without Rosetta 2",
			assets:   []string{"tool_darwin_amd64.tar.gz"},
			prefs:    appleSilicon,
			recorded: "tool_darwin_amd64.tar.gz",
		},
		{
			name:   "universal names count only for macOS",
			assets: []string{"tool_linux_all.tar.gz", "tool_windows_universal.zip"},
			prefs:  linux,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assets := make([]github.Asset, len(tt.assets))
			for i, name := range tt.assets {
				assets[i] = github.Asset{Name: name}
			}
			best, candidates := ChooseAsset(assets, tt.prefs, tt.recorded)
			gotBest := ""
			if best != nil {
				gotBest = best.Name
			}
			if gotBest != tt.wantBest {
				t.Errorf("ChooseAsset() best = %q, want %q", gotBest, tt.wantBest)
			}
			var gotCandidates []string
			for _, a := range candidates {
				gotCandidates = append(gotCandidates, a.Name)
			}
			if !slices.Equal(gotCandidates, tt.wantCandidates) {
				t.Errorf("ChooseAsset() candidates = %v, want %v", gotCandidates, tt.wantCandidates)
			}
		})
	}
}

func TestPrefsPlatform(t *testing.T) {
	t.Parallel()

	tests := []struct {
		prefs Prefs
		want  string
	}{
		{prefs: Prefs{OS: "linux", Arch: "amd64"}, want: "linux/amd64"},
		{prefs: Prefs{OS: "linux", Arch: "arm64", Libc: Musl}, want: "linux/arm64 (musl)"},
		{prefs: Prefs{OS: "windows", Arch: "amd64", Libc: Musl}, want: "windows/amd64"},
		{prefs: Prefs{OS: "darwin", Arch: "arm64"}, want: "darwin/arm64 (without Rosetta 2)"},
		{prefs: Prefs{OS: "darwin", Arch: "arm64", Rosetta: true}, want: "darwin/arm64"},
		{prefs: Prefs{OS: "darwin", Arch: "amd64"}, want: "darwin/amd64"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			t.Parallel()
			if got := tt.prefs.Platform(); got != tt.want {
				t.Errorf("%+v.Platform() = %q, want %q", tt.prefs, got, tt.want)
			}
		})
	}
}

func TestMatchAssetsAcceptsPlatformAliases(t *testing.T) {
	t.Parallel()

	assets := []github.Asset{
		{Name: "tool_linux_amd64.tar.gz"},
		{Name: "tool_linux_arm64.tar.gz"},
		{Name: "tool_darwin_arm64.tar.gz"},
	}
	got := MatchAssets(assets, "Linux", "x86_64", []string{"tar.gz"}, nil)
	if len(got) != 1 || got[0].Name != "tool_linux_amd64.tar.gz" {
		t.Errorf("MatchAssets(Linux, x86_64) = %v, want the linux amd64 asset", got)
	}
	got = MatchAssets(assets, "macos", "aarch64", []string{"tar.gz"}, nil)
	if len(got) != 1 || got[0].Name != "tool_darwin_arm64.tar.gz" {
		t.Errorf("MatchAssets(macos, aarch64) = %v, want the darwin arm64 asset", got)
	}
}
