# A lock file

getRelease doesn't write or read a lock file that pins each Package's tag, Asset and Digest for every platform, so that several machines install the same bytes. aqua (`aqua-checksums.json`), mise (`mise.lock`) and stew (`Stewfile.lock.json`) have one.

## Why this is out of scope

getRelease installs the newest Release that the Cooldown and the Pin level allow, and each machine keeps its own History. A lock file would change that model: a Package would move only when someone upgrades it and commits the lock, and getRelease would keep a second file, with its own update workflow, beside History.

The risks a lock file guards against are covered another way. The Cooldown keeps a bad new Release off every machine until it has likely been found and withdrawn, and recording each Asset's Digest in History, decided at the same time, catches an Asset swapped after it was installed on that machine. The dotfiles getRelease was built for chose the newest Release and the Cooldown over pinned tags and checksums (JakeTRogers/dotfiles, ADR 0004), and kept that choice when similar tools were reviewed in December 2026.

A need for every machine to hold the same bytes, such as reviewing each upgrade as a commit, would reopen this.

## Prior requests

None yet.
