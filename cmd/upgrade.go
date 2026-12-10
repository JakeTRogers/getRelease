package cmd

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/internal/archive"
	"github.com/JakeTRogers/getRelease/internal/config"
	"github.com/JakeTRogers/getRelease/internal/github"
	"github.com/JakeTRogers/getRelease/internal/history"
	"github.com/JakeTRogers/getRelease/internal/platform"
	"github.com/JakeTRogers/getRelease/internal/resolve"
	"github.com/JakeTRogers/getRelease/internal/selector"
	"github.com/JakeTRogers/getRelease/internal/semver"
)

var upgradeCmd = &cobra.Command{
	Use:   "upgrade [<target> | --owner <owner> --repo <repo> [--host <host>] | --all]",
	Short: "Upgrade a previously installed binary",
	Long: `Upgrade a previously installed Package using install history, or use --all to upgrade every installed Package still present on disk.

The target is an installed binary name, owner/repo, or host/owner/repo; --owner and --repo, with --host when needed, select it instead. When the same owner/repo is installed from several hosts, name its host.`,
	Args: validateUpgradeArgs,
	RunE: runUpgrade,
}

type upgradeMapping struct {
	src  string
	dst  string
	name string // binary path within the new payload, recorded in history
	bin  history.Binary
}

func init() {
	addTargetFlags(upgradeCmd)
	upgradeCmd.Flags().Bool("all", false, "upgrade all installed packages still present on disk")
	upgradeCmd.Flags().Bool("dry-run", false, "show what would be upgraded")
	upgradeCmd.Flags().Int("cooldown", 0, "minimum release age in days (overrides config; 0 disables)")
	upgradeCmd.ValidArgsFunction = completeInstalledUpgradeTargets
	registerOwnerRepoHistoryCompletions(upgradeCmd, true)
	rootCmd.AddCommand(upgradeCmd)
}

func validateUpgradeArgs(cmd *cobra.Command, args []string) error {
	upgradeAll, _ := cmd.Flags().GetBool("all")
	if !upgradeAll {
		return validateTargetArgs(cmd, args)
	}

	if len(args) != 0 {
		return errors.New("--all does not take a target argument")
	}
	for _, flag := range []string{"owner", "repo", "host"} {
		if value, _ := cmd.Flags().GetString(flag); value != "" {
			return errors.New("--all cannot be combined with --owner, --repo or --host")
		}
	}
	return nil
}

func runUpgrade(cmd *cobra.Command, args []string) error {
	upgradeAll, _ := cmd.Flags().GetBool("all")
	dryRun, _ := cmd.Flags().GetBool("dry-run")

	cfg, err := config.Load(cfgViper)
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}
	cds := cooldownSettings(cmd, cfg)

	if upgradeAll {
		h, err := openHistory()
		if err != nil {
			return err
		}
		return runUpgradeAll(cmd, h, cfg, dryRun, cds)
	}

	h, pkg, err := openTargetPackage(cmd, args)
	if err != nil {
		return err
	}
	_, err = upgradeRecord(cmd, h, cfg, pkg, dryRun, cds)
	return err
}

func runUpgradeAll(cmd *cobra.Command, h *history.History, cfg *config.AppConfig, dryRun bool, cds resolve.Settings) error {
	pkgs := h.Installed()
	skippedMissing := len(h.Packages()) - len(pkgs)
	if len(pkgs) == 0 {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), "No installed history records found."); err != nil {
			return fmt.Errorf("writing empty upgrade history message: %w", err)
		}
		return nil
	}

	var changed int
	var unchanged int
	var failed int
	var failures []string

	for _, pkg := range pkgs {
		label := pkg.Label()
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "==> %s\n", label); err != nil {
			return fmt.Errorf("writing upgrade header for %s: %w", label, err)
		}

		upgraded, err := upgradeRecord(cmd, h, cfg, pkg, dryRun, cds)
		if errors.Is(err, selector.ErrCancelled) {
			// The user cancelled a prompt: stop rather than move on to the
			// remaining packages.
			return err
		}
		if err != nil {
			failed++
			failures = append(failures, fmt.Sprintf("%s: %v", label, err))
			if _, writeErr := fmt.Fprintf(cmd.ErrOrStderr(), "Failed upgrading %s: %v\n", label, err); writeErr != nil {
				return fmt.Errorf("writing upgrade failure for %s: %w", label, writeErr)
			}
			if _, writeErr := fmt.Fprintln(cmd.OutOrStdout()); writeErr != nil {
				return fmt.Errorf("writing upgrade separator: %w", writeErr)
			}
			continue
		}

		if upgraded {
			changed++
		} else {
			unchanged++
		}
		if _, err := fmt.Fprintln(cmd.OutOrStdout()); err != nil {
			return fmt.Errorf("writing upgrade separator: %w", err)
		}
	}

	action := "upgraded"
	if dryRun {
		action = "would upgrade"
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Summary: %d checked, %d %s, %d unchanged, %d skipped (missing), %d failed\n", len(pkgs), changed, action, unchanged, skippedMissing, failed); err != nil {
		return fmt.Errorf("writing upgrade summary: %w", err)
	}

	if failed > 0 {
		return fmt.Errorf("upgrade --all completed with failures:\n%s", strings.Join(failures, "\n"))
	}

	return nil
}

