# Privacy

Flint sends no crash reports and no usage statistics unless you agree to it.
(Checking for updates is separate: it asks GitHub for the latest release and
has its own switch.) Two kinds of data can be sent, and each has its own switch in
**Settings › System › Reports and statistics**. Flint asks about them once,
the first time the window opens. Closing the question without an answer is
not an answer: Flint asks again the next time the window opens, and sends
nothing meanwhile.
The same switches are in the command line: `flintctl telemetry status`,
`on` (add `-crashes-only` for reports alone) and `off`.

Only the official builds send anything: the release and dev channels built
from this repository. A build without a channel, such as one you compile
yourself, has no reports and no statistics, and Settings says so.

## Crash reports

A crash report is made when one of Flint's programs fails:

- the app (the menu bar item, the notification area icon or the tray icon);
- the core, the part that carries your traffic;
- the helper, which runs the tunnel (it only writes its report to disk, and
  the app sends it);
- the window, on Windows and Linux, where it is a process of its own;
- on macOS, a crash of the app that the system recorded in its crash reports
  (`~/Library/Logs/DiagnosticReports`) is read at the next start.

A report holds:

- the error, and where in Flint's code it happened (the stack trace);
- which of the programs failed, and for an unexpected exit, its exit code or
  signal and the last lines it wrote to its error output;
- the app version and channel, the operating system and its version, the CPU
  architecture and the app's language.

If crash reports are off, a failure is kept on the computer only (at most
five). The window then offers to send it once, or to delete it.

## Usage statistics

Usage statistics are short events. Their values are fixed labels:

| Event | What it says |
|---|---|
| `app_open` | the app was opened; the mode (port only, system proxy or tunnel); how many servers there are, as a range (0, 1, 2–5, 6+) |
| `connect` | a connection started or failed; the mode; the protocol type (for example `vless`); how long it took; for a failure, its kind (`port`, `tun`, `helper`, `system_proxy`, `guard`, `config`, `core`, `no_server` or `other`), never its text |
| `disconnect` | how many minutes the connection lasted; whether it was turned off, dropped or ended by quitting |
| `helper_install` | the result of installing the helper: ok, cancelled or error |
| `process_exit` | which program ended unexpectedly (the core or the window) and how: a panic, an exit code, an unhandled error or the name of a signal |

Every event also carries the app version and channel, the operating system and
its version, the CPU architecture, the app's language and a session number.
The session number is random, made when the app starts, and renewed after an
hour of inactivity.

## Never sent

The following is never sent:

- your servers, subscription links, keys or passwords;
- profile, policy or server names (unless you attach the log to a problem
  report yourself);
- the sites you open, or what you look up or browse;
- network names, your computer's name, your user name, or an identifier of
  you or your computer (no advertising ID or install ID). Reports and events
  hold no IP address; like any request on the internet, they reach the
  servers from an address, which the servers do not store (see below).

Error texts, stack traces and a problem report's log are cleaned before
sending. Links, IP addresses, host names, addresses with a port, UUIDs,
e-mail addresses, the values of fields such as `password` or `uuid`, long
key-like strings and the path of your home folder are replaced with
placeholders such as `<host>`; in the core's log and error output, the
sources, destinations, rules and server names of connection lines are removed
too. The cleaning works by patterns, the same as in
Flint for Android, and an unusual name can slip past it; this is why the log
goes with a problem report only when you choose so.

## Subscriptions

When fetching a subscription without a custom **Client name**, Flint (since
`0.4.0`) sends two requests to your subscription URL in parallel: one with
`User-Agent: Flint/0.1`, and one with `User-Agent: Happ/3.6.0` and an `x-hwid`
header containing a random RFC 4122 v4 UUID generated once per install and
saved locally in `state.json`. This allows panels gated behind the Happ client
to return their server list. If both responses return the same number of valid
servers, Flint keeps the `Flint/0.1` response. Setting a custom **Client name**
in the subscription's settings sends only that name and omits `x-hwid`. The
`x-hwid` UUID is never sent to Flint's crash-reporting or statistics servers.

## Reporting a problem

**Settings › System › Report a Problem…** sends your text to the developers
straight away. The app's log goes with it only if you turn that on: it is off
by default, because the log can name your servers. Addresses, links and keys
are removed from it as from any other text.

## Where it goes and how long it is kept

Reports and statistics go over HTTPS only to servers the Flint developers
run themselves, and only from the app, never from the window or the helper:

- crash reports: [Bugsink](https://www.bugsink.com) at
  `flint-errors.mooo.com`;
- statistics: [Aptabase](https://aptabase.com) at `flint-stats.mooo.com`.

They do not wait for Flint to connect and do not go through Flint's local
port. In TUN mode the whole computer's traffic, Flint's own included, goes
through the tunnel, so reports and events then leave through your server like
everything else; while there is no network they wait. No third party receives
them.

While either switch is on, Flint also reads, at most once a day, the list of
these addresses from its own GitHub repository (`telemetry/endpoints.json`);
that request carries nothing about you. A list read in the last 30 days is the
one used: it can move reporting to another address, or stop it with
`"enabled": false`. Without a fresh list, a copy uses the addresses it was
built with, for 180 days after its build, and then sends nothing. The servers
do not store the sender's IP address. The statistics server uses the
address once, when an event arrives, to find its country and region, and then
discards it.

How long data is kept:

- crash reports: at most 120 days, and at most 5,000 per app;
- statistics: at most 180 days.

On the computer, unsent data waits in the `telemetry` folder of Flint's data
folder, readable only by your user:

- macOS: `~/Library/Application Support/flint` (`flint-dev` for the dev channel);
- Windows: `%LOCALAPPDATA%\flint`;
- Linux: `~/.config/flint`;
- a portable copy: the `data` folder beside the program.

The limits there are:

- at most 5 crashes waiting for your answer;
- at most 50 reports;
- at most 500 statistics events, none older than 23 hours.

**Delete Unsent** removes the reports and events waiting for the network.
Crashes kept for your answer are removed with **Don't Send** on the window's
notice. Turning a switch off also drops what is waiting for it.
