// Package history manages History: the persisted list of Packages getRelease
// has installed. It owns Package identity, Target resolution and every rule
// for writing History; callers say what happened and never change a Package
// themselves. Every Package it returns is a deep copy.
package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
)

// historyFile is the top-level JSON structure.
type historyFile struct {
	Version  int       `json:"version"`
	Packages []Package `json:"records"`
}

// History is the set of installed Packages read from one file.
//
// Every operation that changes History writes the file before it returns:
// there is nothing to save afterwards. It re-reads the file under a lock and
// applies its change to what it read, so concurrent runs that change
// different Packages both persist; for the same Package the last write wins.
// When the write fails the operation returns the error and this History
// value stays as it was.
type History struct {
	path     string
	packages []Package
	now      func() time.Time
	lock     lockTiming
}

// change is one operation on History, applied to the Packages read from the
// file just before they are written back.
type change func(pkgs []Package) []Package

// Option configures a History opened with Open.
type Option func(*History)

// WithClock sets the clock History stamps install times with; the default
// is the system clock.
func WithClock(now func() time.Time) Option {
	return func(h *History) { h.now = now }
}

// Open reads the History file at path. A missing file is an empty History.
// An unknown file version is an error; a malformed Package is logged and
// skipped, an invalid Pin level is cleared, and a missing Asset pattern is
// derived from the recorded Asset and tag.
func Open(path string, opts ...Option) (*History, error) {
	h := &History{path: path, now: time.Now, lock: defaultLockTiming}
	for _, opt := range opts {
		opt(h)
	}
	pkgs, err := read(path)
	if err != nil {
		return nil, err
	}
	h.packages = pkgs
	return h, nil
}

// EnsureFile writes an empty History file at path unless a file is already
// there, creating its directory when needed. An existing file is left
// untouched whatever it holds, so one that no longer parses can still be
// opened in an editor.
func EnsureFile(path string) error {
	h := &History{path: path, now: time.Now, lock: defaultLockTiming}
	return h.locked(func() error {
		_, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			return write(path, []Package{})
		}
		if err != nil {
			return fmt.Errorf("stat history file: %w", err)
		}
		return nil
	})
}

