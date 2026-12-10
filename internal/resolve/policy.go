package resolve

import (
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/JakeTRogers/getRelease/internal/github"
)

// policy is the Cooldown to enforce for one repository owner on one Host.
type policy struct {
	days int
	// trustEntry is the trustedOwners entry that would exempt the owner, or
	// empty when the Host cannot be verified.
	trustEntry string
	now        func() time.Time
}

// policyFor returns the Cooldown for a repository owned by owner on host
// (empty means github.com), disabled when that owner is trusted on that Host.
func (r Resolver) policyFor(host, owner string) policy {
	p := policy{days: r.settings.Days, now: r.settings.clock()}
	normalized, err := github.NormalizeHost(host)
	if err != nil {
		// Failing closed is safe: enforcing the Cooldown can only delay an
		// install, never exempt an owner whose Host cannot be verified.
		slog.Warn("cannot verify host for trusted owner check; enforcing cooldown", "host", host, "owner", owner, "err", err)
		return p
	}
	repoOwner := TrustedOwner{Host: normalized, Owner: owner}
	for _, trusted := range r.settings.TrustedOwners {
		if trusted.matches(repoOwner) {
			slog.Debug("cooldown skipped for trusted owner", "host", normalized, "owner", owner)
			p.days = 0
			return p
		}
	}
	p.trustEntry = repoOwner.String()
	return p
}

// NewSettings builds the Cooldown settings from the configured days and
// trustedOwners entries, with override (the --cooldown flag, when set) taking
// precedence over the configured days. Negative days are clamped to 0. A
// malformed trustedOwners entry is skipped with a warning, so a config file
// written before entries were validated keeps working.
func NewSettings(configDays int, trustedOwners []string, override *int) Settings {
	settings := Settings{Days: configDays, Now: time.Now}
	source := "config"
	if override != nil {
		settings.Days = *override
		source = "flag"
	}
	if settings.Days < 0 {
		slog.Warn("negative cooldown clamped to 0", "value", settings.Days, "source", source)
		settings.Days = 0
	}
	for _, entry := range trustedOwners {
		trusted, err := ParseTrustedOwner(entry)
		if err != nil {
			slog.Warn("ignoring invalid trustedOwners entry", "entry", entry, "err", err)
			continue
		}
		settings.TrustedOwners = append(settings.TrustedOwners, trusted)
	}
	return settings
}

// clock returns Now, defaulting to the system clock.
func (s Settings) clock() func() time.Time {
	if s.Now == nil {
		return time.Now
	}
	return s.Now
}

func (p policy) enabled() bool {
	return p.days > 0
}

// eligible reports whether t is old enough to pass the Cooldown. A zero
// time never is: its age cannot be verified.
func (p policy) eligible(t time.Time) bool {
	if t.IsZero() {
		return false
	}
	cutoff := p.now().Add(-time.Duration(p.days) * 24 * time.Hour)
	return !t.After(cutoff)
}

// ageDays returns the whole days elapsed since t, clamped to >= 0.
func (p policy) ageDays(t time.Time) int {
	return max(int(p.now().Sub(t).Hours()/24), 0)
}

// skipped describes rel as the too-young Release a Fallback release replaced.
func (p policy) skipped(rel *github.Release) *Skipped {
	return &Skipped{Tag: rel.TagName, AgeDays: p.ageDays(rel.PublishedAt), CooldownDays: p.days}
}

// checkRelease fails when rel is inside the Cooldown.
func (p policy) checkRelease(rel *github.Release) error {
	if !p.enabled() || p.eligible(rel.PublishedAt) {
		return nil
	}
	if rel.PublishedAt.IsZero() {
		return fmt.Errorf("release %s has no published date; cannot verify the %d-day cooldown (use --cooldown 0 to override)", rel.TagName, p.days)
	}
	trustHint := "the owner"
	if p.trustEntry != "" {
		trustHint = strconv.Quote(p.trustEntry)
	}
	return fmt.Errorf("release %s is %d day(s) old; cooldown is %d days (use --cooldown 0 to override, or add %s to trustedOwners)", rel.TagName, p.ageDays(rel.PublishedAt), p.days, trustHint)
}
