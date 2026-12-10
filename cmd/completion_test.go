package cmd

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/JakeTRogers/getRelease/internal/history"
	"github.com/spf13/cobra"
)

func TestCompleteOwnersFromPackages(t *testing.T) {
	t.Parallel()

	records := []history.Package{
		{Owner: "cli", Repo: "alpha"},
		{Owner: "cli", Repo: "beta"},
		{Owner: "ops", Repo: "gamma"},
	}

	got := completeOwnersFromPackages(records, "cl")
	want := []string{"cli\t2 installs"}
	if !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("completeOwnersFromPackages() = %v, want %v", got, want)
	}
}

func TestCompleteReposFromPackages(t *testing.T) {
	t.Parallel()

	records := []history.Package{
		{Owner: "cli", Repo: "alpha"},
		{Owner: "cli", Repo: "beta"},
		{Owner: "ops", Repo: "beta"},
	}

	got := completeReposFromPackages(records, "cli", "b")
	want := []string{"beta\tcli"}
	if !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("completeReposFromPackages() = %v, want %v", got, want)
	}

	got = completeReposFromPackages(records, "", "b")
	want = []string{"beta\tcli, ops"}
	if !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("completeReposFromPackages() without owner = %v, want %v", got, want)
	}
}

func TestCompleteConfigShowFormatValues(t *testing.T) {
	t.Parallel()

	got, directive := completeConfigShowFormatValues(&cobra.Command{}, nil, "")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("completeConfigShowFormatValues() directive = %v, want %v", directive, cobra.ShellCompDirectiveNoFileComp)
	}
	want := []string{
		"yaml\tYAML output",
		"json\tmachine-readable JSON output",
	}
	if !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("completeConfigShowFormatValues() = %v, want %v", got, want)
	}
}

func TestCompleteOutputFormatValues(t *testing.T) {
	t.Parallel()

	got, directive := completeOutputFormatValues(&cobra.Command{}, nil, "")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("completeOutputFormatValues() directive = %v, want %v", directive, cobra.ShellCompDirectiveNoFileComp)
	}

	want := []string{
		"text\thuman-readable output",
		"json\tmachine-readable JSON output",
	}
	if !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("completeOutputFormatValues() = %v, want %v", got, want)
	}

	got, _ = completeOutputFormatValues(&cobra.Command{}, nil, "j")
	want = []string{"json\tmachine-readable JSON output"}
	if !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("completeOutputFormatValues() prefix = %v, want %v", got, want)
	}
}

func TestHistoryRemoveCommandTargetCompletion(t *testing.T) {
	useTestCommandDeps(t, nil)
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))

	presentPath := filepath.Join(t.TempDir(), "bin", "tool")
	writeExecutableFile(t, presentPath)
	writeHistoryRecords(t, []history.Package{
		newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool", "tool", presentPath),
		newHistoryRecord("rec2", "cli", "missing", "v1.0.0", "missing", "missing", filepath.Join(t.TempDir(), "bin", "missing")),
	})

	got, directive := historyRemoveCmd.ValidArgsFunction(historyRemoveCmd, nil, "")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("historyRemoveCmd ValidArgsFunction directive = %v, want %v", directive, cobra.ShellCompDirectiveNoFileComp)
	}

	want := []string{
		"missing\tcli/missing",
		"tool\tcli/tool",
		"cli/missing\tmissing",
		"cli/tool\ttool",
		"rec1\tcli/tool@v1.0.0",
		"rec2\tcli/missing@v1.0.0",
	}
	if !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("historyRemoveCmd ValidArgsFunction = %v, want %v", got, want)
	}
}

func TestCompleteConfigKeys(t *testing.T) {
	t.Parallel()

	got, directive := completeConfigKeys(&cobra.Command{}, nil, "")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("completeConfigKeys() directive = %v, want %v", directive, cobra.ShellCompDirectiveNoFileComp)
	}
	if len(got) != len(configKeys) {
		t.Fatalf("completeConfigKeys() returned %d completions, want %d", len(got), len(configKeys))
	}

	got, _ = completeConfigKeys(&cobra.Command{}, nil, "asset")
	want := []string{
		"assetPreferences.os\toverride detected OS for asset matching",
		"assetPreferences.arch\toverride detected architecture for asset matching",
		"assetPreferences.formats\tpreferred archive formats in priority order",
		"assetPreferences.excludePatterns\tglob patterns for asset names to exclude",
	}
	if !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("completeConfigKeys() prefix = %v, want %v", got, want)
	}
}

