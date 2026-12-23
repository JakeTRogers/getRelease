package pipeline

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/github/githubtest"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
	"github.com/JakeTRogers/getRelease/v2/internal/resolve"
)

var testNow = time.Date(2026, time.July, 1, 12, 0, 0, 0, time.UTC)

var errCancelled = errors.New("cancelled")

// fakeInstaller copies source to target and records each target.
type fakeInstaller struct {
	targets []string
	// event, when set, is told about each install as it starts.
	event func(string)
}

func (f *fakeInstaller) Install(source, target string) error {
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	f.targets = append(f.targets, target)
	if f.event != nil {
		f.event("install " + filepath.Base(target))
	}
	return os.WriteFile(target, data, 0o755)
}

// fakeHistory records each Install it is told about, or fails with
// recordErr and records nothing.
type fakeHistory struct {
	installs  []history.Install
	recordErr error
}

func (f *fakeHistory) RecordInstall(in history.Install) (history.Recorded, error) {
	if f.recordErr != nil {
		return history.Recorded{}, f.recordErr
	}
	f.installs = append(f.installs, in)
	return history.Recorded{Package: history.Package{Owner: in.Owner, Repo: in.Repo, Tag: in.Tag, Binaries: in.Binaries}}, nil
}

// fakeChooser answers prompts with fixed choices and counts them.
type fakeChooser struct {
	// event, when set, is told about each question as it is asked.
	event       func(string)
	asset       int
	assetErr    error
	binaries    func(found []string) []string
	assetCalls  [][]string
	binaryCalls [][]string
}

func (f *fakeChooser) Asset(_ string, candidates []github.Asset) (int, error) {
	var names []string
	for _, a := range candidates {
		names = append(names, a.Name)
	}
	f.assetCalls = append(f.assetCalls, names)
	if f.event != nil {
		f.event("choose asset")
	}
	return f.asset, f.assetErr
}

func (f *fakeChooser) Binaries(found []string) ([]string, error) {
	f.binaryCalls = append(f.binaryCalls, found)
	if f.event != nil {
		f.event("choose binaries")
	}
	if f.binaries == nil {
		return found, nil
	}
	return f.binaries(found), nil
}

// fixture is a Pipeline wired to fakes, with its directories under one
// t.TempDir().
type fixture struct {
	pipeline  Pipeline
	github    *githubtest.GitHub
	client    Client
	installer *fakeInstaller
	history   *fakeHistory
	chooser   *fakeChooser
	dir       string
}

// newFixture returns a fixture with a GitHub whose Assets have the given
// content, by name, or that of a script.
func newFixture(t *testing.T, content map[string][]byte) *fixture {
	t.Helper()
	dir := t.TempDir()
	gh := &githubtest.GitHub{Content: content}
	client, err := gh.Client(github.DefaultHost)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{
		github:    gh,
		client:    client,
		installer: &fakeInstaller{},
		history:   &fakeHistory{},
		chooser:   &fakeChooser{},
		dir:       dir,
	}
	f.pipeline = Pipeline{
		Installer:   f.installer,
		Chooser:     f.chooser,
		History:     f.history,
		Cooldown:    resolve.Policy{Now: func() time.Time { return testNow }},
		Now:         func() time.Time { return testNow },
		DownloadDir: filepath.Join(dir, "downloads"),
		InstallDir:  filepath.Join(dir, "bin"),
	}
	return f
}

// request asks to install the Release with the given Assets of cli/tool on
// github.com for linux/amd64.
func (f *fixture) request(assets ...github.Asset) Request {
	return Request{
		Client:  f.client,
		Owner:   "cli",
		Repo:    "tool",
		Release: &github.Release{TagName: "v2.0.0", Assets: assets},
		Prefs:   platform.Prefs{OS: "linux", Arch: "amd64", Formats: []string{"tar.gz", "zip"}},
	}
}