// upgradeRecord upgrades the Package rec and records the upgrade in h. It
// reports whether rec was (or, in a dry run, would be) upgraded.
func upgradeRecord(cmd *cobra.Command, h *history.History, cfg *config.AppConfig, rec history.Package, dryRun bool, cds resolve.Settings) (bool, error) {
	owner := rec.Owner
	repo := rec.Repo
	label := rec.Label()

	// Target the host the package was originally installed from (empty
	// means github.com).
	client, err := newGitHubClient(rec.Host)
	if err != nil {
		return false, err
	}
	resolver := resolve.New(client, cds)
	release, unchanged, err := resolveUpgradeRelease(cmd.OutOrStdout(), resolver, rec)
	if err != nil {
		return false, err
	}
	if unchanged {
		return false, nil
	}

	// Find candidate asset: prefer exact name match
	var chosen github.Asset
	if rec.Asset.Name != "" {
		for _, a := range release.Assets {
			if a.Name == rec.Asset.Name {
				chosen = a
				break
			}
		}
	}

	if chosen.Name == "" {
		// Fallback to platform matching using recorded OS/Arch and user prefs
		prefs := cfg.AssetPreferences
		candidates := platform.MatchAssets(release.Assets, rec.OS, rec.Arch, prefs.Formats, prefs.ExcludePatterns)
		bestAsset, uniqueBest := platform.BestAsset(candidates, rec.OS, prefs.Formats)
		if len(candidates) == 0 {
			return false, fmt.Errorf("no matching assets found in release %s for %s", release.TagName, label)
		}
		if len(candidates) == 1 || uniqueBest {
			chosen = bestAsset
		} else {
			items := make([]string, len(candidates))
			for i, a := range candidates {
				items[i] = fmt.Sprintf("%s (%s)", a.Name, formatBytes(a.Size))
			}
			idx, err := selectItems(items, "Select an asset to upgrade:")
			if err != nil {
				return false, err
			}
			chosen = candidates[idx]
		}
	}

	if err := resolver.CheckAsset(rec.Host, owner, release, chosen); err != nil {
		return false, err
	}

	// Dry-run: show what would happen
	if dryRun {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Would upgrade %s from %s to %s\n", label, rec.Tag, release.TagName); err != nil {
			return false, fmt.Errorf("writing dry-run upgrade summary: %w", err)
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Asset: %s (%s)\n", chosen.Name, formatBytes(chosen.Size)); err != nil {
			return false, fmt.Errorf("writing dry-run asset summary: %w", err)
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Download URL: %s\n", chosen.DownloadURL); err != nil {
			return false, fmt.Errorf("writing dry-run download URL: %w", err)
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Review the release notes: %s\n", githubReleasePageURL(rec.Host, owner, repo, release)); err != nil {
			return false, fmt.Errorf("writing dry-run release notes link: %w", err)
		}
		return true, nil
	}

	// Prepare download workspace
	workDir, err := newWorkDir(cfg.DownloadDir, repo)
	if err != nil {
		return false, err
	}

	destPath := filepath.Join(workDir, chosen.Name)
	slog.Info("downloading asset", "url", chosen.DownloadURL, "dest", destPath)
	n, err := client.DownloadAsset(chosen, destPath)
	if err != nil {
		return false, fmt.Errorf("download asset: %w", err)
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Downloaded %s (%s)\n", chosen.Name, formatBytes(n)); err != nil {
		return false, fmt.Errorf("writing download summary: %w", err)
	}

	var extractedDir string
	if archive.IsArchive(chosen.Name) {
		extractedDir = filepath.Join(workDir, extractedDirName)
		if err := archive.Extract(destPath, extractedDir); err != nil {
			return false, fmt.Errorf("extracting archive: %w", err)
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Extracted to %s\n", extractedDir); err != nil {
			return false, fmt.Errorf("writing extraction summary: %w", err)
		}
	}

	// Map recorded binaries to files in the download/extracted payload
	var maps []upgradeMapping
	var missing []string

	if extractedDir != "" {
		found, err := archive.FindBinaries(extractedDir)
		if err != nil {
			return false, fmt.Errorf("scanning extracted files: %w", err)
		}
		maps, missing = buildArchiveUpgradeMappings(rec, chosen.Name, release.TagName, extractedDir, found)
	} else {
		if err := checkRawAssetExecutable(destPath, chosen.Name); err != nil {
			return false, err
		}
		maps, missing = buildSingleAssetUpgradeMappings(rec, chosen, destPath)
	}

	if len(missing) > 0 {
		return false, fmt.Errorf("release %s for %s is missing recorded binaries: %s", release.TagName, label, strings.Join(missing, ", "))
	}

	if len(maps) == 0 {
		return false, fmt.Errorf("no binaries found to install for %s", label)
	}

	installer := newBinaryInstaller(cfg.InstallCommand)
	for _, m := range maps {
		slog.Info("installing binary", "source", m.src, "target", m.dst)
		if err := installer.Install(m.src, m.dst); err != nil {
			return false, fmt.Errorf("installing %s -> %s: %w", m.src, m.dst, err)
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Installed %s -> %s\n", m.src, m.dst); err != nil {
			return false, fmt.Errorf("writing install summary: %w", err)
		}
	}

	// Update history record. Binary names are refreshed so the next upgrade
	// matches against this release's payload rather than the original one.
	binaries := make([]history.Binary, 0, len(maps))
	for _, m := range maps {
		bin := m.bin
		bin.Name = m.name
		binaries = append(binaries, bin)
	}
	if _, err := h.RecordInstall(history.Install{
		Host:     rec.Host,
		Owner:    owner,
		Repo:     repo,
		Tag:      release.TagName,
		Asset:    history.AssetInfo{Name: chosen.Name, URL: chosen.DownloadURL},
		Binaries: binaries,
		OS:       rec.OS,
		Arch:     rec.Arch,
	}); err != nil {
		return false, fmt.Errorf("updating history: %w", err)
	}
	if err := h.Save(); err != nil {
		return false, fmt.Errorf("saving history: %w", err)
	}

	if !cfg.KeepDownloads && removeWorkDir(workDir) {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Removed download directory %s\n", workDir); err != nil {
			return false, fmt.Errorf("writing download cleanup message: %w", err)
		}
	}

	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Upgraded %s to %s\n", label, release.TagName); err != nil {
		return false, fmt.Errorf("writing upgrade completion: %w", err)
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Review the release notes: %s\n", githubReleasePageURL(rec.Host, owner, repo, release)); err != nil {
		return false, fmt.Errorf("writing release notes link: %w", err)
	}
	return true, nil
}

