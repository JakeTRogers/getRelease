package cmd

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/selector"
)

const (
	ownerTargetFlagUsage = "GitHub owner/org of the installed Package (with --repo, instead of <target>)"
	repoTargetFlagUsage  = "GitHub repository of the installed Package (with --owner, instead of <target>)"
	hostTargetFlagUsage  = "GitHub host of the installed Package (with --owner and --repo): github.com or a *.ghe.com host"
)

// addTargetFlags registers --owner, --repo and --host, the flag form of a
// Target, on cmd, completing owners and repos from installed Packages.
func addTargetFlags(cmd *cobra.Command) {
	cmd.Flags().StringP("owner", "o", "", ownerTargetFlagUsage)
	cmd.Flags().StringP("repo", "r", "", repoTargetFlagUsage)
	cmd.Flags().String("host", "", hostTargetFlagUsage)
	registerOwnerRepoHistoryCompletions(cmd, true)
}

// validateTargetArgs requires one Target, given either as a <target>
// argument or with --owner and --repo (and optionally --host), once
// checkFlagValues has passed the flags.
func validateTargetArgs(cmd *cobra.Command, args []string) error {
	if err := checkFlagValues(cmd); err != nil {
		return err
	}
	_, err := targetFromArgs(cmd, args)
	return err
}

// targetFlags is the flag form of a repository: --owner and --repo, with
// --host.
type targetFlags struct {
	owner, repo, host string
}

// named reports whether the flags name a repository, rather than leaving it
// to an argument.
func (f targetFlags) named() bool {
	return f.owner != ""
}

// readTargetFlags reads --owner, --repo and --host from cmd. It fails when
// only one of --owner and --repo is set, or when they are set and args also
// name the repository.
func readTargetFlags(cmd *cobra.Command, args []string) (targetFlags, error) {
	var f targetFlags
	f.owner, _ = cmd.Flags().GetString("owner")
	f.repo, _ = cmd.Flags().GetString("repo")
	f.host, _ = cmd.Flags().GetString("host")
	if f.owner == "" && f.repo == "" {
		return f, nil
	}
	if len(args) != 0 {
		return targetFlags{}, errors.New("name the repository either as an argument or with --owner and --repo, not both")
	}
	if f.owner == "" || f.repo == "" {
		return targetFlags{}, errors.New("--owner and --repo must be used together")
	}
	return f, nil
}

// targetFromArgs returns the Target named by the <target> argument or by the
// --owner, --repo and --host flags.
func targetFromArgs(cmd *cobra.Command, args []string) (history.Target, error) {
	flags, err := readTargetFlags(cmd, args)
	if err != nil {
		return history.Target{}, err
	}
	if flags.named() {
		return history.RepoTarget(flags.host, flags.owner, flags.repo)
	}
	if flags.host != "" {
		return history.Target{}, errors.New("--host must be used with --owner and --repo; with a <target> argument, write host/owner/repo")
	}
	if len(args) != 1 {
		return history.Target{}, fmt.Errorf("specify one installed target as a binary name, owner/repo or host/owner/repo, or with --owner and --repo (got %d arguments)", len(args))
	}
	return history.ParseTarget(args[0])
}

// openHistory opens History at its configured path.
func openHistory() (*history.History, error) {
	path, err := historyFilePath()
	if err != nil {
		return nil, fmt.Errorf("resolving history path: %w", err)
	}
	h, err := history.Open(path)
	if err != nil {
		return nil, fmt.Errorf("loading history: %w", err)
	}
	return h, nil
}

// resolveTarget returns the Package t names in h. When t is a binary name
// installed by several Packages, it asks which one was meant, and returns
// the ambiguity error when it cannot prompt.
func resolveTarget(h *history.History, t history.Target) (history.Package, error) {
	pkg, err := h.Resolve(t)
	ambiguous, ok := errors.AsType[*history.AmbiguousError](err)
	if !ok || ambiguous.Kind != history.AmbiguousBinary {
		return pkg, err
	}

	items := make([]string, len(ambiguous.Candidates))
	for i, c := range ambiguous.Candidates {
		items[i] = fmt.Sprintf("%s %s (installed %s)", ambiguous.Targets[i], c.Tag, c.InstalledAt.Format("2006-01-02"))
	}
	idx, err := selectItems(items, fmt.Sprintf("Several Packages install %s; choose one:", t.Binary))
	if errors.Is(err, selector.ErrNotInteractive) {
		return history.Package{}, ambiguous
	}
	if err != nil {
		return history.Package{}, err
	}
	return ambiguous.Candidates[idx], nil
}
