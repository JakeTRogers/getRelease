# A Dev Container Feature

getRelease isn't published as a Dev Container Feature that installs getRelease and a list of repositories while a container image is built, as the `gh-release` Feature in devcontainers-extra/features does.

## Why this is out of scope

The dotfiles getRelease was built for install their tools into the home directory, so that they survive a Rebuild of a Dev container with a Home volume (JakeTRogers/dotfiles, ADR 0001), not into each project's image. In GitHub Codespaces a Feature gets no secrets, so getRelease would run there without a token, limited to 60 API requests an hour. A Feature would also be a second way to distribute getRelease, to version and test.

Wanting tools baked into images instead of home directories, such as for containers without a Home volume, would reopen this.

## Prior requests

None yet.
