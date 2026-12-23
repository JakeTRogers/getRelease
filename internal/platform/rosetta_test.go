package platform

import (
	"errors"
	"runtime"
	"slices"
	"testing"
)

func TestDetectRosetta(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		goos   string
		goarch string
		// runErr is what running the check returns.
		runErr error
		want   bool
		// wantRun is whether the check is run.
		wantRun bool
	}{
		{name: "Apple silicon runs the amd64 part of true", goos: "darwin", goarch: "arm64", want: true, wantRun: true},
		{name: "Apple silicon without Rosetta 2", goos: "darwin", goarch: "arm64", runErr: errors.New("Bad CPU type in executable"), wantRun: true},
		{name: "Intel Mac", goos: "darwin", goarch: "amd64"},
		{name: "Linux on Arm", goos: "linux", goarch: "arm64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var ran []string
			got := DetectRosetta(tt.goos, tt.goarch, func(argv ...string) error {
				ran = argv
				return tt.runErr
			})
			if got != tt.want {
				t.Errorf("DetectRosetta(%s, %s) = %v, want %v", tt.goos, tt.goarch, got, tt.want)
			}
			var wantRan []string
			if tt.wantRun {
				wantRan = []string{"/usr/bin/arch", "-arch", "x86_64", "/usr/bin/true"}
			}
			if !slices.Equal(ran, wantRan) {
				t.Errorf("DetectRosetta(%s, %s) ran %q, want %q", tt.goos, tt.goarch, ran, wantRan)
			}
		})
	}
}

// TestSystemRosetta checks the answer for the system the test runs on where
// it is known: only a Mac with Apple silicon has Rosetta 2.
func TestSystemRosetta(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		t.Skip("whether this Mac has Rosetta 2 is not known")
	}
	if SystemRosetta() {
		t.Errorf("SystemRosetta() = true on %s/%s, want false", runtime.GOOS, runtime.GOARCH)
	}
}