// gzipped returns the script compressed as a single-file .gz.
func gzipped(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write([]byte(githubtest.Script)); err != nil {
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

func TestRunInstallsAsset(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		asset string
		// digest is the Digest GitHub reports for the Asset; empty means none.
		digest string
		// content is that of the Asset; nil means a script.
		content       []byte
		wantExtracted bool
		wantBinaries  []history.Binary
	}{
		{
			name:         "raw Asset is the Binary",
			asset:        "tool_linux_amd64",
			digest:       githubtest.ScriptDigest,
			wantBinaries: []history.Binary{{Name: "tool_linux_amd64", InstalledAs: "tool", InstallPath: "bin/tool"}},
		},
		{
			name:          "archive is extracted and searched for Binaries",
			asset:         "tool_linux_amd64.tar.gz",
			content:       githubtest.TarGz("tool-v2/README.md", "tool-v2/tool"),
			wantExtracted: true,
			wantBinaries:  []history.Binary{{Name: "tool-v2/tool", InstalledAs: "tool", InstallPath: "bin/tool"}},
		},
		{
			name:          "compressed single file is decompressed",
			asset:         "tool-x86_64-unknown-linux-gnu.gz",
			content:       gzipped(t),
			wantExtracted: true,
			wantBinaries:  []history.Binary{{Name: "tool-x86_64-unknown-linux-gnu", InstalledAs: "tool", InstallPath: "bin/tool"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, map[string][]byte{tt.asset: tt.content})
			asset := github.Asset{Name: tt.asset, DownloadURL: "https://example.invalid/" + tt.asset, Digest: tt.digest}
			got, err := f.pipeline.Run(f.request(asset))
			if err != nil {
				t.Fatalf("Run() error: %v", err)
			}

			want := slices.Clone(tt.wantBinaries)
			for i := range want {
				want[i].InstallPath = filepath.Join(f.dir, want[i].InstallPath)
			}
			if !slices.Equal(got.Binaries, want) {
				t.Errorf("Run() Binaries = %+v, want %+v", got.Binaries, want)
			}
			if got.Choice.Asset != asset || got.Choice.How != platform.OnlyMatch {
				t.Errorf("Run() Choice = %+v, want %s as the only match", got.Choice, tt.asset)
			}
			if wantDir := filepath.Join(got.WorkDir, "extracted"); tt.wantExtracted != (got.ExtractDir == wantDir) {
				t.Errorf("Run() ExtractDir = %q, want extracted %v into %q", got.ExtractDir, tt.wantExtracted, wantDir)
			}
			if got.DownloadPath != filepath.Join(got.WorkDir, tt.asset) || filepath.Dir(got.WorkDir) != f.pipeline.DownloadDir {
				t.Errorf("Run() DownloadPath = %q in work dir %q, want the Asset in a work dir under %q", got.DownloadPath, got.WorkDir, f.pipeline.DownloadDir)
			}
			if data, err := os.ReadFile(want[0].InstallPath); err != nil || string(data) != githubtest.Script {
				t.Errorf("installed Binary = %q (%v), want the script", data, err)
			}

			wantInstall := history.Install{
				Owner:    "cli",
				Repo:     "tool",
				Tag:      "v2.0.0",
				Asset:    history.AssetInfo{Name: tt.asset, URL: asset.DownloadURL, Digest: tt.digest},
				Binaries: want,
				OS:       "linux",
				Arch:     "amd64",
			}
			if len(f.history.installs) != 1 || !installEqual(f.history.installs[0], wantInstall) {
				t.Errorf("History told %+v, want %+v recorded once", f.history.installs, wantInstall)
			}
			if got.Recorded.Package.Tag != "v2.0.0" {
				t.Errorf("Run() Recorded = %+v, want what History recorded", got.Recorded)
			}
			if !got.DownloadRemoved || exists(got.WorkDir) || !exists(f.pipeline.DownloadDir) {
				t.Errorf("Run() DownloadRemoved = %v, work dir exists %v; want only the work dir removed", got.DownloadRemoved, exists(got.WorkDir))
			}
		})
	}
}

func installEqual(a, b history.Install) bool {
	return a.Host == b.Host && a.Owner == b.Owner && a.Repo == b.Repo && a.Tag == b.Tag &&
		a.Asset == b.Asset && a.GivenPattern == b.GivenPattern && slices.Equal(a.Binaries, b.Binaries) && a.OS == b.OS && a.Arch == b.Arch
}

func TestRunDownloadCleanup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		keep          bool
		autoExtract   bool
		until         Until
		wantRemoved   bool
		wantExtracted bool
		wantInstalled bool
	}{
		{name: "removed after install", wantRemoved: true, wantExtracted: true, wantInstalled: true},
		{name: "kept with KeepDownloads", keep: true, wantExtracted: true, wantInstalled: true},
		{name: "download only extracts with AutoExtract", until: Downloaded, autoExtract: true, wantExtracted: true},
		{name: "download only without AutoExtract", until: Downloaded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, map[string][]byte{"tool_linux_amd64.tar.gz": githubtest.TarGz("tool")})
			f.pipeline.KeepDownloads = tt.keep
			f.pipeline.AutoExtract = tt.autoExtract
			req := f.request(github.Asset{Name: "tool_linux_amd64.tar.gz"})
			req.Until = tt.until

			got, err := f.pipeline.Run(req)
			if err != nil {
				t.Fatalf("Run() error: %v", err)
			}
			if got.DownloadRemoved != tt.wantRemoved || exists(got.DownloadPath) == tt.wantRemoved {
				t.Errorf("Run() DownloadRemoved = %v, download exists %v; want removed %v", got.DownloadRemoved, exists(got.DownloadPath), tt.wantRemoved)
			}
			wantExtractDir := ""
			if tt.wantExtracted {
				wantExtractDir = filepath.Join(got.WorkDir, extractedDirName)
			}
			if got.ExtractDir != wantExtractDir || (!tt.wantRemoved && exists(filepath.Join(got.WorkDir, extractedDirName)) != tt.wantExtracted) {
				t.Errorf("Run() ExtractDir = %q, want %q", got.ExtractDir, wantExtractDir)
			}
			installed := len(f.installer.targets) > 0 || len(f.history.installs) > 0 || len(got.Binaries) > 0
			if installed != tt.wantInstalled {
				t.Errorf("installed %v, recorded %v; want installed and recorded %v", f.installer.targets, f.history.installs, tt.wantInstalled)
			}
		})
	}
}

func TestRunNamesWorkDirFromClock(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	req := f.request(github.Asset{Name: "tool_linux_amd64"})
	req.Until = Downloaded

	got, err := f.pipeline.Run(req)
	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	if want := "tool-20260701T120000-"; !strings.HasPrefix(filepath.Base(got.WorkDir), want) {
		t.Errorf("Run() WorkDir = %q, want a name starting %q from the Pipeline's clock", got.WorkDir, want)
	}
}

func TestRunKeepsDownloadWhenRecordingFails(t *testing.T) {
	t.Parallel()

	f := newFixture(t, map[string][]byte{"tool_linux_amd64.tar.gz": githubtest.TarGz("tool")})
	recordErr := errors.New("disk full")
	f.history.recordErr = recordErr

	got, err := f.pipeline.Run(f.request(github.Asset{Name: "tool_linux_amd64.tar.gz"}))
	if !errors.Is(err, recordErr) {
		t.Fatalf("Run() error = %v, want the failure to record the Install", err)
	}
	if got.WorkDir == "" || strings.Contains(err.Error(), got.WorkDir) {
		t.Errorf("Run() WorkDir = %q with error %q, want the download's directory, named by the Result alone", got.WorkDir, err)
	}
	if got.DownloadRemoved {
		t.Error("Run() DownloadRemoved = true, want the download kept")
	}
	for _, path := range []string{got.DownloadPath, filepath.Join(got.ExtractDir, "tool"), filepath.Join(f.pipeline.InstallDir, "tool")} {
		if !exists(path) {
			t.Errorf("%s missing after the failure to record the Install, want it kept for recovery", path)
		}
	}
}

