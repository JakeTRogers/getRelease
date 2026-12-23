// Package platform detects the system getRelease runs on, makes the Asset
// choice for a system, and works out the names Binaries are installed under.
package platform

import (
	"runtime"
	"strings"
)

// Info holds normalized operating system and architecture strings.
type Info struct {
	OS   string
	Arch string
}

// System is what getRelease finds out about the machine it runs on, besides
// the operating system and architecture, which config may override and an
// Upgrade takes from its Package.
type System struct {
	// Libc is the C library that Binaries run with. On Linux with musl, an
	// Asset built for glibc is never chosen.
	Libc Libc
	// Rosetta is set when Rosetta 2 is installed, so that a Mac with Apple
	// silicon takes an Asset built for amd64 when no other Asset matches it.
	Rosetta bool
}

// Detect returns the current platform's OS and architecture.
func Detect() Info {
	return Info{
		OS:   runtime.GOOS,
		Arch: runtime.GOARCH,
	}
}

// osAliases maps other common names for an operating system to Go's GOOS.
var osAliases = map[string]string{
	"macos": "darwin",
	"mac":   "darwin",
	"osx":   "darwin",
	"win":   "windows",
}

// archAliases maps other common names for an architecture to Go's GOARCH.
// "x86" is deliberately absent: projects use it for both 32- and 64-bit.
var archAliases = map[string]string{
	"x86_64":  "amd64",
	"x64":     "amd64",
	"aarch64": "arm64",
	"i386":    "386",
	"i686":    "386",
}

// NormalizeOS returns Go's GOOS name for os, accepting common aliases such
// as "macos" and any capitalization. Unknown names are returned lowercased.
func NormalizeOS(os string) string {
	lower := strings.ToLower(strings.TrimSpace(os))
	if canonical, ok := osAliases[lower]; ok {
		return canonical
	}
	return lower
}

// NormalizeArch returns Go's GOARCH name for arch, accepting common aliases
// such as "x86_64" and any capitalization. Unknown names are returned
// lowercased.
func NormalizeArch(arch string) string {
	lower := strings.ToLower(strings.TrimSpace(arch))
	if canonical, ok := archAliases[lower]; ok {
		return canonical
	}
	return lower
}

// osKeywords returns the set of asset-name keywords that match the given OS,
// which may be any name NormalizeOS accepts.
func osKeywords(os string) []string {
	os = NormalizeOS(os)
	switch os {
	case "linux":
		return []string{"linux"}
	case "darwin":
		return []string{"darwin", "macos", "mac", "osx", "apple"}
	case "windows":
		return []string{"windows", "win"}
	default:
		return []string{os}
	}
}

// universalKeywords name a universal Asset for macOS, built for every
// architecture: goreleaser says "all", others "universal" or "universal2".
var universalKeywords = []string{"all", "universal", "universal2"}

// archKeywords returns the set of asset-name keywords that match the given
// architecture, which may be any name NormalizeArch accepts.
func archKeywords(arch string) []string {
	arch = NormalizeArch(arch)
	switch arch {
	case "amd64":
		return []string{"amd64", "x86_64", "x64"}
	case "arm64":
		return []string{"arm64", "aarch64"}
	case "386":
		return []string{"386", "i386", "i686"}
	default:
		return []string{arch}
	}
}
