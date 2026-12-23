package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
)

// TestStatusLinesAreColoredOnlyInATerminal checks, on a relocate that writes
// status lines to both streams, that each stream is in color only when it is a
// terminal itself, and that no stream is when the environment is against it.
func TestStatusLinesAreColoredOnlyInATerminal(t *testing.T) {
	const (
		plainOut = "🚚 Moved acme/tool: {{OLD}}/tool -> {{BIN}}/tool\n🔧 Set installDir to {{BIN}}\n"
		plainErr = "⚠️ Note: {{BIN}} is not on your PATH; add it to run what is installed there by name\n"
		colorOut = "\x1b[32m🚚 Moved acme/tool: {{OLD}}/tool -> {{BIN}}/tool\x1b[0m\n\x1b[32m🔧 Set installDir to {{BIN}}\x1b[0m\n"
		colorErr = "\x1b[33m⚠️ Note: {{BIN}} is not on your PATH; add it to run what is installed there by name\x1b[0m\n"
	)
	tests := []struct {
		name string
		// stdout and stderr say which stream is a terminal.
		stdout, stderr bool
		env            map[string]string
		wantOut        string
		wantErr        string
	}{
		{name: "both are terminals", stdout: true, stderr: true, wantOut: colorOut, wantErr: colorErr},
		{name: "stdout is redirected", stderr: true, wantOut: plainOut, wantErr: colorErr},
		{name: "stderr is redirected", stdout: true, wantOut: colorOut, wantErr: plainErr},
		{name: "both are redirected", wantOut: plainOut, wantErr: plainErr},
		{name: "NO_COLOR is set", stdout: true, stderr: true, env: map[string]string{"NO_COLOR": "1"}, wantOut: plainOut, wantErr: plainErr},
		{name: "TERM is dumb", stdout: true, stderr: true, env: map[string]string{"TERM": "dumb"}, wantOut: plainOut, wantErr: plainErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldDir, newDir := setupRelocate(t)
			oldPath := filepath.Join(oldDir, "tool")
			writeExecutableFile(t, oldPath)
			writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "acme", "tool", "v1.0.0", "tool", "tool", oldPath)})
			var out, errOut bytes.Buffer
			var terminals []io.Writer
			if tt.stdout {
				terminals = append(terminals, &out)
			}
			if tt.stderr {
				terminals = append(terminals, &errOut)
			}
			useTerminals(t, terminals...)
			for name, value := range tt.env {
				t.Setenv(name, value)
			}
			relocateCmd.SetOut(&out)
			relocateCmd.SetErr(&errOut)

			if err := relocateCmd.RunE(relocateCmd, []string{newDir}); err != nil {
				t.Fatalf("relocate error: %v", err)
			}

			placeholders := strings.NewReplacer(oldDir, "{{OLD}}", newDir, "{{BIN}}")
			if got := placeholders.Replace(out.String()); got != tt.wantOut {
				t.Errorf("stdout = %q, want %q", got, tt.wantOut)
			}
			if got := placeholders.Replace(errOut.String()); got != tt.wantErr {
				t.Errorf("stderr = %q, want %q", got, tt.wantErr)
			}
		})
	}
}

// TestWaitsForGitHubArePrintedOnStderr checks that install, upgrade and list
// print each Wait of the GitHub client as a status line on stderr, where it
// stays out of the text or JSON on stdout.
func TestWaitsForGitHubArePrintedOnStderr(t *testing.T) {
	waits := []github.Wait{
		{Reason: "GitHub answered 502 Bad Gateway", Duration: time.Second, Attempt: 2, Attempts: 3},
		{Reason: "GitHub API secondary rate limit exceeded", Duration: time.Minute, Attempt: 3, Attempts: 3},
	}
	const wantErr = "⏳ GitHub answered 502 Bad Gateway, trying again in 1s (attempt 2 of 3)\n" +
		"⏳ GitHub API secondary rate limit exceeded, trying again in 60s (attempt 3 of 3)\n"

	tests := []struct {
		name string
		// run runs the command, and returns what it printed.
		run      func(t *testing.T, binDir string) (stdout, stderr string, err error)
		wantJSON bool
	}{
		{name: "install", run: func(t *testing.T, _ string) (string, string, error) {
			return runCommand(t, false, []string{"cli/tool"}, nil)
		}},
		{name: "install as JSON", wantJSON: true, run: func(t *testing.T, _ string) (string, string, error) {
			return runCommand(t, false, []string{"cli/tool"}, map[string]string{"format": "json"})
		}},
		{name: "upgrade", run: func(t *testing.T, binDir string) (string, string, error) {
			path := filepath.Join(binDir, "tool")
			writeExecutableFile(t, path)
			writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", path)})
			return runCommand(t, true, []string{"tool"}, nil)
		}},
		{name: "list", run: func(t *testing.T, _ string) (string, string, error) {
			cmd := &cobra.Command{}
			addListFlags(cmd)
			var out, errOut bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&errOut)
			err := runList(cmd, []string{"cli/tool"})
			return out.String(), errOut.String(), err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
			useTestCommandDeps(t, nil)
			newGitHubClient = func(_, _ string, reportWait func(github.Wait)) (releaseClient, error) {
				client := latestV2Client(t)
				latest := client.getLatestRelease
				client.getLatestRelease = func(owner, repo string) (*github.Release, error) {
					for _, wait := range waits {
						reportWait(wait)
					}
					return latest(owner, repo)
				}
				client.listReleases = func(string, string, int) ([]github.Release, error) {
					for _, wait := range waits {
						reportWait(wait)
					}
					return nil, nil
				}
				return client, nil
			}
			binDir := filepath.Join(t.TempDir(), "bin")
			setTestConfig(t, filepath.Join(t.TempDir(), "downloads"), binDir)

			out, errOut, err := tt.run(t, binDir)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if errOut != wantErr {
				t.Errorf("stderr = %q, want %q", errOut, wantErr)
			}
			if strings.Contains(out, "⏳") {
				t.Errorf("stdout = %q, want no Wait in it", out)
			}
			if tt.wantJSON && !json.Valid([]byte(out)) {
				t.Errorf("stdout = %q, want JSON", out)
			}
		})
	}
}
