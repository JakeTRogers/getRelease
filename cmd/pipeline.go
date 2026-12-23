package cmd

import (
	"errors"
	"fmt"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/selector"
)

// promptChooser asks the user through the interactive prompts. It is cmd's
// packages.Prompts.
type promptChooser struct{}

func (promptChooser) Asset(label string, candidates []github.Asset) (int, error) {
	items := make([]string, len(candidates))
	for i, a := range candidates {
		items[i] = fmt.Sprintf("%s (%s)", a.Name, formatBytes(a.Size))
	}
	return selectItems(items, "Select an asset to download for "+label)
}

// Binaries asks which of found to install. Without a terminal it fails with
// a hint to use --binary rather than assuming an answer.
func (promptChooser) Binaries(found []string) ([]string, error) {
	all, err := confirmAction(fmt.Sprintf("Install all %d binaries?", len(found)), true)
	if errors.Is(err, selector.ErrNotInteractive) {
		return nil, fmt.Errorf("%w; use --binary to choose them without a prompt", err)
	}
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
