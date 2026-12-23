package cmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/config"
	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/install"
	"github.com/JakeTRogers/getRelease/v2/internal/lookup"
	"github.com/JakeTRogers/getRelease/v2/internal/lookup/lookuptest"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
)

type fakeReleaseClient struct {
	getLatestRelease func(owner, repo string) (*github.Release, error)
	getReleaseByTag  func(owner, repo, tag string) (*github.Release, error)
	listReleases     func(owner, repo string, limit int) ([]github.Release, error)
	downloadAsset    func(asset github.Asset, destPath string) (int64, error)
}

func (f *fakeReleaseClient) GetLatestRelease(owner, repo string) (*github.Release, error) {
	if f.getLatestRelease == nil {
		return nil, nil
	}
	return f.getLatestRelease(owner, repo)
}

func (f *fakeReleaseClient) GetReleaseByTag(owner, repo, tag string) (*github.Release, error) {
	if f.getReleaseByTag == nil {
		return nil, nil
	}
	return f.getReleaseByTag(owner, repo, tag)
}

func (f *fakeReleaseClient) ListReleases(owner, repo string, limit int) ([]github.Release, error) {
	if f.listReleases == nil {
		return nil, nil
	}
	return f.listReleases(owner, repo, limit)
}

func (f *fakeReleaseClient) DownloadAsset(asset github.Asset, destPath string) (int64, error) {
	if f.downloadAsset == nil {
		return 0, nil
	}
	return f.downloadAsset(asset, destPath)
}

// latestV2Client returns a client on which the latest Release of every
// repository is v2.0.0, with the one Asset tool_linux_amd64. The Release has no
// published date, so it only passes with the Cooldown disabled.
func latestV2Client(t *testing.T) *fakeReleaseClient {
	return &fakeReleaseClient{
		getLatestRelease: func(_, _ string) (*github.Release, error) {
			return &github.Release{TagName: "v2.0.0", Assets: []github.Asset{{Name: "tool_linux_amd64"}}}, nil
		},
		downloadAsset: func(_ github.Asset, destPath string) (int64, error) {
			return writeDownloadedBinary(t, destPath), nil
		},
	}
}

// TestMain keeps the tests away from the config and History of whoever runs
// them. Until a test calls useTestCommandDeps, opening the config or finding
// the History file panics. An error could go unnoticed: list and completion go
// on without a History they cannot open, and a test that expects a command to
// fail could take it for that failure.
func TestMain(m *testing.M) {
	openConfig = func() (*config.Store, error) {
		panic("this test would open the real config: call useTestCommandDeps first")
	}
	historyFilePath = func() (string, error) {
		panic("this test would use the real History file: call useTestCommandDeps first")
	}
	m.Run()
}

// useTestCommandDeps swaps the seams of deps.go for the test: prompts that
// take their default, client as the GitHub client when it is not nil, a config
// file of the test's own with no environment over it, a History file of the
// test's own, no sudo on PATH, an empty PATH to look Binaries up on, glibc for
// the C library, no Rosetta 2, and no stream that is a terminal. Neither file
// is there yet, as on a new machine. Use useTestSudo for a test that is to have
// a sudo, usePath for one that is to have directories on PATH, and
// useTerminals for one that is to have terminals. A test on a system with musl
// sets systemLibc, and one on a Mac with Rosetta 2 sets systemRosetta.
func useTestCommandDeps(t *testing.T, client releaseClient) {
	t.Helper()

	oldClient := newGitHubClient
	oldSelect := selectItems
	oldConfirm := confirmAction
	oldSudo := systemSudo
	oldPath := systemPath
	oldLibc := systemLibc
	oldRosetta := systemRosetta
	oldConfig := openConfig
	oldHistory := historyFilePath
	oldTerminal := isTerminal

	if client != nil {
		newGitHubClient = func(string, string, func(github.Wait)) (releaseClient, error) {
			return client, nil
		}
	}
	selectItems = func(_ []string, _ string) (int, error) {
		return 0, nil
	}
	confirmAction = func(_ string, defaultYes bool) (bool, error) {
		return defaultYes, nil
	}
	useSudo(install.Sudo{
		GOOS:     "linux",
		LookPath: func(file string) (string, error) { return "", &exec.Error{Name: file, Err: exec.ErrNotFound} },
		Exec: func(argv ...string) error {
			t.Errorf("ran %q, want no sudo", argv)
			return errors.New("no sudo in tests")
		},
	})
	usePath()
	systemLibc = func() platform.Libc { return platform.Glibc }
	systemRosetta = func() bool { return false }
	isTerminal = func(io.Writer) bool { return false }
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	openConfig = func() (*config.Store, error) {
		return config.Open(configPath, func(string) (string, bool) { return "", false })
	}
	historyPath := filepath.Join(t.TempDir(), "getRelease", "history.json")
	historyFilePath = func() (string, error) { return historyPath, nil }

	t.Cleanup(func() {
		newGitHubClient = oldClient
		selectItems = oldSelect
		confirmAction = oldConfirm
		systemSudo = oldSudo
		systemPath = oldPath
		systemLibc = oldLibc
		systemRosetta = oldRosetta
		openConfig = oldConfig
		historyFilePath = oldHistory
		isTerminal = oldTerminal
	})
}

