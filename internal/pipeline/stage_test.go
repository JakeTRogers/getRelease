package pipeline

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"
)

func TestNewWorkDir(t *testing.T) {
	t.Parallel()

	downloadDir := filepath.Join(t.TempDir(), "downloads")
	first, err := newWorkDir(downloadDir, "tool", testNow)
	if err != nil {
		t.Fatalf("newWorkDir() error: %v", err)
	}
	second, err := newWorkDir(downloadDir, "tool", testNow)
	if err != nil {
		t.Fatalf("newWorkDir() error: %v", err)
	}
	if first == second {
		t.Fatalf("newWorkDir() returned %q twice, want unique directories", first)
	}
	for _, dir := range []string{first, second} {
		if filepath.Dir(dir) != downloadDir || !regexp.MustCompile(`^tool-20260701T120000-\d+$`).MatchString(filepath.Base(dir)) {
			t.Errorf("newWorkDir() = %q, want %s/tool-20260701T120000-<suffix>", dir, downloadDir)
		}
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o755 {
			t.Errorf("work dir mode = %o, want 755", info.Mode().Perm())
		}
	}
}

func TestNewWorkDirIsAbsoluteForRelativeDownloadDir(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)

	dir, err := newWorkDir("downloads", "tool", testNow)
	if err != nil {
		t.Fatalf("newWorkDir() error: %v", err)
	}
	if !filepath.IsAbs(dir) {
		t.Fatalf("newWorkDir() = %q, want an absolute path", dir)
	}
	if want := filepath.Join(cwd, "downloads"); filepath.Dir(dir) != want {
		t.Errorf("newWorkDir() = %q, want a directory in %s", dir, want)
	}
}
