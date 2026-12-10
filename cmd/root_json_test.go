package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/github"
	"github.com/JakeTRogers/getRelease/internal/history"
)

// TestRunRootJSONOutput pins `getRelease <repo> --format json` byte for byte.
// {{WORK}} is the work directory the Asset was downloaded into, {{BIN}} the
// Install directory and {{HISTORY}} the History file.
func TestRunRootJSONOutput(t *testing.T) {
	tests := []struct {
		name     string
		flags    map[string]string
		settings map[string]any
		release  github.Release
		archive  bool
		existing bool
		want     string
	}{
		{
			name:    "raw Asset installed",
			release: github.Release{TagName: "v2.0.0", Name: "Tool 2.0.0", Assets: []github.Asset{{Name: "tool_linux_amd64", DownloadURL: "https://example.invalid/tool_linux_amd64", Size: 21}}},
			want: `{
  "owner": "cli",
  "repo": "tool",
  "releaseTag": "v2.0.0",
  "releaseName": "Tool 2.0.0",
  "asset": {
    "name": "tool_linux_amd64",
    "browser_download_url": "https://example.invalid/tool_linux_amd64",
    "url": "",
    "size": 21,
    "content_type": "",
    "download_count": 0,
    "created_at": "0001-01-01T00:00:00Z",
    "updated_at": "0001-01-01T00:00:00Z"
  },
  "downloadPath": "{{WORK}}/tool_linux_amd64",
  "downloadSize": {{SIZE}},
  "extracted": false,
  "downloadOnly": false,
  "downloadRemoved": true,
  "binaries": [
    "tool_linux_amd64"
  ],
  "installed": [
    "{{BIN}}/tool"
  ],
  "historyPath": "{{HISTORY}}"
}
`,
		},
		{
			name:     "archive reinstalled under a new name with downloads kept",
			flags:    map[string]string{"install-as": "tool2", "tag": "v2.0.0"},
			settings: map[string]any{"keepDownloads": true},
			release:  github.Release{TagName: "v2.0.0", Assets: []github.Asset{{Name: "tool_linux_amd64.tar.gz", DownloadURL: "https://example.invalid/tool.tar.gz"}}},
			archive:  true,
			existing: true,
			want: `{
  "owner": "cli",
  "repo": "tool",
  "requestedTag": "v2.0.0",
  "releaseTag": "v2.0.0",
  "releaseName": "v2.0.0",
  "asset": {
    "name": "tool_linux_amd64.tar.gz",
    "browser_download_url": "https://example.invalid/tool.tar.gz",
    "url": "",
    "size": 0,
    "content_type": "",
    "download_count": 0,
    "created_at": "0001-01-01T00:00:00Z",
    "updated_at": "0001-01-01T00:00:00Z"
  },
  "downloadPath": "{{WORK}}/tool_linux_amd64.tar.gz",
  "downloadSize": {{SIZE}},
  "extracted": true,
  "extractDir": "{{WORK}}/extracted",
  "downloadOnly": false,
  "downloadRemoved": false,
  "binaries": [
    "tool"
  ],
  "installed": [
    "{{BIN}}/tool2"
  ],
  "historyPath": "{{HISTORY}}",
  "untracked": [
    "{{BIN}}/tool"
  ]
}
`,
		},
		{
			name:     "download only",
			flags:    map[string]string{"download-only": "true"},
			settings: map[string]any{"autoExtract": true},
			release:  github.Release{TagName: "v1.0.0", Assets: []github.Asset{{Name: "tool_linux_amd64.tar.gz", DownloadURL: "https://example.invalid/tool.tar.gz"}}},
			archive:  true,
			want: `{
  "owner": "cli",
  "repo": "tool",
  "releaseTag": "v1.0.0",
  "releaseName": "v1.0.0",
  "asset": {
    "name": "tool_linux_amd64.tar.gz",
    "browser_download_url": "https://example.invalid/tool.tar.gz",
    "url": "",
    "size": 0,
    "content_type": "",
    "download_count": 0,
    "created_at": "0001-01-01T00:00:00Z",
    "updated_at": "0001-01-01T00:00:00Z"
  },
  "downloadPath": "{{WORK}}/tool_linux_amd64.tar.gz",
  "downloadSize": {{SIZE}},
  "extracted": true,
  "extractDir": "{{WORK}}/extracted",
  "downloadOnly": true,
  "downloadRemoved": false
}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseDir := t.TempDir()
			t.Setenv("XDG_DATA_HOME", filepath.Join(baseDir, "xdg-data"))

			var workDir string
			var size int64
			release := tt.release
			client := &fakeReleaseClient{
				getLatestRelease: func(_, _ string) (*github.Release, error) { return &release, nil },
				getReleaseByTag:  func(_, _, _ string) (*github.Release, error) { return &release, nil },
				downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
					workDir = filepath.Dir(destPath)
					if tt.archive {
						size = writeTarGz(t, destPath, map[string][]byte{"tool": []byte("#!/bin/sh\nexit 0\n")})
					} else {
						size = writeDownloadedBinary(t, destPath)
					}
					return size, nil
				},
			}
			useTestCommandDeps(t, client)
			installDir := filepath.Join(baseDir, "bin")
			if err := os.MkdirAll(installDir, 0o755); err != nil {
				t.Fatal(err)
			}
			setTestConfig(filepath.Join(baseDir, "downloads"), installDir)
			for key, value := range tt.settings {
				cfgViper.Set(key, value)
			}
			if tt.existing {
				writeExecutableFile(t, filepath.Join(installDir, "tool"))
				rec := newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool", "tool", filepath.Join(installDir, "tool"))
				rec.InstalledAt = time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
				writeHistoryRecords(t, []history.Package{rec})
			}

			cmd := &cobra.Command{}
			addRootTestFlags(cmd)
			flags := map[string]string{"owner": "cli", "repo": "tool", "format": "json"}
			for flag, value := range tt.flags {
				flags[flag] = value
			}
			for flag, value := range flags {
				if err := cmd.Flags().Set(flag, value); err != nil {
					t.Fatalf("set %s: %v", flag, err)
				}
			}
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&bytes.Buffer{})

			if err := runRoot(cmd, nil); err != nil {
				t.Fatalf("runRoot() error: %v", err)
			}
			want := strings.NewReplacer(
				"{{WORK}}", workDir,
				"{{BIN}}", installDir,
				"{{HISTORY}}", historyPathForTest(t),
				"{{SIZE}}", strconv.FormatInt(size, 10),
			).Replace(tt.want)
			if out.String() != want {
				t.Fatalf("runRoot() JSON =\n%s\nwant\n%s", out.String(), want)
			}
		})
	}
}