func TestRunChecksTheDownloadAgainstItsDigest(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		asset github.Asset
		// content is that of the Asset; nil means a script.
		content []byte
		until   Until
		wantErr error
		// wantInErr are what the refusal names.
		wantInErr []string
		// wantUnchecked is whether the download step says the download is
		// not checked.
		wantUnchecked bool
	}{
		{
			name:  "matching Digest is installed",
			asset: github.Asset{Name: "tool_linux_amd64", Digest: githubtest.ScriptDigest},
		},
		{
			name:          "Asset without a Digest is installed unchecked",
			asset:         github.Asset{Name: "tool_linux_amd64"},
			wantUnchecked: true,
		},
		{
			name:      "another Digest is refused",
			asset:     github.Asset{Name: "tool_linux_amd64", Digest: githubtest.OtherDigest},
			wantErr:   ErrDigestMismatch,
			wantInErr: []string{"tool_linux_amd64", githubtest.OtherDigest, githubtest.ScriptDigest},
		},
		{
			name:      "archive with another Digest is refused before it is extracted",
			asset:     github.Asset{Name: "tool_linux_amd64.tar.gz", Digest: githubtest.OtherDigest},
			content:   githubtest.TarGz("tool"),
			wantErr:   ErrDigestMismatch,
			wantInErr: []string{"tool_linux_amd64.tar.gz", githubtest.OtherDigest},
		},
		{
			name:      "download only is refused too",
			asset:     github.Asset{Name: "tool_linux_amd64", Digest: githubtest.OtherDigest},
			until:     Downloaded,
			wantErr:   ErrDigestMismatch,
			wantInErr: []string{githubtest.OtherDigest, githubtest.ScriptDigest},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, map[string][]byte{tt.asset.Name: tt.content})
			f.pipeline.AutoExtract = true
			var downloaded []Step
			f.pipeline.Progress = func(s Step) {
				if s.Kind == StepDownloaded {
					downloaded = append(downloaded, s)
				}
			}
			req := f.request(tt.asset)
			req.Until = tt.until

			got, err := f.pipeline.Run(req)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Run() error = %v, want %v", err, tt.wantErr)
			}
			if len(downloaded) != 1 || downloaded[0].Unchecked != tt.wantUnchecked {
				t.Errorf("Progress told of downloading %+v, want it once, unchecked: %v", downloaded, tt.wantUnchecked)
			}
			if tt.wantErr == nil {
				if len(f.installer.targets) != 1 || len(f.history.installs) != 1 {
					t.Errorf("installed %v, recorded %v; want the Asset installed and recorded", f.installer.targets, f.history.installs)
				}
				return
			}
			for _, want := range tt.wantInErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Run() error = %q, want it to name %s", err, want)
				}
			}
			if got.DownloadRemoved || got.DownloadPath == "" || !exists(got.DownloadPath) {
				t.Errorf("Run() DownloadPath = %q (removed %v), want the refused download kept", got.DownloadPath, got.DownloadRemoved)
			}
			if got.ExtractDir != "" || exists(filepath.Join(got.WorkDir, extractedDirName)) {
				t.Errorf("Run() ExtractDir = %q, want the refused download left unextracted", got.ExtractDir)
			}
			if len(f.installer.targets) != 0 || len(f.history.installs) != 0 {
				t.Errorf("installed %v, recorded %v; want nothing after the refusal", f.installer.targets, f.history.installs)
			}
		})
	}
}

// TestRunChoosesAsset checks what the run has to do with the Asset choice,
// which itself is platform.ChooseAsset's: whose Asset pattern it is made by,
// who is asked, that it is reported and returned as it was made, and that a run
// without one ends there. A run with one is a dry run, so nothing is downloaded
// either way.
func TestRunChoosesAsset(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		assets []string
		// derived, when set, makes the run an Upgrade of a Package with that
		// derived Asset pattern.
		derived string
		// given is the Asset pattern given for the run.
		given        string
		chooserPicks int
		chooserErr   error
		// want is the Asset choice, and wantErr why there is none.
		want       platform.Choice
		wantErr    error
		wantPrompt []string
	}{
		{
			name:   "Asset that ranks best is taken without asking",
			assets: []string{"tool_linux_amd64.zip", "tool_linux_amd64.tar.gz"},
			want:   platform.Choice{Asset: github.Asset{Name: "tool_linux_amd64.tar.gz"}, How: platform.Preferred},
		},
		{
			name:         "tie is the chooser's to settle",
			assets:       []string{"tool_linux_amd64.tar.gz", "tool-extended_linux_amd64.tar.gz"},
			chooserPicks: 1,
			want:         platform.Choice{Asset: github.Asset{Name: "tool-extended_linux_amd64.tar.gz"}, How: platform.Prompted},
			wantPrompt:   []string{"tool_linux_amd64.tar.gz", "tool-extended_linux_amd64.tar.gz"},
		},
		{
			name:       "cancelled choice stops the run",
			assets:     []string{"tool_linux_amd64.tar.gz", "tool-extended_linux_amd64.tar.gz"},
			chooserErr: errCancelled,
			wantErr:    errCancelled,
			wantPrompt: []string{"tool_linux_amd64.tar.gz", "tool-extended_linux_amd64.tar.gz"},
		},
		{
			name:    "Release with no matching Asset stops the run",
			assets:  []string{"tool_darwin_arm64.zip", "checksums.txt"},
			wantErr: platform.ErrNoMatchingAsset,
		},
		{
			name:    "Asset pattern of the Package settles a tie",
			assets:  []string{"tool-v2.0.0_linux_amd64.tar.gz", "tool-extended-v2.0.0_linux_amd64.tar.gz"},
			derived: "tool-extended-*_linux_amd64.tar.gz",
			want: platform.Choice{
				Asset: github.Asset{Name: "tool-extended-v2.0.0_linux_amd64.tar.gz"}, How: platform.PatternMatch, Pattern: "tool-extended-*_linux_amd64.tar.gz",
			},
		},
		{
			name:    "Asset pattern given for the run wins over that of the Package",
			assets:  []string{"tool-v2.0.0_linux_amd64.tar.gz", "tool-extended-v2.0.0_linux_amd64.tar.gz"},
			derived: "tool-extended-*_linux_amd64.tar.gz",
			given:   "tool-v*",
			want:    platform.Choice{Asset: github.Asset{Name: "tool-v2.0.0_linux_amd64.tar.gz"}, How: platform.PatternMatch, Pattern: "tool-v*"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			f.chooser.asset, f.chooser.assetErr = tt.chooserPicks, tt.chooserErr
			var reported []platform.Choice
			f.pipeline.Progress = func(s Step) {
				if s.Kind == StepAsset {
					reported = append(reported, *s.Choice)
				}
			}
			var assets []github.Asset
			for _, name := range tt.assets {
				assets = append(assets, github.Asset{Name: name})
			}
			req := f.request(assets...)
			if tt.derived != "" {
				pkg := recordedPackage("")
				pkg.AssetPattern = platform.AssetPattern{Glob: tt.derived}
				req = f.upgradeRequest(pkg, assets...)
			}
			req.AssetPattern = tt.given
			if tt.wantErr == nil {
				req.Until = Chosen
			}

			got, err := f.pipeline.Run(req)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Run() error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				if got.Choice != nil || len(reported) != 0 {
					t.Errorf("Run() Choice = %+v, Progress told of %+v; want no Asset choice", got.Choice, reported)
				}
			} else if got.Choice == nil || *got.Choice != tt.want || !slices.Equal(reported, []platform.Choice{tt.want}) {
				t.Errorf("Run() Choice = %+v, Progress told of %+v; want %+v from both", got.Choice, reported, tt.want)
			}
			var prompted []string
			if len(f.chooser.assetCalls) > 0 {
				prompted = f.chooser.assetCalls[0]
			}
			if !slices.Equal(prompted, tt.wantPrompt) || len(f.chooser.assetCalls) > 1 {
				t.Errorf("chooser asked %v, want %v once", f.chooser.assetCalls, tt.wantPrompt)
			}
			if len(f.github.Requests) != 0 {
				t.Errorf("downloads = %v, want none", f.github.Requests)
			}
		})
	}
}

