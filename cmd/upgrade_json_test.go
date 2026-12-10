package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/github"
	"github.com/JakeTRogers/getRelease/internal/history"
	"github.com/JakeTRogers/getRelease/internal/selector"
)

// runUpgradeJSON runs upgrade --format json with args and flags, returning
// what it wrote to stdout and stderr.
func runUpgradeJSON(t *testing.T, args []string, flags map[string]string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := &cobra.Command{}
	addUpgradeFlags(cmd)
	flags["format"] = "json"
	for name, value := range flags {
		if err := cmd.Flags().Set(name, value); err != nil {
			t.Fatalf("set %s: %v", name, err)
		}
	}
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	err = runUpgrade(cmd, args)
	return out.String(), errOut.String(), err
}

// TestRunUpgradeJSONSingle pins `upgrade <target> --format json` byte for
// byte. {{BIN}} is the Install directory.
func TestRunUpgradeJSONSingle(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(_, _ string) (*github.Release, error) {
			return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{{Name: "tool_linux_amd64"}}}, nil
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			return writeDownloadedBinary(t, destPath), nil
		},
	})
	binDir := filepath.Join(t.TempDir(), "bin")
	setTestConfig(filepath.Join(t.TempDir(), "downloads"), binDir)
	path := filepath.Join(binDir, "tool")
	writeExecutableFile(t, path)
	writeHistoryRecords(t, []history.Package{newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", path)})

	out, _, err := runUpgradeJSON(t, []string{"tool"}, map[string]string{})
	if err != nil {
		t.Fatalf("runUpgrade() error: %v", err)
	}
	want := `[
  {
    "host": "github.com",
    "owner": "cli",
    "repo": "tool",
    "label": "cli/tool",
    "from": "v1.0.0",
    "to": "v2.0.0",
    "outcome": "upgraded",
    "binaries": [
      {
        "name": "tool_linux_amd64",
        "installedAs": "tool",
        "installPath": "{{BIN}}/tool"
      }
    ]
  }
]
`
	if got := strings.ReplaceAll(out, binDir, "{{BIN}}"); got != want {
		t.Fatalf("output:\n%s\nwant:\n%s", got, want)
	}
}

// decodeOutcomes decodes upgrade's JSON output generically, so the test
// checks the field names users see rather than the Go types.
func decodeOutcomes(t *testing.T, out string) []map[string]any {
	t.Helper()
	var got []map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("output is not a JSON array: %v\n%s", err, out)
	}
	return got
}

