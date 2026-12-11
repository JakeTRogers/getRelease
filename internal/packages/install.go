package packages

import (
	"strings"

	"github.com/JakeTRogers/getRelease/internal/github"
	"github.com/JakeTRogers/getRelease/internal/pipeline"
	"github.com/JakeTRogers/getRelease/internal/resolve"
)

// InstallOptions says how to install a repository.
type InstallOptions struct {
	// DownloadOnly downloads the Asset and stops: nothing is installed or
	// recorded, and the Outcome is Downloaded.
	DownloadOnly bool
	// InstallAs is the Install-as name for the one Binary installed; empty
	// derives each name from its Binary.
	InstallAs string
}

// Install installs the repository ref names from the Release tagged ref.Tag,
// or from the latest Release when ref names no tag, and records it as a
// Package. ref.Host is the repository's Host; empty means github.com.
func (m *Manager) Install(ref github.RepoRef, opts InstallOptions) (Outcome, error) {
	o := Outcome{Host: effectiveHost(ref.Host), Owner: ref.Owner, Repo: ref.Repo, RequestedTag: ref.Tag}
	if pkg, ok := m.recorded(o.Host, ref.Owner, ref.Repo); ok {
		o.From = pkg.Tag
	}
	m.emit(Event{Kind: EventStarted, Host: o.Host, Owner: o.Owner, Repo: o.Repo, From: o.From, RequestedTag: o.RequestedTag})
	err := m.install(&o, ref, opts)
	return m.finish(o, err)
}

// install does the work of Install, filling in o as it goes.
func (m *Manager) install(o *Outcome, ref github.RepoRef, opts InstallOptions) error {
	client, resolver, err := m.source(ref.Host)
	if err != nil {
		return err
	}
	var resolution resolve.Resolution
	if ref.Tag != "" {
		resolution, err = resolver.Tag(ref.Host, ref.Owner, ref.Repo, ref.Tag)
	} else {
		resolution, err = resolver.Latest(ref.Host, ref.Owner, ref.Repo)
	}
	if err != nil {
		return err
	}
	o.Owner, o.Repo = canonicalRepoName(ref.Owner, ref.Repo, resolution.Release)
	m.resolved(o, resolution)

	req := pipeline.Request{
		Client:    client,
		Host:      ref.Host,
		Owner:     o.Owner,
		Repo:      o.Repo,
		Release:   resolution.Release,
		OS:        m.os,
		Arch:      m.arch,
		InstallAs: opts.InstallAs,
	}
	o.Kind = Installed
	if opts.DownloadOnly {
		req.Until, o.Kind = pipeline.Downloaded, Downloaded
	}
	return m.run(o, req)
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
