// Package archive handles extraction of release archives and binary detection.
package archive

import (
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

// kind is how Extract unpacks a format.
type kind int

const (
	// tarArchive is a tar archive, compressed as a whole or not.
	tarArchive kind = iota
	zipArchive
	// compressedFile is a single compressed file, such as "tool.gz".
	compressedFile
)

// format is a kind of file that Extract unpacks.
type format struct {
	kind kind
	// extensions are the file-name extensions the format goes by.
	extensions []string
	// decompress undoes the format's compression. A zip archive has none, as
	// it compresses each entry itself.
	decompress decompressor
}

// formats are the formats Extract unpacks. Compressed tar archives come
// before single compressed files, so that "tool.tar.gz" is a tar archive.
var formats = []format{
	{kind: tarArchive, extensions: []string{".tar"}, decompress: uncompressed},
	{kind: tarArchive, extensions: []string{".tar.gz", ".tgz"}, decompress: gunzip},
	{kind: tarArchive, extensions: []string{".tar.xz", ".txz"}, decompress: unxz},
	{kind: tarArchive, extensions: []string{".tar.bz2", ".tbz2"}, decompress: bunzip2},
	{kind: tarArchive, extensions: []string{".tar.zst", ".tzst"}, decompress: unzstd},
	{kind: zipArchive, extensions: []string{".zip"}},
	{kind: compressedFile, extensions: []string{".gz"}, decompress: gunzip},
	{kind: compressedFile, extensions: []string{".xz"}, decompress: unxz},
	{kind: compressedFile, extensions: []string{".bz2"}, decompress: bunzip2},
	{kind: compressedFile, extensions: []string{".zst"}, decompress: unzstd},
}

// formatOf returns the format of the file named name and the extension it
// goes by, or false when Extract cannot unpack it.
func formatOf(name string) (format, string, bool) {
	lower := strings.ToLower(name)
	for _, f := range formats {
		for _, ext := range f.extensions {
			if strings.HasSuffix(lower, ext) {
				return f, ext, true
			}
		}
	}
	return format{}, "", false
}

// IsArchive returns true when filename has an extension Extract can unpack:
// a tar or zip archive, or a single compressed file such as "tool.gz".
func IsArchive(filename string) bool {
	_, _, ok := formatOf(filename)
	return ok
}

// Extract unpacks the archive at archivePath into destDir, which it creates
// if need be: a tar or zip archive whole, and a single compressed file under
// its name without the compression extension. It runs no other program.
//
// An entry that would land outside destDir fails the extraction: one with an
// absolute path or a ".." component, or a link that leads outside. Device
// files and other special files are skipped.
func Extract(archivePath, destDir string) (err error) {
	slog.Debug("extract: start", "archive", archivePath, "dest", destDir)

	f, ext, ok := formatOf(archivePath)
	if !ok {
		return fmt.Errorf("unsupported archive format: %s", archivePath)
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return fmt.Errorf("create destination %s: %w", destDir, err)
	}
	root, err := os.OpenRoot(destDir)
	if err != nil {
		return fmt.Errorf("open destination %s: %w", destDir, err)
	}
	defer closeJoin(&err, root, "destination "+destDir)

	switch f.kind {
	case compressedFile:
		base := filepath.Base(archivePath)
		name := base[:len(base)-len(ext)]
		slog.Debug("extract: decompressing single file", "archive", archivePath, "name", name)
		err = decompressFile(archivePath, root, name, f.decompress)
	case zipArchive:
		err = extractZip(archivePath, root)
	default:
		err = extractTar(archivePath, root, f.decompress)
	}
	if err != nil {
		return fmt.Errorf("extract %s: %w", archivePath, err)
	}
	return nil
}

// decompressor returns a reader of what r decompresses to.
type decompressor func(r io.Reader) (io.ReadCloser, error)

func uncompressed(r io.Reader) (io.ReadCloser, error) {
	return io.NopCloser(r), nil
}

func gunzip(r io.Reader) (io.ReadCloser, error) {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("open gzip stream: %w", err)
	}
	return zr, nil
}

func bunzip2(r io.Reader) (io.ReadCloser, error) {
	return io.NopCloser(bzip2.NewReader(r)), nil
}

