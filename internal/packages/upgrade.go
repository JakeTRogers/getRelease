package packages

import (
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/pipeline"
	"github.com/JakeTRogers/getRelease/v2/internal/resolve"
)

// UpgradeOptions says how to upgrade.
type UpgradeOptions struct {
	// DryRun stops once the Asset is chosen: nothing is downloaded, installed
	// or recorded, and a Package with a newer Release has the Outcome
	// WouldUpgrade.
	DryRun bool
}

// Upgrade upgrades pkg to the newest Release its Pin level allows, replacing
// its recorded Binaries where they are and restoring those no longer on
// disk. A Package with no newer Release to move to is left Unchanged, even
// with no Binary on disk; an Install of its repository reinstalls it.
func (m *Manager) Upgrade(pkg history.Package, opts UpgradeOptions) (Outcome, error) {
	o := m.startUpgrade(pkg)
	err := m.upgrade(&o, pkg, opts)
	return m.finish(o, err)
}

// UpgradeAll upgrades every Package in History, in recorded order, and
// returns one Outcome for each. A Package that fails does not stop the
// others. A Package with no Binary on disk is left Unchanged. When the user
// cancels a prompt it stops, returning the Outcomes so far with the error.
func (m *Manager) UpgradeAll(opts UpgradeOptions) ([]Outcome, error) {
	var outcomes []Outcome
	for _, pkg := range m.history.Packages() {
		var o Outcome
		var err error
		if pkg.Installed() {
			o, err = m.Upgrade(pkg, opts)
		} else {
			o = m.startUpgrade(pkg)
			o.Kind, o.Reason = Unchanged, NoBinaryOnDisk
			o, err = m.finish(o, nil)
		}
		if err != nil {
			return outcomes, err
		}
		outcomes = append(outcomes, o)
	}
	return outcomes, nil
}

// startUpgrade reports that the Upgrade of pkg begins and returns the
// Outcome to fill in.
func (m *Manager) startUpgrade(pkg history.Package) Outcome {
	o := Outcome{Host: pkg.EffectiveHost(), Owner: pkg.Owner, Repo: pkg.Repo, From: pkg.Tag}
	m.emit(Event{Kind: EventStarted, Host: o.Host, Owner: o.Owner, Repo: o.Repo, From: o.From})
	return o
}

// upgrade does the work of Upgrade, filling in o as it goes.
func (m *Manager) upgrade(o *Outcome, pkg history.Package, opts UpgradeOptions) error {
	if err := m.reportPinLevel(pkg); err != nil {
		return err
	}
	// The client is for the Host the Package was installed from.
	client, resolver, err := m.source(pkg.Host)
	if err != nil {
		return err
	}
	resolution, err := resolver.Upgrade(pkg)
	if err != nil {
		return err
	}
	if u := resolution.Unchanged; u != nil {
		unchanged(o, u)
		return nil
	}
	m.reportRelease(o, resolution)

	req := pipeline.Request{
		Client:  client,
		Host:    pkg.Host,
		Owner:   pkg.Owner,
		Repo:    pkg.Repo,
		Release: resolution.Release,
		OS:      pkg.OS,
		Arch:    pkg.Arch,
		Package: &pkg,
		Upgrade: &pkg,
	}
	o.Kind = Upgraded
	if opts.DryRun {
		req.Until, o.Kind = pipeline.Chosen, WouldUpgrade
	}
	return m.run(o, req)
}

// reportPinLevel reports the Pin level of pkg, when it has one, with the
// range it allows. It fails when the Pin level has no range from pkg's
// Release.
func (m *Manager) reportPinLevel(pkg history.Package) error {
	if pkg.PinLevel == history.PinNone {
		return nil
	}
	allowed, err := pkg.PinLevel.Range(pkg.Tag)
	if err != nil {
		return err
	}
	m.emit(Event{Kind: EventPinLevel, PinLevel: pkg.PinLevel, PinRange: allowed.String()})
	return nil
}

// unchanged notes in o why Release resolution left the Package where it is.
// Each of its reasons is named: one this module does not know gets no Reason
// rather than another's.
func unchanged(o *Outcome, u *resolve.Unchanged) {
	o.Kind = Unchanged
	switch u.Reason {
	case resolve.AlreadyLatest:
		o.Reason = AlreadyNewest
	case resolve.NewerThanLatest:
		o.Reason, o.Latest = WouldDowngrade, u.Latest
	case resolve.NewestEligible:
		o.Reason = BlockedByCooldown
	case resolve.Pinned:
		o.Reason = Pinned
	case resolve.NoNewerAllowed:
		o.Reason = Pinned
		if u.BlockedByCooldown > 0 {
			o.Reason = BlockedByCooldown
		}
	}
	if o.Reason == BlockedByCooldown {
		o.BlockedByCooldown, o.CooldownDays = u.BlockedByCooldown, u.CooldownDays
	}
}