func TestRunRefusesAssetInsideCooldown(t *testing.T) {
	t.Parallel()

	daysAgo := func(days int) time.Time { return testNow.Add(-time.Duration(days) * 24 * time.Hour) }
	tests := []struct {
		name    string
		trusted []resolve.TrustedOwner
		host    string
		wantErr bool
	}{
		{name: "re-uploaded Asset refused", wantErr: true},
		{name: "Trusted owner on the Package's Host", trusted: []resolve.TrustedOwner{{Host: "github.com", Owner: "cli"}}},
		{name: "Trusted owner on another Host", host: "acme.ghe.com", trusted: []resolve.TrustedOwner{{Host: "github.com", Owner: "cli"}}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			f.pipeline.Cooldown.Days = 10
			f.pipeline.Cooldown.TrustedOwners = tt.trusted
			req := f.request(github.Asset{Name: "tool_linux_amd64", UpdatedAt: daysAgo(1)})
			req.Host = tt.host
			req.Release.PublishedAt = daysAgo(30)

			_, err := f.pipeline.Run(req)
			if tt.wantErr != errors.Is(err, resolve.ErrAssetReuploaded) {
				t.Fatalf("Run() error = %v, want refusal %v", err, tt.wantErr)
			}
			if tt.wantErr && (len(f.github.Requests) != 0 || len(f.installer.targets) != 0 || len(f.history.installs) != 0) {
				t.Errorf("downloaded %v, installed %v, recorded %v; want nothing after the refusal", f.github.Requests, f.installer.targets, f.history.installs)
			}
		})
	}
}

