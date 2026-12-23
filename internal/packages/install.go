package packages

import (
	"strings"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/pipeline"
	"github.com/JakeTRogers/getRelease/v2/internal/resolve"
)

// InstallOptions says how to install a repository.
type InstallOptions struct {
	// DownloadOnly downloads the Asset and stops: nothing is installed or
	// recorded, and the Outcome is Downloaded.
	DownloadOnly bool
	// InstallAs is the Install-as name for the one Binary installed; empty
	// derives each name from its Binary.
	InstallAs string
	// BinaryGlobs choose which Binaries to install without asking: those
	// whose file name in the Asset one of the globs matches, ignoring case.
	// Each glob must match at least one. Empty asks when the Asset holds
	// several Binaries.
	BinaryGlobs []string
	// AssetPattern is a glob the user gave to name the Asset to install. It
	// stands in for the platform match and becomes the Package's Asset
	// pattern, in place of the one it had. Empty keeps the Package's.
	AssetPattern string
}

// Install installs the repository ref names and records it as a Package.
// ref.Host is the repository's Host; empty means github.com.
//
// The Release is the one tagged ref.Tag. When ref names no tag it is the
// latest Release, unless the repository already has a Package with a Pin
// level: then it is the newest Release that Pin level allows. Install always
// installs, so a Package already at that Release gets it again, and the
// Outcome is Installed rather than Unchanged. A requested tag is not limited
// by the Pin level, which the Package keeps either way.
//
// The Asset is chosen as for an Upgrade, the Package's Asset pattern deciding
// when given and settling a tie when derived, unless opts gives a pattern.
func (m *Manager) Install(ref github.RepoRef, opts InstallOptions) (Outcome, error) {
	o := Outcome{Host: history.EffectiveHost(ref.Host), Owner: ref.Owner, Repo: ref.Repo, RequestedTag: ref.Tag}
	pkg := m.packageOf(o.Host, ref.Owner, ref.Repo)
	if pkg != nil {
		o.From = pkg.Tag
	}
	m.emit(Event{Kind: EventStarted, Host: o.Host, Owner: o.Owner, Repo: o.Repo, From: o.From, RequestedTag: o.RequestedTag})
	err := m.install(&o, ref, pkg, opts)
	return m.finish(o, err)
}

// InstallAll installs each repository refs names, in turn and with the same
// opts, and returns one Outcome for each. A repository that fails does not
// stop the others. When the user cancels a prompt it stops, returning the
// Outcomes so far with the error.
func (m *Manager) InstallAll(refs []github.RepoRef, opts InstallOptions) ([]Outcome, error) {
	return each(refs, func(ref github.RepoRef) (Outcome, error) { return m.Install(ref, opts) })
}

// install does the work of Install, filling in o as it goes. pkg is the
// Package that ref's repository has in History, or nil when it has none.
func (m *Manager) install(o *Outcome, ref github.RepoRef, pkg *history.Package, opts InstallOptions) error {
	client, resolver, err := m.source(ref.Host)
	if err != nil {
		return err
	}
	var resolution resolve.Resolution
	switch {
	case ref.Tag != "":
		resolution, err = resolver.Tag(ref.Host, ref.Owner, ref.Repo, ref.Tag)
	case pkg != nil && pkg.PinLevel != history.PinNone:
		resolution, err = m.withinPin(resolver, *pkg)
	default:
		resolution, err = resolver.Latest(ref.Host, ref.Owner, ref.Repo)
	}
	if err != nil {
		return err
	}
	o.Owner, o.Repo = canonicalRepoName(ref.Owner, ref.Repo, resolution.Release)
	m.reportRelease(o, resolution)

	req := pipeline.Request{
		Client:       client,
		Host:         ref.Host,
		Owner:        o.Owner,
		Repo:         o.Repo,
		Release:      resolution.Release,
		OS:           m.os,
		Arch:         m.arch,
		Package:      pkg,
		InstallAs:    opts.InstallAs,
		BinaryGlobs:  opts.BinaryGlobs,
		AssetPattern: opts.AssetPattern,
	}
	o.Kind = Installed
	if opts.DownloadOnly {
		req.Until, o.Kind = pipeline.Downloaded, Downloaded
	}
	return m.run(o, req)
}

// withinPin resolves the Release that an Install naming no tag puts over pkg,
// which has a Pin level: the newest one the Pin level allows. An Install
// always installs, so when that is the Release pkg is at, it is that Release
// again, which like any Release must pass the Cooldown.
func (m *Manager) withinPin(resolver resolve.Resolver, pkg history.Package) (resolve.Resolution, error) {
	if err := m.reportPinLevel(pkg); err != nil {
		return resolve.Resolution{}, err
	}
	resolution, err := resolver.Upgrade(pkg)
	if err != nil || resolution.Unchanged == nil {
		return resolution, err
	}
	return resolver.Tag(pkg.Host, pkg.Owner, pkg.Repo, pkg.Tag)
}

// canonicalRepoName returns GitHub's spelling of owner/repo, taken from the
// Release's web URL, so History records the same name however the user
// capitalized it. The requested names are kept when the URL is missing or
// names a different repository, as after a rename redirect.
func canonicalRepoName(owner, repo string, rel *github.Release) (string, string) {
	urlOwner, urlRepo, _, err := github.ParseRepoURL(rel.HTMLURL)
	if err != nil || !strings.EqualFold(urlOwner, owner) || !strings.EqualFold(urlRepo, repo) {
		return owner, repo
	}
	return urlOwner, urlRepo
}
