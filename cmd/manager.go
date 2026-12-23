package cmd

import (
	"time"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/config"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/packages"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
)

// newManager builds the module that performs Installs and Upgrades for cmd,
// from the config, the --cooldown flag and the seams in deps.go. It records
// into h and reports each Event to events.
func newManager(cmd *cobra.Command, cfg *config.Config, h *history.History, events func(packages.Event)) *packages.Manager {
	return packages.New(packages.Deps{
		Client: func(host string) (packages.Client, error) {
			return newGitHubClient(host, config.Token.In(cfg), printWaits(cmd.ErrOrStderr()))
		},
		Prompts:   promptChooser{},
		Installer: newBinaryInstaller(config.InstallCommand.In(cfg)),
		Path:      systemPath(),
		Prefs: platform.Prefs{
			OS:              config.OS.In(cfg),
			Arch:            config.Arch.In(cfg),
			System:          platform.System{Libc: systemLibc(), Rosetta: systemRosetta()},
			Formats:         config.Formats.In(cfg),
			ExcludePatterns: config.ExcludePatterns.In(cfg),
		},
		History: h,
		Now:     time.Now,
		Config: packages.Config{
			DownloadDir:   config.DownloadDir.In(cfg),
			InstallDir:    config.InstallDir.In(cfg),
			KeepDownloads: config.KeepDownloads.In(cfg),
			AutoExtract:   config.AutoExtract.In(cfg),
			Cooldown:      cooldownDays(cmd, config.Cooldown.In(cfg)),
			TrustedOwners: config.TrustedOwners.In(cfg),
		},
		Events: events,
	})
}
