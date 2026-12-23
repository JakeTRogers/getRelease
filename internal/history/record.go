package history

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
)

// EffectiveHost returns the Host the Package comes from: github.com for the
// empty Host, otherwise the Host in its normalized spelling.
func (p Package) EffectiveHost() string {
	return EffectiveHost(p.Host)
}

// EffectiveHost returns the Host that host names: github.com for the empty
// Host, otherwise the Host in its normalized spelling.
func EffectiveHost(host string) string {
	normalized, err := github.NormalizeHost(host)
	if err != nil {
		return strings.ToLower(strings.TrimSpace(host))
	}
	return normalized
}

// Label names the Package for people: owner/repo, prefixed with its Host
// when that is not github.com.
func (p Package) Label() string {
	return PackageLabel(p.Host, p.Owner, p.Repo)
}

// PackageLabel names the Package owner/repo on host as Package.Label does,
// for a repository whose Package is not at hand or not yet recorded.
func PackageLabel(host, owner, repo string) string {
	if host = EffectiveHost(host); host != github.DefaultHost {
		return host + "/" + owner + "/" + repo
	}
	return owner + "/" + repo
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

// Installed reports whether any of the Package's Binaries counts as still
// installed, as Binary.Installed says.
func (p Package) Installed() bool {
	installed, _ := p.examine()
	return installed
}

// examine reports whether any of the Package's Binaries counts as still
// installed and, when only ones that cannot be examined do, returns those. It
// looks at each Binary once, so the two always agree.
func (p Package) examine() (installed bool, unexamined []Unexamined) {
	for _, b := range p.Binaries {
		counts, err := b.examine()
		if !counts {
			continue
		}
		if err == nil {
			return true, nil
		}
		installed = true
		unexamined = append(unexamined, Unexamined{Package: p.clone(), Err: err})
	}
	return installed, unexamined
}

// is reports whether p is the Package owner/repo on host. GitHub compares
// owner and repository names ignoring case; an empty host means github.com.
func (p Package) is(host, owner, repo string) bool {
	return strings.EqualFold(p.EffectiveHost(), EffectiveHost(host)) && p.isRepo(owner, repo)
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

// Package is one installed GitHub repository as recorded in History,
// identified by its Host plus owner/repo.
type Package struct {
	ID    string `json:"id"`
	Owner string `json:"owner"`
	Repo  string `json:"repo"`
	// Host is the GitHub host the package was installed from; empty means
	// github.com. Upgrades and reinstalls of this owner/repo target this
	// host automatically.
	Host     string    `json:"host,omitempty"`
	Tag      string    `json:"tag"`
	PinLevel PinLevel  `json:"pinLevel,omitempty"`
	Asset    AssetInfo `json:"asset"`
	// AssetPattern names the kind of Asset the Package installs from. History
	// derives it for a Package recorded without one, so it is the zero
	// AssetPattern only when no Asset name is recorded either.
	AssetPattern platform.AssetPattern `json:"assetPattern,omitzero"`
	Binaries     []Binary              `json:"binaries"`
	OS           string                `json:"os"`
	Arch         string                `json:"arch"`
	InstalledAt  time.Time             `json:"installedAt"`
	UpdatedAt    time.Time             `json:"updatedAt"`
}

// AssetInfo records which asset was downloaded.
type AssetInfo struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	// Digest is the Asset's Digest as GitHub reported it at the Install;
	// empty when GitHub reported none, or for a Package recorded before
	// History kept Digests.
	Digest string `json:"digest,omitempty"`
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
