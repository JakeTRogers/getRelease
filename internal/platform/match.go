package platform

import (
	"cmp"
	"log/slog"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
)

// skipExtensions are file extensions always excluded from asset candidates:
// checksums, signatures, metadata, and formats getRelease cannot install.
var skipExtensions = map[string]bool{
	// checksums
	".sha1":      true,
	".sha256":    true,
	".sha512":    true,
	".md5":       true,
	".sha256sum": true,
	".sha512sum": true,
	".md5sum":    true,
	".b3":        true,
	// signatures and certificates
	".sig":      true,
	".asc":      true,
	".minisig":  true,
	".sigstore": true,
	".pem":      true,
	// metadata
	".sbom": true,
	".txt":  true,
	// update deltas, editor extensions, and app packages
	".zsync":   true,
	".bsdiff":  true,
	".vsix":    true,
	".flatpak": true,
	".snap":    true,
	".dmg":     true,
}

// ShouldSkipAsset returns true if the asset name matches a known non-installable extension.
func ShouldSkipAsset(name string) bool {
	lower := strings.ToLower(name)
	ext := filepath.Ext(lower)
	if skipExtensions[ext] {
		return true
	}
	// Handle .json files (often metadata, not installable)
	if ext == ".json" {
		return true
	}
	return false
}

// MatchesExcludePattern returns true if the asset name matches any of the provided glob patterns.
func MatchesExcludePattern(name string, patterns []string) bool {
	lower := strings.ToLower(name)
	for _, pattern := range patterns {
		if matched, _ := filepath.Match(strings.ToLower(pattern), lower); matched {
			return true
		}
	}
	return false
}

// ContainsKeyword checks if the asset name (lowered) contains any of the keywords.
// Keywords are matched as delimited substrings: they must be bounded by
// start/end of string or a non-alphanumeric character to avoid false matches
// (e.g. "win" should not match "darwin"). Every occurrence counts, so the
// "linux" that starts "linuxkit" does not hide the one in
// "linuxkit-linux-amd64".
func ContainsKeyword(name string, keywords []string) bool {
	lower := strings.ToLower(name)
	for _, kw := range keywords {
		kw = strings.ToLower(kw)
		for offset := 0; offset <= len(lower); {
			idx := strings.Index(lower[offset:], kw)
			if idx < 0 {
				break
			}
			start, end := offset+idx, offset+idx+len(kw)
			// Check that the match is at a word boundary
			before := start == 0 || !isAlphaNum(lower[start-1])
			after := end == len(lower) || !isAlphaNum(lower[end])
			if before && after {
				return true
			}
			offset = start + 1
		}
	}
	return false
}

func isAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// FormatScore returns the priority score for an asset based on the preferred formats list.
// Lower index in the formats list = higher score. Unknown formats return 0.
func FormatScore(name string, formats []string) int {
	lower := strings.ToLower(name)
	for i, fmt := range formats {
		ext := "." + strings.ToLower(fmt)
		if strings.HasSuffix(lower, ext) {
			return len(formats) - i
		}
	}
	return 0
}

// glibcKeywords are the words in the name of an Asset built for glibc.
var glibcKeywords = []string{"gnu", "glibc"}

func libcScore(name, osName string) int {
	if NormalizeOS(osName) != "linux" {
		return 0
	}

	switch {
	case ContainsKeyword(name, glibcKeywords):
		return 2
	case ContainsKeyword(name, []string{"musl"}):
		return 1
	default:
		return 0
	}
}

// isUniversal reports whether name is that of a universal Asset for osName,
// one built for every architecture. Only macOS has them. A name that also
// names an architecture is that architecture's, so "all" in a project's name,
// as in all-tools_darwin_amd64, does not make its Asset universal.
func isUniversal(name, osName string) bool {
	return NormalizeOS(osName) == "darwin" && ContainsKeyword(name, universalKeywords) &&
		!ContainsKeyword(name, ArchKeywords("amd64")) && !ContainsKeyword(name, ArchKeywords("arm64"))
}