func TestRunUpgradeAllJSONMixedOutcomes(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(_, repo string) (*github.Release, error) {
			switch repo {
			case "failing":
				return nil, errors.New("boom")
			default:
				return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{{Name: repo + "_linux_amd64"}}}, nil
			}
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			return writeDownloadedBinary(t, destPath), nil
		},
	})
	binDir := filepath.Join(t.TempDir(), "bin")
	setTestConfig(filepath.Join(t.TempDir(), "downloads"), binDir)
	record := func(repo, tag string, pin history.PinLevel) history.Package {
		path := filepath.Join(binDir, repo)
		writeExecutableFile(t, path)
		rec := newHistoryRecord("id-"+repo, "cli", repo, tag, repo+"_linux_amd64", repo, path)
		rec.PinLevel = pin
		return rec
	}
	missing := newHistoryRecord("id-missing", "cli", "missing", "v1.0.0", "missing", "missing", filepath.Join(binDir, "missing"))
	ghe := record("enterprise", "v2.0.0", history.PinNone)
	ghe.Host = "acme.ghe.com"
	writeHistoryRecords(t, []history.Package{
		record("updated", "v1.0.0", history.PinNone),
		record("pinned", "v1.0.0", history.PinPatch),
		ghe,
		record("newer", "v3.0.0", history.PinNone),
		record("failing", "v1.0.0", history.PinNone),
		missing,
	})

	out, errOut, err := runUpgradeJSON(t, nil, map[string]string{"all": "true"})
	if err == nil || !strings.Contains(err.Error(), "completed with failures") {
		t.Fatalf("runUpgrade() error = %v, want the failure summary", err)
	}
	if errOut != "" {
		t.Errorf("stderr = %q, want nothing beside the JSON", errOut)
	}
	want := []map[string]any{
		{
			"host": "github.com", "owner": "cli", "repo": "updated", "label": "cli/updated",
			"from": "v1.0.0", "to": "v2.0.0", "outcome": "upgraded",
			"binaries": []any{map[string]any{"name": "updated_linux_amd64", "installedAs": "updated", "installPath": filepath.Join(binDir, "updated")}},
		},
		{
			"host": "github.com", "owner": "cli", "repo": "pinned", "label": "cli/pinned",
			"from": "v1.0.0", "to": "v1.0.0", "outcome": "unchanged", "reason": "pinned",
		},
		{
			"host": "acme.ghe.com", "owner": "cli", "repo": "enterprise", "label": "acme.ghe.com/cli/enterprise",
			"from": "v2.0.0", "to": "v2.0.0", "outcome": "unchanged", "reason": "already-newest",
		},
		{
			"host": "github.com", "owner": "cli", "repo": "newer", "label": "cli/newer",
			"from": "v3.0.0", "to": "v3.0.0", "outcome": "unchanged", "reason": "would-downgrade",
		},
		{
			"host": "github.com", "owner": "cli", "repo": "failing", "label": "cli/failing",
			"from": "v1.0.0", "outcome": "failed", "error": "boom",
		},
	}
	if got := decodeOutcomes(t, out); !reflect.DeepEqual(got, want) {
		t.Fatalf("outcomes:\n%v\nwant:\n%v", got, want)
	}
}

func TestRunUpgradeJSONFallbackRelease(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
	now := time.Now()
	latest := github.Release{TagName: "v2.0.0", PublishedAt: now.Add(-24 * time.Hour), Assets: []github.Asset{{Name: "tool_linux_amd64"}}}
	fallback := github.Release{TagName: "v1.5.0", PublishedAt: now.Add(-30 * 24 * time.Hour), Assets: []github.Asset{{Name: "tool_linux_amd64"}}}
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(_, _ string) (*github.Release, error) { return &latest, nil },
		listReleases: func(_, _ string, _ int) ([]github.Release, error) {
			return []github.Release{latest, fallback}, nil
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			return writeDownloadedBinary(t, destPath), nil
		},
	})
	binDir := filepath.Join(t.TempDir(), "bin")
	setTestConfig(filepath.Join(t.TempDir(), "downloads"), binDir)
	path := filepath.Join(binDir, "tool")
	writeExecutableFile(t, path)
	writeHistoryRecords(t, []history.Package{newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", path)})

	out, _, err := runUpgradeJSON(t, []string{"cli/tool"}, map[string]string{"cooldown": "10"})
	if err != nil {
		t.Fatalf("runUpgrade() error: %v", err)
	}
	want := []map[string]any{{
		"host": "github.com", "owner": "cli", "repo": "tool", "label": "cli/tool",
		"from": "v1.0.0", "to": "v1.5.0", "outcome": "upgraded",
		"cooldown": map[string]any{"days": float64(10), "skippedTag": "v2.0.0", "skippedAgeDays": float64(1)},
		"binaries": []any{map[string]any{"name": "tool_linux_amd64", "installedAs": "tool", "installPath": path}},
	}}
	if got := decodeOutcomes(t, out); !reflect.DeepEqual(got, want) {
		t.Fatalf("outcomes:\n%v\nwant:\n%v", got, want)
	}
}

func TestRunUpgradeJSONBlockedByCooldownCountsReleases(t *testing.T) {
	now := time.Now()
	daysAgo := func(tag string, days int) github.Release {
		return github.Release{TagName: tag, PublishedAt: now.Add(-time.Duration(days) * 24 * time.Hour)}
	}
	tests := []struct {
		name     string
		from     string
		pin      history.PinLevel
		releases []github.Release
		wantN    float64
	}{
		{
			name:     "latest inside cooldown, already at newest eligible",
			from:     "v1.5.0",
			releases: []github.Release{daysAgo("v2.0.0", 1), daysAgo("v1.6.0", 2), daysAgo("v1.5.0", 30)},
			wantN:    2,
		},
		{
			name:     "Pin level search blocked",
			from:     "v1.2.3",
			pin:      history.PinMinor,
			releases: []github.Release{daysAgo("v1.2.5", 1), daysAgo("v1.2.4", 2), daysAgo("v1.2.3", 30)},
			wantN:    2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
			useTestCommandDeps(t, &fakeReleaseClient{
				getLatestRelease: func(_, _ string) (*github.Release, error) { return &tt.releases[0], nil },
				listReleases: func(_, _ string, _ int) ([]github.Release, error) {
					return tt.releases, nil
				},
			})
			binDir := filepath.Join(t.TempDir(), "bin")
			setTestConfig(filepath.Join(t.TempDir(), "downloads"), binDir)
			path := filepath.Join(binDir, "tool")
			writeExecutableFile(t, path)
			rec := newHistoryRecord("rec1", "cli", "tool", tt.from, "tool_linux_amd64", "tool", path)
			rec.PinLevel = tt.pin
			writeHistoryRecords(t, []history.Package{rec})

			out, _, err := runUpgradeJSON(t, []string{"cli/tool"}, map[string]string{"cooldown": "10"})
			if err != nil {
				t.Fatalf("runUpgrade() error: %v", err)
			}
			want := []map[string]any{{
				"host": "github.com", "owner": "cli", "repo": "tool", "label": "cli/tool",
				"from": tt.from, "to": tt.from, "outcome": "unchanged",
				"reason": "blocked-by-cooldown", "blockedByCooldown": tt.wantN,
			}}
			if got := decodeOutcomes(t, out); !reflect.DeepEqual(got, want) {
				t.Fatalf("outcomes:\n%v\nwant:\n%v", got, want)
			}
		})
	}
}

