// Package packages performs Installs and Upgrades. Given a repository to
// install or a Package to upgrade, a Manager finds the client for its Host,
// resolves the Release under the Cooldown and the Pin level, runs the install
// pipeline, records the Package in History and says what happened as an
// Outcome. It writes no output and reads nothing but what New is given: it
// reports each step as an Event while it happens, and returns the Outcome.
package packages

import (
	"cmp"
	"errors"
	"time"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/install"
	"github.com/JakeTRogers/getRelease/v2/internal/lookup"
	"github.com/JakeTRogers/getRelease/v2/internal/pipeline"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
	"github.com/JakeTRogers/getRelease/v2/internal/resolve"
	"github.com/JakeTRogers/getRelease/v2/internal/selector"
)

// Client is the GitHub client for one Host: it reads a repository's Releases
// and downloads their Assets.
type Client interface {
	GetLatestRelease(owner, repo string) (*github.Release, error)
	GetReleaseByTag(owner, repo, tag string) (*github.Release, error)
	ListReleases(owner, repo string, limit int) ([]github.Release, error)
	DownloadAsset(asset github.Asset, destPath string) (int64, error)
}

// Prompts asks the user to decide what a Manager cannot: the questions of the
// install pipeline, which Asset to download among equally good matches and
// which Binaries of an Install's Asset to install. A prompt the user cancels
// returns an error wrapping selector.ErrCancelled, which ends the run.
type Prompts interface {
	pipeline.Chooser
}

// Config holds the configured values a Manager works from.
type Config struct {
	// DownloadDir holds one work directory per download.
	DownloadDir string
	// InstallDir is the Install directory new Binaries are installed into.
	InstallDir string
	// OS and Arch override the platform an Install's Asset must match, under
	// Go's names for them; empty means the running platform. An Upgrade keeps
	// its Package's platform.
	OS   string
	Arch string
	// Formats are the archive formats to prefer, most preferred first.
	Formats []string
	// ExcludePatterns are glob patterns of Asset names never to choose, unless
	// the user gives an Asset pattern that names one.
	ExcludePatterns []string
	// KeepDownloads keeps each download after its Binaries are installed.
	KeepDownloads bool
	// AutoExtract extracts the archive of a download-only Install.
	AutoExtract bool
	// Cooldown is the Cooldown in days; 0 disables it.
	Cooldown int
	// TrustedOwners are the Trusted owners.
	TrustedOwners []resolve.TrustedOwner
}

// Deps is everything a Manager works with.
type Deps struct {
	// Client returns the client for a Host; empty means github.com.
	Client func(host string) (Client, error)
	// Prompts asks the user.
	Prompts Prompts
	// Installer puts one Binary file on disk.
	Installer install.Installer
	// Path is the PATH that the Binaries put on disk are looked up on.
	Path lookup.Path
	// Libc is the C library that the Binaries put on disk run with. On Linux
	// with musl, neither an Install nor an Upgrade chooses an Asset built for
	// glibc.
	Libc platform.Libc
	// Rosetta is set when Rosetta 2 is installed. A Mac with Apple silicon
	// then takes an Asset built for amd64 when no other Asset matches it.
	Rosetta bool
	// History is the opened History the Manager reads Packages from and
	// records them in.
	History *history.History
	// Now is the one clock: it measures the Cooldown and names each work
	// directory. Open History with the same clock, which stamps what it
	// records. Nil means the system clock.
	Now func() time.Time
	// Config holds the configured values.
	Config Config
	// Events, when set, is told about each Event as it happens, so a caller
	// can show what led up to a prompt, a long download or an install
	// command that asks for a password.
	Events func(Event)
}

// Manager installs and upgrades Packages. Each of its methods reports what
// it did as an Outcome, a failure included: an Outcome of Kind Failed holds
// the error. The error a method returns is the one thing that is not an
// Outcome, a prompt the user cancelled (selector.ErrCancelled), which ends
// the run.
type Manager struct {
	client   func(host string) (Client, error)
	history  *history.History
	policy   resolve.Policy
	pipeline pipeline.Pipeline
	path     lookup.Path
	events   func(Event)
	os       string
	arch     string
}

