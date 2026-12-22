package cmd

import (
	"fmt"
	"io"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/config"
	"github.com/JakeTRogers/getRelease/v2/internal/github"
)

var listCmd = &cobra.Command{
	Use:   "list [owner/repo[@tag] | URL]",
	Short: "List releases or assets for a GitHub repository",
	Long: `List the most recent releases for a repository, or list the
downloadable assets for a specific release tag.

Specify the repository as for the install command: owner/repo,
host/owner/repo, a repository URL, or the --owner and --repo or --url
flags. By default, the last 30 releases are shown. Use owner/repo@tag
or --tag to list assets for a specific release instead.`,
	SilenceUsage: true,
	Args:         validateRepoArgs,
	RunE:         runList,
}

func init() {
	addListFlags(listCmd)
	listCmd.ValidArgsFunction = completeRepoArg
	rootCmd.AddCommand(listCmd)
}

// addListFlags registers the list command's flags on cmd.
func addListFlags(cmd *cobra.Command) {
	addRepoFlags(cmd, "list assets for this release tag instead of listing releases")
	cmd.Flags().IntP("limit", "l", 30, "number of releases to show")
	addFormatFlag(cmd, outputFormats)
}

func runList(cmd *cobra.Command, args []string) error {
	// Listing installs nothing, so History only supplies a recorded host and
	// one that cannot be read is skipped.
	h, err := openHistory()
	if err != nil {
		slog.Debug("skipping history host lookup", "err", err)
		h = nil
	}
	ref, err := resolveRepo(cmd, args, h)
	if err != nil {
		return err
	}
	owner, repo, host, tag := ref.Owner, ref.Repo, ref.Host, ref.Tag

	format, _ := cmd.Flags().GetString("format")
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	client, err := newGitHubClient(host, config.Token.In(cfg), printWaits(cmd.ErrOrStderr()))
	if err != nil {
		return err
	}

	if tag != "" {
		return listAssets(cmd, client, host, owner, repo, tag, format)
	}
	return listReleases(cmd, client, host, owner, repo, format)
}

func listReleases(cmd *cobra.Command, client releaseClient, host, owner, repo, format string) error {
	limit, _ := cmd.Flags().GetInt("limit")

	releases, err := client.ListReleases(owner, repo, limit)
	if err != nil {
		return err
	}

	if releases == nil {
		releases = []github.Release{}
	}
	return render(cmd.OutOrStdout(), format, releases, func(w io.Writer) error {
		return writeReleases(w, host, owner, repo, releases)
	})
}

// writeReleases writes releases as a table.
func writeReleases(out io.Writer, host, owner, repo string, releases []github.Release) error {
	if len(releases) == 0 {
		if _, err := fmt.Fprintf(out, "No releases found for %s/%s\n", owner, repo); err != nil {
			return fmt.Errorf("writing empty releases message: %w", err)
		}
		return nil
	}

	if _, err := fmt.Fprintf(out, "Releases for %s/%s:\n\n", owner, repo); err != nil {
		return fmt.Errorf("writing releases heading: %w", err)
	}
	w := newTable(out)
	if _, err := fmt.Fprintln(w, "TAG\tNAME\tTYPE\tDATE\tASSETS"); err != nil {
		return fmt.Errorf("writing releases table header: %w", err)
	}
	for _, r := range releases {
		name := r.DisplayName()
		if name == r.TagName {
			name = ""
		}
		date := "-" // drafts are unpublished
		if !r.PublishedAt.IsZero() {
			date = r.PublishedAt.Format("2006-01-02")
		}
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\n", r.TagName, name, releaseType(r), date, len(r.Assets)); err != nil {
			return fmt.Errorf("writing release row %s: %w", r.TagName, err)
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "\nBrowse releases: %s\n", githubRepoReleasesURL(host, owner, repo)); err != nil {
		return fmt.Errorf("writing releases footer: %w", err)
	}
	return nil
}

// releaseType labels releases that `getRelease` does not install by default.
func releaseType(r github.Release) string {
	switch {
	case r.Draft:
		return "draft"
	case r.Prerelease:
		return "prerelease"
	default:
		return ""
	}
}

func listAssets(cmd *cobra.Command, client releaseClient, host, owner, repo, tag, format string) error {
	release, err := client.GetReleaseByTag(owner, repo, tag)
	if err != nil {
		return err
	}

	assets := release.Assets
	if assets == nil {
		assets = []github.Asset{}
	}
	return render(cmd.OutOrStdout(), format, assets, func(w io.Writer) error {
		return writeAssets(w, host, owner, repo, tag, release)
	})
}

// writeAssets writes the Assets of release as a table.
func writeAssets(out io.Writer, host, owner, repo, tag string, release *github.Release) error {
	if len(release.Assets) == 0 {
		if _, err := fmt.Fprintf(out, "Release %s has no downloadable assets\n", tag); err != nil {
			return fmt.Errorf("writing empty assets message: %w", err)
		}
		return nil
	}

	if _, err := fmt.Fprintf(out, "Assets for %s/%s %s:\n\n", owner, repo, release.DisplayName()); err != nil {
		return fmt.Errorf("writing assets heading: %w", err)
	}
	w := newTable(out)
	if _, err := fmt.Fprintln(w, "NAME\tSIZE"); err != nil {
		return fmt.Errorf("writing assets table header: %w", err)
	}
	for _, a := range release.Assets {
		if _, err := fmt.Fprintf(w, "%s\t%s\n", a.Name, formatBytes(a.Size)); err != nil {
			return fmt.Errorf("writing asset row %s: %w", a.Name, err)
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "\nBrowse this release: %s\n", githubReleasePageURL(host, owner, repo, release)); err != nil {
		return fmt.Errorf("writing assets footer: %w", err)
	}
	return nil
}

func formatBytes(b int64) string {
	const (
		kb = 1024
		mb = kb * 1024
		gb = mb * 1024
	)
	switch {
	case b >= gb:
		return fmt.Sprintf("%.1f GB", float64(b)/float64(gb))
	case b >= mb:
		return fmt.Sprintf("%.1f MB", float64(b)/float64(mb))
	case b >= kb:
		return fmt.Sprintf("%.1f KB", float64(b)/float64(kb))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
