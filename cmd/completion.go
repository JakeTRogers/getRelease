package cmd

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/history"
)

func mustRegisterFlagCompletion(cmd *cobra.Command, flagName string, fn cobra.CompletionFunc) {
	if err := cmd.RegisterFlagCompletionFunc(flagName, fn); err != nil {
		panic(fmt.Sprintf("registering completion for %s %q: %v", cmd.CommandPath(), flagName, err))
	}
}

func registerOwnerRepoHistoryCompletions(cmd *cobra.Command, presentOnly bool) {
	mustRegisterFlagCompletion(cmd, "owner", func(cmd *cobra.Command, _ []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
		return completeOwnersFromPackages(completionPackages(presentOnly), toComplete), cobra.ShellCompDirectiveNoFileComp
	})

	mustRegisterFlagCompletion(cmd, "repo", func(cmd *cobra.Command, _ []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
		owner, _ := cmd.Flags().GetString("owner")
		return completeReposFromPackages(completionPackages(presentOnly), owner, toComplete), cobra.ShellCompDirectiveNoFileComp
	})
}

// completeRepoArg is the ValidArgsFunction for commands that take a
// repository argument: it suggests a Target for every Package in install
// history, unless a repository is already given.
func completeRepoArg(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	for _, flag := range []string{"owner", "repo", "url"} {
		if value, _ := cmd.Flags().GetString(flag); value != "" {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
	}

	h := loadHistoryForCompletion()
	if h == nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return completeRepoTargets(h, h.Packages(), toComplete), cobra.ShellCompDirectiveNoFileComp
}

// completeRepoTargets suggests, for each of pkgs, the Target that names it
// alone in h, described by its binaries.
func completeRepoTargets(h *history.History, pkgs []history.Package, toComplete string) []cobra.Completion {
	descriptions := make(map[string]string)
	for _, p := range pkgs {
		if p.Owner == "" || p.Repo == "" {
			continue
		}
		descriptions[h.TargetFor(p)] = describePackageBinaries(p)
	}

	var completions []cobra.Completion
	for _, target := range sortedKeys(descriptions) {
		if matchesCompletion(target, toComplete) {
			completions = append(completions, cobra.CompletionWithDesc(target, descriptions[target]))
		}
	}
	return completions
}

// completeBinaryTargets suggests every binary name of pkgs as a Target,
// described by the Package it resolves to in h, or by how many Packages it
// would ask to choose between.
func completeBinaryTargets(h *history.History, pkgs []history.Package, toComplete string) []cobra.Completion {
	names := make(map[string]struct{})
	for _, p := range pkgs {
		for _, name := range p.BinaryNames() {
			names[name] = struct{}{}
		}
	}

	var completions []cobra.Completion
	for _, name := range sortedKeys(names) {
		if !matchesCompletion(name, toComplete) {
			continue
		}
		pkg, err := h.Resolve(history.Target{Binary: name})
		if ambiguous, ok := errors.AsType[*history.AmbiguousError](err); ok {
			completions = append(completions, cobra.CompletionWithDesc(name, fmt.Sprintf("%d Packages", len(ambiguous.Candidates))))
			continue
		}
		if err == nil {
			completions = append(completions, cobra.CompletionWithDesc(name, h.TargetFor(pkg)))
		}
	}
	return completions
}

// completeInstalledUpgradeTargets suggests a Target for every installed
// Package: each binary name, then each owner/repo.
func completeInstalledUpgradeTargets(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	if upgradeAll, _ := cmd.Flags().GetBool("all"); upgradeAll {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	for _, flag := range []string{"owner", "repo", "host"} {
		if value, _ := cmd.Flags().GetString(flag); value != "" {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
	}

	h := loadHistoryForCompletion()
	if h == nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	installed := h.Installed()
	return append(completeBinaryTargets(h, installed, toComplete), completeRepoTargets(h, installed, toComplete)...), cobra.ShellCompDirectiveNoFileComp
}

// loadHistoryForCompletion returns History, or nil when it cannot be read.
func loadHistoryForCompletion() *history.History {
	h, err := openHistory()
	if err != nil {
		return nil
	}
	return h
}

// completionPackages returns the Packages in History, only those still
// installed when presentOnly is set.
func completionPackages(presentOnly bool) []history.Package {
	h := loadHistoryForCompletion()
	switch {
	case h == nil:
		return nil
	case presentOnly:
		return h.Installed()
	default:
		return h.Packages()
	}
}

func completeOwnersFromPackages(pkgs []history.Package, toComplete string) []cobra.Completion {
	counts := make(map[string]int)
	for _, pkg := range pkgs {
		if pkg.Owner == "" {
			continue
		}
		counts[pkg.Owner]++
	}

	owners := sortedKeys(counts)
	completions := make([]cobra.Completion, 0, len(owners))
	for _, owner := range owners {
		if !matchesCompletion(owner, toComplete) {
			continue
		}
		desc := "1 install"
		if counts[owner] != 1 {
			desc = fmt.Sprintf("%d installs", counts[owner])
		}
		completions = append(completions, cobra.CompletionWithDesc(owner, desc))
	}

	return completions
}

func completeReposFromPackages(pkgs []history.Package, owner, toComplete string) []cobra.Completion {
	ownersByRepo := make(map[string]map[string]struct{})
	for _, pkg := range pkgs {
		if pkg.Repo == "" {
			continue
		}
		if owner != "" && !strings.EqualFold(pkg.Owner, owner) {
			continue
		}
		if ownersByRepo[pkg.Repo] == nil {
			ownersByRepo[pkg.Repo] = make(map[string]struct{})
		}
		ownersByRepo[pkg.Repo][pkg.Owner] = struct{}{}
	}

	repos := sortedKeys(ownersByRepo)
	completions := make([]cobra.Completion, 0, len(repos))
	for _, repo := range repos {
		if !matchesCompletion(repo, toComplete) {
			continue
		}

		owners := sortedKeys(ownersByRepo[repo])
		desc := strings.Join(owners, ", ")
		if desc == "" {
			completions = append(completions, cobra.Completion(repo))
			continue
		}
		completions = append(completions, cobra.CompletionWithDesc(repo, desc))
	}

	return completions
}

// completeHistoryRemoveTargets is history remove's ValidArgsFunction. It
// suggests a Target for every Package, then every record ID. Unlike
// completeInstalledUpgradeTargets it also offers Packages no longer on disk,
// which are what history remove is often used to clean up.
func completeHistoryRemoveTargets(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	h := loadHistoryForCompletion()
	if h == nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	pkgs := h.Packages()
	completions := append(completeBinaryTargets(h, pkgs, toComplete), completeRepoTargets(h, pkgs, toComplete)...)
	idDescriptions := make(map[string]string)
	for _, p := range pkgs {
		if p.ID != "" {
			idDescriptions[p.ID] = p.Label() + "@" + p.Tag
		}
	}
	for _, id := range sortedKeys(idDescriptions) {
		if matchesCompletion(id, toComplete) {
			completions = append(completions, cobra.CompletionWithDesc(id, idDescriptions[id]))
		}
	}
	return completions, cobra.ShellCompDirectiveNoFileComp
}

func completeHistoryListSortValues(_ *cobra.Command, _ []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	options := []struct {
		value       string
		description string
	}{
		{value: historyListSortBinary, description: "sort by installed binary name"},
		{value: historyListSortOwner, description: "sort by repository owner"},
		{value: historyListSortRepo, description: "sort by repository name"},
		{value: historyListSortInstalled, description: "sort by installed date, oldest first"},
		{value: historyListSortUpdated, description: "sort by last update, oldest first"},
	}

	completions := make([]cobra.Completion, 0, len(options))
	for _, option := range options {
		if !matchesCompletion(option.value, toComplete) {
			continue
		}
		completions = append(completions, cobra.CompletionWithDesc(option.value, option.description))
	}

	return completions, cobra.ShellCompDirectiveNoFileComp
}

func completeOutputFormatValues(_ *cobra.Command, _ []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	options := []struct {
		value       string
		description string
	}{
		{value: "text", description: "human-readable output"},
		{value: "json", description: "machine-readable JSON output"},
	}

	completions := make([]cobra.Completion, 0, len(options))
	for _, option := range options {
		if !matchesCompletion(option.value, toComplete) {
			continue
		}
		completions = append(completions, cobra.CompletionWithDesc(option.value, option.description))
	}

	return completions, cobra.ShellCompDirectiveNoFileComp
}

func completeConfigShowFormatValues(_ *cobra.Command, _ []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	options := []struct {
		value       string
		description string
	}{
		{value: "yaml", description: "YAML output"},
		{value: "json", description: "machine-readable JSON output"},
	}

	completions := make([]cobra.Completion, 0, len(options))
	for _, option := range options {
		if !matchesCompletion(option.value, toComplete) {
			continue
		}
		completions = append(completions, cobra.CompletionWithDesc(option.value, option.description))
	}

	return completions, cobra.ShellCompDirectiveNoFileComp
}

func completePinLevels(_ *cobra.Command, _ []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	options := []struct {
		value       string
		description string
	}{
		{value: "patch", description: "lock to current exact release"},
		{value: "minor", description: "allow patch updates within current minor"},
		{value: "major", description: "allow minor and patch updates within current major"},
	}

	completions := make([]cobra.Completion, 0, len(options))
	for _, option := range options {
		if !matchesCompletion(option.value, toComplete) {
			continue
		}
		completions = append(completions, cobra.CompletionWithDesc(option.value, option.description))
	}

	return completions, cobra.ShellCompDirectiveNoFileComp
}

func completeConfigKeys(_ *cobra.Command, _ []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	completions := make([]cobra.Completion, 0, len(configKeys))
	for _, option := range configKeys {
		if !matchesCompletion(option.value, toComplete) {
			continue
		}
		completions = append(completions, cobra.CompletionWithDesc(option.value, option.description))
	}

	return completions, cobra.ShellCompDirectiveNoFileComp
}

// completeConfigKeyArg is the ValidArgsFunction shared by config
// get/set/reset. It only ever completes the first positional (the key);
// config set's second positional (the value) is intentionally left
// uncompleted (freeform/typed, no clean enumeration source).
func completeConfigKeyArg(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return completeConfigKeys(cmd, args, toComplete)
}

// describePackageBinaries describes a Package by its binary names.
func describePackageBinaries(p history.Package) string {
	names := p.BinaryNames()
	if len(names) == 0 {
		return "installed package"
	}
	return strings.Join(names, ", ")
}

func matchesCompletion(value, prefix string) bool {
	return strings.HasPrefix(strings.ToLower(value), strings.ToLower(prefix))
}

func sortedKeys[T any](values map[string]T) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
