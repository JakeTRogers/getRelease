package cmd

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"

	"github.com/JakeTRogers/getRelease/internal/config"
	"github.com/JakeTRogers/getRelease/internal/github"
	"github.com/JakeTRogers/getRelease/internal/history"
	"github.com/JakeTRogers/getRelease/internal/pipeline"
	"github.com/JakeTRogers/getRelease/internal/platform"
	"github.com/JakeTRogers/getRelease/internal/resolve"
	"github.com/JakeTRogers/getRelease/internal/selector"
)

var cfgViper = viper.New()

type rootCommandResult struct {
	Owner           string          `json:"owner"`
	Repo            string          `json:"repo"`
	RequestedTag    string          `json:"requestedTag,omitempty"`
	ReleaseTag      string          `json:"releaseTag"`
	ReleaseName     string          `json:"releaseName,omitempty"`
	Asset           github.Asset    `json:"asset"`
	DownloadPath    string          `json:"downloadPath"`
	DownloadSize    int64           `json:"downloadSize"`
	Extracted       bool            `json:"extracted"`
	ExtractDir      string          `json:"extractDir,omitempty"`
	DownloadOnly    bool            `json:"downloadOnly"`
	DownloadRemoved bool            `json:"downloadRemoved"`
	Binaries        []string        `json:"binaries,omitempty"`
	Installed       []string        `json:"installed,omitempty"`
	HistoryPath     string          `json:"historyPath,omitempty"`
	Untracked       []string        `json:"untracked,omitempty"`
	Cooldown        *cooldownReport `json:"cooldown,omitempty"`
}

