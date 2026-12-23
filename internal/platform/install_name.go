package platform

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

var installNameExtraKeywords = []string{
	"gnu",
	"glibc",
	"musl",
	"musleabi",
	"musleabihf",
	"gnueabi",
	"gnueabihf",
	"gnuabi64",
	"eabi",
	"eabihf",
	"msvc",
	"android",
	"static",
	"dynamic",
	"universal",
	"universal2",
	"unknown",
	"pc",
	"apple",
}

// ResolveInstallNames returns the final on-disk basenames for the selected binaries.
// It strips recognized platform suffixes when that yields a safe command name and
// falls back to the original basename when the resolved names would collide.
func ResolveInstallNames(repo, assetName, osName, arch, tag string, binaries []string) map[string]string {
	resolved := make(map[string]string, len(binaries))
	counts := make(map[string]int, len(binaries))

	for _, bin := range binaries {
		name := SuggestInstallName(repo, assetName, bin, osName, arch, tag)
		resolved[bin] = name
		counts[name]++
	}

	for _, bin := range binaries {
		if counts[resolved[bin]] > 1 {
			resolved[bin] = filepath.Base(bin)
		}
	}

	return resolved
}

// SuggestInstallName returns the preferred on-disk basename for a binary.
// The original basename is returned when no confident normalization is found.
// tag is the release tag; a trailing copy of its version is always stripped,
// so versioned names such as "shfmt_v3.10.0_linux_amd64" install as "shfmt".
func SuggestInstallName(repo, assetName, binaryName, osName, arch, tag string) string {
	originalBase := filepath.Base(binaryName)
	stem, ext := splitInstallName(originalBase)
	trimmedStem, removedPlatformSuffix := trimPlatformSuffixes(stem, osName, arch)

	withoutTagVersion, removedTagVersion := trimTagVersionSuffix(trimmedStem, tag)
	switch {
	case removedTagVersion:
		trimmedStem = withoutTagVersion
	case removedPlatformSuffix:
		trimmedStem = maybeTrimVersionSuffix(trimmedStem, repo, assetName, osName, arch)
	default:
		return originalBase
	}
	if !looksLikeCommandName(trimmedStem) {
		return originalBase
	}

	return trimmedStem + ext
}

// splitInstallName splits name into its stem and its extension, such as
// ".exe" or ".zip", or both extensions of a compressed tar archive, as in
// "tool.tar.zst".
func splitInstallName(name string) (string, string) {
	ext := filepath.Ext(name)
	// A numeric "extension" is the tail of a version, as in "tool-1.2.3".
	if strings.ContainsAny(ext, "-_") || isAllDigits(strings.TrimPrefix(ext, ".")) {
		return name, ""
	}
	stem := strings.TrimSuffix(name, ext)
	if tar := filepath.Ext(stem); strings.EqualFold(tar, ".tar") {
		return strings.TrimSuffix(stem, tar), tar + ext
	}
	return stem, ext
}

func trimPlatformSuffixes(stem, osName, arch string) (string, bool) {
	keywords := append([]string(nil), OSKeywords(osName)...)
	keywords = append(keywords, nameArchKeywords(osName, arch)...)
	keywords = append(keywords, installNameExtraKeywords...)
	slices.SortFunc(keywords, func(a, b string) int {
		return len(b) - len(a)
	})

	trimmed := stem
	removedPlatformSuffix := false
	if rest, ok := trimUniversalSuffix(stem, osName); ok {
		trimmed, removedPlatformSuffix = rest, true
	}

	for {
		var (
			nextStem string
			matched  bool
		)

		for _, keyword := range keywords {
			candidate, ok := trimDelimitedSuffix(trimmed, keyword)
			if !ok {
				continue
			}

			nextStem = candidate
			matched = true
			if isPlatformKeyword(keyword, osName, arch) {
				removedPlatformSuffix = true
			}
			break
		}

		if !matched {
			break
		}

		trimmed = strings.TrimRight(nextStem, "-_.")
		if trimmed == "" {
			break
		}
	}

	return trimmed, removedPlatformSuffix
}

// trimUniversalSuffix strips the "all" that names a universal Asset for macOS
// where the architecture goes, right after the operating system, as in
// goreleaser's tool_darwin_all. Anywhere else "all" is part of a name, as in
// git-pull-all.
func trimUniversalSuffix(stem, osName string) (string, bool) {
	if NormalizeOS(osName) != "darwin" {
		return "", false
	}
	rest, ok := trimDelimitedSuffix(stem, "all")
	if !ok {
		return "", false
	}
	for _, keyword := range OSKeywords(osName) {
		if _, ok := trimDelimitedSuffix(rest, keyword); ok {
			return rest, true
		}
	}
	return "", false
}

