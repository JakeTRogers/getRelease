package cmd

import "github.com/spf13/cobra"

// addRepoFlags registers the flag form of a repository on cmd: --owner and
// --repo, or --url, with --host and --tag. A URL names its own owner, repo
// and host, so --url excludes the other three. tagUsage says what --tag
// selects.
func addRepoFlags(cmd *cobra.Command, tagUsage string) {
	cmd.Flags().StringP("owner", "o", "", "GitHub owner/org name")
	cmd.Flags().StringP("repo", "r", "", "GitHub repository name")
	cmd.Flags().StringP("url", "u", "", "GitHub repository URL (https or git@host:owner/repo)")
	cmd.Flags().String("host", "", hostFlagUsage)
	cmd.Flags().StringP("tag", "t", "", tagUsage)
	for _, flag := range []string{"owner", "repo", "host"} {
		cmd.MarkFlagsMutuallyExclusive("url", flag)
	}
	registerOwnerRepoHistoryCompletions(cmd, false)
}

// addCooldownFlag registers --cooldown, which overrides the configured
// Cooldown.
func addCooldownFlag(cmd *cobra.Command) {
	cmd.Flags().Int("cooldown", 0, "minimum release age in days (overrides config; 0 disables)")
}
