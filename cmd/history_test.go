package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/history/historytest"
	"github.com/JakeTRogers/getRelease/v2/internal/selector"
)

func TestHistoryListEmpty(t *testing.T) {
	useTestCommandDeps(t, nil)
	resetHistoryListFlags(t)

	if err := historyListCmd.Flags().Set("format", "text"); err != nil {
		t.Fatalf("set format: %v", err)
	}

	var out bytes.Buffer
	historyListCmd.SetOut(&out)

	if err := historyListCmd.RunE(historyListCmd, nil); err != nil {
		t.Fatalf("history list error: %v", err)
	}
	if strings.TrimSpace(out.String()) != "⚪ No history records found." {
		t.Fatalf("history list output = %q, want empty message", out.String())
	}
}

func TestHistoryListEmptyJSON(t *testing.T) {
	useTestCommandDeps(t, nil)
	resetHistoryListFlags(t)

	if err := historyListCmd.Flags().Set("format", "json"); err != nil {
		t.Fatalf("set format: %v", err)
	}

	var out bytes.Buffer
	historyListCmd.SetOut(&out)

	if err := historyListCmd.RunE(historyListCmd, nil); err != nil {
		t.Fatalf("history list error: %v", err)
	}
	if got := strings.TrimSpace(out.String()); got != "[]" {
		t.Fatalf("history list json output = %q, want []", got)
	}
}

func TestHistoryListJSON(t *testing.T) {
	useTestCommandDeps(t, nil)
	resetHistoryListFlags(t)
	installPath := filepath.Join(t.TempDir(), "bin", "tool")
	writeExecutableFile(t, installPath)
	record := newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool", "tool", installPath)
	record.PinLevel = history.PinMinor
	writeHistoryRecords(t, []history.Package{record})

	if err := historyListCmd.Flags().Set("format", "json"); err != nil {
		t.Fatalf("set format: %v", err)
	}

	var out bytes.Buffer
	historyListCmd.SetOut(&out)

	if err := historyListCmd.RunE(historyListCmd, nil); err != nil {
		t.Fatalf("history list error: %v", err)
	}

	var got []history.Package
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal() error: %v", err)
	}
	if len(got) != 1 || got[0].ID != "rec1" || got[0].Owner != "cli" || got[0].PinLevel != history.PinMinor {
		t.Fatalf("history list json = %+v, want saved record", got)
	}
}

func TestHistoryListTextShowsPinColumn(t *testing.T) {
	useTestCommandDeps(t, nil)
	resetHistoryListFlags(t)

	firstPath := filepath.Join(t.TempDir(), "bin", "tool")
	secondPath := filepath.Join(t.TempDir(), "bin", "helper")
	writeExecutableFile(t, firstPath)
	writeExecutableFile(t, secondPath)

	pinned := newHistoryRecord("rec1", "cli", "tool", "v1.2.3", "tool", "tool", firstPath)
	pinned.PinLevel = history.PinMajor
	unpinned := newHistoryRecord("rec2", "ops", "helper", "v2.0.0", "helper", "helper", secondPath)
	unpinned.Host = "acme.ghe.com"
	writeHistoryRecords(t, []history.Package{pinned, unpinned})

	var out bytes.Buffer
	historyListCmd.SetOut(&out)

	if err := historyListCmd.RunE(historyListCmd, nil); err != nil {
		t.Fatalf("history list error: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("history list output = %q, want header and two rows", out.String())
	}

	headerFields := strings.Fields(lines[0])
	wantHeader := []string{"ID", "REPO", "TAG", "PIN", "BINARIES", "INSTALLED", "UPDATED"}
	if !reflect.DeepEqual(headerFields, wantHeader) {
		t.Fatalf("history list header = %v, want %v", headerFields, wantHeader)
	}

	rows := make(map[string][]string, len(lines)-1)
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		rows[fields[0]] = fields
	}

	if got := rows["rec1"]; len(got) < 4 || got[1] != "cli/tool" || got[3] != "major" {
		t.Fatalf("history list pinned row = %v, want cli/tool with pin level major", got)
	}
	// A Package off github.com is named with its Host.
	if got := rows["rec2"]; len(got) < 4 || got[1] != "acme.ghe.com/ops/helper" || got[3] != "-" {
		t.Fatalf("history list unpinned row = %v, want acme.ghe.com/ops/helper with pin level -", got)
	}
}