// New returns a Manager working with d.
func New(d Deps) *Manager {
	m := &Manager{
		client:  d.Client,
		history: d.History,
		// The one Cooldown policy: Release resolution checks the Release with
		// it and the install pipeline the Asset chosen from that Release.
		policy: resolve.NewPolicy(d.Config.Cooldown, d.Config.TrustedOwners, d.Now),
		path:   d.Path,
		events: d.Events,
	}
	m.os, m.arch = installPlatform(d.Config)
	m.pipeline = pipeline.Pipeline{
		Installer:       d.Installer,
		Chooser:         d.Prompts,
		History:         d.History,
		Cooldown:        m.policy,
		Now:             d.Now,
		DownloadDir:     d.Config.DownloadDir,
		InstallDir:      d.Config.InstallDir,
		Formats:         d.Config.Formats,
		ExcludePatterns: d.Config.ExcludePatterns,
		Libc:            d.Libc,
		Rosetta:         d.Rosetta,
		KeepDownloads:   d.Config.KeepDownloads,
		AutoExtract:     d.Config.AutoExtract,
		Progress: func(s pipeline.Step) {
			if e, ok := stepEvent(s); ok {
				m.emit(e)
			}
		},
	}
	return m
}

// installPlatform returns the OS and architecture an Install's Asset must
// match: the configured overrides, or the running platform.
func installPlatform(cfg Config) (osName, arch string) {
	detected := platform.Detect()
	return cmp.Or(cfg.OS, detected.OS), cmp.Or(cfg.Arch, detected.Arch)
}

// source returns the client for host, and Release resolution through it under
// the one Cooldown policy. It is the one place a Host's client is looked up.
func (m *Manager) source(host string) (Client, resolve.Resolver, error) {
	client, err := m.client(host)
	if err != nil {
		return nil, resolve.Resolver{}, err
	}
	return client, resolve.New(client, m.policy), nil
}

// packageOf returns the Package that owner/repo on host has in History, or
// nil when it has none.
func (m *Manager) packageOf(host, owner, repo string) *history.Package {
	pkg, err := m.history.Resolve(history.Target{Host: host, Owner: owner, Repo: repo})
	if err != nil {
		return nil
	}
	return &pkg
}

// reportRelease notes in o the Release that Release resolution chose, and
// reports it.
func (m *Manager) reportRelease(o *Outcome, resolution resolve.Resolution) {
	o.Release = resolution.Release
	if s := resolution.Fallback; s != nil {
		skipped := Skipped(*s)
		o.Skipped = &skipped
	}
	m.emit(Event{Kind: EventRelease, Host: o.Host, Owner: o.Owner, Repo: o.Repo, Release: o.Release, RequestedTag: o.RequestedTag, Skipped: o.Skipped})
}

// run runs the install pipeline for req and notes in o what it did, including
// what a failed run left on disk.
func (m *Manager) run(o *Outcome, req pipeline.Request) error {
	result, err := m.pipeline.Run(req)
	if result.AssetChoice != 0 {
		o.Asset, o.Rosetta, o.UnmatchedPattern = &result.Asset, result.Rosetta, result.UnmatchedPattern
	}
	o.DownloadPath, o.DownloadSize = result.DownloadPath, result.DownloadSize
	o.ExtractDir, o.DownloadRemoved = result.ExtractDir, result.DownloadRemoved
	o.Binaries = result.Binaries
	if err == nil && req.Until == pipeline.Installed {
		// Recording read History again, so the Package it replaced accounts
		// for any run that changed it after this one read History.
		o.From = ""
		if prev := result.Recorded.Previous; prev != nil {
			o.From = prev.Tag
		}
		o.Untracked = result.Recorded.Untracked
		installPaths := make([]string, len(o.Binaries))
		for i, bin := range o.Binaries {
			installPaths[i] = bin.InstallPath
		}
		o.Lookup = m.path.Check(installPaths)
	}
	return err
}

// finish ends an Install or Upgrade that stopped with err, and returns what
// the caller gets: o, as a failure when err is set, or the error alone when
// the user cancelled a prompt.
func (m *Manager) finish(o Outcome, err error) (Outcome, error) {
	if errors.Is(err, selector.ErrCancelled) {
		return Outcome{}, err
	}
	if err != nil {
		o.Kind, o.Err = Failed, err
	}
	m.emit(Event{Kind: EventFinished, Outcome: o})
	return o, nil
}

// each does do to each of items in turn, and returns one Outcome for each. One
// that fails does not stop the others, since do returns its failure as an
// Outcome. A prompt the user cancels stops it, and it returns the Outcomes so
// far with the error.
func each[T any](items []T, do func(T) (Outcome, error)) ([]Outcome, error) {
	outcomes := make([]Outcome, 0, len(items))
	for _, item := range items {
		o, err := do(item)
		if err != nil {
			return outcomes, err
		}
		outcomes = append(outcomes, o)
	}
	return outcomes, nil
}

// emit reports e, if anyone is listening.
func (m *Manager) emit(e Event) {
	if m.events != nil {
		m.events(e)
	}
}
