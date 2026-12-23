package platform

import (
	"debug/elf"
	"io"
	"io/fs"
	"os"
	"path"
	"runtime"
	"strings"
)

// Libc is the C library that a Linux system runs programs with. A program
// built for glibc doesn't run with musl.
type Libc int

const (
	// Glibc is the GNU C library, which most Linux distributions use. A
	// system is taken to use it unless musl is found.
	Glibc Libc = iota
	// Musl is the musl C library, which Alpine Linux uses.
	Musl
)

// SystemLibc returns the C library of the system getRelease runs on.
func SystemLibc() Libc {
	return DetectLibc(os.DirFS("/"), runtime.GOARCH)
}

// DetectLibc returns the C library of the system whose root directory is
// root, on the architecture Go names goarch. /bin/sh decides, as the ELF
// interpreter it runs with, its dynamic loader, says: Musl for musl's loader,
// ld-musl-<arch>.so.1, and Glibc for any other. A glibc system may have musl's
// loader too, for building programs with musl, so the loader alone does not
// decide. Only when /bin/sh tells nothing, because it is missing, unreadable,
// not an ELF file or linked statically, is it Musl when musl's loader for
// goarch is in /lib, and Glibc otherwise.
func DetectLibc(root fs.FS, goarch string) Libc {
	if loader, ok := interpreter(root, "bin/sh"); ok {
		if strings.HasPrefix(path.Base(loader), "ld-musl-") {
			return Musl
		}
		return Glibc
	}
	if _, err := fs.Stat(root, "lib/ld-musl-"+muslArch(goarch)+".so.1"); err == nil {
		return Musl
	}
	return Glibc
}

// interpreter returns the ELF interpreter of the file name in root, following
// a symbolic link. It reports false when there is none to read: the file is
// missing, unreadable, not an ELF file, or linked statically.
func interpreter(root fs.FS, name string) (string, bool) {
	f, err := root.Open(name)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	r, ok := f.(io.ReaderAt)
	if !ok {
		return "", false
	}
	exe, err := elf.NewFile(r)
	if err != nil {
		return "", false
	}
	for _, prog := range exe.Progs {
		if prog.Type != elf.PT_INTERP {
			continue
		}
		loader, err := io.ReadAll(prog.Open())
		if err != nil {
			return "", false
		}
		return strings.TrimRight(string(loader), "\x00"), true
	}
	return "", false
}

// muslArches maps Go's name for an architecture to musl's, where they differ.
var muslArches = map[string]string{
	"386":      "i386",
	"amd64":    "x86_64",
	"arm":      "armhf",
	"arm64":    "aarch64",
	"loong64":  "loongarch64",
	"mips64le": "mips64el",
	"mipsle":   "mipsel",
	"ppc64":    "powerpc64",
	"ppc64le":  "powerpc64le",
}

// muslArch returns musl's name for the architecture Go names goarch, as in the
// name of its loader: x86_64 for amd64, say. 32-bit Arm is armhf, the
// hard-float Arm that Alpine's Arm ports use.
func muslArch(goarch string) string {
	if arch, ok := muslArches[goarch]; ok {
		return arch
	}
	return goarch
}
