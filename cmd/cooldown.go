package cmd

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/config"
	"github.com/JakeTRogers/getRelease/internal/resolve"
)

// cooldownPolicy builds the Cooldown policy from the config, with the
// --cooldown flag taking precedence when it was set.
func cooldownPolicy(cmd *cobra.Command, cfg *config.AppConfig) resolve.Policy {
	return resolve.NewPolicy(cooldownDays(cmd, cfg), cfg.TrustedOwners, time.Now)
}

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

// fallbackMessage tells the user a Fallback release replaced the too-young
// skipped Release.
func fallbackMessage(skipped *resolve.Skipped, fallbackTag string) string {
	return fmt.Sprintf("release %s is %d day(s) old, cooldown is %d days — falling back to %s", skipped.Tag, skipped.AgeDays, skipped.CooldownDays, fallbackTag)
}
