// Package resolve implements Release resolution: choosing which Release of a
// repository to install (the latest, a requested tag, or the newest one the
// Pin level allows) after the Cooldown has had its say, which may substitute
// a Fallback release. It also decides whether a chosen Asset passes the
// Cooldown.
package resolve

import (
	"errors"
	"fmt"
	"time"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
)

// Errors Release resolution returns, wrapped in a message that names the
// Release, Asset or Package; match them with errors.Is. A requested Release
// inside the Cooldown is a *TooYoungError instead.
var (
	// ErrNoEligibleRelease: no Release in the SearchWindow passes the
	// Cooldown, so there is no Fallback release.
	ErrNoEligibleRelease = errors.New("no eligible release")
	// ErrAssetReuploaded: the Asset changed after its Release was published,
	// and that change is inside the Cooldown.
	ErrAssetReuploaded = errors.New("re-uploaded asset")
	// ErrUnsupportedPinLevel: the Package has a Pin level Upgrade does not
	// know.
	ErrUnsupportedPinLevel = errors.New("unsupported pin level")
	// ErrInvalidPinnedTag: a Package pinned to minor or major is at a tag
	// that is not a semantic version, so the Pin level has no ceiling.
	ErrInvalidPinnedTag = errors.New("invalid pinned tag")
	// ErrInvalidTrustedOwner: a trustedOwners entry cannot be parsed.
	ErrInvalidTrustedOwner = errors.New("invalid trustedOwners entry")
)

// Client is the subset of the GitHub client Release resolution reads from.
type Client interface {
	GetLatestRelease(owner, repo string) (*github.Release, error)
	GetReleaseByTag(owner, repo, tag string) (*github.Release, error)
	ListReleases(owner, repo string, limit int) ([]github.Release, error)
}

// TrustedOwner is a GitHub owner on a specific Host whose Releases skip the
// Cooldown.
type TrustedOwner struct {
	Host  string
	Owner string
}

// Policy is the invocation-wide Cooldown: how many days a Release must age
// and which Trusted owners skip it.
type Policy struct {
	// Days is the Cooldown in days; 0 disables it.
	Days          int
	TrustedOwners []TrustedOwner
	// Now is the clock the Cooldown is measured against; nil means the
	// system clock.
	Now func() time.Time
}

// Skipped describes the too-young Release a Fallback release replaced.
type Skipped struct {
	Tag          string
	AgeDays      int
	CooldownDays int
}

// Resolution is the outcome of Release resolution.
type Resolution struct {
	// Release is the Release to install; nil when the Package is unchanged.
	Release *github.Release
	// Fallback is set when Release is a Fallback release.
	Fallback *Skipped
	// Unchanged is set, by Upgrade only, when the Package stays at its
	// current Release.
	Unchanged *Unchanged
}

// Resolver resolves Releases through a client under a Cooldown.
type Resolver struct {
	client Client
	policy Policy
}

// New returns a Resolver reading Releases from client under the Cooldown
// policy.
func New(client Client, policy Policy) Resolver {
	return Resolver{client: client, policy: policy}
}

// Latest resolves the latest Release of host/owner/repo.
func (r Resolver) Latest(host, owner, repo string) (Resolution, error) {
	p := r.policy.forOwner(host, owner)
	rel, err := r.client.GetLatestRelease(owner, repo)
	if err != nil {
		return Resolution{}, err
	}
	if !p.enabled() || p.eligible(rel.PublishedAt) {
		return Resolution{Release: rel}, nil
	}
	releases, err := r.client.ListReleases(owner, repo, SearchWindow)
	if err != nil {
		return Resolution{}, err
	}
	fallback, err := findFallback(releases, owner, repo, p)
	if err != nil {
		return Resolution{}, err
	}
	return Resolution{Release: fallback, Fallback: p.skipped(rel)}, nil
}

// Tag resolves the Release tagged tag of host/owner/repo. A requested tag
// never falls back: a Release inside the Cooldown is an error.
func (r Resolver) Tag(host, owner, repo, tag string) (Resolution, error) {
	p := r.policy.forOwner(host, owner)
	rel, err := r.client.GetReleaseByTag(owner, repo, tag)
	if err != nil {
		return Resolution{}, err
	}
	if err := p.checkRelease(rel); err != nil {
		return Resolution{}, err
	}
	return Resolution{Release: rel}, nil
}

// CheckAsset fails when asset, chosen from rel of a repository owned by owner
// on host, was modified after rel was published and that modification is
// still inside the Cooldown. It guards against an Asset re-uploaded onto an
// already eligible Release, which would otherwise bypass the Cooldown.
func (pol Policy) CheckAsset(host, owner string, rel *github.Release, asset github.Asset) error {
	p := pol.forOwner(host, owner)
	if !p.enabled() {
		return nil
	}
	assetTime := asset.UpdatedAt
	if assetTime.IsZero() {
		assetTime = asset.CreatedAt
	}
	if assetTime.IsZero() || !assetTime.After(rel.PublishedAt) || p.eligible(assetTime) {
		return nil
	}
	return fmt.Errorf("asset %s was updated %d day(s) ago, after release %s was published; a %w can indicate tampering — refusing under the %d-day cooldown (use --cooldown 0 to override)", asset.Name, p.ageDays(assetTime), rel.TagName, ErrAssetReuploaded, p.days)
}

// SearchWindow is how many of the most recent Releases are searched for a
// Fallback release or for the newest Release a Pin level allows.
const SearchWindow = 100

// findFallback returns the newest non-draft, non-prerelease Release in
// releases (ordered most-recent-first) that passes the Cooldown.
func findFallback(releases []github.Release, owner, repo string, p ownerPolicy) (*github.Release, error) {
	for i := range releases {
		rel := &releases[i]
		if rel.Draft || rel.Prerelease {
			continue
		}
		if p.eligible(rel.PublishedAt) {
			return rel, nil
		}
	}
	return nil, fmt.Errorf("%w for %s/%s: none of the %d most recent satisfies the %d-day cooldown (use --cooldown 0 to override)", ErrNoEligibleRelease, owner, repo, len(releases), p.days)
}
