package history

import (
	"fmt"

	"github.com/JakeTRogers/getRelease/v2/internal/semver"
)

// PinLevel is how far upgrades of a Package may move from its current Release.
type PinLevel string

const (
	// PinNone means upgrades track the latest release.
	PinNone PinLevel = ""
	// PinPatch locks upgrades to the current exact release.
	PinPatch PinLevel = "patch"
	// PinMinor allows patch updates within the current minor release.
	PinMinor PinLevel = "minor"
	// PinMajor allows minor and patch updates within the current major release.
	PinMajor PinLevel = "major"
)

// pinLevels is the one description of what each Pin level allows, from the
// level that allows least. summary says it for a Package at any Release, and
// within for a Package at the Release tagged tag; allows decides it for one
// newer version.
var pinLevels = []struct {
	level   PinLevel
	summary string
	// semver reports that the level measures its range from a semantic
	// version, so the tag must be one: within and allows are given it as
	// from.
	semver bool
	within func(tag string, from semver.Version) string
	allows func(from, newer semver.Version) bool
}{
	{
		level:   PinPatch,
		summary: "lock to the current exact release",
		within:  func(tag string, _ semver.Version) string { return "locked to " + tag },
		allows:  func(_, _ semver.Version) bool { return false },
	},
	{
		level:   PinMinor,
		summary: "allow patch updates within the current minor",
		semver:  true,
		within: func(_ string, from semver.Version) string {
			return fmt.Sprintf("within v%d.%d.x", from.Major, from.Minor)
		},
		allows: semver.Version.SameMinor,
	},
	{
		level:   PinMajor,
		summary: "allow minor and patch updates within the current major",
		semver:  true,
		within:  func(_ string, from semver.Version) string { return fmt.Sprintf("within v%d.x", from.Major) },
		allows:  semver.Version.SameMajor,
	},
}

// PinLevels returns the Pin levels a Package can be pinned at, from the one
// that allows least.
func PinLevels() []PinLevel {
	levels := make([]PinLevel, len(pinLevels))
	for i, described := range pinLevels {
		levels[i] = described.level
	}
	return levels
}

// Summary says what l allows a Package at any Release, as Range says it for
// a Package at one tag: "allow patch updates within the current minor".
func (l PinLevel) Summary() string {
	for _, described := range pinLevels {
		if described.level == l {
			return described.summary
		}
	}
	return ""
}

// PinRange is the Releases a Pin level lets a Package move to from the
// Release it is at. Range makes one; the zero PinRange is any Release, which
// is what no Pin level allows.
type PinRange struct {
	level PinLevel
	// tag is the tag of the Release the Package is at, and from that tag as
	// a semantic version, when the Pin level measures from one.
	tag  string
	from semver.Version
}

// Range returns the Releases l lets a Package at tag move to. It is the one
// check that a minor or major Pin level has a semantic version to measure
// from; a patch Pin level accepts any tag.
func (l PinLevel) Range(tag string) (PinRange, error) {
	if l == PinNone {
		return PinRange{}, nil
	}
	for _, described := range pinLevels {
		if described.level != l {
			continue
		}
		r := PinRange{level: l, tag: tag}
		if described.semver {
			var err error
			if r.from, err = semver.Parse(tag); err != nil {
				return PinRange{}, fmt.Errorf("current tag %q is not valid semver and cannot be pinned to %s: %w", tag, l, err)
			}
		}
		return r, nil
	}
	return PinRange{}, fmt.Errorf("invalid pin level %q", l)
}

// String describes the range as a phrase that follows the Pin level's name:
// "locked to v1.4.2", "within v1.4.x" or "within v1.x".
func (r PinRange) String() string {
	for _, described := range pinLevels {
		if described.level == r.level {
			return described.within(r.tag, r.from)
		}
	}
	return "any release"
}

// Allows reports whether the range holds version, so that the Package may
// move to a Release tagged with it: a newer version on the same minor or
// major line, for a minor or major Pin level.
func (r PinRange) Allows(version semver.Version) bool {
	for _, described := range pinLevels {
		if described.level == r.level {
			return version.Compare(r.from) > 0 && described.allows(r.from, version)
		}
	}
	return true
}

func isValidPinLevel(p PinLevel) bool {
	switch p {
	case PinNone, PinPatch, PinMinor, PinMajor:
		return true
	default:
		return false
	}
}
