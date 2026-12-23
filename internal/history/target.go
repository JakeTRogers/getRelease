package history

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
)

// Target is what the user types to choose a Package in History: a binary
// name, owner/repo, or host/owner/repo.
type Target struct {
	// Binary is set when the Target is a binary name; the other fields are
	// then empty.
	Binary string
	// Host is set when the Target names one, normalized; empty matches
	// owner/repo on any Host.
	Host  string
	Owner string
	Repo  string
}

// ParseTarget parses a Target typed as a binary name, owner/repo, or
// host/owner/repo. Anything with a slash is parsed as a repository
// (github.ParseRepoRef), which must not name a tag.
func ParseTarget(s string) (Target, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Target{}, errors.New("empty target: name an installed binary, owner/repo, or host/owner/repo")
	}
	if !strings.Contains(s, "/") {
		return Target{Binary: s}, nil
	}
	ref, err := github.ParseRepoRef(s)
	if err != nil {
		return Target{}, fmt.Errorf("invalid target: %w", err)
	}
	if ref.Tag != "" {
		return Target{}, fmt.Errorf("invalid target %q: a target names an installed Package, not a tag", s)
	}
	return Target{Host: ref.Host, Owner: ref.Owner, Repo: ref.Repo}, nil
}

// RepoTarget returns the Target owner/repo, on host when host is not empty,
// as named by separate owner, repo and host values such as flags.
func RepoTarget(host, owner, repo string) (Target, error) {
	if owner == "" || repo == "" {
		return Target{}, errors.New("a target needs both an owner and a repo")
	}
	if host == "" {
		return Target{Owner: owner, Repo: repo}, nil
	}
	normalized, err := github.NormalizeHost(host)
	if err != nil {
		return Target{}, err
	}
	return Target{Host: normalized, Owner: owner, Repo: repo}, nil
}

// String returns the Target as the user would type it.
func (t Target) String() string {
	switch {
	case t.Binary != "":
		return t.Binary
	case t.Host != "":
		return t.Host + "/" + t.Owner + "/" + t.Repo
	default:
		return t.Owner + "/" + t.Repo
	}
}

// ErrNotFound is returned by Resolve when no Package matches the Target.
var ErrNotFound = errors.New("no Package in History")

// AmbiguityKind says why a Target matched more than one Package.
type AmbiguityKind int

const (
	// AmbiguousBinary means a binary name matched several Packages. A
	// caller that can prompt may ask which one was meant.
	AmbiguousBinary AmbiguityKind = iota + 1
	// AmbiguousRepo means a bare owner/repo matched Packages on several
	// Hosts. It is always rejected.
	AmbiguousRepo
)

// AmbiguousError is returned by Resolve when a Target matches more than one
// Package.
type AmbiguousError struct {
	Target Target
	Kind   AmbiguityKind
	// Candidates are the matching Packages, in History order.
	Candidates []Package
	// Targets name each of Candidates, in the same order, as a Target that
	// resolves to it alone.
	Targets []string
}

func (e *AmbiguousError) Error() string {
	choices := strings.Join(e.Targets, ", ")
	if e.Kind == AmbiguousRepo {
		return fmt.Sprintf("%s is installed from several Hosts (%s); use host/owner/repo or --host to choose one", e.Target, choices)
	}
	return fmt.Sprintf("binary %q is installed by several Packages (%s); use one of them as the target", e.Target.Binary, choices)
}

// Resolve returns the one Package the Target names, as Matches judges it. A
// binary name that matches no Package may also leave out the .exe of a
// Binary's original or Install-as name, on every system. Resolve returns an
// error wrapping ErrNotFound when nothing matches, and an *AmbiguousError when
// several Packages do.
func (h *History) Resolve(t Target) (Package, error) {
	matches := h.matching(t.Matches)
	if len(matches) == 0 && t.Binary != "" {
		matches = h.matching(func(p Package) bool {
			return p.hasBinaryNamed(func(name string) bool { return isExeOf(name, t.Binary) })
		})
	}

	switch len(matches) {
	case 0:
		return Package{}, fmt.Errorf("%w for %q; use 'getRelease history list' to see installed Packages", ErrNotFound, t)
	case 1:
		return matches[0], nil
	}
	targets := make([]string, len(matches))
	for i, p := range matches {
		targets[i] = h.TargetFor(p)
	}
	kind := AmbiguousRepo
	if t.Binary != "" {
		kind = AmbiguousBinary
	}
	return Package{}, &AmbiguousError{Target: t, Kind: kind, Candidates: matches, Targets: targets}
}

// matching returns copies of the Packages that match accepts, in History order.
func (h *History) matching(match func(Package) bool) []Package {
	var matches []Package
	for _, p := range h.packages {
		if match(p) {
			matches = append(matches, p.clone())
		}
	}
	return matches
}

// Matches reports whether t names p: a binary name names a Package with a
// Binary of exactly that original or Install-as name, and owner/repo names the
// Package of that repository on the Host t names, or on any Host when it
// names none. Owner, repo and Host match ignoring case. Only Resolve, which
// knows every Package, finds a Binary by its name without .exe.
func (t Target) Matches(p Package) bool {
	switch {
	case t.Binary != "":
		return p.hasBinaryNamed(func(name string) bool { return name == t.Binary })
	case t.Host != "":
		return p.is(t.Host, t.Owner, t.Repo)
	default:
		return p.isRepo(t.Owner, t.Repo)
	}
}

// TargetFor returns the shortest Target that resolves to p alone: its Label,
// or host/owner/repo when its owner/repo is installed from several Hosts.
func (h *History) TargetFor(p Package) string {
	hosts := 0
	for _, other := range h.packages {
		if other.isRepo(p.Owner, p.Repo) {
			hosts++
		}
	}
	if hosts > 1 {
		return p.EffectiveHost() + "/" + p.Owner + "/" + p.Repo
	}
	return p.Label()
}

// hasBinaryNamed reports whether accepts holds for the original or Install-as
// name of one of p's Binaries.
func (p Package) hasBinaryNamed(accepts func(name string) bool) bool {
	return slices.ContainsFunc(p.Binaries, func(b Binary) bool {
		return accepts(b.Name) || accepts(b.InstalledAs)
	})
}

// isExeOf reports whether file is name followed by .exe, in any case.
func isExeOf(file, name string) bool {
	ext, ok := strings.CutPrefix(file, name)
	return ok && strings.EqualFold(ext, ".exe")
}
