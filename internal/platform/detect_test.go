package platform

import (
	"runtime"
	"testing"
)

func TestDetect(t *testing.T) {
	t.Parallel()
	info := Detect()
	if info.OS != runtime.GOOS {
		t.Errorf("Detect().OS = %q, want %q", info.OS, runtime.GOOS)
	}
	if info.Arch != runtime.GOARCH {
		t.Errorf("Detect().Arch = %q, want %q", info.Arch, runtime.GOARCH)
	}
}

func TestNormalizeOSAndArch(t *testing.T) {
	t.Parallel()

	osTests := map[string]string{
		"linux": "linux", "Linux": "linux", "macOS": "darwin", "osx": "darwin", "mac": "darwin",
		"darwin": "darwin", "win": "windows", "Windows": "windows", "freebsd": "freebsd", "": "",
	}
	for in, want := range osTests {
		if got := NormalizeOS(in); got != want {
			t.Errorf("NormalizeOS(%q) = %q, want %q", in, got, want)
		}
	}

	archTests := map[string]string{
		"amd64": "amd64", "x86_64": "amd64", "X64": "amd64", "aarch64": "arm64", "ARM64": "arm64",
		"i386": "386", "i686": "386", "riscv64": "riscv64", "x86": "x86", "": "",
	}
	for in, want := range archTests {
		if got := NormalizeArch(in); got != want {
			t.Errorf("NormalizeArch(%q) = %q, want %q", in, got, want)
		}
	}
}