// useSudo makes sudo the one that the commands under test install and delete
// with, in place of the system's.
func useSudo(sudo install.Sudo) {
	systemSudo = func() install.Sudo { return sudo }
}

// usePath has the commands under test look Binaries up in dirs, first to last,
// in place of the directories on the real PATH. Call it after
// useTestCommandDeps, and after setTestConfig, which puts the Install directory
// on PATH.
func usePath(dirs ...string) {
	systemPath = func() lookup.Path { return lookuptest.Path(dirs...) }
}

// useTerminals has the commands under test take streams, and no others, for
// terminals, in an environment that says nothing against color. Call it after
// useTestCommandDeps.
func useTerminals(t *testing.T, streams ...io.Writer) {
	t.Helper()

	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	isTerminal = func(w io.Writer) bool { return slices.Contains(streams, w) }
}

// startLog has cmd set up the log as it does before it runs, and restores the
// log when the test ends.
func startLog(t *testing.T, cmd *cobra.Command) {
	t.Helper()

	oldLogger := slog.Default()
	t.Cleanup(func() { slog.SetDefault(oldLogger) })
	if err := initConfig(cmd); err != nil {
		t.Fatalf("initConfig() error: %v", err)
	}
}

// The notes on a Binary named tool that another file Shadows and on the Install
// directory not being on PATH, with the placeholders of lookupDirs.
const (
	shadowedNote  = "⚠️ Note: tool on your PATH is {{OTHER}}/tool, not {{BIN}}/tool\n"
	notOnPathNote = "⚠️ Note: {{BIN}} is not on your PATH; add it to run what is installed there by name\n"
)

// foundJSON is the part of a command's JSON that a lookup on PATH fills in.
type foundJSON struct {
	Shadowed  []map[string]string `json:"shadowed"`
	NotOnPath []string            `json:"notOnPath"`
}

// lookupDirs holds the directories of a test of what typing a Binary's name
// runs, under the placeholders the test's table has for them: {{BIN}} is where
// the command puts Binaries, and {{OTHER}} holds another file named tool.
type lookupDirs map[string]string

// usePath has the command under test look Binaries up in the directories that
// placeholders stand for, first to last.
func (d lookupDirs) usePath(placeholders ...string) {
	dirs := make([]string, len(placeholders))
	for i, placeholder := range placeholders {
		dirs[i] = d[placeholder]
	}
	usePath(dirs...)
}

// assertReport checks what a command that wrote stdout and stderr said about
// its Binaries: wantStderr is all of stderr, and no note is on stdout. wantJSON
// is what stdout holds as JSON, as a foundJSON or a slice of them, or nil when
// stdout is text.
func (d lookupDirs) assertReport(t *testing.T, stdout, stderr, wantStderr string, wantJSON any) {
	t.Helper()

	for placeholder, dir := range d {
		stdout = strings.ReplaceAll(stdout, dir, placeholder)
		stderr = strings.ReplaceAll(stderr, dir, placeholder)
	}
	if stderr != wantStderr {
		t.Errorf("stderr =\n%s\nwant\n%s", stderr, wantStderr)
	}
	if strings.Contains(stdout, "Note:") {
		t.Errorf("stdout =\n%s\nwant no note", stdout)
	}
	if wantJSON == nil {
		return
	}
	got := reflect.New(reflect.TypeOf(wantJSON))
	if err := json.Unmarshal([]byte(stdout), got.Interface()); err != nil {
		t.Fatalf("stdout is not the JSON wanted: %v\n%s", err, stdout)
	}
	if found := got.Elem().Interface(); !reflect.DeepEqual(found, wantJSON) {
		t.Errorf("JSON found %+v, want %+v", found, wantJSON)
	}
}

