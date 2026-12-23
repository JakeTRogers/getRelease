// Package github provides a client for the GitHub Releases API.
package github

import "time"

// Release represents a GitHub release.
type Release struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	PublishedAt time.Time `json:"published_at"`
	Prerelease  bool      `json:"prerelease"`
	Draft       bool      `json:"draft"`
	HTMLURL     string    `json:"html_url"`
	Assets      []Asset   `json:"assets"`
}

// DisplayName returns the best human-readable name for the release.
func (r Release) DisplayName() string {
	if r.Name != "" {
		return r.Name
	}
	return r.TagName
}

// Asset represents a downloadable file attached to a GitHub release.
type Asset struct {
	Name string `json:"name"`
	// DownloadURL is the public browser download URL, which
	// Client.DownloadAsset downloads from without the token.
	DownloadURL string `json:"browser_download_url"`
	// APIURL is the REST API endpoint for the asset, which
	// Client.DownloadAsset downloads through, with the token, when the asset
	// needs it: private-repo assets are only served through the API.
	APIURL      string `json:"url"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
	// Digest is the Asset's Digest as GitHub reports it, "sha256:<hex>".
	// It is empty, and left out of JSON, for an Asset GitHub reports null
	// for: one uploaded before GitHub computed Digests.
	Digest        string    `json:"digest,omitempty"`
	DownloadCount int       `json:"download_count"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}