func TestHistoryListShowsAndSortsByUpdated(t *testing.T) {
	useTestCommandDeps(t, nil)
	resetHistoryListFlags(t)

	// Written with fixed UpdatedAt values, which recording an install would stamp with the current time.
	records := historyListSortRecordsFixture(t)
	records[0].UpdatedAt = time.Date(2026, time.September, 1, 0, 0, 0, 0, time.UTC) // rec1, installed Mar 3
	records[1].UpdatedAt = time.Date(2026, time.October, 1, 0, 0, 0, 0, time.UTC)   // rec2, installed Mar 1
	records[2].UpdatedAt = time.Date(2026, time.March, 2, 0, 0, 0, 0, time.UTC)     // rec3, never upgraded
	writeHistoryRecords(t, records)

	if err := historyListCmd.Flags().Set("sort", historyListSortUpdated); err != nil {
		t.Fatalf("set sort: %v", err)
	}
	var out bytes.Buffer
	historyListCmd.SetOut(&out)
	if err := historyListCmd.RunE(historyListCmd, nil); err != nil {
		t.Fatalf("history list error: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")[1:]
	var ids []string
	for _, line := range lines {
		fields := strings.Fields(line)
		ids = append(ids, fields[0])
		if fields[0] == "rec2" && (fields[len(fields)-2] != "2026-03-01" || fields[len(fields)-1] != "2026-10-01") {
			t.Errorf("rec2 row = %v, want installed 2026-03-01 and updated 2026-10-01", fields)
		}
	}
	if want := []string{"rec3", "rec1", "rec2"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("history list --sort updated order = %v, want %v", ids, want)
	}
}

func TestHistoryListSortText(t *testing.T) {
	useTestCommandDeps(t, nil)
	resetHistoryListFlags(t)

	records := historyListSortRecordsFixture(t)
	writeHistoryRecords(t, records)

	tests := []struct {
		name   string
		sortBy string
		want   []string
	}{
		{name: "default binary sort", sortBy: "", want: []string{"rec3", "rec2", "rec1"}},
		{name: "owner sort", sortBy: historyListSortOwner, want: []string{"rec2", "rec3", "rec1"}},
		{name: "repo sort", sortBy: historyListSortRepo, want: []string{"rec3", "rec2", "rec1"}},
		{name: "installed sort", sortBy: historyListSortInstalled, want: []string{"rec2", "rec3", "rec1"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetHistoryListFlags(t)

			if tt.sortBy != "" {
				if err := historyListCmd.Flags().Set("sort", tt.sortBy); err != nil {
					t.Fatalf("set sort: %v", err)
				}
			}

			var out bytes.Buffer
			historyListCmd.SetOut(&out)

			if err := historyListCmd.RunE(historyListCmd, nil); err != nil {
				t.Fatalf("history list error: %v", err)
			}

			got := historyListOutputIDs(t, out.String())
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("history list ids = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHistoryListSortJSON(t *testing.T) {
	useTestCommandDeps(t, nil)
	resetHistoryListFlags(t)
	writeHistoryRecords(t, historyListSortRecordsFixture(t))

	if err := historyListCmd.Flags().Set("format", "json"); err != nil {
		t.Fatalf("set format: %v", err)
	}
	if err := historyListCmd.Flags().Set("sort", historyListSortInstalled); err != nil {
		t.Fatalf("set sort: %v", err)
	}

	var out bytes.Buffer
	historyListCmd.SetOut(&out)

	if err := historyListCmd.RunE(historyListCmd, nil); err != nil {
		t.Fatalf("history list error: %v", err)
	}

	var got []history.Package
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("json.Unmarshal() error: %v", err)
	}

	gotIDs := make([]string, 0, len(got))
	for _, rec := range got {
		gotIDs = append(gotIDs, rec.ID)
	}

	wantIDs := []string{"rec2", "rec3", "rec1"}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("history list json ids = %v, want %v", gotIDs, wantIDs)
	}
}

func TestHistoryRemoveByID(t *testing.T) {
	useTestCommandDeps(t, nil)
	installPath := filepath.Join(t.TempDir(), "bin", "tool")
	writeExecutableFile(t, installPath)
	writeHistoryRecords(t, []history.Package{newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool", "tool", installPath)})

	var out bytes.Buffer
	historyRemoveCmd.SetOut(&out)

	if err := historyRemoveCmd.RunE(historyRemoveCmd, []string{"rec1"}); err != nil {
		t.Fatalf("history remove error: %v", err)
	}
	if want := "🧹 Removed history record rec1 (cli/tool)\n"; out.String() != want {
		t.Fatalf("history remove output = %q, want %q", out.String(), want)
	}
	if records := loadHistoryRecords(t); len(records) != 0 {
		t.Fatalf("history records after remove = %d, want 0", len(records))
	}
}

func TestHistoryRemoveByTarget(t *testing.T) {
	bin := t.TempDir()
	records := []history.Package{
		newHistoryRecord("pub", "cli", "tool", "v1.0.0", "tool", "tool", filepath.Join(bin, "tool")),
		newHistoryRecord("ghe", "cli", "tool", "v1.0.0", "tool", "tool-ghe", filepath.Join(bin, "tool-ghe")),
		newHistoryRecord("other", "ops", "helper", "v1.0.0", "helper", "helper", filepath.Join(bin, "helper")),
	}
	records[1].Host = "acme.ghe.com"

	tests := []struct {
		name        string
		arg         string
		wantRemoved string
		wantOutput  string
	}{
		{name: "record ID", arg: "other", wantRemoved: "other", wantOutput: "🧹 Removed history record other (ops/helper)"},
		{name: "owner/repo", arg: "ops/helper", wantRemoved: "other", wantOutput: "🧹 Removed history record other (ops/helper)"},
		{name: "host/owner/repo", arg: "acme.ghe.com/cli/tool", wantRemoved: "ghe", wantOutput: "🧹 Removed history record ghe (acme.ghe.com/cli/tool)"},
		{name: "binary name", arg: "tool-ghe", wantRemoved: "ghe", wantOutput: "🧹 Removed history record ghe (acme.ghe.com/cli/tool)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTestCommandDeps(t, nil)
			writeHistoryRecords(t, records)

			var out bytes.Buffer
			historyRemoveCmd.SetOut(&out)
			if err := historyRemoveCmd.RunE(historyRemoveCmd, []string{tt.arg}); err != nil {
				t.Fatalf("history remove %s error: %v", tt.arg, err)
			}
			if !strings.Contains(out.String(), tt.wantOutput) {
				t.Errorf("history remove output = %q, want %q", out.String(), tt.wantOutput)
			}
			for _, rec := range loadHistoryRecords(t) {
				if rec.ID == tt.wantRemoved {
					t.Fatalf("history still holds %s after history remove %s", rec.ID, tt.arg)
				}
			}
			if got := len(loadHistoryRecords(t)); got != len(records)-1 {
				t.Fatalf("history records after remove = %d, want %d", got, len(records)-1)
			}
		})
	}
}

func TestHistoryRemoveOwnerRepoOnSeveralHostsIsRejected(t *testing.T) {
	useTestCommandDeps(t, nil)
	selectItems = func([]string, string) (int, error) {
		t.Fatal("selectItems called; an ambiguous owner/repo must fail, not prompt")
		return 0, nil
	}
	public := newHistoryRecord("pub", "cli", "tool", "v1.0.0", "tool", "tool", "/bin/tool")
	ghe := newHistoryRecord("ghe", "cli", "tool", "v1.0.0", "tool", "tool", "/ghe/tool")
	ghe.Host = "acme.ghe.com"
	writeHistoryRecords(t, []history.Package{public, ghe})

	historyRemoveCmd.SetOut(&bytes.Buffer{})
	err := historyRemoveCmd.RunE(historyRemoveCmd, []string{"cli/tool"})
	if _, ok := errors.AsType[*history.AmbiguousError](err); !ok {
		t.Fatalf("history remove error = %v, want *history.AmbiguousError", err)
	}
	if got := len(loadHistoryRecords(t)); got != 2 {
		t.Fatalf("history records after rejected remove = %d, want 2", got)
	}
}

func TestHistoryRemoveAmbiguousBinary(t *testing.T) {
	tests := []struct {
		name        string
		choose      func([]string, string) (int, error)
		wantRemoved string
		wantErr     bool
	}{
		{name: "prompts when interactive", choose: func([]string, string) (int, error) { return 1, nil }, wantRemoved: "rec2"},
		{name: "errors when not interactive", choose: func([]string, string) (int, error) { return -1, selector.ErrNotInteractive }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTestCommandDeps(t, nil)
			var prompted []string
			selectItems = func(items []string, prompt string) (int, error) {
				prompted = items
				return tt.choose(items, prompt)
			}
			writeHistoryRecords(t, []history.Package{
				newHistoryRecord("rec1", "cli", "tool-a", "v1.0.0", "tool", "tool", "/bin/tool-a"),
				newHistoryRecord("rec2", "ops", "tool-b", "v1.0.0", "tool", "tool", "/bin/tool-b"),
			})

			historyRemoveCmd.SetOut(&bytes.Buffer{})
			err := historyRemoveCmd.RunE(historyRemoveCmd, []string{"tool"})

			if len(prompted) != 2 || !strings.HasPrefix(prompted[0], "cli/tool-a ") || !strings.HasPrefix(prompted[1], "ops/tool-b ") {
				t.Errorf("prompt items = %q, want both Packages by Target", prompted)
			}
			remaining := loadHistoryRecords(t)
			if tt.wantErr {
				ambiguous, ok := errors.AsType[*history.AmbiguousError](err)
				if !ok {
					t.Fatalf("history remove error = %v, want *history.AmbiguousError", err)
				}
				if want := []string{"cli/tool-a", "ops/tool-b"}; !reflect.DeepEqual(ambiguous.Targets, want) {
					t.Errorf("error Targets = %v, want %v", ambiguous.Targets, want)
				}
				if len(remaining) != 2 {
					t.Fatalf("history records after failed remove = %d, want 2", len(remaining))
				}
				return
			}
			if err != nil {
				t.Fatalf("history remove error: %v", err)
			}
			if len(remaining) != 1 || remaining[0].ID == tt.wantRemoved {
				t.Fatalf("history records after remove = %+v, want %s removed", remaining, tt.wantRemoved)
			}
		})
	}
}

func TestHistoryClearForce(t *testing.T) {
	useTestCommandDeps(t, nil)
	installPath := filepath.Join(t.TempDir(), "bin", "tool")
	writeExecutableFile(t, installPath)
	writeHistoryRecords(t, []history.Package{newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool", "tool", installPath)})

	if err := historyClearCmd.Flags().Set("force", "true"); err != nil {
		t.Fatalf("set force: %v", err)
	}

	var out bytes.Buffer
	historyClearCmd.SetOut(&out)

	if err := historyClearCmd.RunE(historyClearCmd, nil); err != nil {
		t.Fatalf("history clear error: %v", err)
	}
	if want := "🧹 Cleared 1 history records.\n"; out.String() != want {
		t.Fatalf("history clear output = %q, want %q", out.String(), want)
	}
	if records := loadHistoryRecords(t); len(records) != 0 {
		t.Fatalf("history records after clear = %d, want 0", len(records))
	}
}

func TestHistoryClearConfirmation(t *testing.T) {
	tests := []struct {
		name        string
		confirm     func(string, bool) (bool, error)
		wantErr     string
		wantOutput  string
		wantRecords int
	}{
		{
			name:        "declined",
			confirm:     func(string, bool) (bool, error) { return false, nil },
			wantOutput:  "⚪ Aborted.\n",
			wantRecords: 1,
		},
		{
			name:        "no terminal",
			confirm:     func(string, bool) (bool, error) { return false, selector.ErrNotInteractive },
			wantErr:     "use --force to proceed without the prompt",
			wantRecords: 1,
		},
		{
			name:        "confirmed",
			confirm:     func(string, bool) (bool, error) { return true, nil },
			wantOutput:  "🧹 Cleared 1 history records.\n",
			wantRecords: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTestCommandDeps(t, nil)
			setCommandFlag(t, historyClearCmd, "force", "false")
			installPath := filepath.Join(t.TempDir(), "bin", "tool")
			writeExecutableFile(t, installPath)
			writeHistoryRecords(t, []history.Package{newHistoryRecord("rec1", "cli", "tool", "v1.0.0", "tool", "tool", installPath)})

			var gotDefault *bool
			confirmAction = func(prompt string, defaultYes bool) (bool, error) {
				gotDefault = &defaultYes
				return tt.confirm(prompt, defaultYes)
			}
			var out bytes.Buffer
			historyClearCmd.SetOut(&out)

			err := historyClearCmd.RunE(historyClearCmd, nil)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("history clear error = %v, want %q", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatalf("history clear error: %v", err)
			}
			if out.String() != tt.wantOutput {
				t.Errorf("history clear output = %q, want %q", out.String(), tt.wantOutput)
			}
			if gotDefault == nil || *gotDefault {
				t.Errorf("confirmation prompt default = %v, want no", gotDefault)
			}
			if got := len(loadHistoryRecords(t)); got != tt.wantRecords {
				t.Errorf("history records after clear = %d, want %d", got, tt.wantRecords)
			}
		})
	}
}

func TestHistoryPruneDryRunAndApply(t *testing.T) {
	useTestCommandDeps(t, nil)
	presentPath := filepath.Join(t.TempDir(), "bin", "present")
	writeExecutableFile(t, presentPath)
	missingPath := filepath.Join(t.TempDir(), "bin", "missing")
	writeHistoryRecords(t, []history.Package{
		newHistoryRecord("rec1", "cli", "present", "v1.0.0", "present", "present", presentPath),
		newHistoryRecord("rec2", "cli", "missing", "v1.0.0", "missing", "missing", missingPath),
	})

	if err := historyPruneCmd.Flags().Set("dry-run", "true"); err != nil {
		t.Fatalf("set dry-run: %v", err)
	}

	var dryRunOut bytes.Buffer
	historyPruneCmd.SetOut(&dryRunOut)

	if err := historyPruneCmd.RunE(historyPruneCmd, nil); err != nil {
		t.Fatalf("history prune dry-run error: %v", err)
	}
	if want := "🔵 The following records would be removed:\nrec2\tcli/missing\n\n🔵 1 record(s) would be removed.\n"; dryRunOut.String() != want {
		t.Fatalf("history prune dry-run output = %q, want %q", dryRunOut.String(), want)
	}

	if err := historyPruneCmd.Flags().Set("dry-run", "false"); err != nil {
		t.Fatalf("reset dry-run: %v", err)
	}

	var applyOut bytes.Buffer
	historyPruneCmd.SetOut(&applyOut)

	if err := historyPruneCmd.RunE(historyPruneCmd, nil); err != nil {
		t.Fatalf("history prune error: %v", err)
	}
	if want := "🧹 Removed 1 history record(s).\nrec2\tcli/missing\n"; applyOut.String() != want {
		t.Fatalf("history prune output = %q, want %q", applyOut.String(), want)
	}
	records := loadHistoryRecords(t)
	if len(records) != 1 || records[0].ID != "rec1" {
		t.Fatalf("history records after prune = %+v, want only present record", records)
	}
}

// TestHistoryPruneKeepsWhatItCannotExamine checks that history prune keeps a
// Package whose Binary may still be on disk, and says why on stderr.
func TestHistoryPruneKeepsWhatItCannotExamine(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	unexaminable := historytest.UnexaminablePath(t)
	_, cause := os.Stat(unexaminable)
	locked := newHistoryRecord("rec1", "cli", "locked", "v1.0.0", "locked", "locked", unexaminable)
	gone := newHistoryRecord("rec2", "cli", "gone", "v1.0.0", "gone", "gone", missing)
	note := "⚠️ Note: cli/locked stays in history because a binary could not be checked: " + cause.Error() + "\n"

	tests := []struct {
		name     string
		dryRun   string
		pkgs     []history.Package
		wantOut  string
		wantKept []string
	}{
		{
			name: "beside a Package it removes", dryRun: "false", pkgs: []history.Package{locked, gone},
			wantOut:  "🧹 Removed 1 history record(s).\nrec2\tcli/gone\n",
			wantKept: []string{"rec1"},
		},
		{
			name: "beside a Package it would remove", dryRun: "true", pkgs: []history.Package{locked, gone},
			wantOut:  "🔵 The following records would be removed:\nrec2\tcli/gone\n\n🔵 1 record(s) would be removed.\n",
			wantKept: []string{"rec1", "rec2"},
		},
		{
			name: "with nothing to remove", dryRun: "false", pkgs: []history.Package{locked},
			wantOut:  "⚪ No history records to prune.\n",
			wantKept: []string{"rec1"},
		},
		{
			name: "with nothing to remove, in a dry run", dryRun: "true", pkgs: []history.Package{locked},
			wantOut:  "⚪ No history records would be pruned.\n",
			wantKept: []string{"rec1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTestCommandDeps(t, nil)
			setCommandFlag(t, historyPruneCmd, "dry-run", tt.dryRun)
			writeHistoryRecords(t, tt.pkgs)
			var out, errOut bytes.Buffer
			historyPruneCmd.SetOut(&out)
			historyPruneCmd.SetErr(&errOut)
			t.Cleanup(func() { historyPruneCmd.SetErr(nil) })

			if err := historyPruneCmd.RunE(historyPruneCmd, nil); err != nil {
				t.Fatalf("history prune error: %v", err)
			}
			if out.String() != tt.wantOut {
				t.Errorf("stdout = %q, want %q", out.String(), tt.wantOut)
			}
			if errOut.String() != note {
				t.Errorf("stderr = %q, want %q", errOut.String(), note)
			}
			var kept []string
			for _, p := range loadHistoryRecords(t) {
				kept = append(kept, p.ID)
			}
			if !reflect.DeepEqual(kept, tt.wantKept) {
				t.Errorf("History holds %v, want %v", kept, tt.wantKept)
			}
		})
	}
}

// TestHistoryCommandsSayThereIsNothingToDo checks what each command says about
// a History with no records.
func TestHistoryCommandsSayThereIsNothingToDo(t *testing.T) {
	tests := []struct {
		name  string
		cmd   *cobra.Command
		flags map[string]string
		want  string
	}{
		{name: "clear", cmd: historyClearCmd, want: "⚪ No history records found.\n"},
		{name: "prune", cmd: historyPruneCmd, want: "⚪ No history records to prune.\n"},
		{name: "prune --dry-run", cmd: historyPruneCmd, flags: map[string]string{"dry-run": "true"}, want: "⚪ No history records would be pruned.\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTestCommandDeps(t, nil)
			for name, value := range tt.flags {
				setCommandFlag(t, tt.cmd, name, value)
			}
			var out bytes.Buffer
			tt.cmd.SetOut(&out)

			if err := tt.cmd.RunE(tt.cmd, nil); err != nil {
				t.Fatalf("history %s error: %v", tt.name, err)
			}
			if out.String() != tt.want {
				t.Errorf("history %s output = %q, want %q", tt.name, out.String(), tt.want)
			}
		})
	}
}

func TestHistoryEditAndPath(t *testing.T) {
	useTestCommandDeps(t, nil)
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "true")

	if err := historyEditCmd.RunE(historyEditCmd, nil); err != nil {
		t.Fatalf("history edit error: %v", err)
	}
	path := historyPathForTest(t)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("history file missing after edit: %v", err)
	}
	// The editor exited without saving; the created history must still load.
	if _, err := history.Open(path); err != nil {
		t.Fatalf("history created by edit does not load: %v", err)
	}

	var out bytes.Buffer
	historyPathCmd.SetOut(&out)

	if err := historyPathCmd.RunE(historyPathCmd, nil); err != nil {
		t.Fatalf("history path error: %v", err)
	}
	if strings.TrimSpace(out.String()) != path {
		t.Fatalf("history path output = %q, want %q", out.String(), path)
	}
}

// TestHistoryEditOpensAFileThatCannotBeParsed checks that history edit, which
// is how such a History file is repaired, gives it to the editor as it is.
func TestHistoryEditOpensAFileThatCannotBeParsed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("editor commands run through sh on Unix only")
	}
	useTestCommandDeps(t, nil)
	corrupt := writeUnreadableHistory(t)
	// The editor copies the file it is given.
	edited := filepath.Join(t.TempDir(), "edited")
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", `sh -c 'cp "$0" "`+edited+`"'`)

	if err := historyEditCmd.RunE(historyEditCmd, nil); err != nil {
		t.Fatalf("history edit error: %v", err)
	}

	if got, err := os.ReadFile(edited); err != nil || !bytes.Equal(got, corrupt) {
		t.Errorf("the editor was given a file with %q (%v), want the History file with %q", got, err, corrupt)
	}
}

