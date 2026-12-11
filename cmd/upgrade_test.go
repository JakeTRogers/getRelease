package cmd

import (
	"strconv"
	"testing"

	"github.com/spf13/cobra"
)

func TestValidateUpgradeArgs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		args      []string
		all       bool
		owner     string
		repo      string
		wantError bool
	}{
		{name: "single target", args: []string{"k9s"}},
		{name: "all without target", all: true},
		{name: "missing target", wantError: true},
		{name: "all with target", args: []string{"k9s"}, all: true, wantError: true},
		{name: "all with owner", all: true, owner: "derailed", wantError: true},
		{name: "all with repo", all: true, repo: "k9s", wantError: true},
		{name: "owner and repo without target", owner: "derailed", repo: "k9s"},
		{name: "owner without repo", owner: "derailed", wantError: true},
		{name: "repo without owner", repo: "k9s", wantError: true},
		{name: "owner and repo with target", args: []string{"k9s"}, owner: "derailed", repo: "k9s", wantError: true},
		{name: "two targets", args: []string{"k9s", "fzf"}, wantError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cmd := &cobra.Command{Use: "upgrade"}
			addUpgradeFlags(cmd)

			if err := cmd.Flags().Set("all", strconv.FormatBool(tt.all)); err != nil {
				t.Fatalf("set all flag: %v", err)
			}
			if tt.owner != "" {
				if err := cmd.Flags().Set("owner", tt.owner); err != nil {
					t.Fatalf("set owner flag: %v", err)
				}
			}
			if tt.repo != "" {
				if err := cmd.Flags().Set("repo", tt.repo); err != nil {
					t.Fatalf("set repo flag: %v", err)
				}
			}

			err := validateUpgradeArgs(cmd, tt.args)
			if (err != nil) != tt.wantError {
				t.Fatalf("validateUpgradeArgs() error = %v, wantError %v", err, tt.wantError)
			}
		})
	}
}
