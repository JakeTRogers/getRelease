package cmd

import (
	"fmt"
	"io"
	"time"

	"github.com/JakeTRogers/getRelease/internal/config"
	"github.com/JakeTRogers/getRelease/internal/github"
	"github.com/JakeTRogers/getRelease/internal/history"
	"github.com/JakeTRogers/getRelease/internal/pipeline"
	"github.com/JakeTRogers/getRelease/internal/resolve"
)

// newPipeline builds the install pipeline from the config, recording into h
// under the cooldown policy.
func newPipeline(cfg *config.AppConfig, h *history.History, cooldown resolve.Policy) pipeline.Pipeline {
	return pipeline.Pipeline{
		Installer:       newBinaryInstaller(cfg.InstallCommand),
		Chooser:         promptChooser{},
		History:         h,
		Cooldown:        cooldown,
		Now:             time.Now,
		DownloadDir:     cfg.DownloadDir,
		InstallDir:      cfg.InstallDir,
		Formats:         cfg.AssetPreferences.Formats,
		ExcludePatterns: cfg.AssetPreferences.ExcludePatterns,
		KeepDownloads:   cfg.KeepDownloads,
		AutoExtract:     cfg.AutoExtract,
	}
}

// promptChooser asks the user through the interactive prompts.
type promptChooser struct{}

func (promptChooser) Asset(candidates []github.Asset) (int, error) {
	items := make([]string, len(candidates))
	for i, a := range candidates {
		items[i] = fmt.Sprintf("%s (%s)", a.Name, formatBytes(a.Size))
	}
	return selectItems(items, "Select an asset to download")
}

func (promptChooser) Binaries(found []string) ([]string, error) {
	all, err := confirmAction(fmt.Sprintf("Install all %d binaries?", len(found)), true)
	if err != nil {
		return nil, err
	}
	if all {
		return found, nil
	}
	idx, err := selectItems(found, "Select a binary to install")
	if err != nil {
		return nil, err
	}
	return found[idx : idx+1], nil
}

// assetChoiceNotes says why each way of choosing picked the Asset.
var assetChoiceNotes = map[pipeline.AssetChoice]string{
	pipeline.OnlyMatch: "auto-selected, single match",
	pipeline.Preferred: "auto-selected, preferred match",
	pipeline.Recorded:  "same asset as the installed release",
	pipeline.Prompted:  "selected",
}

// progressPrinter prints each step of the install pipeline as it happens.
// A step cannot fail the pipeline, so the first write error is kept for the
// caller to return once Run is done.
type progressPrinter struct {
	w   io.Writer
	err error
}

// step prints one step. Use it as pipeline.Pipeline.Progress.
func (p *progressPrinter) step(s pipeline.Step) {
	var line string
	switch s.Kind {
	case pipeline.StepAsset:
		line = fmt.Sprintf("  -> %s (%s, %s)", s.Asset.Name, formatBytes(s.Asset.Size), assetChoiceNotes[s.AssetChoice])
	case pipeline.StepDownloading:
		line = fmt.Sprintf("Downloading %s...", s.Asset.Name)
	case pipeline.StepDownloaded:
		line = fmt.Sprintf("  Downloaded %s", formatBytes(s.Size))
	case pipeline.StepExtracted:
		line = "  Extracted to " + s.Path
	case pipeline.StepInstalling:
		line = fmt.Sprintf("  Installing %s -> %s", s.Binary.Name, s.Binary.InstallPath)
	case pipeline.StepRemoved:
		line = "  Removed download directory " + s.Path
	default:
		return
	}
	if p.err != nil {
		return
	}
	if _, err := fmt.Fprintln(p.w, line); err != nil {
		p.err = fmt.Errorf("writing install progress: %w", err)
	}
}
