package cmd

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/config"
	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
)

// TestJSONOutputUnchanged pins the --format json output of list, history
// list, relocate and config show byte for byte. {{BIN}} is the old Install
// directory and {{NEW}} the new one.
func TestJSONOutputUnchanged(t *testing.T) {
	release := github.Release{
		TagName: "v2.0.0",
		Name:    "Tool <2.0.0>",
		HTMLURL: "https://github.com/cli/tool/releases/tag/v2.0.0",
		Assets:  []github.Asset{{Name: "tool_linux_amd64.tar.gz", Size: 4096, Digest: "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"}},
	}
	tests := []struct {
		name string
		run  func(t *testing.T, out *bytes.Buffer) error
		want string
	}{
		{
			name: "list releases",
			run: func(t *testing.T, out *bytes.Buffer) error {
				useTestCommandDeps(t, &fakeReleaseClient{listReleases: func(_, _ string, _ int) ([]github.Release, error) {
					return []github.Release{release}, nil
				}})
				return runTestList(t, out, []string{"cli/tool"})
			},
			want: `[
  {
    "tag_name": "v2.0.0",
    "name": "Tool \u003c2.0.0\u003e",
    "published_at": "0001-01-01T00:00:00Z",
    "prerelease": false,
    "draft": false,
    "html_url": "https://github.com/cli/tool/releases/tag/v2.0.0",
    "assets": [
      {
        "name": "tool_linux_amd64.tar.gz",
        "browser_download_url": "",
        "url": "",
        "size": 4096,
        "content_type": "",
        "digest": "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
        "download_count": 0,
        "created_at": "0001-01-01T00:00:00Z",
        "updated_at": "0001-01-01T00:00:00Z"
      }
    ]
  }
]
`,
		},
		{
			name: "list releases, none",
			run: func(t *testing.T, out *bytes.Buffer) error {
				useTestCommandDeps(t, &fakeReleaseClient{})
				return runTestList(t, out, []string{"cli/tool"})
			},
			want: "[]\n",
		},
		{
			name: "list assets, none",
			run: func(t *testing.T, out *bytes.Buffer) error {
				useTestCommandDeps(t, &fakeReleaseClient{getReleaseByTag: func(_, _, _ string) (*github.Release, error) {
					return &github.Release{TagName: "v2.0.0"}, nil
				}})
				return runTestList(t, out, []string{"cli/tool@v2.0.0"})
			},
			want: "[]\n",
		},
		{
			name: "history list",
			run: func(t *testing.T, out *bytes.Buffer) error {
				t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
				resetHistoryListFlags(t)
				rec := newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool", "tool", "/opt/bin/tool")
				rec.PinLevel = history.PinMinor
				rec.Asset.Digest = "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
				writeHistoryRecords(t, []history.Package{rec})
				setCommandFlag(t, historyListCmd, "format", "json")
				historyListCmd.SetOut(out)
				return historyListCmd.RunE(historyListCmd, nil)
			},
			want: `[
  {
    "id": "rec1",
    "owner": "cli",
    "repo": "tool",
    "tag": "v1.0.0",
    "pinLevel": "minor",
    "asset": {
      "name": "tool",
      "url": "https://example.invalid/download",
      "digest": "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
    },
    "binaries": [
      {
        "name": "tool",
        "installedAs": "tool",
        "installPath": "/opt/bin/tool"
      }
    ],
    "os": "linux",
    "arch": "amd64",
    "installedAt": "2026-03-01T00:00:00Z",
    "updatedAt": "0001-01-01T00:00:00Z"
  }
]
`,
		},
		{
			name: "history list, with an Asset pattern given",
			run: func(t *testing.T, out *bytes.Buffer) error {
				t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
				resetHistoryListFlags(t)
				rec := newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool-1.0.0-musl", "tool", "/opt/bin/tool")
				rec.AssetPattern = platform.AssetPattern{Glob: "tool-*-musl", Given: true}
				writeHistoryRecords(t, []history.Package{rec})
				setCommandFlag(t, historyListCmd, "format", "json")
				historyListCmd.SetOut(out)
				return historyListCmd.RunE(historyListCmd, nil)
			},
			want: `[
  {
    "id": "rec1",
    "owner": "cli",
    "repo": "tool",
    "tag": "v1.0.0",
    "asset": {
      "name": "tool-1.0.0-musl",
      "url": "https://example.invalid/download"
    },
    "assetPattern": {
      "glob": "tool-*-musl",
      "given": true
    },
    "binaries": [
      {
        "name": "tool-1.0.0-musl",
        "installedAs": "tool",
        "installPath": "/opt/bin/tool"
      }
    ],
    "os": "linux",
    "arch": "amd64",
    "installedAt": "2026-03-01T00:00:00Z",
    "updatedAt": "0001-01-01T00:00:00Z"
  }
]
`,
		},
		{
			name: "history list, empty",
			run: func(t *testing.T, out *bytes.Buffer) error {
				t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
				resetHistoryListFlags(t)
				setCommandFlag(t, historyListCmd, "format", "json")
				historyListCmd.SetOut(out)
				return historyListCmd.RunE(historyListCmd, nil)
			},
			want: "[]\n",
		},
		{
			name: "relocate dry run",
			run: func(t *testing.T, out *bytes.Buffer) error {
				oldDir, newDir := setupRelocate(t)
				oldPath := filepath.Join(oldDir, "tool")
				writeExecutableFile(t, oldPath)
				writeHistoryRecords(t, []history.Package{newHistoryRecord("a1", "acme", "tool", "v1.0.0", "tool", "tool", oldPath)})
				setCommandFlag(t, relocateCmd, "format", "json")
				setCommandFlag(t, relocateCmd, "dry-run", "true")
				got, _, err := execRelocate(t, newDir)
				out.WriteString(strings.NewReplacer(oldDir, "{{BIN}}", newDir, "{{NEW}}").Replace(got))
				return err
			},
			want: `{
  "dryRun": true,
  "installDir": "{{NEW}}",
  "installDirUpdated": false,
  "binaries": [
    {
      "package": "acme/tool",
      "binary": "tool",
      "from": "{{BIN}}/tool",
      "to": "{{NEW}}/tool",
      "status": "would-move"
    }
  ],
  "notOnPath": [
    "{{NEW}}/tool"
  ]
}
`,
		},
		{
			name: "config show",
			run: func(t *testing.T, out *bytes.Buffer) error {
				useTestCommandDeps(t, nil)
				setConfig(t, "token", "secret")
				setConfig(t, "trustedOwners", "acme")
				setCommandFlag(t, configShowCmd, "format", "json")
				configShowCmd.SetOut(out)
				return configShowCmd.RunE(configShowCmd, nil)
			},
			want: `{
  "assetPreferences": {
    "arch": "",
    "excludePatterns": [
      "*.deb",
      "*.rpm",
      "*.apk",
      "*.msi",
      "*.pkg",
      "*.pkg.tar.zst"
    ],
    "formats": [
      "tar.gz",
      "zip"
    ],
    "os": ""
  },
  "autoExtract": true,
  "cooldown": 10,
  "downloadDir": "{{DOWNLOADS}}",
  "installCommand": "auto",
  "installDir": "{{INSTALL}}",
  "keepDownloads": false,
  "token": "\u003credacted\u003e",
  "trustedOwners": [
    "acme"
  ]
}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := tt.run(t, &out); err != nil {
				t.Fatalf("run error: %v", err)
			}
			got := out.String()
			if tt.name == "config show" {
				cfg := loadTestConfig(t)
				got = strings.NewReplacer(config.DownloadDir.In(cfg), "{{DOWNLOADS}}", config.InstallDir.In(cfg), "{{INSTALL}}").Replace(got)
			}
			if got != tt.want {
				t.Fatalf("output:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// runTestList runs list --format json with args, writing to out.
func runTestList(t *testing.T, out *bytes.Buffer, args []string) error {
	t.Helper()
	cmd := &cobra.Command{}
	addListFlags(cmd)
	if err := cmd.Flags().Set("format", "json"); err != nil {
		t.Fatalf("set format: %v", err)
	}
	cmd.SetOut(out)
	return runList(cmd, args)
}

// TestEnumTables checks that each enum flag's completion offers exactly the
// values its validator accepts, and that the validator's error lists them.
func TestEnumTables(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		enum    enum
		want    []string
		aliases map[string]string
	}{
		{name: "output formats", enum: outputFormats, want: []string{"text", "json"}, aliases: map[string]string{"": "text", " JSON ": "json"}},
		{name: "config show formats", enum: configShowFormats, want: []string{"yaml", "json"}, aliases: map[string]string{"": "yaml", "text": "yaml", "TEXT": "yaml"}},
		{name: "history list sort keys", enum: historyListSortKeys, want: []string{"binary", "owner", "repo", "installed", "updated"}, aliases: map[string]string{" Repo ": "repo"}},
		{name: "pin levels", enum: pinLevels, want: []string{"patch", "minor", "major"}, aliases: map[string]string{"MINOR": "minor"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			completions, directive := tt.enum.complete(nil, nil, "")
			if directive != cobra.ShellCompDirectiveNoFileComp {
				t.Errorf("complete() directive = %v, want NoFileComp", directive)
			}
			var got []string
			for _, c := range completions {
				value, desc, _ := strings.Cut(c, "\t")
				if desc == "" {
					t.Errorf("completion %q has no description", value)
				}
				got = append(got, value)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("completion values = %q, want %q", got, tt.want)
			}
			for _, value := range got {
				if parsed, err := tt.enum.parse(value); err != nil || parsed != value {
					t.Errorf("parse(%q) = %q, %v; want it accepted as is", value, parsed, err)
				}
			}
			for input, want := range tt.aliases {
				if parsed, err := tt.enum.parse(input); err != nil || parsed != want {
					t.Errorf("parse(%q) = %q, %v; want %q", input, parsed, err, want)
				}
			}
			_, err := tt.enum.parse("bogus")
			if err == nil {
				t.Fatal(`parse("bogus") error = nil, want an error`)
			}
			for _, value := range tt.want {
				if !strings.Contains(err.Error(), value) {
					t.Errorf("parse error %q does not list %q", err, value)
				}
			}
		})
	}
}

func TestEnumCompletionMatchesPrefix(t *testing.T) {
	t.Parallel()

	got, _ := historyListSortKeys.complete(nil, nil, "RE")
	want := []cobra.Completion{cobra.CompletionWithDesc("repo", "sort by repository name")}
	if !slices.Equal(got, want) {
		t.Fatalf("complete(RE) = %q, want %q", got, want)
	}
}

// TestFormatFlagsShareOneRegistration checks that every command with
// --format validates and completes it from an option table.
func TestFormatFlagsShareOneRegistration(t *testing.T) {
	var got []string
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if flag := c.Flags().Lookup("format"); flag != nil {
			got = append(got, c.CommandPath())
			if _, ok := flag.Value.(*enumFlag); !ok {
				t.Errorf("%s --format is a %T, want an enum flag", c.CommandPath(), flag.Value)
			}
			if _, ok := c.GetFlagCompletionFunc("format"); !ok {
				t.Errorf("%s --format has no completion", c.CommandPath())
			}
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(rootCmd)

	want := []string{"getRelease", "getRelease config show", "getRelease history list", "getRelease list", "getRelease relocate", "getRelease uninstall", "getRelease upgrade"}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("commands with --format = %q, want %q", got, want)
	}
}

func TestEnumFlagRejectsUnknownValue(t *testing.T) {
	t.Parallel()

	cmd := &cobra.Command{}
	addFormatFlag(cmd, outputFormats)
	err := cmd.Flags().Set("format", "xml")
	if err == nil || !strings.Contains(err.Error(), `invalid output format "xml": use text or json`) {
		t.Fatalf("Set(format, xml) error = %v, want the output format error", err)
	}
	if err := cmd.Flags().Set("format", "JSON"); err != nil {
		t.Fatalf("Set(format, JSON) error: %v", err)
	}
	if got, _ := cmd.Flags().GetString("format"); got != "json" {
		t.Fatalf("format = %q, want json", got)
	}
}

func TestCommandsRejectInvalidEnumValues(t *testing.T) {
	tests := []struct {
		cmd     *cobra.Command
		flag    string
		wantErr string
	}{
		{cmd: rootCmd, flag: "format", wantErr: `invalid output format "bogus": use text or json`},
		{cmd: listCmd, flag: "format", wantErr: `invalid output format "bogus": use text or json`},
		{cmd: historyListCmd, flag: "format", wantErr: `invalid output format "bogus": use text or json`},
		{cmd: historyListCmd, flag: "sort", wantErr: `invalid sort value "bogus": use binary, owner, repo, installed or updated`},
		{cmd: upgradeCmd, flag: "format", wantErr: `invalid output format "bogus": use text or json`},
		{cmd: relocateCmd, flag: "format", wantErr: `invalid output format "bogus": use text or json`},
		{cmd: uninstallCmd, flag: "format", wantErr: `invalid output format "bogus": use text or json`},
		{cmd: configShowCmd, flag: "format", wantErr: `invalid output format "bogus": use yaml or json`},
		{cmd: pinCmd, flag: "level", wantErr: `invalid pin level "bogus": use patch, minor or major`},
	}
	for _, tt := range tests {
		err := tt.cmd.Flags().Set(tt.flag, "bogus")
		if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
			t.Errorf("%s --%s bogus: error = %v, want %q", tt.cmd.CommandPath(), tt.flag, err, tt.wantErr)
		}
	}
}
