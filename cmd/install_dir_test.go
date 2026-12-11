package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
)

// setupMissingInstallDir readies install and upgrade to run against an
// Install directory that does not exist, nor does its parent, with cli/tool
// recorded there at v1.0.0 and v2.0.0 as its latest Release. It returns the
// Install directory.
func setupMissingInstallDir(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
	useTestCommandDeps(t, &fakeReleaseClient{
		getLatestRelease: func(_, _ string) (*github.Release, error) {
			return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{{Name: "tool_linux_amd64"}}}, nil
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			return writeDownloadedBinary(t, destPath), nil
		},
	})
	binDir := filepath.Join(t.TempDir(), "local", "bin")
	setTestConfig(t, filepath.Join(t.TempDir(), "downloads"), binDir)
	writeHistoryRecords(t, []history.Package{
		newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool_linux_amd64", "tool", filepath.Join(binDir, "tool")),
	})
	return binDir
}

// TestMissingInstallDirIsCreated checks that install and upgrade, with the
// real Installers, put a Binary into a directory that is not there.
func TestMissingInstallDirIsCreated(t *testing.T) {
	tests := []struct {
		name    string
		upgrade bool
		args    []string
		command string
	}{
		{name: "install", args: []string{"cli/tool"}},
		{name: "install with installCommand", args: []string{"cli/tool"}, command: "cp {source} {target}"},
		{name: "upgrade", upgrade: true, args: []string{"tool"}},
		{name: "upgrade with installCommand", upgrade: true, args: []string{"tool"}, command: "cp {source} {target}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			binDir := setupMissingInstallDir(t)
			setConfig(t, "installCommand", tt.command)

			if _, _, err := runCommand(t, tt.upgrade, tt.args, nil); err != nil {
				t.Fatalf("error = %v, want the Binary installed", err)
			}
			if _, err := os.Stat(filepath.Join(binDir, "tool")); err != nil {
				t.Fatalf("installed Binary missing: %v", err)
			}
		})
	}
}

// TestMissingInstallDirIsLeftAlone checks that the runs that install nothing
// do not create the Install directory either.
func TestMissingInstallDirIsLeftAlone(t *testing.T) {
	tests := []struct {
		name    string
		upgrade bool
		args    []string
		flags   map[string]string
	}{
		{name: "install --download-only", args: []string{"cli/tool"}, flags: map[string]string{"download-only": "true"}},
		{name: "upgrade --dry-run", upgrade: true, args: []string{"tool"}, flags: map[string]string{"dry-run": "true"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			binDir := setupMissingInstallDir(t)

			if _, _, err := runCommand(t, tt.upgrade, tt.args, tt.flags); err != nil {
				t.Fatalf("error = %v, want success", err)
			}
			if _, err := os.Stat(filepath.Dir(binDir)); !os.IsNotExist(err) {
				t.Fatalf("stat %s = %v, want it not created", filepath.Dir(binDir), err)
			}
		})
	}
}