// resolveUpgradeRelease resolves the Release to upgrade rec to and reports
// the decision on w. It returns unchanged when rec stays at its Release.
func resolveUpgradeRelease(w io.Writer, resolver resolve.Resolver, rec history.Package) (release *github.Release, unchanged bool, err error) {
	resolution, err := resolver.Upgrade(rec)
	if err != nil {
		return nil, false, err
	}

	if rec.PinLevel != history.PinNone {
		// Pin levels other than patch have already proved semver-parsable;
		// a patch pin's summary does not use the version.
		version, _ := semver.Parse(rec.Tag)
		slog.Info("pin policy active", "owner", rec.Owner, "repo", rec.Repo, "level", rec.PinLevel, "tag", rec.Tag, "allowance", pinAllowanceDescription(rec.PinLevel, version))
		if _, err := fmt.Fprintln(w, pinPolicySummary(rec.PinLevel, rec.Tag, version)); err != nil {
			return nil, false, fmt.Errorf("writing pin policy message: %w", err)
		}
	}

	if u := resolution.Unchanged; u != nil {
		if msg := unchangedMessage(rec.Tag, u); msg != "" {
			if _, err := fmt.Fprintln(w, msg); err != nil {
				return nil, false, fmt.Errorf("writing unchanged upgrade message: %w", err)
			}
		}
		return nil, true, nil
	}

	if skipped := resolution.Fallback; skipped != nil {
		if _, err := fmt.Fprintln(w, fallbackMessage(skipped, resolution.Release.TagName)); err != nil {
			return nil, false, fmt.Errorf("writing cooldown fallback message: %w", err)
		}
	}
	return resolution.Release, false, nil
}

