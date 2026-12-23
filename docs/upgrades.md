# Upgrades and pinning

Every repository you install from becomes a **package**. getRelease records its release, its binaries and where they are in its **history**. Upgrades, pinning and shell completion all work from that record.

## Upgrade

```sh
getRelease upgrade bat              # one package
getRelease upgrade --all            # every package
getRelease upgrade --all --dry-run  # only show what would happen
```

Name a package by one of its binaries, by `owner/repo` or by `host/owner/repo`. `--owner` and `--repo` work too, with `--host` when you need it. You can leave out the `.exe` of a binary's name: `bat` finds `bat.exe`, unless another package has a binary named exactly `bat`. If several packages installed a binary with the name you give, getRelease asks which one you mean. Without a terminal to ask on, it fails and lists them.

- New releases have to pass the [cooldown](cooldown.md).
- Each binary is replaced where it is, even if you've changed `installDir` since, with the current [`installCommand`](configuration.md#when-sudo-is-used).
- `upgrade --all` reports on every package. One that fails doesn't stop the others. One that stays where it is gets a single line that says why:

  ```text
  ✓  junegunn/fzf: already at the latest release (v0.75.0)
  ⏳ cli/cli: staying at v2.106.0, 2 newer releases inside the 10-day cooldown
  🔒 acme/tool: staying at v1.4.2, nothing newer within the Pin level

  📊 Summary: 3 checked, 0 upgraded, 3 unchanged, 0 failed
  ```

- `upgrade --all` leaves a package alone when none of its binaries is on disk any more. `upgrade <name>` puts them back, but only when there's a newer release to move to. `getRelease owner/repo` always installs them again.
- A binary that can't be checked, for example because its directory can't be read, counts as still on disk. So `upgrade --all` tries its package as `upgrade <name>` does, and reports it as failed when the binary can't be replaced.
- A package is refused if its recorded path isn't absolute or doesn't end in a valid file name.
- An upgrade prints the same notes as an install when a binary's name [runs another file, or none](installing.md#when-another-file-runs-or-none). `upgrade --all` names each directory that isn't on your `PATH` only once.

### Which asset an upgrade picks

