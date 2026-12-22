package cmd

import (
	"bytes"
	"errors"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
)

func TestInitConfigStopsOnAConfigFileItCannotRead(t *testing.T) {
	useTestCommandDeps(t, nil)
	writeConfigFile(t, "cooldown: [unclosed\n")
	cmd := &cobra.Command{}
	cmd.Flags().Count("verbose", "")

	err := initConfig(cmd)

	if err == nil || !strings.Contains(err.Error(), "reading config file") {
		t.Fatalf("initConfig() error = %v, want it to say the config file cannot be read", err)
	}
}

// TestInitConfigLogsByVerbosity checks what each number of -v shows of the log:
// warnings alone, as status lines, until -vv asks for the log itself.
func TestInitConfigLogsByVerbosity(t *testing.T) {
	const warnings = `⚠️ Warning: ignoring invalid trustedOwners entry "bad//x": want owner or host/owner
⚠️ Warning: leaving download directory in place dir="/my work" err="device busy" try.again=true
`
	const records = `level=DEBUG msg="resolved repository" owner=cli
level=INFO msg="worth knowing"
level=WARN msg="ignoring invalid trustedOwners entry \"bad//x\": want owner or host/owner"
level=WARN msg="leaving download directory in place" dir="/my work" err="device busy" try.again=true
`
	tests := []struct {
		name    string
		verbose string
		want    string
	}{
		{name: "default", verbose: "0", want: warnings},
		{name: "-v", verbose: "1", want: warnings},
		{name: "-vv", verbose: "2", want: records},
		{name: "-vvv", verbose: "3", want: records},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTestCommandDeps(t, nil)
			cmd := &cobra.Command{}
			cmd.Flags().Count("verbose", "")
			if err := cmd.Flags().Set("verbose", tt.verbose); err != nil {
				t.Fatal(err)
			}
			var errOut bytes.Buffer
			cmd.SetErr(&errOut)
			startLog(t, cmd)

			slog.Debug("resolved repository", "owner", "cli")
			slog.Info("worth knowing")
			slog.Warn(`ignoring invalid trustedOwners entry "bad//x": want owner or host/owner`)
			slog.With("dir", "/my work").With("err", errors.New("device busy")).WithGroup("try").Warn("leaving download directory in place", "again", true)

			got := regexp.MustCompile(`(?m)^time=\S+ `).ReplaceAllString(errOut.String(), "")
			if got != tt.want {
				t.Errorf("stderr =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestLoggedWarningsAreColoredInATerminal(t *testing.T) {
	useTestCommandDeps(t, nil)
	cmd := &cobra.Command{}
	cmd.Flags().Count("verbose", "")
	var errOut bytes.Buffer
	cmd.SetErr(&errOut)
	useTerminals(t, &errOut)
	startLog(t, cmd)

	slog.Warn("negative cooldown clamped to 0", "value", -1)

	if want := "\x1b[33m⚠️ Warning: negative cooldown clamped to 0 value=-1\x1b[0m\n"; errOut.String() != want {
		t.Errorf("stderr = %q, want %q", errOut.String(), want)
	}
}

// TestVerboseInstall checks that -v adds the details of each step of an install
// to stdout and nothing to stderr, and that the log, which is debug records,
// comes with -vv.
func TestVerboseInstall(t *testing.T) {
	for _, tt := range []struct {
		verbose string
		want    []string
	}{
		{verbose: "1"},
		{verbose: "2", want: []string{`level=DEBUG msg="resolved repository" owner=cli repo=tool`, `level=DEBUG msg="downloading asset"`}},
	} {
		t.Run("verbosity "+tt.verbose, func(t *testing.T) {
			t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))
			useTestCommandDeps(t, latestV2Client(t))
			setTestConfig(t, t.TempDir(), t.TempDir())

			out, errOut, err := runCommand(t, false, []string{"cli/tool"}, map[string]string{"verbose": tt.verbose})
			if err != nil {
				t.Fatalf("runRoot() error: %v", err)
			}
			if want := "\n  Release: v2.0.0\n  -> tool_linux_amd64 (0 B, auto-selected, single match)\n"; !strings.Contains(out, want) {
				t.Errorf("stdout =\n%s\nwant it to hold %s", out, want)
			}
			if want := "\n  tool_linux_amd64 has no Digest, so the download was not checked\n"; !strings.Contains(out, want) {
				t.Errorf("stdout =\n%s\nwant it to hold %s", out, want)
			}
			if tt.want == nil && errOut != "" {
				t.Errorf("stderr = %q, want no log record", errOut)
			}
			for _, want := range tt.want {
				if !strings.Contains(errOut, want) {
					t.Errorf("stderr =\n%s\nwant it to hold %s", errOut, want)
				}
			}
		})
	}
}

func TestResolveRepo(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))

	tests := []struct {
		name      string
		args      []string
		owner     string
		repo      string
		url       string
		host      string
		tag       string
		wantOwner string
		wantRepo  string
		wantHost  string
		wantTag   string
		wantErr   string
	}{
		{name: "owner repo flags default to github.com", owner: "cli", repo: "tool", wantOwner: "cli", wantRepo: "tool", wantHost: "github.com"},
		{name: "tag flag", owner: "cli", repo: "tool", tag: "v1.0.0", wantOwner: "cli", wantRepo: "tool", wantHost: "github.com", wantTag: "v1.0.0"},
		{name: "url flag", url: "https://github.com/cli/tool", wantOwner: "cli", wantRepo: "tool", wantHost: "github.com"},
		{name: "enterprise url carries its host", url: "https://acme.ghe.com/cli/tool", wantOwner: "cli", wantRepo: "tool", wantHost: "acme.ghe.com"},
		{name: "host flag targets enterprise", owner: "cli", repo: "tool", host: "acme.ghe.com", wantOwner: "cli", wantRepo: "tool", wantHost: "acme.ghe.com"},
		{name: "host flag rejects unsupported host", owner: "cli", repo: "tool", host: "github.acme.internal", wantErr: "unsupported GitHub host"},
		{name: "unsupported url host", url: "https://gitlab.com/cli/tool", wantErr: "not a supported GitHub URL"},
		{name: "missing repo", owner: "cli", wantErr: "--owner and --repo must be used together"},
		{name: "missing owner", repo: "tool", wantErr: "--owner and --repo must be used together"},
		{name: "missing all", wantErr: "specify a repository"},
		{name: "argument defaults to github.com", args: []string{"cli/tool"}, wantOwner: "cli", wantRepo: "tool", wantHost: "github.com"},
		{name: "argument with tag", args: []string{"cli/tool@v1.0.0"}, wantOwner: "cli", wantRepo: "tool", wantHost: "github.com", wantTag: "v1.0.0"},
		{name: "argument with tag flag", args: []string{"cli/tool"}, tag: "v1.0.0", wantOwner: "cli", wantRepo: "tool", wantHost: "github.com", wantTag: "v1.0.0"},
		{name: "argument with host flag", args: []string{"cli/tool"}, host: "acme.ghe.com", wantOwner: "cli", wantRepo: "tool", wantHost: "acme.ghe.com"},
		{name: "enterprise host argument with tag", args: []string{"acme.ghe.com/cli/tool@v1.0.0"}, wantOwner: "cli", wantRepo: "tool", wantHost: "acme.ghe.com", wantTag: "v1.0.0"},
		{name: "url argument", args: []string{"https://acme.ghe.com/cli/tool"}, wantOwner: "cli", wantRepo: "tool", wantHost: "acme.ghe.com"},
		{name: "invalid argument", args: []string{"cli/tool@"}, wantErr: "missing tag after @"},
		{name: "argument and owner flag", args: []string{"cli/tool"}, owner: "cli", wantErr: "not both"},
		{name: "argument and repo flag", args: []string{"cli/tool"}, repo: "tool", wantErr: "not both"},
		{name: "argument and url flag", args: []string{"cli/tool"}, url: "https://github.com/cli/tool", wantErr: "not both"},
		{name: "argument tag and tag flag", args: []string{"cli/tool@v1.0.0"}, tag: "v2.0.0", wantErr: "--tag, not both"},
		{name: "host argument and host flag", args: []string{"acme.ghe.com/cli/tool"}, host: "acme.ghe.com", wantErr: "--host cannot be used"},
	}

	for _, tt := range tests {
		cmd := &cobra.Command{}
		addInstallFlags(cmd)

		for name, value := range map[string]string{"owner": tt.owner, "repo": tt.repo, "url": tt.url, "host": tt.host, "tag": tt.tag} {
			if err := cmd.Flags().Set(name, value); err != nil {
				t.Fatalf("%s: set %s: %v", tt.name, name, err)
			}
		}

		ref, err := resolveRepo(cmd, tt.args, nil)
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("%s: resolveRepo() error = %v, want substring %q", tt.name, err, tt.wantErr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: resolveRepo() error = %v", tt.name, err)
		}
		if want := (github.RepoRef{Owner: tt.wantOwner, Repo: tt.wantRepo, Host: tt.wantHost, Tag: tt.wantTag}); ref != want {
			t.Fatalf("%s: resolveRepo() = %+v, want %+v", tt.name, ref, want)
		}
	}
}

