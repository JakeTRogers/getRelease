package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/resolve"
)

// noEnv is an environment with no variables set.
func noEnv(string) (string, bool) { return "", false }

// env returns an environment holding vars.
func env(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		value, ok := vars[name]
		return value, ok
	}
}

// openStore opens a Store on a config file in a temporary directory, holding
// content unless that is empty, under the environment vars.
func openStore(t *testing.T, content string, vars map[string]string) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "getRelease", "config.yaml")
	if content != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := Open(path, env(vars))
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	return store
}

// load returns the effective config of store.
func load(t *testing.T, store *Store) *Config {
	t.Helper()
	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	return cfg
}

func TestLoadWithoutAFileGivesTheDefaults(t *testing.T) {
	t.Parallel()
	store, err := Open(filepath.Join(t.TempDir(), "missing", "config.yaml"), noEnv)
	if err != nil {
		t.Fatalf("Open() error: %v (a missing config file is not an error)", err)
	}

	cfg := load(t, store)

	if got, want := InstallCommand.In(cfg), "sudo install -m 755 {source} {target}"; got != want {
		t.Errorf("installCommand = %q, want %q", got, want)
	}
	if got := Cooldown.In(cfg); got != 10 {
		t.Errorf("cooldown = %d, want 10", got)
	}
	if !AutoExtract.In(cfg) {
		t.Error("autoExtract = false, want true")
	}
	if KeepDownloads.In(cfg) {
		t.Error("keepDownloads = true, want false")
	}
	if got := Token.In(cfg); got != "" {
		t.Errorf("token = %q, want it empty", got)
	}
	if got := TrustedOwners.In(cfg); got == nil || len(got) != 0 {
		t.Errorf("trustedOwners = %#v, want an empty list", got)
	}
	if got, want := Formats.In(cfg), []string{"tar.gz", "zip"}; !slices.Equal(got, want) {
		t.Errorf("assetPreferences.formats = %v, want %v", got, want)
	}
	if got, want := ExcludePatterns.In(cfg), []string{"*.deb", "*.rpm", "*.apk", "*.msi", "*.pkg", "*.pkg.tar.zst"}; !slices.Equal(got, want) {
		t.Errorf("assetPreferences.excludePatterns = %v, want %v", got, want)
	}
	if got := OS.In(cfg) + Arch.In(cfg); got != "" {
		t.Errorf("assetPreferences.os and .arch = %q, want both empty", got)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := DownloadDir.In(cfg), filepath.Join(home, "install"); got != want {
		t.Errorf("downloadDir = %q, want %q", got, want)
	}
	if got := InstallDir.In(cfg); got != DefaultInstallDir() {
		t.Errorf("installDir = %q, want %q", got, DefaultInstallDir())
	}
}

func TestLoadReadsTheConfigFile(t *testing.T) {
	t.Parallel()
	// Older versions wrote every key lowercased; scalars may be quoted, and
	// a list may be written as one comma-separated string.
	store := openStore(t, `installCommand: ""
installdir: /opt/bin
cooldown: "3"
autoExtract: false
token:
trustedOwners: [cli, 42]
assetpreferences:
  formats: zip, tar.xz
`, nil)

	cfg := load(t, store)

	if got := InstallCommand.In(cfg); got != "" {
		t.Errorf("installCommand = %q, want the empty value the file sets", got)
	}
	if got := InstallDir.In(cfg); got != "/opt/bin" {
		t.Errorf("installDir = %q, want /opt/bin", got)
	}
	if got := Cooldown.In(cfg); got != 3 {
		t.Errorf("cooldown = %d, want 3", got)
	}
	if AutoExtract.In(cfg) {
		t.Error("autoExtract = true, want false")
	}
	if got := Token.In(cfg); got != "" {
		t.Errorf("token = %q, want the default for a key the file leaves without a value", got)
	}
	if got, want := TrustedOwners.In(cfg), []resolve.TrustedOwner{{Host: "github.com", Owner: "cli"}, {Host: "github.com", Owner: "42"}}; !slices.Equal(got, want) {
		t.Errorf("trustedOwners = %v, want %v", got, want)
	}
	if got, want := Formats.In(cfg), []string{"zip", "tar.xz"}; !slices.Equal(got, want) {
		t.Errorf("assetPreferences.formats = %v, want %v", got, want)
	}
	if KeepDownloads.In(cfg) {
		t.Error("keepDownloads = true, want the default for a key the file does not name")
	}
}

func TestLoadPrefersTheEnvironmentToTheFile(t *testing.T) {
	t.Parallel()
	store := openStore(t, "installDir: /from/file\ncooldown: 3\nkeepDownloads: true\ndownloadDir: /downloads\n", map[string]string{
		"GETRELEASE_INSTALLDIR":               "/from/env",
		"GETRELEASE_COOLDOWN":                 "7",
		"GETRELEASE_AUTOEXTRACT":              "false",
		"GETRELEASE_ASSETPREFERENCES_FORMATS": `["tar.xz","zip"]`,
		"GETRELEASE_TRUSTEDOWNERS":            "cli, acme.ghe.com/acme",
		"GETRELEASE_TOKEN":                    "env-secret",
		"GETRELEASE_ASSETPREFERENCES_ARCH":    "arm64",
		// An empty variable is one that is not set.
		"GETRELEASE_KEEPDOWNLOADS": "",
	})

	cfg := load(t, store)

	if got := InstallDir.In(cfg); got != "/from/env" {
		t.Errorf("installDir = %q, want /from/env", got)
	}
	if got := Cooldown.In(cfg); got != 7 {
		t.Errorf("cooldown = %d, want 7", got)
	}
	if AutoExtract.In(cfg) {
		t.Error("autoExtract = true, want false")
	}
	if got, want := Formats.In(cfg), []string{"tar.xz", "zip"}; !slices.Equal(got, want) {
		t.Errorf("assetPreferences.formats = %v, want %v", got, want)
	}
	if got, want := TrustedOwners.In(cfg), []resolve.TrustedOwner{{Host: "github.com", Owner: "cli"}, {Host: "acme.ghe.com", Owner: "acme"}}; !slices.Equal(got, want) {
		t.Errorf("trustedOwners = %v, want %v", got, want)
	}
	if got := Token.In(cfg); got != "env-secret" {
		t.Errorf("token = %q, want env-secret", got)
	}
	if got := Arch.In(cfg); got != "arm64" {
		t.Errorf("assetPreferences.arch = %q, want arm64", got)
	}
	if !KeepDownloads.In(cfg) {
		t.Error("keepDownloads = false, want the file's value under an empty variable")
	}
	if got := DownloadDir.In(cfg); got != "/downloads" {
		t.Errorf("downloadDir = %q, want the file's value with no variable set", got)
	}
}

func TestLoadRejectsAnEnvironmentValueOfTheWrongType(t *testing.T) {
	t.Parallel()
	store := openStore(t, "", map[string]string{"GETRELEASE_COOLDOWN": "soon"})

	_, err := store.Load()

	if want := `GETRELEASE_COOLDOWN: "soon" is not a whole number`; err == nil || err.Error() != want {
		t.Fatalf("Load() error = %v, want %q", err, want)
	}
}

// fileContents returns what the config file of store holds, or nothing when
// there is no file.
func fileContents(t *testing.T, store *Store) string {
	t.Helper()
	data, err := os.ReadFile(store.Path())
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatalf("reading config file: %v", err)
	}
	return string(data)
}

