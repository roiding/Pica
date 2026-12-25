# Providers and accounts

Pica's provider path is for API relays and third-party provider plugins. The
removals listed in [`UPSTREAM.md`](../../UPSTREAM.md) set its boundaries:
general built-in official subscription providers, automatic discovery of
client sign-ins as provider accounts, built-in subscription renewal and
automatic migration are removed. Gemini CLI's own Code Assist account remains
a narrow native-client exception, alongside Codex's sign-in plan and Codex
Desktop's model catalogue.
Community plugins own plugin-backed subscriptions and perform their own
sign-in, refresh, usage reads, daily check-in, and upstream requests.

This page describes the current provider/account boundary. Source packages are
[`internal/provider`](../../internal/provider/),
[`internal/plugin`](../../internal/plugin/), and the gateway in
[`internal/gateway`](../../internal/gateway/). Routing order and fallback belong
in [Gateway routing and fallback](gateway-routing.md); ownership and plugin
runtime details belong in [Provider and plugin ownership](provider-plugins.md).

## Upstream kinds

- **Provider**: an endpoint in `providers.json` with one or more API keys. It
  may be a vendor preset, a user-added OpenAI/Anthropic/Gemini-compatible relay,
  or a local server. Google Vertex AI can use Google credentials or an API key
  in express mode.
- **Plugin account**: a subscription served by a third-party OpenCode-style
  plugin. The plugin signs in, lists models, refreshes its own sign-in, reports
  usage, and makes requests through its `fetch` hook. Pica keeps routing,
  translation, accounting, and gateway-key enforcement around it.

`internal/provider` holds provider entries, routing groups, quotas, budgets,
and account selection. It no longer serves the retired built-in subscription
implementations through the gateway. The package still has narrow native
client integrations, such as Codex's sign-in plan lookup and Codex Desktop's
own model catalogue, including the desktop catalogue refresh loop. These do
not restore general discovery of official subscription accounts or the
deleted built-in account-list relist loop. Plugin providers and models still
have their own relist path. A plugin that reuses a retired built-in's provider
id is addressed by that id: list, switch, forget, renew and quota commands
reach the plugin's account, while the removed built-in sign-in itself refuses
the id.

The account CLI follows the same boundary. `pica accounts [<plugin>]` lists,
`pica accounts add <plugin>` signs in through plugin login,
`pica accounts import <plugin> <file>...` uses only the plugin's `auth.import`,
and `switch`, `forget`, `alias`, `checkin` and plugin renewal stay available.
Native import/export/refresh, access-only and apart flags, native Copilot,
Gemini, Codex and Claude sign-in, and the built-in WorkBuddy app sign-in are
not CLI commands. `switch-only`/`auto-switch` remain only for the `agy-cli`
plugin's separate sign-in path.

## Provider state

A provider holds endpoint bases for the protocols it serves, keys, fallback
models, routing settings, concurrency and queue limits, image limits, headers,
proxy choice, model lists, and balance settings. Provider identity is
`provider/model`; every model an agent picks is resolved through the gateway.

Providers may have:

- multiple keys and per-key models, proxies, rates, spend caps, and balances;
- budgets and spend caps in local currency or USD;
- custom balance fields and quota groups read from the vendor or relay;
- model visibility rules, aliases, effort levels, API overrides, and prices;
- gateway keys and limits that constrain which models, accounts, or MCP tools a
  caller may use.

The provider editor and `pica --help` are the user-facing source for the exact
fields and commands. Detailed field behavior is in the source files under
`internal/provider`; this page does not duplicate every field.

## Pricing and peak hours

Model prices carry an optional built-in peak rule (`catalog.Price.Peak`) for
legacy non-plugin providers such as DeepSeek's own API, Command Code's API,
OpenCode Go and Ollama Cloud, and an optional plugin-published schedule
(`catalog.Price.PeakSchedule`) with a multiplier, timezone, weekday windows and
excluded dates. [`provider.Provider.WithPeak`](../../internal/provider/peak.go)
applies one or the other to user-set, provider-list and maker-list prices.
Plugin providers use only their plugin's explicit schedule; they never fall
back to a built-in vendor, URL or model-id rule, and a missing or invalid
schedule leaves the model flat. `catalog.Price.PeakAt`, `In` and `AtPeak`
drive Usage and Cheapest routing, and `Provider.PlanPeakUntil` uses the same
schedule for plugin plans. A price typed in the model-price sheet clears both
peak fields.

