package platform

import (
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
)

func TestDeriveAssetPattern(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		asset string
		tag   string
		want  string
		// next is the Asset of the next Release, which the pattern matches.
		next string
	}{
		{
			name:  "version after a v is wildcarded with it",
			asset: "bat-v0.27.0-x86_64-unknown-linux-gnu.tar.gz",
			tag:   "v0.27.0",
			want:  "bat-*-x86_64-unknown-linux-gnu.tar.gz",
			next:  "bat-v0.28.0-x86_64-unknown-linux-gnu.tar.gz",
		},
		{
			name:  "tag without a v",
			asset: "ripgrep-14.1.1-x86_64-unknown-linux-musl.tar.gz",
			tag:   "14.1.1",
			want:  "ripgrep-*-x86_64-unknown-linux-musl.tar.gz",
			next:  "ripgrep-15.0.0-x86_64-unknown-linux-musl.tar.gz",
		},
		{
			name:  "tag with a v and name without",
			asset: "gh_2.63.0_linux_amd64.tar.gz",
			tag:   "v2.63.0",
			want:  "gh_*_linux_amd64.tar.gz",
			next:  "gh_2.64.0_linux_amd64.tar.gz",
		},
		{
			name:  "name with a v and tag without",
			asset: "tool_v1.2.3_linux_amd64",
			tag:   "1.2.3",
			want:  "tool_*_linux_amd64",
			next:  "tool_v1.3.0_linux_amd64",
		},
		{
			name:  "tag with a prefix before its version",
			asset: "jq-1.7.1-linux-amd64",
			tag:   "jq-1.7.1",
			want:  "jq-*-linux-amd64",
			next:  "jq-1.8.0-linux-amd64",
		},
		{
			name:  "name without the version is its own pattern",
			asset: "nvim-linux-x86_64.tar.gz",
			tag:   "v0.11.1",
			want:  "nvim-linux-x86_64.tar.gz",
			next:  "nvim-linux-x86_64.tar.gz",
		},
		{
			name:  "tag without a version",
			asset: "tool-nightly-linux-amd64",
			tag:   "nightly",
			want:  "tool-nightly-linux-amd64",
			next:  "tool-nightly-linux-amd64",
		},
		{
			name:  "digits inside other words stay",
			asset: "tool_6_linux_x86_64",
			tag:   "v6",
			want:  "tool_*_linux_x86_64",
			next:  "tool_7_linux_x86_64",
		},
		{
			name:  "version that runs on into letters stays",
			asset: "toolv1.2.3-linux-amd64",
			tag:   "v1.2.3",
			want:  "toolv1.2.3-linux-amd64",
			next:  "toolv1.2.3-linux-amd64",
		},
		{
			name:  "part of a longer version stays",
			asset: "tool-1.2.3-linux-amd64",
			tag:   "v1.2",
			want:  "tool-1.2.3-linux-amd64",
			next:  "tool-1.2.3-linux-amd64",
		},
		{
			name:  "version in another case",
			asset: "tool-1.0.0-RC1-linux-amd64",
			tag:   "v1.0.0-rc1",
			want:  "tool-*-linux-amd64",
			next:  "tool-1.0.0-rc2-linux-amd64",
		},
		{
			name:  "every occurrence of the version",
			asset: "tool-2.0-linux-amd64-2.0.tar.gz",
			tag:   "v2.0",
			want:  "tool-*-linux-amd64-*.tar.gz",
			next:  "tool-2.1-linux-amd64-2.1.tar.gz",
		},
		{
			name:  "glob metacharacters match literally",
			asset: "tool[x]*?-1.0-linux.tar.gz",
			tag:   "v1.0",
			want:  "tool[[]x][*][?]-*-linux.tar.gz",
			next:  "tool[x]*?-1.1-linux.tar.gz",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := DeriveAssetPattern(tt.asset, tt.tag)
			if got != tt.want {
				t.Fatalf("DeriveAssetPattern(%q, %q) = %q, want %q", tt.asset, tt.tag, got, tt.want)
			}
			for _, name := range []string{tt.asset, tt.next} {
				if !MatchesAssetPattern(name, got) {
					t.Errorf("MatchesAssetPattern(%q, %q) = false, want the pattern to match it", name, got)
				}
			}
		})
	}
}

func TestMatchesAssetPattern(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		asset   string
		pattern string
		want    bool
	}{
		{name: "glob", asset: "rg-14.1.1-x86_64-unknown-linux-musl.tar.gz", pattern: "*-musl.tar.gz", want: true},
		{name: "ignoring case", asset: "lazygit_0.44.1_Linux_x86_64.tar.gz", pattern: "LAZYGIT_*_linux_X86_64.TAR.GZ", want: true},
		{name: "a whole name only", asset: "tool-musl.tar.gz.sha256", pattern: "*-musl.tar.gz", want: false},
		{name: "malformed glob matches nothing", asset: "[", pattern: "[", want: false},
		{name: "escaped metacharacter matches only itself", asset: "toolx", pattern: "tool[*]", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := MatchesAssetPattern(tt.asset, tt.pattern); got != tt.want {
				t.Errorf("MatchesAssetPattern(%q, %q) = %v, want %v", tt.asset, tt.pattern, got, tt.want)
			}
		})
	}
}

