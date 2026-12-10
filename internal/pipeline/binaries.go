package pipeline

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/JakeTRogers/getRelease/internal/github"
	"github.com/JakeTRogers/getRelease/internal/history"
	"github.com/JakeTRogers/getRelease/internal/platform"
)

// placement is one Binary to install: the file in the payload and the
// Binary History records for it.
type placement struct {
	source string
	binary history.Binary
}

// chooseNew decides which of found, the Binaries in a new install's payload,
// to install and under which Install-as names. One Binary is installed
// without asking; for several, the chooser decides.
func (p Pipeline) chooseNew(req Request, asset github.Asset, s staged, found []string) ([]placement, error) {
	chosen := found
	if len(found) > 1 {
		var err error
		chosen, err = p.Chooser.Binaries(found)
		if err != nil {
			return nil, fmt.Errorf("choosing binaries: %w", err)
		}
	}
	if len(chosen) == 0 {
		return nil, errors.New("no binaries chosen to install")
	}

	var names map[string]string
	if req.InstallAs != "" {
		if len(chosen) != 1 {
			return nil, ErrInstallAsNeedsOneBinary
		}
		names = map[string]string{chosen[0]: strings.TrimSpace(req.InstallAs)}
	} else {
		names = platform.ResolveInstallNames(req.Repo, asset.Name, req.OS, req.Arch, req.Release.TagName, chosen)
	}

	placements := make([]placement, 0, len(chosen))
	for _, bin := range chosen {
		source := filepath.Join(s.payload, bin)
		installAs := cmp.Or(names[bin], filepath.Base(bin))
		placements = append(placements, placement{source: source, binary: history.Binary{
			Name:        bin,
			InstalledAs: installAs,
			InstallPath: filepath.Join(p.InstallDir, installAs),
		}})
	}
	return placements, nil
}

// checkRecorded refuses a Package whose recorded Binaries could be written
// outside their place: every install path must be absolute and its base name
// a valid Install-as name. History is a plain file, so it is not trusted.
func checkRecorded(pkg history.Package) error {
	for _, bin := range pkg.Binaries {
		if !filepath.IsAbs(bin.InstallPath) {
			return fmt.Errorf("binary %s: %w %q: not absolute", bin.DisplayName(), ErrInvalidRecordedBinary, bin.InstallPath)
		}
		if _, err := platform.ValidateInstallName(filepath.Base(bin.InstallPath)); err != nil {
			return fmt.Errorf("binary %s: %w %q: invalid Install-as name: %w", bin.DisplayName(), ErrInvalidRecordedBinary, bin.InstallPath, err)
		}
	}
	return nil
}

// mapRecorded maps each Binary recorded for the Package being upgraded onto a
// file in the new payload, keeping its Install-as name and install path. It
// fails when a recorded Binary is missing from the new Release.
func mapRecorded(pkg history.Package, release *github.Release, asset github.Asset, s staged, found []string) ([]placement, error) {
	var placements []placement
	var missing []string
	if s.extracts {
		placements, missing = mapArchive(pkg, asset.Name, release.TagName, s.payload, found)
	} else {
		placements, missing = mapRawAsset(pkg, asset, s.path)
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("release %s for %s is %w: %s", release.TagName, pkg.Label(), ErrRecordedBinaryMissing, strings.Join(missing, ", "))
	}
	if len(placements) == 0 {
		return nil, fmt.Errorf("no binaries found to install for %s", pkg.Label())
	}
	return placements, nil
}

// mapArchive maps each recorded Binary to a file in the new release payload
// by exact recorded path, basename, then suggested install name. Only if
// those fail is the Install-as name tried as a basename, then as a suggested
// install name. Suggested names strip platform and version suffixes. The
// Binary's name is refreshed to its path in the new payload, so the next
// upgrade matches against this Release rather than the original one.
func mapArchive(pkg history.Package, assetName, tag, payload string, found []string) ([]placement, []string) {
	byPath := make(map[string]string, len(found))
	byBase := make(map[string]string, len(found))
	byInstallName := make(map[string]string, len(found))
	for _, rel := range found {
		byPath[rel] = rel
		addCandidate(byBase, filepath.Base(rel), rel)
		addCandidate(byInstallName, platform.SuggestInstallName(pkg.Repo, assetName, rel, pkg.OS, pkg.Arch, tag), rel)
	}

	placements := make([]placement, 0, len(pkg.Binaries))
	var missing []string
	for _, bin := range pkg.Binaries {
		var recordedBase, recordedInstallName string
		if bin.Name != "" {
			recordedBase = filepath.Base(bin.Name)
			recordedInstallName = platform.SuggestInstallName(pkg.Repo, pkg.Asset.Name, bin.Name, pkg.OS, pkg.Arch, pkg.Tag)
		}

		rel, ok := lookup(byPath, bin.Name)
		if !ok {
			rel, ok = lookup(byBase, recordedBase)
		}
		if !ok {
			rel, ok = lookup(byInstallName, recordedInstallName)
		}
		if !ok {
			rel, ok = lookup(byBase, bin.InstalledAs)
		}
		if !ok {
			rel, ok = lookup(byInstallName, bin.InstalledAs)
		}
		if !ok {
			missing = append(missing, bin.DisplayName())
			continue
		}
		bin.Name = rel
		placements = append(placements, placement{source: filepath.Join(payload, rel), binary: bin})
	}
	return placements, missing
}

// mapRawAsset maps a non-archive Asset, which is itself the Binary, onto the
// recorded Binaries. A single recorded Binary is replaced whatever the Asset
// is called, since Asset names often embed the version (e.g.
// shfmt_v3.10.0_linux_amd64); otherwise the names must match.
func mapRawAsset(pkg history.Package, asset github.Asset, path string) ([]placement, []string) {
	placements := make([]placement, 0, len(pkg.Binaries))
	var missing []string
	for _, bin := range pkg.Binaries {
		if len(pkg.Binaries) == 1 || bin.Name == asset.Name || bin.InstalledAs == asset.Name {
			bin.Name = asset.Name
			placements = append(placements, placement{source: path, binary: bin})
			continue
		}
		missing = append(missing, bin.DisplayName())
	}
	return placements, missing
}

// addCandidate records rel under name, keeping the shallower path when two
// payload files share a name.
func addCandidate(candidates map[string]string, name, rel string) {
	if existing, ok := candidates[name]; ok && depth(rel) >= depth(existing) {
		return
	}
	candidates[name] = rel
}

func depth(path string) int {
	return strings.Count(path, string(os.PathSeparator))
}

func lookup(candidates map[string]string, name string) (string, bool) {
	if name == "" {
		return "", false
	}
	rel, ok := candidates[name]
	return rel, ok
}
