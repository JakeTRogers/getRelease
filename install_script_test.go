package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// The tests of install.sh run it with sh, offline, with fakes first on PATH
// for what it reaches beyond the machine: curl and wget serve the Assets of
// the latest Release from a directory, uname names the platform, and the
// getRelease Binary among those Assets logs the commands it is given.

// latestDownload is where the Assets of the latest Release are downloaded
// from.
const latestDownload = "https://github.com/JakeTRogers/getRelease/releases/latest/download/"

// fakeDownloader is curl or wget. It logs the URL it is given, and saves the
// Asset that URL names to the file after -o or -O. A URL outside the latest
// Release, or an Asset the Release lacks, fails as a 404 does.
const fakeDownloader = `#!/bin/sh
out= url=
while [ $# -gt 0 ]; do
	case $1 in
	-o | -O) out=$2 && shift ;;
	https://*) url=$1 ;;
	esac
	shift
done
echo "${0##*/} $url" >>"$FAKE_LOG"
asset=${url#` + latestDownload + `}
[ "$asset" != "$url" ] && [ -f "$FAKE_RELEASE/$asset" ] || exit 22
cp "$FAKE_RELEASE/$asset" "$out"
`

// fakeUname reports the platform a test chose.
const fakeUname = `#!/bin/sh
case $1 in
-s) echo "$FAKE_OS" ;;
-m) echo "$FAKE_ARCH" ;;
*) exit 1 ;;
esac
`

// fakeBinary is the getRelease Binary of Release v9.8.7. It logs every
// command it is given, and answers version as getRelease does. With
// $FAKE_INTERRUPT set, it interrupts the shell that runs it while it
// installs itself, as Ctrl-C would.
const fakeBinary = `#!/bin/sh
echo "getRelease $*" >>"$FAKE_LOG"
case $1 in
version) echo 'getRelease 9.8.7 (linux/amd64)' ;;
JakeTRogers/getRelease@*) [ -z "$FAKE_INTERRUPT" ] || kill -s INT "$PPID" ;;
esac
`

// releaseAssets names the Assets of a Release besides checksums.txt and
// install.sh, as .goreleaser.yaml names them.
var releaseAssets = []string{
	"getRelease_Darwin_arm64", "getRelease_Darwin_arm64.tar.gz",
	"getRelease_Darwin_x86_64", "getRelease_Darwin_x86_64.tar.gz",
	"getRelease_Linux_aarch64", "getRelease_Linux_aarch64.tar.gz",
	"getRelease_Linux_x86_64", "getRelease_Linux_x86_64.tar.gz",
	"getRelease_Windows_arm64.exe", "getRelease_Windows_arm64.zip",
	"getRelease_Windows_x86_64.exe", "getRelease_Windows_x86_64.zip",
}

// optionalTools are the commands install.sh may find on PATH or not. A test
// puts back the ones its machine has: fakes for curl and wget, and the real
// sha256sum and shasum.
var optionalTools = []string{"curl", "wget", "sha256sum", "shasum"}

// machine is what install.sh runs on: the platform uname reports, and which
// of optionalTools are on PATH.
type machine struct {
	os, arch string
	tools    []string
}

// linuxPC is a Linux machine on x86_64 with curl and sha256sum.
var linuxPC = machine{os: "Linux", arch: "x86_64", tools: []string{"curl", "sha256sum"}}

// installRun is one run of install.sh.
type installRun struct {
	machine machine
	// release is the latest Release's Assets, by name.
	release map[string]string
	// dir is the working directory; a new one when empty.
	dir  string
	args []string
	// interrupt has the Binary interrupt install.sh as it installs itself.
	interrupt bool
}

// runResult is what a run of install.sh did.
type runResult struct {
	err    error
	output string
	// log is what the fakes logged, in order.
	log []string
	// leftovers are what the run left in TMPDIR.
	leftovers []string
}

