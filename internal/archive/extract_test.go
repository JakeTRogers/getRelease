package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

func TestIsArchive(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		want bool
	}{
		{"foo.tar.gz", true},
		{"foo.tgz", true},
		{"foo.tar.xz", true},
		{"foo.txz", true},
		{"foo.tar.bz2", true},
		{"foo.tbz2", true},
		{"foo.tar.zst", true},
		{"foo.tzst", true},
		{"foo.tar", true},
		{"foo.zip", true},
		{"foo.exe", false},
		{"foo", false},
		{"Foo.TAR.GZ", true},
		{"tool-linux-amd64.gz", true},
		{"tool-linux-amd64.bz2", true},
		{"tool-linux-amd64.xz", true},
		{"tool-linux-amd64.zst", true},
		{"tool-linux-amd64.7z", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := IsArchive(tc.name)
			if got != tc.want {
				t.Fatalf("IsArchive(%q) = %v; want %v", tc.name, got, tc.want)
			}
		})
	}
}

const script = "#!/bin/sh\necho hi\n"

// tarEntry is one entry of a tar archive that a test builds: its header and,
// for a regular file, its contents.
type tarEntry struct {
	hdr  tar.Header
	body string
}

func tarDir(name string) tarEntry {
	return tarEntry{hdr: tar.Header{Typeflag: tar.TypeDir, Name: name, Mode: 0o755}}
}

func tarFile(name string, mode int64, body string) tarEntry {
	return tarEntry{hdr: tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: mode, Size: int64(len(body))}, body: body}
}

func tarSymlink(name, target string) tarEntry {
	return tarEntry{hdr: tar.Header{Typeflag: tar.TypeSymlink, Name: name, Linkname: target, Mode: 0o777}}
}

func tarHardLink(name, target string) tarEntry {
	return tarEntry{hdr: tar.Header{Typeflag: tar.TypeLink, Name: name, Linkname: target, Mode: 0o755}}
}

