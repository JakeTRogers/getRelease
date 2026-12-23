package cmd

import (
	"fmt"
	"strings"
	"testing"
)

// realNewGitHubClient is the newGitHubClient that the commands use, which
// TestMain takes away from the tests.
var realNewGitHubClient = newGitHubClient

func TestNewGitHubClientRejectsUnsupportedHost(t *testing.T) {
	if _, err := realNewGitHubClient("github.acme.internal", "", nil); err == nil {
		t.Fatal("newGitHubClient() error = nil, want error for unsupported host")
	}
}

// TestForgettingUseTestCommandDepsPanics checks what TestMain does to a test
// that asks GitHub or opens the config or History without calling
// useTestCommandDeps, as this one does: it panics, and the message names the
// helper. Completion stands for what goes on without a History it cannot open,
// and so would ignore an error.
func TestForgettingUseTestCommandDepsPanics(t *testing.T) {
	for name, open := range map[string]func(){
		"GitHub":  func() { _, _ = newGitHubClient("", "", nil) },
		"config":  func() { _, _ = loadConfig() },
		"History": func() { _ = completionPackages(false) },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if got := fmt.Sprint(recover()); !strings.Contains(got, "useTestCommandDeps") {
					t.Errorf("panic = %s, want one that names useTestCommandDeps", got)
				}
			}()
			open()
		})
	}
}

// failures is a test that notes its failures instead of failing.
type failures struct {
	testing.TB
	noted []string
}

func (f *failures) Errorf(format string, args ...any) {
	f.noted = append(f.noted, fmt.Sprintf(format, args...))
}

// TestAskingGitHubFailsATestThatGivesNone checks what useTestCommandDeps does
// to a test that gives it no GitHub: a command that asks one all the same gets
// no client, and the test fails, whatever the command makes of that.
func TestAskingGitHubFailsATestThatGivesNone(t *testing.T) {
	for _, args := range [][]string{{"cli/tool"}, {"list", "cli/tool"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			test := &failures{TB: t}
			useTestCommandDeps(test, nil)

			if _, err := executeRoot(t, args...); err == nil || !strings.Contains(err.Error(), "no GitHub") {
				t.Errorf("getRelease %v error = %v, want no client to ask with", args, err)
			}
			if len(test.noted) != 1 || !strings.Contains(test.noted[0], "useTestCommandDeps") {
				t.Errorf("failures = %q, want one that names useTestCommandDeps", test.noted)
			}
		})
	}
}
