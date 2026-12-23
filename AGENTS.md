# AGENTS.md

## Conventions

- A cancelled prompt returns `selector.ErrCancelled` up the stack; `reportError` in `cmd/root.go` maps it to exit status 2, `errWouldUpgrade` (`upgrade --dry-run --exit-code` finding an upgrade) to 3, and every other error to 1.
- `cmd` tests fake GitHub, prompts, sudo, `PATH`, terminals, config, and History by swapping the package-level seams in `cmd/deps.go` through `useTestCommandDeps`. Call it before anything that asks GitHub or opens config or History: until then, each panics, naming the helper. Give it the GitHub that the command is to ask, or nil when it is to ask nothing: a command that asks then fails the test. Config becomes a file of the test's own with no `GETRELEASE_*` environment over it; give it values with `setConfig`, or with `writeConfigFile` when the file must hold what `config set` would not write. History becomes one too; give it Packages with `writeHistoryRecords`. Only the test of the `openConfig` seam itself sets `GETRELEASE_*`. Those tests mutate globals, so they run serially. Other tests are table-driven with `t.Parallel()`.
- The tests of `cmd`, `internal/packages`, `internal/resolve` and `internal/pipeline` ask the stand-in for GitHub in `internal/github/githubtest`: give it Releases, the content of Assets and failures, and check its `Requests`. It answers as the real client does, either spelling of a tag included, so only `Requests` shows which one was asked for. `httptest.Server` is for the tests of the real client in `internal/github`, and for the table in `githubtest` that asks the client and the stand-in the same questions. When the client's answers change, change that table first.
- A test outside `internal/history` writes a History file with `historytest.Write`, in `internal/history/historytest`, which keeps the file's format in one place; in `cmd`, through `writeHistoryRecords`.
- A config key is declared once, in the table in `internal/config/table.go`, and read with that declaration, as in `config.Cooldown.In(cfg)`. Viper is imported only inside `internal/config`.
- A status line's marker and its color are declared once, in the table in `internal/status/status.go`, and printed with that declaration, as in `printStatus(w, status.PinChanged, ...)`.
- When behaviour changes, update the `docs/*.md` page that covers it. `README.md` is the pitch to newcomers and stays within two screens.

## Agent skills

### Issue tracker

GitHub Issues on JakeTRogers/getRelease, through `gh`. See `docs/agents/issue-tracker.md`.

### Triage labels

The five default labels, each named after its role. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context. Read `GLOSSARY.md` before naming a concept in code, docs or output, and any ADR in `docs/adr/` on the area you're changing. See `docs/agents/domain.md`.
