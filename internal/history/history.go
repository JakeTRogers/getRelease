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
type History struct {
	path     string
	packages []Package
	now      func() time.Time
}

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
	h := &History{path: path, now: time.Now}
	for _, opt := range opts {
		opt(h)
	}

	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return h, nil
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
		h.packages = append(h.packages, p)
	}
	return h, nil
}

// Save writes History to its file. It writes a temporary file and renames
// it into place, so a failed write leaves the previous file intact.
func (h *History) Save() error {
	dir := filepath.Dir(h.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create history dir: %w", err)
	}

	data, err := json.MarshalIndent(historyFile{Version: 1, Packages: h.packages}, "", "  ")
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
	if err := os.Rename(tmpPath, h.path); err != nil {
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
		Owner:     in.Owner,
		Repo:      in.Repo,
		Host:      host,
		Tag:       in.Tag,
		Asset:     in.Asset,
		Binaries:  slices.Clone(in.Binaries),
		OS:        in.OS,
		Arch:      in.Arch,
		UpdatedAt: now,
	}

	i := h.index(host, in.Owner, in.Repo)
	if i < 0 {
		p.ID = GenerateID()
		p.InstalledAt = now
		h.packages = append(h.packages, p)
		return Recorded{Package: p.clone()}, nil
	}

	previous := h.packages[i].clone()
	p.ID = previous.ID
	p.InstalledAt = previous.InstalledAt
	p.PinLevel = previous.PinLevel
	h.packages[i] = p
	return Recorded{
		Package:   p.clone(),
		Previous:  &previous,
		Untracked: untracked(previous.Binaries, in.Binaries),
	}, nil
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
// the current tag to be semver; a patch Pin level accepts any tag.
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
	h.packages[i].PinLevel = level
	h.packages[i].UpdatedAt = h.now()
	return nil
}

// Remove deletes Package p from History.
func (h *History) Remove(p Package) error {
	i, err := h.find(p)
	if err != nil {
		return err
	}
	h.packages = slices.Delete(h.packages, i, i+1)
	return nil
}

// Clear deletes every Package from History.
func (h *History) Clear() {
	h.packages = nil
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
// unless dryRun, removes them from History.
func (h *History) Prune(dryRun bool) []Package {
	var kept, pruned []Package
	for _, p := range h.packages {
		if p.Installed() {
			kept = append(kept, p)
		} else {
			pruned = append(pruned, p.clone())
		}
	}
	if !dryRun {
		h.packages = kept
	}
	return pruned
}

// MoveBinary records that the file at from now lives at to, for every
// Binary recorded at from, and saves History. The Release is unchanged, so
// UpdatedAt is left alone. It reports whether any Binary was recorded at
// from; when saving fails, History keeps the old path.
func (h *History) MoveBinary(from, to string) (bool, error) {
	type ref struct{ pkg, bin int }
	var moved []ref
	for i := range h.packages {
		for j := range h.packages[i].Binaries {
			if h.packages[i].Binaries[j].InstallPath == from {
				h.packages[i].Binaries[j].InstallPath = to
				moved = append(moved, ref{i, j})
			}
		}
	}
	if len(moved) == 0 {
		return false, nil
	}
	if err := h.Save(); err != nil {
		for _, m := range moved {
			h.packages[m.pkg].Binaries[m.bin].InstallPath = from
		}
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
