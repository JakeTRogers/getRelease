package cmd

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/github/githubtest"
)

func TestRunListReleasesText(t *testing.T) {
	useTestCommandDeps(t, &githubtest.GitHub{Releases: map[string][]github.Release{"cli/tool": {
		{
			TagName:     "v1.2.3",
			Name:        "Tool 1.2.3",
			PublishedAt: time.Date(2026, time.March, 10, 0, 0, 0, 0, time.UTC),
			Assets:      []github.Asset{{Name: "tool_linux_amd64"}},
		},
		release("v1.2.2"), release("v1.2.1"), release("v1.2.0"), release("v1.1.0"), release("v1.0.0"),
	}}})

	cmd := &cobra.Command{}
	addListFlags(cmd)
	if err := cmd.Flags().Set("owner", "cli"); err != nil {
		t.Fatalf("set owner: %v", err)
	}
	if err := cmd.Flags().Set("repo", "tool"); err != nil {
		t.Fatalf("set repo: %v", err)
	}
	if err := cmd.Flags().Set("limit", "5"); err != nil {
		t.Fatalf("set limit: %v", err)
	}

	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runList(cmd, nil); err != nil {
		t.Fatalf("runList() error: %v", err)
	}

	text := out.String()
	if !strings.Contains(text, "Releases for cli/tool") {
		t.Fatalf("runList() output = %q, want releases heading", text)
	}
	if !strings.Contains(text, "v1.2.3") || !strings.Contains(text, "Tool 1.2.3") {
		t.Fatalf("runList() output = %q, want release row", text)
	}
	if !strings.Contains(text, "v1.1.0") || strings.Contains(text, "v1.0.0") {
		t.Fatalf("runList() output = %q, want the 5 most recent of 6 releases", text)
	}
	if !strings.Contains(text, "Browse releases: https://github.com/cli/tool/releases") {
		t.Fatalf("runList() output = %q, want releases footer", text)
	}
}

func TestRunListAssetsJSON(t *testing.T) {
	gh := toolAtV2("tool_linux_amd64.tar.gz")
	useTestCommandDeps(t, gh)

	cmd := &cobra.Command{}
	addListFlags(cmd)
	if err := cmd.Flags().Set("owner", "cli"); err != nil {
		t.Fatalf("set owner: %v", err)
	}
	if err := cmd.Flags().Set("repo", "tool"); err != nil {
		t.Fatalf("set repo: %v", err)
	}
	if err := cmd.Flags().Set("tag", "v2.0.0"); err != nil {
		t.Fatalf("set tag: %v", err)
	}
	if err := cmd.Flags().Set("format", "json"); err != nil {
		t.Fatalf("set format: %v", err)
	}

	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runList(cmd, nil); err != nil {
		t.Fatalf("runList() error: %v", err)
	}

	var got []github.Asset
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal() error: %v", err)
	}
	if len(got) != 1 || got[0].Name != "tool_linux_amd64.tar.gz" {
		t.Fatalf("runList() assets = %+v, want one tagged asset", got)
	}
	if want := []string{"tag v2.0.0 cli/tool"}; !slices.Equal(gh.Requests, want) {
		t.Fatalf("GitHub was asked %q, want %q", gh.Requests, want)
	}
}

func TestRunListRepositoryArgumentWithTagListsAssets(t *testing.T) {
	gh := toolAtV2("tool_linux_amd64.tar.gz")
	useTestCommandDeps(t, gh)

	cmd := &cobra.Command{}
	addListFlags(cmd)
	if err := cmd.Flags().Set("format", "json"); err != nil {
		t.Fatalf("set format: %v", err)
	}

	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runList(cmd, []string{"cli/tool@v2.0.0"}); err != nil {
		t.Fatalf("runList() error: %v", err)
	}

	var got []github.Asset
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal() error: %v", err)
	}
	if len(got) != 1 || got[0].Name != "tool_linux_amd64.tar.gz" {
		t.Fatalf("runList() assets = %+v, want one tagged asset", got)
	}
	if want := []string{"tag v2.0.0 cli/tool"}; !slices.Equal(gh.Requests, want) {
		t.Fatalf("GitHub was asked %q, want %q", gh.Requests, want)
	}
}

func TestListRejectsInvalidRepositoryArgument(t *testing.T) {
	useTestCommandDeps(t, nil)
	cmd := &cobra.Command{}
	addListFlags(cmd)
	if err := validateRepoArgs(cmd, []string{"tool"}); err != nil {
		t.Fatalf("validateRepoArgs() error = %v, want the argument left to resolveRepo", err)
	}
	if err := runList(cmd, []string{"tool"}); err == nil || !strings.Contains(err.Error(), `invalid repository "tool"`) {
		t.Fatalf("runList(tool) error = %v, want invalid repository error", err)
	}
}

