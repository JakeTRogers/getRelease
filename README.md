<h1 align="center">getRelease</h1>

<p align="center"><strong>Install command-line tools straight from GitHub releases. Upgrade them all with one command.</strong></p>

<p align="center">
  <a href="https://github.com/JakeTRogers/getRelease/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/JakeTRogers/getRelease"></a>
  <a href="https://github.com/JakeTRogers/getRelease/actions/workflows/test.yml"><img alt="Tests" src="https://github.com/JakeTRogers/getRelease/actions/workflows/test.yml/badge.svg"></a>
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-orange"></a>
  <img alt="Linux, macOS, Windows" src="https://img.shields.io/badge/Linux%20%7C%20macOS%20%7C%20Windows-555">
</p>

<p align="center"><img alt="getRelease installs fzf, then upgrades everything: bat moves to v0.27.0, and GitHub CLI stays at v2.106.0 because its newer releases are inside the 10-day cooldown." src=".github/assets/demo.svg" width="100%"></p>

## What it does for you

- 🎯 **Picks the right file.** ripgrep 16.0.0 comes as 34 files. getRelease downloads the one for your system, unpacks it, and installs the binary.
- 🔄 **Remembers what you have.** One `getRelease upgrade --all` brings every tool up to date.
- 🛡️ **Skips brand-new releases.** When a project is hijacked, the bad release is usually caught within days. getRelease waits 10.
- 🔑 **Installs private tools too.** Signed in to the GitHub CLI? getRelease uses its token to [reach private repositories](docs/authentication.md), on github.com or your company's GitHub Enterprise Cloud host (`*.ghe.com`).

## Install

On Linux or macOS:

```sh
curl -fsSL https://github.com/JakeTRogers/getRelease/releases/latest/download/install.sh | sh
```

The script checks getRelease against the release's checksums, then has getRelease install itself, so `getRelease upgrade --all` keeps it up to date too. It skips the cooldown: running the script already means trusting the latest release.

With Go, run `go install github.com/JakeTRogers/getRelease/v2@latest`. On Windows, unpack the `.zip` from the [latest release](https://github.com/JakeTRogers/getRelease/releases/latest) into a directory on your `PATH`.

<details>
<summary>Prefer not to use <code>sudo</code>?</summary>

getRelease puts itself and every tool in `/usr/local/bin`, with `sudo` if it can't write there. To use a directory you own that's on your `PATH` instead, name it at the end:

```sh
curl -fsSL https://github.com/JakeTRogers/getRelease/releases/latest/download/install.sh | sh -s -- ~/.local/bin
```

</details>

## What do you want to do?

| I want to… | Run this |
| --- | --- |
| **Install** a tool | `getRelease sharkdp/bat` |
| **Choose** the release myself | `getRelease junegunn/fzf@v0.66.0` |
| **Upgrade** everything | `getRelease upgrade --all` |
| **Preview** the upgrades first | `getRelease upgrade --all --dry-run` |
| **Hold** a tool to its current minor line | `getRelease pin fzf --level minor` |
| **See** what I've installed | `getRelease history list` |
| **Download** without installing | `getRelease sharkdp/fd --download-only` |
| **Move** everything to another directory | `getRelease relocate ~/.local/bin` |
| **Uninstall** a tool | `getRelease uninstall bat` |

## Documentation

- [Installing](docs/installing.md): naming a repository, how the file is picked, every command
- [Configuration](docs/configuration.md): where things are installed, every setting, shell completion
- [Cooldown](docs/cooldown.md): how it works, changing it, trusting an owner
- [Upgrades and pinning](docs/upgrades.md): pin levels, history, uninstalling, moving to another directory
- [Scripting](docs/scripting.md): JSON output, exit codes
- [Authentication](docs/authentication.md): rate limits, private repositories, GitHub Enterprise Cloud
- [Contributing](CONTRIBUTING.md): tests, hooks, redrawing the demo