// releaseFor returns the Assets of a Release whose Binary for a machine is
// the Asset named binary, with a checksums.txt that has its checksum.
func releaseFor(binary string) map[string]string {
	var checksums strings.Builder
	for _, name := range releaseAssets {
		content := name // another Asset's bytes, never served
		if name == binary {
			content = fakeBinary
		}
		sum := sha256.Sum256([]byte(content))
		checksums.WriteString(hex.EncodeToString(sum[:]) + "  " + name + "\n")
	}
	return map[string]string{binary: fakeBinary, "checksums.txt": checksums.String()}
}

// run runs the repository's install.sh with sh, and reports what it did.
func (r installRun) run(t *testing.T) runResult {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for Linux and macOS")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skipf("no sh to run install.sh with: %v", err)
	}
	rerunWhenChanged(t, "install.sh")
	script, err := filepath.Abs("install.sh")
	if err != nil {
		t.Fatal(err)
	}

	release := t.TempDir()
	for name, content := range r.release {
		writeFile(t, filepath.Join(release, name), content, 0o644)
	}
	fakes := t.TempDir()
	writeFile(t, filepath.Join(fakes, "uname"), fakeUname, 0o755)
	for _, tool := range r.machine.tools {
		switch tool {
		case "curl", "wget":
			writeFile(t, filepath.Join(fakes, tool), fakeDownloader, 0o755)
		default:
			found, err := exec.LookPath(tool)
			if err != nil {
				t.Skipf("no %s on this machine: %v", tool, err)
			}
			if err := os.Symlink(found, filepath.Join(fakes, tool)); err != nil {
				t.Fatal(err)
			}
		}
	}

	log := filepath.Join(t.TempDir(), "log")
	tmp := t.TempDir()
	dir := r.dir
	if dir == "" {
		dir = t.TempDir()
	}
	cmd := exec.Command(sh, append([]string{script}, r.args...)...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + strings.Join(append([]string{fakes}, pathWithout(t, optionalTools)...), string(os.PathListSeparator)),
		"HOME=" + t.TempDir(),
		"PWD=" + dir,
		"TMPDIR=" + tmp,
		"FAKE_OS=" + r.machine.os,
		"FAKE_ARCH=" + r.machine.arch,
		"FAKE_RELEASE=" + release,
		"FAKE_LOG=" + log,
	}
	if r.interrupt {
		cmd.Env = append(cmd.Env, "FAKE_INTERRUPT=1")
	}
	out, err := cmd.CombinedOutput()

	result := runResult{err: err, output: string(out)}
	if logged, readErr := os.ReadFile(log); readErr == nil {
		result.log = strings.Split(strings.TrimSuffix(string(logged), "\n"), "\n")
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		result.leftovers = append(result.leftovers, e.Name())
	}
	return result
}

// ranBinary reports whether the getRelease Binary was run at all.
func (r runResult) ranBinary() bool {
	return slices.ContainsFunc(r.log, func(line string) bool { return strings.HasPrefix(line, "getRelease ") })
}

// commands returns the commands the getRelease Binary was given, leaving out
// version, which only reports the Release it comes from.
func (r runResult) commands() []string {
	var commands []string
	for _, line := range r.log {
		if command, ok := strings.CutPrefix(line, "getRelease "); ok && command != "version" {
			commands = append(commands, command)
		}
	}
	return commands
}

// pathWithout returns the directories on PATH with each one that holds one
// of names swapped for a directory of links to everything else in it.
// Relative directories are left out.
func pathWithout(t *testing.T, names []string) []string {
	t.Helper()
	var dirs []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		holds := slices.ContainsFunc(entries, func(e os.DirEntry) bool { return slices.Contains(names, e.Name()) })
		if !holds {
			dirs = append(dirs, dir)
			continue
		}
		links := t.TempDir()
		for _, e := range entries {
			if slices.Contains(names, e.Name()) {
				continue
			}
			if err := os.Symlink(filepath.Join(dir, e.Name()), filepath.Join(links, e.Name())); err != nil {
				t.Fatal(err)
			}
		}
		dirs = append(dirs, links)
	}
	return dirs
}