func trimDelimitedSuffix(stem, suffix string) (string, bool) {
	lower := strings.ToLower(stem)
	lowerSuffix := strings.ToLower(suffix)
	for _, sep := range []string{"-", "_", "."} {
		needle := sep + lowerSuffix
		if strings.HasSuffix(lower, needle) {
			return stem[:len(stem)-len(needle)], true
		}
	}
	return "", false
}

func isPlatformKeyword(keyword, osName, arch string) bool {
	for _, candidate := range OSKeywords(osName) {
		if strings.EqualFold(candidate, keyword) {
			return true
		}
	}
	for _, candidate := range nameArchKeywords(osName, arch) {
		if strings.EqualFold(candidate, keyword) {
			return true
		}
	}
	return false
}

// nameArchKeywords returns the keywords that name, at the end of a Binary's
// name, an architecture that an Asset for osName and arch may be built for:
// on a Mac with Apple silicon, amd64 too, which runs under Rosetta 2.
func nameArchKeywords(osName, arch string) []string {
	keywords := ArchKeywords(arch)
	if isAppleSilicon(osName, arch) {
		keywords = append(keywords, ArchKeywords("amd64")...)
	}
	return keywords
}

func maybeTrimVersionSuffix(stem, repo, assetName, osName, arch string) string {
	trimmed, ok := trimTrailingVersion(stem)
	if !ok || trimmed == "" {
		return stem
	}

	refs := []string{normalizeName(repo)}
	assetStem, _ := splitInstallName(filepath.Base(assetName))
	assetStem, _ = trimPlatformSuffixes(assetStem, osName, arch)
	refs = append(refs, normalizeName(assetStem))

	trimmedNorm := normalizeName(trimmed)
	for _, ref := range refs {
		if ref != "" && trimmedNorm == ref {
			return trimmed
		}
	}

	return stem
}

// trimTagVersionSuffix strips the release's own version, with an optional
// "v" prefix, from the end of stem: "shfmt_v3.10.0" with tag "v3.10.0" yields
// "shfmt". Matching the actual release version, rather than any version-like
// token, avoids renaming commands whose names merely end in digits.
func trimTagVersionSuffix(stem, tag string) (string, bool) {
	version := strings.ToLower(tagVersion(tag))
	if version == "" {
		return "", false
	}
	lower := strings.ToLower(stem)
	for _, sep := range []string{"-", "_", "."} {
		for _, prefix := range []string{"v", ""} {
			needle := sep + prefix + version
			if strings.HasSuffix(lower, needle) {
				return strings.TrimRight(stem[:len(stem)-len(needle)], "-_."), true
			}
		}
	}
	return "", false
}

// tagVersion returns tag from its first digit onward, so "v1.2.3" and
// "jq-1.7.1" yield "1.2.3" and "1.7.1". It returns "" when tag has no digit.
func tagVersion(tag string) string {
	idx := strings.IndexFunc(tag, unicode.IsDigit)
	if idx < 0 {
		return ""
	}
	return tag[idx:]
}

func trimTrailingVersion(stem string) (string, bool) {
	for _, sep := range []string{"-", "_", "."} {
		idx := strings.LastIndex(stem, sep)
		if idx <= 0 || idx == len(stem)-1 {
			continue
		}
		suffix := stem[idx+1:]
		if isVersionToken(suffix) {
			return strings.TrimRight(stem[:idx], "-_."), true
		}
	}
	return "", false
}

func isVersionToken(token string) bool {
	if token == "" {
		return false
	}

	trimmed := strings.TrimPrefix(strings.ToLower(token), "v")
	if trimmed == "" {
		return false
	}

	hasDigit := false
	for _, r := range trimmed {
		switch {
		case unicode.IsDigit(r):
			hasDigit = true
		case r == '.', r == '-', r == '+':
		case unicode.IsLetter(r):
		default:
			return false
		}
	}

	return hasDigit
}

func looksLikeCommandName(name string) bool {
	if name == "" {
		return false
	}

	hasLetterOrDigit := false
	for _, r := range name {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r):
			hasLetterOrDigit = true
		case r == '-', r == '_', r == '.':
		default:
			return false
		}
	}

	return hasLetterOrDigit
}

func normalizeName(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// ValidateInstallName checks that name is safe to use as an Install-as name:
// a single, non-empty path element without control characters, so a Binary
// can never be placed outside its directory. It returns name trimmed of
// surrounding space.
func ValidateInstallName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", errors.New("name is empty")
	}
	if trimmed == "." || trimmed == ".." {
		return "", errors.New("name must not be '.' or '..'")
	}
	if strings.Contains(trimmed, "/") || strings.Contains(trimmed, "\\") {
		return "", errors.New("name must not contain path separators")
	}
	if filepath.Base(trimmed) != trimmed {
		return "", errors.New("name must be a basename")
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) {
			return "", errors.New("name contains control characters")
		}
	}
	return trimmed, nil
}
