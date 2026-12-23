package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/JakeTRogers/getRelease/v2/internal/history"
)

// namingFlags returns, for each command that has any, the flags whose value
// names something: every flag that takes text, but for those that take one of
// a few values. The keys are the arguments that name the command.
func namingFlags() map[string][]string {
	found := make(map[string][]string)
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		command := strings.TrimSpace(strings.TrimPrefix(c.CommandPath(), rootCmd.Name()))
		c.Flags().VisitAll(func(f *pflag.Flag) {
			if _, ok := f.Value.(*enumFlag); !ok && strings.HasPrefix(f.Value.Type(), "string") {
				found[command] = append(found[command], f.Name)
			}
		})
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(rootCmd)
	return found
}

// TestEmptyFlagValueIsRefused gives each flag that names something an empty
// value, on every command that has it, where the command would do its work
// without the flag. The command fails, naming the flag, and does nothing.
func TestEmptyFlagValueIsRefused(t *testing.T) {
	unseen := map[string]bool{"tag": true, "host": true, "url": true, "owner": true, "repo": true, "install-as": true, "asset": true, "binary": true}
	for command, flags := range namingFlags() {
		for _, flag := range flags {
			delete(unseen, flag)
			args := append(strings.Fields(command), "cli/tool", "--"+flag, "")
			t.Run(strings.Join(args, " "), func(t *testing.T) {
				useTestCommandDeps(t, nil)
				dir := t.TempDir()
				downloadDir, binary := filepath.Join(dir, "downloads"), filepath.Join(dir, "bin", "tool")
				setTestConfig(t, downloadDir, filepath.Dir(binary))
				writeExecutableFile(t, binary)
				historyPath := writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", binary)})
				before, err := os.ReadFile(historyPath)
				if err != nil {
					t.Fatal(err)
				}

				_, err = executeRoot(t, args...)
				if want := "--" + flag + " was given an empty value"; err == nil || !strings.HasPrefix(err.Error(), want) {
					t.Errorf("getRelease %q error = %v, want %q", args, err, want)
				}
				if status, _ := exitStatus(err); status != 1 {
					t.Errorf("exit status = %d, want 1", status)
				}
				if _, err := os.Stat(downloadDir); err == nil {
					t.Error("the download directory was created")
				}
				if _, err := os.Stat(binary); err != nil {
					t.Errorf("the Binary installed before: %v", err)
				}
				if after, err := os.ReadFile(historyPath); err != nil || !bytes.Equal(after, before) {
					t.Errorf("History = %s (error: %v), want it left at %s", after, err, before)
				}
			})
		}
	}
	for flag := range unseen {
		t.Errorf("no command has --%s", flag)
	}
}

// TestEmptyFlagValueIsNamedBeforeAnythingElse checks that the error is about
// the empty flag where the command line has something else wrong with it too,
// or would have if the empty flag counted as given or as left out.
func TestEmptyFlagValueIsNamedBeforeAnythingElse(t *testing.T) {
	tests := []struct {
		name string
		args []string
		flag string
	}{
		{name: "install with no repository", args: []string{"--tag", ""}, flag: "tag"},
		{name: "install with half of owner and repo", args: []string{"--owner", "", "--repo", "tool"}, flag: "owner"},
		{name: "install with an argument and a repository in flags", args: []string{"cli/tool", "--owner", "cli", "--repo", ""}, flag: "repo"},
		{name: "install with flags that exclude each other", args: []string{"--url", "https://github.com/cli/tool", "--host", ""}, flag: "host"},
		{name: "install of several repositories", args: []string{"cli/tool", "cli/other", "--install-as", ""}, flag: "install-as"},
		{name: "install of a mistyped command", args: []string{"upgade", "--host", ""}, flag: "host"},
		{name: "install with an empty value before another", args: []string{"cli/tool", "--binary", "", "--binary", "tool"}, flag: "binary"},
		{name: "install with an empty value after another", args: []string{"cli/tool", "--binary", "tool", "--binary", ""}, flag: "binary"},
		{name: "list of several repositories", args: []string{"list", "cli/tool", "cli/other", "--tag", ""}, flag: "tag"},
		{name: "upgrade of everything", args: []string{"upgrade", "--all", "--host", ""}, flag: "host"},
		{name: "upgrade with an exit code but no dry run", args: []string{"upgrade", "tool", "--exit-code", "--owner", ""}, flag: "owner"},
		{name: "uninstall with half of owner and repo", args: []string{"uninstall", "--owner", "cli", "--repo", ""}, flag: "repo"},
		{name: "pin with a host alone", args: []string{"pin", "tool", "--host", ""}, flag: "host"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTestCommandDeps(t, nil)

			if _, err := executeRoot(t, tt.args...); err == nil || !strings.HasPrefix(err.Error(), "--"+tt.flag+" was given an empty value") {
				t.Errorf("getRelease %q error = %v, want one about the empty --%s", tt.args, err, tt.flag)
			}
		})
	}
}

// TestEmptyFormatMeansText checks that --format, whose value names nothing,
// still takes an empty one, for text.
func TestEmptyFormatMeansText(t *testing.T) {
	for _, args := range [][]string{{"list", "cli/tool"}, {"cli/tool"}, {"upgrade", "tool"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			useTestCommandDeps(t, toolAtV2("tool_linux_amd64"))
			binDir := filepath.Join(t.TempDir(), "bin")
			setTestConfig(t, filepath.Join(t.TempDir(), "downloads"), binDir)
			binary := filepath.Join(binDir, "tool")
			writeExecutableFile(t, binary)
			writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", binary)})

			out, err := executeRoot(t, append(args, "--format", "")...)
			if err != nil {
				t.Fatalf("getRelease %q --format \"\" error: %v", args, err)
			}
			if !strings.Contains(out, "v2.0.0") || strings.HasPrefix(out, "[") {
				t.Errorf("getRelease %q --format \"\" printed\n%s\nwant text about v2.0.0", args, out)
			}
		})
	}
}
