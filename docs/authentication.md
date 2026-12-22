# Authentication

getRelease works without signing in. GitHub then allows 60 API requests an hour from your IP address. With a token you get 5,000, and you can install from private repositories the token can read. Downloads from public repositories on github.com don't count against either limit: getRelease makes them without the token, and uses it only to download from a private repository or a GitHub Enterprise Cloud host.

If you use the [GitHub CLI](https://cli.github.com/) and you're signed in, there's nothing to set up.

## Where the token comes from

getRelease uses the first of these it finds:

1. The `token` setting, or the `GETRELEASE_TOKEN` environment variable
2. `GH_TOKEN`
3. `GITHUB_TOKEN`. GitHub Codespaces sets it for you. In GitHub Actions, pass it to the step with `env`.
4. The GitHub CLI's own token, from `gh auth token`

If there's none, getRelease carries on without one and doesn't say so.

An environment variable or the GitHub CLI is a better place for a token than `config.yaml`. Wherever it is, `config show`, `config get` and `config set` hide it.

## GitHub Enterprise Cloud

getRelease works with GitHub Enterprise Cloud with data residency, where hosts end in `.ghe.com`. Name the host in any of these ways:

```sh
getRelease acme.ghe.com/acme/tool
getRelease acme.ghe.com/acme/tool@v1.2.0
getRelease https://acme.ghe.com/acme/tool
getRelease --url https://acme.ghe.com/acme/tool
getRelease acme/tool --host acme.ghe.com
getRelease --owner acme --repo tool --host acme.ghe.com
```

You only need to do it the first time. History records the host, so `upgrade` and later installs of `acme/tool` go to the same place.

- If you don't name a host, and history doesn't have one, getRelease uses github.com. It ignores variables such as `GH_HOST` on purpose, so that a leftover setting can't send a command to another host.
- The same `owner/repo` on two hosts is two packages. If a bare `owner/repo` matches both, the command fails rather than choosing. Use `host/owner/repo`, or `--host` with `--owner` and `--repo`.
- getRelease works out the API address from the host, such as `https://api.acme.ghe.com`, and asks the GitHub CLI for that host's token.
- Self-hosted GitHub Enterprise Server isn't supported. It uses your own domain and an `/api/v3` path.