// read returns the Packages in the History file at path. A missing file has
// none.
func read(path string) ([]Package, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read history file: %w", err)
	}

	// Decode into raw messages so a malformed Package can be skipped.
	var raw struct {
		Version  int               `json:"version"`
		Packages []json.RawMessage `json:"records"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse history file: %w", err)
	}
	if raw.Version != 1 {
		return nil, fmt.Errorf("unknown history version: %d", raw.Version)
	}
	var pkgs []Package
	for i, rj := range raw.Packages {
		var p Package
		if err := json.Unmarshal(rj, &p); err != nil {
			slog.Warn("skipping malformed history record", "index", i, "err", err)
			continue
		}
		if !isValidPinLevel(p.PinLevel) {
			slog.Warn("normalizing invalid pin level in history record", "id", p.ID, "owner", p.Owner, "repo", p.Repo, "pinLevel", p.PinLevel)
			p.PinLevel = PinNone
		}
		if p.AssetPattern.Glob == "" {
			// It was recorded before History kept Asset patterns.
			p.AssetPattern = derivedPattern(p.Asset, p.Tag)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

// locked runs fn holding the lock on the History file, creating the file's
// directory first. It fails with ErrLocked when another run holds the lock
// past the timeout.
func (h *History) locked(fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(h.path), 0o755); err != nil {
		return fmt.Errorf("create history dir: %w", err)
	}
	unlock, err := h.acquireLock()
	if err != nil {
		return err
	}
	return errors.Join(fn(), unlock())
}

// commit makes change c to History and persists it. Holding the lock, it
// re-reads the file, applies c to what it read and writes the result
// atomically, so changes other runs wrote meanwhile are kept. On success
// this History holds what was written. When the change cannot be written,
// the file and this History stay as they were.
func (h *History) commit(c change) error {
	err := h.locked(func() error {
		pkgs, err := read(h.path)
		if err != nil {
			return err
		}
		pkgs = c(pkgs)
		if err := write(h.path, pkgs); err != nil {
			return err
		}
		h.packages = pkgs
		return nil
	})
	if err != nil {
		return fmt.Errorf("saving history: %w", err)
	}
	return nil
}

// write writes pkgs as the History file at path. It writes a temporary file
// and renames it into place, so a failed write leaves the previous file
// intact.
func write(path string, pkgs []Package) error {
	dir := filepath.Dir(path)
	data, err := json.MarshalIndent(historyFile{Version: 1, Packages: pkgs}, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal history: %w", err)
	}

	tmpf, err := os.CreateTemp(dir, "history-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp history file: %w", err)
	}
	tmpPath := tmpf.Name()
	if _, err := tmpf.Write(data); err != nil {
		return fmt.Errorf("write temp history file: %w", errors.Join(err, tmpf.Close(), os.Remove(tmpPath)))
	}
	if err := tmpf.Close(); err != nil {
		return fmt.Errorf("close temp history file: %w", errors.Join(err, os.Remove(tmpPath)))
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename history file into place: %w", errors.Join(err, os.Remove(tmpPath)))
	}
	return nil
}

// Packages returns every Package in History, in recorded order.
func (h *History) Packages() []Package {
	out := make([]Package, len(h.packages))
	for i, p := range h.packages {
		out[i] = p.clone()
	}
	return out
}

// Install describes one install or upgrade of a Package.
type Install struct {
	// Host is the Package's Host; empty means github.com.
	Host  string
	Owner string
	Repo  string
	Tag   string
	Asset AssetInfo
	// GivenPattern is the Asset pattern the user gave for this install, as a
	// glob; empty when they gave none.
	GivenPattern string
	// Binaries are the Binaries this install put on disk. They replace the
	// ones recorded before.
	Binaries []Binary
	OS       string
	Arch     string
}

// Recorded is what RecordInstall returns. It describes what RecordInstall
// wrote, so it accounts for what other runs changed since this History was
// read.
type Recorded struct {
	// Package is the Package as now recorded.
	Package Package
	// Previous is the Package this install replaced in the History file, or
	// nil when the file did not have it.
	Previous *Package
	// Untracked lists the install paths of previously recorded Binaries
	// that are still installed but were not replaced by this install, so
	// History no longer tracks them.
	Untracked []string
}

// RecordInstall records that in was installed. A Package already in History
// keeps its ID, InstalledAt and Pin level and takes everything else from in,
// including the spelling of its owner and repo. Its Asset pattern is the one
// the user gave for in, or else the given one the Package already had, or else
// the one derived from the Asset. github.com is stored as the empty Host.
func (h *History) RecordInstall(in Install) (Recorded, error) {
	host, err := storedHost(in.Host)
	if err != nil {
		return Recorded{}, err
	}
	now := h.now()
	pattern := derivedPattern(in.Asset, in.Tag)
	if in.GivenPattern != "" {
		pattern = platform.AssetPattern{Glob: in.GivenPattern, Given: true}
	}
	p := Package{
		ID:           GenerateID(),
		Owner:        in.Owner,
		Repo:         in.Repo,
		Host:         host,
		Tag:          in.Tag,
		Asset:        in.Asset,
		AssetPattern: pattern,
		Binaries:     slices.Clone(in.Binaries),
		OS:           in.OS,
		Arch:         in.Arch,
		InstalledAt:  now,
		UpdatedAt:    now,
	}

	var previous *Package
	err = h.commit(func(pkgs []Package) []Package {
		if i := index(pkgs, host, in.Owner, in.Repo); i >= 0 {
			prev := pkgs[i].clone()
			previous = &prev
		}
		return upsert(pkgs, p)
	})
	if err != nil {
		return Recorded{}, err
	}

	recorded := Recorded{Package: h.packages[index(h.packages, host, in.Owner, in.Repo)].clone(), Previous: previous}
	if previous != nil {
		recorded.Untracked = untracked(previous.Binaries, in.Binaries)
	}
	return recorded, nil
}

// derivedPattern returns the Asset pattern derived from asset, of the Release
// tagged tag. It is the zero AssetPattern when asset has no name.
func derivedPattern(asset AssetInfo, tag string) platform.AssetPattern {
	return platform.AssetPattern{Glob: platform.DeriveAssetPattern(asset.Name, tag)}
}

// upsert records Package p in pkgs. It is the one place that decides what a
// Package already there keeps: its ID, InstalledAt and Pin level, and a given
// Asset pattern unless p has one too. The Package takes everything else from
// p.
func upsert(pkgs []Package, p Package) []Package {
	p = p.clone()
	i := index(pkgs, p.Host, p.Owner, p.Repo)
	if i < 0 {
		return append(pkgs, p)
	}
	p.ID = pkgs[i].ID
	p.InstalledAt = pkgs[i].InstalledAt
	p.PinLevel = pkgs[i].PinLevel
	if pkgs[i].AssetPattern.Given && !p.AssetPattern.Given {
		p.AssetPattern = pkgs[i].AssetPattern
	}
	pkgs[i] = p
	return pkgs
}

// untracked returns the install paths of previous Binaries that are still
// installed but not among current.
func untracked(previous, current []Binary) []string {
	var paths []string
	for _, b := range previous {
		replaced := slices.ContainsFunc(current, func(c Binary) bool { return c.InstallPath == b.InstallPath })
		if !replaced && b.Installed() {
			paths = append(paths, b.InstallPath)
		}
	}
	return paths
}

// index returns the position of the Package host/owner/repo in pkgs, or -1.
func index(pkgs []Package, host, owner, repo string) int {
	return slices.IndexFunc(pkgs, func(p Package) bool { return p.is(host, owner, repo) })
}

// storedHost returns the spelling of host stored in History: empty for
// github.com, the normalized Host otherwise.
func storedHost(host string) (string, error) {
	normalized, err := github.NormalizeHost(host)
	if err != nil {
		return "", err
	}
	if normalized == github.DefaultHost {
		return "", nil
	}
	return normalized, nil
}

// ByID returns the Package with the given History record ID. A record ID is
// not a Target; only history remove accepts one.
func (h *History) ByID(id string) (Package, bool) {
	for _, p := range h.packages {
		if p.ID == id {
			return p.clone(), true
		}
	}
	return Package{}, false
}

// SetPin sets the Pin level of Package p. A minor or major Pin level needs
// the current tag to be semver; a patch Pin level accepts any tag. If
// another run removed p since this History was read, p stays removed.
func (h *History) SetPin(p Package, level PinLevel) error {
	if !isValidPinLevel(level) {
		return fmt.Errorf("invalid pin level %q", level)
	}
	i, err := h.find(p)
	if err != nil {
		return err
	}
	if _, err := level.Range(h.packages[i].Tag); err != nil {
		return err
	}
	host, owner, repo, now := p.Host, p.Owner, p.Repo, h.now()
	return h.commit(func(pkgs []Package) []Package {
		for i := range pkgs {
			if pkgs[i].is(host, owner, repo) {
				pkgs[i].PinLevel = level
				pkgs[i].UpdatedAt = now
			}
		}
		return pkgs
	})
}

// Remove deletes Package p from History.
func (h *History) Remove(p Package) error {
	if _, err := h.find(p); err != nil {
		return err
	}
	return h.commit(removing([]Package{p}))
}

// removing returns the change that deletes each of the Packages gone.
func removing(gone []Package) change {
	return func(pkgs []Package) []Package {
		return slices.DeleteFunc(pkgs, func(q Package) bool {
			return slices.ContainsFunc(gone, func(p Package) bool { return q.is(p.Host, p.Owner, p.Repo) })
		})
	}
}

// Clear deletes every Package this History holds, in one write. Packages
// another run recorded since this History was read are kept.
func (h *History) Clear() error {
	if len(h.packages) == 0 {
		return nil
	}
	return h.commit(removing(h.Packages()))
}

// Installed returns the Packages that count as still installed.
func (h *History) Installed() []Package {
	var out []Package
	for _, p := range h.packages {
		if p.Installed() {
			out = append(out, p.clone())
		}
	}
	return out
}

// Pruned is what Prune did, or would do had it not been a dry run.
type Pruned struct {
	// Packages are the Packages removed from History.
	Packages []Package
	// Unexamined lists the Binaries that kept their Packages in History only
	// because they could not be examined. A Package with another Binary on
	// disk stays whatever they are, so its Binaries are not among them.
	Unexamined []Unexamined
}

// Unexamined is a Binary that could not be examined, so that it counts as
// still installed.
type Unexamined struct {
	Package Package
	// Err says why, naming the Binary's install path.
	Err error
}

// Prune removes from History the Packages that no longer count as installed.
// It looks at their Binaries again as it writes, so what it returns is what it
// did, and a Package another run reinstalled since this History was read is
// kept. So is one another run recorded since. A dry run writes nothing, and
// neither does a Prune that finds no Package to remove.
func (h *History) Prune(dryRun bool) (Pruned, error) {
	_, pruned := h.partition(h.packages)
	if dryRun || len(pruned.Packages) == 0 {
		return pruned, nil
	}
	err := h.commit(func(pkgs []Package) []Package {
		pkgs, pruned = h.partition(pkgs)
		return pkgs
	})
	if err != nil {
		return Pruned{}, err
	}
	return pruned, nil
}

// partition returns the Packages of pkgs that Prune keeps, and what it reports
// when it keeps only those. It judges no Package that this History does not
// hold, and changes nothing.
func (h *History) partition(pkgs []Package) ([]Package, Pruned) {
	kept := make([]Package, 0, len(pkgs))
	var pruned Pruned
	for _, p := range pkgs {
		if index(h.packages, p.Host, p.Owner, p.Repo) < 0 {
			kept = append(kept, p)
			continue
		}
		installed, unexamined := p.examine()
		if installed {
			kept = append(kept, p)
		} else {
			pruned.Packages = append(pruned.Packages, p.clone())
		}
		pruned.Unexamined = append(pruned.Unexamined, unexamined...)
	}
	return kept, pruned
}

// OthersAt returns the Packages other than p that record a Binary at path,
// also when they reach its directory through other links. None does when path
// is empty.
func (h *History) OthersAt(path string, p Package) []Package {
	if path == "" {
		return nil
	}
	path = resolveDir(path)
	var out []Package
	for _, q := range h.packages {
		if q.is(p.Host, p.Owner, p.Repo) {
			continue
		}
		if slices.ContainsFunc(q.Binaries, func(b Binary) bool { return b.InstallPath != "" && resolveDir(b.InstallPath) == path }) {
			out = append(out, q.clone())
		}
	}
	return out
}

// resolveDir returns path, cleaned, with the links in its directory followed.
// A link at path itself is not: it is a file of its own, apart from the one it
// points at. A directory that cannot be resolved is left as it is.
func resolveDir(path string) string {
	path = filepath.Clean(path)
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return path
	}
	return filepath.Join(dir, filepath.Base(path))
}

// MoveBinary records that the file at from now lives at to, for every
// Binary recorded at from. The Release is unchanged, so UpdatedAt is left
// alone. It reports whether any Binary was recorded at from; when the write
// fails, History keeps the old path.
func (h *History) MoveBinary(from, to string) (bool, error) {
	recorded := slices.ContainsFunc(h.packages, func(p Package) bool {
		return slices.ContainsFunc(p.Binaries, func(b Binary) bool { return b.InstallPath == from })
	})
	if !recorded {
		return false, nil
	}
	err := h.commit(func(pkgs []Package) []Package {
		for i := range pkgs {
			for j := range pkgs[i].Binaries {
				if pkgs[i].Binaries[j].InstallPath == from {
					pkgs[i].Binaries[j].InstallPath = to
				}
			}
		}
		return pkgs
	})
	return true, err
}

// find returns the position of the Package p, or an error wrapping
// ErrNotFound.
func (h *History) find(p Package) (int, error) {
	i := index(h.packages, p.Host, p.Owner, p.Repo)
	if i < 0 {
		return -1, fmt.Errorf("%w for %q", ErrNotFound, p.Label())
	}
	return i, nil
}