func TestRunRefusesAnAssetReplacedSinceItWasInstalled(t *testing.T) {
	t.Parallel()

	uploaded := time.Date(2026, time.June, 30, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		// recorded is the Package History has for cli/tool, installed from
		// tool_linux_amd64 of v2.0.0, the Release requested, when it had
		// githubtest.OtherDigest; nil means none.
		recorded func(pkg *history.Package)
		// asset is the one Asset of v2.0.0 that GitHub now reports, whose
		// content has githubtest.ScriptDigest.
		asset   github.Asset
		trusted bool
		until   Until
		// wantInErr are what the refusal names; none means it installs.
		wantInErr []string
	}{
		{
			// The fixture's Cooldown is off, as --cooldown 0 leaves it.
			name:      "another Digest for the Asset installed is refused",
			asset:     github.Asset{Name: "tool_linux_amd64", Digest: githubtest.ScriptDigest, UpdatedAt: uploaded},
			wantInErr: []string{"tool_linux_amd64", "v2.0.0", githubtest.OtherDigest, githubtest.ScriptDigest, "2026-06-30 10:00 UTC", "getRelease history remove cli/tool"},
		},
		{
			name:      "the upload time falls back to when the Asset was created",
			asset:     github.Asset{Name: "tool_linux_amd64", Digest: githubtest.ScriptDigest, CreatedAt: uploaded},
			wantInErr: []string{"2026-06-30 10:00 UTC"},
		},
		{
			name:      "an Asset GitHub now reports no Digest for is refused",
			asset:     github.Asset{Name: "tool_linux_amd64"},
			wantInErr: []string{githubtest.OtherDigest, "GitHub now reports none", "an unknown time"},
		},
		{
			name:      "a Trusted owner is refused too",
			asset:     github.Asset{Name: "tool_linux_amd64", Digest: githubtest.ScriptDigest, UpdatedAt: uploaded},
			trusted:   true,
			wantInErr: []string{githubtest.OtherDigest},
		},
		{
			name:      "a download only is refused too",
			asset:     github.Asset{Name: "tool_linux_amd64", Digest: githubtest.ScriptDigest, UpdatedAt: uploaded},
			until:     Downloaded,
			wantInErr: []string{githubtest.OtherDigest},
		},
		{
			name:     "the Digest recorded is installed",
			recorded: func(pkg *history.Package) { pkg.Asset.Digest = githubtest.ScriptDigest },
			asset:    github.Asset{Name: "tool_linux_amd64", Digest: githubtest.ScriptDigest},
		},
		{
			name:     "a Package recorded without a Digest compares nothing",
			recorded: func(pkg *history.Package) { pkg.Asset.Digest = "" },
			asset:    github.Asset{Name: "tool_linux_amd64", Digest: githubtest.ScriptDigest},
		},
		{
			name:     "a Package at another Release compares nothing",
			recorded: func(pkg *history.Package) { pkg.Tag = "v1.0.0" },
			asset:    github.Asset{Name: "tool_linux_amd64", Digest: githubtest.ScriptDigest},
		},
		{
			name:     "a Package installed from another Asset compares nothing",
			recorded: func(pkg *history.Package) { pkg.Asset.Name = "tool-musl_linux_amd64" },
			asset:    github.Asset{Name: "tool_linux_amd64", Digest: githubtest.ScriptDigest},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			if tt.trusted {
				f.pipeline.Cooldown.Days = 10
				f.pipeline.Cooldown.TrustedOwners = []resolve.TrustedOwner{{Host: "github.com", Owner: "cli"}}
			}
			pkg := history.Package{
				ID: "rec1", Owner: "cli", Repo: "tool", Tag: "v2.0.0",
				Asset:    history.AssetInfo{Name: "tool_linux_amd64", Digest: githubtest.OtherDigest},
				Binaries: []history.Binary{{Name: "tool_linux_amd64", InstalledAs: "tool", InstallPath: filepath.Join(f.dir, "bin", "tool")}},
				OS:       "linux", Arch: "amd64",
			}
			if tt.recorded != nil {
				tt.recorded(&pkg)
			}
			req := f.request(tt.asset)
			req.Package, req.Until = &pkg, tt.until

			_, err := f.pipeline.Run(req)
			if len(tt.wantInErr) == 0 {
				if err != nil || len(f.history.installs) != 1 {
					t.Fatalf("Run() error = %v, recorded %v; want the Asset installed", err, f.history.installs)
				}
				return
			}
			if !errors.Is(err, ErrAssetReplaced) {
				t.Fatalf("Run() error = %v, want %v", err, ErrAssetReplaced)
			}
			for _, want := range tt.wantInErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Run() error = %q, want it to name %s", err, want)
				}
			}
			if len(f.github.Requests) != 0 || len(f.installer.targets) != 0 || len(f.history.installs) != 0 {
				t.Errorf("downloaded %v, installed %v, recorded %v; want nothing after the refusal", f.github.Requests, f.installer.targets, f.history.installs)
			}
		})
	}
}

// upgradeRequest asks to upgrade pkg, recorded at v1.0.0, to a v2.0.0
// Release with the given Assets.
func (f *fixture) upgradeRequest(pkg history.Package, assets ...github.Asset) Request {
	req := f.request(assets...)
	req.Package, req.Upgrade = &pkg, true
	req.Prefs.OS, req.Prefs.Arch = pkg.OS, pkg.Arch
	return req
}

// givenPattern returns pkg with glob as the Asset pattern the user gave for it.
func givenPattern(pkg history.Package, glob string) history.Package {
	pkg.AssetPattern = platform.AssetPattern{Glob: glob, Given: true}
	return pkg
}

func recordedPackage(asset string, binaries ...history.Binary) history.Package {
	return history.Package{Owner: "cli", Repo: "tool", Tag: "v1.0.0", Asset: history.AssetInfo{Name: asset}, Binaries: binaries, OS: "linux", Arch: "amd64"}
}

// TestRunTellsHistoryTheAssetPatternGivenForTheRun checks that the Asset
// pattern given for the run is the only one History is told of. Which one the
// Package has from then on is History's to say.
func TestRunTellsHistoryTheAssetPatternGivenForTheRun(t *testing.T) {
	t.Parallel()

	const asset = "tool-v2.0.0-linux-amd64"
	tests := []struct {
		name string
		// given is the Asset pattern given for the run; the Package has
		// another that was given before.
		given string
	}{
		{name: "one given for the run", given: "tool-*-linux-*"},
		{name: "none given for the run"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			pkg := givenPattern(recordedPackage("tool-v1.0.0-linux-amd64"), "tool-*")
			req := f.request(github.Asset{Name: asset})
			req.Package, req.AssetPattern = &pkg, tt.given

			if _, err := f.pipeline.Run(req); err != nil {
				t.Fatalf("Run() error: %v", err)
			}
			if len(f.history.installs) != 1 || f.history.installs[0].GivenPattern != tt.given {
				t.Errorf("History told %+v, want it once, with %q as the Asset pattern given", f.history.installs, tt.given)
			}
		})
	}
}

