package cmd

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/selector"
)

func TestPromptChooser(t *testing.T) {
	tests := []struct {
		name       string
		confirmAll bool
		selectErr  error
		want       []string
		wantErr    error
	}{
		{name: "all Binaries confirmed", confirmAll: true, want: []string{"tool", "toolctl"}},
		{name: "one Binary selected", want: []string{"toolctl"}},
		{name: "cancelled selection", selectErr: selector.ErrCancelled, wantErr: selector.ErrCancelled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTestCommandDeps(t, nil)
			confirmAction = func(string, bool) (bool, error) { return tt.confirmAll, nil }
			var prompts []string
			selectItems = func(items []string, prompt string) (int, error) {
				prompts = append(prompts, prompt)
				return 1, tt.selectErr
			}

			got, err := promptChooser{}.Binaries([]string{"tool", "toolctl"})
			if !errors.Is(err, tt.wantErr) || !slices.Equal(got, tt.want) {
				t.Fatalf("Binaries() = %v, %v; want %v, %v", got, err, tt.want, tt.wantErr)
			}
			if tt.confirmAll != (len(prompts) == 0) {
				t.Fatalf("selection prompts = %v, want one only when not installing all", prompts)
			}
		})
	}
}

// TestPromptChooserNamesTheBinaryFlagWithoutATerminal checks that when the
// question which Binaries to install cannot be asked, the error says how to
// choose them without it.
func TestPromptChooserNamesTheBinaryFlagWithoutATerminal(t *testing.T) {
	useTestCommandDeps(t, nil)
	confirmAction = func(string, bool) (bool, error) { return false, selector.ErrNotInteractive }

	_, err := promptChooser{}.Binaries([]string{"tool", "toolctl"})
	if !errors.Is(err, selector.ErrNotInteractive) || !strings.Contains(err.Error(), "--binary") {
		t.Fatalf("Binaries() error = %v, want %v naming --binary", err, selector.ErrNotInteractive)
	}
}

func TestPromptChooserAssetShowsSizes(t *testing.T) {
	useTestCommandDeps(t, nil)
	var items []string
	selectItems = func(got []string, _ string) (int, error) {
		items = got
		return 1, nil
	}

	idx, err := promptChooser{}.Asset("cli/tool", []github.Asset{{Name: "a.tar.gz", Size: 2048}, {Name: "b.tar.gz", Size: 1024}})
	if err != nil || idx != 1 {
		t.Fatalf("Asset() = %d, %v; want 1", idx, err)
	}
	if want := []string{"a.tar.gz (2.0 KB)", "b.tar.gz (1.0 KB)"}; !slices.Equal(items, want) {
		t.Fatalf("Asset() items = %v, want %v", items, want)
	}
}
