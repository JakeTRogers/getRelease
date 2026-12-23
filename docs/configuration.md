# Configuration

getRelease works without any setup. To change a setting, and to check the result:

```sh
getRelease config set installDir '~/.local/bin'
getRelease config show
```

## Where binaries go

Binaries are installed in `installDir`. That's `/usr/local/bin` on Linux and macOS, and `%LOCALAPPDATA%\getRelease\bin` on Windows. If the directory doesn't exist, getRelease creates it. If it isn't allowed to, the error shows the command that does.

Changing `installDir` only affects new installs. To move what you already have, use [`relocate`](upgrades.md#move-everything-to-another-directory).

### When sudo is used

`installCommand` decides how a binary is put in place:

| `installCommand` | What getRelease does |
| --- | --- |
| `auto` (the default) | Copies the binary itself. If you can't write to the directory, it runs `sudo install -m 755 {source} {target}` instead, except on Windows. |
| `''` (empty) | Copies the binary itself, and never uses `sudo`. |
| Your own command | Runs your command, with `{source}` and `{target}` replaced by the two paths. |

So the easiest way to avoid `sudo` is an `installDir` you can write to, such as `~/.local/bin`.

A command of your own is run directly, not through a shell, so quotes, pipes and variables don't work in it. For example:

```sh
getRelease config set installCommand 'doas install -m 755 {source} {target}'
```

On an install or an upgrade, getRelease makes the downloaded file executable before it runs your command. So a command that doesn't set the mode, such as `cp {source} {target}`, leaves a binary you can run.

If nobody may run the binary after your command, for example because `cp` keeps the mode of a file it writes over, getRelease makes it executable for everyone who may read it. It leaves any other mode your command sets, such as `700`, alone. If it isn't allowed to change the mode, for example because root owns the file, the install or upgrade fails, and the error shows the `chmod` command to run. Run that, then install or upgrade again.

If your command links to the downloaded file instead of copying it, also [keep the downloads](installing.md#what-happens-to-the-download).

### Deleting with sudo

[`uninstall`](upgrades.md#uninstall-a-package) deletes a package's binaries, and [`relocate`](upgrades.md#move-everything-to-another-directory) deletes the old copy of each binary it moves. Both try without `sudo` first. If you aren't allowed to delete the file:

- With `auto`, getRelease runs `sudo rm -f` on it, except on Windows or when `sudo` isn't on your `PATH`.
- With an empty `installCommand`, or one of your own, it never does.

If the file still can't be deleted, getRelease prints the `sudo rm` command so you can run it yourself. On Windows it only prints the error.

## All settings

| Key | Default | What it does |
| --- | --- | --- |
| `installDir` | See [above](#where-binaries-go) | Where binaries are installed |
| `installCommand` | `auto` | How they're [put in place](#when-sudo-is-used), and whether they may be [deleted with `sudo`](#deleting-with-sudo) |
| `downloadDir` | `~/install` | Where assets are downloaded |
| `keepDownloads` | `false` | Keeps downloads after a successful install or upgrade |
| `autoExtract` | `true` | Unpacks archives fetched with `--download-only`. Installs and upgrades always unpack them |
| `cooldown` | `10` | How many days old a release must be. `0` turns the [cooldown](cooldown.md) off |
| `trustedOwners` | None | Owners whose releases [skip the cooldown](cooldown.md#trust-an-owner) |
| `token` | None | A GitHub API token. There are [better places](authentication.md) for it |
| `assetPreferences.os` | Detected | The operating system an asset must be for |
| `assetPreferences.arch` | Detected | The architecture an asset must be for |
| `assetPreferences.formats` | `tar.gz`, `zip` | Preferred archive formats, best first |
| `assetPreferences.excludePatterns` | `*.deb`, `*.rpm`, `*.apk`, `*.msi`, `*.pkg`, `*.pkg.tar.zst` | Assets never to pick, unless you name one with [`--asset`](installing.md#pick-the-asset-yourself) |

## Change a setting

```sh
getRelease config set cooldown 5
getRelease config set assetPreferences.formats '["tar.gz","zip"]'
getRelease config reset cooldown
```

- A value is `true` or `false`, a whole number, text, or a list. Write a list as a JSON array or with commas: `tar.gz,zip`.
- `config set` writes only the key you name to `config.yaml`. It never writes a default or a value from the environment.
- `config reset` with no key deletes `config.yaml`, after asking. `--force` skips the question.
- `config edit` opens `config.yaml` in `$VISUAL` or `$EDITOR`.

## See a setting

```sh
getRelease config show
getRelease config get installDir
getRelease config get assetPreferences
```

These print the values getRelease works with, not the text of `config.yaml`:

- `~` at the start of `downloadDir` or `installDir` becomes your home directory.
- `assetPreferences.os` and `assetPreferences.arch` are spelled the way assets are matched, such as `darwin` for `macos` and `amd64` for `x86_64`.
- A malformed `trustedOwners` entry is left out, with a warning.
- Your `token` is hidden.

## Which value wins

getRelease uses the first of these that sets a key:

1. A command-line flag, such as `--cooldown`
2. Its environment variable
3. `config.yaml`
4. The default

An environment variable's name is `GETRELEASE_` and the key in capitals, with `_` for each dot. Its value is written as for `config set`, and an empty one counts as not set.

```sh
export GETRELEASE_INSTALLDIR="$HOME/.local/bin"
export GETRELEASE_ASSETPREFERENCES_FORMATS='["tar.gz","zip"]'
```

## Fix a value of the wrong type

`cooldown: soon` in `config.yaml`, or `GETRELEASE_COOLDOWN=soon`, is an error that names the key or the variable. It stops every command that reads the settings: installs, `upgrade`, `list`, `uninstall`, `relocate`, `config show` and `config get`.

- For `config.yaml`, run `getRelease config set <key> <value>` or `getRelease config reset <key>`. Both still work.
- For a variable, correct it or unset it in your environment.

## Where the files are

| | Settings: `config.yaml` | History: `history.json` |
| --- | --- | --- |
| Linux | `~/.config/getRelease`, or `$XDG_CONFIG_HOME/getRelease` | `~/.local/share/getRelease`, or `$XDG_DATA_HOME/getRelease` |
| macOS | `~/Library/Application Support/getRelease` | The same directory |
| Windows | `%APPDATA%\getRelease` | The same directory |

`getRelease config path` and `getRelease history path` print the exact paths.

## Shell completion

Run the line for your shell. To keep completion on, add the line to your shell's startup file.

```sh
# Bash
source <(getRelease completion bash)

# Zsh
source <(getRelease completion zsh)

# Fish
getRelease completion fish | source

# PowerShell
getRelease completion powershell | Out-String | Invoke-Expression
```

On its own, `getRelease completion <shell>` prints the script, in case you'd rather save it to a file.

Completion knows your history:

| Press Tab after | To complete |
| --- | --- |
| `getRelease`, `getRelease list` | Every `owner/repo` in history, next to the subcommands |
| `getRelease upgrade`, `pin`, `unpin`, `uninstall` | Packages with a binary that's still on disk, or that can't be checked |
| `--owner` (`-o`), `--repo` (`-r`) | Owners in history, and that owner's repositories |
| `getRelease pin --level` | `patch`, `minor` and `major` |
