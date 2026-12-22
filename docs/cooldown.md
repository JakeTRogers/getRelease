# Cooldown

A brand-new release is the riskiest one to install. When someone takes over a project and publishes a bad release, it's usually found and pulled within days. So getRelease doesn't install a release until it's 10 days old. That wait is the **cooldown**.

## When the latest release is too new

getRelease installs the newest release that's old enough instead, called the fallback release, and says so:

```text
⏳ Release v1.4.0 is 2 day(s) old, cooldown is 10 days — falling back to v1.3.2
```

`upgrade` does the same. If nothing newer than what you have is old enough, it leaves the package alone:

```text
⏳ cli/cli: staying at v2.106.0, 2 newer releases inside the 10-day cooldown
```

## When you ask for a release by tag

There's no fallback. If the release is too new, the install fails, and the error tells you how to install it anyway.

## When a file changed after the release

Swapping a file on an old release is a common way to tamper with it. So getRelease also checks when the asset itself was uploaded. If that's inside the cooldown, the asset is refused, even when the release is old enough.

## When a file changed after you installed it

History keeps the [digest](installing.md#what-happens-to-the-download) of the file each package was installed from. When you install the same release again and getRelease picks a file with the same name, GitHub must still report that digest. If it reports another one, or none, the file was replaced after you installed it, however long ago that was. The install is refused, with `--download-only` too, and nothing is downloaded. The error shows both digests and when the new file was uploaded.

Neither `--cooldown 0` nor a trusted owner skips this. To accept the new file, forget the package and install it again:

```sh
getRelease history remove sharkdp/bat
getRelease sharkdp/bat@v0.27.0
```

`history remove` forgets the package's pin level too, so pin it again if it had one.

A package installed before getRelease kept digests has none in history. Nothing is compared until its next install or upgrade records one.

## Change the cooldown

```sh
# For one run. 0 turns it off.
getRelease sharkdp/bat --cooldown 0

# For good
getRelease config set cooldown 5

# With an environment variable
export GETRELEASE_COOLDOWN=5
```

`--cooldown` works with `upgrade` too.

## Trust an owner

Releases from owners you trust, such as your own, skip the cooldown:

```sh
getRelease config set trustedOwners 'JakeTRogers'
```

Each entry names an owner on one host:

| Entry | Who it trusts |
| --- | --- |
| `JakeTRogers` | JakeTRogers on github.com, and not an owner of the same name on a `*.ghe.com` host |
| `github.com/JakeTRogers` | The same |
| `acme.ghe.com/acme` | acme on acme.ghe.com |

Upper and lower case don't matter. `config set` replaces the whole list, so name every owner at once:

```sh
getRelease config set trustedOwners '["JakeTRogers","acme.ghe.com/acme"]'
```

Or edit `config.yaml`:

```yaml
trustedOwners:
  - JakeTRogers         # JakeTRogers on github.com
  - acme.ghe.com/acme   # acme on acme.ghe.com
```

When the cooldown blocks a release you asked for, the error names the exact entry that would trust its owner.

`config set` refuses a malformed entry, such as `a/b/c`, `/owner`, `host/` or a host that isn't supported, and changes nothing. One that's already in `config.yaml` or in `GETRELEASE_TRUSTEDOWNERS` is ignored, with a warning.
