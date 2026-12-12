# AGENTS.md

## Conventions

- A cancelled prompt returns `selector.ErrCancelled` up the stack; `reportError` in `cmd/root.go` maps it to exit status 2 and every other error to 1.
- `cmd` tests fake the GitHub client, prompts, sudo, and config by swapping the package-level seams in `cmd/deps.go` through `useTestCommandDeps`. Config becomes a file of the test's own with no `GETRELEASE_*` environment over it; give it values with `setConfig`, or with `writeConfigFile` when the file must hold what `config set` would not write. Only the test of the `openConfig` seam itself sets `GETRELEASE_*`. Those tests mutate globals, so they run serially. Other tests are table-driven with `t.Parallel()`, using `httptest.Server` for GitHub API calls.
- A config key is declared once, in the table in `internal/config/table.go`, and read with that declaration, as in `config.Cooldown.In(cfg)`. Viper is imported only inside `internal/config`.
- Pre-commit hooks (`.pre-commit-config.yaml`) gate commits on golangci-lint (with gofmt), `go mod tidy -diff`, `scripts/test-coverage.sh` (`go test -race` and the total coverage minimum it sets), and Conventional Commit messages. CI runs the same checks, except the message check.
- When behaviour changes, update the `docs/*.md` page that covers it. `README.md` is the pitch to newcomers and stays within two screens.

## Agent skills

### Issue tracker

Issues are tracked in GitHub Issues for JakeTRogers/getRelease (via `gh`). See `docs/agents/issue-tracker.md`.

### Triage labels

Uses the five default triage labels: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one root `GLOSSARY.md` + `docs/adr/`. See `docs/agents/domain.md`.
