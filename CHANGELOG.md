## v2.6.0 (2026-12-23)

### Feature

- **scripts**: add a command that lists what the tests don't catch

### Fix

- **history**: find a Binary by its name without .exe

## v2.5.0 (2026-12-23)

### Feature

- **history**: derive a missing Asset pattern as History is read

### Fix

- **relocate**: refuse an empty directory argument
- **relocate**: report the moves when the config can't be saved
- **history**: keep a Package whose Binary can't be examined
- **cmd**: refuse a flag with an empty value
- **pipeline**: make a Binary executable with any installCommand
- **history**: keep an Asset pattern given while another run upgrades

### Refactor

- **platform**: keep the helpers of the Asset choice private
- **platform**: carry what an Asset is chosen by as one value
- **platform**: finish the Asset choice and carry it as one value
- **cmd**: find the History file through a seam
- **history**: drop History.Path

## v2.4.0 (2026-12-22)

### Feature

- remember each Package's Asset pattern, and give one with --asset
- **platform**: take universal macOS builds, and amd64 under Rosetta 2
- **install**: install several repositories in one run
- check each download against its Digest
- **platform**: prefer musl builds on musl systems such as Alpine
- **install**: add --binary to choose Binaries without a prompt
- **archive**: unpack archives in Go and add zstd
- **release**: ship a verified install script and bare binaries
- **github**: retry transient GitHub failures
- **upgrade**: add --exit-code for scripts that check for upgrades
- **github**: download public assets without the token

### Fix

- **platform**: match a keyword wherever it stands alone in a name

### Refactor

- **pipeline**: name the Package an Upgrade replaces only once
- **pipeline**: say when a download goes unchecked
- **platform**: carry the C library and Rosetta 2 as one System
- **platform**: have ChooseAsset say when an Asset needs Rosetta 2
- **platform**: match every glob with one case-insensitive helper
- **cmd**: word what each command does to a Package in one place

## v2.3.1 (2026-12-15)

### Fix

- **deps**: bump golang.org/x/sys from 0.50.0 to 0.51.0

## v2.3.0 (2026-12-15)

### Feature

- print less by default for an Install or Upgrade
- log warnings as status lines
- mark status lines with an emoji and color

## v2.2.0 (2026-12-15)

### Feature

- **relocate**: say when a Binary is Shadowed or not on PATH
- say when a new Binary is Shadowed or not on PATH

## v2.1.1 (2026-12-12)

### Fix

- **release**: build with the latest Go 1.27 patch

### Refactor

- use current Go idioms
- **agents**: drop the generic Go style file

## v2.1.0 (2026-12-12)

### Feature

- add uninstall to delete a Package and its Binaries

### Fix

- **relocate**: delete old copies with sudo when needed
- **install**: use sudo only when the Install directory needs it
- add /v2 to the module path
- **install**: create missing install directory

### Refactor

- move shell quoting into its own package

## v2.0.1 (2026-12-11)

### Fix

- **deps**: bump github.com/charmbracelet/huh from 1.0.0 to 1.0.1

## v2.0.0 (2026-12-11)

### BREAKING CHANGE

- relocate --format json renames two statuses,
"invalid-name" to "invalid" and "install-failed" to "failed", and its
"package" field is now the Package label: owner/repo, prefixed with the
Host when that is not github.com.
Closes #68
- install --format json prints a list of Outcomes, the
shape upgrade prints, in place of its own result object. Read the
list's one element, by the field names the README gives for an Outcome.
Refs: #65

### Feature

- **install**: honour the Pin level when no tag is named

### Fix

- **config**: read and write config through the key table
- **relocate**: run Relocation through internal/relocate

### Refactor

- **config**: declare the config keys in one table
- **relocate**: add a module for Relocation
- **history**: own the two rules for a recorded install path
- run install and upgrade through internal/packages
- **packages**: add a module for Installs and Upgrades
- **resolve**: give the Cooldown policy its clock
- **pin**: describe a Pin level's range in one place
- **history**: persist every History change as it is made

## v1.8.0 (2026-12-10)