func TestListReleasesMarksPrereleasesAndDrafts(t *testing.T) {
	published := time.Date(2026, time.October, 4, 0, 0, 0, 0, time.UTC)
	useTestCommandDeps(t, &githubtest.GitHub{Releases: map[string][]github.Release{"cli/tool": {
		{TagName: "v2.0.0-draft", Draft: true},
		{TagName: "nightly", Name: "Nightly build", Prerelease: true, PublishedAt: published},
		{TagName: "v1.2.3", PublishedAt: published},
	}}})
	cmd := &cobra.Command{}
	addListFlags(cmd)
	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runList(cmd, []string{"cli/tool"}); err != nil {
		t.Fatalf("runList() error: %v", err)
	}

	rows := map[string]string{}
	for line := range strings.SplitSeq(out.String(), "\n") {
		if fields := strings.Fields(line); len(fields) > 0 {
			rows[fields[0]] = line
		}
	}
	if !strings.Contains(rows["TAG"], "TYPE") {
		t.Errorf("header = %q, want a TYPE column", rows["TAG"])
	}
	if got := strings.Fields(rows["v2.0.0-draft"]); !reflect.DeepEqual(got, []string{"v2.0.0-draft", "draft", "-", "0"}) {
		t.Errorf("draft row = %q, want draft type and no date", rows["v2.0.0-draft"])
	}
	if !strings.Contains(rows["nightly"], "prerelease") {
		t.Errorf("prerelease row = %q, want prerelease type", rows["nightly"])
	}
	if got := strings.Fields(rows["v1.2.3"]); !reflect.DeepEqual(got, []string{"v1.2.3", "2026-10-04", "0"}) {
		t.Errorf("release row = %q, want no type", rows["v1.2.3"])
	}
}

func TestListReleasesEmpty(t *testing.T) {
	useTestCommandDeps(t, &githubtest.GitHub{Releases: map[string][]github.Release{"cli/empty": nil}})

	cmd := &cobra.Command{}
	addListFlags(cmd)

	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runList(cmd, []string{"cli/empty"}); err != nil {
		t.Fatalf("runList() error: %v", err)
	}
	if !strings.Contains(out.String(), "No releases found for cli/empty") {
		t.Fatalf("runList() output = %q, want empty message", out.String())
	}
}

func TestListAssetsText(t *testing.T) {
	useTestCommandDeps(t, &githubtest.GitHub{Releases: map[string][]github.Release{"cli/tool": {
		{TagName: "v1.0.0", Name: "Tool 1.0.0", Assets: []github.Asset{{Name: "tool_linux_amd64.tar.gz", Size: 2048}}},
	}}})

	cmd := &cobra.Command{}
	addListFlags(cmd)

	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runList(cmd, []string{"cli/tool@v1.0.0"}); err != nil {
		t.Fatalf("runList() error: %v", err)
	}
	text := out.String()
	if !strings.Contains(text, "Assets for cli/tool Tool 1.0.0") || !strings.Contains(text, "2.0 KB") {
		t.Fatalf("runList() output = %q, want assets table", text)
	}
	if !strings.Contains(text, "Browse this release: https://github.com/cli/tool/releases/tag/v1.0.0") {
		t.Fatalf("runList() output = %q, want release footer", text)
	}
}

func TestListAssetsEmpty(t *testing.T) {
	useTestCommandDeps(t, toolAtV2())

	cmd := &cobra.Command{}
	addListFlags(cmd)

	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runList(cmd, []string{"cli/tool@v2.0.0"}); err != nil {
		t.Fatalf("runList() error: %v", err)
	}
	if !strings.Contains(out.String(), "Release v2.0.0 has no downloadable assets") {
		t.Fatalf("runList() output = %q, want empty asset message", out.String())
	}
}

func TestFormatBytes(t *testing.T) {
	tests := []struct {
		name  string
		bytes int64
		want  string
	}{
		{name: "bytes", bytes: 42, want: "42 B"},
		{name: "kilobytes", bytes: 2 * 1024, want: "2.0 KB"},
		{name: "megabytes", bytes: 3 * 1024 * 1024, want: "3.0 MB"},
		{name: "gigabytes", bytes: 4 * 1024 * 1024 * 1024, want: "4.0 GB"},
	}

	for _, tt := range tests {
		if got := formatBytes(tt.bytes); got != tt.want {
			t.Fatalf("%s: formatBytes(%d) = %q, want %q", tt.name, tt.bytes, got, tt.want)
		}
	}
}

func TestRunListAcceptsUppercaseJSON(t *testing.T) {
	useTestCommandDeps(t, toolAtV2())

	cmd := &cobra.Command{}
	addListFlags(cmd)
	for flag, value := range map[string]string{"owner": "cli", "repo": "tool", "format": "JSON"} {
		if err := cmd.Flags().Set(flag, value); err != nil {
			t.Fatalf("set %s: %v", flag, err)
		}
	}
	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := runList(cmd, nil); err != nil {
		t.Fatalf("runList() error: %v", err)
	}
	var got []github.Release
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("runList() output is not JSON: %v\n%s", err, out.String())
	}
}
