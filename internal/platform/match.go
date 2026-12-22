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
// match, the archive formats in order of preference, glob patterns of Asset
// names never to choose but by a given Asset pattern, and the Package's Asset
// pattern.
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
	// Pattern is the Asset pattern: a given one decides, and a derived one
	// settles a tie. The zero AssetPattern has none.
	Pattern AssetPattern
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

// AssetPattern is a Package's Asset pattern: a glob that names the kind of
// Asset it installs from, matched against Asset names ignoring case. History
// records it with the Package, as JSON.
type AssetPattern struct {
	Glob string `json:"glob"`
	// Given reports that the user gave Glob with --asset. Otherwise getRelease
	// derived it from the Asset it chose, with DeriveAssetPattern.
	Given bool `json:"given"`
}

// Choice is the Asset ChooseAsset found, or the Assets to choose among.
type Choice struct {
	// Best is the Asset to take: the top Candidate when it ranks strictly
	// above the rest, or the one the Asset pattern chose. It is nil when there
	// is no Candidate or when the top ones tie, leaving the choice among
	// Candidates to the caller.
	Best *github.Asset
	// Candidates are the Assets to choose among, best first.
	Candidates []github.Asset
	// ByPattern reports that the Asset pattern chose Best: a given one matched
	// it alone, or a derived one settled a tie for it.
	ByPattern bool
}

// ChooseAsset chooses the Asset to download among the assets of the Release
// tagged tag.
//
// The Candidates are the Assets that match the platform, ranked as
// MatchAssets ranks them. On Linux with musl, an Asset built for glibc doesn't
// match the platform. A Mac with Apple silicon takes an Asset built for amd64
// only as a last resort: when no other Asset matches it, and Rosetta 2 is
// installed. When one Candidate ranks above the rest, it is Best, whatever a
// derived Pattern says.
//
// A derived Pattern only settles a tie among the Candidates that rank best:
// of those it matches, it takes the one of the kind it was derived from, the
// one whose own pattern, derived with tag, is the same, or else the one it
// matches. When it matches several of either, they remain to choose among,
// and when it matches none, the tie stands.
//
// A given Pattern stands in for the platform match, the C library and Rosetta
// 2 included: the Candidates are the Assets it matches, but for the files
// ShouldSkipAsset leaves out, ranked by format alone.
func ChooseAsset(assets []github.Asset, tag string, prefs Prefs) Choice {
	if prefs.Pattern.Given {
		choice := choose(matchGivenPattern(assets, prefs.Pattern.Glob), prefs.byFormat)
		choice.ByPattern = choice.Best != nil && len(choice.Candidates) == 1
		return choice
	}
	candidates, arch := prefs.platformCandidates(assets)
	compare := prefs.byRank(arch)
	choice := choose(candidates, compare)
	if choice.Best != nil || len(candidates) == 0 || prefs.Pattern.Glob == "" {
		return choice
	}
	return settleTie(choice, tied(candidates, compare), tag, prefs.Pattern.Glob)
}

// settleTie settles the tie of choice among tied, its Candidates that rank
// best, by the derived Asset pattern glob of the Release tagged tag, as
// ChooseAsset describes.
func settleTie(choice Choice, tied []github.Asset, tag, glob string) Choice {
	var matched, sameKind []github.Asset
	for _, a := range tied {
		if !MatchesAssetPattern(a.Name, glob) {
			continue
		}
		matched = append(matched, a)
		if strings.EqualFold(DeriveAssetPattern(a.Name, tag), glob) {
			sameKind = append(sameKind, a)
		}
	}
	settled := sameKind
	if len(settled) == 0 {
		settled = matched
	}
	switch len(settled) {
	case 0:
		slog.Debug("asset pattern matched none of the assets that tie", "pattern", glob, "tag", tag)
		return choice
	case 1:
		top := settled[0]
		return Choice{Best: &top, Candidates: settled, ByPattern: true}
	default:
		return Choice{Candidates: settled}
	}
}

// platformCandidates returns the assets that match the platform of p, best
// first, and the architecture they match. On Linux with musl, none is built
// for glibc. A Mac with Apple silicon that no Asset matches falls back on the
// Assets built for amd64, when Rosetta 2 is installed to run them.
func (p Prefs) platformCandidates(assets []github.Asset) ([]github.Asset, string) {
	candidates := MatchAssets(assets, p.OS, p.Arch, p.Formats, p.ExcludePatterns)
	candidates = slices.DeleteFunc(candidates, func(a github.Asset) bool {
		if !p.wrongLibc(a.Name) {
			return false
		}
		slog.Debug("skipping asset (built for glibc, the system has musl)", "name", a.Name)
		return true
	})
	if len(candidates) == 0 && p.Rosetta && isAppleSilicon(p.OS, p.Arch) {
		// The last resort of a Mac with Apple silicon is an Asset built for
		// amd64, which runs under Rosetta 2.
		return MatchAssets(assets, p.OS, "amd64", p.Formats, p.ExcludePatterns), "amd64"
	}
	return candidates, p.Arch
}

// byRank compares the Assets named a and b as candidates built for arch, as
// MatchAssets ranks them: positive when a ranks above b.
func (p Prefs) byRank(arch string) func(a, b string) int {
	return func(a, b string) int { return compareAssets(a, b, p.OS, arch, p.Formats) }
}

// byFormat compares the Assets named a and b by format alone: positive when a
// is in the more preferred format.
func (p Prefs) byFormat(a, b string) int {
	return cmp.Compare(FormatScore(a, p.Formats), FormatScore(b, p.Formats))
}

// choose returns the Choice among candidates, which it sorts best first by
// compare: the first is Best when it ranks above the second.
func choose(candidates []github.Asset, compare func(a, b string) int) Choice {
	if len(candidates) == 0 {
		return Choice{}
	}
	slices.SortStableFunc(candidates, func(a, b github.Asset) int { return compare(b.Name, a.Name) })
	if len(tied(candidates, compare)) > 1 {
		return Choice{Candidates: candidates}
	}
	top := candidates[0]
	return Choice{Best: &top, Candidates: candidates}
}

// tied returns the first of candidates, sorted best first by compare, with
// those that rank the same.
func tied(candidates []github.Asset, compare func(a, b string) int) []github.Asset {
	n := 1
	for n < len(candidates) && compare(candidates[n].Name, candidates[0].Name) == 0 {
		n++
	}
	return candidates[:n]
}

// matchGivenPattern returns the assets that the given Asset pattern glob
// matches, apart from those ShouldSkipAsset leaves out. An exclude pattern
// does not apply: the glob is what the user asked for.
func matchGivenPattern(assets []github.Asset, glob string) []github.Asset {
	var matched []github.Asset
	for _, a := range assets {
		if ShouldSkipAsset(a.Name) || !MatchesAssetPattern(a.Name, glob) {
			continue
		}
		matched = append(matched, a)
	}
	slog.Debug("matched given asset pattern", "pattern", glob, "count", len(matched))
	return matched
}
