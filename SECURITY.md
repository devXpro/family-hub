# Security policy

## Reporting a vulnerability

Please report vulnerabilities privately through GitHub's private vulnerability reporting: open the repository's
**Security** tab and choose **Report a vulnerability**. Do not open a public issue or pull request for a vulnerability.

Include what you found, the version or commit, and the steps to reproduce it. Do not include real passwords, tokens or
other people's data; a proof of concept against your own test installation is enough. You will get an answer as soon as
a maintainer can read the report, and a fix is published together with the advisory.

## Supported versions

Only the latest release is supported. Install upgrades by moving to the newest release tag (see
[docs/INSTALL.md](docs/INSTALL.md), "Upgrades").

## What the hub protects

The threat model, the secrets and what they unlock, the rate limits, and the accepted and open risks are in
[docs/SECURITY.md](docs/SECURITY.md). Read it before judging whether something is a vulnerability: some limits are
documented as accepted (for example, root on the server can read everything).
