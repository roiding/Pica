# Provider and plugin ownership

Pica keeps the Magpie plugin ecosystem. Plugin-backed subscriptions are served
by third-party plugins, not by built-in official subscription implementations.
Narrow native-client reads remain where required, including Gemini CLI's own
Code Assist account, Codex's sign-in plan and Codex Desktop's model catalogue
with its own refresh loop. The
removals listed in [`UPSTREAM.md`](../../UPSTREAM.md) set the boundaries:
general built-in official subscription providers, automatic discovery of
client sign-ins as provider accounts, built-in subscription renewal, and
automatic migration loops are removed. The deleted built-in account-list
relist loop does not remove the plugin providers' and models' own relist
path.

This page describes the current ownership boundary. The source of truth is
[`internal/plugin`](../../internal/plugin/) for the plugin runtime,
[`internal/provider/plugins.go`](../../internal/provider/plugins.go) and the
plugin integration files for provider cards, and
[`internal/gateway`](../../internal/gateway/) for request dispatch. Community
packages live in [magpie-community/plugins](https://github.com/magpie-community/plugins).

## Ownership

| Concern | Current owner |
| --- | --- |
| Plugin-backed subscription lifecycle and upstream errors | Third-party plugin |
| Upstream requests | Plugin `fetch` through the plugin host |
| Routing, protocol conversion, gateway keys, accounting | Pica gateway and provider integration |
| Plugin storage and process lifecycle | Pica plugin host |
| Migration notices and old account compatibility | Pica compatibility readers only |

A plugin account uses `Account.Agent == "plugin"`. Requests reach the plugin's
`fetch` through `Provider.Do`; the gateway does not call a retired built-in
subscription adapter. Providers supplied by plugins appear like other provider
cards, with plugin-provided models, website, risk notes, usage windows, and
card actions. When a plugin takes a retired built-in's provider id, that id
names the plugin's account for sign-in listing, switching, renewal and quota
reads; it does not restore the built-in sign-in.

## Plugin runtime

Plugins are OpenCode-style packages run on Bun in one host process. Pica uses
their `auth`, `config`, `models`, `fetch`, `usage`, and optional hooks such as
`checkin`, `action`, and middleware hooks. The host passes a fresh request to
the plugin, strips caller secrets and internal headers, and adds only the
`X-Magpie-*` context the plugin is allowed to see.

On installed Linux, Bun runtime files are kept under the Pica config directory
through `appdir.Runtime`, so they survive cache cleaners. `MAGPIE_BUN` can
select a user-provided executable. The config path is `~/.config/pica` by
default, with `XDG_CONFIG_HOME` respected where the implementation reads it.

## Plugin providers and models

The plugin's `config` and `models` hooks define provider ids, model ids,
pricing, context windows, reasoning levels, capabilities, and optional data.
Pica keeps model lists in sync after sign-in, sign-out, plugin install, update,
switch, option change, or host recycle. A model that disappears from a plugin
list is set aside in the user's picks; a later list that brings it back restores
the pick.

## Peak-hour pricing metadata

A provider plugin may publish explicit per-model peak-hour metadata in the
optional `peak` field of a model row from its `config` or `models` hook:

```json
"peak": {
  "multiplier": 2,
  "timezone": "UTC",
  "windows": [
    {"days": ["mon", "tue", "wed", "thu", "fri"], "start": "01:00", "end": "04:00"}
  ],
  "excludeDates": ["2026-10-05"]
}
```

`multiplier` is required (a finite number above 1 and at most 1000).
`timezone` is optional, defaulting to UTC; it must be `UTC` or an IANA zone
with a slash. `windows` is required and non-empty (at most 16); days are
`mon`..`sun`, and `start`/`end` are `HH:MM`, with start inclusive, end
exclusive and no overnight crossing. `excludeDates` is optional, each date a
valid `YYYY-MM-DD` in the schedule's timezone. Unknown keys or any invalid
field drop the entire `peak` object (`peakOf` in [`host.js`](../../internal/plugin/host.js);
`catalog.ParsePeakSchedule` and `plugin.Model.UnmarshalJSON` in Go), while the
model, provider and every other field stay loaded. A model without valid
metadata gets no `peak` key at all, so older plugins keep their previous JSON
and behavior.

The core validates and applies the metadata, not the plugin: a plugin
provider's peak price comes only from its published schedule
(`provider.Provider.WithPeak`), applied to user-set prices, the provider's
list price and the maker's list price alike. `catalog.Price.In`, `AtPeak`,
`PeakAt` and `PlanPeakUntil` use the schedule's multiplier, timezone, windows
and excluded dates for Usage, Cheapest routing and plan-peak decisions.
Plugin providers never consult the built-in `peakBills` table, `PeakOf`, or
model-name inference; a plugin model with no metadata stays flat. The
built-in rules remain only for non-plugin providers.

`provider.MakerPeak` is a historical session fallback with no plugin context:
`tariffOf` applies it only for an unknown provider whose id is
`SessionFileProvider`, and the Sessions page uses it for a bare model named by
a session file. It is never applied to a plugin provider. The Sessions page's
aggregated peak-share cache still records only the fixed `catalog.Peak` rules;
a plugin's dynamic schedule is not folded into that cache.

Plugins can be gateway middleware. Middleware sees requests and replies at the
gateway boundary and can rewrite or reject them within the documented hook
limits. Pica keeps retry and output limits so a middleware cannot silently
replay a response after content has been sent.

## Sign-in and refresh

A plugin's `auth.refresh` renews a sign-in when the account is used near token
expiry. Pica wraps renewals in a lock so parallel hosts do not spend the same
token. A plugin that renews inside its `fetch` must save the new sign-in; Pica
provides the host state and lock but does not implement vendor-specific token
logic.

Pica may still read old `migrations.json` records to show a historical move
state or to avoid losing account metadata. Existing imported subscription
accounts can be moved to their community plugin by an explicit user action;
the move runs only when requested. Pica does not start the old
`KeepRetiringMoved` hourly cycle and does not automatically migrate built-in
official subscription accounts.

## Daily check-in

Daily check-in belongs to the plugin. A plugin declares `auth.checkin`; Pica
calls it through the host and records the result by plugin/provider and sign-in
key. The result can say claimed, already done, ineligible, inactive, captcha,
action required, or failed, and can update the sign-in state through the
existing sign-in path. Users can switch a plugin's check-in on or off, press it
now, and exclude individual accounts.

Vendor-specific check-in code inherited from Magpie is not a Pica feature.
Where a compatibility reader adopts an old check-in record into a plugin-keyed
record, that exists only to preserve local history and avoid asking the same
account twice.

## Backups and plugin state

Backups include every plugin entry, install source, version, enabled state,
auto-update choice, options, global config, and provider binding preferences.
A local plugin is restored from a confirmable npm package and exact version when
possible, otherwise from its Git repository. If neither can be confirmed, Pica
keeps the plugin name and configuration and asks the user to relink it. A
plugin already installed takes the backed-up on/off and options while keeping
its files; an unpinned npm copy also takes the backed-up auto-update choice.
Eligible plugin sign-ins travel separately in the sealed backup. Rotating
and device-bound sign-ins have the restrictions in [Sync and backup](sync-backup.md#sign-ins).

A plugin already installed keeps its current files and version spec. A new
plugin reinstalled from a backup uses the exact saved npm version and remains
pinned; only an unpinned installed copy takes the backup's auto-update choice.
The same rule applies when plugin state is added outside an exact restore: an
explicit auto-update choice is kept for an unpinned npm installation.

## Compatibility and removed behavior

Old Magpie concepts may remain in source as compatibility readers or historical
tests:

- `migrations.json` state and old account records can be read for display or
  to retain model picks;
- old built-in plugin notices and mover tables can guide a user to the
  community plugin;
- old plugin check-in records can be adopted into plugin-keyed records;
- inherited tests may exercise a compatibility path when it protects a
  retained backup, migration-notice, or configuration reader.

They do not make the retired built-in subscription services current. Pica does
not automatically discover local client sign-ins as provider accounts, run
built-in subscription refresh, run an hourly retirement migration loop, or
restore a removed vendor check-in as a production path. Narrow native-client
reads remain outside that provider-discovery path.

## Validation

Tests, builds, vet, formatting checks, and browser suites run only through the
exact-SHA remote runners in [`../testing.md`](../testing.md). Report skipped
plugin tests and verify community package behavior separately when changing a
plugin-backed path.
