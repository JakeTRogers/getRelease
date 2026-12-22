package cmd

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/packages"
	"github.com/JakeTRogers/getRelease/v2/internal/selector"
	"github.com/JakeTRogers/getRelease/v2/internal/status"
)

// rootCmd represents the base command when called without any subcommands.
var rootCmd = &cobra.Command{
	Use:   "getRelease [owner/repo[@tag] | URL]",
	Short: "Download, extract, and install binary releases from GitHub",
	Long: `getRelease downloads binary releases from GitHub repositories,
extracts archives, and installs selected binaries to a configurable
target directory.

Specify a repository as owner/repo, optionally followed by @tag, as
host/owner/repo for a *.ghe.com host, as a repository URL, or with the
--owner and --repo or --url flags. By default, the latest release is
installed, or for a pinned package the newest release its pin level
allows. The asset matching the current OS and architecture is selected
automatically, with a prompt when several match equally well.`,
	Example: `  # Install the latest release
  getRelease sharkdp/bat
  getRelease --owner sharkdp --repo bat
  getRelease https://github.com/junegunn/fzf

  # Install a specific release, or only download it
  getRelease junegunn/fzf@v0.66.0
  getRelease sharkdp/fd --download-only

  # Install from GitHub Enterprise Cloud
  getRelease acme.ghe.com/acme/tool

  # Upgrade everything installed with getRelease
  getRelease upgrade --all`,
	SilenceUsage:  true,
	SilenceErrors: true,
	PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
		return initConfig(cmd)
	},
	Args: validateRepoArgs,
	RunE: runRoot,
}

// exitCancelled is the exit status when the user cancels an interactive prompt.
const exitCancelled = 2

// exitWouldUpgrade is the exit status of upgrade --dry-run --exit-code when a
// Package would upgrade.
const exitWouldUpgrade = 3

// errWouldUpgrade ends upgrade --dry-run --exit-code when a Package would
// upgrade. It is not a failure, so reportError prints nothing for it.
var errWouldUpgrade = errors.New("a Package would upgrade")

// Execute adds all child commands to the root command and sets flags appropriately.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(reportError(os.Stderr, err))
	}
}

// reportError prints err for the user and returns the process exit status:
// exitCancelled, printing nothing, when the user cancelled a prompt,
// exitWouldUpgrade, printing nothing, for errWouldUpgrade, and 1 otherwise. A
// rate limit error is printed without its wrapping context.
func reportError(w io.Writer, err error) int {
	if errors.Is(err, selector.ErrCancelled) {
		return exitCancelled
	}
	if errors.Is(err, errWouldUpgrade) {
		return exitWouldUpgrade
	}
	if rateLimitErr, ok := errors.AsType[*github.RateLimitError](err); ok {
		err = rateLimitErr
	}
	// The process exits next either way, so a failed write is not reported.
	_ = printStatus(w, status.Failed, "Error: %s", err)
	return 1
}

func init() {
	// Persistent flags (available to all subcommands)
	rootCmd.PersistentFlags().CountP("verbose", "v", "print more: -v for the details of each step, -vv for the debug log too")

	addInstallFlags(rootCmd)

	// Registered explicitly (Cobra's Execute() would add this too, but only once
	// the command is run) so TestRootHasCompletionCommand can assert its
	// presence without calling Execute(); InitDefaultCompletionCmd is a no-op
	// if a completion command is already registered, so this is safe.
	rootCmd.InitDefaultCompletionCmd()
	rootCmd.ValidArgsFunction = completeRepoArg
}

// addInstallFlags registers the install command's flags on cmd.
func addInstallFlags(cmd *cobra.Command) {
	addRepoFlags(cmd, "release tag (default: latest)")
	cmd.Flags().BoolP("download-only", "d", false, "download without installing; archives are extracted unless autoExtract is false")
	cmd.Flags().String("install-as", "", "override installed filename when exactly one binary is installed")
	cmd.Flags().StringArray("binary", nil, "install, without a prompt, the binaries whose file name in the archive matches `glob`; repeat for more, '*' for all")
	addFormatFlag(cmd, outputFormats)
	addCooldownFlag(cmd)
}

const hostFlagUsage = "GitHub host for owner/repo or --owner/--repo: github.com (default) or a *.ghe.com host (GitHub Enterprise Cloud with data residency)"

// initConfig stops the command when the config file cannot be read, and sets up
// the log. Every command stops there, whether or not it goes on to use the
// config; one that does opens the config again.
func initConfig(cmd *cobra.Command) error {
	if _, err := openConfig(); err != nil {
		return err
	}

	slog.SetDefault(slog.New(newLogHandler(cmd.ErrOrStderr(), verbosity(cmd))))
	return nil
}

// validateRepoArgs accepts at most one repository argument, as parsed by
// github.ParseRepoRef in resolveRepo. On a command with subcommands, an
// argument without a slash is more likely a mistyped subcommand than a
// repository, so it is reported as Cobra reports unknown commands, with
// suggestions.
func validateRepoArgs(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	if cmd.HasSubCommands() && !strings.Contains(args[0], "/") {
		return unknownCommandError(cmd, args[0])
	}
	if len(args) > 1 {
		return fmt.Errorf("accepts at most one repository argument, received %d", len(args))
	}
	return nil
}

