package platform

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"
	"testing/fstest"
)

// elfExecutable returns a minimal 64-bit ELF executable whose ELF interpreter
// is loader, or that has none, as one linked statically does, when loader is
// empty.
func elfExecutable(t *testing.T, loader string) []byte {
	t.Helper()
	const headerSize, progSize = 64, 56
	header := elf.Header64{
		Ident:     [elf.EI_NIDENT]byte{0x7f, 'E', 'L', 'F', byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), byte(elf.EV_CURRENT)},
		Type:      uint16(elf.ET_EXEC),
		Machine:   uint16(elf.EM_X86_64),
		Version:   uint32(elf.EV_CURRENT),
		Phoff:     headerSize,
		Ehsize:    headerSize,
		Phentsize: progSize,
	}
	var progs []elf.Prog64
	var data []byte
	if loader != "" {
		data = append([]byte(loader), 0)
		progs = append(progs, elf.Prog64{Type: uint32(elf.PT_INTERP), Flags: uint32(elf.PF_R), Off: headerSize + progSize, Filesz: uint64(len(data)), Memsz: uint64(len(data)), Align: 1})
	}
	header.Phnum = uint16(len(progs))
	var b bytes.Buffer
	for _, part := range []any{header, progs} {
		if err := binary.Write(&b, binary.LittleEndian, part); err != nil {
			t.Fatal(err)
		}
	}
	b.Write(data)
	return b.Bytes()
}

func TestDetectLibc(t *testing.T) {
	t.Parallel()

	const (
		muslLoader  = "/lib/ld-musl-x86_64.so.1"
		glibcLoader = "/lib64/ld-linux-x86-64.so.2"
	)
	// sh is a /bin/sh that runs with loader.
	sh := func(loader string) *fstest.MapFile { return &fstest.MapFile{Data: elfExecutable(t, loader)} }
	file := &fstest.MapFile{}
	tests := []struct {
		name   string
		root   fstest.MapFS
		goarch string
		want   Libc
	}{
		{
			name: "sh runs with musl's loader",
			root: fstest.MapFS{"bin/sh": sh(muslLoader), "lib/ld-musl-x86_64.so.1": file},
			want: Musl,
		},
		{
			name: "sh runs with glibc's loader",
			root: fstest.MapFS{"bin/sh": sh(glibcLoader), "lib64/ld-linux-x86-64.so.2": file},
			want: Glibc,
		},
		{
			name: "sh runs with glibc's loader beside musl's, as with Debian's musl-tools",
			root: fstest.MapFS{"bin/sh": sh(glibcLoader), "lib/ld-musl-x86_64.so.1": file},
			want: Glibc,
		},
		{
			name: "sh is a link to a program that runs with musl's loader",
			root: fstest.MapFS{"bin/sh": {Data: []byte("busybox"), Mode: fs.ModeSymlink}, "bin/busybox": sh(muslLoader)},
			want: Musl,
		},
		{
			name: "sh is a link to a program that runs with glibc's loader",
			root: fstest.MapFS{"bin/sh": {Data: []byte("dash"), Mode: fs.ModeSymlink}, "bin/dash": sh(glibcLoader), "lib/ld-musl-x86_64.so.1": file},
			want: Glibc,
		},
		{
			name: "static sh, with musl's loader",
			root: fstest.MapFS{"bin/sh": sh(""), "lib/ld-musl-x86_64.so.1": file},
			want: Musl,
		},
		{
			name: "static sh, without musl's loader",
			root: fstest.MapFS{"bin/sh": sh(""), "lib64/ld-linux-x86-64.so.2": file},
			want: Glibc,
		},
		{
			name: "sh is not an ELF file, with musl's loader",
			root: fstest.MapFS{"bin/sh": {Data: []byte("#!/bin/busybox\n")}, "lib/ld-musl-x86_64.so.1": file},
			want: Musl,
		},
		{
			name: "no sh, with musl's loader",
			root: fstest.MapFS{"lib/ld-musl-x86_64.so.1": file},
			want: Musl,
		},
		{
			name:   "no sh, with musl's loader for aarch64",
			root:   fstest.MapFS{"lib/ld-musl-aarch64.so.1": file},
			goarch: "arm64",
			want:   Musl,
		},
		{
			name:   "no sh, with musl's loader for 32-bit Arm",
			root:   fstest.MapFS{"lib/ld-musl-armhf.so.1": file},
			goarch: "arm",
			want:   Musl,
		},
		{
			name: "no sh, with musl's loader for another architecture only",
			root: fstest.MapFS{"lib/ld-musl-aarch64.so.1": file},
			want: Glibc,
		},
		{
			name:   "no sh, on an architecture Go and musl name alike",
			root:   fstest.MapFS{"lib/ld-musl-riscv64.so.1": file},
			goarch: "riscv64",
			want:   Musl,
		},
		{
			name: "no sh, with musl's loader outside /lib",
			root: fstest.MapFS{"usr/local/musl/lib/ld-musl-x86_64.so.1": file},
			want: Glibc,
		},
		{
			name: "nothing at all",
			root: fstest.MapFS{},
			want: Glibc,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			goarch := tt.goarch
			if goarch == "" {
				goarch = "amd64"
			}
			if got := DetectLibc(tt.root, goarch); got != tt.want {
				t.Errorf("DetectLibc() on %s = %v, want %v", goarch, got, tt.want)
			}
		})
	}
}

// TestInterpreterOfThisSystemsShell reads the ELF interpreter of the /bin/sh
// of the system the tests run on, which is a dynamic loader when /bin/sh is a
// dynamically linked ELF file.
func TestInterpreterOfThisSystemsShell(t *testing.T) {
	t.Parallel()

	loader, ok := interpreter(os.DirFS("/"), "bin/sh")
	if !ok {
		t.Skip("/bin/sh is not a dynamically linked ELF file")
	}
	if !strings.HasPrefix(path.Base(loader), "ld-") {
		t.Errorf("interpreter of /bin/sh = %q, want a dynamic loader such as /lib64/ld-linux-x86-64.so.2", loader)
	}
}
