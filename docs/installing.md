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

## How the asset is picked

1. Files getRelease can't install are skipped: checksums, signatures, metadata, and app packages such as `.dmg`. So is anything that matches [`assetPreferences.excludePatterns`](configuration.md#all-settings).
2. Files whose names don't mention your operating system and architecture are skipped. Other spellings count, such as `x86_64` for `amd64`.
3. The rest are ranked by archive format: `tar.gz` first and then `zip`, unless you [change the order](configuration.md#all-settings). On Linux, when the formats are equal, an asset built for glibc ranks above one built for musl.

If one file comes out on top, getRelease uses it without asking. If several tie, it asks you to choose. If none is left, the install fails and lists the files in the release.

getRelease unpacks `.tar.gz`, `.tar.xz`, `.tar.bz2`, `.tar` and `.zip` archives, and single files compressed with gzip, xz or bzip2. A file that's already a binary is installed as it is. Tar archives are unpacked with your system's `tar`, and single `.xz` files with `xz`.

## Archives with several binaries

getRelease asks whether to install all of them. Answer no to choose one.

## Install under another name

```sh
getRelease sharkdp/bat --install-as bat-preview
```

This works when exactly one binary is installed. Upgrades keep the name.

Without `--install-as`, a platform or version at the end of a binary's name is dropped: `shfmt_v3.10.0_linux_amd64` is installed as `shfmt`.

## Download without installing

```sh
getRelease sharkdp/fd --download-only
```

Each download goes into a directory of its own under `downloadDir`, which is `~/install` by default. Archives are unpacked there too, unless you set `autoExtract` to `false`.

## What happens to the download

After an install or upgrade, the download is deleted once the binaries are in place and history is saved. It's kept when you use `--download-only`, when the install fails, or when history can't be saved.

To keep every download:

```sh
getRelease config set keepDownloads true
```

Do this if your `installCommand` links to the downloaded file instead of copying it. Otherwise, deleting the download breaks the link.

If history can't be read, an install or upgrade stops before anything is downloaded.

## See what a repository offers

```sh
getRelease list junegunn/fzf            # the last 30 releases
getRelease list junegunn/fzf@v0.66.0    # the assets of one release
```

Use `--limit` to see more or fewer releases.

## All commands

| Command | What it does |
| --- | --- |
| `getRelease owner/repo` | Download, unpack and install a release |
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

Add `--help` to any command to see its flags, or `-v` to see more of what it's doing.