func resetHistoryListFlags(t *testing.T) {
	t.Helper()

	for _, name := range []string{"format", "sort"} {
		flag := historyListCmd.Flags().Lookup(name)
		if flag == nil {
			t.Fatalf("history list flag %q not found", name)
		}
		if err := flag.Value.Set(flag.DefValue); err != nil {
			t.Fatalf("reset history list flag %q: %v", name, err)
		}
		flag.Changed = false
	}
}

func historyListSortRecordsFixture(t *testing.T) []history.Package {
	t.Helper()

	firstPath := filepath.Join(t.TempDir(), "bin", "gamma")
	secondPath := filepath.Join(t.TempDir(), "bin", "beta")
	thirdPath := filepath.Join(t.TempDir(), "bin", "alpha")

	writeExecutableFile(t, firstPath)
	writeExecutableFile(t, secondPath)
	writeExecutableFile(t, thirdPath)

	rec1 := newHistoryRecord("rec1", "charlie", "zulu", "v1.0.0", "gamma", "gamma", firstPath)
	rec1.InstalledAt = time.Date(2026, time.March, 3, 0, 0, 0, 0, time.UTC)

	rec2 := newHistoryRecord("rec2", "alpha", "yankee", "v1.0.0", "beta", "beta", secondPath)
	rec2.InstalledAt = time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)

	rec3 := newHistoryRecord("rec3", "bravo", "xray", "v1.0.0", "alpha", "alpha", thirdPath)
	rec3.InstalledAt = time.Date(2026, time.March, 2, 0, 0, 0, 0, time.UTC)

	return []history.Package{rec1, rec2, rec3}
}

func historyListOutputIDs(t *testing.T, output string) []string {
	t.Helper()

	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) < 2 {
		t.Fatalf("history list output = %q, want header and rows", output)
	}

	ids := make([]string, 0, len(lines)-1)
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		ids = append(ids, fields[0])
	}

	return ids
}