// rerunWhenChanged opens the script at path. Without that, go test doesn't
// know that the test depends on it, and answers from its cache once the script
// has changed.
func rerunWhenChanged(t *testing.T, path string) {
	t.Helper()
	if _, err := os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func TestInstallScriptHasGetReleaseInstallItsOwnRelease(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		tools []string
	}{
		{"with curl and sha256sum", []string{"curl", "sha256sum"}},
		{"with wget and sha256sum", []string{"wget", "sha256sum"}},
		{"with curl and shasum", []string{"curl", "shasum"}},
		{"with wget and shasum", []string{"wget", "shasum"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := machine{os: "Linux", arch: "x86_64", tools: tt.tools}
			got := installRun{machine: m, release: releaseFor("getRelease_Linux_x86_64")}.run(t)

			if got.err != nil {
				t.Fatalf("install.sh: %v\n%s", got.err, got.output)
			}
			want := []string{"JakeTRogers/getRelease@v9.8.7 --cooldown 0"}
			if !slices.Equal(got.commands(), want) {
				t.Errorf("getRelease was given %q, want %q\n%s", got.commands(), want, got.output)
			}
		})
	}
}

func TestInstallScriptRunsNoBinaryThatFailsItsCheck(t *testing.T) {
	t.Parallel()

	const binary = "getRelease_Linux_x86_64"
	tampered := releaseFor(binary)
	tampered[binary] += "# changed after its checksum was taken\n"
	sum := sha256.Sum256([]byte(fakeBinary))
	unlisted := releaseFor(binary)
	unlisted["checksums.txt"] = hex.EncodeToString(sum[:]) + "  " + binary + ".tar.gz\n"
	withoutChecksums := releaseFor(binary)
	delete(withoutChecksums, "checksums.txt")

	withShasum := machine{os: "Linux", arch: "x86_64", tools: []string{"curl", "shasum"}}

	tests := []struct {
		name    string
		machine machine
		release map[string]string
	}{
		{"its checksum differs", linuxPC, tampered},
		{"its checksum differs, checked with shasum", withShasum, tampered},
		{"only another Asset's line has its checksum", linuxPC, unlisted},
		{"the Release has no checksums.txt", linuxPC, withoutChecksums},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := installRun{machine: tt.machine, release: tt.release}.run(t)

			if got.err == nil {
				t.Errorf("install.sh succeeded, want it to fail\n%s", got.output)
			}
			if got.ranBinary() {
				t.Errorf("install.sh ran the Binary: %q\n%s", got.log, got.output)
			}
		})
	}
}

func TestInstallScriptSavesTheInstallDirectoryBeforeGetReleaseInstallsItself(t *testing.T) {
	t.Parallel()

	workDir := t.TempDir()
	tests := []struct {
		name string
		dir  string
		want string
	}{
		{"an absolute directory", "/opt/tools/bin", "/opt/tools/bin"},
		{"a relative directory, made absolute", "tools/bin", filepath.Join(workDir, "tools", "bin")},
		{"a directory in ~, left for getRelease to expand", "~/.local/bin", "~/.local/bin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := installRun{
				machine: linuxPC,
				release: releaseFor("getRelease_Linux_x86_64"),
				dir:     workDir,
				args:    []string{tt.dir},
			}.run(t)

			if got.err != nil {
				t.Fatalf("install.sh %s: %v\n%s", tt.dir, got.err, got.output)
			}
			want := []string{"config set installDir " + tt.want, "JakeTRogers/getRelease@v9.8.7 --cooldown 0"}
			if !slices.Equal(got.commands(), want) {
				t.Errorf("getRelease was given %q, want %q\n%s", got.commands(), want, got.output)
			}
		})
	}
}

func TestInstallScriptDownloadsTheBinaryForTheMachine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		os, arch string
		binary   string
	}{
		{"Linux", "x86_64", "getRelease_Linux_x86_64"},
		{"Linux", "aarch64", "getRelease_Linux_aarch64"},
		{"Darwin", "x86_64", "getRelease_Darwin_x86_64"},
		{"Darwin", "arm64", "getRelease_Darwin_arm64"},
	}
	for _, tt := range tests {
		t.Run(tt.os+" "+tt.arch, func(t *testing.T) {
			t.Parallel()

			m := machine{os: tt.os, arch: tt.arch, tools: linuxPC.tools}
			got := installRun{machine: m, release: releaseFor(tt.binary)}.run(t)

			if got.err != nil {
				t.Fatalf("install.sh: %v\n%s", got.err, got.output)
			}
			if !slices.Contains(got.log, "curl "+latestDownload+tt.binary) {
				t.Errorf("install.sh did not download %s: %q", tt.binary, got.log)
			}
		})
	}
}

