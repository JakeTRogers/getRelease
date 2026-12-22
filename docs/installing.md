# Installing

```sh
getRelease sharkdp/bat
```

getRelease finds the latest release, picks the asset for your system, unpacks it, and puts the binary in your [install directory](configuration.md#where-binaries-go). It also remembers the repository as a package, so you can [upgrade](upgrades.md) it later.

You may get an older release than the latest one when:

- the latest is less than 10 days old. See [Cooldown](cooldown.md).
- you've pinned the package. See [Pin a package](upgrades.md#pin-a-package).
- the newer one is a prerelease. getRelease installs those only when you name their tag.

## Name the repository

| Form | Example |
| --- | --- |
| `owner/repo` | `getRelease junegunn/fzf` |
| `owner/repo@tag` | `getRelease junegunn/fzf@v0.66.0` |
| A URL | `getRelease https://github.com/junegunn/fzf` |
| `--url` | `getRelease --url https://github.com/junegunn/fzf` |
| `--owner` and `--repo` | `getRelease --owner junegunn --repo fzf --tag v0.66.0` |

- Use one form at a time, and give the tag once: as `@tag` or with `--tag`.
- Everything after the first `@` is the tag. The leading `v` is optional: `@0.66.0` finds `v0.66.0` too.
- A URL that starts with `https://`, `ssh://` or `git@host:` can't take `@tag`. Use `--tag` with it.
- For a repository on a `*.ghe.com` host, see [GitHub Enterprise Cloud](authentication.md#github-enterprise-cloud).

## Install several at once

```sh
getRelease sharkdp/bat junegunn/fzf@v0.66.0 BurntSushi/ripgrep
```

getRelease installs each repository in turn, the way `upgrade --all` upgrades each package:

- Each one can take its own `@tag`.
- Every repository is checked first, so a typo in the last one stops the run before anything is downloaded.
- One that fails doesn't stop the others. Its failure is printed as it happens, a summary ends the run, and the exit status is 1 if any failed:

  ```text
  📊 Summary: 3 repositories, 2 installed, 1 failed
  ```

- `--tag`, `--url`, `--owner`, `--repo`, `--install-as`, `--binary` and `--asset` name a single repository or describe a single install, so they're refused with more than one. `--host`, `--download-only` and `--cooldown` apply to each.
- On a terminal, prompts still appear, one repository at a time. If you cancel one, the run stops there, and what was installed before it stays installed.
- With `--format json`, it prints one array, with an [outcome](scripting.md#outcomes) for each repository.

## How the asset is picked

1. Files getRelease can't install are skipped: checksums, signatures, metadata, and app packages such as `.dmg`. So is anything that matches [`assetPreferences.excludePatterns`](configuration.md#all-settings).
2. Files whose names don't mention your operating system and architecture are skipped. Other spellings count, such as `x86_64` for `amd64`. On macOS, a universal file, whose name says `all`, `universal` or `universal2` where the architecture goes, counts for every architecture.
3. The rest are ranked by archive format: `tar.gz` first and then `zip`, unless you [change the order](configuration.md#all-settings). On macOS, a file built for your architecture ranks above a universal one, whatever their formats. On Linux, when the formats are equal, an asset built for glibc ranks above one built for musl, except [on a system with musl](#on-alpine-and-other-systems-with-musl).

If one file comes out on top, getRelease uses it without asking. If several tie, it asks you to choose. If none is left, the install fails and lists the files in the release.

For a package you've installed before, a tie goes to the kind of file it came from, by its [asset pattern](#the-asset-pattern), before you're asked. To name the file yourself, use [`--asset`](#pick-the-asset-yourself).

getRelease unpacks `.tar.gz`, `.tar.xz`, `.tar.bz2`, `.tar.zst`, `.tar` and `.zip` archives, and single files compressed with gzip, xz, bzip2 or zstd. It needs no other program for this, not even `tar`. A file that's already a binary is installed as it is.

The install fails if an archive holds a file that would land outside the directory it's unpacked into: one with an absolute path, a path that goes up with `..`, or a link that leads outside. Device files and other special files in an archive are skipped.

### On Alpine and other systems with musl

Most Linux systems run binaries with the glibc C library. Alpine and a few others use musl instead, and a binary built for glibc doesn't run there. getRelease knows your system uses musl when `/bin/sh` runs with musl's loader, such as `ld-musl-x86_64.so.1`. A system with glibc can have that loader too, for building with musl, so finding it isn't enough. Only when `/bin/sh` can't tell, because it's missing, can't be read, isn't an ELF program or is linked statically, does getRelease look for the loader for your architecture in `/lib`. Then:

- Files built for glibc, whose names say `gnu` or `glibc`, are skipped. If nothing else is left, the install fails and lists the files in the release.
- A file whose name says neither still counts: most Go binaries, for example, run anywhere. When the formats are equal, one built for musl ranks above it.
- Upgrades follow the same rules, even for a package that was installed from a file built for glibc.
- A file you name with [`--asset`](#pick-the-asset-yourself) is installed, glibc or not.

### On a Mac with Apple silicon

A Mac with Apple silicon also runs programs built for Intel Macs, under Rosetta 2. So when a release has no file for `arm64` and no universal one, getRelease takes one built for `amd64`, as long as Rosetta 2 is installed, and says so:

```text
⚠️ No asset for darwin/arm64 — taking tool_darwin_amd64.tar.gz, built for amd64, to run under Rosetta 2
```

With `--format json`, the line isn't printed, and the [outcome](scripting.md#outcomes) has `"rosetta": true` instead.

- getRelease knows Rosetta 2 is installed when `arch -arch x86_64 /usr/bin/true` works. To install it, run `softwareupdate --install-rosetta`.
- Without Rosetta 2, the install fails and lists the files in the release. The error names your system as `darwin/arm64 (without Rosetta 2)`.
- A package installed from a file built for `amd64` moves to one for `arm64`, or a universal one, at its first upgrade to a release that has one.
- A file you name with [`--asset`](#pick-the-asset-yourself) is installed whatever it's built for, with or without Rosetta 2, and without the line above.

### The asset pattern

getRelease remembers the kind of file each package installs from as an **asset pattern**: the name of the file it picked, with the release's version replaced by `*`. `bat-v0.27.0-x86_64-unknown-linux-gnu.tar.gz` gives `bat-*-x86_64-unknown-linux-gnu.tar.gz`, and a name without the version is its own pattern. Patterns ignore case.

[Upgrades](upgrades.md#which-asset-an-upgrade-picks) and reinstalls rank the files as a new install does. A pattern getRelease derived only settles a tie, so a choice you made among files that tied isn't asked again: of the files that tie, it takes the one whose name differs only in its version from the file the package was installed from, or else the only one it matches. If it matches several of them or none, you're asked to choose, as for a new install. When one file comes out on top, it's used whatever the pattern says, and the package takes that file's pattern from then on. A pattern you gave with [`--asset`](#pick-the-asset-yourself) decides instead, as it did when you gave it.

A package installed before getRelease kept asset patterns gets one at its next upgrade or reinstall, from the file and release that history recorded. `history list --format json` shows each package's `assetPattern`.

## Pick the asset yourself

```sh
getRelease BurntSushi/ripgrep --asset '*-x86_64-unknown-linux-musl.tar.gz'
```

`--asset` takes a glob that names the file to install, in place of your system:

- Only files whose names match it count, whatever operating system, architecture or C library they're built for. Files getRelease can't install, such as checksums and signatures, are still skipped. [`assetPreferences.excludePatterns`](configuration.md#all-settings) doesn't apply: a file it excludes is installed if you name it.
- The glob ignores case. Quote it, so that your shell leaves it alone.
- If it matches several files, they're ranked by archive format alone, and if several tie, getRelease asks you to choose. If it matches none, the install fails and lists the files in the release.
- The package keeps the glob as its [asset pattern](#the-asset-pattern), and its [upgrades](upgrades.md#which-asset-an-upgrade-picks) stick to it. A reinstall keeps it too. Only another `--asset` replaces it, or [`history remove`](upgrades.md#other-history-commands), which forgets the whole package.

## Archives with several binaries

getRelease asks whether to install all of them. Answer no to choose one.

To choose without a prompt, as a script has to, name them with `--binary`:

```sh
getRelease astral-sh/uv --binary uv     # uv, but not uvx
getRelease astral-sh/uv --binary '*'    # every binary
```

- `--binary` takes a glob. It matches each binary's file name, wherever the binary is in the archive, and ignores case. An asset that's a binary itself goes by its own name.
- Repeat `--binary` to choose more. Each one has to match a binary. If one doesn't, the install fails and lists the binaries it found.
- What you choose isn't remembered. An upgrade replaces the binaries you installed, and a binary that a later release adds is installed only when you install the package again.

## Install under another name

```sh
getRelease sharkdp/bat --install-as bat-preview
```

This works when exactly one binary is installed. If the archive has several, choose one with [`--binary`](#archives-with-several-binaries). Upgrades keep the name.

Without `--install-as`, a platform or version at the end of a binary's name is dropped: `shfmt_v3.10.0_linux_amd64` is installed as `shfmt`.

## Download without installing

```sh
getRelease sharkdp/fd --download-only
```

Each download goes into a directory of its own under `downloadDir`, which is `~/install` by default. Archives are unpacked there too, unless you set `autoExtract` to `false`.

## What it prints

```text
🔄 Installing sharkdp/bat v0.27.0
  Downloading bat-v0.27.0-x86_64-unknown-linux-gnu.tar.gz...
  Installing bat-v0.27.0-x86_64-unknown-linux-gnu/bat -> /usr/local/bin/bat
📦 Installed sharkdp/bat v0.27.0 -> /usr/local/bin/bat
📰 Review the release notes: https://github.com/sharkdp/bat/releases/tag/v0.27.0
```

To see more, add one of these to an install or an upgrade:

| Flag | What it adds |
| --- | --- |
| `-v` | The details of each step: the pin level, the tag that's used when the one you asked for isn't found, the release's name and tag, the asset with its size and how it was picked, the size of the download, a note when the asset has no [digest](#what-happens-to-the-download) to check it against, where it was unpacked, and the directory that was deleted afterwards. With `upgrade --dry-run`, the download URL too |
| `-vv` | All of that, and the debug log. A warning is then a record in that log instead of a `⚠️ Warning:` line |

Every command marks the lines that say what it did. In a terminal they're also in color, from your terminal's theme: green for something that worked, blue for what's starting or what a dry run would do, yellow for a warning or something left out, and red for a failure. A line marked `✓` has no color, since there's nothing to act on.

There's no color when you send the output to a file or another program, when `NO_COLOR` is set, or when `TERM` is `dumb`. The emoji are always printed.

## What happens to the download

GitHub reports a **digest** for each file in a release: the SHA-256 of its contents. getRelease checks every download against it, with `--download-only` too. If they don't match, the file is refused before it's unpacked, and nothing is installed. Files uploaded before June 2025 have no digest. getRelease installs them unchecked, and `-v` says so.

History keeps the digest of the file each package was installed from, so a file that's [replaced after you installed it](cooldown.md#when-a-file-changed-after-you-installed-it) is refused too.

After an install or upgrade, the download is deleted once the binaries are in place and history is saved. It's kept when you use `--download-only`, when the install fails, or when history can't be saved. A run that fails says where it is:

```text
  The download was kept in /home/me/install/bat-20261215T152249-2363571370
```

To keep every download:

```sh
getRelease config set keepDownloads true
```

Do this if your `installCommand` links to the downloaded file instead of copying it. Otherwise, deleting the download breaks the link.

If history can't be read, an install or upgrade stops before anything is downloaded.

## When another file runs, or none

After an install or an upgrade, getRelease looks up each binary it put on disk by name on your `PATH`. If the name leads to another file, or to none, getRelease prints a note. The install or upgrade still counts as a success, and the exit status is the same.

A missing note doesn't always mean that the name runs the new binary. getRelease also stays silent when it can't be sure: when it can't look at one of the two files, or when the name is found through an entry in your `PATH` that's relative to the current directory, such as `.`.

With `--format json`, no note is printed. The [outcome](scripting.md#outcomes) lists the binaries in `shadowed` and `notOnPath` instead.

### Another file comes first

```text
⚠️ Note: bat on your PATH is /usr/bin/bat, not /home/me/.local/bin/bat
```

The new binary is **shadowed**: when you type `bat`, the other file runs. Often it's a copy that your system's package manager installed. To fix it, do one of these:

- Put the directory of the new binary before the other one [on your `PATH`](#add-a-directory-to-your-path). On Windows, this doesn't help if the other file is in a directory on the system `Path`, such as `C:\Windows\System32`, because Windows searches those before the ones in your account's `Path`. Keep both files instead, or remove the other one if it didn't come with Windows.
- Remove the other file, with whatever installed it.
- Keep both: [uninstall](upgrades.md#uninstall-a-package) the new one, then [install it under another name](#install-under-another-name).

### The directory isn't on your PATH

```text
⚠️ Note: /home/me/.local/bin is not on your PATH; add it to run what is installed there by name
```

Your shell finds nothing under the binary's name. The note appears once for each directory, however many binaries are in it. To fix it, do one of these:

- [Add the directory to your `PATH`](#add-a-directory-to-your-path).
- [Move everything](upgrades.md#move-everything-to-another-directory) to a directory that's already on it.

### Add a directory to your PATH

On Linux and macOS, add this line to your shell's startup file, such as `~/.bashrc` or `~/.zshrc`, and open a new terminal:

```sh
export PATH="$HOME/.local/bin:$PATH"
```

On Windows, search the Start menu for "Edit environment variables for your account", add the directory to `Path`, and open a new terminal. To put it before another directory in that list, move it up.

If the wrong file still runs and there's no note, look for an alias or a shell function with that name. getRelease can't see those, or the locations your shell remembers until you open a new terminal. It also [stays silent when it can't be sure](#when-another-file-runs-or-none) which file runs.

## See what a repository offers

```sh
getRelease list junegunn/fzf            # the last 30 releases
getRelease list junegunn/fzf@v0.66.0    # the assets of one release
```

Use `--limit` to see more or fewer releases.

## All commands

| Command | What it does |
| --- | --- |
| `getRelease owner/repo` | Download, unpack and install a release. Name [several repositories](#install-several-at-once) to install each in turn |
| `getRelease list` | List a repository's releases, or the assets of one release |
| `getRelease upgrade` | [Upgrade](upgrades.md#upgrade) one package, or all of them |
| `getRelease pin` | [Limit](upgrades.md#pin-a-package) how far a package may be upgraded |
| `getRelease unpin` | Lift that limit |
| `getRelease history` | [See and tidy](upgrades.md#history) the record of what's installed |
| `getRelease uninstall` | [Delete](upgrades.md#uninstall-a-package) a package's binaries and forget the package |
| `getRelease relocate` | [Move](upgrades.md#move-everything-to-another-directory) every installed binary to another directory |
| `getRelease config` | [See and change](configuration.md) settings |
| `getRelease completion` | Print a [shell completion](configuration.md#shell-completion) script |
| `getRelease version` | Print the version and platform |

Add `--help` to any command to see its flags. To see more of what an install or an upgrade does, add [`-v` or `-vv`](#what-it-prints).