func TestConfigGetSetResetCommandKeyCompletion(t *testing.T) {
	t.Parallel()

	for _, cmd := range []*cobra.Command{configGetCmd, configSetCmd, configResetCmd} {
		got, directive := cmd.ValidArgsFunction(cmd, nil, "")
		if directive != cobra.ShellCompDirectiveNoFileComp {
			t.Fatalf("%s ValidArgsFunction directive = %v, want %v", cmd.Name(), directive, cobra.ShellCompDirectiveNoFileComp)
		}
		if len(got) != len(configKeys) {
			t.Fatalf("%s ValidArgsFunction returned %d completions, want %d", cmd.Name(), len(got), len(configKeys))
		}
	}

	got, _ := configSetCmd.ValidArgsFunction(configSetCmd, []string{"downloadDir"}, "")
	if len(got) != 0 {
		t.Fatalf("configSetCmd ValidArgsFunction with key already given = %v, want no completions", got)
	}
}

func TestCompleteHistoryListSortValues(t *testing.T) {
	t.Parallel()

	got, directive := completeHistoryListSortValues(&cobra.Command{}, nil, "")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("completeHistoryListSortValues() directive = %v, want %v", directive, cobra.ShellCompDirectiveNoFileComp)
	}

	want := []string{
		"binary\tsort by installed binary name",
		"owner\tsort by repository owner",
		"repo\tsort by repository name",
		"installed\tsort by installed date, oldest first",
		"updated\tsort by last update, oldest first",
	}
	if !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("completeHistoryListSortValues() = %v, want %v", got, want)
	}

	got, directive = completeHistoryListSortValues(&cobra.Command{}, nil, "re")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("completeHistoryListSortValues() prefix directive = %v, want %v", directive, cobra.ShellCompDirectiveNoFileComp)
	}

	want = []string{"repo\tsort by repository name"}
	if !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("completeHistoryListSortValues() prefix = %v, want %v", got, want)
	}
}

func TestCompletePinLevels(t *testing.T) {
	t.Parallel()

	got, directive := completePinLevels(&cobra.Command{}, nil, "m")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("completePinLevels() directive = %v, want %v", directive, cobra.ShellCompDirectiveNoFileComp)
	}

	want := []string{
		"minor\tallow patch updates within current minor",
		"major\tallow minor and patch updates within current major",
	}
	if !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("completePinLevels() = %v, want %v", got, want)
	}
}

func TestCompletePinLevelsAllValues(t *testing.T) {
	t.Parallel()

	got, directive := completePinLevels(&cobra.Command{}, nil, "")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("completePinLevels() directive = %v, want %v", directive, cobra.ShellCompDirectiveNoFileComp)
	}

	want := []string{
		"patch\tlock to current exact release",
		"minor\tallow patch updates within current minor",
		"major\tallow minor and patch updates within current major",
	}
	if !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("completePinLevels() = %v, want %v", got, want)
	}
}

func TestRootHasCompletionCommand(t *testing.T) {
	t.Parallel()

	for _, cmd := range rootCmd.Commands() {
		if cmd.Name() == "completion" {
			return
		}
	}

	t.Fatal("root command is missing Cobra completion command")
}

func TestLoadHistoryRecordsForCompletionAndInstalledTargets(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
	presentPath := filepath.Join(t.TempDir(), "bin", "tool")
	writeExecutableFile(t, presentPath)
	writeHistoryRecords(t, []history.Package{
		newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool", "tool", presentPath),
		newHistoryRecord("rec2", "cli", "missing", "v1.0.0", "missing", "missing", filepath.Join(t.TempDir(), "bin", "missing")),
	})

	present := completionPackages(true)
	if len(present) != 1 || present[0].Repo != "tool" {
		t.Fatalf("completionPackages(true) = %+v, want only installed record", present)
	}

	cmd := &cobra.Command{}
	cmd.Flags().Bool("all", false, "")

	got, directive := completeInstalledUpgradeTargets(cmd, nil, "")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("completeInstalledUpgradeTargets() directive = %v, want %v", directive, cobra.ShellCompDirectiveNoFileComp)
	}
	want := []string{"tool\tcli/tool", "cli/tool\ttool"}
	if !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("completeInstalledUpgradeTargets() = %v, want %v", got, want)
	}

	if err := cmd.Flags().Set("all", "true"); err != nil {
		t.Fatalf("set all flag: %v", err)
	}
	got, _ = completeInstalledUpgradeTargets(cmd, nil, "")
	if len(got) != 0 {
		t.Fatalf("completeInstalledUpgradeTargets() with --all = %v, want no completions", got)
	}

	byRepo := &cobra.Command{}
	byRepo.Flags().String("owner", "", "")
	byRepo.Flags().String("repo", "", "")
	if err := byRepo.Flags().Set("owner", "cli"); err != nil {
		t.Fatalf("set owner flag: %v", err)
	}
	got, _ = completeInstalledUpgradeTargets(byRepo, nil, "")
	if len(got) != 0 {
		t.Fatalf("completeInstalledUpgradeTargets() with --owner = %v, want no completions", got)
	}
}

