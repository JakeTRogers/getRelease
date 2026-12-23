package cmd

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/config"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/history/historytest"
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
	if !reflect.DeepEqual(got, want) {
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
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("completeReposFromPackages() = %v, want %v", got, want)
	}

	got = completeReposFromPackages(records, "", "b")
	want = []string{"beta\tcli, ops"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("completeReposFromPackages() without owner = %v, want %v", got, want)
	}
}

func TestHistoryRemoveCommandTargetCompletion(t *testing.T) {
	useTestCommandDeps(t, nil)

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
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("historyRemoveCmd ValidArgsFunction = %v, want %v", got, want)
	}
}

func TestCompleteConfigKeys(t *testing.T) {
	t.Parallel()

	got, directive := completeConfigKeys(&cobra.Command{}, nil, "")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("completeConfigKeys() directive = %v, want %v", directive, cobra.ShellCompDirectiveNoFileComp)
	}
	if len(got) != len(config.Keys()) {
		t.Fatalf("completeConfigKeys() returned %d completions, want %d", len(got), len(config.Keys()))
	}

	got, _ = completeConfigKeys(&cobra.Command{}, nil, "asset")
	want := []string{
		"assetPreferences.os\toverride detected OS for asset matching",
		"assetPreferences.arch\toverride detected architecture for asset matching",
		"assetPreferences.formats\tpreferred archive formats in priority order",
		"assetPreferences.excludePatterns\tglob patterns for asset names to exclude",
	}
	if !reflect.DeepEqual(got, want) {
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
		if len(got) != len(config.Keys()) {
			t.Fatalf("%s ValidArgsFunction returned %d completions, want %d", cmd.Name(), len(got), len(config.Keys()))
		}
	}

	got, _ := configSetCmd.ValidArgsFunction(configSetCmd, []string{"downloadDir"}, "")
	if len(got) != 0 {
		t.Fatalf("configSetCmd ValidArgsFunction with key already given = %v, want no completions", got)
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
	useTestCommandDeps(t, nil)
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
	addUpgradeFlags(cmd)

	got, directive := completeInstalledTargets(cmd, nil, "")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("completeInstalledTargets() directive = %v, want %v", directive, cobra.ShellCompDirectiveNoFileComp)
	}
	want := []string{"tool\tcli/tool", "cli/tool\ttool"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("completeInstalledTargets() = %v, want %v", got, want)
	}

	if err := cmd.Flags().Set("all", "true"); err != nil {
		t.Fatalf("set all flag: %v", err)
	}
	got, _ = completeInstalledTargets(cmd, nil, "")
	if len(got) != 0 {
		t.Fatalf("completeInstalledTargets() with --all = %v, want no completions", got)
	}

	byRepo := &cobra.Command{}
	addUpgradeFlags(byRepo)
	if err := byRepo.Flags().Set("owner", "cli"); err != nil {
		t.Fatalf("set owner flag: %v", err)
	}
	got, _ = completeInstalledTargets(byRepo, nil, "")
	if len(got) != 0 {
		t.Fatalf("completeInstalledTargets() with --owner = %v, want no completions", got)
	}
}