func unxz(r io.Reader) (io.ReadCloser, error) {
	xr, err := xz.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("open xz stream: %w", err)
	}
	return io.NopCloser(xr), nil
}

func unzstd(r io.Reader) (io.ReadCloser, error) {
	// Decoding in the calling goroutine is fast enough for an Asset, and
	// leaves no goroutines running in the background.
	d, err := zstd.NewReader(r, zstd.WithDecoderConcurrency(1))
	if err != nil {
		return nil, fmt.Errorf("open zstd stream: %w", err)
	}
	return d.IOReadCloser(), nil
}

// closeJoin closes c, joining a failure to do so, which names what was
// closed, to *err.
func closeJoin(err *error, c io.Closer, what string) {
	if closeErr := c.Close(); closeErr != nil {
		*err = errors.Join(*err, fmt.Errorf("close %s: %w", what, closeErr))
	}
}

// mkdirAll creates the directory name under root, with any parents it lacks.
func mkdirAll(root *os.Root, name string) error {
	if err := root.MkdirAll(name, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", name, err)
	}
	return nil
}

// writeFile writes what r reads to the file name under root, creating it
// with perm, and any parent directories it lacks.
func writeFile(root *os.Root, name string, perm fs.FileMode, r io.Reader) (err error) {
	if err := mkdirAll(root, filepath.Dir(name)); err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return fmt.Errorf("create file %s: %w", name, err)
	}
	defer closeJoin(&err, f, name)
	if _, err := io.Copy(f, r); err != nil {
		return fmt.Errorf("write file %s: %w", name, err)
	}
	return nil
}

// localPath returns where the archive entry named name goes, as a path
// relative to the extraction directory. It refuses a name that is absolute
// or has a ".." component, since the entry could land outside.
func localPath(name string) (string, error) {
	p := filepath.FromSlash(name)
	isSeparator := func(r rune) bool { return r == '/' || r == '\\' }
	if !filepath.IsLocal(p) || slices.Contains(strings.FieldsFunc(name, isSeparator), "..") {
		return "", fmt.Errorf("archive entry %q would land outside the extraction directory", name)
	}
	return filepath.Clean(p), nil
}

// openDecompressed opens the file at path, and returns a reader of what
// decompress decompresses it to. Closing the reader closes the file.
func openDecompressed(path string, decompress decompressor) (io.ReadCloser, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	r, err := decompress(f)
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return decompressedFile{ReadCloser: r, file: f}, nil
}

// decompressedFile reads a file through its decompressor.
type decompressedFile struct {
	io.ReadCloser
	file *os.File
}

func (d decompressedFile) Close() error {
	return errors.Join(d.ReadCloser.Close(), d.file.Close())
}

// decompressFile decompresses the single compressed file at src, which
// decompress decompresses, into the file name under root. It marks the file
// executable, since only selected release Assets are decompressed.
func decompressFile(src string, root *os.Root, name string, decompress decompressor) (err error) {
	r, err := openDecompressed(src, decompress)
	if err != nil {
		return err
	}
	defer closeJoin(&err, r, src)
	return writeFile(root, name, 0o755, r)
}

// extractZip unpacks the zip archive at zipPath into root.
func extractZip(zipPath string, root *os.Root) (err error) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open zip %s: %w", zipPath, err)
	}
	defer closeJoin(&err, r, "zip reader "+zipPath)

	for _, f := range r.File {
		if err := extractZipFile(f, root); err != nil {
			return err
		}
	}
	return nil
}

func extractZipFile(f *zip.File, root *os.Root) (err error) {
	name, err := localPath(f.Name)
	if err != nil {
		return err
	}
	if f.FileInfo().IsDir() {
		return mkdirAll(root, name)
	}

	rc, err := f.Open()
	if err != nil {
		return fmt.Errorf("open zipped file %s: %w", f.Name, err)
	}
	defer closeJoin(&err, rc, "zipped file "+f.Name)

	perm := f.Mode().Perm()
	if err := writeFile(root, name, perm, rc); err != nil {
		return err
	}
	// Creating the file applied the umask: set the mode the zip records.
	if err := root.Chmod(name, perm); err != nil {
		return fmt.Errorf("chmod %s: %w", name, err)
	}
	return nil
}

