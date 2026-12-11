package history

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/JakeTRogers/getRelease/internal/github"
	"github.com/JakeTRogers/getRelease/internal/semver"
)

// EffectiveHost returns the Host the Package comes from: github.com for the
// empty Host, otherwise the Host in its normalized spelling.
func (p Package) EffectiveHost() string {
	host, err := github.NormalizeHost(p.Host)
	if err != nil {
		return strings.ToLower(strings.TrimSpace(p.Host))
	}
	return host
}

// Label names the Package for people: owner/repo, prefixed with its Host
// when that is not github.com.
func (p Package) Label() string {
	if host := p.EffectiveHost(); host != github.DefaultHost {
		return host + "/" + p.Owner + "/" + p.Repo
	}
	return p.Owner + "/" + p.Repo
}

// BinaryNames returns the display name of each of the Package's Binaries,
// deduplicated and sorted ignoring case.
func (p Package) BinaryNames() []string {
	var names []string
	for _, b := range p.Binaries {
		if name := b.DisplayName(); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.SortStableFunc(names, func(a, b string) int {
		if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	return names
}

// Installed reports whether any of the Package's Binaries is still on disk.
func (p Package) Installed() bool {
	return slices.ContainsFunc(p.Binaries, Binary.Installed)
}

// is reports whether p is the Package owner/repo on host. GitHub compares
// owner and repository names ignoring case; an empty host means github.com.
func (p Package) is(host, owner, repo string) bool {
	return strings.EqualFold(p.EffectiveHost(), Package{Host: host}.EffectiveHost()) && p.isRepo(owner, repo)
}

// isRepo reports whether p is owner/repo on any Host.
func (p Package) isRepo(owner, repo string) bool {
	return strings.EqualFold(p.Owner, owner) && strings.EqualFold(p.Repo, repo)
}

// clone returns a copy of p that shares no memory with it.
func (p Package) clone() Package {
	p.Binaries = slices.Clone(p.Binaries)
	return p
}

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
// within for a Package at the Release tagged tag.
var pinLevels = []struct {
	level   PinLevel
	summary string
	// semver reports that the level measures its range from a semantic
	// version, so the tag must be one: within is given it as from.
	semver bool
	within func(tag string, from semver.Version) string
}{
	{
		level:   PinPatch,
		summary: "lock to the current exact release",
		within:  func(tag string, _ semver.Version) string { return "locked to " + tag },
	},
	{
		level:   PinMinor,
		summary: "allow patch updates within the current minor",
		semver:  true,
		within: func(_ string, from semver.Version) string {
			return fmt.Sprintf("within v%d.%d.x", from.Major, from.Minor)
		},
	},
	{
		level:   PinMajor,
		summary: "allow minor and patch updates within the current major",
		semver:  true,
		within:  func(_ string, from semver.Version) string { return fmt.Sprintf("within v%d.x", from.Major) },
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

// Range describes the Releases l lets a Package at tag move to, as a phrase
// that follows the Pin level's name: "locked to v1.4.2", "within v1.4.x" or
// "within v1.x". It is the one check that a minor or major Pin level has a
// semantic version to measure from; a patch Pin level accepts any tag.
func (l PinLevel) Range(tag string) (string, error) {
	if l == PinNone {
		return "any release", nil
	}
	for _, described := range pinLevels {
		if described.level != l {
			continue
		}
		var from semver.Version
		if described.semver {
			var err error
			if from, err = semver.Parse(tag); err != nil {
				return "", fmt.Errorf("current tag %q is not valid semver and cannot be pinned to %s: %w", tag, l, err)
			}
		}
		return described.within(tag, from), nil
	}
	return "", fmt.Errorf("invalid pin level %q", l)
}

// Package is one installed GitHub repository as recorded in History,
// identified by its Host plus owner/repo.
type Package struct {
	ID    string `json:"id"`
	Owner string `json:"owner"`
	Repo  string `json:"repo"`
	// Host is the GitHub host the package was installed from; empty means
	// github.com. Upgrades and reinstalls of this owner/repo target this
	// host automatically.
	Host        string    `json:"host,omitempty"`
	Tag         string    `json:"tag"`
	PinLevel    PinLevel  `json:"pinLevel,omitempty"`
	Asset       AssetInfo `json:"asset"`
	Binaries    []Binary  `json:"binaries"`
	OS          string    `json:"os"`
	Arch        string    `json:"arch"`
	InstalledAt time.Time `json:"installedAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// AssetInfo records which asset was downloaded.
type AssetInfo struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// Binary records a single installed binary from an asset.
type Binary struct {
	Name        string `json:"name"`        // original name in archive
	InstalledAs string `json:"installedAs"` // name on disk (may differ if renamed)
	InstallPath string `json:"installPath"` // absolute path where installed
}

// DisplayName returns the Binary's Install-as name, or its original name when
// no Install-as name is recorded.
func (b Binary) DisplayName() string {
	if b.InstalledAs != "" {
		return b.InstalledAs
	}
	return b.Name
}

// Installed reports whether the Binary is still on disk at its recorded
// install path. It is the one "still installed" rule.
func (b Binary) Installed() bool {
	if b.InstallPath == "" {
		return false
	}
	_, err := os.Stat(b.InstallPath)
	return err == nil
}

func isValidPinLevel(p PinLevel) bool {
	switch p {
	case PinNone, PinPatch, PinMinor, PinMajor:
		return true
	default:
		return false
	}
}

// GenerateID returns an 8-character random hex string using crypto/rand.
func GenerateID() string {
	b := make([]byte, 4) // 4 bytes -> 8 hex characters
	if _, err := rand.Read(b); err != nil {
		// fallback to time-based value if crypto/rand fails
		return fmt.Sprintf("%08x", uint32(time.Now().UnixNano()))
	}
	return hex.EncodeToString(b)
}
