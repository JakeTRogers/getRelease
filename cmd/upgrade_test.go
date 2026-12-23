package cmd

import (
	"bytes"
	"errors"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/selector"
)

// exitStatus returns the status the process exits with when a command ends
// with err, and what is printed for err.
func exitStatus(err error) (status int, reported string) {
	if err == nil {
		return 0, ""
	}
	var out bytes.Buffer
	return reportError(&out, err), out.String()
}

// setupDryRunPackages records a Package at v1.0.0 for each of repos, in order,
// each named for how its Upgrade goes: newer has a newer Release, current is at
// the latest one, broken fails, and asking has a prompt that is cancelled.
func setupDryRunPackages(t *testing.T, repos ...string) {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(_, repo string) (*github.Release, error) {
			switch repo {
			case "newer":
				return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{{Name: "tool_linux_amd64"}}}, nil
			case "current":
				return &github.Release{TagName: "v1.0.0", Assets: []github.Asset{{Name: "tool_linux_amd64"}}}, nil
			case "asking":
				// Two equally good Assets, neither the recorded one, force a
				// prompt.
				return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{
					{Name: "tool_linux_amd64.tar.gz"},
					{Name: "tool-extended_linux_amd64.tar.gz"},
				}}, nil
			}
			return nil, errors.New("boom")
		},
	})
	selectItems = func([]string, string) (int, error) { return -1, selector.ErrCancelled }
	binDir := filepath.Join(t.TempDir(), "bin")
	setTestConfig(t, filepath.Join(t.TempDir(), "downloads"), binDir)
	var pkgs []history.Package
	for _, repo := range repos {
		path := filepath.Join(binDir, repo)
		writeExecutableFile(t, path)
		pkgs = append(pkgs, newHistoryRecord(repo, "cli", repo, "v1.0.0", "legacy-name", repo, path))
	}
	writeHistoryRecords(t, pkgs)
}

// TestUpgradeExitCode checks how upgrade --dry-run ends with --exit-code: with
// status 3 when a Package would upgrade, unless a failure (1) or a cancelled
// prompt (2) comes first. Without --exit-code, it ends as it always has.
func TestUpgradeExitCode(t *testing.T) {
	dryRun := map[string]string{"dry-run": "true"}
	exitCode := withFlag(dryRun, "exit-code", "true")
	tests := []struct {
		name string
		// repos are the Packages in History, as setupDryRunPackages names them.
		repos []string
		// args is the Target of upgrade <name>, and empty for upgrade --all.
		args  []string
		flags map[string]string
		want  int
	}{
		{name: "upgrade of a Package that would upgrade", repos: []string{"newer"}, args: []string{"newer"}, flags: exitCode, want: 3},
		{name: "upgrade of a Package at the latest Release", repos: []string{"current"}, args: []string{"current"}, flags: exitCode, want: 0},
		{name: "upgrade --all with a Package that would upgrade", repos: []string{"current", "newer"}, flags: withFlag(exitCode, "all", "true"), want: 3},
		{name: "upgrade --all with nothing to upgrade", repos: []string{"current"}, flags: withFlag(exitCode, "all", "true"), want: 0},
		{name: "upgrade --all with a failure too", repos: []string{"newer", "broken"}, flags: withFlag(exitCode, "all", "true"), want: 1},
		{name: "upgrade --all with a failure and a cancelled prompt too", repos: []string{"newer", "broken", "asking"}, flags: withFlag(exitCode, "all", "true"), want: 2},
		{name: "upgrade without --exit-code", repos: []string{"newer"}, args: []string{"newer"}, flags: dryRun, want: 0},
		{name: "upgrade --all without --exit-code", repos: []string{"current", "newer"}, flags: withFlag(dryRun, "all", "true"), want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupDryRunPackages(t, tt.repos...)

			_, _, err := runCommand(t, true, tt.args, tt.flags)
			status, reported := exitStatus(err)
			if status != tt.want {
				t.Errorf("exit status = %d (error: %v), want %d", status, err, tt.want)
			}
			// Only a failure is an error to report.
			if (reported != "") != (status == 1) {
				t.Errorf("reported %q with exit status %d, want an error reported with 1 alone", reported, status)
			}
		})
	}
}

// TestUpgradeExitCodeLeavesTheReportAlone checks that --exit-code changes how
// upgrade --dry-run ends, and nothing it prints, as text or as JSON.
func TestUpgradeExitCodeLeavesTheReportAlone(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			setupDryRunPackages(t, "current", "newer")
			flags := map[string]string{"all": "true", "dry-run": "true", "format": format}

			wantOut, wantErrOut, _ := runCommand(t, true, nil, flags)
			out, errOut, err := runCommand(t, true, nil, withFlag(flags, "exit-code", "true"))
			if status, _ := exitStatus(err); status != 3 {
				t.Fatalf("exit status = %d (error: %v), want 3", status, err)
			}
			if out != wantOut || errOut != wantErrOut {
				t.Errorf("with --exit-code, stdout =\n%s\nstderr = %q\nwant\n%s\nstderr = %q", out, errOut, wantOut, wantErrOut)
			}
		})
	}
}

func TestValidateUpgradeArgs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		args      []string
		all       bool
		owner     string
		repo      string
		dryRun    bool
		exitCode  bool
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
		{name: "exit code with dry run", args: []string{"k9s"}, dryRun: true, exitCode: true},
		{name: "all with exit code and dry run", all: true, dryRun: true, exitCode: true},
		{name: "exit code without dry run", args: []string{"k9s"}, exitCode: true, wantError: true},
		{name: "all with exit code without dry run", all: true, exitCode: true, wantError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cmd := &cobra.Command{Use: "upgrade"}
			addUpgradeFlags(cmd)

			for name, value := range map[string]bool{"all": tt.all, "dry-run": tt.dryRun, "exit-code": tt.exitCode} {
				if err := cmd.Flags().Set(name, strconv.FormatBool(value)); err != nil {
					t.Fatalf("set %s flag: %v", name, err)
				}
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
