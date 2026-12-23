package cmd

import (
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/JakeTRogers/getRelease/v2/internal/config"
	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/install"
	"github.com/JakeTRogers/getRelease/v2/internal/lookup"
	"github.com/JakeTRogers/getRelease/v2/internal/packages"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
	"github.com/JakeTRogers/getRelease/v2/internal/selector"
	"github.com/JakeTRogers/getRelease/v2/internal/status"
)

// releaseClient is the GitHub client for one Host that the commands use: the
// one the packages module installs and upgrades with.
type releaseClient = packages.Client

// openConfig opens the config: the config file at its default location,
// under the GETRELEASE_* environment variables.
var openConfig = func() (*config.Store, error) {
	path, err := config.ConfigFilePath()
	if err != nil {
		return nil, fmt.Errorf("resolving config file path: %w", err)
	}
	return config.Open(path, os.LookupEnv)
}

// loadConfig opens the config and returns its effective values.
func loadConfig() (*config.Config, error) {
	store, err := openConfig()
	if err != nil {
		return nil, err
	}
	return effectiveConfig(store)
}

// effectiveConfig returns the effective values of store, logging what it
// ignored of them as warnings.
func effectiveConfig(store *config.Store) (*config.Config, error) {
	cfg, err := store.Load()
	if err != nil {
		return nil, fmt.Errorf("loading config: %w", err)
	}
	for _, warning := range cfg.Warnings {
		slog.Warn(warning)
	}
	return cfg, nil
}

// historyFilePath returns where the History file is. It does not open the file,
// since history edit has to work on one that cannot be parsed.
var historyFilePath = config.HistoryFilePath

// newGitHubClient returns the client for host. configToken is the token
// config key's value, the first place a token is looked for. The client tells
// reportWait about each Wait before it tries a request again.
var newGitHubClient = func(host, configToken string, reportWait func(github.Wait)) (releaseClient, error) {
	normalized, err := github.NormalizeHost(host)
	if err != nil {
		return nil, err
	}
	if normalized != github.DefaultHost {
		slog.Debug("targeting GitHub Enterprise host", "host", normalized)
	}

	token, source := github.ResolveToken(configToken, normalized)
	if token != "" {
		slog.Debug("authenticating GitHub API requests", "source", source)
	} else {
		slog.Debug("no GitHub token found, using anonymous API requests")
	}
	return github.NewClientForHost(normalized).WithToken(token).WithWaitReporter(reportWait), nil
}

var selectItems = selector.Select

var confirmAction = selector.Confirm

// confirmDestructive asks the user to confirm a destructive action, defaulting
// to no, unless force is set. Without a terminal it fails with a hint to use
// --force rather than assuming an answer.
func confirmDestructive(prompt string, force bool) (bool, error) {
	if force {
		return true, nil
	}
	ok, err := confirmAction(prompt, false)
	if errors.Is(err, selector.ErrNotInteractive) {
		return false, fmt.Errorf("cannot ask for confirmation: %w; use --force to proceed without the prompt", err)
	}
	return ok, err
}

// systemSudo returns the sudo that the commands install and delete Binaries
// with.
var systemSudo = install.SystemSudo

// systemPath returns the PATH that Binaries are looked up on.
var systemPath = lookup.SystemPath

// systemLibc returns the C library that Binaries run with.
var systemLibc = platform.SystemLibc

// systemRosetta reports whether Rosetta 2 is installed, so that a Mac with
// Apple silicon can run Binaries built for amd64.
var systemRosetta = platform.SystemRosetta

// isTerminal reports whether a stream is a terminal that can show color.
var isTerminal = status.IsTerminal

// newBinaryInstaller returns what installs Binaries when installCommand is
// command.
func newBinaryInstaller(command string) install.Installer {
	return install.NewInstaller(command, systemSudo())
}

// newBinaryRemover returns what deletes Binaries, by the sudo rule, when
// installCommand is command.
func newBinaryRemover(command string) install.Remover {
	return install.Remover{Command: command, Sudo: systemSudo()}
}