// unknownCommandError returns Cobra's error for an unknown subcommand,
// including its "Did you mean this?" suggestions. Cobra only produces it
// itself for commands that do not validate their own arguments.
func unknownCommandError(cmd *cobra.Command, arg string) error {
	var suggestions strings.Builder
	if !cmd.DisableSuggestions {
		if cmd.SuggestionsMinimumDistance <= 0 {
			cmd.SuggestionsMinimumDistance = 2
		}
		if names := cmd.SuggestionsFor(arg); len(names) > 0 {
			suggestions.WriteString("\n\nDid you mean this?\n")
			for _, name := range names {
				_, _ = fmt.Fprintf(&suggestions, "\t%v\n", name)
			}
		}
	}
	return fmt.Errorf("unknown command %q for %q%s", arg, cmd.CommandPath(), suggestions.String())
}

// resolveRepo determines the repository and requested tag from the
// repository argument or flags, returning an error if the input is invalid,
// incomplete, or names the repository or tag twice. The returned Host is
// always set: it is taken from the argument or --url when they name one, or
// from the --host flag; otherwise it comes from the repository's Package in
// h, and defaults to github.com for repositories not installed before or
// when h is nil. The Tag is empty when the user named none.
func resolveRepo(cmd *cobra.Command, args []string, h *history.History) (github.RepoRef, error) {
	urlFlag, _ := cmd.Flags().GetString("url")
	tag, _ := cmd.Flags().GetString("tag")
	flags, err := readTargetFlags(cmd, args)
	if err != nil {
		return github.RepoRef{}, err
	}

	switch {
	case len(args) > 0:
		if urlFlag != "" {
			return github.RepoRef{}, errors.New("name the repository either as an argument or with --url, not both")
		}
		ref, err := github.ParseRepoRef(args[0])
		if err != nil {
			return github.RepoRef{}, err
		}
		if ref.Tag != "" && tag != "" {
			return github.RepoRef{}, errors.New("specify the tag either as @tag or with --tag, not both")
		}
		ref.Tag = cmp.Or(ref.Tag, tag)
		if ref.Host != "" {
			if flags.host != "" {
				return github.RepoRef{}, fmt.Errorf("--host cannot be used with %q, which names its own host", args[0])
			}
			return ref, nil
		}
		flags.owner, flags.repo = ref.Owner, ref.Repo
		tag = ref.Tag
	case urlFlag != "":
		owner, repo, host, err := github.ParseRepoURL(urlFlag)
		if err != nil {
			return github.RepoRef{}, fmt.Errorf("parsing URL: %w", err)
		}
		return github.RepoRef{Owner: owner, Repo: repo, Host: host, Tag: tag}, nil
	case !flags.named():
		return github.RepoRef{}, errors.New("specify a repository as owner/repo, with --owner and --repo, or with --url")
	}

	ref := github.RepoRef{Owner: flags.owner, Repo: flags.repo, Tag: tag}
	if flags.host != "" {
		ref.Host, err = github.NormalizeHost(flags.host)
	} else {
		ref.Host, err = historyHostFor(h, ref.Owner, ref.Repo)
	}
	if err != nil {
		return github.RepoRef{}, err
	}
	return ref, nil
}

// historyHostFor returns the GitHub host recorded for owner/repo in h,
// defaulting to github.com when the repository has no Package there. This
// is the only automatic host source: a Package installed from a *.ghe.com
// host keeps targeting that host without needing --host again. It fails
// when the repository is recorded on more than one host, rather than
// picking one.
func historyHostFor(h *history.History, owner, repo string) (string, error) {
	if h == nil {
		return github.DefaultHost, nil
	}
	pkg, err := h.Resolve(history.Target{Owner: owner, Repo: repo})
	if errors.Is(err, history.ErrNotFound) {
		return github.DefaultHost, nil
	}
	if err != nil {
		return "", err
	}
	host, err := github.NormalizeHost(pkg.Host)
	if err != nil {
		slog.Warn("ignoring invalid host recorded for Package", "owner", owner, "repo", repo, "host", pkg.Host, "err", err)
		return github.DefaultHost, nil
	}
	slog.Debug("using GitHub host from install history", "owner", owner, "repo", repo, "host", host)
	return host, nil
}

// anyFlagChanged reports whether any flag was set on the command line.
func anyFlagChanged(cmd *cobra.Command) bool {
	changed := false
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		changed = changed || f.Changed
	})
	return changed
}

// runRoot installs a repository: it reads the flags, names the repository
// on its Host, hands it to the packages module and reports the Outcome.
func runRoot(cmd *cobra.Command, args []string) error {
	if len(args) == 0 && !anyFlagChanged(cmd) {
		// Bare invocation: show how to use the tool rather than an error.
		return cmd.Help()
	}

	format, _ := cmd.Flags().GetString("format")
	downloadOnly, _ := cmd.Flags().GetBool("download-only")
	installAs, _ := cmd.Flags().GetString("install-as")
	binaryGlobs, _ := cmd.Flags().GetStringArray("binary")

	// History is loaded before anything else, so a History that cannot be
	// read stops the run before anything is downloaded.
	h, err := openHistory()
	if err != nil {
		return err
	}
	ref, err := resolveRepo(cmd, args, h)
	if err != nil {
		return err
	}
	slog.Debug("resolved repository", "owner", ref.Owner, "repo", ref.Repo, "host", ref.Host, "tag", ref.Tag)

	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	opening := installOpening
	if downloadOnly {
		opening = downloadOpening
	}
	report := newReporter(cmd, format, opening)
	opts := packages.InstallOptions{DownloadOnly: downloadOnly, InstallAs: installAs, BinaryGlobs: binaryGlobs}
	outcome, err := newManager(cmd, cfg, h, report.event).Install(ref, opts)
	if err != nil {
		return err
	}
	return report.finish([]packages.Outcome{outcome})
}
