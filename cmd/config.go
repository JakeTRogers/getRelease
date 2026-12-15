package cmd

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"go.yaml.in/yaml/v3"

	"github.com/JakeTRogers/getRelease/v2/internal/status"
)

// configCmd is the parent for configuration management subcommands.
var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Manage configuration",
}

var configShowCmd = &cobra.Command{
	Use:   "show",
	Short: "Display effective configuration",
	RunE: func(cmd *cobra.Command, _ []string) error {
		format, _ := cmd.Flags().GetString("format")
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		settings := cfg.Show()
		return render(cmd.OutOrStdout(), format, settings, func(w io.Writer) error {
			out, err := yaml.Marshal(settings)
			if err != nil {
				return fmt.Errorf("marshaling config to yaml: %w", err)
			}
			if _, err := fmt.Fprintln(w, string(out)); err != nil {
				return fmt.Errorf("writing yaml config output: %w", err)
			}
			return nil
		})
	},
}

var configGetCmd = &cobra.Command{
	Use:   "get <key>",
	Short: "Get a specific config value",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		val, err := cfg.Get(args[0])
		if err != nil {
			return err
		}
		// Groups and lists print as YAML, like `config show`, rather than in
		// Go's map[...] and [...] syntax.
		if kind := reflect.ValueOf(val).Kind(); kind == reflect.Map || kind == reflect.Slice {
			out, err := yaml.Marshal(val)
			if err != nil {
				return fmt.Errorf("marshaling config value to yaml: %w", err)
			}
			if _, err := cmd.OutOrStdout().Write(out); err != nil {
				return fmt.Errorf("writing config value: %w", err)
			}
			return nil
		}
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), val); err != nil {
			return fmt.Errorf("writing config value: %w", err)
		}
		return nil
	},
}

var configSetCmd = &cobra.Command{
	Use:   "set <key> <value>",
	Short: "Set a config value",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		store, err := openConfig()
		if err != nil {
			return err
		}
		change, err := store.Set(args[0], args[1])
		if err != nil {
			return err
		}

		note := ""
		if change.Normalized {
			note = fmt.Sprintf(" (normalized from %q)", args[1])
		}
		if err := printStatus(cmd.OutOrStdout(), status.Configured, "Set %s = %s%s", change.Key, formatConfigValue(change.Value), note); err != nil {
			return fmt.Errorf("writing config set confirmation: %w", err)
		}
		return nil
	},
}

// formatConfigValue returns a config value as `config set` confirms it: a
// list as the JSON array `config set` accepts, anything else as it is.
func formatConfigValue(value any) string {
	list, ok := value.([]string)
	if !ok {
		return fmt.Sprint(value)
	}
	quoted := make([]string, len(list))
	for i, entry := range list {
		quoted[i] = strconv.Quote(entry)
	}
	return "[" + strings.Join(quoted, ",") + "]"
}

var configEditCmd = &cobra.Command{
	Use:   "edit",
	Short: "Open config file in $VISUAL or $EDITOR",
	RunE: func(cmd *cobra.Command, _ []string) error {
		store, err := openConfig()
		if err != nil {
			return err
		}
		cfgPath := store.Path()

		if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
			return fmt.Errorf("creating config directory: %w", err)
		}

		if _, err := os.Stat(cfgPath); os.IsNotExist(err) {
			if err := os.WriteFile(cfgPath, []byte{}, 0o600); err != nil {
				return fmt.Errorf("creating config file: %w", err)
			}
		}

		return openInEditor(cfgPath)
	},
}

// openInEditor opens path in the user's editor: $VISUAL, then $EDITOR, then
// vi (notepad on Windows). Editor arguments use shell quoting on Unix and
// native command-line quoting on Windows, as in EDITOR="code --wait".
func openInEditor(path string) error {
	editor := strings.TrimSpace(cmp.Or(os.Getenv("VISUAL"), os.Getenv("EDITOR")))
	if editor == "" {
		editor = "vi"
		if runtime.GOOS == "windows" {
			editor = "notepad"
		}
	}

	editorCmd, err := editorCommand(editor, path)
	if err != nil {
		return fmt.Errorf("preparing editor %q: %w", editor, err)
	}
	editorCmd.Stdin = os.Stdin
	editorCmd.Stdout = os.Stdout
	editorCmd.Stderr = os.Stderr

	if err := editorCmd.Run(); err != nil {
		return fmt.Errorf("running editor %q: %w", editor, err)
	}
	return nil
}

var configResetCmd = &cobra.Command{
	Use:   "reset [key]",
	Short: "Reset all or a specific key to defaults",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		store, err := openConfig()
		if err != nil {
			return err
		}
		if len(args) == 1 {
			key, err := store.Reset(args[0])
			if err != nil {
				return err
			}
			if err := printStatus(cmd.OutOrStdout(), status.Configured, "Reset %s to default", key); err != nil {
				return fmt.Errorf("writing config reset confirmation: %w", err)
			}
			return nil
		}

		// No key provided: remove config file
		cfgPath := store.Path()
		if _, err := os.Stat(cfgPath); errors.Is(err, fs.ErrNotExist) {
			if err := printStatus(cmd.OutOrStdout(), status.Skipped, "Config file does not exist: %s", cfgPath); err != nil {
				return fmt.Errorf("writing missing config message: %w", err)
			}
			return nil
		}

		force, _ := cmd.Flags().GetBool("force")
		ok, err := confirmDestructive(fmt.Sprintf("Delete the config file at %s?", cfgPath), force)
		if err != nil {
			return err
		}
		if !ok {
			if err := printStatus(cmd.OutOrStdout(), status.Skipped, "Aborted."); err != nil {
				return fmt.Errorf("writing reset abort message: %w", err)
			}
			return nil
		}

		if err := store.Remove(); err != nil {
			return err
		}

		if err := printStatus(cmd.OutOrStdout(), status.Configured, "Removed config file: %s", cfgPath); err != nil {
			return fmt.Errorf("writing removed config message: %w", err)
		}
		return nil
	},
}

var configPathCmd = &cobra.Command{
	Use:   "path",
	Short: "Print config file path",
	RunE: func(cmd *cobra.Command, _ []string) error {
		store, err := openConfig()
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), store.Path()); err != nil {
			return fmt.Errorf("writing config path: %w", err)
		}
		return nil
	},
}

func init() {
	addFormatFlag(configShowCmd, configShowFormats)

	configGetCmd.ValidArgsFunction = completeConfigKeyArg
	configSetCmd.ValidArgsFunction = completeConfigKeyArg
	configResetCmd.ValidArgsFunction = completeConfigKeyArg
	configResetCmd.Flags().Bool("force", false, "skip confirmation prompt when deleting the config file")

	configCmd.AddCommand(configShowCmd)
	configCmd.AddCommand(configGetCmd)
	configCmd.AddCommand(configSetCmd)
	configCmd.AddCommand(configEditCmd)
	configCmd.AddCommand(configResetCmd)
	configCmd.AddCommand(configPathCmd)

	rootCmd.AddCommand(configCmd)
}