func TestRunUpgradeReplacesRecordedBinaries(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		recorded history.Package
		// assets holds the content of each Asset of the new Release.
		assets       map[string][]byte
		wantAsset    string
		wantHow      platform.HowChosen
		wantBinaries []history.Binary
		wantErr      error
	}{
		{
			name:         "Asset pattern given for the Package wins over a preferred match",
			recorded:     givenPattern(recordedPackage("tool-custom", history.Binary{Name: "tool-custom", InstalledAs: "tool", InstallPath: "/opt/tool"}), "tool-custom"),
			assets:       map[string][]byte{"tool-custom": []byte(githubtest.Script), "tool_linux_amd64.tar.gz": githubtest.TarGz("tool")},
			wantAsset:    "tool-custom",
			wantHow:      platform.PatternMatch,
			wantBinaries: []history.Binary{{Name: "tool-custom", InstalledAs: "tool", InstallPath: "/opt/tool"}},
		},
		{
			name:         "versioned raw Asset refreshes the Binary name",
			recorded:     recordedPackage("shfmt_v1.0.0_linux_amd64", history.Binary{Name: "shfmt_v1.0.0_linux_amd64", InstalledAs: "shfmt", InstallPath: "/opt/shfmt"}),
			assets:       map[string][]byte{"shfmt_v2.0.0_linux_amd64": []byte(githubtest.Script)},
			wantAsset:    "shfmt_v2.0.0_linux_amd64",
			wantHow:      platform.OnlyMatch,
			wantBinaries: []history.Binary{{Name: "shfmt_v2.0.0_linux_amd64", InstalledAs: "shfmt", InstallPath: "/opt/shfmt"}},
		},
		{
			name: "archive Binaries found under their new paths",
			recorded: recordedPackage("tool_v1_linux_amd64.tar.gz",
				history.Binary{Name: "tool-v1/tool", InstalledAs: "tool", InstallPath: "/opt/tool"},
				history.Binary{Name: "tool-v1/toolctl", InstalledAs: "tctl", InstallPath: "/opt/tctl"}),
			assets:    map[string][]byte{"tool_v2_linux_amd64.tar.gz": githubtest.TarGz("tool-v2/tool", "tool-v2/toolctl", "tool-v2/extra")},
			wantAsset: "tool_v2_linux_amd64.tar.gz",
			wantHow:   platform.OnlyMatch,
			wantBinaries: []history.Binary{
				{Name: "tool-v2/tool", InstalledAs: "tool", InstallPath: "/opt/tool"},
				{Name: "tool-v2/toolctl", InstalledAs: "tctl", InstallPath: "/opt/tctl"},
			},
		},
		{
			name: "missing recorded Binary fails before installing",
			recorded: recordedPackage("tool_linux_amd64.tar.gz",
				history.Binary{Name: "tool", InstalledAs: "tool", InstallPath: "/opt/tool"},
				history.Binary{Name: "gone", InstalledAs: "gone", InstallPath: "/opt/gone"}),
			assets:    map[string][]byte{"tool_linux_amd64.tar.gz": githubtest.TarGz("tool")},
			wantAsset: "tool_linux_amd64.tar.gz",
			wantHow:   platform.OnlyMatch,
			wantErr:   ErrRecordedBinaryMissing,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var assets []github.Asset
			for name := range tt.assets {
				assets = append(assets, github.Asset{Name: name})
			}
			slices.SortFunc(assets, func(a, b github.Asset) int { return strings.Compare(a.Name, b.Name) })
			f := newFixture(t, tt.assets)
			// Recorded install paths are absolute; keep them inside the test's directory.
			pkg := tt.recorded
			pkg.Binaries = slices.Clone(pkg.Binaries)
			for i := range pkg.Binaries {
				pkg.Binaries[i].InstallPath = filepath.Join(f.dir, pkg.Binaries[i].InstallPath)
			}
			want := slices.Clone(tt.wantBinaries)
			for i := range want {
				want[i].InstallPath = filepath.Join(f.dir, want[i].InstallPath)
			}

			got, err := f.pipeline.Run(f.upgradeRequest(pkg, assets...))
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("Run() error = %v, want %v", err, tt.wantErr)
				}
				if len(f.installer.targets) != 0 || len(f.history.installs) != 0 {
					t.Errorf("installed %v, recorded %v; want nothing", f.installer.targets, f.history.installs)
				}
				return
			}
			if err != nil {
				t.Fatalf("Run() error: %v", err)
			}
			if got.Choice.Asset.Name != tt.wantAsset || got.Choice.How != tt.wantHow {
				t.Errorf("Run() Choice = %+v, want %q (%v)", got.Choice, tt.wantAsset, tt.wantHow)
			}
			if !slices.Equal(got.Binaries, want) {
				t.Errorf("Run() Binaries = %+v, want %+v", got.Binaries, want)
			}
			if len(f.history.installs) != 1 || !slices.Equal(f.history.installs[0].Binaries, want) {
				t.Errorf("History told %+v, want Binaries %+v", f.history.installs, want)
			}
			for _, bin := range want {
				if data, err := os.ReadFile(bin.InstallPath); err != nil || string(data) != githubtest.Script {
					t.Errorf("%s = %q (%v), want the new Binary", bin.InstallPath, data, err)
				}
			}
			if len(f.chooser.binaryCalls) != 0 {
				t.Errorf("chooser asked about Binaries %v, want an upgrade never to ask", f.chooser.binaryCalls)
			}
		})
	}
}

func TestRunUpgradeRefusesInvalidRecordedBinaries(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		binary history.Binary
	}{
		{name: "relative install path", binary: history.Binary{Name: "tool", InstalledAs: "tool", InstallPath: "bin/tool"}},
		{name: "empty install path", binary: history.Binary{Name: "tool", InstalledAs: "tool"}},
		{name: "parent directory as the name", binary: history.Binary{Name: "tool", InstalledAs: "..", InstallPath: "/opt/bin/.."}},
		{name: "control character in the name", binary: history.Binary{Name: "tool", InstalledAs: "to\x01ol", InstallPath: "/opt/to\x01ol"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			pkg := recordedPackage("tool_linux_amd64", history.Binary{Name: "ok", InstalledAs: "ok", InstallPath: "/opt/ok"}, tt.binary)

			_, err := f.pipeline.Run(f.upgradeRequest(pkg, github.Asset{Name: "tool_linux_amd64"}))
			if !errors.Is(err, history.ErrInvalidInstallPath) {
				t.Fatalf("Run() error = %v, want %v", err, history.ErrInvalidInstallPath)
			}
			if len(f.github.Requests) != 0 || len(f.installer.targets) != 0 || len(f.history.installs) != 0 {
				t.Errorf("downloaded %v, installed %v, recorded %v; want nothing", f.github.Requests, f.installer.targets, f.history.installs)
			}
		})
	}
}

