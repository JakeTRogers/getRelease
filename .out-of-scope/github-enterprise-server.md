# GitHub Enterprise Server

getRelease works with github.com and with GitHub Enterprise Cloud Hosts that end in `.ghe.com`. It doesn't work with self-hosted GitHub Enterprise Server, which serves its API from the instance's own domain under `/api/v3`.

## Why this is out of scope

Supporting GitHub Enterprise Server means a second way to find each Host's API and download URLs, and testing against an instance the maintainer doesn't run. The machines getRelease serves reach github.com and `*.ghe.com` only. ubi, bin and mise support it; aqua doesn't.

A maintainer or contributor who uses GitHub Enterprise Server and can test against it would reopen this. The Host would still have to be named explicitly, as `docs/adr/0001-host-is-always-explicit.md` requires.

## Prior requests

None yet.
