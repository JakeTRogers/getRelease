# Installing shell completions and man pages

getRelease installs a Release's Binaries and nothing else from its Asset. The shell completions and man pages that some archives hold, such as bat's, fd's, ripgrep's and just's, stay in the download and go when it's deleted.

## Why this is out of scope

Each shell looks for completions in a place of its own, and zsh only in directories on its `fpath`, so getRelease would need rules for each shell, and History would have to track these files so that an Uninstall removes them. Tools that ship completions can usually print them, for a setup script to save: `rg --generate complete-zsh`, `fd --gen-completions zsh`, `bat --completion zsh` and `just --completions zsh`, and `rg --generate man` for a man page. None of the similar tools reviewed in December 2026 (eget, ubi, dra, stew, bin, grm, binman, install-release and gah) installs them either.

Widely used tools that ship man pages or completions they can't print would reopen this.

## Prior requests

None yet.
