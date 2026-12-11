# getRelease

## Description

getRelease is a Go CLI for downloading GitHub release assets, extracting archives, installing binaries, and tracking what was installed so later upgrades can be automated. It can target a repository as `owner/repo[@tag]`, by owner and repo name, or by full GitHub URL, prefers assets that match the current platform, and falls back to interactive selection when more than one candidate fits.

## Features

- Install the latest release or a specific tag from any GitHub repository.
- Target repositories as `owner/repo[@tag]`, a repository URL, `--owner` and `--repo`, or `--url`.
- Match assets by operating system, architecture, and preferred archive formats.
- Auto-select the best asset when there is a clear winner, otherwise prompt interactively.
- Extract common archive formats including `.tar.gz`, `.tar.xz`, `.tar.bz2`, `.tar`, and `.zip`.
- Install one binary or multiple binaries from the selected asset.
- Rename a single installed binary with `--install-as`.
- Skip installation and keep the downloaded payload with `--download-only`.
- Delete downloaded assets once they are installed, or keep them with `keepDownloads`.
- Track install history for upgrades, version pinning, shell completion, and cleanup workflows.
- Upgrade one installed package or every installed package still present on disk.
- Manage config and history from built-in `config` and `history` subcommands.
- Move every tracked install to a new install directory with `relocate`.
- Emit machine-readable JSON from the main install flow and list/history/config commands.
- Enforce a release cooldown by default to harden against supply-chain attacks, with per-run and per-owner overrides.

## Installation