func TestRunChoosesNewBinaries(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		archive      []string
		globs        []string
		installAs    string
		choose       func(found []string) []string
		wantAsked    []string
		wantBinaries []history.Binary
		wantErr      error
		// wantErrText is part of the error's message.
		wantErrText string
		wantNoFetch bool
	}{
		{
			name:         "every Binary when the chooser takes all",
			archive:      []string{"tool", "toolctl"},
			wantAsked:    []string{"tool", "toolctl"},
			wantBinaries: []history.Binary{{Name: "tool", InstalledAs: "tool", InstallPath: "bin/tool"}, {Name: "toolctl", InstalledAs: "toolctl", InstallPath: "bin/toolctl"}},
		},
		{
			name:         "one Binary the chooser picks",
			archive:      []string{"tool", "toolctl"},
			choose:       func(found []string) []string { return found[1:] },
			wantAsked:    []string{"tool", "toolctl"},
			wantBinaries: []history.Binary{{Name: "toolctl", InstalledAs: "toolctl", InstallPath: "bin/toolctl"}},
		},
		{
			name:         "Install-as name for the one Binary",
			archive:      []string{"tool"},
			installAs:    " tool2 ",
			wantBinaries: []history.Binary{{Name: "tool", InstalledAs: "tool2", InstallPath: "bin/tool2"}},
		},
		{
			name:      "Install-as name needs exactly one Binary",
			archive:   []string{"tool", "toolctl"},
			installAs: "tool2",
			wantAsked: []string{"tool", "toolctl"},
			wantErr:   ErrInstallAsNeedsOneBinary,
		},
		{
			name:        "invalid Install-as name refused before downloading",
			archive:     []string{"tool"},
			installAs:   "../tool",
			wantErr:     ErrInvalidInstallAs,
			wantNoFetch: true,
		},
		{
			name:         "Binary a glob names, without asking",
			archive:      []string{"tool", "toolctl"},
			globs:        []string{"toolctl"},
			wantBinaries: []history.Binary{{Name: "toolctl", InstalledAs: "toolctl", InstallPath: "bin/toolctl"}},
		},
		{
			name:         "every Binary for the glob *",
			archive:      []string{"tool", "toolctl"},
			globs:        []string{"*"},
			wantBinaries: []history.Binary{{Name: "tool", InstalledAs: "tool", InstallPath: "bin/tool"}, {Name: "toolctl", InstalledAs: "toolctl", InstallPath: "bin/toolctl"}},
		},
		{
			name:         "Binaries several globs name, each once",
			archive:      []string{"tool", "toolctl", "other"},
			globs:        []string{"tool", "tool*"},
			wantBinaries: []history.Binary{{Name: "tool", InstalledAs: "tool", InstallPath: "bin/tool"}, {Name: "toolctl", InstalledAs: "toolctl", InstallPath: "bin/toolctl"}},
		},
		{
			name:         "glob ignores case",
			archive:      []string{"tool", "ToolCtl"},
			globs:        []string{"toolctl"},
			wantBinaries: []history.Binary{{Name: "ToolCtl", InstalledAs: "ToolCtl", InstallPath: "bin/ToolCtl"}},
		},
		{
			name:         "glob matches the file name, whatever its directory",
			archive:      []string{"tool-v2/tool", "tool-v2/toolctl"},
			globs:        []string{"tool"},
			wantBinaries: []history.Binary{{Name: "tool-v2/tool", InstalledAs: "tool", InstallPath: "bin/tool"}},
		},
		{
			name:         "Install-as name for the one Binary a glob names",
			archive:      []string{"tool", "toolctl"},
			globs:        []string{"toolctl"},
			installAs:    "ctl",
			wantBinaries: []history.Binary{{Name: "toolctl", InstalledAs: "ctl", InstallPath: "bin/ctl"}},
		},
		{
			name:      "Install-as name needs a glob that names exactly one Binary",
			archive:   []string{"tool", "toolctl"},
			globs:     []string{"tool*"},
			installAs: "ctl",
			wantErr:   ErrInstallAsNeedsOneBinary,
		},
		{
			name:        "malformed glob refused before downloading",
			archive:     []string{"tool"},
			globs:       []string{"tool", "tool["},
			wantErr:     ErrInvalidBinaryGlob,
			wantErrText: `"tool["`,
			wantNoFetch: true,
		},
		{
			name:        "empty glob refused before downloading",
			archive:     []string{"tool"},
			globs:       []string{""},
			wantErr:     ErrInvalidBinaryGlob,
			wantNoFetch: true,
		},
		{
			name:        "glob that matches no Binary fails, naming the Binaries found",
			archive:     []string{"tool-v2/tool", "tool-v2/toolctl"},
			globs:       []string{"tool", "toolx"},
			wantErr:     ErrNoMatchingBinary,
			wantErrText: `--binary "toolx" in tool_linux_amd64.tar.gz; found: tool, toolctl`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, map[string][]byte{"tool_linux_amd64.tar.gz": githubtest.TarGz(tt.archive...)})
			f.chooser.binaries = tt.choose
			req := f.request(github.Asset{Name: "tool_linux_amd64.tar.gz"})
			req.InstallAs = tt.installAs
			req.BinaryGlobs = tt.globs

			got, err := f.pipeline.Run(req)
			var asked []string
			if len(f.chooser.binaryCalls) > 0 {
				asked = f.chooser.binaryCalls[0]
			}
			if !slices.Equal(asked, tt.wantAsked) {
				t.Errorf("chooser asked about %v, want %v", asked, tt.wantAsked)
			}
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) || !strings.Contains(err.Error(), tt.wantErrText) {
					t.Fatalf("Run() error = %v, want %v saying %q", err, tt.wantErr, tt.wantErrText)
				}
				if len(f.installer.targets) != 0 || (tt.wantNoFetch && len(f.github.Requests) != 0) {
					t.Errorf("downloaded %v, installed %v; want nothing installed (downloaded: %v)", f.github.Requests, f.installer.targets, !tt.wantNoFetch)
				}
				return
			}
			if err != nil {
				t.Fatalf("Run() error: %v", err)
			}
			want := slices.Clone(tt.wantBinaries)
			for i := range want {
				want[i].InstallPath = filepath.Join(f.dir, want[i].InstallPath)
			}
			if !slices.Equal(got.Binaries, want) || !slices.Equal(f.installer.targets, binaryPaths(want)) {
				t.Errorf("Run() Binaries = %+v, installed %v; want %+v", got.Binaries, f.installer.targets, want)
			}
		})
	}
}

