# Security

Quill sees every key you press and can type and move the pointer, so security problems matter here. Thank you for reporting them.

## Reporting a problem

Please report it privately with [this form](https://github.com/smalik2811/quill/security/advisories/new), not in a public issue. Only the maintainer and the people you invite can see it.

Helpful details:

- The output of `quill version`, and your Linux distribution
- What someone could do with the problem, and what access they need first
- The steps to reproduce it

**Please leave out anything you have typed**, such as passwords. The raw system log of a crash may contain a key you pressed. `quill report` prints a version without keys, device names, user names or file paths.

Quill is maintained by one person in their spare time, so there is no fixed response time and no reward. Please allow time for a fix before publishing details. You will be credited in the release notes if you want to be.

## Supported versions

Only the [latest release](https://github.com/smalik2811/quill/releases/latest) gets security fixes. To update, see [Upgrading](README.md#upgrading).

## What counts

For example:

- Keys you press reaching a file, a log, a crash report, the network or another user
- Another user or program using Quill to type, click or read input
- Getting more rights through the service, the installer or an upgrade
- A way around the service's limits in [`quill.service`](packaging/quill.service), such as its lack of network access

Crashes, stuck keys and other faults without a security effect are ordinary bugs: please [open an issue](https://github.com/smalik2811/quill/issues/new/choose).