An upgrade picks the file [as a new install does](installing.md#how-the-asset-is-picked). When several files tie, the kind the package was installed from wins, by its [asset pattern](installing.md#the-asset-pattern): from `bat-*-x86_64-unknown-linux-gnu.tar.gz`, it picks `bat-v0.28.0-x86_64-unknown-linux-gnu.tar.gz` among the files that tie with it. So `upgrade --all` doesn't need a terminal to ask on, as from cron or CI.

A pattern getRelease derived never outranks a file that comes out on top. When the file picked doesn't match it, as when a new release adds a kind of file that ranks higher, the package takes that file's pattern from then on, and a note says so:

```text
⚠️ Note: the asset pattern ripgrep-*-x86_64-unknown-linux-musl.tar.gz no longer matches the asset picked from BurntSushi/ripgrep 16.0.0: ripgrep-16.0.0-x86_64-unknown-linux-gnu.tar.gz
```

With `--format json`, the note isn't printed, and the [outcome](scripting.md#outcomes) has `unmatchedAssetPattern` instead.

A pattern you gave with [`--asset`](installing.md#pick-the-asset-yourself) decides instead: only the files it matches count. When none of the new release's files matches it, the upgrade of that package fails, since another kind of file isn't the one you asked for. `upgrade --all` goes on with the others. To move on, give another pattern with `getRelease owner/repo --asset <glob>`, or forget the package with `getRelease history remove` and install it again.

### Check for upgrades in a script

Add `--exit-code` to a dry run, and it exits with status 3 when it would upgrade a package, as `git diff --exit-code` does when it finds a difference. A cron job or a CI check can then test the [exit status](scripting.md#exit-status) instead of reading JSON:

```sh
getRelease upgrade --all --dry-run --exit-code >/dev/null
case $? in
  0) echo "Nothing to upgrade" ;;
  3) echo "Upgrades are waiting" ;;
  *) echo "The check failed" >&2 ;;
esac
```

- It works with `upgrade <name>` too, and needs `--dry-run`. It changes nothing but the exit status: what's printed, as text or as JSON, stays the same.
- A failure still exits with status 1, and a cancelled prompt with 2, even if a package would be upgraded.
- Without `--exit-code`, a dry run exits with 0 whether or not it would upgrade anything.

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

### Other history commands

| Command | What it does |
| --- | --- |
| `getRelease history remove bat` | Forgets a package, and leaves its binaries on disk. Takes an ID from `history list` too |
| `getRelease history prune` | Forgets every package with no binary left on disk. `--dry-run` shows which ones first |
| `getRelease history clear` | Forgets every package, after asking. `--force` skips the question |
| `getRelease history edit` | Opens the history file in `$VISUAL` or `$EDITOR` |
| `getRelease history path` | Prints where the history file is |

`history prune` keeps a package when one of its binaries can't be checked, for example because its directory can't be read, since the binary may still be there. With or without `--dry-run`, a note says which binary that is and why:

```text
⚠️ Note: acme/tool stays in history because a binary could not be checked: stat /opt/acme/bin/tool: permission denied
```

There's no note when another of the package's binaries is on disk, since the package stays anyway. If you know the binary is gone, forget the package with `getRelease history remove`.

## Uninstall a package

```sh
getRelease uninstall bat --dry-run  # only show what would happen
getRelease uninstall bat
```

This deletes the package's binaries, with `sudo` [if it has to](configuration.md#deleting-with-sudo), and then removes the package from history. It doesn't ask first, and a pin doesn't stop it.

Name the package [as for `upgrade`](#upgrade). An ID from `history list` doesn't work here.

It reports on each binary, as JSON with `--format json`. `--dry-run` deletes nothing, never runs `sudo`, and can't tell you whether `sudo` would be needed.

| What it finds | What happens |
| --- | --- |
| A binary that's missing from disk, or has no recorded path | It's skipped |
| A file that another package in history installed too | The file is kept, and the output names the other package |
| A link | The link is deleted, even if it leads nowhere. The file it points at is left alone |
| A binary that can't be deleted | `uninstall` deletes the others, prints the `sudo rm` command for this one, except on Windows, and exits with status 1. The package stays in history, so you can fix the problem and run it again to finish the job |
| A recorded path that isn't absolute, doesn't end in a valid file name, or is a directory | The whole package is refused, with status 1. Nothing is deleted. Correct the path with `history edit`, or forget the package with `history remove` |

If you aren't allowed to look in a binary's directory, only `sudo` can tell that the binary is already gone. So where getRelease doesn't run `sudo`, because `installCommand` is empty or your own, or `sudo` isn't on your `PATH`, `uninstall` keeps failing on that binary even after you've deleted it yourself. Once the file is gone, forget the package with `getRelease history remove`.

## Move everything to another directory

Changing `installDir` leaves the binaries you already have where they are. `relocate` moves them all and changes `installDir` for you:

```sh
getRelease relocate ~/.local/bin --dry-run
getRelease relocate ~/.local/bin
```

It creates the directory if needed. Then, for each binary, it makes a copy there with the current [`installCommand`](configuration.md#when-sudo-is-used), updates history, and deletes the old copy, with `sudo` [if it has to](configuration.md#deleting-with-sudo). Nothing is downloaded. It reports on each binary, as JSON with `--format json`.

When every move is over, `relocate` looks up on your `PATH` the name of each binary that's now in the new directory, including any that were there already. It prints the same notes as an install when a name [runs another file, or none](installing.md#when-another-file-runs-or-none). An old copy that couldn't be deleted counts as another file. The notes don't change the exit status.

With `--dry-run`, it only checks whether the new directory is on your `PATH`, and prints [the note about that](installing.md#the-directory-isnt-on-your-path) if it isn't. It can't tell you yet whether another file would run instead.

If you've set an `installCommand` of your own that uses `sudo`, and the new directory doesn't need it, run `getRelease config reset installCommand` first.

### When something is in the way

| What's wrong | What happens |
| --- | --- |
| The old copy can't be deleted, for example because you aren't allowed to and your `installCommand` isn't `auto` | The old copy stays, and `relocate` prints the `sudo rm` command that deletes it, except on Windows. History already points at the new copy |
| Another file has the same name in the new directory | The binary is skipped. The other file is never overwritten |
| The history record can't be trusted: its path isn't absolute, or a name in it isn't a plain file name, as in `../tool` | The binary is skipped. Nothing is looked up relative to the current directory, or written outside the new one |
| The binary can't be checked, for example because its directory can't be read | It counts as failed and stays where it is |
| Your `installCommand` makes links, and the binary is a regular file | It counts as failed, because a link to it would break. The new link is removed and the binary stays where it is. A binary that's a link itself is fine: it's linked again, to the file it points at |
| `config.yaml` can't be saved, for example because its directory is read-only | The binaries are moved, and history points at the new copies, but `installDir` isn't changed |

In each of these cases, `relocate` exits with status 1. It still changes `installDir` if the only trouble was deleting old copies. Otherwise, fix the problem and run it again to finish the job.

A binary that's missing from disk isn't a problem: it's skipped and stays in history until `history prune` removes it. A link to a file that's gone counts as missing, here and for `history prune` and `upgrade --all`.

If several packages share one file, it's moved once and every record follows it.
