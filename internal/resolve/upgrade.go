package resolve

import (
	"fmt"
	"log/slog"

	"github.com/JakeTRogers/getRelease/internal/github"
	"github.com/JakeTRogers/getRelease/internal/history"
	"github.com/JakeTRogers/getRelease/internal/semver"
)

// Reason says why an upgrade leaves a Package at its current Release.
type Reason int

const (
	// AlreadyLatest: the Package is at the latest Release.
	AlreadyLatest Reason = iota + 1
	// NewerThanLatest: the installed Release is newer than the latest one,
	// e.g. a prerelease installed by tag; upgrading would downgrade it.
	NewerThanLatest
	// NewestEligible: the latest Release is inside the Cooldown and the
	// Package is already at the newest Release that passes it.
	NewestEligible
	// Pinned: the Package's Pin level is patch, locking it to its Release.
	Pinned
	// NoNewerAllowed: no newer Release the Pin level allows passes the
	// Cooldown.
	NoNewerAllowed
)

// Unchanged explains why an upgrade leaves a Package where it is.
type Unchanged struct {
	Reason Reason
	// Latest is the latest Release's tag, for AlreadyLatest, NewerThanLatest
	// and NewestEligible.
	Latest string
	// CooldownDays is the Cooldown that kept a newer Release out.
	CooldownDays int
	// BlockedByCooldown counts the Releases the Cooldown kept out: for
	// NewestEligible, those published after the current one; for
	// NoNewerAllowed, the newer ones the Pin level allows.
	BlockedByCooldown int
}

// Upgrade resolves the Release to upgrade pkg to, honouring its Pin level.
// The result's Unchanged is set when pkg should stay at its current Release.
func (r Resolver) Upgrade(pkg history.Package) (Resolution, error) {
	switch pkg.PinLevel {
	case history.PinNone:
		return r.upgradeUnpinned(pkg)
	case history.PinPatch:
		return unchanged(Unchanged{Reason: Pinned}), nil
	case history.PinMinor, history.PinMajor:
		return r.upgradeWithinPin(pkg)
	default:
		return Resolution{}, fmt.Errorf("%w %q for %s/%s", ErrUnsupportedPinLevel, pkg.PinLevel, pkg.Owner, pkg.Repo)
	}
}

func (r Resolver) upgradeUnpinned(pkg history.Package) (Resolution, error) {
	p := r.policy.forOwner(pkg.Host, pkg.Owner)
	latest, err := r.client.GetLatestRelease(pkg.Owner, pkg.Repo)
	if err != nil {
		return Resolution{}, err
	}
	if latest.TagName == pkg.Tag {
		return unchanged(Unchanged{Reason: AlreadyLatest, Latest: latest.TagName}), nil
	}
	if c, ok := semver.CompareTags(latest.TagName, pkg.Tag); ok && c < 0 {
		return unchanged(Unchanged{Reason: NewerThanLatest, Latest: latest.TagName}), nil
	}
	if !p.enabled() || p.eligible(latest.PublishedAt) {
		return Resolution{Release: latest}, nil
	}

	releases, err := r.client.ListReleases(pkg.Owner, pkg.Repo, SearchWindow)
	if err != nil {
		return Resolution{}, err
	}
	fallback, err := findFallback(releases, pkg.Owner, pkg.Repo, p)
	if err != nil {
		return Resolution{}, err
	}
	if !isNewer(releases, fallback, pkg.Tag) {
		return unchanged(Unchanged{Reason: NewestEligible, Latest: latest.TagName, CooldownDays: p.days, BlockedByCooldown: blockedBefore(releases, fallback, pkg.Tag)}), nil
	}
	return Resolution{Release: fallback, Fallback: p.skipped(latest)}, nil
}

// upgradeWithinPin resolves the newest Release that passes the Cooldown and
// stays within pkg's minor or major Pin level.
func (r Resolver) upgradeWithinPin(pkg history.Package) (Resolution, error) {
	current, err := semver.Parse(pkg.Tag)
	if err != nil {
		return Resolution{}, fmt.Errorf("%w %q for %s/%s: %w", ErrInvalidPinnedTag, pkg.Tag, pkg.Owner, pkg.Repo, err)
	}
	p := r.policy.forOwner(pkg.Host, pkg.Owner)
	releases, err := r.client.ListReleases(pkg.Owner, pkg.Repo, SearchWindow)
	if err != nil {
		return Resolution{}, err
	}

	var best *github.Release
	var bestVersion semver.Version
	blocked := 0
	for i := range releases {
		rel := &releases[i]
		if rel.TagName == pkg.Tag || rel.Draft || rel.Prerelease {
			continue
		}
		version, err := semver.Parse(rel.TagName)
		if err != nil {
			slog.Debug("skipping non-semver release tag", "owner", pkg.Owner, "repo", pkg.Repo, "tag", rel.TagName, "err", err)
			continue
		}
		if version.Compare(current) <= 0 || !pinAllows(pkg.PinLevel, current, version) {
			continue
		}
		// Only a Release the Pin level would take counts as kept out by
		// the Cooldown.
		if p.enabled() && !p.eligible(rel.PublishedAt) {
			slog.Debug("skipping release inside cooldown", "owner", pkg.Owner, "repo", pkg.Repo, "tag", rel.TagName, "cooldownDays", p.days)
			blocked++
			continue
		}
		if best == nil || version.Compare(bestVersion) > 0 {
			best, bestVersion = rel, version
		}
	}

	if best != nil {
		return Resolution{Release: best}, nil
	}
	u := Unchanged{Reason: NoNewerAllowed, BlockedByCooldown: blocked}
	if blocked > 0 {
		u.CooldownDays = p.days
	}
	return unchanged(u), nil
}

// blockedBefore counts the Releases in releases (ordered most-recent-first)
// published after both fallback and currentTag. findFallback returns the
// first Release that passes the Cooldown, so each of them is inside it.
// Drafts and prereleases are never candidates, so they are not counted.
func blockedBefore(releases []github.Release, fallback *github.Release, currentTag string) int {
	blocked := 0
	for _, rel := range releases {
		if rel.TagName == fallback.TagName || rel.TagName == currentTag {
			break
		}
		if !rel.Draft && !rel.Prerelease {
			blocked++
		}
	}
	return blocked
}

// pinAllows reports whether level lets a Package at current move to version.
func pinAllows(level history.PinLevel, current, version semver.Version) bool {
	switch level {
	case history.PinMinor:
		return version.SameMinor(current)
	case history.PinMajor:
		return version.SameMajor(current)
	default:
		return false
	}
}

func unchanged(u Unchanged) Resolution {
	return Resolution{Unchanged: &u}
}

// isNewer reports whether candidate is an actual upgrade over currentTag, so
// a Fallback release never downgrades. Semver tags, including prereleases,
// compare by precedence; otherwise the publish order of releases (most
// recent first) decides.
func isNewer(releases []github.Release, candidate *github.Release, currentTag string) bool {
	if candidate.TagName == currentTag {
		return false
	}
	if c, ok := semver.CompareTags(candidate.TagName, currentTag); ok {
		return c > 0
	}
	for i := range releases {
		switch releases[i].TagName {
		case currentTag:
			return false
		case candidate.TagName:
			return true
		}
	}
	// The current tag is not among the recent Releases; assume the
	// candidate supersedes it.
	return true
}
