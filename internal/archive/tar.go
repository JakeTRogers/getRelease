package archive

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
)

// extractTar unpacks the tar archive at path, which decompress decompresses,
// into root.
func extractTar(path string, root *os.Root, decompress decompressor) (err error) {
	r, err := openDecompressed(path, decompress)
	if err != nil {
		return err
	}
	defer closeJoin(&err, r, path)
	// However the extraction ends, leave no link that leads outside root.
	defer func() { err = errors.Join(err, removeLinksOutside(root)) }()

	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			// Read on to the end of the compressed stream, where its
			// decompressor checks it.
			if _, err := io.Copy(io.Discard, r); err != nil {
				return fmt.Errorf("read %s: %w", path, err)
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("read tar: %w", err)
		}
		if err := extractTarEntry(root, hdr, tr); err != nil {
			return err
		}
	}
}

// extractTarEntry writes the tar entry hdr, whose contents r reads, under
// root.
func extractTarEntry(root *os.Root, hdr *tar.Header, r io.Reader) error {
	switch hdr.Typeflag {
	case tar.TypeDir, tar.TypeSymlink, tar.TypeLink, tar.TypeReg, tar.TypeGNUSparse:
		// Extracted below.
	default:
		// Device files, FIFOs, and metadata such as a pax global header.
		slog.Debug("extract: skipping special file", "name", hdr.Name, "type", string(hdr.Typeflag))
		return nil
	}
	name, err := localPath(hdr.Name)
	if err != nil {
		return err
	}
	switch hdr.Typeflag {
	case tar.TypeDir:
		return mkdirAll(root, name)
	case tar.TypeSymlink:
		// removeLinksOutside checks where it leads, once every entry is in.
		if err := mkdirAll(root, filepath.Dir(name)); err != nil {
			return err
		}
		if err := root.Symlink(filepath.FromSlash(hdr.Linkname), name); err != nil {
			return fmt.Errorf("create symlink %s: %w", name, err)
		}
		return nil
	case tar.TypeLink:
		// A hard link names another entry, by its path in the archive.
		target, err := localPath(hdr.Linkname)
		if err != nil {
			return fmt.Errorf("archive entry %q links outside the extraction directory, to %s", hdr.Name, hdr.Linkname)
		}
		if err := mkdirAll(root, filepath.Dir(name)); err != nil {
			return err
		}
		if err := root.Link(target, name); err != nil {
			return fmt.Errorf("create hard link %s: %w", name, err)
		}
		return nil
	default:
		return writeFile(root, name, hdr.FileInfo().Mode().Perm(), r)
	}
}

// removeLinksOutside follows every symlink under root, and removes each one
// that leads outside it, failing if there was one. Each is checked once the
// extraction ends, not as it is extracted, because where a link leads can
// change with the links extracted after it, such as one it leads through.
func removeLinksOutside(root *os.Root) error {
	var refused []error
	err := fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		name := filepath.FromSlash(path)
		if _, err := root.Stat(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			refused = append(refused, fmt.Errorf("archive entry %q links outside the extraction directory: %w", path, err))
			return root.Remove(name)
		}
		return nil
	})
	return errors.Join(append(refused, err)...)
}