// FindBinaries walks dir and returns paths (relative to dir) that look like executables.
// It skips documentation and config files, shared libraries and object files, and
// scripts with a shell extension (helpers and completions; commands that are scripts
// are conventionally extensionless), and detects binaries by magic bytes or exec bit.
// When any binaries are inside a "bin" directory, only those are returned, since
// archives laid out as bin/, lib/, share/ keep supporting executables elsewhere.
func FindBinaries(dir string) ([]string, error) {
	var bins []string

	skipExts := map[string]struct{}{
		".md":   {},
		".txt":  {},
		".rst":  {},
		".html": {},
		".json": {},
		".yaml": {},
		".yml":  {},
		".toml": {},
		".ini":  {},
		".cfg":  {},
		".conf": {},
		".css":  {},
		// shared libraries and object files
		".so":    {},
		".dylib": {},
		".dll":   {},
		".a":     {},
		".o":     {},
		".lib":   {},
		// helper scripts and shell completions
		".sh":   {},
		".bash": {},
		".zsh":  {},
		".fish": {},
		".ps1":  {},
	}

	skipPrefixes := []string{"license", "readme", "changelog", "authors", "contributing", "notice"}

	slog.Debug("find binaries: start", "dir", dir)

	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		// Skip directories and symlinks
		if d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}

		name := d.Name()
		lname := strings.ToLower(name)

		// Skip known prefixes
		for _, p := range skipPrefixes {
			if strings.HasPrefix(lname, p) {
				return nil
			}
		}

		// Skip known text/config extensions
		if ext := strings.ToLower(filepath.Ext(name)); ext != "" {
			if _, ok := skipExts[ext]; ok {
				return nil
			}
		}
		// Skip versioned shared libraries such as libfoo.so.1.2
		if strings.Contains(lname, ".so.") {
			return nil
		}

		// Read file header for magic bytes
		isBin, err := LooksExecutable(path)
		if err != nil {
			// Best effort: skip files we can't open
			return nil
		}

		if !isBin {
			// Fallback: executable permission bit
			info, err := d.Info()
			if err == nil {
				if info.Mode()&0o111 != 0 {
					isBin = true
				}
			}
		}

		if isBin {
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return fmt.Errorf("rel path %s: %w", path, err)
			}
			bins = append(bins, rel)
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", dir, err)
	}

	var inBinDir []string
	for _, bin := range bins {
		if isInBinDir(bin) {
			inBinDir = append(inBinDir, bin)
		}
	}
	if len(inBinDir) > 0 {
		slog.Debug("find binaries: keeping only bin directory entries", "kept", len(inBinDir), "found", len(bins))
		return inBinDir, nil
	}
	return bins, nil
}

// isInBinDir reports whether the relative path rel has a "bin" directory
// component.
func isInBinDir(rel string) bool {
	for part := range strings.SplitSeq(filepath.Dir(rel), string(os.PathSeparator)) {
		if strings.EqualFold(part, "bin") {
			return true
		}
	}
	return false
}

// executableMagics are file headers of native executables and scripts:
// ELF, Mach-O (32/64-bit in both byte orders, and universal), PE, and "#!".
var executableMagics = [][]byte{
	{0x7f, 'E', 'L', 'F'},
	{0xfe, 0xed, 0xfa, 0xce},
	{0xfe, 0xed, 0xfa, 0xcf},
	{0xce, 0xfa, 0xed, 0xfe},
	{0xcf, 0xfa, 0xed, 0xfe},
	{0xca, 0xfe, 0xba, 0xbe},
	{'M', 'Z'},
	{'#', '!'},
}

// LooksExecutable reports whether the file at path starts with the header of
// a native executable or a script.
func LooksExecutable(path string) (bool, error) {
	buf := make([]byte, 4)
	n, err := readFileHeader(path, buf)
	if err != nil {
		return false, err
	}
	for _, magic := range executableMagics {
		if bytes.HasPrefix(buf[:n], magic) {
			return true, nil
		}
	}
	return false, nil
}

func readFileHeader(path string, buf []byte) (n int, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			slog.Warn("closing file header reader failed", "path", path, "err", closeErr)
		}
	}()

	n, err = f.Read(buf)
	if errors.Is(err, io.EOF) {
		return n, nil
	}
	return n, err
}
