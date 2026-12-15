package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/status"
)

// option is one value an enum flag accepts.
type option struct {
	value       string
	description string
	// aliases are other spellings parsed as value; completion does not
	// offer them.
	aliases []string
}

// enum is the table of values a flag accepts. It is the one list its
// validation, error message, usage and completion read; its first option is
// the default.
type enum struct {
	// noun names the flag's value in errors, as in "invalid <noun>".
	noun    string
	options []option
}

const (
	formatText = "text"
	formatJSON = "json"
)

// outputFormats are the --format values of every command that prints text
// or JSON.
var outputFormats = enum{noun: "output format", options: []option{
	{value: formatText, description: "human-readable output", aliases: []string{""}},
	{value: formatJSON, description: "machine-readable JSON output"},
}}

// configShowFormats are config show's --format values. It has always
// printed YAML, so text is an alias for yaml.
var configShowFormats = enum{noun: "output format", options: []option{
	{value: "yaml", description: "YAML output", aliases: []string{"", formatText}},
	{value: formatJSON, description: "machine-readable JSON output"},
}}

// historyListSortKeys are history list's --sort values.
var historyListSortKeys = enum{noun: "sort value", options: []option{
	{value: historyListSortBinary, description: "sort by installed binary name"},
	{value: historyListSortOwner, description: "sort by repository owner"},
	{value: historyListSortRepo, description: "sort by repository name"},
	{value: historyListSortInstalled, description: "sort by installed date, oldest first"},
	{value: historyListSortUpdated, description: "sort by last update, oldest first"},
}}

// pinLevels are pin's --level values: the Pin levels History knows, each
// described as History describes it.
var pinLevels = func() enum {
	e := enum{noun: "pin level"}
	for _, level := range history.PinLevels() {
		e.options = append(e.options, option{value: string(level), description: level.Summary()})
	}
	return e
}()

// values returns the values e accepts, without aliases.
func (e enum) values() []string {
	values := make([]string, len(e.options))
	for i, o := range e.options {
		values[i] = o.value
	}
	return values
}

// parse returns the value s names, ignoring case and surrounding space.
func (e enum) parse(s string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(s))
	for _, o := range e.options {
		if normalized == o.value {
			return o.value, nil
		}
		if slices.Contains(o.aliases, normalized) {
			return o.value, nil
		}
	}
	values := e.values()
	list := strings.Join(values[:len(values)-1], ", ") + " or " + values[len(values)-1]
	return "", fmt.Errorf("invalid %s %q: use %s", e.noun, s, list)
}

// complete offers the values of e that start with toComplete. Use it as a
// cobra completion function.
func (e enum) complete(_ *cobra.Command, _ []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	var completions []cobra.Completion
	for _, o := range e.options {
		if matchesCompletion(o.value, toComplete) {
			completions = append(completions, cobra.CompletionWithDesc(o.value, o.description))
		}
	}
	return completions, cobra.ShellCompDirectiveNoFileComp
}

// enumFlag is a string flag that accepts only the values of its enum, stored
// in their canonical spelling.
type enumFlag struct {
	enum  enum
	value string
}

func (f *enumFlag) Set(s string) error {
	value, err := f.enum.parse(s)
	if err != nil {
		return err
	}
	f.value = value
	return nil
}

func (f *enumFlag) String() string { return f.value }

// Type is "string" so the flag reads back with GetString.
func (f *enumFlag) Type() string { return "string" }

// addEnumFlag registers the flag name on cmd, defaulting to e's first value,
// with e's validation and completion. usage is followed by e's values.
func addEnumFlag(cmd *cobra.Command, name, usage string, e enum) {
	cmd.Flags().Var(&enumFlag{enum: e, value: e.options[0].value}, name, usage+": "+strings.Join(e.values(), ", "))
	mustRegisterFlagCompletion(cmd, name, e.complete)
}

// addFormatFlag registers --format on cmd with the formats it supports.
func addFormatFlag(cmd *cobra.Command, formats enum) {
	addEnumFlag(cmd, "format", "output format", formats)
}

// render writes v to w as JSON when format is json, and otherwise calls
// text to write it as text. JSON is indented by two spaces and ends with a
// newline.
func render(w io.Writer, format string, v any, text func(io.Writer) error) error {
	if format != formatJSON {
		return text(w)
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("writing JSON output: %w", err)
	}
	return nil
}

// liveReport is the report of a command that works through a list, in the
// format the command was asked for. Text is written while the work happens,
// an item at a time; JSON is written once, when the work is over. A command's
// own report embeds it and adds what it says about each item.
type liveReport struct {
	out  io.Writer
	json bool
	// err is the first error writing text. Reporting an item cannot stop the
	// work, so it is kept for finish to return.
	err error
}

// status writes a status line to the report's output, keeping the first error.
func (r *liveReport) status(marker status.Marker, format string, args ...any) {
	r.statusTo(r.out, marker, format, args...)
}

// failedWithHint writes a status line about a file that could not be deleted,
// and under it hint, the command with which the user can do so, when there is
// one. verb names what that does: "remove" or "delete".
func (r *liveReport) failedWithHint(verb, hint, format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	if hint != "" {
		text += "\n  " + verb + " it yourself: " + hint
	}
	r.status(status.Failed, "%s", text)
}

// statusTo writes a status line to w, keeping the first error.
func (r *liveReport) statusTo(w io.Writer, marker status.Marker, format string, args ...any) {
	if r.err != nil {
		return
	}
	if err := printStatus(w, marker, format, args...); err != nil {
		r.err = fmt.Errorf("writing output: %w", err)
	}
}

// printfTo writes text to w, keeping the first error.
func (r *liveReport) printfTo(w io.Writer, format string, args ...any) {
	if r.err != nil {
		return
	}
	if _, err := fmt.Fprintf(w, format, args...); err != nil {
		r.err = fmt.Errorf("writing output: %w", err)
	}
}

// print writes each line to w, keeping the first error.
func (r *liveReport) print(w io.Writer, lines ...string) {
	for _, line := range lines {
		r.printfTo(w, "%s\n", line)
	}
}

// finish ends the report: as JSON it writes view, and as text it calls text
// to write whatever closes the report. It returns the first error writing any
// of the report.
func (r *liveReport) finish(view any, text func()) error {
	if r.json {
		return render(r.out, formatJSON, view, nil)
	}
	text()
	return r.err
}

// newTable returns the writer every table is aligned with. Write rows of
// tab-separated cells and Flush it.
func newTable(w io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
}
