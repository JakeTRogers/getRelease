package cmd

import (
	"bytes"
	"cmp"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/JakeTRogers/getRelease/v2/internal/config"
	"github.com/JakeTRogers/getRelease/v2/internal/selector"
)

// The rules for config keys are tested in internal/config. These tests cover
// what the config commands add: opening the config, and rendering what the
// config module returns.

// realOpenConfig is the openConfig that the commands use, which TestMain takes
// away from the tests.
var realOpenConfig = openConfig

// This is the one test of the openConfig seam itself, which every other test
// swaps out through useTestCommandDeps. So it alone calls the real one, and
// sets the config's real location and GETRELEASE_* variables instead of using
// setConfig.
func TestOpenConfigReadsTheDefaultLocationUnderTheEnvironment(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG_CONFIG_HOME names the config directory on Linux only")
	}
	cfgHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	t.Setenv("GETRELEASE_COOLDOWN", "7")
	// An empty variable is one that is not set, whatever the shell running
	// the tests exports.
	t.Setenv("GETRELEASE_INSTALLDIR", "")
	cfgPath := filepath.Join(cfgHome, "getRelease", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("installDir: /opt/bin\ncooldown: 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := realOpenConfig()
	if err != nil {
		t.Fatalf("openConfig() error: %v", err)
	}
	cfg, err := effectiveConfig(store)
	if err != nil {
		t.Fatalf("effectiveConfig() error: %v", err)
	}

	if store.Path() != cfgPath {
		t.Errorf("config file = %q, want %q", store.Path(), cfgPath)
	}
	if got := config.InstallDir.In(cfg); got != "/opt/bin" {
		t.Errorf("installDir = %q, want /opt/bin from the file", got)
	}
	if got := config.Cooldown.In(cfg); got != 7 {
		t.Errorf("cooldown = %d, want 7 from GETRELEASE_COOLDOWN", got)
	}
}

func TestLoadConfigWarnsOfWhatItIgnored(t *testing.T) {
	useTestCommandDeps(t, nil)
	writeConfigFile(t, "trustedOwners: [cli, a/b/c]\n")
	var errOut bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetErr(&errOut)
	startLog(t, cmd)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig() error: %v", err)
	}

	if got := config.TrustedOwners.In(cfg); len(got) != 1 || got[0].String() != "cli" {
		t.Errorf("trustedOwners = %v, want only cli", got)
	}
	if want := "⚠️ Warning: ignoring invalid trustedOwners entry \"a/b/c\": want owner or host/owner\n"; errOut.String() != want {
		t.Errorf("stderr = %q, want %q", errOut.String(), want)
	}
}

func TestConfigShowFormats(t *testing.T) {
	useTestCommandDeps(t, nil)
	setConfig(t, "token", "super-secret")

	tests := []struct {
		format     string
		wantPrefix string
	}{
		{format: "yaml", wantPrefix: "assetPreferences:"},
		{format: "text", wantPrefix: "assetPreferences:"}, // legacy alias for yaml
		{format: "JSON", wantPrefix: "{"},
	}
	for _, tt := range tests {
		setCommandFlag(t, configShowCmd, "format", tt.format)
		var out bytes.Buffer
		configShowCmd.SetOut(&out)

		if err := configShowCmd.RunE(configShowCmd, nil); err != nil {
			t.Fatalf("config show --format %s error: %v", tt.format, err)
		}

		if !strings.HasPrefix(out.String(), tt.wantPrefix) {
			t.Errorf("config show --format %s output = %q, want prefix %q", tt.format, out.String(), tt.wantPrefix)
		}
		if strings.Contains(out.String(), "super-secret") || !strings.Contains(out.String(), "redacted") {
			t.Errorf("config show --format %s output = %q, want the token redacted", tt.format, out.String())
		}
	}
}

func TestConfigGetFormatsValues(t *testing.T) {
	useTestCommandDeps(t, nil)
	setConfig(t, "token", "super-secret")

	tests := []struct {
		key  string
		want string
	}{
		{key: "cooldown", want: "10\n"},
		{key: "autoextract", want: "true\n"},
		{key: "installCommand", want: "auto\n"},
		{key: "TOKEN", want: "<redacted>\n"},
		{key: "assetPreferences.formats", want: "- tar.gz\n- zip\n"},
		{key: "assetPreferences.excludePatterns", want: "- '*.deb'\n- '*.rpm'\n- '*.apk'\n- '*.msi'\n- '*.pkg'\n- '*.pkg.tar.zst'\n"},
	}
	for _, tt := range tests {
		var out bytes.Buffer
		configGetCmd.SetOut(&out)
		if err := configGetCmd.RunE(configGetCmd, []string{tt.key}); err != nil {
			t.Fatalf("config get %s error: %v", tt.key, err)
		}
		if out.String() != tt.want {
			t.Errorf("config get %s = %q, want %q", tt.key, out.String(), tt.want)
		}
	}

	var out bytes.Buffer
	configGetCmd.SetOut(&out)
	if err := configGetCmd.RunE(configGetCmd, []string{"assetPreferences"}); err != nil {
		t.Fatalf("config get assetPreferences error: %v", err)
	}
	var parsed map[string]any
	if err := yaml.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatalf("config get assetPreferences output is not YAML: %v\n%s", err, out.String())
	}
	if _, ok := parsed["formats"]; !ok || strings.Contains(out.String(), "map[") {
		t.Errorf("config get assetPreferences = %q, want a YAML mapping with formats", out.String())
	}

	err := configGetCmd.RunE(configGetCmd, []string{"unknown.key"})
	if err == nil || err.Error() != "unknown config key: unknown.key" {
		t.Errorf("config get unknown.key error = %v, want it to name the unknown key", err)
	}
}