// unchangedMessage explains why a Package at currentTag is not upgraded, or
// returns "" when the pin policy summary already says it.
func unchangedMessage(currentTag string, u *resolve.Unchanged) string {
	switch u.Reason {
	case resolve.AlreadyLatest:
		return fmt.Sprintf("Already at latest version (%s)", currentTag)
	case resolve.NewerThanLatest:
		return fmt.Sprintf("Installed %s is newer than the latest release (%s); not downgrading", currentTag, u.Latest)
	case resolve.NewestEligible:
		return fmt.Sprintf("latest %s is in the %d-day cooldown; already at newest eligible version (%s)", u.Latest, u.CooldownDays, currentTag)
	case resolve.NoNewerAllowed:
		if u.BlockedByCooldown > 0 {
			return fmt.Sprintf("no newer eligible release found (%d blocked by %d-day cooldown)", u.BlockedByCooldown, u.CooldownDays)
		}
		return "no newer eligible release found"
	default:
		return ""
	}
}

// buildArchiveUpgradeMappings maps each recorded binary to a file in the new
// release payload by exact recorded path, basename, then suggested install name.
// Only if those fail is the installed alias tried as a basename, then as a
// suggested install name. Suggested names strip platform and version suffixes.
func buildArchiveUpgradeMappings(rec history.Package, assetName, tag, extractedDir string, found []string) ([]upgradeMapping, []string) {
	byPath := make(map[string]string, len(found))
	byBase := make(map[string]string, len(found))
	byInstallName := make(map[string]string, len(found))
	for _, rel := range found {
		byPath[rel] = rel
		addUpgradeCandidate(byBase, filepath.Base(rel), rel)
		addUpgradeCandidate(byInstallName, platform.SuggestInstallName(rec.Repo, assetName, rel, rec.OS, rec.Arch, tag), rel)
	}

	maps := make([]upgradeMapping, 0, len(rec.Binaries))
	missing := make([]string, 0)
	for _, bin := range rec.Binaries {
		var recordedBase, recordedInstallName string
		if bin.Name != "" {
			recordedBase = filepath.Base(bin.Name)
			recordedInstallName = platform.SuggestInstallName(rec.Repo, rec.Asset.Name, bin.Name, rec.OS, rec.Arch, rec.Tag)
		}

		rel, ok := lookupUpgradeSource(byPath, bin.Name)
		if !ok {
			rel, ok = lookupUpgradeSource(byBase, recordedBase)
		}
		if !ok {
			rel, ok = lookupUpgradeSource(byInstallName, recordedInstallName)
		}
		if !ok {
			rel, ok = lookupUpgradeSource(byBase, bin.InstalledAs)
		}
		if !ok {
			rel, ok = lookupUpgradeSource(byInstallName, bin.InstalledAs)
		}
		if !ok {
			missing = append(missing, bin.DisplayName())
			continue
		}
		maps = append(maps, upgradeMapping{src: filepath.Join(extractedDir, rel), dst: bin.InstallPath, name: rel, bin: bin})
	}

	return maps, missing
}

// buildSingleAssetUpgradeMappings maps a non-archive asset, which is itself
// the binary, onto the recorded binaries. A single recorded binary is replaced
// whatever the asset is called, since asset names often embed the version
// (e.g. shfmt_v3.10.0_linux_amd64); otherwise the names must match.
func buildSingleAssetUpgradeMappings(rec history.Package, chosen github.Asset, destPath string) ([]upgradeMapping, []string) {
	if len(rec.Binaries) == 1 {
		bin := rec.Binaries[0]
		return []upgradeMapping{{src: destPath, dst: bin.InstallPath, name: chosen.Name, bin: bin}}, nil
	}

	maps := make([]upgradeMapping, 0, len(rec.Binaries))
	missing := make([]string, 0)
	for _, bin := range rec.Binaries {
		if bin.Name == chosen.Name || bin.InstalledAs == chosen.Name {
			maps = append(maps, upgradeMapping{src: destPath, dst: bin.InstallPath, name: chosen.Name, bin: bin})
			continue
		}
		missing = append(missing, bin.DisplayName())
	}

	return maps, missing
}

// addUpgradeCandidate records rel under name, keeping the shallower path when
// two payload files share a name.
func addUpgradeCandidate(lookup map[string]string, name, rel string) {
	if existing, ok := lookup[name]; ok {
		lookup[name] = cmp.Or(preferredUpgradePath(rel, existing), existing)
		return
	}
	lookup[name] = rel
}

func lookupUpgradeSource(lookup map[string]string, names ...string) (string, bool) {
	for _, name := range names {
		if name == "" {
			continue
		}
		if rel, ok := lookup[name]; ok {
			return rel, true
		}
	}
	return "", false
}

func preferredUpgradePath(candidate, existing string) string {
	currentDepth := strings.Count(existing, string(os.PathSeparator))
	candidateDepth := strings.Count(candidate, string(os.PathSeparator))
	if candidateDepth < currentDepth {
		return candidate
	}
	return ""
}
