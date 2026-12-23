package pipeline

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/JakeTRogers/getRelease/v2/internal/archive"
	"github.com/JakeTRogers/getRelease/v2/internal/github"
)

// extractedDirName is the directory inside a work directory that an archive
// Asset is extracted into.
const extractedDirName = "extracted"

// staged is a downloaded Asset in its work directory.
type staged struct {
	workDir string
	// path is the downloaded Asset, empty until the download succeeds.
	path     string
	size     int64
	extracts bool
	// payload is the directory Binaries are found in: the extraction
	// directory for an archive, the work directory for a raw Asset.
	payload string
}

// stage creates a work directory under downloadDir, named for repo at now,
// and downloads asset into it. A download that does not have the Digest
// GitHub reports for asset is refused, and kept; one GitHub reports no Digest
// for is not checked. An archive is extracted into
// the work directory's extractedDirName when extract is set. Each step is
// reported to report as it happens.
func stage(client Client, downloadDir, repo string, now time.Time, asset github.Asset, extract bool, report func(Step)) (staged, error) {
	workDir, err := newWorkDir(downloadDir, repo, now)
	if err != nil {
		return staged{}, err
	}
	s := staged{workDir: workDir, payload: workDir}
	path := filepath.Join(workDir, asset.Name)
	slog.Debug("downloading asset", "url", asset.DownloadURL, "dest", path)
	report(Step{Kind: StepDownloading, Asset: asset})
	size, err := client.DownloadAsset(asset, path)
	if err != nil {
		return s, fmt.Errorf("downloading asset: %w", err)
	}
	s.path, s.size = path, size
	// GitHub reports no Digest for an Asset uploaded before it kept them, and
	// such an Asset is installed unchecked.
	checked := asset.Digest != ""
	report(Step{Kind: StepDownloaded, Asset: asset, Path: path, Size: size, Unchecked: !checked})
	if checked {
		if err := checkDigest(path, asset); err != nil {
			return s, err
		}
	}
	if !extract || !archive.IsArchive(asset.Name) {
		return s, nil
	}
	extractDir := filepath.Join(workDir, extractedDirName)
	if err := archive.Extract(s.path, extractDir); err != nil {
		return s, fmt.Errorf("extracting asset: %w", err)
	}
	s.extracts = true
	s.payload = extractDir
	report(Step{Kind: StepExtracted, Asset: asset, Path: extractDir})
	return s, nil
}

// binaries returns the Binaries in the staged Asset, as paths relative to its
// payload directory. A raw Asset is itself the only Binary, provided it looks
// like an executable.
func (s staged) binaries(asset github.Asset) ([]string, error) {
	if !s.extracts {
		if err := checkRawExecutable(s.path, asset.Name); err != nil {
			return nil, err
		}
		return []string{asset.Name}, nil
	}
	bins, err := archive.FindBinaries(s.payload)
	if err != nil {
		return nil, fmt.Errorf("finding binaries: %w", err)
	}
	if len(bins) == 0 {
		return nil, fmt.Errorf("no installable binaries found in %s", s.payload)
	}
	return bins, nil
}

// makeExecutable gives source, a Binary in the payload, the mode that the
// built-in copy installs with. A download is not executable, nor is every file
// from a zip, and an installCommand that copies, moves or links the file does
// not change that. When source is a link that leads outside the payload it
// fails, rather than change a file there.
func (s staged) makeExecutable(source string) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("making %s executable: %w", source, err)
		}
	}()
	name, err := filepath.Rel(s.payload, source)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(s.payload)
	if err != nil {
		return err
	}
	return errors.Join(root.Chmod(name, 0o755), root.Close())
}

// newWorkDir creates a directory under downloadDir for one download, named
// after the repository and now plus a random suffix, so runs in the same
// second or repositories sharing a name never share a directory. The path
// returned is absolute even when downloadDir is relative, as the installer
// takes only absolute source paths.
func newWorkDir(downloadDir, repo string, now time.Time) (string, error) {
	downloadDir, err := filepath.Abs(downloadDir)
	if err != nil {
		return "", fmt.Errorf("resolving download dir: %w", err)
	}
	if err := os.MkdirAll(downloadDir, 0o755); err != nil {
		return "", fmt.Errorf("creating download dir %s: %w", downloadDir, err)
	}
	dir, err := os.MkdirTemp(downloadDir, fmt.Sprintf("%s-%s-*", repo, now.Format("20060102T150405")))
	if err != nil {
		return "", fmt.Errorf("creating work dir: %w", err)
	}
	// MkdirTemp creates the directory 0700; keep the 0755 previously used,
	// so an installCommand running as another user can read the payload.
	if err := os.Chmod(dir, 0o755); err != nil {
		return "", fmt.Errorf("setting work dir permissions: %w", err)
	}
	return dir, nil
}

// removeWorkDir deletes a work directory once its Binaries are installed and
// the Install is recorded, and reports whether it succeeded. A failure only
// warns: the install itself succeeded, and the leftover files are harmless.
func removeWorkDir(workDir string) bool {
	if err := os.RemoveAll(workDir); err != nil {
		slog.Warn("leaving download directory in place", "dir", workDir, "err", err)
		return false
	}
	return true
}

// checkRawExecutable refuses to install a downloaded non-archive Asset that
// does not look like an executable, such as a file compressed in a format
// getRelease cannot unpack.
func checkRawExecutable(path, assetName string) error {
	ok, err := archive.LooksExecutable(path)
	if err != nil {
		return fmt.Errorf("inspecting %s: %w", assetName, err)
	}
	if !ok {
		return fmt.Errorf("asset %s %w (no ELF, Mach-O, PE, or #! header); it may use an unsupported archive or compression format, use --download-only to fetch it anyway", assetName, ErrNotExecutable)
	}
	return nil
}