func TestConfigSetConfirmsWhatItStored(t *testing.T) {
	tests := []struct {
		key, value string
		wantOutput string
		wantFile   string
	}{
		{key: "COOLDOWN", value: "5", wantOutput: "🔧 Set cooldown = 5\n", wantFile: "cooldown: 5\n"},
		{key: "autoExtract", value: "false", wantOutput: "🔧 Set autoExtract = false\n", wantFile: "autoExtract: false\n"},
		{key: "Token", value: "super-secret", wantOutput: "🔧 Set token = <redacted>\n", wantFile: "token: super-secret\n"},
		{
			key: "assetPreferences.arch", value: "x86_64",
			wantOutput: "🔧 Set assetPreferences.arch = amd64 (normalized from \"x86_64\")\n",
			wantFile:   "assetPreferences:\n    arch: amd64\n",
		},
		{
			key: "assetPreferences.os", value: "macOS",
			wantOutput: "🔧 Set assetPreferences.os = darwin (normalized from \"macOS\")\n",
			wantFile:   "assetPreferences:\n    os: darwin\n",
		},
		{
			key: "assetPreferences.arch", value: "arm64",
			wantOutput: "🔧 Set assetPreferences.arch = arm64\n",
			wantFile:   "assetPreferences:\n    arch: arm64\n",
		},
		{
			key: "assetPreferences.os", value: "",
			wantOutput: "🔧 Set assetPreferences.os = \n",
			wantFile:   "assetPreferences:\n    os: \"\"\n",
		},
		{
			key: "trustedOwners", value: "cli, acme.ghe.com/acme",
			wantOutput: "🔧 Set trustedOwners = [\"cli\",\"acme.ghe.com/acme\"]\n",
			wantFile:   "trustedOwners:\n    - cli\n    - acme.ghe.com/acme\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.key+" "+tt.value, func(t *testing.T) {
			useTestCommandDeps(t, nil)
			var out bytes.Buffer
			configSetCmd.SetOut(&out)

			if err := configSetCmd.RunE(configSetCmd, []string{tt.key, tt.value}); err != nil {
				t.Fatalf("config set %s %q error: %v", tt.key, tt.value, err)
			}

			if out.String() != tt.wantOutput {
				t.Errorf("config set %s %q output = %q, want %q", tt.key, tt.value, out.String(), tt.wantOutput)
			}
			if got := configFileContents(t); got != tt.wantFile {
				t.Errorf("config file = %q, want %q", got, tt.wantFile)
			}
		})
	}
}

func TestConfigSetRejectsAMalformedTrustedOwner(t *testing.T) {
	useTestCommandDeps(t, nil)
	var out bytes.Buffer
	configSetCmd.SetOut(&out)

	err := configSetCmd.RunE(configSetCmd, []string{"trustedOwners", "cli,a/b/c"})

	if want := `invalid trustedOwners entry "a/b/c": want owner or host/owner`; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("config set trustedOwners error = %v, want %q", err, want)
	}
	if code := reportError(&bytes.Buffer{}, err); code != 1 {
		t.Errorf("exit status = %d, want 1", code)
	}
	if out.String() != "" || configFileContents(t) != "" {
		t.Errorf("output %q, config file %q; want nothing written", out.String(), configFileContents(t))
	}
}

func TestConfigResetKeyRemovesItFromFile(t *testing.T) {
	useTestCommandDeps(t, nil)
	setConfig(t, "cooldown", "3")
	setConfig(t, "installDir", "/opt/bin")
	var out bytes.Buffer
	configResetCmd.SetOut(&out)

	if err := configResetCmd.RunE(configResetCmd, []string{"COOLDOWN"}); err != nil {
		t.Fatalf("configResetCmd.RunE() error: %v", err)
	}

	if got, want := out.String(), "🔧 Reset cooldown to default\n"; got != want {
		t.Errorf("config reset output = %q, want %q", got, want)
	}
	if got, want := configFileContents(t), "installDir: /opt/bin\n"; got != want {
		t.Errorf("config file = %q, want %q", got, want)
	}
}