func TestCompleteRepoArg(t *testing.T) {
	useTestCommandDeps(t, nil)
	writeHistoryRecords(t, []history.Package{
		newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool", "tool", filepath.Join(t.TempDir(), "bin", "tool")),
		newHistoryRecord("rec2", "sharkdp", "bat", "v1.0.0", "bat", "bat", filepath.Join(t.TempDir(), "bin", "bat")),
	})

	newCmd := func() *cobra.Command {
		cmd := &cobra.Command{}
		addInstallFlags(cmd)
		return cmd
	}

	got, directive := completeRepoArg(newCmd(), nil, "")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("completeRepoArg() directive = %v, want %v", directive, cobra.ShellCompDirectiveNoFileComp)
	}
	// Records whose binaries are no longer on disk are still suggested:
	// installing a repository does not need a previous install.
	want := []string{"cli/tool\ttool", "sharkdp/bat\tbat"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("completeRepoArg() = %v, want %v", got, want)
	}

	got, _ = completeRepoArg(newCmd(), nil, "Shark")
	if want := []string{"sharkdp/bat\tbat"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("completeRepoArg(Shark) = %v, want %v", got, want)
	}

	// An install takes several repositories, so it goes on suggesting those no
	// argument names yet, in whatever form; list takes one.
	got, _ = rootCmd.ValidArgsFunction(rootCmd, []string{"https://github.com/CLI/tool"}, "")
	if want := []string{"sharkdp/bat\tbat"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("install completion after cli/tool = %v, want %v", got, want)
	}
	if got, _ := rootCmd.ValidArgsFunction(rootCmd, []string{"cli/tool@v1.0.0", "sharkdp/bat"}, ""); len(got) != 0 {
		t.Fatalf("install completion after every Package = %v, want no completions", got)
	}
	if got, _ := listCmd.ValidArgsFunction(listCmd, []string{"cli/tool"}, ""); len(got) != 0 {
		t.Fatalf("list completion after an argument = %v, want no completions", got)
	}
	for _, complete := range []cobra.CompletionFunc{completeRepoArg, completeRepoArgs} {
		for _, flag := range []string{"owner", "repo", "url"} {
			cmd := newCmd()
			if err := cmd.Flags().Set(flag, "x"); err != nil {
				t.Fatalf("set %s flag: %v", flag, err)
			}
			if got, _ := complete(cmd, nil, ""); len(got) != 0 {
				t.Fatalf("completion with --%s = %v, want no completions", flag, got)
			}
		}
	}
}

func TestInstalledTargetCommandCompletions(t *testing.T) {
	useTestCommandDeps(t, nil)

	presentPath := filepath.Join(t.TempDir(), "bin", "tool")
	writeExecutableFile(t, presentPath)
	writeHistoryRecords(t, []history.Package{
		newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool", "tool", presentPath),
		newHistoryRecord("rec2", "cli", "missing", "v1.0.0", "missing", "missing", filepath.Join(t.TempDir(), "bin", "missing")),
		// A Binary that cannot be examined may well be there.
		newHistoryRecord("rec3", "cli", "locked", "v1.0.0", "locked", "locked", historytest.UnexaminablePath(t)),
	})

	for _, tt := range []struct {
		name string
		cmd  *cobra.Command
	}{
		{name: "upgrade", cmd: upgradeCmd},
		{name: "pin", cmd: pinCmd},
		{name: "unpin", cmd: unpinCmd},
		{name: "uninstall", cmd: uninstallCmd},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, directive := tt.cmd.ValidArgsFunction(tt.cmd, nil, "")
			if directive != cobra.ShellCompDirectiveNoFileComp {
				t.Fatalf("%s ValidArgsFunction directive = %v, want %v", tt.name, directive, cobra.ShellCompDirectiveNoFileComp)
			}

			want := []string{"locked\tcli/locked", "tool\tcli/tool", "cli/locked\tlocked", "cli/tool\ttool"}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s ValidArgsFunction = %v, want %v", tt.name, got, want)
			}
		})
	}
}

func TestInstalledTargetCompletionOffersEveryResolvableTarget(t *testing.T) {
	useTestCommandDeps(t, nil)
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
	addUpgradeFlags(cmd)
	got, _ := completeInstalledTargets(cmd, nil, "")
	want := []string{
		"helper\tgithub.com/acme/tool",
		"solo\t2 Packages",
		"tool\t2 Packages",
		"tool-ghe\tacme.ghe.com/acme/tool",
		"acme.ghe.com/acme/solo\tsolo",
		"acme.ghe.com/acme/tool\ttool-ghe",
		"github.com/acme/tool\thelper, tool",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("completeInstalledTargets() =\n%v\nwant\n%v", got, want)
	}
}