func assetScore(name, osName string, formats []string) int {
	return FormatScore(name, formats)*10 + libcScore(name, osName)
}

// compareAssets ranks the Assets named a and b against each other as
// candidates for osName and arch: positive when a ranks above b. One built for
// arch ranks above a universal one whatever their formats, and then the
// preferred format and, on Linux, the libc decide.
func compareAssets(a, b, osName, arch string, formats []string) int {
	return cmp.Or(
		cmp.Compare(archScore(a, arch), archScore(b, arch)),
		cmp.Compare(assetScore(a, osName, formats), assetScore(b, osName, formats)),
	)
}

// archScore is 1 for a candidate built for arch, and 0 for a universal one.
func archScore(name, arch string) int {
	if ContainsKeyword(name, ArchKeywords(arch)) {
		return 1
	}
	return 0
}

// MatchAssets filters and ranks release assets based on OS, arch, and format preferences.
// It returns matching assets best first, as compareAssets ranks them.
func MatchAssets(assets []github.Asset, osName, arch string, formats, excludePatterns []string) []github.Asset {
	osKw := OSKeywords(osName)
	archKw := ArchKeywords(arch)

	slog.Debug("matching assets", "total", len(assets), "os", osName, "arch", arch,
		"osKeywords", osKw, "archKeywords", archKw)

	var candidates []github.Asset
	for _, a := range assets {
		name := a.Name

		// Step 1: skip checksums/signatures/metadata
		if ShouldSkipAsset(name) {
			slog.Debug("skipping asset (extension)", "name", name)
			continue
		}

		// Step 2: exclude user-configured patterns
		if MatchesExcludePattern(name, excludePatterns) {
			slog.Debug("skipping asset (exclude pattern)", "name", name)
			continue
		}

		// Step 3: must match OS keyword
		if len(osKw) > 0 && !ContainsKeyword(name, osKw) {
			slog.Debug("skipping asset (OS mismatch)", "name", name)
			continue
		}

		// Step 4: must match arch keyword
		if len(archKw) > 0 && !ContainsKeyword(name, archKw) && !isUniversal(name, osName) {
			slog.Debug("skipping asset (arch mismatch)", "name", name)
			continue
		}

		candidates = append(candidates, a)
	}

	// Step 5: sort by overall preference score (highest first)
	sort.SliceStable(candidates, func(i, j int) bool {
		return compareAssets(candidates[i].Name, candidates[j].Name, osName, arch, formats) > 0
	})

	slog.Debug("matched assets", "count", len(candidates))
	return candidates
}

// Prefs are the preferences an Asset is chosen by: the platform it must
// match, the archive formats in order of preference, and glob patterns of
// Asset names never to choose.
type Prefs struct {
	OS   string
	Arch string
	// Libc is the C library of the system the Asset is for.
	Libc Libc
	// Rosetta is set when Rosetta 2 is installed, so that a Mac with Apple
	// silicon can run an Asset built for amd64.
	Rosetta         bool
	Formats         []string
	ExcludePatterns []string
}

// Platform names the platform an Asset must match, as os/arch, followed by
// "(musl)" on Linux with musl and by "(without Rosetta 2)" on a Mac with
// Apple silicon that cannot run an Asset built for amd64.
func (p Prefs) Platform() string {
	name := p.OS + "/" + p.Arch
	switch {
	case p.musl():
		name += " (musl)"
	case isAppleSilicon(p.OS, p.Arch) && !p.Rosetta:
		name += " (without Rosetta 2)"
	}
	return name
}

// musl reports whether the system is Linux with musl.
func (p Prefs) musl() bool {
	return p.Libc == Musl && NormalizeOS(p.OS) == "linux"
}