func TestSetParsesTheValueByTheTypeOfItsKey(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		key, raw  string
		wantKey   string
		wantValue any
		wantFile  string
	}{
		"bool": {
			key: "autoExtract", raw: "false",
			wantKey: "autoExtract", wantValue: false, wantFile: "autoExtract: false\n",
		},
		"int, with the key in capitals": {
			key: "COOLDOWN", raw: "5",
			wantKey: "cooldown", wantValue: 5, wantFile: "cooldown: 5\n",
		},
		"empty text": {
			key: "installcommand", raw: "",
			wantKey: "installCommand", wantValue: "", wantFile: "installCommand: \"\"\n",
		},
		"list of one entry": {
			key: "assetPreferences.formats", raw: "zip",
			wantKey: "assetPreferences.formats", wantValue: []string{"zip"}, wantFile: "assetPreferences:\n    formats:\n        - zip\n",
		},
		"list separated by commas": {
			key: "assetpreferences.EXCLUDEPATTERNS", raw: "*.deb, *.rpm",
			wantKey: "assetPreferences.excludePatterns", wantValue: []string{"*.deb", "*.rpm"},
			wantFile: "assetPreferences:\n    excludePatterns:\n        - '*.deb'\n        - '*.rpm'\n",
		},
		"list as JSON": {
			key: "trustedOwners", raw: `["cli","acme.ghe.com/acme"]`,
			wantKey: "trustedOwners", wantValue: []string{"cli", "acme.ghe.com/acme"},
			wantFile: "trustedOwners:\n    - cli\n    - acme.ghe.com/acme\n",
		},
		"empty list": {
			key: "assetPreferences.excludePatterns", raw: "",
			wantKey: "assetPreferences.excludePatterns", wantValue: []string{},
			wantFile: "assetPreferences:\n    excludePatterns: []\n",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Neither a default nor a value from the environment is written.
			store := openStore(t, "", map[string]string{"GETRELEASE_TOKEN": "env-secret", "GETRELEASE_INSTALLDIR": "/from/env"})

			change, err := store.Set(tt.key, tt.raw)
			if err != nil {
				t.Fatalf("Set() error: %v", err)
			}

			if change.Key != tt.wantKey || !reflect.DeepEqual(change.Value, tt.wantValue) {
				t.Errorf("Set() = %q, %#v, want %q, %#v", change.Key, change.Value, tt.wantKey, tt.wantValue)
			}
			if got := fileContents(t, store); got != tt.wantFile {
				t.Errorf("config file = %q, want %q", got, tt.wantFile)
			}
		})
	}
}

