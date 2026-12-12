package config

import (
	"errors"
	"fmt"

	"github.com/JakeTRogers/getRelease/v2/internal/install"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
	"github.com/JakeTRogers/getRelease/v2/internal/resolve"
)

// The table of config keys. Each key is declared here once, with its name,
// the type of its values, its default, its description, its rule and whether
// it is secret. A declaration is all a new key needs: declare adds it to the
// table that Load, Set, Reset, Show, Get and Keys work from, and the variable
// it is assigned to is how code reads the key's value.
var (
	// DownloadDir is the base directory release Assets are downloaded into.
	DownloadDir = declare(declaration[string]{
		name:        "downloadDir",
		description: "directory for downloaded release assets",
		fallback:    defaultDownloadDir(),
		rule:        expandedPath,
	})

	// InstallDir is the Install directory.
	InstallDir = declare(declaration[string]{
		name:        "installDir",
		description: "directory for installed binaries",
		fallback:    DefaultInstallDir(),
		rule:        expandedPath,
	})

	// InstallCommand says how a Binary is installed, as install.NewInstaller
	// reads it: install.Auto, nothing for the built-in copy alone, or a
	// command template with {source} and {target} replaced by the paths.
	InstallCommand = declare(declaration[string]{
		name:        "installCommand",
		description: "command template for installing binaries (auto uses sudo only when needed, empty never does)",
		fallback:    install.Auto,
	})

	// AutoExtract says whether --download-only extracts archives. Installs
	// and Upgrades always extract them to find their Binaries.
	AutoExtract = declare(declaration[bool]{
		name:        "autoExtract",
		description: "extract archives fetched with --download-only (installs and upgrades always extract)",
		fallback:    true,
	})

	// KeepDownloads keeps each Install's work directory under DownloadDir
	// after its Binaries are installed; by default it is removed. Set it when
	// InstallCommand links to the downloaded file instead of copying it.
	KeepDownloads = declare(declaration[bool]{
		name:        "keepDownloads",
		description: "keep downloaded assets after a successful install or upgrade",
	})

	// Token authenticates GitHub API requests. The GETRELEASE_TOKEN, GH_TOKEN
	// and GITHUB_TOKEN environment variables are better places for it than
	// the config file.
	Token = declare(declaration[string]{
		name:        "token",
		description: "GitHub API token (prefer GETRELEASE_TOKEN/GH_TOKEN/GITHUB_TOKEN env vars over storing here)",
		secret:      true,
	})

	// Cooldown is the Cooldown in days; 0 disables it.
	Cooldown = declare(declaration[int]{
		name:        "cooldown",
		description: "minimum release age in days before install (0 disables)",
		fallback:    10,
		rule:        rule[int]{set: rejectNegative},
	})

	// TrustedOwners names the Trusted owners, and is read as them. Each entry
	// is "owner" (an owner on github.com) or "host/owner" (an owner on that
	// Host, such as "acme.ghe.com/acme"). Hosts and owners match
	// case-insensitively. `config set` rejects a malformed entry; one already
	// in the config file or the environment is ignored with a warning.
	TrustedOwners = declareAs(declaration[[]string]{
		name:        "trustedOwners",
		description: "owners exempt from cooldown: owner (github.com only) or host/owner (case-insensitive)",
		fallback:    []string{},
		rule:        rule[[]string]{set: rejectMalformedOwner},
	}, wellFormedOwners)

	// OS overrides the detected operating system an Asset must match. It is
	// always Go's name for it: an alias such as macos is rewritten.
	OS = declare(declaration[string]{
		name:        "assetPreferences.os",
		description: "override detected OS for asset matching",
		rule:        spelled(platform.NormalizeOS),
	})

	// Arch overrides the detected architecture an Asset must match. It is
	// always Go's name for it: an alias such as x86_64 is rewritten.
	Arch = declare(declaration[string]{
		name:        "assetPreferences.arch",
		description: "override detected architecture for asset matching",
		rule:        spelled(platform.NormalizeArch),
	})

	// Formats lists the preferred archive formats, best first.
	Formats = declare(declaration[[]string]{
		name:        "assetPreferences.formats",
		description: "preferred archive formats in priority order",
		fallback:    []string{"tar.gz", "zip"},
	})

	// ExcludePatterns lists glob patterns for the names of Assets to leave
	// out.
	ExcludePatterns = declare(declaration[[]string]{
		name:        "assetPreferences.excludePatterns",
		description: "glob patterns for asset names to exclude",
		fallback:    []string{"*.deb", "*.rpm", "*.apk", "*.msi", "*.pkg", "*.pkg.tar.zst"},
	})
)

// expandedPath is the rule of a key that names a directory. The value is
// stored as it was given, and loaded with ~ expanded to the home directory.
var expandedPath = rule[string]{
	load: func(dir string) (string, error) {
		expanded, err := ExpandPath(dir)
		if err != nil {
			return "", fmt.Errorf("expanding %s: %w", dir, err)
		}
		return expanded, nil
	},
}

// spelled is the rule of a key whose values each have one spelling, which
// spell returns. Set stores a value in that spelling, and Load gives it for a
// value the config file or the environment spells another way.
func spelled(spell func(string) string) rule[string] {
	return rule[string]{
		set:  func(value string) (string, error) { return spell(value), nil },
		load: func(value string) (string, error) { return spell(value), nil },
	}
}

// rejectNegative rejects a number below 0.
func rejectNegative(n int) (int, error) {
	if n < 0 {
		return 0, errors.New("must be 0 or more")
	}
	return n, nil
}

// rejectMalformedOwner rejects trustedOwners entries when one of them is
// malformed, by the parser wellFormedOwners reads them with.
func rejectMalformedOwner(entries []string) ([]string, error) {
	for _, entry := range entries {
		if _, err := resolve.ParseTrustedOwner(entry); err != nil {
			return nil, err
		}
	}
	return entries, nil
}

// wellFormedOwners reads trustedOwners entries as the Trusted owners they
// name. A malformed entry names none: it is left out of the owners and of
// the entries kept, with a warning.
func wellFormedOwners(entries []string) (kept []string, owners []resolve.TrustedOwner, warnings []string) {
	kept, owners = []string{}, []resolve.TrustedOwner{}
	for _, entry := range entries {
		owner, err := resolve.ParseTrustedOwner(entry)
		if err != nil {
			warnings = append(warnings, "ignoring "+err.Error())
			continue
		}
		kept, owners = append(kept, entry), append(owners, owner)
	}
	return kept, owners, warnings
}

// defaultDownloadDir returns the default of DownloadDir.
func defaultDownloadDir() string {
	dir, err := DefaultDownloadDir()
	if err != nil {
		return "~/install"
	}
	return dir
}
