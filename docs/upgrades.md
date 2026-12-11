# Upgrades and pinning

Every repository you install from becomes a **package**. getRelease records its release, its binaries and where they are in its **history**. Upgrades, pinning and shell completion all work from that record.

## Upgrade

```sh
getRelease upgrade bat              # one package
getRelease upgrade --all            # every package
getRelease upgrade --all --dry-run  # only show what would happen
```

Name a package by one of its binaries, by `owner/repo` or by `host/owner/repo`. `--owner` and `--repo` work too, with `--host` when you need it. If several packages installed a binary with the name you give, getRelease asks which one you mean. Without a terminal to ask on, it fails and lists them.

- New releases have to pass the [cooldown](cooldown.md).
- Each binary is replaced where it is, even if you've changed `installDir` since, with the current [`installCommand`](configuration.md#when-sudo-is-used).
- `upgrade --all` reports on every package. One that fails doesn't stop the others.
- `upgrade --all` leaves a package alone when none of its binaries is on disk any more. `upgrade <name>` puts them back, but only when there's a newer release to move to. `getRelease owner/repo` always installs them again.
- A package is refused if its recorded path isn't absolute or doesn't end in a valid file name.

## Pin a package

A pin limits how far a package may be upgraded:

```sh
getRelease pin fzf --level minor
getRelease unpin fzf
```

| Level | What upgrades may install | At v1.4.2, that's |
| --- | --- | --- |
| `patch` (the default) | Nothing: the package stays where it is | v1.4.2 |
| `minor` | Patch releases in the current minor line | v1.4.x |
| `major` | Minor and patch releases in the current major line | v1.x |

`minor` and `major` need a package whose tag looks like `v1.4.2` or `1.4.2`.

- When the pin allows nothing newer, `upgrade` reports the package as unchanged, not as failed.
- A pin also limits an install that doesn't name a tag. `getRelease owner/repo` then installs the newest release the pin and the cooldown allow, even if that's the one you already have.
- A pin doesn't limit an install that names a tag. The package keeps its pin level, counted from the release you just installed.

## History

```sh
getRelease history list
```

```text
ID        REPO          TAG       PIN    BINARIES  INSTALLED   UPDATED
c483c412  sharkdp/bat   v0.27.0   -      bat       2026-12-11  2026-12-11
5006cd61  junegunn/fzf  v0.75.0   minor  fzf       2026-12-11  2026-12-11
f55f6e77  cli/cli       v2.106.0  -      gh        2026-12-11  2026-12-11
```

- `REPO` starts with the host when it isn't github.com.
- `PIN` is the pin level, or `-` when there's none.
- `INSTALLED` is when you first installed the package. `UPDATED` is when its record last changed: a reinstall, an upgrade or a pin.
- `--sort` orders the list by `binary` (the default), `owner`, `repo`, `installed` or `updated`.

### Uninstall a package

Delete its binaries, then clean up history:

```sh
sudo rm /usr/local/bin/bat
getRelease history prune
```

`history prune` forgets every package with no binary left on disk. Add `--dry-run` to see which ones first.

### Other history commands

| Command | What it does |
| --- | --- |
| `getRelease history remove bat` | Forgets a package, and leaves its binaries on disk. Takes an ID from `history list` too |
| `getRelease history clear` | Forgets every package, after asking. `--force` skips the question |
| `getRelease history edit` | Opens the history file in `$VISUAL` or `$EDITOR` |
| `getRelease history path` | Prints where the history file is |

## Move everything to another directory

Changing `installDir` leaves the binaries you already have where they are. `relocate` moves them all and changes `installDir` for you:

```sh
getRelease relocate ~/.local/bin --dry-run
getRelease relocate ~/.local/bin
```

It creates the directory if needed. Then, for each binary, it makes a copy there with the current [`installCommand`](configuration.md#when-sudo-is-used), updates history, and deletes the old copy, with `sudo` [if it has to](configuration.md#deleting-with-sudo). Nothing is downloaded. It reports on each binary, as JSON with `--format json`.

If you've set an `installCommand` of your own that uses `sudo`, and the new directory doesn't need it, run `getRelease config reset installCommand` first.

### When something is in the way

| What's wrong | What happens |
| --- | --- |
| The old copy can't be deleted, for example because you aren't allowed to and your `installCommand` isn't `auto` | The old copy stays, and `relocate` prints the `sudo rm` command that deletes it, except on Windows. History already points at the new copy |
| Another file has the same name in the new directory | The binary is skipped. The other file is never overwritten |
| The history record can't be trusted: its path isn't absolute, or a name in it isn't a plain file name, as in `../tool` | The binary is skipped. Nothing is looked up relative to the current directory, or written outside the new one |
| The binary can't be checked, for example because its directory can't be read | It counts as failed and stays where it is |
| Your `installCommand` makes links, and the binary is a regular file | It counts as failed, because a link to it would break. The new link is removed and the binary stays where it is. A binary that's a link itself is fine: it's linked again, to the file it points at |

In each of these cases, `relocate` exits with status 1. It still changes `installDir` if the only trouble was deleting old copies. Otherwise, fix the problem and run it again to finish the job.

A binary that's missing from disk isn't a problem: it's skipped and stays in history until `history prune` removes it. A link to a file that's gone counts as missing, here and for `history prune` and `upgrade --all`.

If several packages share one file, it's moved once and every record follows it.
