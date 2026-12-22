package pipeline

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
)

// checkDigest refuses the download of asset at path when it does not have
// the Digest GitHub reports for asset. An Asset GitHub reports no Digest for
// is not checked.
func checkDigest(path string, asset github.Asset) error {
	if asset.Digest == "" {
		return nil
	}
	got, err := digestOf(path)
	if err != nil {
		return fmt.Errorf("checking the Digest of %s: %w", asset.Name, err)
	}
	if got != asset.Digest {
		return fmt.Errorf("asset %s %w: GitHub reports %s, but the download has %s", asset.Name, ErrDigestMismatch, asset.Digest, got)
	}
	return nil
}

// checkRecordedDigest refuses asset, chosen from rel, when pkg was installed
// from it and GitHub no longer reports the Digest History recorded for it:
// the file was replaced after the Install. It compares only when pkg is at
// rel and recorded a Digest for an Asset of asset's name.
func checkRecordedDigest(pkg *history.Package, rel *github.Release, asset github.Asset) error {
	if pkg == nil || pkg.Tag != rel.TagName || pkg.Asset.Name != asset.Name || pkg.Asset.Digest == "" {
		return nil
	}
	if asset.Digest == pkg.Asset.Digest {
		return nil
	}
	now := "GitHub now reports " + asset.Digest
	if asset.Digest == "" {
		now = "GitHub now reports none"
	}
	return fmt.Errorf("asset %s of release %s %w: its Digest was %s, %s, uploaded %s (to accept the new file, run getRelease history remove %s, then install it again)",
		asset.Name, rel.TagName, ErrAssetReplaced, pkg.Asset.Digest, now, uploadTime(asset), pkg.Label())
}

// uploadTime says when asset's file was uploaded, as GitHub reports it.
func uploadTime(asset github.Asset) string {
	at := asset.UpdatedAt
	if at.IsZero() {
		at = asset.CreatedAt
	}
	if at.IsZero() {
		return "at an unknown time"
	}
	return at.UTC().Format("2006-01-02 15:04 UTC")
}

// digestOf returns the Digest of the file at path, in the form GitHub
// reports Digests in: "sha256:<hex>".
func digestOf(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	_, copyErr := io.Copy(sum, f)
	if err := errors.Join(copyErr, f.Close()); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(sum.Sum(nil)), nil
}
