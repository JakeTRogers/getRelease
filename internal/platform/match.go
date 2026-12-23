package platform

import (
	"cmp"
	"errors"
	"fmt"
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
	return slices.ContainsFunc(patterns, func(pattern string) bool { return MatchesGlob(name, pattern) })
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

// Prefs are what an Asset is chosen by, besides an Asset pattern: the platform
// it must match, the machine it is for, the archive formats in order of
// preference and the Assets never to choose.
type Prefs struct {
	// OS and Arch are the platform an Asset must match, by any name that
	// NormalizeOS and NormalizeArch accept.
	OS   string
	Arch string
	// System is what is known of the machine the Asset is for.
	System
	// Formats are the archive formats to prefer, most preferred first.
	Formats []string
	// ExcludePatterns are glob patterns of Asset names never to choose, unless
	// the user gives an Asset pattern that names one.
	ExcludePatterns []string
}

// platform names the platform an Asset must match, as os/arch, followed by
// "(musl)" on Linux with musl and by "(without Rosetta 2)" on a Mac with
// Apple silicon that cannot run an Asset built for amd64.
func (p Prefs) platform() string {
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

// derived reports whether there is a pattern, and one that getRelease derived.
func (p AssetPattern) derived() bool {
	return p.Glob != "" && !p.Given
}

// Choice is a finished Asset choice: the Asset chosen from a Release, and all
// that is known about the choice. Whatever comes after the choice carries it
// whole.
type Choice struct {
	Asset github.Asset
	// How is the way Asset was chosen.
	How HowChosen
	// Pattern is the glob of the Asset pattern that chose Asset. It is empty
	// unless How is PatternMatch.
	Pattern string
	// UnmatchedPattern is the glob of the derived Asset pattern when it does
	// not match Asset, which was then chosen as for a new install; empty
	// otherwise.
	UnmatchedPattern string
	// Rosetta reports that Asset is built for amd64, the last resort of a Mac
	// with Apple silicon, which runs it under Rosetta 2. An Asset that a given
	// Asset pattern names is the user's choice, not a last resort, whatever it
	// is built for.
	Rosetta bool
}

// HowChosen is the way an Asset was chosen.
type HowChosen int

const (
	// OnlyMatch: one Asset matched the platform.
	OnlyMatch HowChosen = iota + 1
	// Preferred: several matched and one ranked above the others.
	Preferred
	// PatternMatch: the Asset pattern chose the Asset: a given one matched it
	// alone, or a derived one settled a tie for it.
	PatternMatch
	// Prompted: the user picked among equally good matches.
	Prompted
)

// Errors ChooseAsset returns, wrapped in a message that says what there was no
// match for or which glob is malformed; match them with errors.Is.
var (
	// ErrNoMatchingAsset: no Asset of the Release matches the platform, or the
	// given Asset pattern.
	ErrNoMatchingAsset = errors.New("no matching assets")
	// ErrInvalidAssetPattern: the given Asset pattern is not a well-formed
	// glob.
	ErrInvalidAssetPattern = errors.New("invalid --asset value")
)

// ChooseAsset makes the Asset choice: it chooses the Asset of rel to install
// from by prefs and pattern, an Asset pattern that the user gave or that was
// derived from the Asset installed before. The zero AssetPattern is none.
//
// The candidates are the Assets that match the platform and that no exclude
// pattern names. On macOS, a universal Asset matches every architecture. On
// Linux with musl, an Asset built for glibc doesn't match the platform. A Mac
// with Apple silicon takes an Asset built for amd64 only as a last resort: when
// no other Asset matches it, and Rosetta 2 is installed. One built for the
// architecture ranks above a universal one whatever their formats, and then the
// preferred format and, on Linux, the C library decide. A candidate that ranks
// above the rest is chosen, whatever a derived pattern says.
//
// A derived pattern only settles a tie among the candidates that rank best: of
// those it matches, it takes the one of the kind it was derived from, the one
// whose own pattern, derived with rel's tag, is the same, or else the one it
// matches. When it matches several of either, they remain to choose among, and
// when it matches none, the tie stands.
//
// A given pattern stands in for the platform match, the C library and Rosetta
// 2 included, and for the exclude patterns: the candidates are the Assets it
// matches, ranked by format alone.
//
// Files getRelease cannot install, such as checksums and signatures, are never
// candidates.
//
// The user settles a tie that remains: ask returns the index of the Asset to
// take among candidates, which are best first. ChooseAsset fails with an error
// that wraps ask's, such as that of a cancelled prompt, or else with
// ErrNoMatchingAsset or ErrInvalidAssetPattern.
func ChooseAsset(rel *github.Release, prefs Prefs, pattern AssetPattern, ask func(candidates []github.Asset) (int, error)) (*Choice, error) {
	if pattern.Given {
		if err := CheckGlob(pattern.Glob); err != nil {
			return nil, fmt.Errorf("%w %q: %w", ErrInvalidAssetPattern, pattern.Glob, err)
		}
	}
	candidates, tied, rosetta := prefs.rank(rel.Assets, pattern)
	if len(candidates) == 0 {
		return nil, noMatchingAsset(rel, prefs, pattern)
	}
	byPattern := pattern.Given
	if tied > 1 && pattern.derived() {
		if settled := settleTie(candidates[:tied], rel.TagName, pattern.Glob); len(settled) > 0 {
			candidates, byPattern = settled, true
		}
	}

	choice := &Choice{Asset: candidates[0], Rosetta: rosetta}
	switch {
	case len(candidates) == 1 && byPattern:
		choice.How, choice.Pattern = PatternMatch, pattern.Glob
	case len(candidates) == 1:
		choice.How = OnlyMatch
	case tied == 1:
		choice.How = Preferred
	default:
		i, err := ask(candidates)
		if err != nil {
			return nil, fmt.Errorf("choosing asset: %w", err)
		}
		if i < 0 || i >= len(candidates) {
			return nil, fmt.Errorf("choosing asset: choice %d out of range", i)
		}
		choice.Asset, choice.How = candidates[i], Prompted
	}
	if pattern.derived() && !MatchesGlob(choice.Asset.Name, pattern.Glob) {
		choice.UnmatchedPattern = pattern.Glob
	}
	return choice, nil
}

// noMatchingAsset returns the error for a Release with no candidate: none that
// the given Asset pattern matches, or none for the platform prefs name.
func noMatchingAsset(rel *github.Release, prefs Prefs, pattern AssetPattern) error {
	wanted := prefs.platform()
	if pattern.Given {
		wanted = fmt.Sprintf("--asset %q", pattern.Glob)
	}
	available := make([]string, len(rel.Assets))
	for i, a := range rel.Assets {
		available[i] = a.Name
	}
	return fmt.Errorf("%w for %s in release %s; available: %s", ErrNoMatchingAsset, wanted, rel.TagName, strings.Join(available, ", "))
}

// rank returns those of assets to choose among by p and pattern, best first, as
// ChooseAsset describes, and how many of them tie for best. rosetta is set when
// they are built for amd64, the last resort of a Mac with Apple silicon.
func (p Prefs) rank(assets []github.Asset, pattern AssetPattern) (candidates []github.Asset, tied int, rosetta bool) {
	compare := p.byFormat
	if pattern.Given {
		candidates = matchGivenPattern(assets, pattern.Glob)
	} else {
		candidates, rosetta = p.platformCandidates(assets)
		compare = p.byPlatform
	}
	slices.SortStableFunc(candidates, func(a, b github.Asset) int { return compare(b.Name, a.Name) })
	for tied < len(candidates) && compare(candidates[tied].Name, candidates[0].Name) == 0 {
		tied++
	}
	return candidates, tied, rosetta
}

// settleTie returns those of tied, the candidates that rank best, that remain
// when the derived Asset pattern glob settles their tie: the ones of the kind
// glob was derived from, whose own pattern, derived with tag, is the same, or
// else the ones it matches. When it matches none, none remain.
func settleTie(tied []github.Asset, tag, glob string) []github.Asset {
	var matched, sameKind []github.Asset
	for _, a := range tied {
		if !MatchesGlob(a.Name, glob) {
			continue
		}
		matched = append(matched, a)
		if strings.EqualFold(DeriveAssetPattern(a.Name, tag), glob) {
			sameKind = append(sameKind, a)
		}
	}
	if len(matched) == 0 {
		slog.Debug("asset pattern matched none of the assets that tie", "pattern", glob, "tag", tag)
	}
	if len(sameKind) > 0 {
		return sameKind
	}
	return matched
}

// platformCandidates returns the assets that match the platform of p, best
// first. On Linux with musl, none is built for glibc. A Mac with Apple
// silicon that no Asset matches falls back on the Assets built for amd64,
// when Rosetta 2 is installed to run them, and then rosetta is set.
func (p Prefs) platformCandidates(assets []github.Asset) (candidates []github.Asset, rosetta bool) {
	candidates = MatchAssets(assets, p.OS, p.Arch, p.Formats, p.ExcludePatterns)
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
		return MatchAssets(assets, p.OS, "amd64", p.Formats, p.ExcludePatterns), true
	}
	return candidates, false
}

// byPlatform compares the Assets named a and b as candidates for the platform
// of p, as compareAssets does: positive when a ranks above b.
func (p Prefs) byPlatform(a, b string) int {
	return compareAssets(a, b, p.OS, p.Arch, p.Formats)
}

// byFormat compares the Assets named a and b by format alone: positive when a
// is in the more preferred format.
func (p Prefs) byFormat(a, b string) int {
	return cmp.Compare(FormatScore(a, p.Formats), FormatScore(b, p.Formats))
}

// matchGivenPattern returns the assets that the given Asset pattern glob
// matches, apart from those ShouldSkipAsset leaves out. An exclude pattern
// does not apply: the glob is what the user asked for.
func matchGivenPattern(assets []github.Asset, glob string) []github.Asset {
	var matched []github.Asset
	for _, a := range assets {
		if ShouldSkipAsset(a.Name) || !MatchesGlob(a.Name, glob) {
			continue
		}
		matched = append(matched, a)
	}
	slog.Debug("matched given asset pattern", "pattern", glob, "count", len(matched))
	return matched
}
