package packages

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/github/githubtest"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/lookup/lookuptest"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
)

// testNow is what the one injected clock reads in every test.
var testNow = time.Date(2026, time.July, 1, 12, 0, 0, 0, time.UTC)

// firstInstall is when seeded Packages were installed.
var firstInstall = time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)

func clock() time.Time { return testNow }

func daysAgo(days int) time.Time {
	return testNow.Add(-time.Duration(days) * 24 * time.Hour)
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
	t      *testing.T
	github *githubtest.GitHub
	// hosts are the Hosts that the Manager asked for a client for, in order.
	hosts       []string
	prompts     *fakePrompts
	history     *history.History
	historyPath string
	// cfg and prefs are the Config and the Prefs the Manager is built with;
	// change them before the first call to manager.
	cfg   Config
	prefs platform.Prefs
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
		github:      &githubtest.GitHub{Releases: map[string][]github.Release{}, Content: map[string][]byte{}, Failing: map[string]error{}},
		prompts:     &fakePrompts{},
		historyPath: filepath.Join(dir, "history.json"),
		binDir:      filepath.Join(dir, "bin"),
	}
	f.cfg = Config{DownloadDir: filepath.Join(dir, "downloads"), InstallDir: f.binDir}
	f.prefs = platform.Prefs{OS: "linux", Arch: "amd64", Formats: []string{"tar.gz", "zip"}}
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
		Client: func(host string) (Client, error) {
			f.hosts = append(f.hosts, host)
			return f.github.Client(host)
		},
		Prompts:   f.prompts,
		Installer: copyInstaller{},
		Path:      lookuptest.Path(f.path...),
		Prefs:     f.prefs,
		History:   f.history,
		Now:       clock,
		Config:    f.cfg,
		Events:    func(e Event) { f.events = append(f.events, e) },
	})
}

// serve puts releases, most recent first, on GitHub for the repository that
// label names, as a Package's Label does.
func (f *fixture) serve(label string, releases ...github.Release) {
	f.github.Releases[label] = releases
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