func TestCheckAssetPattern(t *testing.T) {
	t.Parallel()

	for _, glob := range []string{"*-musl.tar.gz", "tool_[0-9]*", "a]b"} {
		if err := CheckAssetPattern(glob); err != nil {
			t.Errorf("CheckAssetPattern(%q) = %v, want nil", glob, err)
		}
	}
	for _, glob := range []string{"[", "tool[0-9", "tool\\"} {
		if err := CheckAssetPattern(glob); err == nil {
			t.Errorf("CheckAssetPattern(%q) = nil, want it refused", glob)
		}
	}
}

// TestDerivedAssetPatternPicksWhatTheRankingPicks checks, on the platforms
// the maintainer's dotfiles install on, that an Upgrade picks what the
// ranking picks, as #90 requires of the Tools there, whose Assets do not tie:
// an Install of the older of two Releases picks an Asset without a tie, and
// an Upgrade to the newer one, with the Asset pattern derived from that
// Asset, picks the Asset the ranking picks there. The first eight are the
// dotfiles' Tools, with every Asset of their two latest Releases as GitHub
// listed them on 2026-12-22; the rest are more repositories, with some of
// their Assets.
func TestDerivedAssetPatternPicksWhatTheRankingPicks(t *testing.T) {
	t.Parallel()

	type release struct {
		tag    string
		assets []string
	}
	platforms := []struct{ os, arch string }{{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "arm64"}}
	tests := []struct {
		repo     string
		old, new release
		// installed and upgraded are the Assets picked from old and new on
		// each of platforms, in order, or empty when none matches it.
		installed, upgraded [3]string
		// switched marks the platforms where the pattern derived from the
		// installed Asset does not match the upgraded one, so that the
		// Upgrade prints a note.
		switched [3]bool
	}{
		{
			repo: "sharkdp/bat",
			old: release{tag: "v0.26.1", assets: []string{
				"bat-musl_0.26.1_arm64.deb", "bat-musl_0.26.1_musl-linux-amd64.deb", "bat-musl_0.26.1_musl-linux-i686.deb",
				"bat-v0.26.1-aarch64-apple-darwin.tar.gz", "bat-v0.26.1-aarch64-pc-windows-msvc.zip", "bat-v0.26.1-aarch64-unknown-linux-gnu.tar.gz",
				"bat-v0.26.1-aarch64-unknown-linux-musl.tar.gz", "bat-v0.26.1-arm-unknown-linux-gnueabihf.tar.gz",
				"bat-v0.26.1-arm-unknown-linux-musleabihf.tar.gz", "bat-v0.26.1-i686-pc-windows-msvc.zip",
				"bat-v0.26.1-i686-unknown-linux-gnu.tar.gz", "bat-v0.26.1-i686-unknown-linux-musl.tar.gz", "bat-v0.26.1-x86_64-apple-darwin.tar.gz",
				"bat-v0.26.1-x86_64-pc-windows-msvc.zip", "bat-v0.26.1-x86_64-unknown-linux-gnu.tar.gz",
				"bat-v0.26.1-x86_64-unknown-linux-musl.tar.gz", "bat_0.26.1_amd64.deb", "bat_0.26.1_arm64.deb", "bat_0.26.1_armhf.deb",
				"bat_0.26.1_i686.deb", "bat_0.26.1_musl-linux-armhf.deb",
			}},
			new: release{tag: "v0.27.0", assets: []string{
				"bat-musl_0.27.0_musl-linux-amd64.deb", "bat-musl_0.27.0_musl-linux-arm64.deb", "bat-musl_0.27.0_musl-linux-armhf.deb",
				"bat-musl_0.27.0_musl-linux-i686.deb", "bat-v0.27.0-aarch64-apple-darwin.tar.gz", "bat-v0.27.0-aarch64-pc-windows-msvc.zip",
				"bat-v0.27.0-aarch64-unknown-linux-gnu.tar.gz", "bat-v0.27.0-aarch64-unknown-linux-musl.tar.gz",
				"bat-v0.27.0-arm-unknown-linux-gnueabihf.tar.gz", "bat-v0.27.0-arm-unknown-linux-musleabihf.tar.gz",
				"bat-v0.27.0-i686-pc-windows-msvc.zip", "bat-v0.27.0-i686-unknown-linux-gnu.tar.gz", "bat-v0.27.0-i686-unknown-linux-musl.tar.gz",
				"bat-v0.27.0-x86_64-apple-darwin.tar.gz", "bat-v0.27.0-x86_64-pc-windows-msvc.zip", "bat-v0.27.0-x86_64-unknown-linux-gnu.tar.gz",
				"bat-v0.27.0-x86_64-unknown-linux-musl.tar.gz", "bat_0.27.0_amd64.deb", "bat_0.27.0_arm64.deb", "bat_0.27.0_armhf.deb",
				"bat_0.27.0_i386.deb",
			}},
			installed: [3]string{"bat-v0.26.1-x86_64-unknown-linux-gnu.tar.gz", "bat-v0.26.1-aarch64-unknown-linux-gnu.tar.gz", "bat-v0.26.1-aarch64-apple-darwin.tar.gz"},
			upgraded:  [3]string{"bat-v0.27.0-x86_64-unknown-linux-gnu.tar.gz", "bat-v0.27.0-aarch64-unknown-linux-gnu.tar.gz", "bat-v0.27.0-aarch64-apple-darwin.tar.gz"},
		},
		{
			repo: "sharkdp/fd",
			old: release{tag: "v10.5.1", assets: []string{
				"fd-musl_10.5.1_amd64.deb", "fd-musl_10.5.1_arm64.deb", "fd-musl_10.5.1_armhf.deb", "fd-musl_10.5.1_i686.deb",
				"fd-v10.5.1-aarch64-apple-darwin.tar.gz", "fd-v10.5.1-aarch64-pc-windows-gnullvm.zip", "fd-v10.5.1-aarch64-pc-windows-msvc.zip",
				"fd-v10.5.1-aarch64-unknown-linux-gnu.tar.gz", "fd-v10.5.1-aarch64-unknown-linux-musl.tar.gz",
				"fd-v10.5.1-arm-unknown-linux-gnueabihf.tar.gz", "fd-v10.5.1-arm-unknown-linux-musleabihf.tar.gz",
				"fd-v10.5.1-i686-pc-windows-msvc.zip", "fd-v10.5.1-i686-unknown-linux-gnu.tar.gz", "fd-v10.5.1-i686-unknown-linux-musl.tar.gz",
				"fd-v10.5.1-x86_64-apple-darwin.tar.gz", "fd-v10.5.1-x86_64-pc-windows-gnu.zip", "fd-v10.5.1-x86_64-pc-windows-msvc.zip",
				"fd-v10.5.1-x86_64-unknown-linux-gnu.tar.gz", "fd-v10.5.1-x86_64-unknown-linux-musl.tar.gz", "fd_10.5.1_amd64.deb",
				"fd_10.5.1_arm64.deb", "fd_10.5.1_armhf.deb", "fd_10.5.1_i686.deb",
			}},
			new: release{tag: "v10.5.2", assets: []string{
				"fd-musl_10.5.2_amd64.deb", "fd-musl_10.5.2_arm64.deb", "fd-musl_10.5.2_armhf.deb", "fd-musl_10.5.2_i686.deb",
				"fd-v10.5.2-aarch64-apple-darwin.tar.gz", "fd-v10.5.2-aarch64-pc-windows-gnullvm.zip", "fd-v10.5.2-aarch64-pc-windows-msvc.zip",
				"fd-v10.5.2-aarch64-unknown-linux-gnu.tar.gz", "fd-v10.5.2-aarch64-unknown-linux-musl.tar.gz",
				"fd-v10.5.2-arm-unknown-linux-gnueabihf.tar.gz", "fd-v10.5.2-arm-unknown-linux-musleabihf.tar.gz",
				"fd-v10.5.2-i686-pc-windows-msvc.zip", "fd-v10.5.2-i686-unknown-linux-gnu.tar.gz", "fd-v10.5.2-i686-unknown-linux-musl.tar.gz",
				"fd-v10.5.2-x86_64-apple-darwin.tar.gz", "fd-v10.5.2-x86_64-pc-windows-gnu.zip", "fd-v10.5.2-x86_64-pc-windows-msvc.zip",
				"fd-v10.5.2-x86_64-unknown-linux-gnu.tar.gz", "fd-v10.5.2-x86_64-unknown-linux-musl.tar.gz", "fd_10.5.2_amd64.deb",
				"fd_10.5.2_arm64.deb", "fd_10.5.2_armhf.deb", "fd_10.5.2_i686.deb",
			}},
			installed: [3]string{"fd-v10.5.1-x86_64-unknown-linux-gnu.tar.gz", "fd-v10.5.1-aarch64-unknown-linux-gnu.tar.gz", "fd-v10.5.1-aarch64-apple-darwin.tar.gz"},
			upgraded:  [3]string{"fd-v10.5.2-x86_64-unknown-linux-gnu.tar.gz", "fd-v10.5.2-aarch64-unknown-linux-gnu.tar.gz", "fd-v10.5.2-aarch64-apple-darwin.tar.gz"},
		},
		{
			repo: "junegunn/fzf",
			old: release{tag: "v0.75.0", assets: []string{
				"fzf-0.75.0-android_arm64.tar.gz", "fzf-0.75.0-darwin_amd64.tar.gz", "fzf-0.75.0-darwin_arm64.tar.gz",
				"fzf-0.75.0-freebsd_amd64.tar.gz", "fzf-0.75.0-linux_amd64.tar.gz", "fzf-0.75.0-linux_arm64.tar.gz", "fzf-0.75.0-linux_armv5.tar.gz",
				"fzf-0.75.0-linux_armv6.tar.gz", "fzf-0.75.0-linux_armv7.tar.gz", "fzf-0.75.0-linux_loong64.tar.gz",
				"fzf-0.75.0-linux_ppc64le.tar.gz", "fzf-0.75.0-linux_riscv64.tar.gz", "fzf-0.75.0-linux_s390x.tar.gz",
				"fzf-0.75.0-openbsd_amd64.tar.gz", "fzf-0.75.0-windows_amd64.msi", "fzf-0.75.0-windows_amd64.zip", "fzf-0.75.0-windows_arm64.msi",
				"fzf-0.75.0-windows_arm64.zip", "fzf_0.75.0_amd64.deb", "fzf_0.75.0_arm64.deb", "fzf_0.75.0_armv5.deb", "fzf_0.75.0_armv6.deb",
				"fzf_0.75.0_armv7.deb", "fzf_0.75.0_checksums.txt", "fzf_0.75.0_loong64.deb", "fzf_0.75.0_ppc64le.deb", "fzf_0.75.0_riscv64.deb",
				"fzf_0.75.0_s390x.deb",
			}},
			new: release{tag: "v0.76.0", assets: []string{
				"fzf-0.76.0-android_arm64.tar.gz", "fzf-0.76.0-darwin_amd64.tar.gz", "fzf-0.76.0-darwin_arm64.tar.gz",
				"fzf-0.76.0-freebsd_amd64.tar.gz", "fzf-0.76.0-linux_amd64.tar.gz", "fzf-0.76.0-linux_arm64.tar.gz", "fzf-0.76.0-linux_armv5.tar.gz",
				"fzf-0.76.0-linux_armv6.tar.gz", "fzf-0.76.0-linux_armv7.tar.gz", "fzf-0.76.0-linux_loong64.tar.gz",
				"fzf-0.76.0-linux_ppc64le.tar.gz", "fzf-0.76.0-linux_riscv64.tar.gz", "fzf-0.76.0-linux_s390x.tar.gz",
				"fzf-0.76.0-openbsd_amd64.tar.gz", "fzf-0.76.0-windows_amd64.msi", "fzf-0.76.0-windows_amd64.zip", "fzf-0.76.0-windows_arm64.msi",
				"fzf-0.76.0-windows_arm64.zip", "fzf_0.76.0_amd64.deb", "fzf_0.76.0_arm64.deb", "fzf_0.76.0_armv5.deb", "fzf_0.76.0_armv6.deb",
				"fzf_0.76.0_armv7.deb", "fzf_0.76.0_checksums.txt", "fzf_0.76.0_loong64.deb", "fzf_0.76.0_ppc64le.deb", "fzf_0.76.0_riscv64.deb",
				"fzf_0.76.0_s390x.deb",
			}},
			installed: [3]string{"fzf-0.75.0-linux_amd64.tar.gz", "fzf-0.75.0-linux_arm64.tar.gz", "fzf-0.75.0-darwin_arm64.tar.gz"},
			upgraded:  [3]string{"fzf-0.76.0-linux_amd64.tar.gz", "fzf-0.76.0-linux_arm64.tar.gz", "fzf-0.76.0-darwin_arm64.tar.gz"},
		},
		{
			repo: "BurntSushi/ripgrep",
			old: release{tag: "15.2.0", assets: []string{
				"ripgrep-15.2.0-aarch64-apple-darwin.tar.gz", "ripgrep-15.2.0-aarch64-apple-darwin.tar.gz.sha256",
				"ripgrep-15.2.0-aarch64-pc-windows-msvc.zip", "ripgrep-15.2.0-aarch64-pc-windows-msvc.zip.sha256",
				"ripgrep-15.2.0-aarch64-unknown-linux-gnu.tar.gz", "ripgrep-15.2.0-aarch64-unknown-linux-gnu.tar.gz.sha256",
				"ripgrep-15.2.0-aarch64-unknown-linux-musl.tar.gz", "ripgrep-15.2.0-aarch64-unknown-linux-musl.tar.gz.sha256",
				"ripgrep-15.2.0-armv7-unknown-linux-gnueabihf.tar.gz", "ripgrep-15.2.0-armv7-unknown-linux-gnueabihf.tar.gz.sha256",
				"ripgrep-15.2.0-armv7-unknown-linux-musleabi.tar.gz", "ripgrep-15.2.0-armv7-unknown-linux-musleabi.tar.gz.sha256",
				"ripgrep-15.2.0-armv7-unknown-linux-musleabihf.tar.gz", "ripgrep-15.2.0-armv7-unknown-linux-musleabihf.tar.gz.sha256",
				"ripgrep-15.2.0-i686-pc-windows-msvc.zip", "ripgrep-15.2.0-i686-pc-windows-msvc.zip.sha256",
				"ripgrep-15.2.0-s390x-unknown-linux-gnu.tar.gz", "ripgrep-15.2.0-s390x-unknown-linux-gnu.tar.gz.sha256",
				"ripgrep-15.2.0-x86_64-apple-darwin.tar.gz", "ripgrep-15.2.0-x86_64-apple-darwin.tar.gz.sha256",
				"ripgrep-15.2.0-x86_64-pc-windows-gnu.zip", "ripgrep-15.2.0-x86_64-pc-windows-gnu.zip.sha256",
				"ripgrep-15.2.0-x86_64-pc-windows-msvc.zip", "ripgrep-15.2.0-x86_64-pc-windows-msvc.zip.sha256",
				"ripgrep-15.2.0-x86_64-unknown-linux-musl.tar.gz", "ripgrep-15.2.0-x86_64-unknown-linux-musl.tar.gz.sha256",
				"ripgrep_15.2.0-1_amd64.deb", "ripgrep_15.2.0-1_amd64.deb.sha256",
			}},
			new: release{tag: "16.0.0", assets: []string{
				"ripgrep-16.0.0-aarch64-apple-darwin.tar.gz", "ripgrep-16.0.0-aarch64-apple-darwin.tar.gz.sha256",
				"ripgrep-16.0.0-aarch64-pc-windows-msvc.zip", "ripgrep-16.0.0-aarch64-pc-windows-msvc.zip.sha256",
				"ripgrep-16.0.0-aarch64-unknown-linux-gnu.tar.gz", "ripgrep-16.0.0-aarch64-unknown-linux-gnu.tar.gz.sha256",
				"ripgrep-16.0.0-aarch64-unknown-linux-musl.tar.gz", "ripgrep-16.0.0-aarch64-unknown-linux-musl.tar.gz.sha256",
				"ripgrep-16.0.0-armv7-unknown-linux-gnueabihf.tar.gz", "ripgrep-16.0.0-armv7-unknown-linux-gnueabihf.tar.gz.sha256",
				"ripgrep-16.0.0-armv7-unknown-linux-musleabi.tar.gz", "ripgrep-16.0.0-armv7-unknown-linux-musleabi.tar.gz.sha256",
				"ripgrep-16.0.0-armv7-unknown-linux-musleabihf.tar.gz", "ripgrep-16.0.0-armv7-unknown-linux-musleabihf.tar.gz.sha256",
				"ripgrep-16.0.0-i686-pc-windows-msvc.zip", "ripgrep-16.0.0-i686-pc-windows-msvc.zip.sha256",
				"ripgrep-16.0.0-i686-unknown-linux-gnu.tar.gz", "ripgrep-16.0.0-i686-unknown-linux-gnu.tar.gz.sha256",
				"ripgrep-16.0.0-riscv64gc-unknown-linux-gnu.tar.gz", "ripgrep-16.0.0-riscv64gc-unknown-linux-gnu.tar.gz.sha256",
				"ripgrep-16.0.0-s390x-unknown-linux-gnu.tar.gz", "ripgrep-16.0.0-s390x-unknown-linux-gnu.tar.gz.sha256",
				"ripgrep-16.0.0-x86_64-apple-darwin.tar.gz", "ripgrep-16.0.0-x86_64-apple-darwin.tar.gz.sha256",
				"ripgrep-16.0.0-x86_64-pc-windows-gnu.zip", "ripgrep-16.0.0-x86_64-pc-windows-gnu.zip.sha256",
				"ripgrep-16.0.0-x86_64-pc-windows-msvc.zip", "ripgrep-16.0.0-x86_64-pc-windows-msvc.zip.sha256",
				"ripgrep-16.0.0-x86_64-unknown-linux-gnu.tar.gz", "ripgrep-16.0.0-x86_64-unknown-linux-gnu.tar.gz.sha256",
				"ripgrep-16.0.0-x86_64-unknown-linux-musl.tar.gz", "ripgrep-16.0.0-x86_64-unknown-linux-musl.tar.gz.sha256",
				"ripgrep_16.0.0-1_amd64.deb", "ripgrep_16.0.0-1_amd64.deb.sha256",
			}},
			installed: [3]string{"ripgrep-15.2.0-x86_64-unknown-linux-musl.tar.gz", "ripgrep-15.2.0-aarch64-unknown-linux-gnu.tar.gz", "ripgrep-15.2.0-aarch64-apple-darwin.tar.gz"},
			upgraded:  [3]string{"ripgrep-16.0.0-x86_64-unknown-linux-gnu.tar.gz", "ripgrep-16.0.0-aarch64-unknown-linux-gnu.tar.gz", "ripgrep-16.0.0-aarch64-apple-darwin.tar.gz"},
			// 15.2.0 has no Asset built for glibc on x86_64, so the one for
			// musl was installed; 16.0.0 has one, which the ranking takes.
			switched: [3]bool{true, false, false},
		},
		{
			repo: "dandavison/delta",
			old: release{tag: "0.24.0", assets: []string{
				"delta-0.24.0-aarch64-apple-darwin.tar.gz", "delta-0.24.0-aarch64-unknown-linux-gnu.tar.gz",
				"delta-0.24.0-arm-unknown-linux-gnueabihf.tar.gz", "delta-0.24.0-i686-unknown-linux-gnu.tar.gz",
				"delta-0.24.0-x86_64-pc-windows-msvc.zip", "delta-0.24.0-x86_64-unknown-linux-gnu.tar.gz",
				"delta-0.24.0-x86_64-unknown-linux-musl.tar.gz", "git-delta-musl_0.24.0_amd64.deb", "git-delta_0.24.0_amd64.deb",
				"git-delta_0.24.0_arm64.deb", "git-delta_0.24.0_armhf.deb", "git-delta_0.24.0_i386.deb",
			}},
			new: release{tag: "0.25.0", assets: []string{
				"delta-0.25.0-aarch64-apple-darwin.tar.gz", "delta-0.25.0-aarch64-unknown-linux-gnu.tar.gz",
				"delta-0.25.0-arm-unknown-linux-gnueabihf.tar.gz", "delta-0.25.0-i686-unknown-linux-gnu.tar.gz",
				"delta-0.25.0-x86_64-pc-windows-msvc.zip", "delta-0.25.0-x86_64-unknown-linux-gnu.tar.gz",
				"delta-0.25.0-x86_64-unknown-linux-musl.tar.gz", "git-delta-musl_0.25.0_amd64.deb", "git-delta_0.25.0_amd64.deb",
				"git-delta_0.25.0_arm64.deb", "git-delta_0.25.0_armhf.deb", "git-delta_0.25.0_i386.deb",
			}},
			installed: [3]string{"delta-0.24.0-x86_64-unknown-linux-gnu.tar.gz", "delta-0.24.0-aarch64-unknown-linux-gnu.tar.gz", "delta-0.24.0-aarch64-apple-darwin.tar.gz"},
			upgraded:  [3]string{"delta-0.25.0-x86_64-unknown-linux-gnu.tar.gz", "delta-0.25.0-aarch64-unknown-linux-gnu.tar.gz", "delta-0.25.0-aarch64-apple-darwin.tar.gz"},
		},
		{
			repo: "Morantron/tmux-fingers",
			old: release{tag: "2.7.0", assets: []string{
				"tmux-fingers-2.7.0-linux-x86_64", "tmux-fingers-2.7.0-macos-arm64",
			}},
			new: release{tag: "2.7.1", assets: []string{
				"tmux-fingers-2.7.1-linux-x86_64", "tmux-fingers-2.7.1-macos-arm64",
			}},
			installed: [3]string{"tmux-fingers-2.7.0-linux-x86_64", "", "tmux-fingers-2.7.0-macos-arm64"},
			upgraded:  [3]string{"tmux-fingers-2.7.1-linux-x86_64", "", "tmux-fingers-2.7.1-macos-arm64"},
		},
		{
			repo: "casey/just",
			old: release{tag: "1.59.0", assets: []string{
				"CHANGELOG.md", "just-1.59.0-aarch64-apple-darwin.tar.gz", "just-1.59.0-aarch64-pc-windows-msvc.zip",
				"just-1.59.0-aarch64-unknown-linux-musl.tar.gz", "just-1.59.0-arm-unknown-linux-musleabihf.tar.gz",
				"just-1.59.0-armv7-unknown-linux-musleabihf.tar.gz", "just-1.59.0-loongarch64-unknown-linux-musl.tar.gz",
				"just-1.59.0-riscv64gc-unknown-linux-musl.tar.gz", "just-1.59.0-x86_64-apple-darwin.tar.gz", "just-1.59.0-x86_64-pc-windows-msvc.zip",
				"just-1.59.0-x86_64-unknown-linux-musl.tar.gz", "SHA256SUMS",
			}},
			new: release{tag: "1.60.0", assets: []string{
				"CHANGELOG.md", "just-1.60.0-aarch64-apple-darwin.tar.gz", "just-1.60.0-aarch64-pc-windows-msvc.zip",
				"just-1.60.0-aarch64-unknown-linux-musl.tar.gz", "just-1.60.0-arm-unknown-linux-musleabihf.tar.gz",
				"just-1.60.0-armv7-unknown-linux-musleabihf.tar.gz", "just-1.60.0-loongarch64-unknown-linux-musl.tar.gz",
				"just-1.60.0-riscv64gc-unknown-linux-musl.tar.gz", "just-1.60.0-x86_64-apple-darwin.tar.gz", "just-1.60.0-x86_64-pc-windows-msvc.zip",
				"just-1.60.0-x86_64-unknown-linux-musl.tar.gz", "SHA256SUMS",
			}},
			installed: [3]string{"just-1.59.0-x86_64-unknown-linux-musl.tar.gz", "just-1.59.0-aarch64-unknown-linux-musl.tar.gz", "just-1.59.0-aarch64-apple-darwin.tar.gz"},
			upgraded:  [3]string{"just-1.60.0-x86_64-unknown-linux-musl.tar.gz", "just-1.60.0-aarch64-unknown-linux-musl.tar.gz", "just-1.60.0-aarch64-apple-darwin.tar.gz"},
		},
		{
			repo: "JakeTRogers/getRelease",
			old: release{tag: "v2.3.0", assets: []string{
				"checksums.txt", "getRelease_Darwin_arm64.tar.gz", "getRelease_Darwin_x86_64.tar.gz", "getRelease_Linux_aarch64.tar.gz",
				"getRelease_Linux_x86_64.tar.gz", "getRelease_Windows_arm64.zip", "getRelease_Windows_x86_64.zip",
			}},
			new: release{tag: "v2.3.1", assets: []string{
				"checksums.txt", "getRelease_Darwin_arm64.tar.gz", "getRelease_Darwin_x86_64.tar.gz", "getRelease_Linux_aarch64.tar.gz",
				"getRelease_Linux_x86_64.tar.gz", "getRelease_Windows_arm64.zip", "getRelease_Windows_x86_64.zip",
			}},
			installed: [3]string{"getRelease_Linux_x86_64.tar.gz", "getRelease_Linux_aarch64.tar.gz", "getRelease_Darwin_arm64.tar.gz"},
			upgraded:  [3]string{"getRelease_Linux_x86_64.tar.gz", "getRelease_Linux_aarch64.tar.gz", "getRelease_Darwin_arm64.tar.gz"},
		},
		{
			repo: "cli/cli",
			old: release{tag: "v2.62.0", assets: []string{
				"gh_2.62.0_checksums.txt", "gh_2.62.0_linux_amd64.deb", "gh_2.62.0_linux_amd64.rpm", "gh_2.62.0_linux_amd64.tar.gz",
				"gh_2.62.0_linux_arm64.deb", "gh_2.62.0_linux_arm64.tar.gz", "gh_2.62.0_macOS_amd64.zip", "gh_2.62.0_macOS_arm64.zip",
				"gh_2.62.0_macOS_universal.pkg", "gh_2.62.0_windows_amd64.msi", "gh_2.62.0_windows_amd64.zip",
			}},
			new: release{tag: "v2.63.0", assets: []string{
				"gh_2.63.0_checksums.txt", "gh_2.63.0_linux_amd64.deb", "gh_2.63.0_linux_amd64.rpm", "gh_2.63.0_linux_amd64.tar.gz",
				"gh_2.63.0_linux_arm64.deb", "gh_2.63.0_linux_arm64.tar.gz", "gh_2.63.0_macOS_amd64.zip", "gh_2.63.0_macOS_arm64.zip",
				"gh_2.63.0_macOS_universal.pkg", "gh_2.63.0_windows_amd64.msi", "gh_2.63.0_windows_amd64.zip",
			}},
			installed: [3]string{"gh_2.62.0_linux_amd64.tar.gz", "gh_2.62.0_linux_arm64.tar.gz", "gh_2.62.0_macOS_arm64.zip"},
			upgraded:  [3]string{"gh_2.63.0_linux_amd64.tar.gz", "gh_2.63.0_linux_arm64.tar.gz", "gh_2.63.0_macOS_arm64.zip"},
		},
		{
			repo: "jesseduffield/lazygit",
			old: release{tag: "v0.44.0", assets: []string{
				"checksums.txt", "lazygit_0.44.0_Darwin_arm64.tar.gz", "lazygit_0.44.0_Darwin_x86_64.tar.gz", "lazygit_0.44.0_Linux_32-bit.tar.gz",
				"lazygit_0.44.0_Linux_arm64.tar.gz", "lazygit_0.44.0_Linux_armv6.tar.gz", "lazygit_0.44.0_Linux_x86_64.tar.gz",
				"lazygit_0.44.0_Windows_x86_64.zip",
			}},
			new: release{tag: "v0.44.1", assets: []string{
				"checksums.txt", "lazygit_0.44.1_Darwin_arm64.tar.gz", "lazygit_0.44.1_Darwin_x86_64.tar.gz", "lazygit_0.44.1_Linux_32-bit.tar.gz",
				"lazygit_0.44.1_Linux_arm64.tar.gz", "lazygit_0.44.1_Linux_armv6.tar.gz", "lazygit_0.44.1_Linux_x86_64.tar.gz",
				"lazygit_0.44.1_Windows_x86_64.zip",
			}},
			installed: [3]string{"lazygit_0.44.0_Linux_x86_64.tar.gz", "lazygit_0.44.0_Linux_arm64.tar.gz", "lazygit_0.44.0_Darwin_arm64.tar.gz"},
			upgraded:  [3]string{"lazygit_0.44.1_Linux_x86_64.tar.gz", "lazygit_0.44.1_Linux_arm64.tar.gz", "lazygit_0.44.1_Darwin_arm64.tar.gz"},
		},
		{
			repo: "neovim/neovim",
			old: release{tag: "v0.11.0", assets: []string{
				"nvim-linux-arm64.appimage", "nvim-linux-arm64.tar.gz", "nvim-linux-x86_64.appimage", "nvim-linux-x86_64.appimage.zsync",
				"nvim-linux-x86_64.tar.gz", "nvim-macos-arm64.tar.gz", "nvim-macos-x86_64.tar.gz", "nvim-win64.msi", "nvim-win64.zip", "shasum.txt",
			}},
			new: release{tag: "v0.11.1", assets: []string{
				"nvim-linux-arm64.appimage", "nvim-linux-arm64.tar.gz", "nvim-linux-x86_64.appimage", "nvim-linux-x86_64.appimage.zsync",
				"nvim-linux-x86_64.tar.gz", "nvim-macos-arm64.tar.gz", "nvim-macos-x86_64.tar.gz", "nvim-win64.msi", "nvim-win64.zip", "shasum.txt",
			}},
			installed: [3]string{"nvim-linux-x86_64.tar.gz", "nvim-linux-arm64.tar.gz", "nvim-macos-arm64.tar.gz"},
			upgraded:  [3]string{"nvim-linux-x86_64.tar.gz", "nvim-linux-arm64.tar.gz", "nvim-macos-arm64.tar.gz"},
		},
		{
			repo: "jqlang/jq",
			old: release{tag: "jq-1.7", assets: []string{
				"jq-1.7.tar.gz", "jq-1.7.zip", "jq-linux-amd64", "jq-linux-arm64", "jq-linux64", "jq-macos-amd64", "jq-macos-arm64", "jq-osx-amd64",
				"jq-windows-amd64.exe", "sha256sum.txt",
			}},
			new: release{tag: "jq-1.7.1", assets: []string{
				"jq-1.7.1.tar.gz", "jq-1.7.1.zip", "jq-linux-amd64", "jq-linux-arm64", "jq-linux64", "jq-macos-amd64", "jq-macos-arm64",
				"jq-osx-amd64", "jq-windows-amd64.exe", "sha256sum.txt",
			}},
			installed: [3]string{"jq-linux-amd64", "jq-linux-arm64", "jq-macos-arm64"},
			upgraded:  [3]string{"jq-linux-amd64", "jq-linux-arm64", "jq-macos-arm64"},
		},
		{
			repo: "ajeetdsouza/zoxide",
			old: release{tag: "v0.9.5", assets: []string{
				"zoxide-0.9.5-aarch64-apple-darwin.tar.gz", "zoxide-0.9.5-aarch64-unknown-linux-musl.tar.gz",
				"zoxide-0.9.5-arm-unknown-linux-musleabihf.tar.gz", "zoxide-0.9.5-x86_64-apple-darwin.tar.gz",
				"zoxide-0.9.5-x86_64-pc-windows-msvc.zip", "zoxide-0.9.5-x86_64-unknown-linux-musl.tar.gz", "zoxide_0.9.5-1_amd64.deb",
				"zoxide_0.9.5-1_arm64.deb",
			}},
			new: release{tag: "v0.9.6", assets: []string{
				"zoxide-0.9.6-aarch64-apple-darwin.tar.gz", "zoxide-0.9.6-aarch64-unknown-linux-musl.tar.gz",
				"zoxide-0.9.6-arm-unknown-linux-musleabihf.tar.gz", "zoxide-0.9.6-x86_64-apple-darwin.tar.gz",
				"zoxide-0.9.6-x86_64-pc-windows-msvc.zip", "zoxide-0.9.6-x86_64-unknown-linux-musl.tar.gz", "zoxide_0.9.6-1_amd64.deb",
				"zoxide_0.9.6-1_arm64.deb",
			}},
			installed: [3]string{"zoxide-0.9.5-x86_64-unknown-linux-musl.tar.gz", "zoxide-0.9.5-aarch64-unknown-linux-musl.tar.gz", "zoxide-0.9.5-aarch64-apple-darwin.tar.gz"},
			upgraded:  [3]string{"zoxide-0.9.6-x86_64-unknown-linux-musl.tar.gz", "zoxide-0.9.6-aarch64-unknown-linux-musl.tar.gz", "zoxide-0.9.6-aarch64-apple-darwin.tar.gz"},
		},
		{
			repo: "starship/starship",
			old: release{tag: "v1.21.0", assets: []string{
				"starship-aarch64-apple-darwin.tar.gz", "starship-aarch64-apple-darwin.tar.gz.sha256", "starship-aarch64-unknown-linux-musl.tar.gz",
				"starship-x86_64-apple-darwin.tar.gz", "starship-x86_64-pc-windows-msvc.msi", "starship-x86_64-pc-windows-msvc.zip",
				"starship-x86_64-unknown-linux-gnu.tar.gz", "starship-x86_64-unknown-linux-musl.tar.gz",
			}},
			new: release{tag: "v1.21.1", assets: []string{
				"starship-aarch64-apple-darwin.tar.gz", "starship-aarch64-apple-darwin.tar.gz.sha256", "starship-aarch64-unknown-linux-musl.tar.gz",
				"starship-x86_64-apple-darwin.tar.gz", "starship-x86_64-pc-windows-msvc.msi", "starship-x86_64-pc-windows-msvc.zip",
				"starship-x86_64-unknown-linux-gnu.tar.gz", "starship-x86_64-unknown-linux-musl.tar.gz",
			}},
			installed: [3]string{"starship-x86_64-unknown-linux-gnu.tar.gz", "starship-aarch64-unknown-linux-musl.tar.gz", "starship-aarch64-apple-darwin.tar.gz"},
			upgraded:  [3]string{"starship-x86_64-unknown-linux-gnu.tar.gz", "starship-aarch64-unknown-linux-musl.tar.gz", "starship-aarch64-apple-darwin.tar.gz"},
		},
	}
	// assetsOf returns the Assets of r.
	assetsOf := func(r release) []github.Asset {
		assets := make([]github.Asset, len(r.assets))
		for i, name := range r.assets {
			assets[i] = github.Asset{Name: name}
		}
		return assets
	}
	// picked names the Asset choice picked, or says that it has none.
	picked := func(choice Choice) string {
		if choice.Best == nil {
			return ""
		}
		return choice.Best.Name
	}
	for _, tt := range tests {
		for i, p := range platforms {
			t.Run(tt.repo+" on "+p.os+"/"+p.arch, func(t *testing.T) {
				t.Parallel()

				prefs := Prefs{OS: p.os, Arch: p.arch, Formats: []string{"tar.gz", "zip"}, ExcludePatterns: []string{"*.deb", "*.rpm", "*.apk", "*.msi", "*.pkg", "*.pkg.tar.zst"}}
				installed := ChooseAsset(assetsOf(tt.old), tt.old.tag, prefs)
				if picked(installed) != tt.installed[i] || installed.Best == nil && len(installed.Candidates) > 0 {
					t.Fatalf("Install of %s picked %q among %v, want %q without a tie", tt.old.tag, picked(installed), installed.Candidates, tt.installed[i])
				}
				ranked := ChooseAsset(assetsOf(tt.new), tt.new.tag, prefs)
				if picked(ranked) != tt.upgraded[i] || ranked.Best == nil && len(ranked.Candidates) > 0 {
					t.Fatalf("ranking of %s picked %q among %v, want %q without a tie", tt.new.tag, picked(ranked), ranked.Candidates, tt.upgraded[i])
				}
				if tt.installed[i] == "" {
					return
				}
				prefs.Pattern = AssetPattern{Glob: DeriveAssetPattern(tt.installed[i], tt.old.tag)}
				if upgrade := ChooseAsset(assetsOf(tt.new), tt.new.tag, prefs); picked(upgrade) != tt.upgraded[i] {
					t.Errorf("Upgrade by %q picked %q among %v, want %q", prefs.Pattern.Glob, picked(upgrade), upgrade.Candidates, tt.upgraded[i])
				}
				if switched := !MatchesAssetPattern(tt.upgraded[i], prefs.Pattern.Glob); switched != tt.switched[i] {
					t.Errorf("pattern %q matches %s: %v, want %v", prefs.Pattern.Glob, tt.upgraded[i], !switched, !tt.switched[i])
				}
			})
		}
	}
}