func TestInstallScriptRefusesAMachineWithoutABinary(t *testing.T) {
	t.Parallel()

	tests := []struct{ os, arch string }{
		{"MINGW64_NT-10.0-26100", "x86_64"},
		{"Linux", "armv7l"},
		{"FreeBSD", "amd64"},
	}
	for _, tt := range tests {
		t.Run(tt.os+" "+tt.arch, func(t *testing.T) {
			t.Parallel()

			m := machine{os: tt.os, arch: tt.arch, tools: linuxPC.tools}
			got := installRun{machine: m, release: releaseFor("getRelease_Linux_x86_64")}.run(t)

			if got.err == nil {
				t.Errorf("install.sh succeeded, want it to fail\n%s", got.output)
			}
			if len(got.log) > 0 {
				t.Errorf("install.sh downloaded or ran something: %q", got.log)
			}
			if !strings.Contains(got.output, tt.os+" "+tt.arch) {
				t.Errorf("install.sh output does not name the platform %q:\n%s", tt.os+" "+tt.arch, got.output)
			}
		})
	}
}

func TestInstallScriptNamesTheToolsItLacks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		tools []string
		want  []string
	}{
		{"neither curl nor wget", []string{"sha256sum"}, []string{"curl", "wget"}},
		{"neither sha256sum nor shasum", []string{"curl"}, []string{"sha256sum", "shasum"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := machine{os: "Linux", arch: "x86_64", tools: tt.tools}
			got := installRun{machine: m, release: releaseFor("getRelease_Linux_x86_64")}.run(t)

			if got.err == nil {
				t.Errorf("install.sh succeeded, want it to fail\n%s", got.output)
			}
			if len(got.log) > 0 {
				t.Errorf("install.sh downloaded or ran something: %q", got.log)
			}
			for _, tool := range tt.want {
				if !strings.Contains(got.output, tool) {
					t.Errorf("install.sh output does not name %s:\n%s", tool, got.output)
				}
			}
		})
	}
}

func TestInstallScriptLeavesNothingInTMPDIR(t *testing.T) {
	t.Parallel()

	const binary = "getRelease_Linux_x86_64"
	tampered := releaseFor(binary)
	tampered[binary] += "# changed after its checksum was taken\n"

	tests := []struct {
		name      string
		release   map[string]string
		interrupt bool
	}{
		{"once getRelease has installed itself", releaseFor(binary), false},
		{"once it has refused the Binary", tampered, false},
		{"once it is interrupted", releaseFor(binary), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := installRun{machine: linuxPC, release: tt.release, interrupt: tt.interrupt}.run(t)

			if len(got.leftovers) > 0 {
				t.Errorf("install.sh left %q in TMPDIR\n%s", got.leftovers, got.output)
			}
		})
	}
}

func TestInstallScriptTakesNothingButAnInstallDirectory(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		args    []string
		wantErr bool
	}{
		{"-h", []string{"-h"}, false},
		{"--help", []string{"--help"}, false},
		{"an option", []string{"--cooldown"}, true},
		{"two directories", []string{"/opt/tools/bin", "/usr/local/bin"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := installRun{machine: linuxPC, release: releaseFor("getRelease_Linux_x86_64"), args: tt.args}.run(t)

			if (got.err != nil) != tt.wantErr {
				t.Errorf("install.sh %s: error %v, want an error: %t\n%s", strings.Join(tt.args, " "), got.err, tt.wantErr, got.output)
			}
			if len(got.log) > 0 {
				t.Errorf("install.sh downloaded or ran something: %q", got.log)
			}
			if !strings.Contains(got.output, "install.sh [install-dir]") {
				t.Errorf("install.sh did not print its usage:\n%s", got.output)
			}
		})
	}
}
