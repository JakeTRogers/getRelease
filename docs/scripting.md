# Scripting

## Exit status

| Status | Meaning |
| --- | --- |
| `0` | It worked |
| `1` | Something failed |
| `2` | You cancelled a prompt, for example with Ctrl-C |
| `3` | [`upgrade --dry-run --exit-code`](upgrades.md#check-for-upgrades-in-a-script) found a package it would upgrade |

When more than one applies, `2` wins over `1`, and `1` over `3`.

## Empty values

`--tag`, `--host`, `--url`, `--owner`, `--repo`, `--install-as`, `--asset` and `--binary` need a value. An empty one, as an unset variable gives, is an error on every command that has the flag. The command names the flag and exits with status 1 before it downloads or changes anything:

```sh
getRelease cli/tool --tag "$TAG"           # fails when TAG is unset or empty
getRelease cli/tool ${TAG:+"--tag=$TAG"}   # leaves --tag out instead
```

The directory you give [`relocate`](upgrades.md#move-everything-to-another-directory) needs a value too. An empty value is an error with status 1, with `--dry-run` as well, and nothing is moved or changed. To move everything to the current directory, name it with a dot: `getRelease relocate .`

## Prompts

getRelease can only ask questions on a terminal. Without one, these fail instead:

- An install where several assets suit your system equally well. Name the one you want with [`--asset`](installing.md#pick-the-asset-yourself), or change [`assetPreferences`](configuration.md#all-settings) so that one wins. For a package installed before, its [asset pattern](upgrades.md#which-asset-an-upgrade-picks) settles such a tie, so an upgrade asks only when the pattern doesn't single one out.
- An install of an archive with several binaries. Choose them with [`--binary`](installing.md#archives-with-several-binaries).
- A binary name that several packages installed. Use `owner/repo`.
- `history clear`, and `config reset` with no key. Add `--force`.

## JSON output

Text output is for people: it has emoji in it, in a pipe too, and its wording can change. For a script, add `--format json` to any of these:

| Command | What it prints |
| --- | --- |
| `getRelease owner/repo`, `getRelease upgrade` | An array of [outcomes](#outcomes) |
| `getRelease list` | An array of releases, or of assets when you name a tag, with the fields GitHub gives them |
| `getRelease history list` | An array of packages, as history records them. Each one's `asset` has its [`digest`](installing.md#what-happens-to-the-download), unless history has none. Its `assetPattern` has the `glob` of its [asset pattern](installing.md#the-asset-pattern), and `given`, which is `true` when you gave it with `--asset` |
| `getRelease uninstall` | [What happened](#uninstall) to each binary and to the package |
| `getRelease relocate` | [What happened](#relocation) to each binary |
| `getRelease config show` | Every setting |

For example, to see what an upgrade changed:

```sh
getRelease upgrade --all --format json |
  jq -r '.[] | select(.outcome == "upgraded") | "\(.label) \(.from) -> \(.to)"'
```

## Outcomes

An install or an upgrade prints one outcome for each package. For `getRelease owner/repo` and `upgrade <name>` that's an array of one. For [several repositories](installing.md#install-several-at-once) it's one for each, in the order you named them. For `upgrade --all` it's every package in history, in the order they're recorded, including those with no binary left on disk. If history is empty, it's `[]`.

If an install or an upgrade fails, the array is still printed, with the failure in it, and the exit status is 1, even when the others in the run worked. No JSON is printed if you cancel a prompt, even after others in the run were installed or upgraded, or if getRelease can't start, for example because a setting is wrong.

`outcome`, `host`, `owner`, `repo` and `label` are always there. The rest appear only when they apply:

| Field | What it holds |
| --- | --- |
| `outcome` | `installed`, `upgraded`, `downloaded` (with `--download-only`), `would-upgrade` (with `upgrade --dry-run`), `unchanged` or `failed` |
| `host`, `owner`, `repo` | Where the package comes from |
| `label` | The name text output uses: `owner/repo`, after the host when it isn't github.com |
| `from` | The tag the package was at before, if it was installed |
| `to`, `releaseName` | The tag and name of the release that was installed, upgraded to or downloaded, or that a dry run would upgrade to. Missing when nothing changed, or when it failed before a release was chosen |
| `requestedTag` | The tag you asked for |
| `reason` | Why the package is [unchanged](#reasons) |
| `blockedByCooldown` | How many newer releases the cooldown kept out, when that's the reason |
| `error` | What went wrong, when the outcome is `failed` |
| `cooldown` | Set when a [fallback release](cooldown.md#when-the-latest-release-is-too-new) was used: the cooldown in `days`, the `skippedTag` that was too new, and its age in `skippedAgeDays` |
| `asset` | The asset that was picked, with the fields GitHub gives it. Its [`digest`](installing.md#what-happens-to-the-download) is left out when GitHub reports none |
| `rosetta` | `true` when the asset is built for `amd64` and runs [under Rosetta 2](installing.md#on-a-mac-with-apple-silicon), because a Mac with Apple silicon had no other to take |
| `unmatchedAssetPattern` | The package's [asset pattern](upgrades.md#which-asset-an-upgrade-picks), when it no longer matches the asset that was picked |
| `downloadPath`, `downloadSize`, `extractDir` | Where the asset was downloaded, its size in bytes, and where it was unpacked |
| `downloadRemoved` | `true` once the download has been deleted after the install |
| `binaries` | The `name`, `installedAs` and `installPath` of each binary that was installed or upgraded |
| `untracked` | Paths of an earlier install's binaries that history no longer tracks, and that are still on disk or can't be checked |
| `shadowed` | The binaries that were installed or upgraded, but whose name [runs another file](installing.md#another-file-comes-first): the `installPath` of each, and the file that runs instead in `by` |
| `notOnPath` | Paths of the binaries that were installed or upgraded, but whose name [isn't found](installing.md#the-directory-isnt-on-your-path) on your `PATH` |

### Reasons

| `reason` | Why nothing changed |
| --- | --- |
| `already-newest` | The package is at the latest release |
| `pinned` | Its pin level allows nothing newer |
| `blocked-by-cooldown` | Every newer release it could move to is too new |
| `would-downgrade` | The installed release is newer than the latest one |
| `no-binary-on-disk` | With `--all`: none of its binaries is on disk |

### Example

`upgrade --all` with two packages. The first was upgraded to a fallback release. The second is pinned.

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
      "digest": "sha256:5b1c3e5ad6b8e2f0b8f7a43b4a2b0d8e1c9f7e6d5c4b3a29181716151413121f",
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

## Uninstall

`uninstall` prints one object:

| Field | What it holds |
| --- | --- |
| `dryRun` | `true` with `--dry-run` |
| `package` | The package: `owner/repo`, after the host when it isn't github.com |
| `removedFromHistory` | Whether the package was removed from history |
| `binaries` | One entry for each binary, with its `binary`, `path` and `status`. When it couldn't be deleted, `error` says why, and `hint` is a command that deletes it, except on Windows. Once it's deleted, run `uninstall` again to remove the package from history |

`status` is `deleted`, `would-delete` (with `--dry-run`), `missing`, `kept` or `failed`. A `kept` binary is a file that other packages installed too, and `keptFor` lists them.

If a binary is `failed`, the exit status is 1. No JSON is printed if the [whole package is refused](upgrades.md#uninstall-a-package).

## Relocation

`relocate` prints one object:

| Field | What it holds |
| --- | --- |
| `dryRun` | `true` with `--dry-run` |
| `installDir` | The new directory |
| `installDirUpdated` | Whether the `installDir` setting was changed to it |
| `binaries` | One entry for each binary, with its `package`, `binary`, `from`, `to` and `status`. When the status is `invalid`, `failed` or `remove-failed`, `error` says why. When it's `remove-failed`, `hint` is a command that finishes the job, except on Windows |
| `shadowed` | The binaries in the new directory whose name [runs another file](installing.md#another-file-comes-first): the `installPath` of each, and the file that runs instead in `by`. Left out when there are none, and always with `--dry-run` |
| `notOnPath` | Paths of the binaries in the new directory whose name [isn't found](installing.md#the-directory-isnt-on-your-path) on your `PATH`. With `--dry-run`, if that directory isn't on your `PATH`, the path each binary would have there. Left out when there are none |

A file that several packages share is listed once in `shadowed` and `notOnPath`.

`status` is `moved`, `would-move` (with `--dry-run`), `in-place`, `missing`, `conflict`, `invalid`, `failed` or `remove-failed`. [When something is in the way](upgrades.md#when-something-is-in-the-way) explains the last four.

If the binaries were moved but `config.yaml` can't be saved, the object is still printed, with the result of every binary. `installDirUpdated` is `false`, and the exit status is 1. Once `config.yaml` can be saved, run `relocate` again: it finds the binaries `in-place` and sets `installDir`.
