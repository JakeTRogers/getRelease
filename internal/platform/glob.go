package platform

import (
	"path/filepath"
	"strings"
)

// MatchesGlob reports whether name matches glob, ignoring case, as an Asset
// pattern matches an Asset's name, an exclude pattern too, and a Binary glob
// a Binary's file name. A malformed glob matches nothing.
func MatchesGlob(name, glob string) bool {
	matched, _ := filepath.Match(strings.ToLower(glob), strings.ToLower(name))
	return matched
}

// CheckGlob returns filepath.ErrBadPattern when glob is malformed.
func CheckGlob(glob string) error {
	_, err := filepath.Match(glob, "")
	return err
}