// useTestSudo puts a sudo on PATH for the commands under test, after
// useTestCommandDeps. It runs nothing: it copies the file that
// `sudo install -m 755 <source> <target>` would, or deletes the one that
// `sudo rm [-f] <target>` would, in a directory the test took permissions from.
// It returns the commands it was asked to run.
func useTestSudo(t *testing.T) *[]string {
	t.Helper()

	ran := &[]string{}
	useSudo(install.Sudo{
		GOOS:     "linux",
		LookPath: func(file string) (string, error) { return "/usr/bin/" + file, nil },
		Exec: func(argv ...string) error {
			*ran = append(*ran, strings.Join(argv, " "))
			source, target := argv[len(argv)-2], argv[len(argv)-1]
			change := func() error { return (&install.CopyInstaller{}).Install(source, target) }
			if argv[1] == "rm" {
				change = func() error {
					err := os.Remove(target)
					if !errors.Is(err, fs.ErrNotExist) {
						return err
					}
					if source == "-f" {
						return nil
					}
					// All getRelease learns from a command is its exit
					// status and output.
					return errors.New("exit status 1 (output: rm: No such file or directory)")
				}
			}
			dir := filepath.Dir(target)
			before, err := os.Stat(dir)
			if err != nil {
				return err
			}
			if err := os.Chmod(dir, 0o755); err != nil {
				return err
			}
			return errors.Join(change(), os.Chmod(dir, before.Mode().Perm()))
		},
	})
	return ran
}

// useWindowsSudo has the commands under test take the system for Windows, with
// a sudo on PATH that they must not run.
func useWindowsSudo(t *testing.T) {
	t.Helper()

	useSudo(install.Sudo{
		GOOS:     "windows",
		LookPath: func(file string) (string, error) { return file, nil },
		Exec: func(argv ...string) error {
			t.Errorf("ran %q, want no sudo on Windows", argv)
			return errors.New("no sudo on Windows")
		},
	})
}

// makeReadOnly keeps the user from changing what is in dir until the test
// ends. It skips the test where file modes do not hold the user back.
func makeReadOnly(t *testing.T, dir string) {
	t.Helper()

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file modes do not hold the user back")
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Error(err)
		}
	})
}

// testConfigStore opens the config the commands under test read.
func testConfigStore(t *testing.T) *config.Store {
	t.Helper()

	store, err := openConfig()
	if err != nil {
		t.Fatalf("open config: %v", err)
	}
	return store
}

// setConfig sets a config key for the commands under test, as `config set`
// would.
func setConfig(t *testing.T, key, value string) {
	t.Helper()

	if _, err := testConfigStore(t).Set(key, value); err != nil {
		t.Fatalf("set config: %v", err)
	}
}

// writeConfigFile makes content the config file of the commands under test.
// It is for a file setConfig cannot produce: one holding a value `config set`
// rejects, or one that cannot be parsed.
func writeConfigFile(t *testing.T, content string) {
	t.Helper()

	if err := os.WriteFile(testConfigStore(t).Path(), []byte(content), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}
}

// loadTestConfig returns the effective config the commands under test read.
func loadTestConfig(t *testing.T) *config.Config {
	t.Helper()

	cfg, err := testConfigStore(t).Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	return cfg
}

// configFileContents returns what the config file of the commands under test
// holds, or nothing when there is no file.
func configFileContents(t *testing.T) string {
	t.Helper()

	data, err := os.ReadFile(testConfigStore(t).Path())
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatalf("read config file: %v", err)
	}
	return string(data)
}

