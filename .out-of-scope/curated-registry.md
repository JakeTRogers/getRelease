# A curated package registry

getRelease chooses each Asset by its name, ranked against the platform. It keeps no registry of per-repository metadata, such as Asset name templates, Binary names or checksum files, as aqua's standard registry, huber and binenv do.

## Why this is out of scope

A registry needs an entry written and kept current for every tool, which is too much for one maintainer, and it limits users to the tools it lists or makes them write entries. The ranking covers the tools getRelease installs without one, and an Asset pattern, remembered from an earlier choice or given with `--asset` as decided at the same time, covers the Assets it can't rank.

Widely used tools whose Assets the ranking keeps getting wrong, in ways an Asset pattern can't fix, would reopen this.

## Prior requests

None yet.