func TestSetUpdatesTheFileAndTheEffectiveValue(t *testing.T) {
	t.Parallel()
	// Older versions wrote every key lowercased.
	store := openStore(t, "downloadDir: /downloads\ninstalldir: /old\nassetpreferences:\n  os: linux\n", nil)

	if _, err := store.Set("installDir", "/new"); err != nil {
		t.Fatalf("Set() error: %v", err)
	}
	if _, err := store.Set("assetPreferences.arch", "arm64"); err != nil {
		t.Fatalf("Set() error: %v", err)
	}

	cfg := load(t, store)
	if got := InstallDir.In(cfg) + " " + Arch.In(cfg) + " " + OS.In(cfg) + " " + DownloadDir.In(cfg); got != "/new arm64 linux /downloads" {
		t.Errorf("effective installDir, arch, os and downloadDir = %q, want %q", got, "/new arm64 linux /downloads")
	}
	want := "assetPreferences:\n    arch: arm64\n    os: linux\ndownloadDir: /downloads\ninstallDir: /new\n"
	if got := fileContents(t, store); got != want {
		t.Errorf("config file = %q, want %q", got, want)
	}
	reopened, err := Open(store.Path(), noEnv)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	if got := InstallDir.In(load(t, reopened)); got != "/new" {
		t.Errorf("installDir after reopening = %q, want /new", got)
	}
}

func TestSetWritesAFileOnlyItsOwnerCanRead(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("file modes are not enforced on Windows")
	}
	store := openStore(t, "", nil)

	if _, err := store.Set("token", "super-secret"); err != nil {
		t.Fatalf("Set() error: %v", err)
	}

	info, err := os.Stat(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("config file mode = %o, want 600", perm)
	}
	entries, err := os.ReadDir(filepath.Dir(store.Path()))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("config directory holds %d entries, want only the config file and no temporary file", len(entries))
	}
}