### Feature

- **upgrade**: report upgrade results as JSON with --format json
- run install and upgrade through one install pipeline
- **history**: resolve every Target through a deepened History

### Fix

- **history**: keep concurrent History changes by merging on save
- **history**: record new OS/Arch when a Package is reinstalled

### Refactor

- share option tables, flag sets and rendering across commands
- **cooldown**: move Release resolution into internal/resolve

## v1.7.0 (2026-11-26)

### Feature

- add relocate to move installs to a new directory

### Fix

- **cooldown**: scope trusted owners to their host
- **history**: key Packages by Host plus owner/repo

## v1.6.2 (2026-11-25)

### Fix

- **deps**: bump github.com/spf13/pflag from 1.0.10 to 1.1.0

## v1.6.1 (2026-11-25)

### Fix

- **deps**: bump golang.org/x/sys from 0.33.0 to 0.50.0 (#38)
- **deps**: bump go.yaml.in/yaml/v3 from 3.0.5 to 3.0.6 (#37)

### Refactor

- apply go fix modernizers for 1.27

## v1.6.0 (2026-10-04)

### Feature

- **cmd**: delete downloads after a successful install or upgrade
- **cmd**: accept owner/repo[@tag] as a positional repository argument

## v1.5.0 (2026-10-04)

### Feature

- **history**: show and sort by the last update in history list
- **github**: accept scp-like SSH repository URLs
- **github**: retry tags with or without a leading v
- **list**: mark prereleases and drafts in the release table
- **root**: show help when run without arguments and add --version

### Fix

- **cmd**: run $VISUAL/$EDITOR with arguments in edit commands
- **platform**: accept common OS and architecture aliases
- **config**: print map and list values from config get as YAML
- **github**: explain why a repository or release was not found
- **github**: page through releases when the limit exceeds 100
- **root**: show warnings by default
- **cmd**: share one work directory layout between install and upgrade
- **upgrade**: name packages owner/repo in upgrade output
- **cmd**: accept --owner/--repo as the target for upgrade, pin, and unpin
- **cmd**: exit with status 2 on cancelled prompts in every command
- **cmd**: unify confirmation prompts for config reset and history clear
- **cmd**: validate --format consistently and emit [] for empty JSON

## v1.4.3 (2026-10-04)

### Fix

- order cooldown output and recognize secondary rate limits
- **root**: report binaries a reinstall stops tracking
- **archive**: ignore libraries and helper scripts when finding binaries
- **history**: match owner and repo case-insensitively
- **upgrade**: don't downgrade releases newer than latest
- **install**: replace binaries atomically in CopyInstaller
- **github**: replace total download timeout with a stall timeout
- **archive**: decompress single-file .gz, .bz2, and .xz assets
- **upgrade**: match binaries whose names change between releases
- **config**: persist only the changed key when saving config

## v1.4.2 (2026-09-07)

### Fix

- **deps**: bump go.yaml.in/yaml/v3 from 3.0.4 to 3.0.5
- **deps**: bump github.com/mattn/go-isatty from 0.0.22 to 0.0.24

## v1.4.1 (2026-07-05)

### Fix

- **github**: scope gh auth tokens by host

## v1.4.0 (2026-07-05)

### Feature

- add release cooldown to harden against supply-chain attacks

## v1.3.0 (2026-07-04)

### Feature

- add authenticated GitHub API support with token resolution chain
- **build**: enable arm64 support for gorelease

## v1.2.2 (2026-07-03)

### Fix

- **completion**: add missing shell completion for format, config keys, and history remove

## v1.2.1 (2026-06-21)

### Fix

- **deps**: bump github.com/mattn/go-isatty from 0.0.20 to 0.0.22

## v1.2.0 (2026-04-11)

### Feature

- **pin**: add version pinning with pin/unpin commands and semver ceiling support

## v1.1.0 (2026-03-22)

### Feature

- **history**: add sorting and shell completion to history list

## v1.0.0 (2026-03-18)

### Feature

- initial release of getRelease tool to manage & automate GitHub package installs and upgrades