The historical maker-session fallback (`provider.MakerPeak`) is scoped to
sessions with no plugin context: an unknown provider whose id is
`SessionFileProvider`, and bare model names on the Sessions page. It is not
applied to plugin providers. The Sessions page's aggregated peak-share cache
still records only fixed `catalog.Peak` rules, not a plugin's dynamic schedule.
The plugin protocol and validation rules are described in
[Provider and plugin ownership](provider-plugins.md#peak-hour-pricing-metadata).

## Accounts and sign-in

Pica does not automatically discover local client sign-ins as general provider
accounts and does not run the retired built-in subscription adapters or
background migration loops. Gemini CLI's account is scoped to that client and
is not general client-account discovery. Other built-in subscription sign-in
requests are rejected by the app and management API; plugin sign-in, status
and cancellation remain separate. The legacy `noAccountDiscovery` setting and
`MAGPIE_NO_ACCOUNTS`
restrict native reads, not the accounts of enabled plugins. For accounts
already imported from Magpie,
Pica keeps an explicit user-triggered move into the matching community plugin;
that transfer does not restore a built-in subscription adapter. Plugin sign-ins
are plugin state, not built-in subscription accounts.

Plugin sign-in data stays with the plugin (`plugin-auth.json` style records).
`internal/provider` may still read old `migrations.json` or old account records
to present a migration notice or to preserve a model pick, but it does not
start an hourly `KeepRetiringMoved` cycle in Pica's production path. The
retired migration functions remain in source only where a compatibility reader
or a historical test needs them.

## Plugin check-in and renewal

Daily check-in is supported only when a third-party plugin provides it. A
plugin declares `auth.checkin`; the host exposes `checkin({provider, account})`
and Pica records the result by plugin/provider and sign-in key. A plugin can
report `claimed`, `done`, `ineligible`, `inactive`, `captcha`,
`action_required`, or `failed`, and may signal sign-in state changes. The user
can enable or disable the check-in per plugin, press it now, and exclude
individual accounts. Results are local records; no built-in vendor-specific
check-in is a Pica product feature.

A plugin's `auth.refresh` renews a sign-in when the account is used near token
expiry, including a plugin whose provider id is a retired built-in id. Pica
keeps a renewal lock so multiple hosts do not spend the same refresh token. A
renewal that fails is held back for that account; only the plugin's explicit
`signIn: "expired"` marks the account as needing sign-in.
Plugins that renew inside their own `fetch` remain responsible for saving the
new sign-in; Pica supplies the lock and the host state.

## Usage, quotas, and limits

Usage statistics cover requests through Pica's gateway, plugin-reported usage,
and Pica's own model calls. Plugin usage may include deferred token counts,
native web-search counts, counted windows, credit balances, and free quotas.
These values are used for cards, alerts, and routing where the plugin reports a
usable share. Fields the plugin cannot report stay unknown rather than being
treated as zero.

Codex's native sign-in is one of the accounts whose allowance `LoginUsage`
reads. `usageLogins("codex")` lists the Codex sign-in for that reading and for
`Allowances` and the last kept readings; account discovery and the provider
list still serve plugin-backed providers, not a separate built-in Codex
provider. The usage path calls `Logins`, so disabling account discovery also
turns off this native usage read; it is not a way around the privacy setting.

Budgets, spend caps, and quota groups are local controls over provider keys and
providers. They do not reconcile to a vendor's bill. Gateway keys can further
hold a caller to models, accounts, budgets, MCP tools, or read-only access.

## Backups and compatibility

Encrypted backups include providers, keys, settings, profiles, agent model
picks, library data, usage history, and the third-party plugin list with its
source, version, enabled state, auto-update choice, options, global config and
provider binding preferences. A plugin installed from a local path is restored
from a confirmable npm package and exact version when possible, otherwise from
its Git repository; if neither can be confirmed, its name and config are kept
and the user is asked to relink it.

Pica may read old Magpie records to avoid losing a user's configuration:

- old `migrations.json` state can explain why an account record exists;
- old subscription model picks can remain attached to a provider id;
- old plugin check-in records can be adopted into plugin-keyed records;
- old proxy groups can be read as one saved proxy.

These are compatibility readers. They do not restore the removed built-in
subscription services, automatic migration loops, or old vendor check-in
implementations.

## Validation

Tests, builds, vet, formatting checks, and browser suites run only through the
exact-SHA remote runners in [`../testing.md`](../testing.md). A compatibility
test is valid when it protects a retained migration or backup path; a test for
a removed product path is not a Pica contract. The retained native and plugin
account boundaries are covered by `TestLoginUsageIncludesCodexNativeSignIn`,
`TestLoginUsageCodexNativeOffWithDiscovery`, `TestCodexSignInPlanContract`,
`TestCodexDesktopCatalog`, `TestKeepCodexDeskFreshAsksWhenDue`,
`TestCodexAutoReviewOnAFreePlan` (`internal/codexcat`),
`TestAutoReviewFreeOnChatGPTSignIn`, `TestProviderAccountVisibilitySettings`,
`TestChatGPTUsageReadsPastADeadIdleConnection`,
`TestChatGPTUsageReadsPastADeadConnectionThroughLoginUsage`, and
`TestUsageUnreadWithWithdrawnAntigravityPlugin`.
