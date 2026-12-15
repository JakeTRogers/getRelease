package cmd

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"testing"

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
