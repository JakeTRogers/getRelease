package githubtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/packages"
)

// TestAnswersAsTheRealClient holds the stand-in to the real client. It asks both
// the same questions, about one GitHub: the stand-in answers from what a test
// puts there, and the real client asks a server that has the same.
func TestAnswersAsTheRealClient(t *testing.T) {
	t.Parallel()

	published := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	assets := []github.Asset{{Name: "tool_linux_amd64", Size: 42}}
	draft := github.Release{TagName: "v3.0.0", Draft: true, Assets: assets}
	candidate := github.Release{TagName: "v2.0.0-rc.1", Prerelease: true, PublishedAt: published, Assets: assets}
	stable := github.Release{TagName: "v1.2.3", Name: "Tool 1.2.3", PublishedAt: published, Assets: assets}
	bare := github.Release{TagName: "1.1.0", PublishedAt: published, Assets: assets}
	named := github.Release{TagName: "vnightly", PublishedAt: published, Assets: assets}
	// many are more than two pages of the most that GitHub lists on one.
	many := make([]github.Release, 250)
	for i := range many {
		many[i].TagName = fmt.Sprintf("v1.%d.0", len(many)-i)
	}
	gh := &GitHub{
		Releases: map[string][]github.Release{
			"cli/tool":    {draft, candidate, stable, bare, named},
			"cli/both":    {{TagName: "v1.0.0", Name: "with a v"}, {TagName: "1.0.0", Name: "without"}},
			"cli/preview": {draft, candidate},
			"cli/empty":   {},
			"cli/many":    many,
			"cli/changed": {{TagName: "v1.0.0", Assets: []github.Asset{{Name: "tool_linux_amd64"}}}},
			"cli/failing": {stable},
		},
		Content: map[string][]byte{"tool.tar.gz": []byte("an archive")},
		Failing: map[string]error{"cli/failing": errors.New("boom"), "tool.zip": errors.New("boom")},
	}
	standIn, err := gh.Client(github.DefaultHost)
	if err != nil {
		t.Fatal(err)
	}
	srv := serve(t, gh)
	clients := map[string]packages.Client{
		"stand-in":    standIn,
		"real client": github.NewClientWithHTTP(srv.Client(), srv.URL),
	}

	// A question asks a client one thing.
	type question func(c packages.Client) (any, error)
	latest := func(owner, repo string) question {
		return func(c packages.Client) (any, error) { return c.GetLatestRelease(owner, repo) }
	}
	byTag := func(repo, tag string) question {
		return func(c packages.Client) (any, error) { return c.GetReleaseByTag("cli", repo, tag) }
	}
	list := func(repo string, limit int) question {
		return func(c packages.Client) (any, error) { return c.ListReleases("cli", repo, limit) }
	}
	// listTwice changes all that the client answers before it asks again.
	listTwice := func(repo string) question {
		return func(c packages.Client) (any, error) {
			releases, err := c.ListReleases("cli", repo, 10)
			for _, release := range releases {
				clear(release.Assets)
			}
			clear(releases)
			if err != nil {
				return releases, err
			}
			return c.ListReleases("cli", repo, 10)
		}
	}
	// file is what a download left on disk; the zero file is none. size is
	// what the client says it wrote.
	type file struct {
		size    int64
		content string
		mode    fs.FileMode
	}
	download := func(asset string) question {
		return func(c packages.Client) (any, error) {
			path := filepath.Join(t.TempDir(), asset)
			size, err := c.DownloadAsset(github.Asset{Name: asset, DownloadURL: srv.URL + "/download/" + asset}, path)
			got := file{size: size}
			if info, statErr := os.Stat(path); statErr == nil {
				content, readErr := os.ReadFile(path)
				got.content, got.mode = string(content), info.Mode()
				err = errors.Join(err, readErr)
			}
			return got, err
		}
	}
	// A file that nothing makes executable has the mode of any new file, which
	// is the umask's to say.
	plain := filepath.Join(t.TempDir(), "plain")
	if err := os.WriteFile(plain, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(plain)
	if err != nil {
		t.Fatal(err)
	}
	newFile := info.Mode()

	tests := []struct {
		name string
		ask  question
		want any
		// wantNotFound is what a *github.NotFoundError says is not there.
		wantNotFound string
		// wantErr is whether there is no answer for any other reason.
		wantErr bool
	}{
		{name: "latest Release passes over drafts and prereleases", ask: latest("cli", "tool"), want: &stable},
		{name: "latest Release of a repository in another capitalization", ask: latest("CLI", "Tool"), want: &stable},
		{name: "latest Release of only drafts and prereleases", ask: latest("cli", "preview"), wantErr: true},
		{name: "latest Release of none", ask: latest("cli", "empty"), wantErr: true},
		{name: "latest Release of an unknown repository", ask: latest("cli", "missing"), wantNotFound: "repository cli/missing"},
		{name: "latest Release of a repository that fails", ask: latest("cli", "failing"), wantErr: true},

		{name: "tag as it is", ask: byTag("tool", "v1.2.3"), want: &stable},
		{name: "tag without the v it has", ask: byTag("tool", "1.2.3"), want: &stable},
		{name: "tag with a v it does not have", ask: byTag("tool", "v1.1.0"), want: &bare},
		{name: "tag with a capital V it does not have", ask: byTag("tool", "V1.1.0"), want: &bare},
		{name: "tag with a v, when there is one without too", ask: byTag("both", "v1.0.0"), want: &github.Release{TagName: "v1.0.0", Name: "with a v"}},
		{name: "tag without a v, when there is one with it too", ask: byTag("both", "1.0.0"), want: &github.Release{TagName: "1.0.0", Name: "without"}},
		{name: "tag without the v it has, which is no version number", ask: byTag("tool", "nightly"), wantNotFound: "release nightly in cli/tool"},
		{name: "tag of a prerelease", ask: byTag("tool", "v2.0.0-rc.1"), want: &candidate},
		{name: "tag of a draft", ask: byTag("tool", "v3.0.0"), wantNotFound: "release v3.0.0 in cli/tool"},
		{name: "unknown tag", ask: byTag("tool", "v9.9.9"), wantNotFound: "release v9.9.9 in cli/tool"},
		{name: "tag in an unknown repository", ask: byTag("missing", "v1.2.3"), wantNotFound: "repository cli/missing"},
		{name: "tag in a repository that fails", ask: byTag("failing", "v1.2.3"), wantErr: true},

		{name: "list has drafts and prereleases", ask: list("tool", 10), want: []github.Release{draft, candidate, stable, bare, named}},
		{name: "list up to a limit", ask: list("tool", 2), want: []github.Release{draft, candidate}},
		{name: "list up to a limit on the third page", ask: list("many", 201), want: many[:201]},
		{name: "list up to a limit past the last", ask: list("many", 300), want: many},
		{name: "list up to 0, which stands for 30", ask: list("many", 0), want: many[:30]},
		{name: "list up to less than 0, which does too", ask: list("many", -1), want: many[:30]},
		{name: "list of none", ask: list("empty", 10), want: []github.Release(nil)},
		{name: "list after an earlier answer was changed", ask: listTwice("changed"), want: []github.Release{{TagName: "v1.0.0", Assets: []github.Asset{{Name: "tool_linux_amd64"}}}}},
		{name: "list of an unknown repository", ask: list("missing", 10), wantNotFound: "repository cli/missing"},
		{name: "list of a repository that fails", ask: list("failing", 10), wantErr: true},

		{name: "download", ask: download("tool.tar.gz"), want: file{size: 10, content: "an archive", mode: newFile}},
		{name: "download of an Asset with no content given", ask: download("tool_linux_amd64"), want: file{size: 17, content: "#!/bin/sh\nexit 0\n", mode: newFile}},
		{name: "download that fails", ask: download("tool.zip"), wantErr: true},
	}
	for name, client := range clients {
		for _, tt := range tests {
			t.Run(name+"/"+tt.name, func(t *testing.T) {
				t.Parallel()

				got, err := tt.ask(client)
				notFound := ""
				if e, ok := errors.AsType[*github.NotFoundError](err); ok {
					notFound = e.Resource
				}
				if notFound != tt.wantNotFound || (err != nil) != (tt.wantErr || tt.wantNotFound != "") {
					t.Fatalf("error = %v, want one: %v, for not finding: %q", err, tt.wantErr || tt.wantNotFound != "", tt.wantNotFound)
				}
				if err != nil {
					if !reflect.ValueOf(got).IsZero() {
						t.Errorf("answer = %#v with error %v, want none", got, err)
					}
					return
				}
				if !reflect.DeepEqual(got, tt.want) {
					t.Errorf("answer = %#v, want %#v", got, tt.want)
				}
			})
		}
	}
}

// serve has a test server answer from what gh holds on github.com, by GitHub's
// rules: https://docs.github.com/en/rest/releases/releases.
func serve(t *testing.T, gh *GitHub) *httptest.Server {
	t.Helper()

	reply := func(w http.ResponseWriter, v any) {
		if err := json.NewEncoder(w).Encode(v); err != nil {
			t.Errorf("encode the answer: %v", err)
		}
	}
	// first replies with the first of releases that match takes.
	first := func(w http.ResponseWriter, r *http.Request, releases []github.Release, match func(github.Release) bool) {
		i := slices.IndexFunc(releases, match)
		if i < 0 {
			http.NotFound(w, r)
			return
		}
		reply(w, releases[i])
	}
	mux := http.NewServeMux()
	// repository answers the requests for path below a repository.
	repository := func(path string, answer func(w http.ResponseWriter, r *http.Request, releases []github.Release)) {
		mux.HandleFunc("GET /repos/{owner}/{repo}"+path, func(w http.ResponseWriter, r *http.Request) {
			asked := r.PathValue("owner") + "/" + r.PathValue("repo")
			if gh.Failing[asked] != nil {
				http.Error(w, "failing", http.StatusForbidden)
				return
			}
			for name, releases := range gh.Releases {
				if strings.EqualFold(name, asked) {
					answer(w, r, releases)
					return
				}
			}
			http.NotFound(w, r)
		})
	}
	repository("/releases/latest", func(w http.ResponseWriter, r *http.Request, releases []github.Release) {
		first(w, r, releases, func(rel github.Release) bool { return !rel.Draft && !rel.Prerelease })
	})
	repository("/releases/tags/{tag}", func(w http.ResponseWriter, r *http.Request, releases []github.Release) {
		first(w, r, releases, func(rel github.Release) bool { return !rel.Draft && rel.TagName == r.PathValue("tag") })
	})
	repository("/releases", func(w http.ResponseWriter, r *http.Request, releases []github.Release) {
		page, pageErr := strconv.Atoi(r.FormValue("page"))
		perPage, perPageErr := strconv.Atoi(r.FormValue("per_page"))
		if err := errors.Join(pageErr, perPageErr); err != nil || page < 1 || perPage < 1 {
			t.Errorf("asked for %s, want a page and its size: %v", r.URL, err)
			http.Error(w, "no such page", http.StatusBadRequest)
			return
		}
		perPage = min(perPage, 100)
		start := min((page-1)*perPage, len(releases))
		reply(w, releases[start:min(start+perPage, len(releases))])
	})
	mux.HandleFunc("GET /download/{asset}", func(w http.ResponseWriter, r *http.Request) {
		asset := r.PathValue("asset")
		if gh.Failing[asset] != nil {
			http.Error(w, "failing", http.StatusForbidden)
			return
		}
		content, ok := gh.Content[asset]
		if !ok {
			content = []byte(Script)
		}
		if _, err := w.Write(content); err != nil {
			t.Errorf("write the content of %s: %v", asset, err)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}
