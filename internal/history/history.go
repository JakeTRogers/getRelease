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

	"github.com/JakeTRogers/getRelease/internal/github"
	"github.com/JakeTRogers/getRelease/internal/semver"
)

// historyFile is the top-level JSON structure.
type historyFile struct {
	Version  int       `json:"version"`
	Packages []Package `json:"records"`
}

// History is the set of installed Packages read from one file.
//
// Each change is applied to this History value at once and also kept as an
// operation. Save re-reads the file under a lock and applies this run's
// operations to it, so concurrent runs that change different Packages both
// persist; for the same Package the last Save wins.
type History struct {
	path     string
	packages []Package
	// changes are this run's operations not yet saved, in order.
	changes []change
	now     func() time.Time
	lock    lockTiming
}

// change is one operation on History. It is applied once to this History
// value and replayed by Save onto the Packages read from disk.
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
// skipped, and an invalid Pin level is cleared.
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
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

// apply makes change c to this History value and keeps it for Save.
func (h *History) apply(c change) {
	h.packages = c(h.packages)
	h.changes = append(h.changes, c)
}

// Save persists this run's changes. Holding a lock file next to the History
// file, it re-reads the file, applies this run's changes to it in order and
// writes the result atomically, so changes other runs saved meanwhile are
// kept. Afterwards this History holds what was written. When reading or
// writing fails, the changes stay pending and the file is unchanged. Save
// fails with ErrLocked when another run holds the lock past the timeout.
func (h *History) Save() error {
	dir := filepath.Dir(h.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create history dir: %w", err)
	}

	unlock, err := h.acquireLock()
	if err != nil {
		return err
	}
	pkgs, err := read(h.path)
	if err == nil {
		for _, c := range h.changes {
			pkgs = c(pkgs)
		}
		err = write(h.path, pkgs)
	}
	if err == nil {
		h.packages = pkgs
		h.changes = nil
	}
	return errors.Join(err, unlock())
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

// Path returns the path of the History file.
func (h *History) Path() string {
	return h.path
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
	// Binaries are the Binaries this install put on disk. They replace the
	// ones recorded before.
	Binaries []Binary
	OS       string
	Arch     string
}

// Recorded is the outcome of RecordInstall.
type Recorded struct {
	// Package is the Package as now recorded.
	Package Package
	// Previous is the Package as recorded before, or nil on a first install.
	Previous *Package
	// Untracked lists the install paths of previously recorded Binaries
	// that are still installed but were not replaced by this install, so
	// History no longer tracks them.
	Untracked []string
}

// RecordInstall records that in was installed. A Package already in History
// keeps its ID, InstalledAt and Pin level and takes everything else from in,
// including the spelling of its owner and repo. github.com is stored as the
// empty Host.
func (h *History) RecordInstall(in Install) (Recorded, error) {
	host, err := storedHost(in.Host)
	if err != nil {
		return Recorded{}, err
	}
	now := h.now()
	p := Package{
		ID:          GenerateID(),
		Owner:       in.Owner,
		Repo:        in.Repo,
		Host:        host,
		Tag:         in.Tag,
		Asset:       in.Asset,
		Binaries:    slices.Clone(in.Binaries),
		OS:          in.OS,
		Arch:        in.Arch,
		InstalledAt: now,
		UpdatedAt:   now,
	}

	var previous *Package
	if i := h.index(host, in.Owner, in.Repo); i >= 0 {
		prev := h.packages[i].clone()
		previous = &prev
	}
	h.apply(func(pkgs []Package) []Package { return upsert(pkgs, p) })

	recorded := Recorded{Package: h.packages[h.index(host, in.Owner, in.Repo)].clone(), Previous: previous}
	if previous != nil {
		recorded.Untracked = untracked(previous.Binaries, in.Binaries)
	}
	return recorded, nil
}

// upsert records Package p in pkgs. A Package already there keeps its ID,
// InstalledAt and Pin level and takes everything else from p.
func upsert(pkgs []Package, p Package) []Package {
	p = p.clone()
	i := slices.IndexFunc(pkgs, func(q Package) bool { return q.is(p.Host, p.Owner, p.Repo) })
	if i < 0 {
		return append(pkgs, p)
	}
	p.ID = pkgs[i].ID
	p.InstalledAt = pkgs[i].InstalledAt
	p.PinLevel = pkgs[i].PinLevel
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

// index returns the position of the Package host/owner/repo, or -1.
func (h *History) index(host, owner, repo string) int {
	return slices.IndexFunc(h.packages, func(p Package) bool { return p.is(host, owner, repo) })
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
// another run removed p before this one saves, p stays removed.
func (h *History) SetPin(p Package, level PinLevel) error {
	if !isValidPinLevel(level) {
		return fmt.Errorf("invalid pin level %q", level)
	}
	i, err := h.find(p)
	if err != nil {
		return err
	}
	if level == PinMinor || level == PinMajor {
		if _, err := semver.Parse(h.packages[i].Tag); err != nil {
			return fmt.Errorf("current tag %q is not valid semver and cannot be pinned to %s: %w", h.packages[i].Tag, level, err)
		}
	}
	host, owner, repo, now := p.Host, p.Owner, p.Repo, h.now()
	h.apply(func(pkgs []Package) []Package {
		for i := range pkgs {
			if pkgs[i].is(host, owner, repo) {
				pkgs[i].PinLevel = level
				pkgs[i].UpdatedAt = now
			}
		}
		return pkgs
	})
	return nil
}

// Remove deletes Package p from History.
func (h *History) Remove(p Package) error {
	if _, err := h.find(p); err != nil {
		return err
	}
	h.apply(removing(p))
	return nil
}

// removing returns the change that deletes Package p.
func removing(p Package) change {
	host, owner, repo := p.Host, p.Owner, p.Repo
	return func(pkgs []Package) []Package {
		return slices.DeleteFunc(pkgs, func(q Package) bool { return q.is(host, owner, repo) })
	}
}

// Clear deletes every Package in History. Packages another run records
// before this one saves are kept.
func (h *History) Clear() {
	// Each change deletes from h.packages, so range over a copy.
	for _, p := range slices.Clone(h.packages) {
		h.apply(removing(p))
	}
}

// Installed returns the Packages that still have a Binary installed.
func (h *History) Installed() []Package {
	var out []Package
	for _, p := range h.packages {
		if p.Installed() {
			out = append(out, p.clone())
		}
	}
	return out
}

// Prune returns the Packages that no longer have any Binary installed and,
// unless dryRun, removes them from History. A Package another run
// reinstalls before this one saves is kept.
func (h *History) Prune(dryRun bool) []Package {
	var pruned []Package
	for _, p := range h.packages {
		if !p.Installed() {
			pruned = append(pruned, p.clone())
		}
	}
	if dryRun {
		return pruned
	}
	for _, p := range pruned {
		h.apply(func(pkgs []Package) []Package {
			return slices.DeleteFunc(pkgs, func(q Package) bool { return q.is(p.Host, p.Owner, p.Repo) && !q.Installed() })
		})
	}
	return pruned
}

// MoveBinary records that the file at from now lives at to, for every
// Binary recorded at from, and saves History. The Release is unchanged, so
// UpdatedAt is left alone. It reports whether any Binary was recorded at
// from; when saving fails, History keeps the old path.
func (h *History) MoveBinary(from, to string) (bool, error) {
	recorded := slices.ContainsFunc(h.packages, func(p Package) bool {
		return slices.ContainsFunc(p.Binaries, func(b Binary) bool { return b.InstallPath == from })
	})
	if !recorded {
		return false, nil
	}
	move := func(pkgs []Package) []Package {
		for i := range pkgs {
			for j := range pkgs[i].Binaries {
				if pkgs[i].Binaries[j].InstallPath == from {
					pkgs[i].Binaries[j].InstallPath = to
				}
			}
		}
		return pkgs
	}
	before, pending := h.Packages(), len(h.changes)
	h.apply(move)
	if err := h.Save(); err != nil {
		h.packages, h.changes = before, h.changes[:pending]
		return true, fmt.Errorf("saving history: %w", err)
	}
	return true, nil
}

// find returns the position of the Package p, or an error wrapping
// ErrNotFound.
func (h *History) find(p Package) (int, error) {
	i := h.index(p.Host, p.Owner, p.Repo)
	if i < 0 {
		return -1, fmt.Errorf("%w for %q", ErrNotFound, p.Label())
	}
	return i, nil
}
