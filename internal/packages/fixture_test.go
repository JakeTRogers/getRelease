package packages

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/lookup/lookuptest"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
)

// testNow is what the one injected clock reads in every test.
var testNow = time.Date(2026, time.July, 1, 12, 0, 0, 0, time.UTC)

// firstInstall is when seeded Packages were installed.
var firstInstall = time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)

const script = "#!/bin/sh\nexit 0\n"

// scriptDigest is the Digest of script, and otherDigest one that no content
// in these tests has.
const (
	scriptDigest = "sha256:306c6ca7407560340797866e077e053627ad409277d1b9da58106fce4cf717cb"
	otherDigest  = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
)

func clock() time.Time { return testNow }

func daysAgo(days int) time.Time {
	return testNow.Add(-time.Duration(days) * 24 * time.Hour)
}

// fakeGitHub serves the Releases of repositories on every Host and records
// what it was asked.
type fakeGitHub struct {
	// repos holds each repository's Releases, most recent first, under its
	// lowercased owner/repo.
	repos map[string][]github.Release
	// failing names the repositories, as lowercased owner/repo, whose every
	// request fails.
	failing map[string]error
	// content holds the bytes of each Asset by name; an Asset without any
	// downloads as a shell script.
	content map[string][]byte

	mu sync.Mutex
	// hosts are the Hosts a client was asked for, in order.
	hosts []string
	// calls are the requests made, as "latest cli/tool".
	calls []string
}

func (g *fakeGitHub) client(host string) (Client, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.hosts = append(g.hosts, host)
	if _, err := github.NormalizeHost(host); err != nil {
		return nil, err
	}
	return fakeClient{g}, nil
}

func (g *fakeGitHub) called(call string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, call)
}

// releases returns the Releases of owner/repo, however it is capitalized.
func (g *fakeGitHub) releases(call, owner, repo string) ([]github.Release, error) {
	name := strings.ToLower(owner + "/" + repo)
	g.called(call + " " + owner + "/" + repo)
	if err := g.failing[name]; err != nil {
		return nil, err
	}
	releases, ok := g.repos[name]
	if !ok {
		return nil, errors.New("repository " + name + " not found")
	}
	return slices.Clone(releases), nil
}

type fakeClient struct{ g *fakeGitHub }

func (c fakeClient) GetLatestRelease(owner, repo string) (*github.Release, error) {
	releases, err := c.g.releases("latest", owner, repo)
	if err != nil {
		return nil, err
	}
	for i := range releases {
		if !releases[i].Draft && !releases[i].Prerelease {
			return &releases[i], nil
		}
	}
	return nil, errors.New("no latest release")
}

// GetReleaseByTag also finds 1.2.3 as v1.2.3, as the real client does.
func (c fakeClient) GetReleaseByTag(owner, repo, tag string) (*github.Release, error) {
	releases, err := c.g.releases("tag "+tag, owner, repo)
	if err != nil {
		return nil, err
	}
	for i := range releases {
		if releases[i].TagName == tag || releases[i].TagName == "v"+tag {
			return &releases[i], nil
		}
	}
	return nil, errors.New("release " + tag + " not found")
}

func (c fakeClient) ListReleases(owner, repo string, _ int) ([]github.Release, error) {
	return c.g.releases("list", owner, repo)
}

func (c fakeClient) DownloadAsset(asset github.Asset, destPath string) (int64, error) {
	c.g.called("download " + asset.Name)
	data, ok := c.g.content[asset.Name]
	if !ok {
		data = []byte(script)
	}
	return int64(len(data)), os.WriteFile(destPath, data, 0o644)
}

// fakePrompts answers every prompt the same way.
type fakePrompts struct {
	// err, when set, is what every prompt returns.
	err error
	// asset is the index chosen among equally good Assets.
	asset int
	asked []string
}

func (p *fakePrompts) Asset(string, []github.Asset) (int, error) {
	p.asked = append(p.asked, "asset")
	return p.asset, p.err
}