1. Download the binary for your preferred platform from the [releases](https://github.com/JakeTRogers/getRelease/releases) page
2. Extract the archive. It contains this readme, documentation, and the getRelease binary.
3. Copy the binary to a directory in your `$PATH`. i.e. `/usr/local/bin`

## Usage

Install the latest release for a repository:

```bash
getRelease sharkdp/bat
```

Install a specific tagged release (everything after the first `@` is the tag):

```bash
getRelease junegunn/fzf@0.66.0
```

The repository can also be given as a GitHub URL, or with flags:

```bash
getRelease https://github.com/junegunn/fzf
getRelease --owner junegunn --repo fzf --tag 0.66.0
getRelease --url https://github.com/junegunn/fzf
```

Name the repository either as an argument or with `--owner`/`--repo` or `--url`, not both. Likewise, give the tag either as `@tag` or with `--tag`. A URL with a scheme (`https://`, `ssh://`, `git@host:`) takes no `@tag`; use `--tag` with it.

Download an asset without installing it:

```bash
getRelease sharkdp/fd --download-only
```

Each download goes into its own directory under `downloadDir` (`~/install` by default). After binaries are installed and install history is saved, that directory is deleted; with `--download-only`, or when installation or history persistence fails, it is left in place. If install history cannot be read, the install or upgrade stops before anything is downloaded. To keep every download:

```bash
getRelease config set keepDownloads true
```

Set `keepDownloads` if your `installCommand` symlinks to the downloaded file instead of copying it, since deleting the download would break the link.

Install a single binary under a different name:

```bash
getRelease sharkdp/bat --install-as bat-preview
```

List recent releases for a repository:

```bash
getRelease list JakeTRogers/timeBuddy
```

List the assets for a specific release tag:

```bash
getRelease list JakeTRogers/timeBuddy@v2.0.0
```

Preview an upgrade without changing anything:

```bash
getRelease upgrade timeBuddy --dry-run
```

Upgrade every installed package that still exists on disk:

```bash
getRelease upgrade --all
```

`upgrade --all` reports on every package in history. One whose binaries are all gone from disk is left unchanged. `upgrade <target>` restores it only when there is a newer release to move to; `getRelease owner/repo` always installs it again. A package that fails does not stop the others.

Pin an installed package to its current minor line:

```bash
getRelease pin timeBuddy --level minor
```

Remove version pinning from an installed package:

```bash
getRelease unpin timeBuddy
```

`upgrade`, `pin`, and `unpin` take a target: an installed binary name, `owner/repo`, or `host/owner/repo`, or the `--owner` and `--repo` flags with `--host` when needed. A binary name installed by several packages prompts for which one you meant, or fails with the choices listed when there is no terminal to prompt on.

`pin` works on tracked installs from local history. Pin levels mean:

- `patch`: stay on the current exact release
- `minor`: allow patch updates within the current minor line
- `major`: allow minor and patch updates within the current major line

When a pinned package has no eligible newer release inside its allowed range, `upgrade` and `upgrade --all` report it as unchanged instead of failed.

A pin level also limits an install that names no tag. On a pinned package, `getRelease owner/repo` installs the newest release the pin level allows, under the cooldown as usual, instead of the latest release. Unlike `upgrade`, it always installs: when the package is already at that release, as with a `patch` pin, that release is installed again.

An install of a requested tag (`owner/repo@tag` or `--tag`) is not limited by the pin level. The package keeps its pin level, which is measured from the release just installed.

For scripts, `--format json` prints what an install or an upgrade did as a JSON array of outcomes. `getRelease owner/repo` and `upgrade <target>` print an array of one. `upgrade --all` prints one outcome per package in history, in history order, including packages with no binary left on disk, and `[]` when history is empty. Install and upgrade use the same shape. Each outcome has `outcome`, `host`, `owner`, `repo` and `label`; the other fields appear only when they apply:

- `outcome`: `installed`, `upgraded`, `downloaded` (with `--download-only`), `would-upgrade` (with `upgrade --dry-run`), `unchanged`, or `failed`
- `host`, `owner`, `repo` and `label` (the name text output uses, prefixed with the host when it is not github.com)
- `from`: the tag the package was at before; absent when the repository was not installed
- `to` and `releaseName`: the tag and name of the release installed, upgraded to, downloaded, or that a dry run would upgrade to; absent when unchanged, and when it failed before a release was chosen
- `requestedTag`: the tag an install asked for
- `reason`, when unchanged: `already-newest`, `pinned` (the pin level allows nothing newer), `blocked-by-cooldown`, `would-downgrade` (the installed release is newer than the latest), or `no-binary-on-disk` (with `--all`, none of the package's binaries is on disk)
- `blockedByCooldown`, when the reason is `blocked-by-cooldown`: how many newer releases the cooldown kept out
- `error`, when failed
- `cooldown`, when a fallback release was used: `days`, the `skippedTag` that was too young, and its age in `skippedAgeDays`
- `asset`: the asset chosen from the release, as GitHub describes it
- `downloadPath`, `downloadSize` and `extractDir`: where the asset was downloaded and extracted; `downloadRemoved` is `true` once they were deleted after the install
- `binaries`, when installed or upgraded: each binary's `name`, `installedAs` and `installPath`
- `untracked`: install paths of binaries a previous install left on disk that history no longer tracks

```json
[
  {
    "outcome": "upgraded",
    "host": "github.com",
    "owner": "JakeTRogers",
    "repo": "timeBuddy",
    "label": "JakeTRogers/timeBuddy",
    "from": "v1.0.0",
    "to": "v1.5.0",
    "releaseName": "timeBuddy 1.5.0",
    "cooldown": {
      "days": 10,
      "skippedTag": "v2.0.0",
      "skippedAgeDays": 1
    },
    "asset": {
      "name": "timeBuddy_linux_amd64.tar.gz",
      "browser_download_url": "https://github.com/JakeTRogers/timeBuddy/releases/download/v1.5.0/timeBuddy_linux_amd64.tar.gz",
      "url": "https://api.github.com/repos/JakeTRogers/timeBuddy/releases/assets/1",
      "size": 1048576,
      "content_type": "application/gzip",
      "download_count": 42,
      "created_at": "2026-05-01T12:00:00Z",
      "updated_at": "2026-05-01T12:00:00Z"
    },
    "downloadPath": "/home/me/install/timeBuddy-20260601T120000-123456789/timeBuddy_linux_amd64.tar.gz",
    "downloadSize": 1048576,
    "extractDir": "/home/me/install/timeBuddy-20260601T120000-123456789/extracted",
    "downloadRemoved": true,
    "binaries": [
      {
        "name": "timeBuddy",
        "installedAs": "timeBuddy",
        "installPath": "/home/me/.local/bin/timeBuddy"
      }
    ]
  },
  {
    "outcome": "unchanged",
    "host": "github.com",
    "owner": "sharkdp",
    "repo": "bat",
    "label": "sharkdp/bat",
    "from": "v0.25.0",
    "reason": "pinned"
  }
]
```

A failed install or upgrade still exits with status 1 after the array is printed, with its outcome in the array. A cancelled prompt exits with status 2 and prints no JSON.

Inspect tracked installs:

```bash
getRelease history list
```

`history list` names each package as `owner/repo` in the `REPO` column, prefixed with its host when that is not github.com, and shows the current pin policy in the `PIN` column using `-`, `patch`, `minor`, or `major`. `INSTALLED` is when a package was first installed and `UPDATED` is when its record last changed, by a reinstall, upgrade, or pin change; `--sort updated` orders by the latter.

Prune history records for binaries that are no longer installed:

```bash
getRelease history prune
```

Changing `installDir` only affects future installs; binaries already installed stay where history records them, and `upgrade` writes each one back there using the current `installCommand`. Before writing, `upgrade` checks that each recorded path is absolute and ends in a valid file name, and refuses that package otherwise. To move everything to a new install directory, for example after switching from `/usr/local/bin` and a `sudo install` command to `~/.local/bin` and a sudo-free one, set the new `installCommand` and then relocate:

```bash
getRelease config set installCommand ""
getRelease relocate ~/.local/bin --dry-run
getRelease relocate ~/.local/bin
```

`relocate` creates the directory if needed and copies each recorded binary from its current location into it with the configured `installCommand`. It then updates the binary's history record, removes the old copy, and finally sets `installDir`. When several packages installed the same name and share one file, the file is moved once and every record that points at it is updated. Nothing is downloaded. It reports what it did per binary, as JSON with `--format json`, and shows the plan without changing anything with `--dry-run`.

- Binaries that are missing from disk are skipped and left in history; `history prune` removes those records. A recorded path that is a link to a file that no longer exists, such as a removed download, counts as missing too, as it does for `history prune` and `upgrade --all`. A binary that cannot be checked, for example because its directory is unreadable, counts as a failure instead.
- A binary is skipped, with a non-zero exit, when a different file already exists at its new path. It is never overwritten.
- A binary is also skipped, with a non-zero exit, when its history record cannot be trusted: `relocate` makes the same check as `upgrade`, that the recorded path is absolute and ends in a valid file name, and it checks that the recorded name is a plain file name, not one such as `../tool`. Nothing is looked up relative to the current directory or placed outside the new directory.
- If an old copy cannot be removed, for example because it is in a directory that needs elevated rights, it stays, the record already points at the new copy, and the command prints the `sudo rm` command to run. The exit status is non-zero.
- With an `installCommand` that symlinks instead of copying, a binary that is itself a link is relinked to the file it points at, such as a kept download. A binary that is a regular file cannot be relocated that way, since the new link would point at the old copy about to be removed: the new link is removed, the old copy and its record are left as they are, and the binary counts as failed.
- `installDir` is only changed when no binary was skipped for a conflict or an invalid record, or failed, so rerunning `relocate` after fixing the problem finishes the job.

Show the effective configuration:

```bash
getRelease config show
```

`config show`, and `config get <key>` for one key or one group of keys, print the values getRelease works with, not the text of `config.yaml`:

- A leading `~` in `downloadDir` and `installDir` is expanded to the home directory.
- `assetPreferences.os` and `assetPreferences.arch` are in the spelling assets are matched with, such as `darwin` for `macos` and `amd64` for `x86_64`.
- A malformed `trustedOwners` entry is left out, with a warning.

Set preferred archive formats:

```bash
getRelease config set assetPreferences.formats '["tar.gz","zip"]'
```

Each config key takes its value from the first of these that sets it:

- CLI flags
- Its environment variable: `GETRELEASE_` followed by the key in capitals, with `_` for each dot. An empty variable counts as not set.
- `config.yaml`
- Built-in defaults

An environment variable is read the way `config set` reads its value: `true` or `false`, a whole number, or a list written as a JSON array or with commas between its entries. `config set` writes only the key it is given to `config.yaml`, never a default or a value from the environment.

A value of the wrong type, such as `cooldown: soon` in `config.yaml` or `GETRELEASE_COOLDOWN=soon`, is an error that names the key or the variable. It stops every command that reads the configuration: an install, `upgrade`, `list`, `relocate`, `config show` and `config get`. `config set <key> <value>` and `config reset <key>` still work, so use them to repair `config.yaml`; correct or unset a variable in the environment.

Common environment variable examples:

```bash
export GETRELEASE_INSTALLDIR="$HOME/.local/bin"
export GETRELEASE_ASSETPREFERENCES_FORMATS='["tar.gz","zip"]'
```

## Release Cooldown

A freshly published release is the riskiest thing you can install: if a repository is compromised, the malicious release is usually detected and yanked within days. To give the ecosystem that window, getRelease refuses to install releases younger than the **cooldown** — 10 days by default.

When the latest release is still inside the cooldown, getRelease automatically falls back to the newest release that is old enough:

```text
release v1.4.0 is 2 day(s) old, cooldown is 10 days — falling back to v1.3.2
```

An explicit `--tag` request has no fallback and fails instead, and the check also covers the selected asset's upload time — a binary re-uploaded onto an old release (a common tampering pattern) is refused even though the release itself is old enough.

Change the cooldown or opt out:

```bash
# one-off: disable (or change) the cooldown for a single run
getRelease sharkdp/bat --cooldown 0

# permanently change the window (0 disables it entirely)
getRelease config set cooldown 5

# or via environment variable
export GETRELEASE_COOLDOWN=5

# skip the cooldown for owners you trust (e.g. your own repos); case-insensitive
getRelease config set trustedOwners 'JakeTRogers'
```

Each `trustedOwners` entry names an owner on a specific host:

- `owner` trusts that owner on `github.com` only. It does **not** cover an owner with the same name on a `*.ghe.com` host.
- `host/owner` trusts that owner on that host, for example `acme.ghe.com/acme`. `github.com/JakeTRogers` is equivalent to `JakeTRogers`.

```yaml
trustedOwners:
  - JakeTRogers         # JakeTRogers on github.com
  - acme.ghe.com/acme   # acme on the acme.ghe.com tenant
```

```bash
getRelease config set trustedOwners '["JakeTRogers","acme.ghe.com/acme"]'
```

`config set trustedOwners` rejects a malformed entry (such as `a/b/c`, `/owner`, `host/`, or an unsupported host) and leaves the config unchanged. A malformed entry already in the config file, or in `GETRELEASE_TRUSTEDOWNERS`, is ignored with a warning. When the cooldown blocks a release, the error names the exact entry that would exempt its owner.

## Authentication

API requests are anonymous by default, which is subject to GitHub's 60 requests/hour per-IP rate limit. To authenticate (5,000 requests/hour, plus access to private-repo releases), getRelease uses the first token it finds:

1. The `token` config key, or the `GETRELEASE_TOKEN` environment variable
2. The `GH_TOKEN` environment variable
3. The `GITHUB_TOKEN` environment variable (set automatically in GitHub Codespaces and Actions)
4. The [gh CLI](https://cli.github.com/)'s stored credentials, via `gh auth token`

If none are found, requests silently fall back to anonymous. Prefer environment variables or `gh` over storing a token in `config.yaml`; `config show`, `config get` and `config set` redact the token either way.

### GitHub Enterprise Cloud with data residency (`*.ghe.com`)

getRelease targets `github.com` by default. Targeting a GitHub Enterprise Cloud tenant with data residency (a `*.ghe.com` host) is always explicit — environment variables like `GH_HOST` are deliberately ignored so an ambient setting can never silently retarget a command:

```bash
# put the host in front of owner/repo, optionally with @tag
getRelease acme.ghe.com/acme/tool
getRelease acme.ghe.com/acme/tool@v1.2.0

# or use a URL, whose host is used directly
getRelease https://acme.ghe.com/acme/tool
getRelease --url https://acme.ghe.com/acme/tool

# or name the host explicitly with owner/repo or --owner/--repo
getRelease acme/tool --host acme.ghe.com
getRelease --owner acme --repo tool --host acme.ghe.com
```

The host a package was installed from is recorded in install history, so `getRelease upgrade`, and later `owner/repo` or `--owner`/`--repo` invocations for that same package, target the right host automatically without repeating `--host`. History keeps the same `owner/repo` from different hosts as separate packages. If a bare `owner/repo` matches more than one, the command fails instead of choosing: pass `host/owner/repo`, or `--host` with `--owner`/`--repo`.

getRelease derives the REST API endpoint (`https://api.acme.ghe.com`) and web URLs from the host, and passes `--hostname` to `gh auth token` so the right stored credentials are used. Self-hosted GitHub Enterprise Server (with a customer-owned domain and `/api/v3` path) is not supported.

The main commands are:

- `getRelease`: download, extract, and install a release asset
- `getRelease list`: list recent releases or release assets
- `getRelease upgrade`: upgrade an installed package from recorded history
- `getRelease pin`: pin an installed package to the current patch, minor, or major line
- `getRelease unpin`: remove version pinning from an installed package
- `getRelease history`: inspect and maintain install history
- `getRelease config`: inspect and change configuration
- `getRelease version`: print version and platform information

### Shell Completion

`getRelease` uses Cobra's built-in `completion` command, so you can install shell completion with the standard Cobra flow:

```bash
# Bash
source <(getRelease completion bash)

# Zsh
source <(getRelease completion zsh)

# Fish
getRelease completion fish | source

# PowerShell
getRelease completion powershell | Out-String | Invoke-Expression
```

The completion callbacks are extended to read local install history. That gives you history-backed suggestions for commands such as:

```bash
getRelease <TAB>
getRelease list <TAB>
getRelease -o <TAB>
getRelease -o JakeTRogers -r <TAB>
getRelease upgrade <TAB>
getRelease pin <TAB>
getRelease upgrade -o <TAB>
```

`getRelease <TAB>` and `getRelease list <TAB>` suggest every `owner/repo` in history alongside the subcommands. `upgrade`, `pin`, and `unpin` target suggestions are limited to binaries that are still installed on disk. The `pin --level` flag completes `patch`, `minor`, and `major`.

Generate completion scripts explicitly if you prefer to install them into your shell startup files:

```bash
getRelease completion bash
getRelease completion zsh
getRelease completion fish
getRelease completion powershell
```

## Notes

- Asset selection is automatic when there is exactly one match or one clearly preferred match for the current platform.
- When an archive contains multiple binaries, the CLI can install all of them or prompt you to choose one.
- Install history is what powers `upgrade`, `pin`, `unpin`, `owner/repo` argument and owner and repo flag completion, and installed-target suggestions.
- The exit status is 0 on success, 1 on error, and 2 when an interactive prompt is cancelled (for example with Ctrl-C).

## Development

### Running Tests

```bash
go test ./... -v
```

### Coverage Report

```bash
go test ./... -coverprofile=coverage.out
go tool cover -html=coverage.out
```

### Pre-commit Hooks

This project uses [pre-commit](https://pre-commit.com/) hooks to ensure code quality. The hooks run:

- **go test**: Runs all tests with race detection
- **go test coverage**: Ensures cmd package maintains ≥85% coverage
- **golangci-lint**: Comprehensive Go linting
- **commitizen**: Enforces conventional commit messages

To install pre-commit hooks:

```bash
# Install pre-commit (if not already installed)
pip install pre-commit

# Install the git hooks
pre-commit install --hook-type pre-commit --hook-type commit-msg

# Run hooks manually on all files
pre-commit run --all-files
```

The hooks will automatically run before each commit. To skip hooks temporarily:

```bash
git commit --no-verify
```
