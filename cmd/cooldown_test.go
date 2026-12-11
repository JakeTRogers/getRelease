package cmd

import (
	"testing"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/config"
)

func TestCooldownDaysFlagPrecedence(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		hasFlag   bool
		flagValue string
		want      int
	}{
		{name: "config value when flag unset", hasFlag: true, want: 10},
		{name: "explicit flag zero disables", hasFlag: true, flagValue: "0", want: 0},
		{name: "flag overrides config", hasFlag: true, flagValue: "3", want: 3},
		{name: "config value on command without flag", want: 10},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cmd := &cobra.Command{}
			if tt.hasFlag {
				addCooldownFlag(cmd)
			}
			if tt.flagValue != "" {
				if err := cmd.Flags().Set("cooldown", tt.flagValue); err != nil {
					t.Fatalf("set cooldown: %v", err)
				}
			}

			if got := cooldownDays(cmd, &config.AppConfig{Cooldown: 10}); got != tt.want {
				t.Fatalf("cooldownDays() = %d, want %d", got, tt.want)
			}
		})
	}
}