// setTestConfig has the commands under test download into downloadDir and
// install into installDir, which it also puts on PATH.
func setTestConfig(t *testing.T, downloadDir, installDir string) {
	t.Helper()

	usePath(installDir)
	setConfig(t, "downloadDir", downloadDir)
	setConfig(t, "installDir", installDir)
	setConfig(t, "installCommand", "")
	setConfig(t, "autoExtract", "false")
	// Fixture releases have zero PublishedAt, which the cooldown treats as
	// ineligible; cooldown tests opt back in explicitly.
	setConfig(t, "cooldown", "0")
	setConfig(t, "assetPreferences.os", "linux")
	setConfig(t, "assetPreferences.arch", "amd64")
	setConfig(t, "assetPreferences.formats", "tar.gz,zip")
	setConfig(t, "assetPreferences.excludePatterns", "")
}

func writeDownloadedBinary(t *testing.T, destPath string) int64 {
	t.Helper()

	data := []byte("#!/bin/sh\necho test\n")
	if err := os.WriteFile(destPath, data, 0o755); err != nil {
		t.Fatalf("write downloaded binary: %v", err)
	}
	return int64(len(data))
}

// writeDownloadedArchive writes a .tar.gz to destPath that holds an executable
// script at each of paths, and returns its size.
func writeDownloadedArchive(t *testing.T, destPath string, paths ...string) int64 {
	t.Helper()

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	script := []byte("#!/bin/sh\necho test\n")
	for _, path := range paths {
		if err := tw.WriteHeader(&tar.Header{Name: path, Mode: 0o755, Size: int64(len(script))}); err != nil {
			t.Fatalf("write archive header: %v", err)
		}
		if _, err := tw.Write(script); err != nil {
			t.Fatalf("write archive entry: %v", err)
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatalf("close archive: %v", err)
	}
	if err := os.WriteFile(destPath, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write downloaded archive: %v", err)
	}
	return int64(buf.Len())
}

func historyPathForTest(t *testing.T) string {
	t.Helper()

	path, err := historyFilePath()
	if err != nil {
		t.Fatalf("history file path: %v", err)
	}
	return path
}

// writeHistoryRecords writes records to the History file exactly as given,
// IDs and timestamps included, and returns its path.
func writeHistoryRecords(t *testing.T, records []history.Package) string {
	t.Helper()

	path := historyPathForTest(t)
	writeHistoryFile(t, path, records)
	return path
}

func writeHistoryFile(t *testing.T, path string, records []history.Package) {
	t.Helper()

	if records == nil {
		records = []history.Package{}
	}
	data, err := json.Marshal(map[string]any{"version": 1, "records": records})
	if err != nil {
		t.Fatalf("marshal history: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create history dir: %v", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write history: %v", err)
	}
}

// writeUnreadableHistory puts a History file in place that cannot be read, and
// returns what it holds.
func writeUnreadableHistory(t *testing.T) []byte {
	t.Helper()

	path, corrupt := historyPathForTest(t), []byte("{not json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create history dir: %v", err)
	}
	if err := os.WriteFile(path, corrupt, 0o644); err != nil {
		t.Fatalf("write history: %v", err)
	}
	return corrupt
}

func loadHistoryRecords(t *testing.T) []history.Package {
	t.Helper()

	h, err := history.Open(historyPathForTest(t))
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	return h.Packages()
}

func newHistoryRecord(id, owner, repo, tag, binaryName, installedAs, installPath string) history.Package {
	return history.Package{
		ID:          id,
		Owner:       owner,
		Repo:        repo,
		Tag:         tag,
		Asset:       history.AssetInfo{Name: binaryName, URL: "https://example.invalid/download"},
		Binaries:    []history.Binary{{Name: binaryName, InstalledAs: installedAs, InstallPath: installPath}},
		OS:          "linux",
		Arch:        "amd64",
		InstalledAt: time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC),
	}
}

func writeExecutableFile(t *testing.T, path string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create executable dir: %v", err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write executable file: %v", err)
	}
}

// setCommandFlag sets a flag on a shared command and restores its default when
// the test ends, so package-level commands do not leak state between tests.
func setCommandFlag(t *testing.T, cmd *cobra.Command, name, value string) {
	t.Helper()
	flag := cmd.Flags().Lookup(name)
	if flag == nil {
		t.Fatalf("%s has no flag %q", cmd.CommandPath(), name)
	}
	if err := flag.Value.Set(value); err != nil {
		t.Fatalf("set %s: %v", name, err)
	}
	t.Cleanup(func() {
		if err := flag.Value.Set(flag.DefValue); err != nil {
			t.Errorf("reset %s: %v", name, err)
		}
		flag.Changed = false
	})
}
