package platform

import (
	"path/filepath"
	"strings"
)

// literalMeta maps each byte that filepath.Match gives a meaning to the
// character class that matches it literally on every operating system: a
// backslash escapes only outside Windows.
var literalMeta = map[byte]string{
	'*':  "[*]",
	'?':  "[?]",
	'[':  "[[]",
	'\\': `[\\]`,
}

// DeriveAssetPattern returns the Asset pattern derived from assetName, the
// name of an Asset of the Release tagged tag: the name with the tag's version
// replaced by a wildcard, with or without the "v" before it, as
// bat-*-x86_64-unknown-linux-gnu.tar.gz is derived from
// bat-v0.27.0-x86_64-unknown-linux-gnu.tar.gz and tag v0.27.0. The version is
// replaced wherever it stands apart from the letters and digits around it, so
// that tag v6 leaves the 6 of x86_64 alone. A name without the version is its
// own pattern. Any glob metacharacter in the name is escaped, so the pattern
// matches it literally.
func DeriveAssetPattern(assetName, tag string) string {
	version := asciiLower(tagVersion(tag))
	lower := asciiLower(assetName)
	var b strings.Builder
	for i := 0; i < len(lower); {
		if end := versionEnd(lower, i, version); end > i {
			b.WriteByte('*')
			i = end
			continue
		}
		if escaped, ok := literalMeta[assetName[i]]; ok {
			b.WriteString(escaped)
		} else {
			b.WriteByte(assetName[i])
		}
		i++
	}
	return b.String()
}

// versionEnd returns where the version that starts at i in name ends, a "v"
// before it included, or i when no version starts there. A version stands
// apart: neither the byte before it nor the one after is a letter or a digit,
// or a dot that continues a longer version. Both name and version are in
// lower case; an empty version is never found.
func versionEnd(name string, i int, version string) int {
	if version == "" || !boundary(name, i-1, i-2) {
		return i
	}
	at := i
	if name[at] == 'v' && strings.HasPrefix(name[at+1:], version) {
		at++
	}
	end := at + len(version)
	if strings.HasPrefix(name[at:], version) && boundary(name, end, end+1) {
		return end
	}
	return i
}

// boundary reports whether the byte of name at i, which may be outside it,
// sets a version apart: it is outside name, or neither a letter nor a digit,
// and not a dot with a digit at beyond, on the side away from the version.
func boundary(name string, i, beyond int) bool {
	if i < 0 || i >= len(name) {
		return true
	}
	if isAlphaNum(name[i]) {
		return false
	}
	return name[i] != '.' || beyond < 0 || beyond >= len(name) || !isDigit(name[beyond])
}

// MatchesAssetPattern reports whether the Asset named name matches the Asset
// pattern glob, ignoring case, as an exclude pattern matches. A malformed
// glob matches nothing.
func MatchesAssetPattern(name, glob string) bool {
	matched, _ := filepath.Match(strings.ToLower(glob), strings.ToLower(name))
	return matched
}

// CheckAssetPattern returns filepath.ErrBadPattern when glob is malformed.
func CheckAssetPattern(glob string) error {
	_, err := filepath.Match(glob, "")
	return err
}

// asciiLower returns s with its ASCII letters in lower case and every other
// byte as it is, so that each byte of s keeps its index.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func isDigit(b byte) bool {
	return '0' <= b && b <= '9'
}