// wrongLibc reports whether the Asset named name is built for glibc while
// the system is Linux with musl.
func (p Prefs) wrongLibc(name string) bool {
	return p.musl() && ContainsKeyword(name, glibcKeywords)
}

// NeedsRosetta reports whether the Asset named name needs Rosetta 2 to run on
// osName and arch: whether they are those of a Mac with Apple silicon and the
// Asset is built for amd64 alone.
func NeedsRosetta(osName, arch, name string) bool {
	return isAppleSilicon(osName, arch) && ContainsKeyword(name, ArchKeywords("amd64")) && !ContainsKeyword(name, ArchKeywords("arm64"))
}

// isAppleSilicon reports whether osName and arch are those of a Mac with
// Apple silicon.
func isAppleSilicon(osName, arch string) bool {
	return NormalizeOS(osName) == "darwin" && NormalizeArch(arch) == "arm64"
}

// ChooseAsset chooses the Asset to download from a Release's assets. An
// Asset named exactly recordedName, the one a Package was last installed
// from, wins outright when keepsRecorded says so. Otherwise the Assets
// matching prefs are ranked into candidates, and best is the top one when it
// ranks strictly above the rest. best is nil when nothing matches or when the
// top candidates tie, leaving the choice among candidates to the caller.
//
// On Linux with musl, an Asset built for glibc is never chosen, not even the
// recorded one. A Mac with Apple silicon takes an Asset built for amd64 only
// as a last resort: when no Asset matches it, and Rosetta 2 is installed.
func ChooseAsset(assets []github.Asset, prefs Prefs, recordedName string) (best *github.Asset, candidates []github.Asset) {
	candidates = MatchAssets(assets, prefs.OS, prefs.Arch, prefs.Formats, prefs.ExcludePatterns)
	candidates = slices.DeleteFunc(candidates, func(a github.Asset) bool {
		if !prefs.wrongLibc(a.Name) {
			return false
		}
		slog.Debug("skipping asset (built for glibc, the system has musl)", "name", a.Name)
		return true
	})
	if recordedName != "" && prefs.keepsRecorded(recordedName, candidates) {
		for i := range assets {
			if assets[i].Name == recordedName {
				return &assets[i], nil
			}
		}
	}
	arch := prefs.Arch
	if len(candidates) == 0 && prefs.Rosetta && isAppleSilicon(prefs.OS, prefs.Arch) {
		// The last resort of a Mac with Apple silicon is an Asset built for
		// amd64, which runs under Rosetta 2.
		candidates, arch = MatchAssets(assets, prefs.OS, "amd64", prefs.Formats, prefs.ExcludePatterns), "amd64"
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	top, unique := bestAsset(candidates, prefs.OS, arch, prefs.Formats)
	if !unique {
		return nil, candidates
	}
	return &top, candidates
}

// keepsRecorded reports whether the recorded Asset named name wins outright
// over candidates, the Assets that match p. On Linux with musl, one built for
// glibc never does. One built for amd64, which a Mac with Apple silicon took
// under Rosetta 2 for want of anything else, gives way once the Release has
// an Asset that matches, and is never taken without Rosetta 2.
func (p Prefs) keepsRecorded(name string, candidates []github.Asset) bool {
	if p.wrongLibc(name) {
		return false
	}
	return !NeedsRosetta(p.OS, p.Arch, name) || len(candidates) == 0 && p.Rosetta
}

// bestAsset returns the highest-ranked asset and whether that choice is unambiguous.
func bestAsset(assets []github.Asset, osName, arch string, formats []string) (github.Asset, bool) {
	if len(assets) == 0 {
		return github.Asset{}, false
	}

	best, unique := assets[0], true
	for _, asset := range assets[1:] {
		switch rank := compareAssets(asset.Name, best.Name, osName, arch, formats); {
		case rank > 0:
			best, unique = asset, true
		case rank == 0:
			unique = false
		}
	}

	return best, unique
}
