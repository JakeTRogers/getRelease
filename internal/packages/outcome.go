package packages

import (
	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/lookup"
)

// Kind is which Outcome an Install or Upgrade had.
type Kind string

const (
	// Installed: an Install put the Release's Binaries on disk and recorded
	// the Package.
	Installed Kind = "installed"
	// Upgraded: an Upgrade replaced the Package's Binaries with a newer
	// Release's.
	Upgraded Kind = "upgraded"
	// Downloaded: a download-only Install fetched the Asset and installed
	// nothing.
	Downloaded Kind = "downloaded"
	// WouldUpgrade: a dry-run Upgrade found a newer Release and changed
	// nothing.
	WouldUpgrade Kind = "would-upgrade"
	// Unchanged: an Upgrade left the Package at its Release; Reason says why.
	Unchanged Kind = "unchanged"
	// Failed: the Install or Upgrade stopped on Err.
	Failed Kind = "failed"
)

// Reason is why an Upgrade left a Package unchanged.
type Reason string

const (
	// AlreadyNewest: the Package is at the latest Release.
	AlreadyNewest Reason = "already-newest"
	// WouldDowngrade: the Package is at a Release newer than the latest one,
	// such as a prerelease installed by tag.
	WouldDowngrade Reason = "would-downgrade"
	// BlockedByCooldown: every newer Release the Package could move to is
	// inside the Cooldown.
	BlockedByCooldown Reason = "blocked-by-cooldown"
	// Pinned: the Pin level allows no newer Release: a patch Pin level, or
	// nothing newer within a minor or major one.
	Pinned Reason = "pinned"
	// NoBinaryOnDisk: none of the Package's Binaries is on disk, so upgrading
	// every Package passes it by. An Upgrade of that one Package restores it
	// only when there is a newer Release to move to; an Install of its
	// repository always reinstalls it.
	NoBinaryOnDisk Reason = "no-binary-on-disk"
)

// Skipped is the too-young Release a Fallback release replaced. It has the
// fields Release resolution describes that Release with, which converts to
// it.
type Skipped struct {
	Tag          string
	AgeDays      int
	CooldownDays int
}

// Outcome is what an Install or Upgrade did to a Package.
type Outcome struct {
	Kind Kind
	// Host, Owner and Repo name the Package, or the repository when it has
	// none. Host is never empty; Owner and Repo are in GitHub's spelling once
	// a Release is resolved.
	Host  string
	Owner string
	Repo  string
	// From is the tag of the Release the Package was at before; empty when
	// the repository had no Package. Once the Package is recorded, it is the
	// Release History replaced, which another run may have changed meanwhile.
	From string
	// Release is the Release installed, upgraded to, downloaded, or that a
	// dry run would upgrade to. It is nil when Unchanged, and when Failed
	// before Release resolution chose one.
	Release *github.Release
	// RequestedTag is the tag an Install asked for; empty when it named none.
	RequestedTag string
	// Skipped is set when Release is a Fallback release.
	Skipped *Skipped
	// Reason says why, when Unchanged.
	Reason Reason
	// Latest is the latest Release's tag, when Reason is WouldDowngrade.
	Latest string
	// BlockedByCooldown counts the Releases the Cooldown of CooldownDays kept
	// out, when Reason is BlockedByCooldown.
	BlockedByCooldown int
	CooldownDays      int
	// Err says why, when Failed.
	Err error
	// Asset is the Asset chosen from Release, or nil when none was.
	Asset *github.Asset
	// Rosetta reports that Asset is built for amd64 and runs under Rosetta 2
	// on a Mac with Apple silicon, which had no other Asset to take.
	Rosetta bool
	// UnmatchedPattern is the glob of the Package's derived Asset pattern when
	// it does not match Asset, which was chosen as for a new install; empty
	// otherwise.
	UnmatchedPattern string
	// DownloadPath is where the Asset was downloaded, DownloadSize bytes, and
	// ExtractDir where it was extracted; each is empty when that did not
	// happen. DownloadRemoved reports that the download and what was
	// extracted from it were removed once the Binaries were installed.
	DownloadPath    string
	DownloadSize    int64
	ExtractDir      string
	DownloadRemoved bool
	// Binaries are the Binaries put on disk, as recorded in History.
	Binaries []history.Binary
	// Untracked lists the install paths of Binaries a previous Install of the
	// Package left on disk that History no longer tracks.
	Untracked []string
	// Lookup is what keeps Binaries from being run by name: those that are
	// Shadowed or not on PATH. It is empty unless Kind is Installed or
	// Upgraded.
	Lookup lookup.Findings
}

// Label names the Outcome's Package for people: owner/repo, prefixed with
// its Host when that is not github.com.
func (o Outcome) Label() string {
	return history.PackageLabel(o.Host, o.Owner, o.Repo)
}
