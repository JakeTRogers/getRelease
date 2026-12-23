package pipeline

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
	"github.com/JakeTRogers/getRelease/v2/internal/resolve"
)

var testNow = time.Date(2026, time.July, 1, 12, 0, 0, 0, time.UTC)

const script = "#!/bin/sh\nexit 0\n"

// scriptDigest is the Digest of script, and otherDigest one that no content
// in these tests has.
const (
	scriptDigest = "sha256:306c6ca7407560340797866e077e053627ad409277d1b9da58106fce4cf717cb"
	otherDigest  = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
)

var errCancelled = errors.New("cancelled")

// fakeClient serves each Asset's content by name and counts downloads.
type fakeClient struct {
	content map[string][]byte
	// event, when set, is told about each download as it starts.
	event     func(string)
	mu        sync.Mutex
	downloads []string
}

func (f *fakeClient) DownloadAsset(asset github.Asset, destPath string) (int64, error) {
	f.mu.Lock()
	f.downloads = append(f.downloads, destPath)
	f.mu.Unlock()
	if f.event != nil {
		f.event("download " + asset.Name)
	}
	data, ok := f.content[asset.Name]
	if !ok {
		return 0, errors.New("no content for " + asset.Name)
	}
	return int64(len(data)), os.WriteFile(destPath, data, 0o644)
}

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
	client    *fakeClient
	installer *fakeInstaller
	history   *fakeHistory
	chooser   *fakeChooser
	dir       string
}

func newFixture(t *testing.T, content map[string][]byte) *fixture {
	t.Helper()
	dir := t.TempDir()
	f := &fixture{
		client:    &fakeClient{content: content},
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
		Formats:     []string{"tar.gz", "zip"},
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
		OS:      "linux",
		Arch:    "amd64",
	}
}

