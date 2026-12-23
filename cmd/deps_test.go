package cmd

import (
	"fmt"
	"strings"
	"testing"
)

func TestNewGitHubClientRejectsUnsupportedHost(t *testing.T) {
	useTestCommandDeps(t, nil)

	if _, err := newGitHubClient("github.acme.internal", "", nil); err == nil {
		t.Fatal("newGitHubClient() error = nil, want error for unsupported host")
	}
}

// TestForgettingUseTestCommandDepsPanics checks what TestMain does to a test
// that opens the config or History without calling useTestCommandDeps, as this
// one does: it panics, and the message names the helper. Completion stands for
// what goes on without a History it cannot open, and so would ignore an error.
func TestForgettingUseTestCommandDepsPanics(t *testing.T) {
	for name, open := range map[string]func(){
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
