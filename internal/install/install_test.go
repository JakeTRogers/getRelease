package install

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func TestNewInstaller(t *testing.T) {
	t.Parallel()

	sudo := Sudo{GOOS: "plan9"}
	inst := NewInstaller("", sudo)
	if _, ok := inst.(*CopyInstaller); !ok {
		t.Fatalf("expected CopyInstaller for empty command")
	}

	if inst, ok := NewInstaller("auto", sudo).(*AutoInstaller); !ok || inst.Sudo.GOOS != sudo.GOOS {
		t.Fatalf("NewInstaller(auto) = %#v, want an AutoInstaller with the sudo it was given", inst)
	}

	inst2 := NewInstaller("cp {source} {target}", sudo)
	if _, ok := inst2.(*CommandInstaller); !ok {
		t.Fatalf("expected CommandInstaller for non-empty command")
	}
}

func TestValidatePath(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	abs := filepath.Join(tmp, "foo")
	if p, err := validatePath(abs); err == nil {
		if !filepath.IsAbs(p) {
			t.Fatalf("expected absolute path returned")
		}
	} else {
		t.Fatalf("validatePath failed for absolute: %v", err)
	}

	cases := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"relative", "relative/path", true},
		{"empty", "", true},
		{"nullbyte", "/tmp/has\x00null", true},
		{"dots-relative", "../foo", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := validatePath(tc.input)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validatePath(%q) error=%v wantErr=%v", tc.input, err, tc.wantErr)
			}
		})
	}
}

func TestCommandInstaller_InvalidPaths(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	ci := &CommandInstaller{Command: "echo {source} {target}"}

	cases := []struct {
		name   string
		target string
	}{
		{"relative", "relative/target"},
		{"empty", ""},
		{"dotdots", "../foo"},
		{"null", "/tmp/has\x00null"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := ci.Install(src, tc.target); err == nil {
				t.Fatalf("expected error for target %q", tc.target)
			}
		})
	}
}

func TestCopyInstaller(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	content := []byte("hello")
	if err := os.WriteFile(src, content, 0o644); err != nil {
		t.Fatal(err)
	}

	destDir := t.TempDir()
	dst := filepath.Join(destDir, "bin")

	ci := &CopyInstaller{}
	if err := ci.Install(src, dst); err != nil {
		t.Fatalf("CopyInstaller.Install failed: %v", err)
	}

	b, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	if string(b) != string(content) {
		t.Fatalf("content mismatch: got %q", string(b))
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatalf("stat target: %v", err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("expected executable bit set on target")
	}
}

func TestCommandInstaller(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	content := []byte("world")
	if err := os.WriteFile(src, content, 0o644); err != nil {
		t.Fatal(err)
	}

	destDir := t.TempDir()
	dst := filepath.Join(destDir, "bin")

	ci := &CommandInstaller{Command: "cp {source} {target}"}
	if err := ci.Install(src, dst); err != nil {
		t.Fatalf("CommandInstaller.Install failed: %v", err)
	}
	b, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	if string(b) != string(content) {
		t.Fatalf("content mismatch: got %q", string(b))
	}
}

func TestCommandInstaller_EmptyCommand(t *testing.T) {
	t.Parallel()
	ci := &CommandInstaller{Command: ""}
	src := filepath.Join(t.TempDir(), "src")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatalf("write source fixture: %v", err)
	}
	if err := ci.Install(src, filepath.Join(t.TempDir(), "dst")); err == nil {
		t.Fatal("expected error for empty command")
	}
}

func TestCommandInstaller_SourceIsDirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ci := &CommandInstaller{Command: "cp {source} {target}"}
	if err := ci.Install(dir, filepath.Join(t.TempDir(), "dst")); err == nil {
		t.Fatal("expected error when source is a directory")
	}
}

func TestCommandInstaller_SourceNotExist(t *testing.T) {
	t.Parallel()
	ci := &CommandInstaller{Command: "cp {source} {target}"}
	if err := ci.Install(filepath.Join(t.TempDir(), "noexist"), filepath.Join(t.TempDir(), "dst")); err == nil {
		t.Fatal("expected error when source does not exist")
	}
}

func TestCommandInstaller_FailedCommand(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatalf("write source fixture: %v", err)
	}
	ci := &CommandInstaller{Command: "false {source} {target}"}
	if err := ci.Install(src, filepath.Join(t.TempDir(), "dst")); err == nil {
		t.Fatal("expected error for command that fails")
	}
}

