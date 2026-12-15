package cmd

import (
	"fmt"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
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
