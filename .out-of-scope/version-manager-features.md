# Version-manager features

getRelease keeps one Release of each Package on the machine, run by name from the Install directory on `PATH`. It has no shims, no per-project versions, no versions side by side and no install on first use, as mise, aqua and binenv do.

## Why this is out of scope

Those features make a version manager, a different product with its own shell activation, shims and project configuration, and mise and aqua already do it well. getRelease puts the newest suitable Release of each tool on the machine and keeps it current.

Nothing foreseeable would reopen this. For per-project versions, use mise or aqua.

## Prior requests

None yet.
