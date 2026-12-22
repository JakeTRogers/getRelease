package platform

import (
	"os/exec"
	"runtime"
)

// SystemRosetta reports whether Rosetta 2, which runs programs built for
// amd64 on a Mac with Apple silicon, is installed on the system getRelease
// runs on.
func SystemRosetta() bool {
	return DetectRosetta(runtime.GOOS, runtime.GOARCH, func(argv ...string) error {
		return exec.Command(argv[0], argv[1:]...).Run()
	})
}

// DetectRosetta reports whether Rosetta 2 is installed on the system that Go
// names goos and goarch, where run runs a command, without a shell, and waits
// for it to end. Only a Mac with Apple silicon has it, and it is installed
// there when it runs the amd64 part of /usr/bin/true, as cargo-binstall
// checks. arch is named by its path, since the arch of GNU coreutils, which
// some put first on PATH, does not take -arch.
func DetectRosetta(goos, goarch string, run func(argv ...string) error) bool {
	if !isAppleSilicon(goos, goarch) {
		return false
	}
	return run("/usr/bin/arch", "-arch", "x86_64", "/usr/bin/true") == nil
}