func TestRunUpgradeAllJSONNothingToUpgrade(t *testing.T) {
	tests := []struct {
		name    string
		records []history.Package
	}{
		{name: "empty History"},
		{name: "only missing Packages", records: []history.Package{newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool", "tool", "/nonexistent/bin/tool")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
			useTestCommandDeps(t, &fakeReleaseClient{})
			if tt.records != nil {
				writeHistoryRecords(t, tt.records)
			}

			out, _, err := runUpgradeJSON(t, nil, map[string]string{"all": "true"})
			if err != nil {
				t.Fatalf("runUpgrade() error: %v", err)
			}
			if out != "[]\n" {
				t.Fatalf("output = %q, want []", out)
			}
		})
	}
}

func TestRunUpgradeJSONCancelledPromptExitsWithStatus2(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		flags map[string]string
	}{
		{name: "target", args: []string{"tool"}, flags: map[string]string{}},
		{name: "all", flags: map[string]string{"all": "true"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
			useTestCommandDeps(t, &fakeReleaseClient{
				getLatestRelease: func(_, _ string) (*github.Release, error) {
					// Two equally preferred Assets, neither the recorded one,
					// force a prompt.
					return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{
						{Name: "tool_linux_amd64.tar.gz"},
						{Name: "tool-extended_linux_amd64.tar.gz"},
					}}, nil
				},
			})
			selectItems = func([]string, string) (int, error) {
				return -1, selector.ErrCancelled
			}
			setTestConfig(filepath.Join(t.TempDir(), "downloads"), filepath.Join(t.TempDir(), "bin"))
			path := filepath.Join(t.TempDir(), "bin", "tool")
			writeExecutableFile(t, path)
			writeHistoryRecords(t, []history.Package{newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "legacy-name", "tool", path)})

			out, _, err := runUpgradeJSON(t, tt.args, tt.flags)
			if code := reportError(io.Discard, err); code != exitCancelled {
				t.Fatalf("exit status = %d for error %v, want %d", code, err, exitCancelled)
			}
			if out != "" {
				t.Fatalf("output = %q, want nothing after a cancelled prompt", out)
			}
		})
	}
}