// cooldownReport records that the latest release was skipped because it was
// inside the cooldown window and a fallback release was installed instead.
type cooldownReport struct {
	Days           int    `json:"days"`
	SkippedTag     string `json:"skippedTag"`
	SkippedAgeDays int    `json:"skippedAgeDays"`
}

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
installed. The asset matching the current OS and architecture is
selected automatically, with a prompt when several match equally well.`,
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

// Execute adds all child commands to the root command and sets flags appropriately.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(reportError(os.Stderr, err))
	}
}

// reportError prints err for the user and returns the process exit status:
// exitCancelled, printing nothing, when the user cancelled a prompt, and 1
// otherwise. A rate limit error is printed without its wrapping context.
func reportError(w io.Writer, err error) int {
	if errors.Is(err, selector.ErrCancelled) {
		return exitCancelled
	}
	if rateLimitErr, ok := errors.AsType[*github.RateLimitError](err); ok {
		err = rateLimitErr
	}
	// The process exits next either way, so a failed write is not reported.
	_, _ = fmt.Fprintf(w, "Error: %s\n", err)
	return 1
}

func init() {
	// Persistent flags (available to all subcommands)
	rootCmd.PersistentFlags().CountP("verbose", "v", "increase log verbosity: -v for info, -vv for debug")

	// Root-specific flags
	rootCmd.Flags().StringP("owner", "o", "", "GitHub owner/org name")
	rootCmd.Flags().StringP("repo", "r", "", "GitHub repository name")
	rootCmd.Flags().StringP("url", "u", "", "GitHub repository URL (https or git@host:owner/repo)")
	rootCmd.Flags().String("host", "", hostFlagUsage)
	rootCmd.Flags().StringP("tag", "t", "", "release tag/version (default: latest)")
	rootCmd.Flags().BoolP("download-only", "d", false, "download without installing; archives are extracted unless autoExtract is false")
	rootCmd.Flags().String("install-as", "", "override installed filename when exactly one binary is installed")
	rootCmd.Flags().String("format", "text", "output format: text, json")
	rootCmd.Flags().Int("cooldown", 0, "minimum release age in days (overrides config; 0 disables)")

	// Mutual exclusivity: --url vs --owner/--repo/--host (a URL carries its
	// own host)
	rootCmd.MarkFlagsMutuallyExclusive("url", "owner")
	rootCmd.MarkFlagsMutuallyExclusive("url", "repo")
	rootCmd.MarkFlagsMutuallyExclusive("url", "host")

	// Registered explicitly (Cobra's Execute() would add this too, but only once
	// the command is run) so TestRootHasCompletionCommand can assert its
	// presence without calling Execute(); InitDefaultCompletionCmd is a no-op
	// if a completion command is already registered, so this is safe.
	rootCmd.InitDefaultCompletionCmd()
	rootCmd.ValidArgsFunction = completeRepoArg
	registerOwnerRepoHistoryCompletions(rootCmd, false)
	mustRegisterFlagCompletion(rootCmd, "format", completeOutputFormatValues)
}

const hostFlagUsage = "GitHub host for owner/repo or --owner/--repo: github.com (default) or a *.ghe.com host (GitHub Enterprise Cloud with data residency)"

// initConfig sets up Viper and configures the slog logger.
func initConfig(cmd *cobra.Command) error {
	if err := config.Init(cfgViper); err != nil {
		return err
	}

	// Set log level based on verbosity count. Warnings are always shown:
	// they report problems such as skipped history records.
	verbose, _ := cmd.Flags().GetCount("verbose")
	var level slog.Level
	switch {
	case verbose >= 2:
		level = slog.LevelDebug
	case verbose == 1:
		level = slog.LevelInfo
	default:
		level = slog.LevelWarn
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))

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
// when h is nil. The Tag is empty when the latest release is wanted.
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

// canonicalRepoName returns GitHub's spelling of owner/repo, taken from the
// release's web URL, so history records the same name however the user
// capitalized it. The requested names are kept when the URL is missing or
// names a different repository, as after a rename redirect.
func canonicalRepoName(owner, repo string, rel *github.Release) (string, string) {
	urlOwner, urlRepo, _, err := github.ParseRepoURL(rel.HTMLURL)
	if err != nil || !strings.EqualFold(urlOwner, owner) || !strings.EqualFold(urlRepo, repo) {
		return owner, repo
	}
	return urlOwner, urlRepo
}

// anyFlagChanged reports whether any flag was set on the command line.
func anyFlagChanged(cmd *cobra.Command) bool {
	changed := false
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		changed = changed || f.Changed
	})
	return changed
}

// runRoot installs a Release: it reads the flags, resolves the Release, runs
// the install pipeline and renders its Result as text or JSON.
func runRoot(cmd *cobra.Command, args []string) error {
	if len(args) == 0 && !anyFlagChanged(cmd) {
		// Bare invocation: show how to use the tool rather than an error.
		return cmd.Help()
	}

	format, _ := cmd.Flags().GetString("format")
	format, err := normalizeOutputFormat(format)
	if err != nil {
		return err
	}
	downloadOnly, _ := cmd.Flags().GetBool("download-only")
	installAs, _ := cmd.Flags().GetString("install-as")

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
	owner, repo, host, tag := ref.Owner, ref.Repo, ref.Host, ref.Tag
	slog.Info("resolved repository", "owner", owner, "repo", repo, "host", host, "tag", tag)

	cfg, err := config.Load(cfgViper)
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}
	osName, arch := platformFor(cfg)

	client, err := newGitHubClient(host)
	if err != nil {
		return err
	}
	cds := cooldownSettings(cmd, cfg)
	resolver := resolve.New(client, cds)
	var resolution resolve.Resolution
	if tag != "" {
		resolution, err = resolver.Tag(host, owner, repo, tag)
	} else {
		resolution, err = resolver.Latest(host, owner, repo)
	}
	if err != nil {
		return err
	}
	rel := resolution.Release
	owner, repo = canonicalRepoName(owner, repo, rel)

	out := cmd.OutOrStdout()
	textOutput := format == "text"
	if textOutput {
		if err := writeReleaseHeading(out, owner, repo, tag, resolution); err != nil {
			return err
		}
	}

	req := pipeline.Request{
		Client:    client,
		Host:      host,
		Owner:     owner,
		Repo:      repo,
		Release:   rel,
		OS:        osName,
		Arch:      arch,
		InstallAs: installAs,
	}
	if downloadOnly {
		req.Until = pipeline.Downloaded
	}
	p := newPipeline(cfg, h, cds)
	progress := &progressPrinter{w: out}
	if textOutput {
		p.Progress = progress.step
	}
	result, err := p.Run(req)
	if err != nil {
		return err
	}
	if progress.err != nil {
		return progress.err
	}

	if !textOutput {
		report := newRootResult(owner, repo, tag, resolution, result, downloadOnly)
		if !downloadOnly {
			report.HistoryPath = h.Path()
		}
		if err := outputRootResult(out, report); err != nil {
			return err
		}
		return writeUntrackedNotes(cmd.ErrOrStderr(), result.Recorded)
	}

	if downloadOnly {
		if _, err := fmt.Fprintf(out, "Downloaded to %s\n", result.DownloadPath); err != nil {
			return fmt.Errorf("writing download-only result: %w", err)
		}
		return nil
	}
	paths := make([]string, len(result.Binaries))
	for i, bin := range result.Binaries {
		paths[i] = bin.InstallPath
	}
	if _, err := fmt.Fprintf(out, "\nHistory updated: %s %s -> %s\n", result.Recorded.Package.Label(), rel.TagName, strings.Join(paths, ", ")); err != nil {
		return fmt.Errorf("writing history update message: %w", err)
	}
	if _, err := fmt.Fprintf(out, "Review the release notes: %s\n", githubReleasePageURL(host, owner, repo, rel)); err != nil {
		return fmt.Errorf("writing release notes message: %w", err)
	}
	return writeUntrackedNotes(cmd.ErrOrStderr(), result.Recorded)
}

// platformFor returns the OS and architecture Assets must match: the
// configured overrides, or the running platform.
func platformFor(cfg *config.AppConfig) (osName, arch string) {
	detected := platform.Detect()
	osName, arch = detected.OS, detected.Arch
	if cfg.AssetPreferences.OS != "" {
		osName = platform.NormalizeOS(cfg.AssetPreferences.OS)
	}
	if cfg.AssetPreferences.Arch != "" {
		arch = platform.NormalizeArch(cfg.AssetPreferences.Arch)
	}
	return osName, arch
}

// writeReleaseHeading names the Release about to be installed and, when it
// is not the one asked for, why.
func writeReleaseHeading(w io.Writer, owner, repo, tag string, resolution resolve.Resolution) error {
	rel := resolution.Release
	lines := []string{fmt.Sprintf("Fetching %s release for %s/%s...", cmp.Or(tag, "latest"), owner, repo)}
	if tag != "" && rel.TagName != tag {
		lines = append(lines, fmt.Sprintf("  tag %s not found, using %s", tag, rel.TagName))
	}
	if skipped := resolution.Fallback; skipped != nil {
		lines = append(lines, "  "+fallbackMessage(skipped, rel.TagName))
	}
	lines = append(lines, fmt.Sprintf("  Release: %s (%s)", rel.DisplayName(), rel.TagName), "")
	for _, line := range lines {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return fmt.Errorf("writing release heading: %w", err)
		}
	}
	return nil
}

// newRootResult builds the JSON report of an install from its Result.
func newRootResult(owner, repo, tag string, resolution resolve.Resolution, r pipeline.Result, downloadOnly bool) rootCommandResult {
	report := rootCommandResult{
		Owner:           owner,
		Repo:            repo,
		RequestedTag:    tag,
		ReleaseTag:      resolution.Release.TagName,
		ReleaseName:     resolution.Release.DisplayName(),
		Asset:           r.Asset,
		DownloadPath:    r.DownloadPath,
		DownloadSize:    r.DownloadSize,
		Extracted:       r.ExtractDir != "",
		ExtractDir:      r.ExtractDir,
		DownloadOnly:    downloadOnly,
		DownloadRemoved: r.DownloadRemoved,
		Untracked:       r.Recorded.Untracked,
	}
	for _, bin := range r.Binaries {
		report.Binaries = append(report.Binaries, bin.Name)
		report.Installed = append(report.Installed, bin.InstallPath)
	}
	if skipped := resolution.Fallback; skipped != nil {
		report.Cooldown = &cooldownReport{
			Days:           skipped.CooldownDays,
			SkippedTag:     skipped.Tag,
			SkippedAgeDays: skipped.AgeDays,
		}
	}
	return report
}

// writeUntrackedNotes tells the user about binaries from the previous install
// that are no longer tracked. History holds one record per Package, so a
// reinstall that installs different binaries stops tracking the old ones.
func writeUntrackedNotes(w io.Writer, recorded history.Recorded) error {
	for _, path := range recorded.Untracked {
		if _, err := fmt.Fprintf(w, "Note: %s from the previous %s install (%s) is no longer tracked; it was left in place\n", path, recorded.Package.Label(), recorded.Previous.Tag); err != nil {
			return fmt.Errorf("writing untracked binary note: %w", err)
		}
	}
	return nil
}

func normalizeOutputFormat(format string) (string, error) {
	switch strings.ToLower(format) {
	case "", "text":
		return "text", nil
	case "json":
		return "json", nil
	default:
		return "", fmt.Errorf("unsupported output format %q: use text or json", format)
	}
}

func outputRootResult(w io.Writer, result rootCommandResult) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(result)
}