func TestSetLeavesAFileItCannotParseAsItIs(t *testing.T) {
	t.Parallel()
	store := openStore(t, "cooldown: 3\n", nil)
	// The file is edited into something that is not YAML after it was opened.
	const edited = "cooldown: [unclosed\n"
	if err := os.WriteFile(store.Path(), []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := store.Set("cooldown", "5")

	if err == nil || !strings.Contains(err.Error(), "parsing config file") {
		t.Fatalf("Set() error = %v, want it to say the config file cannot be parsed", err)
	}
	if got := fileContents(t, store); got != edited {
		t.Errorf("config file = %q, want it left as %q", got, edited)
	}
}

func TestSetRejectsWhatItCannotStore(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		key, raw string
		wantErr  string
	}{
		"unknown key":      {key: "unknown.key", raw: "value", wantErr: "unknown config key: unknown.key"},
		"a group of keys":  {key: "assetPreferences", raw: "value", wantErr: "unknown config key: assetPreferences"},
		"text for an int":  {key: "cooldown", raw: "abc", wantErr: `setting cooldown: "abc" is not a whole number`},
		"text for a bool":  {key: "autoExtract", raw: "maybe", wantErr: `setting autoExtract: "maybe" is not true or false`},
		"a malformed list": {key: "trustedOwners", raw: `["cli",`, wantErr: "setting trustedOwners: parsing list: "},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := openStore(t, "", nil)

			_, err := store.Set(tt.key, tt.raw)

			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Set() error = %v, want %q", err, tt.wantErr)
			}
			if got := fileContents(t, store); got != "" {
				t.Errorf("config file = %q, want it left unwritten", got)
			}
		})
	}
}

func TestSetAppliesTheRuleOfItsKey(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		key, raw       string
		wantValue      any
		wantNormalized bool
		wantFile       string
		wantErr        string
	}{
		"an alias of an OS is stored under Go's name": {
			key: "assetPreferences.os", raw: "macOS",
			wantValue: "darwin", wantNormalized: true, wantFile: "assetPreferences:\n    os: darwin\n",
		},
		"an alias of an architecture is stored under Go's name": {
			key: "assetPreferences.arch", raw: "x86_64",
			wantValue: "amd64", wantNormalized: true, wantFile: "assetPreferences:\n    arch: amd64\n",
		},
		"Go's name of an architecture is stored as it is": {
			key: "assetPreferences.arch", raw: "arm64",
			wantValue: "arm64", wantFile: "assetPreferences:\n    arch: arm64\n",
		},
		"no OS stays no OS": {
			key: "assetPreferences.os", raw: "",
			wantValue: "", wantFile: "assetPreferences:\n    os: \"\"\n",
		},
		"a directory under home is stored as typed": {
			key: "downloadDir", raw: "~/downloads",
			wantValue: "~/downloads", wantFile: "downloadDir: ~/downloads\n",
		},
		"a Cooldown of no days": {
			key: "cooldown", raw: "0",
			wantValue: 0, wantFile: "cooldown: 0\n",
		},
		"a negative Cooldown": {
			key: "cooldown", raw: "-1",
			wantErr: "setting cooldown: must be 0 or more",
		},
		"a Trusted owner with too many segments": {
			key: "trustedOwners", raw: "cli,a/b/c",
			wantErr: `setting trustedOwners: invalid trustedOwners entry "a/b/c": want owner or host/owner`,
		},
		"a Trusted owner on an unsupported Host": {
			key: "trustedOwners", raw: "example.com/owner",
			wantErr: `setting trustedOwners: invalid trustedOwners entry "example.com/owner": unsupported GitHub host`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := openStore(t, "", nil)

			change, err := store.Set(tt.key, tt.raw)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Set() error = %v, want %q", err, tt.wantErr)
				}
				if got := fileContents(t, store); got != "" {
					t.Errorf("config file = %q, want it left unwritten", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Set() error: %v", err)
			}
			if !reflect.DeepEqual(change.Value, tt.wantValue) || change.Normalized != tt.wantNormalized {
				t.Errorf("Set() = %#v, normalized %v, want %#v, normalized %v", change.Value, change.Normalized, tt.wantValue, tt.wantNormalized)
			}
			if got := fileContents(t, store); got != tt.wantFile {
				t.Errorf("config file = %q, want %q", got, tt.wantFile)
			}
		})
	}
}

