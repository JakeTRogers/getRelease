package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/config"
	"github.com/JakeTRogers/getRelease/internal/resolve"
)

// cooldownSettings builds the Cooldown settings from the config, with the
// --cooldown flag taking precedence when it was set.
func cooldownSettings(cmd *cobra.Command, cfg *config.AppConfig) resolve.Settings {
	var override *int
	if flag := cmd.Flags().Lookup("cooldown"); flag != nil && flag.Changed {
		if days, err := cmd.Flags().GetInt("cooldown"); err == nil {
			override = &days
		}
	}
	return resolve.NewSettings(cfg.Cooldown, cfg.TrustedOwners, override)
}

// fallbackMessage tells the user a Fallback release replaced the too-young
// skipped Release.
func fallbackMessage(skipped *resolve.Skipped, fallbackTag string) string {
	return fmt.Sprintf("release %s is %d day(s) old, cooldown is %d days — falling back to %s", skipped.Tag, skipped.AgeDays, skipped.CooldownDays, fallbackTag)
}
