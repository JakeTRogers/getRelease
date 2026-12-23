package platform

import (
	"cmp"
	"errors"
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
	errCancelled := errors.New("cancelled")
	tests := []struct {
		name   string
		assets []string
		prefs  Prefs
		// tag is the Release's; empty means v2.0.0.
		tag     string
		pattern AssetPattern
		// pick and askErr are what the user answers, when asked.
		pick   int
		askErr error
		want   Choice
		// wantAsked are the Assets the user is asked to choose among, in order;
		// nil means no question.
		wantAsked []string
		// wantErrText is the message of the error there is in place of a Choice,
		// and wantErr what it wraps, if that is one to tell apart.
		wantErrText string
		wantErr     error
	}{
		{
			name:   "single match",
			assets: []string{"tool_linux_amd64.tar.gz", "tool_darwin_arm64.tar.gz", "checksums.txt"},
			prefs:  linux,
			want:   Choice{Asset: named("tool_linux_amd64.tar.gz"), How: OnlyMatch},
		},
		{
			name:   "preferred format wins",
			assets: []string{"tool_linux_amd64.zip", "tool_linux_amd64.tar.gz"},
			prefs:  linux,
			want:   Choice{Asset: named("tool_linux_amd64.tar.gz"), How: Preferred},
		},
		{
			name:   "GNU libc preferred over musl",
			assets: []string{"bat-v0.26.1-x86_64-unknown-linux-musl.tar.gz", "bat-v0.26.1-x86_64-unknown-linux-gnu.tar.gz"},
			prefs:  linux,
			want:   Choice{Asset: named("bat-v0.26.1-x86_64-unknown-linux-gnu.tar.gz"), How: Preferred},
		},
		{
			name:   "musl build chosen over a glibc build on a musl system",
			assets: []string{"bat-v0.26.1-x86_64-unknown-linux-gnu.tar.gz", "bat-v0.26.1-x86_64-unknown-linux-musl.tar.gz"},
			prefs:  muslLinux,
			want:   Choice{Asset: named("bat-v0.26.1-x86_64-unknown-linux-musl.tar.gz"), How: OnlyMatch},
		},
		{
			name:   "musl build ranks above one that names no C library on a musl system",
			assets: []string{"mise-v2026.1.0-linux-x64.tar.gz", "mise-v2026.1.0-linux-x64-musl.tar.gz"},
			prefs:  muslLinux,
			want:   Choice{Asset: named("mise-v2026.1.0-linux-x64-musl.tar.gz"), How: Preferred},
		},
		{
			name:   "build that names no C library qualifies on a musl system",
			assets: []string{"fzf-0.66.0-linux_amd64.tar.gz", "fzf-0.66.0-darwin_arm64.tar.gz"},
			prefs:  muslLinux,
			want:   Choice{Asset: named("fzf-0.66.0-linux_amd64.tar.gz"), How: OnlyMatch},
		},
		{
			name:        "only glibc builds match nothing on a musl system",
			assets:      []string{"tool-x86_64-unknown-linux-gnu.tar.gz", "tool-x86_64-linux-glibc.tar.gz", "tool-aarch64-unknown-linux-musl.tar.gz"},
			prefs:       muslLinux,
			wantErr:     ErrNoMatchingAsset,
			wantErrText: "no matching assets for linux/amd64 (musl) in release v2.0.0; available: tool-x86_64-unknown-linux-gnu.tar.gz, tool-x86_64-linux-glibc.tar.gz, tool-aarch64-unknown-linux-musl.tar.gz",
		},
		{
			name:   "musl system takes a gnu build for another OS",
			assets: []string{"tool-x86_64-pc-windows-gnu.zip", "tool-x86_64-unknown-linux-musl.tar.gz"},
			prefs:  Prefs{OS: "windows", Arch: "amd64", Libc: Musl, Formats: []string{"zip"}},
			want:   Choice{Asset: named("tool-x86_64-pc-windows-gnu.zip"), How: OnlyMatch},
		},
		{
			name:      "Assets that rank the same are the user's to choose among",
			assets:    []string{"app_linux_amd64.tar.gz", "tool_linux_amd64.tar.gz"},
			prefs:     linux,
			pick:      1,
			want:      Choice{Asset: named("tool_linux_amd64.tar.gz"), How: Prompted},
			wantAsked: []string{"app_linux_amd64.tar.gz", "tool_linux_amd64.tar.gz"},
		},
		{
			name:      "question offers the Assets best first, whatever their order in the Release",
			assets:    []string{"tool_linux_amd64", "tool_linux_amd64.zip", "app_linux_amd64.tar.gz", "tool_linux_amd64.tar.gz"},
			prefs:     linux,
			want:      Choice{Asset: named("app_linux_amd64.tar.gz"), How: Prompted},
			wantAsked: []string{"app_linux_amd64.tar.gz", "tool_linux_amd64.tar.gz", "tool_linux_amd64.zip", "tool_linux_amd64"},
		},
		{
			name:        "cancelled question ends the choice",
			assets:      []string{"app_linux_amd64.tar.gz", "tool_linux_amd64.tar.gz"},
			prefs:       linux,
			askErr:      errCancelled,
			wantAsked:   []string{"app_linux_amd64.tar.gz", "tool_linux_amd64.tar.gz"},
			wantErr:     errCancelled,
			wantErrText: "choosing asset: cancelled",
		},
		{
			name:        "answer past the last Asset is no choice",
			assets:      []string{"app_linux_amd64.tar.gz", "tool_linux_amd64.tar.gz"},
			prefs:       linux,
			pick:        2,
			wantAsked:   []string{"app_linux_amd64.tar.gz", "tool_linux_amd64.tar.gz"},
			wantErrText: "choosing asset: choice 2 out of range",
		},
		{
			name:        "answer before the first Asset is no choice",
			assets:      []string{"app_linux_amd64.tar.gz", "tool_linux_amd64.tar.gz"},
			prefs:       linux,
			pick:        -1,
			wantAsked:   []string{"app_linux_amd64.tar.gz", "tool_linux_amd64.tar.gz"},
			wantErrText: "choosing asset: choice -1 out of range",
		},
		{
			name:        "no match",
			assets:      []string{"tool_darwin_arm64.zip", "checksums.txt"},
			prefs:       linux,
			wantErr:     ErrNoMatchingAsset,
			wantErrText: "no matching assets for linux/amd64 in release v2.0.0; available: tool_darwin_arm64.zip, checksums.txt",
		},
		{
			name:        "no match for Windows, whatever the C library",
			assets:      []string{"tool_linux_amd64.tar.gz"},
			prefs:       Prefs{OS: "windows", Arch: "amd64", Libc: Musl},
			wantErr:     ErrNoMatchingAsset,
			wantErrText: "no matching assets for windows/amd64 in release v2.0.0; available: tool_linux_amd64.tar.gz",
		},
		{
			name:        "no match for an Intel Mac",
			assets:      []string{"tool_darwin_arm64.tar.gz"},
			prefs:       Prefs{OS: "darwin", Arch: "amd64"},
			wantErr:     ErrNoMatchingAsset,
			wantErrText: "no matching assets for darwin/amd64 in release v2.0.0; available: tool_darwin_arm64.tar.gz",
		},
		{
			name:        "no match for Apple silicon with Rosetta 2 either",
			assets:      []string{"tool_linux_arm64.tar.gz"},
			prefs:       appleSiliconWithRosetta,
			wantErr:     ErrNoMatchingAsset,
			wantErrText: "no matching assets for darwin/arm64 in release v2.0.0; available: tool_linux_arm64.tar.gz",
		},
		{
			name:        "Rosetta 2 is no last resort for another platform",
			assets:      []string{"tool_linux_amd64.tar.gz"},
			prefs:       Prefs{OS: "linux", Arch: "arm64", Rosetta: true},
			wantErr:     ErrNoMatchingAsset,
			wantErrText: "no matching assets for linux/arm64 in release v2.0.0; available: tool_linux_amd64.tar.gz",
		},
		{
			name:        "Release without Assets",
			prefs:       linux,
			wantErr:     ErrNoMatchingAsset,
			wantErrText: "no matching assets for linux/amd64 in release v2.0.0; available: ",
		},
		{
			name:    "derived Asset pattern gives way to a preferred match",
			assets:  []string{"tool_2.0.0_linux_amd64.tar.gz", "tool_2.0.0_linux_amd64.zip"},
			prefs:   linux,
			pattern: AssetPattern{Glob: "tool_*_linux_amd64.zip"},
			want:    Choice{Asset: named("tool_2.0.0_linux_amd64.tar.gz"), How: Preferred, UnmatchedPattern: "tool_*_linux_amd64.zip"},
		},
		{
			name:    "derived Asset pattern has no part in a choice made without a tie, though it matches",
			assets:  []string{"tool_2.0.0_linux_amd64.tar.gz", "tool_2.0.0_linux_amd64.zip"},
			prefs:   linux,
			pattern: AssetPattern{Glob: "tool_*_linux_amd64.tar.gz"},
			want:    Choice{Asset: named("tool_2.0.0_linux_amd64.tar.gz"), How: Preferred},
		},
		{
			name: "derived Asset pattern settles a tie by the kind it was derived from among those it matches",
			assets: []string{
				"hugo_extended_withdeploy_0.140.0_linux-amd64.tar.gz",
				"hugo_extended_0.140.0_linux-amd64.tar.gz",
				"hugo_0.140.0_linux-amd64.tar.gz",
			},
			prefs:   linux,
			tag:     "v0.140.0",
			pattern: AssetPattern{Glob: "hugo_*_linux-amd64.tar.gz"},
			want:    Choice{Asset: named("hugo_0.140.0_linux-amd64.tar.gz"), How: PatternMatch, Pattern: "hugo_*_linux-amd64.tar.gz"},
		},
		{
			name:    "derived Asset pattern settles a tie by the one Asset it matches",
			assets:  []string{"tool_2.0.0_linux_amd64.tar.gz", "tool-extended_2.0.0_linux_amd64.tar.gz"},
			prefs:   linux,
			pattern: AssetPattern{Glob: "tool-extended_*_linux_amd64*"},
			want:    Choice{Asset: named("tool-extended_2.0.0_linux_amd64.tar.gz"), How: PatternMatch, Pattern: "tool-extended_*_linux_amd64*"},
		},
		{
			name:      "derived Asset pattern without its kind leaves the Assets it matches to choose among",
			assets:    []string{"hugo_extended_withdeploy_0.140.0_linux-amd64.tar.gz", "hugo_extended_0.140.0_linux-amd64.tar.gz", "other_0.140.0_linux-amd64.tar.gz"},
			prefs:     linux,
			tag:       "v0.140.0",
			pattern:   AssetPattern{Glob: "hugo_*_linux-amd64.tar.gz"},
			pick:      1,
			want:      Choice{Asset: named("hugo_extended_0.140.0_linux-amd64.tar.gz"), How: Prompted},
			wantAsked: []string{"hugo_extended_withdeploy_0.140.0_linux-amd64.tar.gz", "hugo_extended_0.140.0_linux-amd64.tar.gz"},
		},
		{
			name:      "derived Asset pattern that matches none of the Assets that tie leaves the tie",
			assets:    []string{"app_2.0.0_linux_amd64.tar.gz", "tool_2.0.0_linux_amd64.tar.gz", "tool_2.0.0_linux_amd64.zip"},
			prefs:     linux,
			pattern:   AssetPattern{Glob: "tool_*_linux_amd64.zip"},
			pick:      1,
			want:      Choice{Asset: named("tool_2.0.0_linux_amd64.tar.gz"), How: Prompted, UnmatchedPattern: "tool_*_linux_amd64.zip"},
			wantAsked: []string{"app_2.0.0_linux_amd64.tar.gz", "tool_2.0.0_linux_amd64.tar.gz", "tool_2.0.0_linux_amd64.zip"},
		},
		{
			name:      "derived Asset pattern that leaves the tie matches the Asset the user picks",
			assets:    []string{"app_2.0.0_linux_amd64.tar.gz", "tool_2.0.0_linux_amd64.tar.gz", "tool_2.0.0_linux_amd64.zip"},
			prefs:     linux,
			pattern:   AssetPattern{Glob: "tool_*_linux_amd64.zip"},
			pick:      2,
			want:      Choice{Asset: named("tool_2.0.0_linux_amd64.zip"), How: Prompted},
			wantAsked: []string{"app_2.0.0_linux_amd64.tar.gz", "tool_2.0.0_linux_amd64.tar.gz", "tool_2.0.0_linux_amd64.zip"},
		},
		{
			name:      "malformed derived Asset pattern matches nothing",
			assets:    []string{"app_linux_amd64.tar.gz", "tool_linux_amd64.tar.gz"},
			prefs:     linux,
			pattern:   AssetPattern{Glob: "tool["},
			want:      Choice{Asset: named("app_linux_amd64.tar.gz"), How: Prompted, UnmatchedPattern: "tool["},
			wantAsked: []string{"app_linux_amd64.tar.gz", "tool_linux_amd64.tar.gz"},
		},
		{
			name:    "derived Asset pattern that matches nothing leaves the ranking alone",
			assets:  []string{"tool_linux_amd64.zip", "tool_linux_amd64.tar.gz"},
			prefs:   linux,
			pattern: AssetPattern{Glob: "tool_v1_linux_amd64.tar.gz"},
			want:    Choice{Asset: named("tool_linux_amd64.tar.gz"), How: Preferred, UnmatchedPattern: "tool_v1_linux_amd64.tar.gz"},
		},
		{
			name:    "derived Asset pattern never takes an Asset for another platform",
			assets:  []string{"tool-2.0.0-linux-arm64.tar.gz", "tool-2.0.0-linux-amd64.tar.gz"},
			prefs:   linux,
			pattern: AssetPattern{Glob: "tool-*-linux-arm64.tar.gz"},
			want:    Choice{Asset: named("tool-2.0.0-linux-amd64.tar.gz"), How: OnlyMatch, UnmatchedPattern: "tool-*-linux-arm64.tar.gz"},
		},
		{
			name:    "derived Asset pattern of a glibc build gives way on a musl system",
			assets:  []string{"tool-x86_64-unknown-linux-gnu.tar.gz", "tool-x86_64-unknown-linux-musl.tar.gz"},
			prefs:   muslLinux,
			pattern: AssetPattern{Glob: "tool-x86_64-unknown-linux-gnu.tar.gz"},
			want:    Choice{Asset: named("tool-x86_64-unknown-linux-musl.tar.gz"), How: OnlyMatch, UnmatchedPattern: "tool-x86_64-unknown-linux-gnu.tar.gz"},
		},
		{
			name:    "given Asset pattern stands in for the platform match",
			assets:  []string{"tool_linux_amd64.tar.gz", "tool-custom-build"},
			prefs:   linux,
			pattern: AssetPattern{Glob: "tool-custom-*", Given: true},
			want:    Choice{Asset: named("tool-custom-build"), How: PatternMatch, Pattern: "tool-custom-*"},
		},
		{
			name:    "given Asset pattern of a glibc build stands on a musl system",
			assets:  []string{"tool-x86_64-unknown-linux-gnu.tar.gz", "tool-x86_64-unknown-linux-musl.tar.gz"},
			prefs:   muslLinux,
			pattern: AssetPattern{Glob: "*-gnu.tar.gz", Given: true},
			want:    Choice{Asset: named("tool-x86_64-unknown-linux-gnu.tar.gz"), How: PatternMatch, Pattern: "*-gnu.tar.gz"},
		},
		{
			name:    "given Asset pattern leaves out checksums",
			assets:  []string{"tool-1.0.tar.gz.sha256", "tool-1.0"},
			prefs:   linux,
			pattern: AssetPattern{Glob: "tool-1.0*", Given: true},
			want:    Choice{Asset: named("tool-1.0"), How: PatternMatch, Pattern: "tool-1.0*"},
		},
		{
			name:    "given Asset pattern takes an Asset an exclude pattern names",
			assets:  []string{"tool-x86_64-unknown-linux-gnu.tar.gz", "tool-x86_64-unknown-linux-musl.tar.gz"},
			prefs:   Prefs{OS: "linux", Arch: "amd64", Formats: []string{"tar.gz"}, ExcludePatterns: []string{"*musl*"}},
			pattern: AssetPattern{Glob: "*-musl.tar.gz", Given: true},
			want:    Choice{Asset: named("tool-x86_64-unknown-linux-musl.tar.gz"), How: PatternMatch, Pattern: "*-musl.tar.gz"},
		},
		{
			name:    "given Asset pattern ranks by format",
			assets:  []string{"tool_linux_amd64.zip", "tool_linux_amd64.tar.gz"},
			prefs:   linux,
			pattern: AssetPattern{Glob: "TOOL_LINUX_*", Given: true},
			want:    Choice{Asset: named("tool_linux_amd64.tar.gz"), How: Preferred},
		},
		{
			name:      "given Asset pattern ranks by format alone, so a C library does not break a tie",
			assets:    []string{"tool-x86_64-unknown-linux-musl.tar.gz", "tool-x86_64-unknown-linux-gnu.tar.gz", "other-x86_64-unknown-linux-gnu.tar.gz"},
			prefs:     linux,
			pattern:   AssetPattern{Glob: "tool-x86_64-*", Given: true},
			want:      Choice{Asset: named("tool-x86_64-unknown-linux-musl.tar.gz"), How: Prompted},
			wantAsked: []string{"tool-x86_64-unknown-linux-musl.tar.gz", "tool-x86_64-unknown-linux-gnu.tar.gz"},
		},
		{
			name:      "given Asset pattern does not settle a tie by its kind, as a derived one does",
			assets:    []string{"hugo_extended_0.140.0_linux-amd64.tar.gz", "hugo_0.140.0_linux-amd64.tar.gz"},
			prefs:     linux,
			tag:       "v0.140.0",
			pattern:   AssetPattern{Glob: "hugo_*_linux-amd64.tar.gz", Given: true},
			want:      Choice{Asset: named("hugo_extended_0.140.0_linux-amd64.tar.gz"), How: Prompted},
			wantAsked: []string{"hugo_extended_0.140.0_linux-amd64.tar.gz", "hugo_0.140.0_linux-amd64.tar.gz"},
		},
		{
			name:        "given Asset pattern that matches nothing",
			assets:      []string{"tool-x86_64-unknown-linux-gnu.tar.gz", "checksums.txt"},
			prefs:       linux,
			pattern:     AssetPattern{Glob: "*-musl.tar.gz", Given: true},
			wantErr:     ErrNoMatchingAsset,
			wantErrText: `no matching assets for --asset "*-musl.tar.gz" in release v2.0.0; available: tool-x86_64-unknown-linux-gnu.tar.gz, checksums.txt`,
		},
		{
			name:        "malformed given Asset pattern is refused",
			assets:      []string{"tool_linux_amd64.tar.gz"},
			prefs:       linux,
			pattern:     AssetPattern{Glob: "tool[", Given: true},
			wantErr:     ErrInvalidAssetPattern,
			wantErrText: `invalid --asset value "tool[": syntax error in pattern`,
		},
		{
			name:   "excluded pattern removes a match",
			assets: []string{"tool_linux_amd64.tar.gz", "tool-debug_linux_amd64.tar.gz"},
			prefs:  Prefs{OS: "linux", Arch: "amd64", Formats: []string{"tar.gz"}, ExcludePatterns: []string{"*debug*"}},
			want:   Choice{Asset: named("tool_linux_amd64.tar.gz"), How: OnlyMatch},
		},
		{
			name:   "universal Asset for macOS matches Apple silicon",
			assets: []string{"tool_darwin_all.tar.gz", "tool_linux_arm64.tar.gz"},
			prefs:  appleSilicon,
			want:   Choice{Asset: named("tool_darwin_all.tar.gz"), How: OnlyMatch},
		},
		{
			name:   "universal Asset of a project whose name holds all",
			assets: []string{"firewall_darwin_all.tar.gz"},
			prefs:  appleSilicon,
			want:   Choice{Asset: named("firewall_darwin_all.tar.gz"), How: OnlyMatch},
		},
		{
			name:   "Asset for Apple silicon ranks above a universal one in a preferred format",
			assets: []string{"tool_darwin_all.tar.gz", "tool_darwin_arm64.zip"},
			prefs:  appleSilicon,
			want:   Choice{Asset: named("tool_darwin_arm64.zip"), How: Preferred},
		},
		{
			name:   "Asset for an Intel Mac ranks above a universal one",
			assets: []string{"tool-macos-universal2.tar.gz", "tool_darwin_arm64.zip", "tool-macos-x86_64.zip"},
			prefs:  Prefs{OS: "darwin", Arch: "amd64", Formats: []string{"tar.gz", "zip"}},
			want:   Choice{Asset: named("tool-macos-x86_64.zip"), How: Preferred},
		},
		{
			name:        "Asset that names amd64 is not universal, and not taken without Rosetta 2",
			assets:      []string{"all-tools_darwin_amd64.tar.gz"},
			prefs:       appleSilicon,
			wantErr:     ErrNoMatchingAsset,
			wantErrText: "no matching assets for darwin/arm64 (without Rosetta 2) in release v2.0.0; available: all-tools_darwin_amd64.tar.gz",
		},
		{
			name:   "Asset built for amd64 under Rosetta 2 when nothing runs on Apple silicon",
			assets: []string{"tool_darwin_amd64.zip", "tool_linux_arm64.tar.gz", "tool_darwin_amd64.tar.gz"},
			prefs:  appleSiliconWithRosetta,
			want:   Choice{Asset: named("tool_darwin_amd64.tar.gz"), How: Preferred, Rosetta: true},
		},
		{
			name:   "universal Asset ranks above one built for amd64 under Rosetta 2",
			assets: []string{"tool_darwin_amd64.tar.gz", "tool_darwin_all.zip"},
			prefs:  appleSiliconWithRosetta,
			want:   Choice{Asset: named("tool_darwin_all.zip"), How: OnlyMatch},
		},
		{
			name:    "derived Asset pattern of an amd64 build gives way to one for Apple silicon",
			assets:  []string{"tool_darwin_amd64.tar.gz", "tool_darwin_arm64.zip"},
			prefs:   appleSiliconWithRosetta,
			pattern: AssetPattern{Glob: "tool_darwin_amd64.tar.gz"},
			want:    Choice{Asset: named("tool_darwin_arm64.zip"), How: OnlyMatch, UnmatchedPattern: "tool_darwin_amd64.tar.gz"},
		},
		{
			name:    "derived Asset pattern of an amd64 build gives way to a universal one",
			assets:  []string{"tool_2.0.0_darwin_amd64.tar.gz", "tool_2.0.0_darwin_all.tar.gz"},
			prefs:   appleSiliconWithRosetta,
			pattern: AssetPattern{Glob: "tool_*_darwin_amd64.tar.gz"},
			want:    Choice{Asset: named("tool_2.0.0_darwin_all.tar.gz"), How: OnlyMatch, UnmatchedPattern: "tool_*_darwin_amd64.tar.gz"},
		},
		{
			name:    "derived Asset pattern settles a tie among Assets built for amd64 under Rosetta 2",
			assets:  []string{"tool_darwin_amd64.tar.gz", "tool-extra_darwin_amd64.tar.gz"},
			prefs:   appleSiliconWithRosetta,
			pattern: AssetPattern{Glob: "tool-extra_darwin_amd64.tar.gz"},
			want:    Choice{Asset: named("tool-extra_darwin_amd64.tar.gz"), How: PatternMatch, Pattern: "tool-extra_darwin_amd64.tar.gz", Rosetta: true},
		},
		{
			name:        "derived Asset pattern of an amd64 build is not taken without Rosetta 2",
			assets:      []string{"tool_darwin_amd64.tar.gz"},
			prefs:       appleSilicon,
			pattern:     AssetPattern{Glob: "tool_darwin_amd64.tar.gz"},
			wantErr:     ErrNoMatchingAsset,
			wantErrText: "no matching assets for darwin/arm64 (without Rosetta 2) in release v2.0.0; available: tool_darwin_amd64.tar.gz",
		},
		{
			name:    "given Asset pattern of an amd64 build stands on Apple silicon without Rosetta 2",
			assets:  []string{"tool_darwin_amd64.tar.gz", "tool_darwin_arm64.tar.gz"},
			prefs:   appleSilicon,
			pattern: AssetPattern{Glob: "*_darwin_amd64.tar.gz", Given: true},
			want:    Choice{Asset: named("tool_darwin_amd64.tar.gz"), How: PatternMatch, Pattern: "*_darwin_amd64.tar.gz"},
		},
		{
			name:    "given Asset pattern of an amd64 build is no last resort with Rosetta 2",
			assets:  []string{"tool_darwin_amd64.tar.gz", "tool_darwin_arm64.tar.gz"},
			prefs:   appleSiliconWithRosetta,
			pattern: AssetPattern{Glob: "*_darwin_amd64.tar.gz", Given: true},
			want:    Choice{Asset: named("tool_darwin_amd64.tar.gz"), How: PatternMatch, Pattern: "*_darwin_amd64.tar.gz"},
		},
		{
			name:        "universal names count only for macOS",
			assets:      []string{"tool_linux_all.tar.gz", "tool_windows_universal.zip"},
			prefs:       linux,
			wantErr:     ErrNoMatchingAsset,
			wantErrText: "no matching assets for linux/amd64 in release v2.0.0; available: tool_linux_all.tar.gz, tool_windows_universal.zip",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rel := &github.Release{TagName: cmp.Or(tt.tag, "v2.0.0")}
			for _, name := range tt.assets {
				rel.Assets = append(rel.Assets, named(name))
			}
			var asked [][]string
			got, err := ChooseAsset(rel, tt.prefs, tt.pattern, func(candidates []github.Asset) (int, error) {
				var names []string
				for _, a := range candidates {
					names = append(names, a.Name)
				}
				asked = append(asked, names)
				return tt.pick, tt.askErr
			})

			var wantAsked [][]string
			if tt.wantAsked != nil {
				wantAsked = [][]string{tt.wantAsked}
			}
			if !slices.EqualFunc(asked, wantAsked, slices.Equal) {
				t.Errorf("ChooseAsset() asked %q, want %q", asked, wantAsked)
			}
			if tt.wantErrText != "" {
				if got != nil || err == nil || err.Error() != tt.wantErrText || (tt.wantErr != nil && !errors.Is(err, tt.wantErr)) {
					t.Errorf("ChooseAsset() = %+v, %v; want no Choice and the error %s", got, err, tt.wantErrText)
				}
				return
			}
			if err != nil {
				t.Fatalf("ChooseAsset() error: %v", err)
			}
			if *got != tt.want {
				t.Errorf("ChooseAsset() = %+v, want %+v", *got, tt.want)
			}
		})
	}
}

// named returns an Asset with nothing but a name, which is all an Asset choice
// looks at.
func named(name string) github.Asset { return github.Asset{Name: name} }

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