func TestLoadNormalisesAValueWhereverItComesFrom(t *testing.T) {
	t.Parallel()
	store := openStore(t, "downloadDir: ~/downloads\nassetPreferences:\n  os: macOS\n", map[string]string{
		"GETRELEASE_INSTALLDIR":            "~/bin/",
		"GETRELEASE_ASSETPREFERENCES_ARCH": "x86_64",
	})
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}

	cfg := load(t, store)

	if got := OS.In(cfg); got != "darwin" {
		t.Errorf("assetPreferences.os = %q, want darwin for macOS in the file", got)
	}
	if got := Arch.In(cfg); got != "amd64" {
		t.Errorf("assetPreferences.arch = %q, want amd64 for x86_64 in the environment", got)
	}
	if got, want := DownloadDir.In(cfg), filepath.Join(home, "downloads"); got != want {
		t.Errorf("downloadDir = %q, want %q", got, want)
	}
	if got, want := InstallDir.In(cfg), filepath.Join(home, "bin"); got != want {
		t.Errorf("installDir = %q, want %q", got, want)
	}
	if len(cfg.Warnings) != 0 {
		t.Errorf("warnings = %q, want none", cfg.Warnings)
	}
}

func TestLoadIgnoresAMalformedTrustedOwnerWithAWarning(t *testing.T) {
	t.Parallel()
	wantOwners := []resolve.TrustedOwner{{Host: "github.com", Owner: "cli"}, {Host: "acme.ghe.com", Owner: "acme"}}
	wantShown := []string{"cli", "ACME.ghe.com/acme"}
	wantWarnings := []string{
		`ignoring invalid trustedOwners entry "a/b/c": want owner or host/owner`,
		`ignoring invalid trustedOwners entry "/owner": empty host`,
	}
	stores := map[string]*Store{
		"in the file":        openStore(t, "trustedOwners: [cli, a/b/c, ACME.ghe.com/acme, /owner]\n", nil),
		"in the environment": openStore(t, "", map[string]string{"GETRELEASE_TRUSTEDOWNERS": "cli,a/b/c,ACME.ghe.com/acme,/owner"}),
	}
	for name, store := range stores {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cfg := load(t, store)

			if got := TrustedOwners.In(cfg); !slices.Equal(got, wantOwners) {
				t.Errorf("trustedOwners = %v, want %v", got, wantOwners)
			}
			// What is shown is the entries as they were written, without
			// the ones that were ignored.
			if got, err := cfg.Get("trustedOwners"); err != nil || !reflect.DeepEqual(got, wantShown) {
				t.Errorf("Get(trustedOwners) = %#v, %v; want %#v", got, err, wantShown)
			}
			if !slices.Equal(cfg.Warnings, wantWarnings) {
				t.Errorf("warnings = %q, want %q", cfg.Warnings, wantWarnings)
			}
		})
	}
}

