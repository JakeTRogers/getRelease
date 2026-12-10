package cmd

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/github"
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
	listCmd.Flags().StringP("owner", "o", "", "GitHub owner/org name")
	listCmd.Flags().StringP("repo", "r", "", "GitHub repository name")
	listCmd.Flags().StringP("url", "u", "", "GitHub repository URL (https or git@host:owner/repo)")
	listCmd.Flags().String("host", "", hostFlagUsage)
	listCmd.Flags().StringP("tag", "t", "", "list assets for this release tag instead of listing releases")
	listCmd.Flags().IntP("limit", "l", 30, "number of releases to show")
	listCmd.Flags().String("format", "text", "output format: text, json")

	listCmd.MarkFlagsMutuallyExclusive("url", "owner")
	listCmd.MarkFlagsMutuallyExclusive("url", "repo")
	listCmd.MarkFlagsMutuallyExclusive("url", "host")
	listCmd.ValidArgsFunction = completeRepoArg
	registerOwnerRepoHistoryCompletions(listCmd, false)
	mustRegisterFlagCompletion(listCmd, "format", completeOutputFormatValues)

	rootCmd.AddCommand(listCmd)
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
	format, err = normalizeOutputFormat(format)
	if err != nil {
		return err
	}

	client, err := newGitHubClient(host)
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

	if format == "json" {
		if releases == nil {
			releases = []github.Release{}
		}
		return outputJSON(cmd, releases)
	}

	if len(releases) == 0 {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "No releases found for %s/%s\n", owner, repo); err != nil {
			return fmt.Errorf("writing empty releases message: %w", err)
		}
		return nil
	}

	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Releases for %s/%s:\n\n", owner, repo); err != nil {
		return fmt.Errorf("writing releases heading: %w", err)
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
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
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "\nBrowse releases: %s\n", githubRepoReleasesURL(host, owner, repo)); err != nil {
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

	if format == "json" {
		assets := release.Assets
		if assets == nil {
			assets = []github.Asset{}
		}
		return outputJSON(cmd, assets)
	}

	if len(release.Assets) == 0 {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Release %s has no downloadable assets\n", tag); err != nil {
			return fmt.Errorf("writing empty assets message: %w", err)
		}
		return nil
	}

	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Assets for %s/%s %s:\n\n", owner, repo, release.DisplayName()); err != nil {
		return fmt.Errorf("writing assets heading: %w", err)
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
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
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "\nBrowse this release: %s\n", githubReleasePageURL(host, owner, repo, release)); err != nil {
		return fmt.Errorf("writing assets footer: %w", err)
	}
	return nil
}

func outputJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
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
