# Security

## Reporting a problem

Report a vulnerability privately through
[GitHub's private reporting](https://github.com/oviron/flint/security/advisories/new),
not in a public issue. Say what is affected, how to reproduce it and what it
lets an attacker do.

Only the latest release is fixed. Problems of the core itself belong to
[mihomo](https://github.com/MetaCubeX/mihomo) unless they come from the
`compat` or `full` layer of [oviron/mihomo](https://github.com/oviron/mihomo).

## What runs with privileges

The port and the system proxy run in the app, as the user. Only TUN needs
administrator rights, and only through the helper: a launchd daemon on macOS,
a service on Windows, a systemd service on Linux. It listens on a socket or a
named pipe that only the system and the user it was installed for may open;
on Linux it also asks the kernel who connected (`SO_PEERCRED`) and lets in
only that user and root. It does not take a config:
it takes a server and rules, builds the core's config itself and runs the core
it was installed with.

That core is the built-in one, or a core of another line the person chose
(see [Cores](README.md#cores)). The app downloads such a core only from the
release of its own version, with `SHA256SUMS` signed by both the Ed25519 and
the ML-DSA-65 release keys, whose private halves never reach CI. The helper
installer, running as administrator, does not trust the app's copy: it reads
the downloaded archive and the signed sums once, checks both signatures
against the keys built into it, that the sums name this version's file of
that line for this system and that the archive has their hash, and writes
the unpacked program where only the system can change it. The helper runs
that copy only when it says it is of the helper's own version, and the
built-in core otherwise. A server must have the shape the importer writes: a
known type, an address, a valid port, and no field outside the importer's list.
Rules go through the same parser as an imported policy, and a rule it does not
know is refused.

On Linux the app installs and removes the helper through `pkexec`, which
asks for an administrator's password every time. The polkit action the
package ships applies only to `/usr/lib/flint/flintctl helper` and grants no
more than `pkexec` or `sudo` would. The service runs only programs a user
cannot replace: those of the package in `/usr/lib/flint`, or, for a build kept
elsewhere, copies made into a directory of root's at install time.

Settings, System helper, removes the helper through the system's prompt; so
does `flintctl helper uninstall`, run with `sudo` on macOS and Linux or as
administrator on Windows. On Linux, removing the package removes the helper
it installed.

The TUN guard (pf on macOS, WFP on Windows, an nftables table on Linux) keeps
the computer's own traffic from leaving outside the tunnel. The local network
stays reachable outside it: loopback, private and link-local addresses and
the networks the computer is connected to. On Linux it does not cover traffic
the computer forwards for containers or virtual machines, and it does not
override another firewall that drops what the tunnel needs. Its rules do not
survive a restart of the computer: from boot until Flint is connected again
in TUN, traffic goes out directly. With Launch at Login and Connect when Flint
starts on, Flint connects right after sign-in (on Linux it keeps trying for
up to two minutes while its helper starts); if that fails, nothing blocks
direct traffic until the person connects.

## Builds

Release files are built by GitHub Actions from the tagged commit. Each has a
SHA-256 sum in `SHA256SUMS`, hybrid release signatures (`SHA256SUMS.sig` for
Ed25519 and `SHA256SUMS.mldsa65.sig` for ML-DSA-65), and a build provenance
attestation; the README says how to check them. The apps are not signed by
Apple or Microsoft yet, and the Linux packages carry no package signature.