func TestResolveRepoUsesHistoryHost(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "xdg-data"))

	ghe := newHistoryRecord("id-1", "cli", "tool", "v1.0.0", "tool", "tool", "/usr/local/bin/tool")
	ghe.Host = "acme.ghe.com"
	public := newHistoryRecord("id-2", "cli", "other", "v1.0.0", "other", "other", "/usr/local/bin/other")
	writeHistoryRecords(t, []history.Package{ghe, public})

	loaded := func() *history.History {
		h, err := openHistory()
		if err != nil {
			t.Fatalf("open history: %v", err)
		}
		return h
	}
	newCmd := func(owner, repo, host string) *cobra.Command {
		cmd := &cobra.Command{}
		addInstallFlags(cmd)
		for name, value := range map[string]string{"owner": owner, "repo": repo, "host": host} {
			if err := cmd.Flags().Set(name, value); err != nil {
				t.Fatalf("set %s: %v", name, err)
			}
		}
		return cmd
	}

	t.Run("recorded enterprise host used automatically", func(t *testing.T) {
		ref, err := resolveRepo(newCmd("cli", "tool", ""), nil, loaded())
		if err != nil {
			t.Fatalf("resolveRepo() error = %v", err)
		}
		if ref.Host != "acme.ghe.com" {
			t.Errorf("resolveRepo() host = %q, want %q", ref.Host, "acme.ghe.com")
		}
	})

	t.Run("recorded enterprise host used for repository argument", func(t *testing.T) {
		ref, err := resolveRepo(newCmd("", "", ""), []string{"cli/tool"}, loaded())
		if err != nil {
			t.Fatalf("resolveRepo() error = %v", err)
		}
		if ref.Host != "acme.ghe.com" {
			t.Errorf("resolveRepo() host = %q, want %q", ref.Host, "acme.ghe.com")
		}
	})

	t.Run("record without host defaults to github.com", func(t *testing.T) {
		ref, err := resolveRepo(newCmd("cli", "other", ""), nil, loaded())
		if err != nil {
			t.Fatalf("resolveRepo() error = %v", err)
		}
		if ref.Host != "github.com" {
			t.Errorf("resolveRepo() host = %q, want %q", ref.Host, "github.com")
		}
	})

	t.Run("bare owner/repo recorded on several hosts is ambiguous", func(t *testing.T) {
		both := newHistoryRecord("id-3", "cli", "dual", "v1.0.0", "dual", "dual", "/usr/local/bin/dual")
		bothGHE := both
		bothGHE.ID = "id-4"
		bothGHE.Host = "acme.ghe.com"
		writeHistoryRecords(t, []history.Package{ghe, public, both, bothGHE})

		for name, cmd := range map[string]*cobra.Command{
			"owner and repo flags": newCmd("cli", "dual", ""),
			"argument":             newCmd("", "", ""),
		} {
			var args []string
			if name == "argument" {
				args = []string{"cli/dual"}
			}
			_, err := resolveRepo(cmd, args, loaded())
			if err == nil {
				t.Fatalf("%s: resolveRepo() error = nil, want an ambiguity error", name)
			}
			for _, want := range []string{"cli/dual", "acme.ghe.com", "host/owner/repo", "--host"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%s: resolveRepo() error = %q, want it to mention %q", name, err, want)
				}
			}
		}

		for name, c := range map[string]struct {
			cmd  *cobra.Command
			args []string
			want string
		}{
			"host flag":     {newCmd("cli", "dual", "acme.ghe.com"), nil, "acme.ghe.com"},
			"host argument": {newCmd("", "", ""), []string{"github.com/cli/dual"}, "github.com"},
		} {
			ref, err := resolveRepo(c.cmd, c.args, loaded())
			if err != nil || ref.Host != c.want {
				t.Errorf("%s: resolveRepo() = host %q, err %v; want host %q", name, ref.Host, err, c.want)
			}
		}
	})

	t.Run("host flag overrides recorded host", func(t *testing.T) {
		ref, err := resolveRepo(newCmd("cli", "tool", "github.com"), nil, loaded())
		if err != nil {
			t.Fatalf("resolveRepo() error = %v", err)
		}
		if ref.Host != "github.com" {
			t.Errorf("resolveRepo() host = %q, want %q", ref.Host, "github.com")
		}
	})
}