func TestShowGivesEveryKeyByName(t *testing.T) {
	t.Parallel()
	store := openStore(t, "downloadDir: /downloads\ninstallDir: /bin\ntrustedOwners: [acme]\nassetPreferences:\n  os: macos\n", nil)

	got := load(t, store).Show()

	want := map[string]any{
		"downloadDir":    "/downloads",
		"installDir":     "/bin",
		"installCommand": "sudo install -m 755 {source} {target}",
		"autoExtract":    true,
		"keepDownloads":  false,
		"token":          "",
		"cooldown":       10,
		"trustedOwners":  []string{"acme"},
		"assetPreferences": map[string]any{
			"os":              "darwin",
			"arch":            "",
			"formats":         []string{"tar.gz", "zip"},
			"excludePatterns": []string{"*.deb", "*.rpm", "*.apk", "*.msi", "*.pkg", "*.pkg.tar.zst"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Show() = %#v\nwant %#v", got, want)
	}
}

func TestGetGivesAKeyOrAGroupInAnyCase(t *testing.T) {
	t.Parallel()
	cfg := load(t, openStore(t, "cooldown: 3\n", map[string]string{"GETRELEASE_ASSETPREFERENCES_ARCH": "aarch64"}))
	tests := map[string]struct {
		want    any
		wantErr string
	}{
		"cooldown":                 {want: 3},
		"AutoExtract":              {want: true},
		"ASSETPREFERENCES.FORMATS": {want: []string{"tar.gz", "zip"}},
		"assetpreferences": {want: map[string]any{
			"os":              "",
			"arch":            "arm64",
			"formats":         []string{"tar.gz", "zip"},
			"excludePatterns": []string{"*.deb", "*.rpm", "*.apk", "*.msi", "*.pkg", "*.pkg.tar.zst"},
		}},
		"unknown.key":         {wantErr: "unknown config key: unknown.key"},
		"asset":               {wantErr: "unknown config key: asset"},
		"assetPreferences.":   {wantErr: "unknown config key: assetPreferences."},
		"assetPreferences.os": {want: ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := cfg.Get(name)

			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("Get() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Get() error: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Get() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestASecretIsRedactedWhereverItIsGivenOut(t *testing.T) {
	t.Parallel()
	// The key is typed in each of the cases a user might type it in.
	for _, typed := range []string{"token", "TOKEN", "Token"} {
		t.Run(typed, func(t *testing.T) {
			t.Parallel()
			store := openStore(t, "", nil)

			change, err := store.Set(typed, "super-secret")
			if err != nil {
				t.Fatalf("Set() error: %v", err)
			}
			if change.Key != "token" || change.Value != Redacted {
				t.Errorf("Set() = %q, %#v, want token, %q", change.Key, change.Value, Redacted)
			}

			cfg := load(t, store)
			if got, err := cfg.Get(typed); err != nil || got != Redacted {
				t.Errorf("Get() = %#v, %v, want %q", got, err, Redacted)
			}
			if got := cfg.Show()["token"]; got != Redacted {
				t.Errorf("Show() gives token as %#v, want %q", got, Redacted)
			}
			// Only what is given out is redacted: the token itself is stored
			// and read as it was set.
			if got := Token.In(cfg); got != "super-secret" {
				t.Errorf("token = %q, want super-secret", got)
			}
			if got, want := fileContents(t, store), "token: super-secret\n"; got != want {
				t.Errorf("config file = %q, want %q", got, want)
			}
		})
	}
}

func TestASecretFromTheEnvironmentIsRedacted(t *testing.T) {
	t.Parallel()
	cfg := load(t, openStore(t, "", map[string]string{"GETRELEASE_TOKEN": "env-secret"}))

	if got, err := cfg.Get("token"); err != nil || got != Redacted {
		t.Errorf("Get() = %#v, %v, want %q", got, err, Redacted)
	}
	if got := cfg.Show()["token"]; got != Redacted {
		t.Errorf("Show() gives token as %#v, want %q", got, Redacted)
	}
}

func TestASecretThatIsNotSetIsShownEmpty(t *testing.T) {
	t.Parallel()
	store := openStore(t, "token: old-secret\n", nil)

	change, err := store.Set("token", "")
	if err != nil {
		t.Fatalf("Set() error: %v", err)
	}

	if change.Value != "" {
		t.Errorf("Set() = %#v, want the empty value", change.Value)
	}
	if got, err := load(t, store).Get("token"); err != nil || got != "" {
		t.Errorf("Get() = %#v, %v, want the empty value", got, err)
	}
}

func TestResetTakesAKeyOrAGroupOutOfTheFile(t *testing.T) {
	t.Parallel()
	const content = "assetPreferences:\n    arch: arm64\n    os: linux\ncooldown: 3\ninstalldir: /opt/bin\n"
	tests := map[string]struct {
		name     string
		wantName string
		wantFile string
		wantErr  string
	}{
		"a key, typed in capitals": {
			name: "COOLDOWN", wantName: "cooldown",
			wantFile: "assetPreferences:\n    arch: arm64\n    os: linux\ninstalldir: /opt/bin\n",
		},
		"a key the file spells in another case": {
			name: "installDir", wantName: "installDir",
			wantFile: "assetPreferences:\n    arch: arm64\n    os: linux\ncooldown: 3\n",
		},
		"a key of a group": {
			name: "assetPreferences.os", wantName: "assetPreferences.os",
			wantFile: "assetPreferences:\n    arch: arm64\ncooldown: 3\ninstalldir: /opt/bin\n",
		},
		"a group": {
			name: "assetpreferences", wantName: "assetPreferences",
			wantFile: "cooldown: 3\ninstalldir: /opt/bin\n",
		},
		"a key the file does not set": {
			name: "token", wantName: "token",
			wantFile: content,
		},
		"an unknown key": {
			name: "unknown.key", wantErr: "unknown config key: unknown.key",
			wantFile: content,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := openStore(t, content, nil)

			got, err := store.Reset(tt.name)

			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("Reset() error = %v, want %q", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatalf("Reset() error: %v", err)
			}
			if got != tt.wantName {
				t.Errorf("Reset() = %q, want %q", got, tt.wantName)
			}
			if got := fileContents(t, store); got != tt.wantFile {
				t.Errorf("config file = %q, want %q", got, tt.wantFile)
			}
		})
	}
}

func TestResetGivesAKeyItsDefaultAgain(t *testing.T) {
	t.Parallel()
	store := openStore(t, "cooldown: 3\nassetPreferences:\n  os: linux\n", nil)

	if _, err := store.Reset("cooldown"); err != nil {
		t.Fatalf("Reset() error: %v", err)
	}
	// Taking the last key out of a group takes the group out of the file.
	if _, err := store.Reset("assetPreferences.os"); err != nil {
		t.Fatalf("Reset() error: %v", err)
	}

	cfg := load(t, store)
	if got := Cooldown.In(cfg); got != 10 {
		t.Errorf("cooldown = %d, want its default, 10", got)
	}
	if got := OS.In(cfg); got != "" {
		t.Errorf("assetPreferences.os = %q, want its default, none", got)
	}
	if got, want := fileContents(t, store), "{}\n"; got != want {
		t.Errorf("config file = %q, want %q", got, want)
	}
}

func TestRemoveDeletesTheFile(t *testing.T) {
	t.Parallel()
	store := openStore(t, "cooldown: 3\n", nil)

	if err := store.Remove(); err != nil {
		t.Fatalf("Remove() error: %v", err)
	}

	if _, err := os.Stat(store.Path()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("config file is still there (%v), want it removed", err)
	}
	if got := Cooldown.In(load(t, store)); got != 10 {
		t.Errorf("cooldown = %d, want its default, 10", got)
	}
	if err := store.Remove(); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Remove() of a file that is not there: error = %v, want one that says so", err)
	}
}

func TestKeysDescribesEveryKey(t *testing.T) {
	t.Parallel()
	keys := Keys()

	for _, want := range []KeyInfo{
		{Name: "installDir", Description: "directory for installed binaries"},
		{Name: "assetPreferences.os", Description: "override detected OS for asset matching"},
	} {
		if !slices.Contains(keys, want) {
			t.Errorf("Keys() = %v, want it to hold %v", keys, want)
		}
	}
	if got := InstallDir.Name(); got != "installDir" {
		t.Errorf("InstallDir.Name() = %q, want installDir", got)
	}
	// Every key listed is one the other operations know by that name.
	cfg := load(t, openStore(t, "", nil))
	for _, key := range keys {
		if _, err := cfg.Get(key.Name); err != nil {
			t.Errorf("Get(%q) error: %v", key.Name, err)
		}
		if key.Description == "" {
			t.Errorf("key %s has no description", key.Name)
		}
	}
}

func TestOpenRejectsAFileItCannotParse(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("cooldown: [unclosed\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Open(path, noEnv); err == nil || !strings.Contains(err.Error(), "reading config file") {
		t.Fatalf("Open() error = %v, want it to say the config file cannot be read", err)
	}
}

func TestLoadRejectsAValueOfTheWrongType(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		content string
		wantErr string
	}{
		"text for an int":   {content: "cooldown: soon\n", wantErr: `"soon" is not a whole number`},
		"text for a bool":   {content: "autoExtract: maybe\n", wantErr: `"maybe" is not true or false`},
		"a list for a text": {content: "installDir: [a, b]\n", wantErr: "installDir in "},
		"a group for a key": {content: "cooldown:\n  days: 3\n", wantErr: "cooldown in "},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := openStore(t, tt.content, nil)

			if _, err := store.Load(); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Load() error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}
