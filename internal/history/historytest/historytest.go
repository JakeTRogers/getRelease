// Package historytest writes History files, and gives paths to record in them,
// for the tests of other packages. Those of package history cannot import it,
// and have helpers of their own.
package historytest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/history"
)

// Write makes pkgs the Packages in the History file at path, creating its
// directory when needed. It writes them exactly as they are, IDs and timestamps
// included, so a test can have Packages that History itself would not record.
func Write(t testing.TB, path string, pkgs ...history.Package) {
	t.Helper()

	data, err := json.Marshal(map[string]any{"version": 1, "records": pkgs})
	if err != nil {
		t.Fatalf("marshal History: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create the History directory: %v", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write the History file: %v", err)
	}
}

// UnexaminablePath returns a path that cannot be examined, so that nobody can
// say whether a Binary is there. Its name is longer than any filesystem
// allows, so it cannot be written either, even when the tests run as root.
func UnexaminablePath(t testing.TB) string {
	t.Helper()

	return filepath.Join(t.TempDir(), strings.Repeat("x", 300))
}
