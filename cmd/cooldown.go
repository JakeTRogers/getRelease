package cmd

import (
	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/config"
)

// cooldownDays returns the Cooldown in days: the --cooldown flag when it was
// set, and the configured value otherwise.
func cooldownDays(cmd *cobra.Command, cfg *config.AppConfig) int {
	if flag := cmd.Flags().Lookup("cooldown"); flag != nil && flag.Changed {
		if days, err := cmd.Flags().GetInt("cooldown"); err == nil {
			return days
		}
	}
	return cfg.Cooldown
}