// TestRunMatchesBinaryGlobsAgainstARawAsset checks that a raw Asset, which is
// its own one Binary, is chosen by a glob only when the glob matches its name.
func TestRunMatchesBinaryGlobsAgainstARawAsset(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		globs   []string
		wantErr error
	}{
		{name: "glob that matches the Asset's name", globs: []string{"tool*"}},
		{name: "glob that matches another name", globs: []string{"tool"}, wantErr: ErrNoMatchingBinary},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			req := f.request(github.Asset{Name: "tool_linux_amd64"})
			req.BinaryGlobs = tt.globs

			got, err := f.pipeline.Run(req)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Run() error = %v, want %v", err, tt.wantErr)
			}
			want := []string{filepath.Join(f.dir, "bin", "tool")}
			if tt.wantErr != nil {
				want = nil
			}
			if !slices.Equal(f.installer.targets, want) || !slices.Equal(binaryPaths(got.Binaries), want) {
				t.Errorf("installed %v, Run() Binaries %+v; want %v", f.installer.targets, got.Binaries, want)
			}
		})
	}
}

func binaryPaths(bins []history.Binary) []string {
	var paths []string
	for _, b := range bins {
		paths = append(paths, b.InstallPath)
	}
	return paths
}

func TestRunRefusesNonExecutableRawAsset(t *testing.T) {
	t.Parallel()

	sevenZip := []byte{'7', 'z', 0xbc, 0xaf, 0x27, 0x1c, 0, 4}
	f := newFixture(t, map[string][]byte{"tool_linux_amd64.7z": sevenZip})

	got, err := f.pipeline.Run(f.request(github.Asset{Name: "tool_linux_amd64.7z"}))
	if !errors.Is(err, ErrNotExecutable) {
		t.Fatalf("Run() error = %v, want the not-executable refusal", err)
	}
	if len(f.installer.targets) != 0 || len(f.history.installs) != 0 {
		t.Errorf("installed %v, recorded %v; want nothing", f.installer.targets, f.history.installs)
	}
	if !exists(got.DownloadPath) {
		t.Errorf("download %q removed, want it kept", got.DownloadPath)
	}
}

// TestRunChangesNoFileOutsideThePayload checks that a Binary that has become a
// link leading outside the payload ends the run, with the file it leads to left
// as it was. An archive that holds such a link is not extracted, so the test
// puts one there itself.
func TestRunChangesNoFileOutsideThePayload(t *testing.T) {
	t.Parallel()

	f := newFixture(t, map[string][]byte{"tool_linux_amd64.tar.gz": githubtest.TarGz("tool")})
	outside := filepath.Join(f.dir, "outside")
	if err := os.WriteFile(outside, []byte(githubtest.Script), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(outside)
	if err != nil {
		t.Fatal(err)
	}
	var extractDir string
	f.pipeline.Progress = func(s Step) {
		switch s.Kind {
		case StepExtracted:
			extractDir = s.Path
		case StepInstalling:
			source := filepath.Join(extractDir, s.Binary.Name)
			if err := errors.Join(os.Remove(source), os.Symlink(outside, source)); err != nil {
				t.Error(err)
			}
		}
	}

	if _, err := f.pipeline.Run(f.request(github.Asset{Name: "tool_linux_amd64.tar.gz"})); err == nil {
		t.Error("Run() error = nil, want the link refused")
	}
	if len(f.installer.targets) != 0 || len(f.history.installs) != 0 {
		t.Errorf("installed %v, recorded %v; want nothing", f.installer.targets, f.history.installs)
	}
	after, err := os.Stat(outside)
	if err != nil {
		t.Fatal(err)
	}
	if after.Mode() != before.Mode() {
		t.Errorf("mode of the file outside = %v, want it left at %v", after.Mode(), before.Mode())
	}
}

func TestRunReportsStepsAsTheyHappen(t *testing.T) {
	t.Parallel()

	archive := githubtest.TarGz("tool", "toolctl")
	f := newFixture(t, map[string][]byte{"tool-extended_linux_amd64.tar.gz": archive})
	var events []string
	record := func(e string) { events = append(events, e) }
	f.github.OnRequest, f.installer.event, f.chooser.event = record, record, record
	f.chooser.asset = 1
	f.pipeline.Progress = func(s Step) {
		switch s.Kind {
		case StepAsset:
			record(fmt.Sprintf("step asset %s %v", s.Choice.Asset.Name, s.Choice.How))
		case StepDownloading:
			record("step downloading " + s.Asset.Name)
		case StepDownloaded:
			record(fmt.Sprintf("step downloaded %s %d", filepath.Base(s.Path), s.Size))
		case StepExtracted:
			record("step extracted " + filepath.Base(s.Path))
		case StepInstalling:
			record(fmt.Sprintf("step installing %s %s", s.Binary.Name, filepath.Base(s.Binary.InstallPath)))
		case StepRemoved:
			record("step removed " + filepath.Base(filepath.Dir(s.Path)))
		default:
			record(fmt.Sprintf("step %v", s.Kind))
		}
	}

	got, err := f.pipeline.Run(f.request(github.Asset{Name: "tool_linux_amd64.tar.gz"}, github.Asset{Name: "tool-extended_linux_amd64.tar.gz"}))
	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	want := []string{
		"choose asset",
		fmt.Sprintf("step asset tool-extended_linux_amd64.tar.gz %v", platform.Prompted),
		"step downloading tool-extended_linux_amd64.tar.gz",
		"download tool-extended_linux_amd64.tar.gz",
		fmt.Sprintf("step downloaded tool-extended_linux_amd64.tar.gz %d", len(archive)),
		"step extracted " + extractedDirName,
		"choose binaries",
		"step installing tool tool",
		"install tool",
		"step installing toolctl toolctl",
		"install toolctl",
		"step removed downloads",
	}
	if !slices.Equal(events, want) {
		t.Fatalf("events =\n%s\nwant\n%s", strings.Join(events, "\n"), strings.Join(want, "\n"))
	}
	if !got.DownloadRemoved {
		t.Error("Run() DownloadRemoved = false, want the Result to agree with the reported steps")
	}
}