func (p *fakePrompts) Binaries(found []string) ([]string, error) {
	p.asked = append(p.asked, "binaries")
	return found, p.err
}

// copyInstaller installs a Binary by copying it.
type copyInstaller struct{}

func (copyInstaller) Install(source, target string) error {
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, data, 0o755)
}

// fixture is a Manager wired to fakes, with History, the download directory
// and the Install directory under one t.TempDir() and every clock reading
// testNow.
type fixture struct {
	t           *testing.T
	github      *fakeGitHub
	prompts     *fakePrompts
	history     *history.History
	historyPath string
	// cfg is the Config the Manager is built with, and rosetta whether
	// Rosetta 2 is installed; change them before the first call to manager.
	cfg     Config
	rosetta bool
	// binDir is the Install directory.
	binDir string
	// path holds the directories on PATH, first to last: the Install
	// directory, unless a test changes it.
	path []string
	// events are the events reported so far.
	events []Event
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	f := &fixture{
		t:           t,
		github:      &fakeGitHub{repos: map[string][]github.Release{}, failing: map[string]error{}, content: map[string][]byte{}},
		prompts:     &fakePrompts{},
		historyPath: filepath.Join(dir, "history.json"),
		binDir:      filepath.Join(dir, "bin"),
	}
	f.cfg = Config{
		DownloadDir: filepath.Join(dir, "downloads"),
		InstallDir:  f.binDir,
		OS:          "linux",
		Arch:        "amd64",
		Formats:     []string{"tar.gz", "zip"},
	}
	f.path = []string{f.binDir}
	h, err := history.Open(f.historyPath, history.WithClock(clock))
	if err != nil {
		t.Fatalf("open History: %v", err)
	}
	f.history = h
	return f
}

// manager returns the Manager under test.
func (f *fixture) manager() *Manager {
	return New(Deps{
		Client:    f.github.client,
		Prompts:   f.prompts,
		Installer: copyInstaller{},
		Path:      lookuptest.Path(f.path...),
		System:    platform.System{Rosetta: f.rosetta},
		History:   f.history,
		Now:       clock,
		Config:    f.cfg,
		Events:    func(e Event) { f.events = append(f.events, e) },
	})
}

// serve makes host-independent owner/repo offer releases, most recent first.
func (f *fixture) serve(ownerRepo string, releases ...github.Release) {
	f.github.repos[strings.ToLower(ownerRepo)] = releases
}

// release returns a Release of repo published ageDays ago, with one raw
// Asset for linux/amd64 named after repo.
func release(repo, tag string, ageDays int) github.Release {
	return github.Release{
		TagName:     tag,
		PublishedAt: daysAgo(ageDays),
		Assets:      []github.Asset{{Name: repo + "_linux_amd64", DownloadURL: "https://example.invalid/" + tag + "/" + repo + "_linux_amd64"}},
	}
}

// seed is a Package to put in History before the test.
type seed struct {
	host, owner, repo, tag string
	pin                    history.PinLevel
	// missing leaves the Package's Binary off disk.
	missing bool
	// installPath overrides where the Binary is recorded.
	installPath string
	// digest is the Digest recorded for the Asset; empty means none.
	digest string
	// asset names the raw Asset the Package was installed from; empty names
	// it after its repo.
	asset string
	// given is the Asset pattern given for the Package; empty means the one
	// History derives from the Asset.
	given string
	// beforePatterns leaves the Asset pattern out of the History file, as
	// getRelease did before it kept them.
	beforePatterns bool
}