func TestCompleteRepoArg(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
	writeHistoryRecords(t, []history.Package{
		newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool", "tool", filepath.Join(t.TempDir(), "bin", "tool")),
		newHistoryRecord("rec2", "sharkdp", "bat", "v1.0.0", "bat", "bat", filepath.Join(t.TempDir(), "bin", "bat")),
	})

	newCmd := func() *cobra.Command {
		cmd := &cobra.Command{}
		cmd.Flags().String("owner", "", "")
		cmd.Flags().String("repo", "", "")
		cmd.Flags().String("url", "", "")
		return cmd
	}

	got, directive := completeRepoArg(newCmd(), nil, "")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("completeRepoArg() directive = %v, want %v", directive, cobra.ShellCompDirectiveNoFileComp)
	}
	// Records whose binaries are no longer on disk are still suggested:
	// installing a repository does not need a previous install.
	want := []string{"cli/tool\ttool", "sharkdp/bat\tbat"}
	if !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("completeRepoArg() = %v, want %v", got, want)
	}

	got, _ = completeRepoArg(newCmd(), nil, "Shark")
	if want := []string{"sharkdp/bat\tbat"}; !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("completeRepoArg(Shark) = %v, want %v", got, want)
	}

	if got, _ := completeRepoArg(newCmd(), []string{"cli/tool"}, ""); len(got) != 0 {
		t.Fatalf("completeRepoArg() after an argument = %v, want no completions", got)
	}
	for _, flag := range []string{"owner", "repo", "url"} {
		cmd := newCmd()
		if err := cmd.Flags().Set(flag, "x"); err != nil {
			t.Fatalf("set %s flag: %v", flag, err)
		}
		if got, _ := completeRepoArg(cmd, nil, ""); len(got) != 0 {
			t.Fatalf("completeRepoArg() with --%s = %v, want no completions", flag, got)
		}
	}
}

func TestPinAndUnpinCommandTargetCompletions(t *testing.T) {
	useTestCommandDeps(t, nil)
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))

	presentPath := filepath.Join(t.TempDir(), "bin", "tool")
	writeExecutableFile(t, presentPath)
	writeHistoryRecords(t, []history.Package{
		newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool", "tool", presentPath),
		newHistoryRecord("rec2", "cli", "missing", "v1.0.0", "missing", "missing", filepath.Join(t.TempDir(), "bin", "missing")),
	})

	for _, tt := range []struct {
		name string
		cmd  *cobra.Command
	}{
		{name: "pin", cmd: pinCmd},
		{name: "unpin", cmd: unpinCmd},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, directive := tt.cmd.ValidArgsFunction(tt.cmd, nil, "")
			if directive != cobra.ShellCompDirectiveNoFileComp {
				t.Fatalf("%s ValidArgsFunction directive = %v, want %v", tt.name, directive, cobra.ShellCompDirectiveNoFileComp)
			}

			want := []string{"tool\tcli/tool", "cli/tool\ttool"}
			if !reflect.DeepEqual([]string(got), want) {
				t.Fatalf("%s ValidArgsFunction = %v, want %v", tt.name, got, want)
			}
		})
	}
}

func TestInstalledTargetCompletionOffersEveryResolvableTarget(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
	bin := t.TempDir()
	for _, name := range []string{"tool", "tool-ghe", "solo", "helper"} {
		writeExecutableFile(t, filepath.Join(bin, name))
	}
	public := newHistoryRecord("pub", "acme", "tool", "v1.0.0", "tool", "tool", filepath.Join(bin, "tool"))
	public.Binaries = append(public.Binaries, history.Binary{Name: "helper", InstalledAs: "helper", InstallPath: filepath.Join(bin, "helper")})
	ghe := newHistoryRecord("ghe", "acme", "tool", "v1.0.0", "tool", "tool-ghe", filepath.Join(bin, "tool-ghe"))
	ghe.Host = "acme.ghe.com"
	solo := newHistoryRecord("solo", "acme", "solo", "v1.0.0", "solo", "solo", filepath.Join(bin, "solo"))
	solo.Host = "acme.ghe.com"
	// Not installed, so not offered, but its binary name still makes "solo"
	// ask which Package was meant.
	gone := newHistoryRecord("gone", "ops", "solo", "v1.0.0", "solo", "solo", filepath.Join(bin, "gone"))
	writeHistoryRecords(t, []history.Package{public, ghe, solo, gone})

	cmd := &cobra.Command{}
	addUpgradeTestFlags(cmd)
	got, _ := completeInstalledUpgradeTargets(cmd, nil, "")
	want := []string{
		"helper\tgithub.com/acme/tool",
		"solo\t2 Packages",
		"tool\t2 Packages",
		"tool-ghe\tacme.ghe.com/acme/tool",
		"acme.ghe.com/acme/solo\tsolo",
		"acme.ghe.com/acme/tool\ttool-ghe",
		"github.com/acme/tool\thelper, tool",
	}
	if !reflect.DeepEqual([]string(got), want) {
		t.Fatalf("completeInstalledUpgradeTargets() =\n%v\nwant\n%v", got, want)
	}
}
