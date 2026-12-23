package cmd

import (
	"fmt"
	"slices"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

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

// checkFlagValues refuses a flag that was given an empty value, as an unset
// shell variable gives it. The commands take an empty value for a flag that was
// not given, and would go on without it. The Args function of a command whose
// flags take text calls this first, so that no other check speaks before it. A
// flag for which empty means something, as --format does, holds what it means
// by then, and passes.
func checkFlagValues(cmd *cobra.Command) error {
	var err error
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if err == nil && f.Changed && hasEmptyValue(f) {
			err = fmt.Errorf("--%s was given an empty value; give it a value or leave it out", f.Name)
		}
	})
	return err
}

// hasEmptyValue reports whether f holds an empty value, or has one among its
// values when it can be repeated. It asks the flag itself for those, since
// GetStringArray returns none for a single empty one.
func hasEmptyValue(f *pflag.Flag) bool {
	if values, ok := f.Value.(pflag.SliceValue); ok {
		return slices.Contains(values.GetSlice(), "")
	}
	return f.Value.String() == ""
}
