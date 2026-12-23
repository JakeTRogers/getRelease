// Package githubtest stands in for GitHub in the tests of other packages. Its
// client answers from data as the real one answers from GitHub: one table of
// cases, run against both, holds it to that.
package githubtest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
)

// GitHub holds what a test puts on GitHub, and notes what it is asked. A
// repository goes by its owner/repo and an Asset by its name, with the Host and
// a slash before it on any Host but github.com.
type GitHub struct {
	// Releases are the Releases of each repository, most recent first. A
	// repository that is not among them is not found.
	Releases map[string][]github.Release
	// Content is the content of Assets. One that is not among them is Script.
	Content map[string][]byte
	// Failing are the errors that every request about a repository, or the
	// download of an Asset, ends with.
	Failing map[string]error
	// OnRequest, when set, is told about each request before it is answered.
	OnRequest func(request string)

	// Requests are the requests made so far: "latest cli/tool", "tag v1.0.0
	// cli/tool", "list cli/tool" or "download tool.tar.gz".
	Requests []string
	mu       sync.Mutex // guards Requests
}

// Client returns a client for host, or the error for a Host that getRelease
// does not support.
func (g *GitHub) Client(host string) (*Client, error) {
	host, err := github.NormalizeHost(host)
	if err != nil {
		return nil, err
	}
	return &Client{github: g, host: host}, nil
}

// Client asks a GitHub for what it has on one Host.
type Client struct {
	github *GitHub
	host   string
}

// GetLatestRelease returns the most recent Release that is neither a draft nor
// a prerelease.
func (c *Client) GetLatestRelease(owner, repo string) (*github.Release, error) {
	releases, err := c.releases("latest", owner, repo)
	if err != nil {
		return nil, err
	}
	for _, release := range releases {
		if !release.Draft && !release.Prerelease {
			return &release, nil
		}
	}
	return nil, fmt.Errorf("%s/%s has no latest release", owner, repo)
}

// GetReleaseByTag returns the Release tagged tag, or else the one tagged with
// its other spelling. GitHub finds no draft by its tag.
func (c *Client) GetReleaseByTag(owner, repo, tag string) (*github.Release, error) {
	releases, err := c.releases("tag "+tag, owner, repo)
	if err != nil {
		return nil, err
	}
	for _, spelling := range []string{tag, otherSpelling(tag)} {
		for _, release := range releases {
			if release.TagName == spelling && !release.Draft {
				return &release, nil
			}
		}
	}
	return nil, &github.NotFoundError{Resource: fmt.Sprintf("release %s in %s/%s", tag, owner, repo)}
}

// ListReleases returns the limit most recent Releases, or 30 when limit is not
// positive.
func (c *Client) ListReleases(owner, repo string, limit int) ([]github.Release, error) {
	releases, err := c.releases("list", owner, repo)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 30
	}
	return releases[:min(limit, len(releases))], nil
}

// DownloadAsset writes the content of asset to destPath, as a file that cannot
// be run.
func (c *Client) DownloadAsset(asset github.Asset, destPath string) (int64, error) {
	name := c.label(asset.Name)
	c.ask("download " + name)
	if err := c.github.Failing[name]; err != nil {
		return 0, err
	}
	content := c.github.Content[name]
	if content == nil {
		content = []byte(Script)
	}
	if err := os.WriteFile(destPath, content, 0o666); err != nil {
		return 0, err
	}
	return int64(len(content)), nil
}

// releases answers a request for what of owner/repo with a copy of its
// Releases, or nil when it has none.
func (c *Client) releases(what, owner, repo string) ([]github.Release, error) {
	name := c.label(owner + "/" + repo)
	c.ask(what + " " + name)
	if err, _ := findIgnoringCase(c.github.Failing, name); err != nil {
		return nil, err
	}
	releases, ok := findIgnoringCase(c.github.Releases, name)
	if !ok {
		return nil, &github.NotFoundError{Resource: "repository " + owner + "/" + repo}
	}
	var answer []github.Release
	for _, release := range releases {
		release.Assets = slices.Clone(release.Assets)
		answer = append(answer, release)
	}
	return answer, nil
}

// ask notes request, and tells the test about it.
func (c *Client) ask(request string) {
	c.github.mu.Lock()
	c.github.Requests = append(c.github.Requests, request)
	c.github.mu.Unlock()
	if c.github.OnRequest != nil {
		c.github.OnRequest(request)
	}
}

// label returns what a test calls the repository or Asset name on the client's
// Host.
func (c *Client) label(name string) string {
	if c.host == github.DefaultHost {
		return name
	}
	return c.host + "/" + name
}

// findIgnoringCase returns what a test gave for repository, whose
// capitalization GitHub does not care about.
func findIgnoringCase[T any](given map[string]T, repository string) (value T, ok bool) {
	for name, value := range given {
		if strings.EqualFold(name, repository) {
			return value, true
		}
	}
	return value, false
}

// versionTag matches a tag that is a version number, with or without a v.
var versionTag = regexp.MustCompile(`^([vV]?)(\d.*)$`)

// otherSpelling returns a version tag without its v, or with one when it has
// none. Any other tag has only the one spelling.
func otherSpelling(tag string) string {
	switch m := versionTag.FindStringSubmatch(tag); {
	case m == nil:
		return tag
	case m[1] == "":
		return "v" + tag
	default:
		return m[2]
	}
}

// Script is the content of an Asset that a test gives none.
const Script = "#!/bin/sh\nexit 0\n"

const (
	// ScriptDigest is the Digest of Script.
	ScriptDigest = "sha256:306c6ca7407560340797866e077e053627ad409277d1b9da58106fce4cf717cb"
	// OtherDigest is a Digest that no content in the tests has.
	OtherDigest = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
)

// TarGz returns a .tar.gz archive that holds Script, as an executable, at each
// of paths.
func TarGz(paths ...string) []byte {
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	for _, path := range paths {
		err := tw.WriteHeader(&tar.Header{Name: path, Mode: 0o755, Size: int64(len(Script))})
		if err == nil {
			_, err = tw.Write([]byte(Script))
		}
		if err != nil {
			panic(err)
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		panic(err)
	}
	return archive.Bytes()
}
