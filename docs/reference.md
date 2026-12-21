# Pica reference

Pica is an independently maintained fork of [Magpie](https://github.com/yetone/magpie). This page is a short reference for the behavior Pica currently keeps. The checked items in [`UPSTREAM.md`](../UPSTREAM.md) are the contract: unchecked proposals are not implemented, and removed features are not documented as available. For subsystem contracts, start with [`docs/subsystems/README.md`](subsystems/README.md); for validation, see [`docs/testing.md`](testing.md).

## Scope

- CLI command: `pica`.
- Default config directory: `~/.config/pica`; default cache directory: `~/.cache/pica`.
- Default gateway: `127.0.0.1:4425`; default web admin page: `127.0.0.1:4430`.
- Pica keeps the Magpie plugin ecosystem and remains compatible with Magpie plugins.
- Built-in official subscription accounts, automatic local login scanning, built-in image/video/search tools, session browsing, publishing to Magpie's website, external push adapters, and Magpie's official update/telemetry paths are not product features. Generic model APIs and third-party MCP servers remain usable where `UPSTREAM.md` says they are retained.

## Agents

Pica only offers adapters for these built-in clients:

| Client | Main settings file | Managed fields |
| --- | --- | --- |
| Claude Code | `~/.claude/settings.json` | provider, model, tier models |
| Codex | `~/.codex/config.toml` | provider, model, effort |
| OpenCode | `~/.config/opencode/opencode.json(c)` | model, small model |
| Gemini CLI | `~/.gemini/settings.json` | model |
| Pi | `~/.pi/agent/settings.json` | model |
| DSH (DeepSeek Harness) | `~/.dsh/profiles/*/cordis.patch.yml` | model, effort, protocol |

Detection is limited to those clients and clients supplied by enabled agent plugins. Pica can connect, switch models, and restore the client configuration captured before connection. Model lists sync from the selected provider. External edits to a client's configuration are reported rather than silently overwritten. Automatic client installation and updating are removed.

The exact config keys, provider entries, and restore rules are implementation details; verify them against the agent adapter under [`internal/agent/`](../internal/agent/) before relying on a specific file field.

## Providers and gateway

Providers are API relays and third-party provider plugins. Pica keeps custom base URLs, built-in API presets, multiple keys and accounts, model lists, manual prices, budgets and spend caps. It also keeps the global proxy and each provider's own proxy, with single-proxy selection and connectivity checks; proxy configuration and provider import links are local configuration; account sign-ins are carried only by the encrypted backup and by the account import/export commands, not by those provider links. Provider groups, automatic proxy-group speed tests and failover, scheduled balance checks by default, and built-in vendor-specific check-in flows are removed or delegated to plugins as recorded in `UPSTREAM.md`.

The gateway keeps protocol translation, pass-through calls, streaming, tool calls, failover, concurrency control, and usage counting. It also keeps image generation/editing, video generation, speech recognition, speech synthesis, Realtime voice, embeddings, and rerank APIs; task status and download endpoints remain where those APIs need them. Built-in `generate_image`, `generate_video`, `generation_result`, and `analyze_image` MCP/CLI tools are removed; a third-party MCP server may still expose tools with the same names. The built-in web search gateway and search MCP are removed; native web search from the selected provider/model is passed through, and unsupported search requests are reported explicitly.

Routes, routing groups, limits, gateway keys, and local-network sharing follow the retained Magpie behavior. Local network sharing and gateway keys are available; S3, Azure Blob, Google Drive, and GitHub sync channels are not. HTTPS/TLS and remote Magpie providers remain retained paths.

## Plugins and Library

Pica uses the Magpie plugin runtime. Plugins sign in, provide models, make requests, and can act as gateway middleware. Their sources, versions, enabled state, automatic-update choice, options, global config, and provider binding preferences are included in encrypted backups. A local plugin is backed up from a confirmable npm package and version when possible, otherwise from its Git repository; when neither can be confirmed, its name and config are kept and restoration asks the user to relink it.

Settings MCP, the MCP router, the skill router, and Library management of instructions, MCP servers, skills, and rules are retained. The browser extension, Mailbox, the built-in memory module, and the artifact management module are removed. `RTK`, `context-mode`, and `billion-context` are optional and off by default.

## Usage, privacy, and local files

Usage statistics cover gateway requests, third-party plugin reports, and Pica's own model calls. S3/Azure request archives, OpenTelemetry, and Magpie official telemetry are removed. Request debugging is off by default; when explicitly enabled, it records redacted request details locally and includes no client-history import or external upload. Privacy masking uses retained local settings; sensitive requests are not forwarded to a trusted local model.

User configuration lives under `~/.config/pica` and caches under `~/.cache/pica`. The detailed file layout in older Magpie documentation is not a Pica contract; check the owning subsystem reference and source before automating against a file. `XDG_CONFIG_HOME` and `XDG_CACHE_HOME` are respected where the implementation reads them.

## Commands and development

`pica --help` is the source of truth for the available command surface. Commands that only served removed features are not part of the product contract even if a compatible string remains in inherited code. Tests, builds, vet, formatting checks, and browser suites run only through the exact-SHA remote runners documented in [`docs/testing.md`](testing.md). Makefile packaging and release targets are for release environments, not local validation.

## Upstream attribution

Pica is based on Magpie and keeps its upstream attribution. Pica is not affiliated with Apache Magpie or the Apache Software Foundation. License: [MIT](../LICENSE).