// tarGz returns a .tar.gz archive holding files, each with mode 0755.
func tarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(files[name]))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(files[name])); err != nil {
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

// gzipped returns the script compressed as a single-file .gz.
func gzipped(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write([]byte(script)); err != nil {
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
		digest        string
		content       func(t *testing.T) []byte
		wantExtracted bool
		wantBinaries  []history.Binary
	}{
		{
			name:         "raw Asset is the Binary",
			asset:        "tool_linux_amd64",
			digest:       scriptDigest,
			content:      func(*testing.T) []byte { return []byte(script) },
			wantBinaries: []history.Binary{{Name: "tool_linux_amd64", InstalledAs: "tool", InstallPath: "bin/tool"}},
		},
		{
			name:  "archive is extracted and searched for Binaries",
			asset: "tool_linux_amd64.tar.gz",
			content: func(t *testing.T) []byte {
				return tarGz(t, map[string]string{"tool-v2/tool": script, "tool-v2/README.md": "docs"})
			},
			wantExtracted: true,
			wantBinaries:  []history.Binary{{Name: "tool-v2/tool", InstalledAs: "tool", InstallPath: "bin/tool"}},
		},
		{
			name:          "compressed single file is decompressed",
			asset:         "tool-x86_64-unknown-linux-gnu.gz",
			content:       gzipped,
			wantExtracted: true,
			wantBinaries:  []history.Binary{{Name: "tool-x86_64-unknown-linux-gnu", InstalledAs: "tool", InstallPath: "bin/tool"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, map[string][]byte{tt.asset: tt.content(t)})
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
			if got.Asset.Name != tt.asset || got.AssetChoice != OnlyMatch {
				t.Errorf("Run() Asset = %s (%v), want %s as the only match", got.Asset.Name, got.AssetChoice, tt.asset)
			}
			if wantDir := filepath.Join(got.WorkDir, "extracted"); tt.wantExtracted != (got.ExtractDir == wantDir) {
				t.Errorf("Run() ExtractDir = %q, want extracted %v into %q", got.ExtractDir, tt.wantExtracted, wantDir)
			}
			if got.DownloadPath != filepath.Join(got.WorkDir, tt.asset) || filepath.Dir(got.WorkDir) != f.pipeline.DownloadDir {
				t.Errorf("Run() DownloadPath = %q in work dir %q, want the Asset in a work dir under %q", got.DownloadPath, got.WorkDir, f.pipeline.DownloadDir)
			}
			if data, err := os.ReadFile(want[0].InstallPath); err != nil || string(data) != script {
				t.Errorf("installed Binary = %q (%v), want the script", data, err)
			}

			wantInstall := history.Install{
				Owner:        "cli",
				Repo:         "tool",
				Tag:          "v2.0.0",
				Asset:        history.AssetInfo{Name: tt.asset, URL: asset.DownloadURL, Digest: tt.digest},
				AssetPattern: platform.AssetPattern{Glob: tt.asset},
				Binaries:     want,
				OS:           "linux",
				Arch:         "amd64",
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
		a.Asset == b.Asset && a.AssetPattern == b.AssetPattern && slices.Equal(a.Binaries, b.Binaries) && a.OS == b.OS && a.Arch == b.Arch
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

			f := newFixture(t, map[string][]byte{"tool_linux_amd64.tar.gz": tarGz(t, map[string]string{"tool": script})})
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

	f := newFixture(t, map[string][]byte{"tool_linux_amd64": []byte(script)})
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

	f := newFixture(t, map[string][]byte{"tool_linux_amd64.tar.gz": tarGz(t, map[string]string{"tool": script})})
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
		name    string
		asset   github.Asset
		content func(t *testing.T) []byte
		until   Until
		wantErr error
		// wantInErr are what the refusal names.
		wantInErr []string
		// wantUnchecked is whether the download step says the download is
		// not checked.
		wantUnchecked bool
	}{
		{
			name:    "matching Digest is installed",
			asset:   github.Asset{Name: "tool_linux_amd64", Digest: scriptDigest},
			content: rawScript,
		},
		{
			name:          "Asset without a Digest is installed unchecked",
			asset:         github.Asset{Name: "tool_linux_amd64"},
			content:       rawScript,
			wantUnchecked: true,
		},
		{
			name:      "another Digest is refused",
			asset:     github.Asset{Name: "tool_linux_amd64", Digest: otherDigest},
			content:   rawScript,
			wantErr:   ErrDigestMismatch,
			wantInErr: []string{"tool_linux_amd64", otherDigest, scriptDigest},
		},
		{
			name:      "archive with another Digest is refused before it is extracted",
			asset:     github.Asset{Name: "tool_linux_amd64.tar.gz", Digest: otherDigest},
			content:   archiveWith("tool"),
			wantErr:   ErrDigestMismatch,
			wantInErr: []string{"tool_linux_amd64.tar.gz", otherDigest},
		},
		{
			name:      "download only is refused too",
			asset:     github.Asset{Name: "tool_linux_amd64", Digest: otherDigest},
			content:   rawScript,
			until:     Downloaded,
			wantErr:   ErrDigestMismatch,
			wantInErr: []string{otherDigest, scriptDigest},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, map[string][]byte{tt.asset.Name: tt.content(t)})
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

func TestRunChoosesAsset(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		assets []string
		// derived, when set, makes the run an Upgrade of a Package with that
		// derived Asset pattern.
		derived string
		// given is the Asset pattern given for the run.
		given string
		libc  platform.Libc
		// appleSilicon makes the run for a Mac with Apple silicon, which has
		// Rosetta 2 when rosetta is set.
		appleSilicon bool
		rosetta      bool
		chooserPicks int
		chooserErr   error
		wantAsset    string
		wantChoice   AssetChoice
		// wantPattern is the Asset pattern the Asset step reports.
		wantPattern string
		// wantUnmatched is the derived Asset pattern that does not match the
		// Asset chosen.
		wantUnmatched string
		// wantRosetta is whether the Asset runs under Rosetta 2.
		wantRosetta bool
		wantPrompt  []string
		wantErr     error
		wantErrText string
	}{
		{
			name:       "preferred format among several matches",
			assets:     []string{"tool_linux_amd64.zip", "tool_linux_amd64.tar.gz"},
			wantAsset:  "tool_linux_amd64.tar.gz",
			wantChoice: Preferred,
		},
		{
			name:         "ambiguous Asset uses the chooser",
			assets:       []string{"tool_linux_amd64.tar.gz", "tool-extended_linux_amd64.tar.gz"},
			chooserPicks: 1,
			wantAsset:    "tool-extended_linux_amd64.tar.gz",
			wantChoice:   Prompted,
			wantPrompt:   []string{"tool_linux_amd64.tar.gz", "tool-extended_linux_amd64.tar.gz"},
		},
		{
			name:       "cancelled choice stops the run",
			assets:     []string{"tool_linux_amd64.tar.gz", "tool-extended_linux_amd64.tar.gz"},
			chooserErr: errCancelled,
			wantPrompt: []string{"tool_linux_amd64.tar.gz", "tool-extended_linux_amd64.tar.gz"},
			wantErr:    errCancelled,
		},
		{
			name:        "no matching Asset names the available ones",
			assets:      []string{"tool_darwin_arm64.zip", "checksums.txt"},
			wantErr:     ErrNoMatchingAsset,
			wantErrText: "no matching assets for linux/amd64 in release v2.0.0; available: tool_darwin_arm64.zip, checksums.txt",
		},
		{
			name:       "musl system chooses the musl build",
			libc:       platform.Musl,
			assets:     []string{"tool-x86_64-unknown-linux-gnu.tar.gz", "tool-x86_64-unknown-linux-musl.tar.gz"},
			wantAsset:  "tool-x86_64-unknown-linux-musl.tar.gz",
			wantChoice: OnlyMatch,
		},
		{
			name:        "musl system with only glibc builds names the available ones",
			libc:        platform.Musl,
			assets:      []string{"tool-x86_64-unknown-linux-gnu.tar.gz", "checksums.txt"},
			wantErr:     ErrNoMatchingAsset,
			wantErrText: "no matching assets for linux/amd64 (musl) in release v2.0.0; available: tool-x86_64-unknown-linux-gnu.tar.gz, checksums.txt",
		},
		{
			name:          "musl system upgrades from a recorded glibc build to the musl build",
			libc:          platform.Musl,
			assets:        []string{"tool-x86_64-unknown-linux-gnu.tar.gz", "tool-x86_64-unknown-linux-musl.tar.gz"},
			derived:       "tool-x86_64-unknown-linux-gnu.tar.gz",
			wantAsset:     "tool-x86_64-unknown-linux-musl.tar.gz",
			wantChoice:    OnlyMatch,
			wantUnmatched: "tool-x86_64-unknown-linux-gnu.tar.gz",
		},
		{
			name:        "Upgrade settles a tie by the Asset pattern derived from the recorded Asset",
			assets:      []string{"tool-v2.0.0_linux_amd64.tar.gz", "tool-extended-v2.0.0_linux_amd64.tar.gz"},
			derived:     "tool-extended-*_linux_amd64.tar.gz",
			wantAsset:   "tool-extended-v2.0.0_linux_amd64.tar.gz",
			wantChoice:  PatternMatch,
			wantPattern: "tool-extended-*_linux_amd64.tar.gz",
		},
		{
			name:          "Upgrade takes the Asset that ranks best over the kind of the recorded one",
			assets:        []string{"tool-v2.0.0-x86_64-unknown-linux-gnu.tar.gz", "tool-v2.0.0-x86_64-unknown-linux-musl.tar.gz"},
			derived:       "tool-*-x86_64-unknown-linux-musl.tar.gz",
			wantAsset:     "tool-v2.0.0-x86_64-unknown-linux-gnu.tar.gz",
			wantChoice:    Preferred,
			wantUnmatched: "tool-*-x86_64-unknown-linux-musl.tar.gz",
		},
		{
			name:          "Upgrade whose Asset pattern matches none of the Assets that tie asks",
			assets:        []string{"tool-v2.0.0_linux_amd64.tar.gz", "tool-extended-v2.0.0_linux_amd64.tar.gz"},
			derived:       "tool-static-*_linux_amd64.tar.gz",
			chooserPicks:  1,
			wantAsset:     "tool-extended-v2.0.0_linux_amd64.tar.gz",
			wantChoice:    Prompted,
			wantUnmatched: "tool-static-*_linux_amd64.tar.gz",
			wantPrompt:    []string{"tool-v2.0.0_linux_amd64.tar.gz", "tool-extended-v2.0.0_linux_amd64.tar.gz"},
		},
		{
			name:          "Upgrade whose Asset pattern matches nothing chooses by the platform",
			assets:        []string{"tool-v2.0.0-x86_64-linux.zip", "tool-v2.0.0-x86_64-linux.tar.gz"},
			derived:       "tool-*-x86_64-unknown-linux-gnu.tar.gz",
			wantAsset:     "tool-v2.0.0-x86_64-linux.tar.gz",
			wantChoice:    Preferred,
			wantUnmatched: "tool-*-x86_64-unknown-linux-gnu.tar.gz",
		},
		{
			name:        "given Asset pattern stands in for the platform match",
			assets:      []string{"tool_linux_amd64.tar.gz", "tool-custom-build"},
			given:       "tool-custom*",
			wantAsset:   "tool-custom-build",
			wantChoice:  PatternMatch,
			wantPattern: "tool-custom*",
		},
		{
			name:         "given Asset pattern that matches several equally well asks",
			assets:       []string{"tool-a_linux_amd64.tar.gz", "tool-b_linux_amd64.tar.gz", "other_linux_amd64.tar.gz"},
			given:        "tool-*",
			chooserPicks: 1,
			wantAsset:    "tool-b_linux_amd64.tar.gz",
			wantChoice:   Prompted,
			wantPrompt:   []string{"tool-a_linux_amd64.tar.gz", "tool-b_linux_amd64.tar.gz"},
		},
		{
			name:        "given Asset pattern that matches nothing names the available ones",
			assets:      []string{"tool-x86_64-unknown-linux-gnu.tar.gz", "checksums.txt"},
			given:       "*-musl*",
			wantErr:     ErrNoMatchingAsset,
			wantErrText: `no matching assets for --asset "*-musl*" in release v2.0.0; available: tool-x86_64-unknown-linux-gnu.tar.gz, checksums.txt`,
		},
		{
			name:        "malformed Asset pattern refused",
			assets:      []string{"tool_linux_amd64.tar.gz"},
			given:       "tool[",
			wantErr:     ErrInvalidAssetPattern,
			wantErrText: `invalid --asset value "tool[": syntax error in pattern`,
		},
		{
			name:         "Apple silicon takes an Asset built for amd64 under Rosetta 2",
			appleSilicon: true,
			rosetta:      true,
			assets:       []string{"tool_darwin_amd64.tar.gz", "tool_linux_arm64.tar.gz"},
			wantAsset:    "tool_darwin_amd64.tar.gz",
			wantChoice:   OnlyMatch,
			wantRosetta:  true,
		},
		{
			name:         "Apple silicon without Rosetta 2 names the available ones",
			appleSilicon: true,
			assets:       []string{"tool_darwin_amd64.tar.gz", "checksums.txt"},
			wantErr:      ErrNoMatchingAsset,
			wantErrText:  "no matching assets for darwin/arm64 (without Rosetta 2) in release v2.0.0; available: tool_darwin_amd64.tar.gz, checksums.txt",
		},
		{
			name:          "Apple silicon upgrades from a recorded amd64 Asset to a universal one",
			appleSilicon:  true,
			rosetta:       true,
			assets:        []string{"tool_darwin_amd64.tar.gz", "tool_darwin_all.tar.gz"},
			derived:       "tool_darwin_amd64.tar.gz",
			wantAsset:     "tool_darwin_all.tar.gz",
			wantChoice:    OnlyMatch,
			wantUnmatched: "tool_darwin_amd64.tar.gz",
		},
		{
			name:         "given Asset pattern of an amd64 build is no last resort on Apple silicon",
			appleSilicon: true,
			rosetta:      true,
			assets:       []string{"tool_darwin_amd64.tar.gz", "tool_darwin_arm64.tar.gz"},
			given:        "*_darwin_amd64.tar.gz",
			wantAsset:    "tool_darwin_amd64.tar.gz",
			wantChoice:   PatternMatch,
			wantPattern:  "*_darwin_amd64.tar.gz",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			f.pipeline.System = platform.System{Libc: tt.libc, Rosetta: tt.rosetta}
			f.chooser.asset, f.chooser.assetErr = tt.chooserPicks, tt.chooserErr
			var chosen []Step
			f.pipeline.Progress = func(s Step) {
				if s.Kind == StepAsset {
					chosen = append(chosen, s)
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
				if tt.appleSilicon {
					pkg.OS, pkg.Arch = "darwin", "arm64"
				}
				req = f.upgradeRequest(pkg, assets...)
			}
			if tt.appleSilicon {
				req.OS, req.Arch = "darwin", "arm64"
			}
			req.AssetPattern, req.Until = tt.given, Chosen

			got, err := f.pipeline.Run(req)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Run() error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErrText != "" && err.Error() != tt.wantErrText {
				t.Errorf("Run() error = %q, want %q", err, tt.wantErrText)
			}
			if got.Asset.Name != tt.wantAsset || got.AssetChoice != tt.wantChoice {
				t.Errorf("Run() Asset = %q (%v), want %q (%v)", got.Asset.Name, got.AssetChoice, tt.wantAsset, tt.wantChoice)
			}
			if got.Rosetta != tt.wantRosetta {
				t.Errorf("Run() Rosetta = %v, want %v", got.Rosetta, tt.wantRosetta)
			}
			if tt.wantErr == nil && (len(chosen) != 1 || chosen[0].Asset.Name != tt.wantAsset || chosen[0].Rosetta != tt.wantRosetta) {
				t.Errorf("Progress told of choosing %+v, want %s once, under Rosetta 2: %v", chosen, tt.wantAsset, tt.wantRosetta)
			}
			var pattern string
			if len(chosen) > 0 {
				pattern = chosen[0].AssetPattern
			}
			if pattern != tt.wantPattern || got.UnmatchedPattern != tt.wantUnmatched {
				t.Errorf("Asset step pattern = %q, Run() UnmatchedPattern = %q; want %q and %q", pattern, got.UnmatchedPattern, tt.wantPattern, tt.wantUnmatched)
			}
			var prompted []string
			if len(f.chooser.assetCalls) > 0 {
				prompted = f.chooser.assetCalls[0]
			}
			if !slices.Equal(prompted, tt.wantPrompt) || len(f.chooser.assetCalls) > 1 {
				t.Errorf("chooser asked %v, want %v once", f.chooser.assetCalls, tt.wantPrompt)
			}
			if len(f.client.downloads) != 0 {
				t.Errorf("downloads = %v, want none when stopping at the chosen Asset", f.client.downloads)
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

			f := newFixture(t, map[string][]byte{"tool_linux_amd64": []byte(script)})
			f.pipeline.Cooldown.Days = 10
			f.pipeline.Cooldown.TrustedOwners = tt.trusted
			req := f.request(github.Asset{Name: "tool_linux_amd64", UpdatedAt: daysAgo(1)})
			req.Host = tt.host
			req.Release.PublishedAt = daysAgo(30)

			_, err := f.pipeline.Run(req)
			if tt.wantErr != errors.Is(err, resolve.ErrAssetReuploaded) {
				t.Fatalf("Run() error = %v, want refusal %v", err, tt.wantErr)
			}
			if tt.wantErr && (len(f.client.downloads) != 0 || len(f.installer.targets) != 0 || len(f.history.installs) != 0) {
				t.Errorf("downloaded %v, installed %v, recorded %v; want nothing after the refusal", f.client.downloads, f.installer.targets, f.history.installs)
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
		// otherDigest; nil means none.
		recorded func(pkg *history.Package)
		// asset is the one Asset of v2.0.0 that GitHub now reports, whose
		// content has scriptDigest.
		asset   github.Asset
		trusted bool
		until   Until
		// wantInErr are what the refusal names; none means it installs.
		wantInErr []string
	}{
		{
			// The fixture's Cooldown is off, as --cooldown 0 leaves it.
			name:      "another Digest for the Asset installed is refused",
			asset:     github.Asset{Name: "tool_linux_amd64", Digest: scriptDigest, UpdatedAt: uploaded},
			wantInErr: []string{"tool_linux_amd64", "v2.0.0", otherDigest, scriptDigest, "2026-06-30 10:00 UTC", "getRelease history remove cli/tool"},
		},
		{
			name:      "the upload time falls back to when the Asset was created",
			asset:     github.Asset{Name: "tool_linux_amd64", Digest: scriptDigest, CreatedAt: uploaded},
			wantInErr: []string{"2026-06-30 10:00 UTC"},
		},
		{
			name:      "an Asset GitHub now reports no Digest for is refused",
			asset:     github.Asset{Name: "tool_linux_amd64"},
			wantInErr: []string{otherDigest, "GitHub now reports none", "an unknown time"},
		},
		{
			name:      "a Trusted owner is refused too",
			asset:     github.Asset{Name: "tool_linux_amd64", Digest: scriptDigest, UpdatedAt: uploaded},
			trusted:   true,
			wantInErr: []string{otherDigest},
		},
		{
			name:      "a download only is refused too",
			asset:     github.Asset{Name: "tool_linux_amd64", Digest: scriptDigest, UpdatedAt: uploaded},
			until:     Downloaded,
			wantInErr: []string{otherDigest},
		},
		{
			name:     "the Digest recorded is installed",
			recorded: func(pkg *history.Package) { pkg.Asset.Digest = scriptDigest },
			asset:    github.Asset{Name: "tool_linux_amd64", Digest: scriptDigest},
		},
		{
			name:     "a Package recorded without a Digest compares nothing",
			recorded: func(pkg *history.Package) { pkg.Asset.Digest = "" },
			asset:    github.Asset{Name: "tool_linux_amd64", Digest: scriptDigest},
		},
		{
			name:     "a Package at another Release compares nothing",
			recorded: func(pkg *history.Package) { pkg.Tag = "v1.0.0" },
			asset:    github.Asset{Name: "tool_linux_amd64", Digest: scriptDigest},
		},
		{
			name:     "a Package installed from another Asset compares nothing",
			recorded: func(pkg *history.Package) { pkg.Asset.Name = "tool-musl_linux_amd64" },
			asset:    github.Asset{Name: "tool_linux_amd64", Digest: scriptDigest},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, map[string][]byte{"tool_linux_amd64": []byte(script)})
			if tt.trusted {
				f.pipeline.Cooldown.Days = 10
				f.pipeline.Cooldown.TrustedOwners = []resolve.TrustedOwner{{Host: "github.com", Owner: "cli"}}
			}
			pkg := history.Package{
				ID: "rec1", Owner: "cli", Repo: "tool", Tag: "v2.0.0",
				Asset:    history.AssetInfo{Name: "tool_linux_amd64", Digest: otherDigest},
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
			if len(f.client.downloads) != 0 || len(f.installer.targets) != 0 || len(f.history.installs) != 0 {
				t.Errorf("downloaded %v, installed %v, recorded %v; want nothing after the refusal", f.client.downloads, f.installer.targets, f.history.installs)
			}
		})
	}
}

// upgradeRequest asks to upgrade pkg, recorded at v1.0.0, to a v2.0.0
// Release with the given Assets.
func (f *fixture) upgradeRequest(pkg history.Package, assets ...github.Asset) Request {
	req := f.request(assets...)
	req.Package, req.Upgrade = &pkg, true
	req.OS, req.Arch = pkg.OS, pkg.Arch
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

func TestRunRecordsTheAssetPattern(t *testing.T) {
	t.Parallel()

	const asset = "tool-v2.0.0-linux-amd64"
	tests := []struct {
		name string
		// pkg is the repository's Package; the zero Package stands for none.
		pkg history.Package
		// upgrade makes the run an Upgrade of pkg.
		upgrade bool
		given   string
		want    platform.AssetPattern
	}{
		{
			name: "new install records the pattern derived from its Asset",
			want: platform.AssetPattern{Glob: "tool-*-linux-amd64"},
		},
		{
			name:  "install records the Asset pattern given for it",
			given: "TOOL-*-linux-*",
			want:  platform.AssetPattern{Glob: "TOOL-*-linux-*", Given: true},
		},
		{
			name: "reinstall keeps the Asset pattern given for the Package",
			pkg:  givenPattern(recordedPackage("tool-v1.0.0-linux-amd64"), "tool-*"),
			want: platform.AssetPattern{Glob: "tool-*", Given: true},
		},
		{
			name:  "Asset pattern given for the run replaces the Package's",
			pkg:   givenPattern(recordedPackage("tool-v1.0.0-linux-amd64"), "other-*"),
			given: "tool-*",
			want:  platform.AssetPattern{Glob: "tool-*", Given: true},
		},
		{
			name:    "Upgrade records the pattern derived from the new Asset",
			pkg:     recordedPackage("tool-v1.0.0-linux-amd64"),
			upgrade: true,
			want:    platform.AssetPattern{Glob: "tool-*-linux-amd64"},
		},
		{
			name:    "Upgrade whose Asset pattern matched nothing records the one derived from the Asset chosen",
			pkg:     recordedPackage("tool-v1.0.0-linux-x86_64-gnu"),
			upgrade: true,
			want:    platform.AssetPattern{Glob: "tool-*-linux-amd64"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, map[string][]byte{asset: []byte(script)})
			req := f.request(github.Asset{Name: asset})
			if tt.pkg.Repo != "" {
				pkg := tt.pkg
				pkg.Binaries = []history.Binary{{Name: pkg.Asset.Name, InstalledAs: "tool", InstallPath: filepath.Join(f.dir, "bin", "tool")}}
				req.Package = &pkg
				if tt.upgrade {
					req = f.upgradeRequest(pkg, github.Asset{Name: asset})
				}
			}
			req.AssetPattern = tt.given

			if _, err := f.pipeline.Run(req); err != nil {
				t.Fatalf("Run() error: %v", err)
			}
			if len(f.history.installs) != 1 || f.history.installs[0].AssetPattern != tt.want {
				t.Errorf("History told %+v, want the Asset pattern %+v", f.history.installs, tt.want)
			}
		})
	}
}

func TestRunUpgradeReplacesRecordedBinaries(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		recorded     history.Package
		assets       map[string]func(t *testing.T) []byte
		wantAsset    string
		wantChoice   AssetChoice
		wantBinaries []history.Binary
		wantErr      error
	}{
		{
			name:         "Asset pattern given for the Package wins over a preferred match",
			recorded:     givenPattern(recordedPackage("tool-custom", history.Binary{Name: "tool-custom", InstalledAs: "tool", InstallPath: "/opt/tool"}), "tool-custom"),
			assets:       map[string]func(*testing.T) []byte{"tool-custom": rawScript, "tool_linux_amd64.tar.gz": archiveWith("tool")},
			wantAsset:    "tool-custom",
			wantChoice:   PatternMatch,
			wantBinaries: []history.Binary{{Name: "tool-custom", InstalledAs: "tool", InstallPath: "/opt/tool"}},
		},
		{
			name:         "versioned raw Asset refreshes the Binary name",
			recorded:     recordedPackage("shfmt_v1.0.0_linux_amd64", history.Binary{Name: "shfmt_v1.0.0_linux_amd64", InstalledAs: "shfmt", InstallPath: "/opt/shfmt"}),
			assets:       map[string]func(*testing.T) []byte{"shfmt_v2.0.0_linux_amd64": rawScript},
			wantAsset:    "shfmt_v2.0.0_linux_amd64",
			wantChoice:   OnlyMatch,
			wantBinaries: []history.Binary{{Name: "shfmt_v2.0.0_linux_amd64", InstalledAs: "shfmt", InstallPath: "/opt/shfmt"}},
		},
		{
			name: "archive Binaries found under their new paths",
			recorded: recordedPackage("tool_v1_linux_amd64.tar.gz",
				history.Binary{Name: "tool-v1/tool", InstalledAs: "tool", InstallPath: "/opt/tool"},
				history.Binary{Name: "tool-v1/toolctl", InstalledAs: "tctl", InstallPath: "/opt/tctl"}),
			assets:     map[string]func(*testing.T) []byte{"tool_v2_linux_amd64.tar.gz": archiveWith("tool-v2/tool", "tool-v2/toolctl", "tool-v2/extra")},
			wantAsset:  "tool_v2_linux_amd64.tar.gz",
			wantChoice: OnlyMatch,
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
			assets:     map[string]func(*testing.T) []byte{"tool_linux_amd64.tar.gz": archiveWith("tool")},
			wantAsset:  "tool_linux_amd64.tar.gz",
			wantChoice: OnlyMatch,
			wantErr:    ErrRecordedBinaryMissing,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			content := map[string][]byte{}
			var assets []github.Asset
			for name, build := range tt.assets {
				content[name] = build(t)
				assets = append(assets, github.Asset{Name: name})
			}
			slices.SortFunc(assets, func(a, b github.Asset) int { return strings.Compare(a.Name, b.Name) })
			f := newFixture(t, content)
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
			if got.Asset.Name != tt.wantAsset || got.AssetChoice != tt.wantChoice {
				t.Errorf("Run() Asset = %q (%v), want %q (%v)", got.Asset.Name, got.AssetChoice, tt.wantAsset, tt.wantChoice)
			}
			if !slices.Equal(got.Binaries, want) {
				t.Errorf("Run() Binaries = %+v, want %+v", got.Binaries, want)
			}
			if len(f.history.installs) != 1 || !slices.Equal(f.history.installs[0].Binaries, want) {
				t.Errorf("History told %+v, want Binaries %+v", f.history.installs, want)
			}
			for _, bin := range want {
				if data, err := os.ReadFile(bin.InstallPath); err != nil || string(data) != script {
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

			f := newFixture(t, map[string][]byte{"tool_linux_amd64": []byte(script)})
			pkg := recordedPackage("tool_linux_amd64", history.Binary{Name: "ok", InstalledAs: "ok", InstallPath: "/opt/ok"}, tt.binary)

			_, err := f.pipeline.Run(f.upgradeRequest(pkg, github.Asset{Name: "tool_linux_amd64"}))
			if !errors.Is(err, history.ErrInvalidInstallPath) {
				t.Fatalf("Run() error = %v, want %v", err, history.ErrInvalidInstallPath)
			}
			if len(f.client.downloads) != 0 || len(f.installer.targets) != 0 || len(f.history.installs) != 0 {
				t.Errorf("downloaded %v, installed %v, recorded %v; want nothing", f.client.downloads, f.installer.targets, f.history.installs)
			}
		})
	}
}

func rawScript(*testing.T) []byte { return []byte(script) }

// archiveWith returns a builder for a .tar.gz holding an executable script
// at each of paths.
func archiveWith(paths ...string) func(t *testing.T) []byte {
	return func(t *testing.T) []byte {
		files := map[string]string{}
		for _, p := range paths {
			files[p] = script
		}
		return tarGz(t, files)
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

			f := newFixture(t, map[string][]byte{"tool_linux_amd64.tar.gz": archiveWith(tt.archive...)(t)})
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
				if len(f.installer.targets) != 0 || (tt.wantNoFetch && len(f.client.downloads) != 0) {
					t.Errorf("downloaded %v, installed %v; want nothing installed (downloaded: %v)", f.client.downloads, f.installer.targets, !tt.wantNoFetch)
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

			f := newFixture(t, map[string][]byte{"tool_linux_amd64": []byte(script)})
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

func TestRunReportsStepsAsTheyHappen(t *testing.T) {
	t.Parallel()

	f := newFixture(t, map[string][]byte{"tool-extended_linux_amd64.tar.gz": archiveWith("tool", "toolctl")(t)})
	var events []string
	record := func(e string) { events = append(events, e) }
	f.client.event, f.installer.event, f.chooser.event = record, record, record
	f.chooser.asset = 1
	f.pipeline.Progress = func(s Step) {
		switch s.Kind {
		case StepAsset:
			record(fmt.Sprintf("step asset %s %v", s.Asset.Name, s.AssetChoice))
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

	size := len(f.client.content["tool-extended_linux_amd64.tar.gz"])
	got, err := f.pipeline.Run(f.request(github.Asset{Name: "tool_linux_amd64.tar.gz"}, github.Asset{Name: "tool-extended_linux_amd64.tar.gz"}))
	if err != nil {
		t.Fatalf("Run() error: %v", err)
	}
	want := []string{
		"choose asset",
		fmt.Sprintf("step asset tool-extended_linux_amd64.tar.gz %v", Prompted),
		"step downloading tool-extended_linux_amd64.tar.gz",
		"download tool-extended_linux_amd64.tar.gz",
		fmt.Sprintf("step downloaded tool-extended_linux_amd64.tar.gz %d", size),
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
