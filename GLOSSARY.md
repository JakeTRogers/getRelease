# getRelease

getRelease installs binaries from GitHub releases onto the local machine and keeps track of what it installed so it can upgrade them later.

## Language

### Releases

**Release**:
A tagged GitHub release of a repository.
_Avoid_: Version, build

**Asset**:
One downloadable file attached to a Release: either an archive or a bare binary.
_Avoid_: Download, payload, artifact

**Asset pattern**:
A glob that names the kind of **Asset** a **Package** installs from, such as `bat-*-x86_64-unknown-linux-gnu.tar.gz`. The user gives it, or getRelease derives it from the Asset it chose by replacing the version with a wildcard.
_Avoid_: Asset filter, asset template, selector

**Release resolution**:
Choosing which Release of a repository to install: the latest, a requested tag, or the newest one the Pin level allows, after the Cooldown has had its say (which may substitute a Fallback release).
_Avoid_: Release selection, version resolution

**Asset choice**:
Choosing which **Asset** of a **Release** to install from: the one the user's **Asset pattern** names, or else the one that suits the machine best. When several tie, a derived **Asset pattern** or the user settles it.
_Avoid_: Asset selection, asset matching, asset resolution

### Supply-chain safety

**Cooldown**:
The minimum age, in days, that a Release and the Asset chosen from it must reach before getRelease will install them.
_Avoid_: Delay, quarantine, waiting period

**Fallback release**:
The newest Release old enough to pass the Cooldown, used instead of the latest Release when the latest is too young. A Fallback release is never used when the user asked for a specific tag.
_Avoid_: Previous release, older release

**Trusted owner**:
A GitHub owner on a specific Host whose Releases skip the Cooldown.
_Avoid_: Allowlisted owner, exempt owner

**Digest**:
The SHA-256 of an **Asset**'s bytes, as GitHub reports it for that Asset. **History** keeps the Digest of the Asset each **Package** was installed from.
_Avoid_: Checksum (a value read from a file in the Release), hash, fingerprint

### Installed software

**Package**:
A GitHub repository whose Release getRelease has installed and tracks for upgrades, identified by its Host plus owner/repo.
_Avoid_: Target, install, record, tracked install

**Install**:
Putting the **Binaries** of one **Release** on disk and recording its repository as a **Package** in **History**. It is the act; the thing it leaves behind is the **Package**.
_Avoid_: Setup, deploy

**Upgrade**:
An **Install** of a newer **Release** over an existing **Package**, as far as its **Pin level** allows.
_Avoid_: Update, bump

**Uninstall**:
Deleting a **Package**'s **Binaries** from disk and removing the **Package** from **History**. Removing a **Package** from **History** alone leaves its **Binaries** on disk and is not an Uninstall.
_Avoid_: Remove, delete, purge

**Outcome**:
What an **Install** or **Upgrade** did to a **Package**: installed, upgraded, downloaded only, would upgrade (a dry run), unchanged, or failed. An unchanged or failed Outcome says why.
_Avoid_: Result, status, report

**History**:
The persisted list of Packages getRelease has installed, with the Release, Host, Binaries, and Pin level of each. Upgrades, pinning, and shell completion read from it.
_Avoid_: Install log, registry, database

**Host**:
The GitHub site a Package comes from: `github.com` by default, or a GitHub Enterprise Cloud `*.ghe.com` tenant.
_Avoid_: Server, instance, domain

**Binary**:
An executable that getRelease installs from an Asset. It has an original name (as it appears in the Asset) and an Install-as name.
_Avoid_: Executable, program, tool (the README may say "tool" for what a newcomer wants to install)

**Install-as name**:
The name a Binary has once installed on disk. It equals the original name unless the user renamed it.
_Avoid_: Alias, installed name, rename

**Shadowed**:
Said of a **Binary** whose **Install-as name** leads to a different file on `PATH`, so that typing the name runs that file instead.
_Avoid_: Masked, hidden, overridden

**Install directory**:
The directory new Binaries are installed into. Changing it does not move Binaries already installed; History keeps each one at the path where it was installed until a Relocation.
_Avoid_: Install path (that is where one Binary lives), target directory, bin dir

**Relocation**:
Moving every Binary recorded in History to a new Install directory, updating its recorded path and removing the old copy. The new Install directory becomes the configured one.
_Avoid_: Migration, move, transfer

**Pin level**:
How far an **Upgrade**, or an **Install** that names no tag, may move a **Package** from its current **Release**: `patch` (no movement), `minor` (patch releases only), or `major` (minor and patch releases only). An **Install** of a requested tag is not limited by it.
_Avoid_: Pin policy, semver ceiling, version lock

**Target**:
What the user types to choose an existing Package on the command line: a binary name, owner/repo, or host/owner/repo. A binary name may leave out `.exe`, though an exact match wins. A bare owner/repo that matches Packages on more than one Host is ambiguous and is rejected. A binary name that matches more than one Package is ambiguous too: getRelease asks which one when it can prompt, and rejects it otherwise.
_Avoid_: Package (when meaning the selector rather than the thing selected)