// installed records s in History as installed from its raw Asset, with its
// Binary on disk in the Install directory, and returns the Package.
func (f *fixture) installed(s seed) history.Package {
	f.t.Helper()
	path := s.installPath
	if path == "" {
		path = filepath.Join(f.binDir, s.repo)
	}
	if !s.missing && s.installPath == "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			f.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("old "+s.tag), 0o755); err != nil {
			f.t.Fatal(err)
		}
	}
	// Seeded Packages date from firstInstall; everything the Manager records
	// is stamped testNow.
	h, err := history.Open(f.historyPath, history.WithClock(func() time.Time { return firstInstall }))
	if err != nil {
		f.t.Fatalf("open History: %v", err)
	}
	asset := cmp.Or(s.asset, s.repo+"_linux_amd64")
	recorded, err := h.RecordInstall(history.Install{
		Host:         s.host,
		Owner:        s.owner,
		Repo:         s.repo,
		Tag:          s.tag,
		Asset:        history.AssetInfo{Name: asset, URL: "https://example.invalid/" + s.tag + "/" + asset, Digest: s.digest},
		GivenPattern: s.given,
		Binaries:     []history.Binary{{Name: asset, InstalledAs: s.repo, InstallPath: path}},
		OS:           "linux",
		Arch:         "amd64",
	})
	if err != nil {
		f.t.Fatalf("seed History: %v", err)
	}
	if s.pin != history.PinNone {
		if err := h.SetPin(recorded.Package, s.pin); err != nil {
			f.t.Fatalf("seed Pin level: %v", err)
		}
	}
	if s.beforePatterns {
		pkgs := h.Packages()
		for i := range pkgs {
			if pkgs[i].ID == recorded.Package.ID {
				pkgs[i].AssetPattern = platform.AssetPattern{}
			}
		}
		f.write(pkgs...)
	}
	f.reopen()
	pkg, err := f.history.Resolve(history.Target{Host: recorded.Package.EffectiveHost(), Owner: s.owner, Repo: s.repo})
	if err != nil {
		f.t.Fatalf("seeded Package: %v", err)
	}
	return pkg
}

// write makes pkgs the Packages in the History file, exactly as they are, for
// what History itself would not record, and reads it again.
func (f *fixture) write(pkgs ...history.Package) {
	f.t.Helper()
	data, err := json.Marshal(map[string]any{"version": 1, "records": pkgs})
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(f.historyPath, data, 0o644); err != nil {
		f.t.Fatal(err)
	}
	f.reopen()
}

// reopen reads History from its file again.
func (f *fixture) reopen() {
	f.t.Helper()
	h, err := history.Open(f.historyPath, history.WithClock(clock))
	if err != nil {
		f.t.Fatalf("open History: %v", err)
	}
	f.history = h
}

// recorded returns the Packages in the History file.
func (f *fixture) recorded() []history.Package {
	f.t.Helper()
	h, err := history.Open(f.historyPath)
	if err != nil {
		f.t.Fatalf("open History: %v", err)
	}
	return h.Packages()
}

// kinds returns the kind of each event reported so far.
func (f *fixture) kinds() []EventKind {
	kinds := make([]EventKind, len(f.events))
	for i, e := range f.events {
		kinds[i] = e.Kind
	}
	return kinds
}

// event returns the first event of kind reported so far.
func (f *fixture) event(kind EventKind) (Event, bool) {
	for _, e := range f.events {
		if e.Kind == kind {
			return e, true
		}
	}
	return Event{}, false
}

// assertChoice checks that want is the Asset choice both in got and in the
// event that reported it.
func (f *fixture) assertChoice(got Outcome, want platform.Choice) {
	f.t.Helper()
	if e, _ := f.event(EventAsset); got.Choice == nil || *got.Choice != want || e.Choice == nil || *e.Choice != want {
		f.t.Errorf("Outcome Choice = %+v, Asset event Choice = %+v; want %+v in both", got.Choice, e.Choice, want)
	}
}

// tarGz returns a .tar.gz archive holding an executable script at each path.
func tarGz(t *testing.T, paths ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, path := range paths {
		if err := tw.WriteHeader(&tar.Header{Name: path, Mode: 0o755, Size: int64(len(script))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(script)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func tagOf(rel *github.Release) string {
	if rel == nil {
		return ""
	}
	return rel.TagName
}