func TestConfigResetAllConfirmation(t *testing.T) {
	tests := []struct {
		name       string
		noFile     bool
		force      string
		confirm    func(string, bool) (bool, error)
		wantErr    string
		wantOutput string
		wantFile   bool
	}{
		{
			name:       "missing file does not prompt",
			noFile:     true,
			wantOutput: "⚪ Config file does not exist: {{CONFIG}}\n",
		},
		{
			name:       "declined",
			confirm:    func(string, bool) (bool, error) { return false, nil },
			wantOutput: "⚪ Aborted.\n",
			wantFile:   true,
		},
		{
			name:     "no terminal",
			confirm:  func(string, bool) (bool, error) { return false, selector.ErrNotInteractive },
			wantErr:  "use --force to proceed without the prompt",
			wantFile: true,
		},
		{
			name:       "confirmed",
			confirm:    func(string, bool) (bool, error) { return true, nil },
			wantOutput: "🔧 Removed config file: {{CONFIG}}\n",
		},
		{
			name:       "force skips the prompt",
			force:      "true",
			wantOutput: "🔧 Removed config file: {{CONFIG}}\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTestCommandDeps(t, nil)
			setCommandFlag(t, configResetCmd, "force", cmp.Or(tt.force, "false"))

			cfgPath := testConfigStore(t).Path()
			if !tt.noFile {
				setConfig(t, "cooldown", "3")
			}
			confirmAction = func(prompt string, defaultYes bool) (bool, error) {
				if tt.confirm == nil {
					t.Fatalf("unexpected confirmation prompt %q", prompt)
				}
				if defaultYes {
					t.Errorf("confirmation prompt defaults to yes, want no")
				}
				return tt.confirm(prompt, defaultYes)
			}
			var out bytes.Buffer
			configResetCmd.SetOut(&out)

			err := configResetCmd.RunE(configResetCmd, nil)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("config reset error = %v, want %q", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatalf("config reset error: %v", err)
			}
			if got := strings.ReplaceAll(out.String(), cfgPath, "{{CONFIG}}"); got != tt.wantOutput {
				t.Errorf("config reset output = %q, want %q", got, tt.wantOutput)
			}
			if _, statErr := os.Stat(cfgPath); (statErr == nil) != tt.wantFile {
				t.Errorf("config file exists = %v, want %v", statErr == nil, tt.wantFile)
			}
		})
	}
}

func TestConfigPathPrintsTheConfigFile(t *testing.T) {
	useTestCommandDeps(t, nil)
	var out bytes.Buffer
	configPathCmd.SetOut(&out)

	if err := configPathCmd.RunE(configPathCmd, nil); err != nil {
		t.Fatalf("config path error: %v", err)
	}

	if want := testConfigStore(t).Path() + "\n"; out.String() != want {
		t.Errorf("config path output = %q, want %q", out.String(), want)
	}
}

func TestConfigEditCreatesTheFileForTheEditor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("editor commands run through sh on Unix only")
	}
	useTestCommandDeps(t, nil)
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "true")

	if err := configEditCmd.RunE(configEditCmd, nil); err != nil {
		t.Fatalf("config edit error: %v", err)
	}

	info, err := os.Stat(testConfigStore(t).Path())
	if err != nil {
		t.Fatalf("config file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("config file mode = %o, want 600", perm)
	}
}

func TestOpenInEditor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("editor commands run through sh on Unix only")
	}
	// The recorder lives in a directory with a space to exercise shell quoting.
	dir := filepath.Join(t.TempDir(), "my editors")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(dir, "args")
	recorder := filepath.Join(dir, "recorder")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"" + argsFile + "\"\n"
	if err := os.WriteFile(recorder, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "config.yaml")

	tests := []struct {
		name, visual, editor string
		wantArgs             string
		wantErr              string
	}{
		{name: "EDITOR with arguments", editor: "'" + recorder + "' --wait", wantArgs: "--wait\n" + target + "\n"},
		{name: "VISUAL takes precedence", visual: "'" + recorder + "' --visual", editor: "false", wantArgs: "--visual\n" + target + "\n"},
		{name: "failing editor", editor: "false", wantErr: `running editor "false"`},
	}
	for _, tt := range tests {
		t.Setenv("VISUAL", tt.visual)
		t.Setenv("EDITOR", tt.editor)
		if err := os.Remove(argsFile); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}

		err := openInEditor(target)
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("%s: openInEditor() error = %v, want %q", tt.name, err, tt.wantErr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: openInEditor() error: %v", tt.name, err)
		}
		got, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatalf("%s: editor did not run: %v", tt.name, err)
		}
		if string(got) != tt.wantArgs {
			t.Errorf("%s: editor args = %q, want %q", tt.name, got, tt.wantArgs)
		}
	}
}
