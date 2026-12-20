# Agent Meter

Agent Meter tracks Claude Code and Codex usage across your machines. Filter the
dashboard by provider and device, group activity by project, model or session,
and select a quota drop to inspect the overlapping hours. Requests still go
directly to the provider. The hub never needs a provider login.

```sh
ameter usage agy             # Antigravity quota groups and resets
ameter stats                 # rolling 24-hour summary across devices
ameter usage                 # account limits and forecast
```

Several Claude Code and Codex subscriptions on one machine, one active at a time.
Switch accounts in place when one runs out, see every account's limits, and know
when your quota runs dry.

```
$ ameter switch claude personal
claude: switched from 'work' to 'personal'

$ ameter usage
Claude  195% of 200% left · burn 0.1%/h · lasts until the reset (Tue 20:00, +22%)
  personal  max 5x  ACTIVE
    Session  ░░░░░░░░░░   5% used · resets in 3h 45m
    Weekly   ░░░░░░░░░░   5% used · resets in 5d 10h
  work  team
    Session  ░░░░░░░░░░   0% used · resets in 4h 35m
    Weekly   ░░░░░░░░░░   0% used · resets in 6d 15h
```

## Why

Work account with a small quota, personal account with a bigger one. You want to
use the work quota first and move to personal when it is gone, without logging
out, without separate config directories, and without routing anything through
a proxy.

Agent Meter does not wrap or proxy `claude` or `codex`. They keep reading their normal
login; it only changes which account that login is. Everything built on top of
them (terminals, `claude -c`, editors, [T3 Code](https://t3.codes)) carries on
with the new account from the next request.

## How it works

| | Live login (what the CLI reads) | Other accounts (the vault) |
|---|---|---|
| Claude, Linux | `~/.claude/.credentials.json` + `oauthAccount` in `~/.claude.json` | `~/.local/share/agent-relay/accounts/claude/<name>/` |
| Claude, macOS | Keychain item `Claude Code-credentials` | Keychain item `agent-relay-claude-<name>` |
| Codex | `~/.codex/auth.json` | `~/.local/share/agent-relay/accounts/codex/<name>/` |

A switch moves the live login into the vault and the target's login out of it,
with atomic writes. Each login exists in exactly one place: OAuth refresh tokens
rotate, so two copies of one login would invalidate each other. Sessions,
settings, skills and history are untouched and shared by every account.

Prompt caches belong to an account, so the first request after a switch is
uncached. Running sessions pick up the new login on their next request.

## Install

Build from a checkout with Go 1.26+. Add `~/.local/bin` to your PATH.
The installer keeps `arl` as an alias. Existing state, Keychain names and
configuration directories retain their original names.

```
make install
```

## Usage

```
ameter add claude work          # register the login you are using now
ameter add claude personal      # sign in another account (opens the browser)
ameter switch claude personal   # make it active
ameter switch claude            # pick the account whose weekly limit resets soonest
ameter usage                    # limits, burn rate and forecast
ameter list                     # accounts, no network
ameter status                   # checks nothing reroutes the CLIs
```

### When an account runs out

```
ameter mode claude notify 95     # desktop notification at 95% naming the next account
ameter order claude personal     # accounts 'ameter switch claude' and notifications may pick
eval "$(ameter completion zsh)"  # completions (zsh, bash, fish)
```

`mode auto` switches by itself instead; a switch moves every session on the
machine to the new account.

`ameter history` shows how much of a weekly quota each account used per day.

`ameter help <command>` documents every command; `ameter man` prints a man page. Output follows
[clig.dev](https://clig.dev): `--json` where it makes sense, `NO_COLOR`,
errors on stderr, exit code 2 for usage errors.

### Usage readings

The active account is read from the provider's usage endpoint (at most every
few minutes, with backoff on rate limits). Other accounts show their last
reading, with windows that have reset since shown empty. The forecast assumes
you always use the account whose weekly limit resets soonest and simulates the
pool at the current burn rate until each account's reset.

A Claude Code statusline can save the limits Claude Code already reports to
`~/.local/state/agent-relay/usage/claude-<account>.json` (same format), which keeps
readings fresh without extra requests.

## Hub (optional)

With several machines, run the hub on one of them:

```
AGENT_METER_OWNER=you@example.com ameter serve  # run on loopback
tailscale serve --bg --https=443 --set-path=/meter 8318
```

and point the others at it:

```
mkdir -p ~/.config/agent-relay
echo https://machine.example.ts.net/meter > ~/.config/agent-relay/hub
AGENT_METER_ACTIVITY=1 ameter sync
```

Publish builds on the hub with `make publish`; other machines pick them up with
`ameter update` (or `ameter sync --update` from their timer).

Machines share usage readings, never logins or tokens. The same account signed
in on several machines counts once, so every machine knows every account's
usage, and the dashboard at `/` shows all accounts, where each one is active,
and the forecast. Set `AGENT_METER_OWNER` to your Tailscale login to require the
identity header supplied by Tailscale Serve. Keep the backend on loopback
and trust only local users. Without this setting the hub is unauthenticated.

### Account and model filters

Select a balance to inspect its activity. Claude events use the most recent
matching session-owner record and the local account registry. Earlier events
without a matching identity stay unassigned, even on a single-account device.

Antigravity quotas come from `agy usage --json` and are cached for five minutes.
Use `ameter usage agy --refresh` for a fresh reading. The CLI reports shared
model limits without a stable account ID or historical token counts. Each
machine therefore has its own quota readings, excluded from token totals.

### Activity collection

The supplied launchd agent and systemd user timer opt into activity collection.
Set `AGENT_METER_ACTIVITY=1` for manual sync. The first pass reads the last
30 days from Claude projects and Codex sessions. Later runs resume from local
file offsets after successful uploads. Replaying a batch preserves event IDs.

The hub stores timestamps, device names, project directory names, models,
hashed session identifiers and token counts in SQLite. Account reports also
include email addresses and plan names. Prompts, responses and absolute paths
stay local. Use a SQLite backup for `activity.db` alongside the hub JSON and
history files. The dashboard shows up to 30 days. Older database records are
retained.

Cache reads are part of input and reasoning is part of output. An observed
limit is not proof that someone stopped working. Missing logs, delayed reports
and concurrent sessions can limit attribution. The hub is for one owner
with multiple devices.

### T3 Code

The hub speaks enough of CLIProxyAPI's management API for T3 Code's
**Settings → Providers → Usage providers → Add hub**: use the hub URL and any
management key. T3 then shows every account's limits, not just the active one.

## macOS menu bar

`macos/` is a SwiftUI menu bar app (macOS 27+, Liquid Glass) that shows the
same panel: pooled quota and outlook per tool, every account's session and
weekly windows, a **Use** button per account (`ameter switch`), and the dashboard
link. It reads everything through the `ameter` CLI.

```
macos/build.sh --open     # builds and installs ~/Applications/Agent Meter.app
```

## Omarchy

Copy `omarchy/p.agent-meter` into `~/.config/omarchy/plugins/` and add
`p.agent-meter` to the bar. The widget shows active balances, reset times and
a 24-hour token summary. Enable the sync timer for ongoing activity uploads.

The optional legacy command `ameter omarchy` writes the Agents panel records for [Omarchy](https://omarchy.org)
(one row per account and window, the active account and the outlook in the
subtitle). Run it from `contrib/arl-omarchy.timer`.

## Terms of service

Agent Meter only moves your own logins between the places the official CLIs read them
from; requests still come from the official clients. Check your providers'
terms for how you use your subscriptions.

## License

MIT