// buildTar returns a tar archive holding entries, in order.
func buildTar(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		hdr := e.hdr
		if err := tw.WriteHeader(&hdr); err != nil {
			t.Fatalf("write tar header %s: %v", hdr.Name, err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatalf("write tar entry %s: %v", hdr.Name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// buildZip returns a zip archive holding one file, named name, with body.
func buildZip(t *testing.T, name, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// compress returns data compressed as a file with the extension ext is: one
// of ".gz", ".bz2", ".xz", ".zst", or "" for data as it is.
func compress(t *testing.T, ext string, data []byte) []byte {
	t.Helper()
	switch ext {
	case "":
		return data
	case ".bz2":
		// The standard library reads bzip2 but cannot write it.
		if _, err := exec.LookPath("bzip2"); err != nil {
			t.Skip("bzip2 not installed")
		}
		cmd := exec.Command("bzip2", "--stdout")
		cmd.Stdin = bytes.NewReader(data)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("bzip2: %v", err)
		}
		return out
	}
	var buf bytes.Buffer
	var w io.WriteCloser
	switch ext {
	case ".gz":
		w = gzip.NewWriter(&buf)
	case ".xz":
		xw, err := xz.NewWriter(&buf)
		if err != nil {
			t.Fatal(err)
		}
		w = xw
	case ".zst":
		zw, err := zstd.NewWriter(&buf)
		if err != nil {
			t.Fatal(err)
		}
		w = zw
	default:
		t.Fatalf("compress: unknown extension %q", ext)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// withoutPrograms leaves only an empty directory on PATH, so that running
// any program by name fails.
func withoutPrograms(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
}

// writeArchive writes data to a file named name in a directory of its own
// and returns its path.
func writeArchive(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// wantFile fails t unless path is a regular file holding body, executable
// when executable is set and not otherwise.
func wantFile(t *testing.T, path, body string, executable bool) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("want file %s: %v", path, err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("%s is %v, want a regular file", path, info.Mode().Type())
	}
	if got := info.Mode().Perm()&0o111 != 0; got != executable {
		t.Errorf("%s mode = %v, want executable %v", path, info.Mode().Perm(), executable)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != body {
		t.Errorf("%s holds %q, want %q", path, got, body)
	}
}

// Not parallel: each case empties PATH, to show that no program is run.
func TestExtractUnpacksTarArchivesWithoutPrograms(t *testing.T) {
	tree := []tarEntry{
		tarDir("tool-1.0/"),
		tarFile("tool-1.0/bin/tool", 0o755, script),
		tarFile("tool-1.0/README.md", 0o644, "docs"),
	}
	cases := []struct {
		name        string
		compression string
	}{
		{name: "tool.tar"},
		{name: "tool.tar.gz", compression: ".gz"},
		{name: "tool.tgz", compression: ".gz"},
		{name: "tool.tar.bz2", compression: ".bz2"},
		{name: "tool.tbz2", compression: ".bz2"},
		{name: "tool.tar.xz", compression: ".xz"},
		{name: "tool.txz", compression: ".xz"},
		{name: "tool.tar.zst", compression: ".zst"},
		{name: "tool.tzst", compression: ".zst"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			archivePath := writeArchive(t, tc.name, compress(t, tc.compression, buildTar(t, tree...)))
			withoutPrograms(t)

			dest := t.TempDir()
			if err := Extract(archivePath, dest); err != nil {
				t.Fatalf("Extract(%s) error: %v", tc.name, err)
			}
			wantFile(t, filepath.Join(dest, "tool-1.0", "bin", "tool"), script, true)
			wantFile(t, filepath.Join(dest, "tool-1.0", "README.md"), "docs", false)
		})
	}
}

func TestExtractChecksTheWholeCompressedTarArchive(t *testing.T) {
	t.Parallel()

	data := compress(t, ".gz", buildTar(t, tarFile("tool", 0o755, script)))
	// A gzip stream ends with the CRC-32 of what it holds, then its size.
	data[len(data)-8] ^= 0xff
	archivePath := writeArchive(t, "tool.tar.gz", data)

	if err := Extract(archivePath, t.TempDir()); !errors.Is(err, gzip.ErrChecksum) {
		t.Fatalf("Extract() error = %v, want %v", err, gzip.ErrChecksum)
	}
}

func TestExtractKeepsLinksThatStayInside(t *testing.T) {
	t.Parallel()

	archivePath := writeArchive(t, "tool.tar", buildTar(t,
		tarFile("tool-1.0/libexec/tool", 0o755, script),
		tarSymlink("tool-1.0/bin/tool", "../libexec/tool"),
		tarHardLink("tool-1.0/tool", "tool-1.0/libexec/tool"),
	))
	dest := t.TempDir()
	if err := Extract(archivePath, dest); err != nil {
		t.Fatalf("Extract() error: %v", err)
	}

	symlink := filepath.Join(dest, "tool-1.0", "bin", "tool")
	if target, err := os.Readlink(symlink); err != nil || target != filepath.FromSlash("../libexec/tool") {
		t.Errorf("Readlink(%s) = %q, %v; want ../libexec/tool", symlink, target, err)
	}
	if got, err := os.ReadFile(symlink); err != nil || string(got) != script {
		t.Errorf("reading through %s = %q, %v; want the script", symlink, got, err)
	}

	linked, err := os.Stat(filepath.Join(dest, "tool-1.0", "libexec", "tool"))
	if err != nil {
		t.Fatal(err)
	}
	hardLink, err := os.Lstat(filepath.Join(dest, "tool-1.0", "tool"))
	if err != nil {
		t.Fatalf("want hard link: %v", err)
	}
	if !os.SameFile(linked, hardLink) {
		t.Errorf("tool-1.0/tool is not a hard link to tool-1.0/libexec/tool")
	}
}

func TestExtractZip(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "test.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("foo.txt")
	if err != nil {
		if closeErr := zw.Close(); closeErr != nil {
			t.Fatalf("close zip writer: %v", closeErr)
		}
		if closeErr := f.Close(); closeErr != nil {
			t.Fatalf("close zip file: %v", closeErr)
		}
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("zipcontent")); err != nil {
		if closeErr := zw.Close(); closeErr != nil {
			t.Fatalf("close zip writer: %v", closeErr)
		}
		if closeErr := f.Close(); closeErr != nil {
			t.Fatalf("close zip file: %v", closeErr)
		}
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close zip file: %v", err)
	}

	dest := t.TempDir()
	if err := Extract(zipPath, dest); err != nil {
		t.Fatalf("Extract(zip) failed: %v", err)
	}
	got := filepath.Join(dest, "foo.txt")
	b, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("read extracted file: %v", err)
	}
	if string(b) != "zipcontent" {
		t.Fatalf("unexpected content: %q", string(b))
	}
}

func TestExtractSkipsSpecialFiles(t *testing.T) {
	t.Parallel()

	archivePath := writeArchive(t, "tool.tar", buildTar(t,
		// GNU tar names a pax global header after a file in $TMPDIR. It holds
		// metadata, not a file, so its absolute name refuses nothing.
		tarEntry{hdr: tar.Header{
			Typeflag:   tar.TypeXGlobalHeader,
			Name:       "/tmp/GlobalHead.1234.1",
			PAXRecords: map[string]string{"comment": "release build"},
		}},
		tarEntry{hdr: tar.Header{Typeflag: tar.TypeChar, Name: "dev/tty", Mode: 0o666, Devmajor: 5}},
		tarEntry{hdr: tar.Header{Typeflag: tar.TypeBlock, Name: "dev/sda", Mode: 0o660, Devmajor: 8}},
		tarEntry{hdr: tar.Header{Typeflag: tar.TypeFifo, Name: "pipe", Mode: 0o644}},
		tarFile("tool", 0o755, script),
	))
	dest := t.TempDir()
	if err := Extract(archivePath, dest); err != nil {
		t.Fatalf("Extract() error: %v", err)
	}

	wantFile(t, filepath.Join(dest, "tool"), script, true)
	for _, skipped := range []string{"dev/tty", "dev/sda", "pipe", "tmp"} {
		if _, err := os.Lstat(filepath.Join(dest, filepath.FromSlash(skipped))); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s was extracted (Lstat error %v), want it skipped", skipped, err)
		}
	}
}

func TestExtractRefusesEntriesThatLandOutside(t *testing.T) {
	t.Parallel()

	// Each archive is built knowing base, the directory that holds dest, the
	// extraction directory, and secret, a file beside it.
	cases := []struct {
		name  string
		file  string
		build func(t *testing.T, base string) []byte
		// escaped is what must not exist afterwards, relative to base.
		escaped string
	}{
		{
			name: "absolute path",
			file: "tool.tar",
			build: func(t *testing.T, base string) []byte {
				return buildTar(t, tarFile(filepath.ToSlash(filepath.Join(base, "evil")), 0o755, script))
			},
			escaped: "evil",
		},
		{
			name:    "parent directory",
			file:    "tool.tar",
			build:   func(t *testing.T, _ string) []byte { return buildTar(t, tarFile("../evil", 0o755, script)) },
			escaped: "evil",
		},
		{
			name:    "parent directory inside the path",
			file:    "tool.tar",
			build:   func(t *testing.T, _ string) []byte { return buildTar(t, tarFile("tool/../../evil", 0o755, script)) },
			escaped: "evil",
		},
		{
			name: "symlink to an absolute path",
			file: "tool.tar",
			build: func(t *testing.T, base string) []byte {
				return buildTar(t, tarSymlink("tool", filepath.Join(base, "secret")))
			},
			escaped: "dest/tool",
		},
		{
			name:    "symlink climbing out",
			file:    "tool.tar",
			build:   func(t *testing.T, _ string) []byte { return buildTar(t, tarSymlink("bin/tool", "../../secret")) },
			escaped: "dest/bin/tool",
		},
		{
			name: "symlink climbing out through another",
			file: "tool.tar",
			build: func(t *testing.T, _ string) []byte {
				// a/l leads to dest itself, so a/l/m is dest/m, and its
				// target is beside dest.
				return buildTar(t, tarSymlink("a/l", ".."), tarSymlink("a/l/m", "../secret"))
			},
			escaped: "dest/m",
		},
		{
			name: "file written through a symlink climbing out",
			file: "tool.tar",
			build: func(t *testing.T, _ string) []byte {
				return buildTar(t, tarSymlink("out", ".."), tarFile("out/evil", 0o755, script))
			},
			escaped: "evil",
		},
		{
			name:    "hard link climbing out",
			file:    "tool.tar",
			build:   func(t *testing.T, _ string) []byte { return buildTar(t, tarHardLink("tool", "../secret")) },
			escaped: "dest/tool",
		},
		{
			name: "zip absolute path",
			file: "tool.zip",
			build: func(t *testing.T, base string) []byte {
				return buildZip(t, filepath.ToSlash(filepath.Join(base, "evil")), script)
			},
			escaped: "evil",
		},
		{
			name:    "zip parent directory",
			file:    "tool.zip",
			build:   func(t *testing.T, _ string) []byte { return buildZip(t, "../evil", script) },
			escaped: "evil",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			base := t.TempDir()
			if err := os.WriteFile(filepath.Join(base, "secret"), []byte("secret"), 0o600); err != nil {
				t.Fatal(err)
			}
			archivePath := writeArchive(t, tc.file, tc.build(t, base))

			err := Extract(archivePath, filepath.Join(base, "dest"))
			if err == nil || !strings.Contains(err.Error(), "outside the extraction directory") {
				t.Fatalf("Extract() error = %v, want the entry outside the extraction directory refused", err)
			}
			if _, err := os.Lstat(filepath.Join(base, filepath.FromSlash(tc.escaped))); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s is there after the refusal (Lstat error %v)", tc.escaped, err)
			}
		})
	}
}

func TestFindBinaries(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()

	// ELF header
	elfPath := filepath.Join(tmp, "binprog")
	elfData := append([]byte{0x7f, 'E', 'L', 'F'}, make([]byte, 100)...)
	if err := os.WriteFile(elfPath, elfData, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(tmp, "README.md"), []byte("r"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "LICENSE"), []byte("l"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "notes.txt"), []byte("n"), 0o644); err != nil {
		t.Fatal(err)
	}

	bins, err := FindBinaries(tmp)
	if err != nil {
		t.Fatalf("FindBinaries error: %v", err)
	}
	if len(bins) != 1 {
		t.Fatalf("expected 1 binary, got %d: %v", len(bins), bins)
	}
	if bins[0] != "binprog" {
		t.Fatalf("unexpected binary name: %s", bins[0])
	}
}

func TestExtractUnsupportedFormat(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	fakeArchive := filepath.Join(tmp, "file.unknown")
	if err := os.WriteFile(fakeArchive, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Extract(fakeArchive, t.TempDir()); err == nil {
		t.Fatal("expected error for unsupported format")
	}
}

func TestExtractZipWithDirectory(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "withdir.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	// Create a directory entry
	if _, err := zw.Create("subdir/"); err != nil {
		if closeErr := zw.Close(); closeErr != nil {
			t.Fatalf("close zip writer: %v", closeErr)
		}
		if closeErr := f.Close(); closeErr != nil {
			t.Fatalf("close zip file: %v", closeErr)
		}
		t.Fatal(err)
	}
	w, err := zw.Create("subdir/inner.txt")
	if err != nil {
		if closeErr := zw.Close(); closeErr != nil {
			t.Fatalf("close zip writer: %v", closeErr)
		}
		if closeErr := f.Close(); closeErr != nil {
			t.Fatalf("close zip file: %v", closeErr)
		}
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("nested")); err != nil {
		t.Fatalf("write zip entry: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close zip file: %v", err)
	}

	dest := t.TempDir()
	if err := Extract(zipPath, dest); err != nil {
		t.Fatalf("Extract(zip with dir) failed: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dest, "subdir", "inner.txt"))
	if err != nil {
		t.Fatalf("read nested file: %v", err)
	}
	if string(b) != "nested" {
		t.Fatalf("unexpected content: %q", string(b))
	}
}

func TestFindBinaries_MultipleTypes(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()

	// PE binary (MZ header)
	if err := os.WriteFile(filepath.Join(tmp, "app.exe"), append([]byte{'M', 'Z'}, make([]byte, 50)...), 0o755); err != nil {
		t.Fatalf("write PE fixture: %v", err)
	}

	// Mach-O binary
	if err := os.WriteFile(filepath.Join(tmp, "app_mac"), append([]byte{0xfe, 0xed, 0xfa, 0xce}, make([]byte, 50)...), 0o755); err != nil {
		t.Fatalf("write Mach-O fixture: %v", err)
	}

	// Shebang script
	if err := os.WriteFile(filepath.Join(tmp, "script"), []byte("#!/bin/bash\necho hi"), 0o755); err != nil {
		t.Fatalf("write script fixture: %v", err)
	}

	// File with exec bit but no magic bytes
	if err := os.WriteFile(filepath.Join(tmp, "execfile"), []byte("just data"), 0o755); err != nil {
		t.Fatalf("write exec fixture: %v", err)
	}

	// Non-executable, non-magic — should NOT be found
	if err := os.WriteFile(filepath.Join(tmp, "data.dat"), []byte("no exec"), 0o644); err != nil {
		t.Fatalf("write data fixture: %v", err)
	}

	// Config files — should be skipped
	if err := os.WriteFile(filepath.Join(tmp, "config.yaml"), []byte("k: v"), 0o644); err != nil {
		t.Fatalf("write yaml fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "settings.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("write json fixture: %v", err)
	}

	bins, err := FindBinaries(tmp)
	if err != nil {
		t.Fatalf("FindBinaries error: %v", err)
	}
	if len(bins) != 4 {
		t.Fatalf("expected 4 binaries, got %d: %v", len(bins), bins)
	}
}

// writeFixtures writes each relative path in files with the given content and
// mode 0755 under dir.
func writeFixtures(t *testing.T, dir string, files map[string][]byte) {
	t.Helper()
	for rel, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFindBinaries_SkipsLibrariesAndHelperScripts(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()

	elf := append([]byte{0x7f, 'E', 'L', 'F'}, make([]byte, 50)...)
	machO := append([]byte{0xcf, 0xfa, 0xed, 0xfe}, make([]byte, 50)...)
	script := []byte("#!/bin/sh\necho hi\n")
	writeFixtures(t, tmp, map[string][]byte{
		"tool":                         elf,
		"tool-tmux":                    script,
		"runtime/grammars/rust.so":     elf,
		"lib/libfoo.so.1.2":            elf,
		"lib/libbar.dylib":             machO,
		"lib/foo.dll":                  {'M', 'Z', 0},
		"install-man-page.sh":          script,
		"contrib/completion/tool.bash": script,
		"contrib/completion/tool.fish": script,
		"contrib/completion/tool.ps1":  script,
	})

	bins, err := FindBinaries(tmp)
	if err != nil {
		t.Fatalf("FindBinaries error: %v", err)
	}
	want := []string{"tool", "tool-tmux"}
	if !reflect.DeepEqual(bins, want) {
		t.Fatalf("FindBinaries() = %v, want %v", bins, want)
	}
}

func TestFindBinaries_PrefersBinDirectory(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()

	elf := append([]byte{0x7f, 'E', 'L', 'F'}, make([]byte, 50)...)
	writeFixtures(t, tmp, map[string][]byte{
		"app-linux/bin/app":                  elf,
		"app-linux/bin/app-helper":           []byte("#!/bin/sh\n"),
		"app-linux/libexec/app-worker":       elf,
		"app-linux/share/app/scripts/runner": []byte("#!/bin/sh\n"),
	})

	bins, err := FindBinaries(tmp)
	if err != nil {
		t.Fatalf("FindBinaries error: %v", err)
	}
	want := []string{
		filepath.Join("app-linux", "bin", "app"),
		filepath.Join("app-linux", "bin", "app-helper"),
	}
	if !reflect.DeepEqual(bins, want) {
		t.Fatalf("FindBinaries() = %v, want %v", bins, want)
	}
}

func TestFindBinaries_EmptyDir(t *testing.T) {
	t.Parallel()
	bins, err := FindBinaries(t.TempDir())
	if err != nil {
		t.Fatalf("FindBinaries error: %v", err)
	}
	if len(bins) != 0 {
		t.Fatalf("expected 0 binaries, got %d: %v", len(bins), bins)
	}
}

// Not parallel: each case empties PATH, to show that no program is run.
func TestExtractSingleCompressedFileWithoutPrograms(t *testing.T) {
	for _, ext := range []string{".gz", ".bz2", ".xz", ".zst"} {
		t.Run(ext, func(t *testing.T) {
			archivePath := writeArchive(t, "tool-linux-amd64"+ext, compress(t, ext, []byte(script)))
			withoutPrograms(t)

			dest := t.TempDir()
			if err := Extract(archivePath, dest); err != nil {
				t.Fatalf("Extract(%s) error: %v", ext, err)
			}
			wantFile(t, filepath.Join(dest, "tool-linux-amd64"), script, true)
			bins, err := FindBinaries(dest)
			if err != nil {
				t.Fatalf("FindBinaries error: %v", err)
			}
			if len(bins) != 1 || bins[0] != "tool-linux-amd64" {
				t.Fatalf("FindBinaries() = %v, want [tool-linux-amd64]", bins)
			}
		})
	}
}

func TestExtractCorruptGzip(t *testing.T) {
	t.Parallel()

	archivePath := filepath.Join(t.TempDir(), "tool.gz")
	if err := os.WriteFile(archivePath, []byte("not gzip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Extract(archivePath, t.TempDir()); err == nil {
		t.Fatal("Extract() error = nil, want gzip error")
	}
}

func TestLooksExecutable(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		header []byte
		want   bool
	}{
		{"elf", []byte{0x7f, 'E', 'L', 'F', 2, 1}, true},
		{"mach-o 64-bit little-endian", []byte{0xcf, 0xfa, 0xed, 0xfe, 7, 0}, true},
		{"mach-o 32-bit little-endian", []byte{0xce, 0xfa, 0xed, 0xfe, 7, 0}, true},
		{"mach-o big-endian", []byte{0xfe, 0xed, 0xfa, 0xcf, 0, 0}, true},
		{"mach-o universal", []byte{0xca, 0xfe, 0xba, 0xbe, 0, 0}, true},
		{"pe", []byte{'M', 'Z', 0x90, 0}, true},
		{"script", []byte("#!/bin/sh\n"), true},
		{"gzip", []byte{0x1f, 0x8b, 0x08, 0}, false},
		{"zstd", []byte{0x28, 0xb5, 0x2f, 0xfd}, false},
		{"text", []byte("hello"), false},
		{"empty", nil, false},
	}

	dir := t.TempDir()
	for _, tc := range cases {
		path := filepath.Join(dir, tc.name)
		if err := os.WriteFile(path, tc.header, 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := LooksExecutable(path)
		if err != nil {
			t.Fatalf("LooksExecutable(%s) error: %v", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("LooksExecutable(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
