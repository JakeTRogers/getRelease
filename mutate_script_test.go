package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The tests of scripts/mutate.sh run it offline, with a fake go first on PATH
// that logs its arguments and writes a report as gremlins would.

const fakeGremlins = `#!/bin/sh
echo "$*" >>"$FAKE_LOG"
while [ $# -gt 0 ]; do
	[ "$1" != --output ] || out=$2
	shift
done
[ -z "$FAKE_REPORT" ] || printf '%s' "$FAKE_REPORT" >"$out"
[ -n "$FAKE_REPORT" ]
`

// runMutate runs scripts/mutate.sh with args against a gremlins that writes
// report, or fails without one when it is empty. It returns what the script
// printed, the arguments gremlins was given, and whether the script succeeded.
func runMutate(t *testing.T, report string, args ...string) (out, given string, ok bool) {
	t.Helper()
	for _, tool := range []string{"bash", "git", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("scripts/mutate.sh needs %s", tool)
		}
	}
	// Opening the script makes go test run again, not answer from its cache,
	// once the script changes.
	if _, err := os.ReadFile("scripts/mutate.sh"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go"), fakeGremlins, 0o755)
	log := filepath.Join(dir, "log")
	cmd := exec.Command("bash", append([]string{"scripts/mutate.sh"}, args...)...)
	cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_LOG="+log, "FAKE_REPORT="+report)
	printed, err := cmd.CombinedOutput()
	logged, _ := os.ReadFile(log)
	return string(printed), string(logged), err == nil
}

func TestMutateScriptScope(t *testing.T) {
	t.Parallel()
	head, err := exec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		t.Skipf("no git checkout: %v", err)
	}

	tests := []struct {
		name    string
		args    []string
		want    string // the end of the arguments that gremlins is given
		wantOut string
		wantErr bool
	}{
		{name: "base commit", args: []string{"HEAD"}, want: " --diff " + strings.TrimSpace(string(head)), wantOut: "name the packages"},
		{name: "packages", args: []string{"./internal/install", "cmd/..."}, want: " ./internal/install ./cmd", wantOut: "Nothing was tested"},
		{name: "neither", args: []string{"no-such-thing"}, wantOut: "neither a base commit nor a package directory", wantErr: true},
		{name: "outside the module", args: []string{".."}, wantOut: "is outside", wantErr: true},
		{name: "nothing named", wantOut: "Usage:", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, given, ok := runMutate(t, `{"files":[],"verdict":{}}`, tt.args...)
			if ok == tt.wantErr {
				t.Errorf("succeeded = %v, want %v; output:\n%s", ok, !tt.wantErr, out)
			}
			if !strings.Contains(out, tt.wantOut) {
				t.Errorf("output = %q, want it to contain %q", out, tt.wantOut)
			}
			if !strings.HasSuffix(strings.TrimSpace(given), tt.want) || (tt.want == "") != (given == "") {
				t.Errorf("gremlins was given %q, want it to end in %q", given, tt.want)
			}
		})
	}
}

func TestMutateScriptListsMutants(t *testing.T) {
	t.Parallel()
	source := filepath.Join(t.TempDir(), "a.go")
	writeFile(t, source, "package a\n\tif a > b && ok {\n", 0o644)
	report := `{"verdict":{},"files":[{"file_name":"main.go","mutations":[
{"id":"cmd/a.go:f:NEG#1","type":"NEG","status":"KILLED","line":1,"column":1},
{"id":"cmd/a.go:f:NEG#2","type":"NEG","status":"LIVED","line":7,"column":3,"original":"\tif a == b {","mutated":"\tif a != b {"},
{"id":"SOURCE:f:CONDITIONALS_BOUNDARY#1","type":"CONDITIONALS_BOUNDARY","status":"NOT COVERED","line":2,"column":7,"end_column":8},
{"id":"SOURCE:f:CONDITIONALS_BOUNDARY#2","type":"CONDITIONALS_BOUNDARY","status":"NOT COVERED","line":2,"column":11,"end_column":13},
{"id":"SOURCE:f:NEG#3","type":"NEG","status":"NOT COVERED","line":2,"column":14,"end_column":16},
{"id":"cmd/a.go:f:NEG#4","type":"NEG","status":"ERRORED","line":9,"column":3,"original":"x","mutated":"y","reason":"memory_limit","reason_detail":"it used too much"},
{"id":"cmd/a.go:f:NEG#5","type":"NEG","status":"SKIPPED","line":10,"column":3,"reason":"not_in_diff"}]}]}`
	want := `No test caught (1):
  cmd/a.go:7:3 NEG
    - if a == b {
    + if a != b {

No test reaches (3):
  SOURCE:2:7 CONDITIONALS_BOUNDARY: > to >=
      if a > b && ok {
  SOURCE:2:11 CONDITIONALS_BOUNDARY: && (unknown change)
      if a > b && ok {
  SOURCE:2:14 NEG: ok (unknown change)
      if a > b && ok {

No verdict (1):
  cmd/a.go:9:3 NEG (memory_limit: it used too much)
    - x
    + y

6 mutants: 1 caught, 4 not caught, 1 without a verdict
`
	report = strings.ReplaceAll(report, "SOURCE", source)
	want = strings.ReplaceAll(want, "SOURCE", source)
	if out, _, ok := runMutate(t, report, "./cmd"); !ok || out != want {
		t.Errorf("succeeded = %v, output:\n%s\nwant:\n%s", ok, out, want)
	}
}

func TestMutateScriptFailsWithGremlins(t *testing.T) {
	t.Parallel()
	for name, report := range map[string]string{"no report": "", "interrupted": `{"verdict":{"exit_code":130},"files":[]}`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if out, _, ok := runMutate(t, report, "./cmd"); ok || !strings.Contains(out, "gremlins didn't finish") {
				t.Errorf("succeeded = %v, output:\n%s", ok, out)
			}
		})
	}
}
