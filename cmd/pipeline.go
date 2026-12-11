package cmd

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/config"
	"github.com/JakeTRogers/getRelease/internal/github"
	"github.com/JakeTRogers/getRelease/internal/history"
	"github.com/JakeTRogers/getRelease/internal/packages"
)

// newManager builds the module that performs Installs and Upgrades for cmd,
// from the config, the --cooldown flag and the seams in deps.go. It records
// into h and reports each Event to events.
func newManager(cmd *cobra.Command, cfg *config.AppConfig, h *history.History, events func(packages.Event)) *packages.Manager {
	return packages.New(packages.Deps{
		Client:    func(host string) (packages.Client, error) { return newGitHubClient(host) },
		Prompts:   promptChooser{},
		Installer: newBinaryInstaller(cfg.InstallCommand),
		History:   h,
		Now:       time.Now,
		Config: packages.Config{
			DownloadDir:     cfg.DownloadDir,
			InstallDir:      cfg.InstallDir,
			OS:              cfg.AssetPreferences.OS,
			Arch:            cfg.AssetPreferences.Arch,
			Formats:         cfg.AssetPreferences.Formats,
			ExcludePatterns: cfg.AssetPreferences.ExcludePatterns,
			KeepDownloads:   cfg.KeepDownloads,
			AutoExtract:     cfg.AutoExtract,
			Cooldown:        cooldownDays(cmd, cfg),
			TrustedOwners:   cfg.TrustedOwners,
		},
		Events: events,
	})
}

// promptChooser asks the user through the interactive prompts. It is cmd's
// packages.Prompts.
type promptChooser struct{}

func (promptChooser) Asset(candidates []github.Asset) (int, error) {
	items := make([]string, len(candidates))
	for i, a := range candidates {
		items[i] = fmt.Sprintf("%s (%s)", a.Name, formatBytes(a.Size))
	}
	return selectItems(items, "Select an asset to download")
}

func (promptChooser) Binaries(found []string) ([]string, error) {
	all, err := confirmAction(fmt.Sprintf("Install all %d binaries?", len(found)), true)
	if err != nil {
		return nil, err
	}
	if all {
		return found, nil
	}
	idx, err := selectItems(found, "Select a binary to install")
	if err != nil {
		return nil, err
	}
	return found[idx : idx+1], nil
}
