package install

import (
	"os/exec"
	"runtime"
)

// Sudo runs commands with sudo. Its fields are what it needs of the system,
// so that a test can stand in for them instead of running the real sudo.
type Sudo struct {
	// GOOS is the operating system, as Go names it.
	GOOS string
	// LookPath finds a command on PATH, as exec.LookPath does.
	LookPath func(file string) (string, error)
	// Exec runs a command, without a shell, and waits for it to end.
	Exec func(argv ...string) error
}

// SystemSudo returns the Sudo of the system getRelease runs on.
func SystemSudo() Sudo {
	return Sudo{GOOS: runtime.GOOS, LookPath: exec.LookPath, Exec: execute}
}

// Supported reports whether getRelease uses sudo on this system: everywhere
// but on Windows, even when a sudo is on PATH there.
func (s Sudo) Supported() bool {
	return s.GOOS != "windows"
}

// OnPath reports whether there is a sudo on PATH to run.
func (s Sudo) OnPath() bool {
	_, err := s.LookPath("sudo")
	return err == nil
}

// Run runs argv with sudo. Call it only when sudo is Supported and OnPath.
func (s Sudo) Run(argv ...string) error {
	return s.Exec(append([]string{"sudo"}, argv...)...)
}