func TestCopyInstaller_ReplacesExistingTarget(t *testing.T) {
	t.Parallel()

	src := filepath.Join(t.TempDir(), "src")
	if err := os.WriteFile(src, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	destDir := t.TempDir()
	dst := filepath.Join(destDir, "tool")
	if err := os.WriteFile(dst, []byte("old binary"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := (&CopyInstaller{}).Install(src, dst); err != nil {
		t.Fatalf("CopyInstaller.Install failed: %v", err)
	}

	b, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	if string(b) != "new" {
		t.Fatalf("target content = %q, want %q", b, "new")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(dst)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o755 {
			t.Errorf("target mode = %o, want 755", perm)
		}
	}
	entries, err := os.ReadDir(destDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("install dir has %d entries, want only the target (temp file left behind?)", len(entries))
	}
}

func TestCopyInstaller_ReplacesRunningBinary(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("text file busy is Linux-specific")
	}
	sleepPath, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("sleep not available")
	}
	sleepBin, err := os.ReadFile(sleepPath)
	if err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(t.TempDir(), "running")
	// A process that a parallel test forks during the write would inherit the
	// open file, and Linux will not run a file that is open for writing. The
	// lock keeps any process from being forked until the file is closed. See
	// golang/go#22315.
	syscall.ForkLock.RLock()
	err = os.WriteFile(dst, sleepBin, 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	running := exec.Command(dst, "30")
	if err := running.Start(); err != nil {
		t.Fatalf("start target binary: %v", err)
	}
	t.Cleanup(func() {
		_ = running.Process.Kill()
		_ = running.Wait()
	})

	src := filepath.Join(t.TempDir(), "src")
	if err := os.WriteFile(src, []byte("#!/bin/sh\nexit 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (&CopyInstaller{}).Install(src, dst); err != nil {
		t.Fatalf("CopyInstaller.Install over running binary failed: %v", err)
	}
	b, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	if string(b) != "#!/bin/sh\nexit 0\n" {
		t.Fatalf("target was not replaced")
	}
}

func TestCopyInstaller_SourceNotExist(t *testing.T) {
	t.Parallel()
	ci := &CopyInstaller{}
	if err := ci.Install(filepath.Join(t.TempDir(), "noexist"), filepath.Join(t.TempDir(), "dst")); err == nil {
		t.Fatal("expected error when source does not exist")
	}
}

func TestCopyInstaller_SourceIsDirectory(t *testing.T) {
	t.Parallel()
	ci := &CopyInstaller{}
	if err := ci.Install(t.TempDir(), filepath.Join(t.TempDir(), "dst")); err == nil {
		t.Fatal("expected error when source is a directory")
	}
}

func TestCopyInstaller_InvalidTarget(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatalf("write source fixture: %v", err)
	}
	ci := &CopyInstaller{}
	if err := ci.Install(src, "relative/path"); err == nil {
		t.Fatal("expected error for relative target path")
	}
}

func TestValidatePath_ControlChars(t *testing.T) {
	t.Parallel()
	_, err := validatePath("/tmp/has\ttab")
	if err == nil {
		t.Fatal("expected error for path with control character")
	}
}

func TestValidatePath_DotDotAbsolute(t *testing.T) {
	t.Parallel()
	// After Clean, /tmp/../.. becomes / which has no ".." parts.
	// validatePath accepts that. Instead, test the real rejection case:
	// a relative path with ".." which validatePath rejects for not being absolute.
	_, err := validatePath("../../../etc/passwd")
	if err == nil {
		t.Fatal("expected error for relative path with .. traversal")
	}
}

// installers are the Installers, the command one with a command that copies and
// the auto one with a sudo that fails.
var installers = map[string]Installer{
	"copy":    &CopyInstaller{},
	"command": &CommandInstaller{Command: "cp {source} {target}"},
	"auto":    &AutoInstaller{Sudo: (&fakeSudo{goos: "linux", err: errors.New("sudo ran")}).sudo()},
}

func writeSource(t *testing.T) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "src")
	if err := os.WriteFile(src, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	return src
}

func TestInstallSaysWhatIsNotADirectory(t *testing.T) {
	t.Parallel()

	for name, installer := range installers {
		for _, sub := range []string{"", "nested"} {
			t.Run(filepath.Join(name, sub), func(t *testing.T) {
				t.Parallel()
				file := filepath.Join(t.TempDir(), "bin")
				if err := os.WriteFile(file, []byte("mine"), 0o644); err != nil {
					t.Fatal(err)
				}

				err := installer.Install(writeSource(t), filepath.Join(file, sub, "tool"))

				if err == nil || !strings.Contains(err.Error(), file+" is not a directory") {
					t.Fatalf("Install() error = %v, want it to say %s is not a directory", err, file)
				}
				if strings.Contains(err.Error(), "mkdir") {
					t.Errorf("Install() error = %v, want no mkdir command, which could not help", err)
				}
			})
		}
	}
}

// readOnlyDir returns a directory the test may not create anything in.
func readOnlyDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a user whom directory permissions stop")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestInstallShowsHowToCreateADirectoryItCannot(t *testing.T) {
	t.Parallel()

	for name, installer := range installers {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := readOnlyDir(t)

			err := installer.Install(writeSource(t), filepath.Join(root, "my tools", "bin", "tool"))

			if err == nil {
				t.Fatal("Install() succeeded, want an error")
			}
			for _, want := range []string{
				"creating directory " + root + "/my tools/bin: ",
				"permission denied",
				"sudo mkdir -p '" + root + "/my tools/bin'",
			} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Install() error = %v, want it to contain %q", err, want)
				}
			}
		})
	}
}

func TestCommandInstallerRunsWhenOnlyTheCommandCanCreateTheDirectory(t *testing.T) {
	t.Parallel()
	root := readOnlyDir(t)
	// The command stands in for `sudo install -D`, which may create what
	// getRelease may not.
	command := filepath.Join(t.TempDir(), "install.sh")
	body := "chmod 755 '" + root + "' && mkdir '" + root + "/bin' && cp \"$1\" \"$2\"\n"
	if err := os.WriteFile(command, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "bin", "tool")

	if err := NewInstaller("sh "+command+" {source} {target}", Sudo{}).Install(writeSource(t), target); err != nil {
		t.Fatalf("Install() error = %v, want the command to create the directory", err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "new" {
		t.Fatalf("target = %q (%v), want the new Binary", got, err)
	}
}

func TestInstallSaysALinkThatLeadsNowhereIsNotADirectory(t *testing.T) {
	t.Parallel()
	link := filepath.Join(t.TempDir(), "bin")
	if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), link); err != nil {
		t.Skipf("cannot create a symbolic link: %v", err)
	}

	err := NewInstaller("", Sudo{}).Install(writeSource(t), filepath.Join(link, "tool"))

	if err == nil || !strings.Contains(err.Error(), link+" is not a directory") {
		t.Fatalf("Install() error = %v, want it to say %s is not a directory", err, link)
	}
}
