# Gateway Session Aggregation

This page describes Pica's current Usage and Sessions contract. Usage counts
three kinds of work: requests Pica's gateway served, requests a client or
plugin explicitly reported, and model calls Pica made itself. Pica does not
read an agent's native session history to price calls, backfill Usage, or
browse conversations.

## Session identity

The gateway identifies a session with the header a client sends. In order, it
reads `X-Magpie-Session`, `x-opencode-session`, `x-session-affinity`,
`x-session-id`, `session_id`, `session-id`, `x-claude-code-session-id`,
`x-conversation-id`, `x-deepseek-harness-session-id`, `x-mavis-session-id`,
`x-grok-session-id`, and `X-Magpie-Claude-Session`. Values are trimmed and
cut at 128 bytes. A request that names none has no session ID; Pica does not
invent one. `X-Magpie-Session` wins over an agent's own header, while
`native_session` keeps the agent's own value separately for the request feed.
For Claude Messages, `metadata.user_id` can supply a session when no header
does, via `X-Magpie-Claude-Session`. Grok's `x-grok-conv-id` has to agree with
`x-grok-session-id`; when it does not, a turn-summary request names no
session.

Claude Code subagents send `x-claude-code-agent-id` and, when a subagent
started another, `x-claude-code-parent-agent-id`. They are kept as
`subagent` and `parent_agent` on the usage request; `session` remains the
conversation ID. Recognized Codex spawn metadata is kept as `subagent` and,
for nested spawns, `parent_agent`. Pica currently reports
`session_role: "unknown"` for Codex rows and does not infer main/root roles
or relationships from native history. Native Codex identity readers are off
in the shipped build.

## Usage › Sessions

Usage › Sessions is a read-only projection of the gateway usage ledger. Its
identity is `usage.ReportedAs(agent) + "|" + session`, with agent aliases and
model aliases applied when the projection is built. It groups the gateway's
answered, non-reported, non-rejected, non-handoff requests that carry a
session ID. Handed-on tries, local rejections, explicitly reported rows, and
probe, MCP-tool, and search rows are not sessions. A listed session also has
to have answered a call and spent something; hidden sessions are left out of
lists.

Each session carries its first and last request time, models, day buckets,
tokens, cost, and how many models had no price. The projection is rebuilt
from the ledger when the log or prices change, and dropped when the page has
been idle; `ForgetGatewaySessions` releases the kept copy. No full gateway
conversation is stored. Pica does not read a client's metadata for a title
either: a gateway session is titled by its ID. Subagent, parent, and root
identity are request metadata in the request ledger; the session projection
itself has no role or parent-session aggregate.

## Which agents' sessions magpie reads

Pica does not browse or read an agent's native session history. `sessions.Reads`
is false in the shipped build, `Found` is empty, and the native listers and
readers all stop at that gate. There is no `SessionReads`, `SettleReads`,
`/api/sessions/reads`, or native-history consent flow. In gateway mode the
Sessions page therefore shows only sessions Pica identified on gateway
requests.

The one narrow exception is for Qoder and Qoder CN: when a request has no
session ID, Pica can recover the session identity from the most recent Qoder
prompt file. It recovers the ID, not the conversation, and adds no usage row.

## Local Gateway Conversation Recording

Pica has no full gateway conversation recording. Requests are logged for
usage, routing, and debugging; that is separate from recording a
conversation. There is no transcript, search, export, carry-over, restore, or
delete flow for a recorded gateway conversation.

## On-demand request debugging

Request debugging is off by default. An agent turns it on through the
Settings MCP `request_debug` tool (`on`, `off`, `status`, `list`, `get`,
`export`); the Usage page's Request debug switch and its Copy/Export
controls are the manual equivalent through `GET`/`POST /api/debug/status`,
`GET /api/debug/requests` and `POST /api/debug/export`. While on, one
process-wide `usage.Observer` registered once by
[`internal/requestdebug/service.go`](../../internal/requestdebug/service.go)
collects redacted request and reply bodies, attempts and errors for requests
Pica serves; switching it off keeps that observer and stops asking for
bodies. The records stay in Pica's cache under `request-debug/` and are
exported to a local file. Nothing reads a client's native history, and no
debug data leaves the machine. Pica keeps at most the 200 most recent
records, pruning older ones after each saved capture. Turning it off
discards in-memory captures and stops collection; there is no automatic
timeout, and the agent must explicitly turn it off.

Request debugging is separate from the local request archive:
`RequestDebug`/`gateway.requestDebug` and `RequestArchiveLocal`/
`gateway.archive` have distinct switch routes, storage and sizes. A
directory, serialization or file write failure while saving a capture stays
in `DebugStatus.Error` (`gateway.requestDebug.error` and
`GET /api/debug/status`) until a later successful save or a switch change;
`get`, `list` and `export` return read, parse and write errors to their
callers rather than treating a failed read as an empty result. The GUI and
gateway-only (`nogui`) builds share this implementation: the Settings MCP
tool reaches the same state through the bridge in
[`internal/requestdebug`](../../internal/requestdebug/requestdebug.go), so
it never reports success from an empty fallback.

## Usage over the gateway, and subagents

The Usage ledger counts gateway-served requests, explicit client or plugin
reports, and Pica's own model calls. Reported rows carry `source: "reported"`
and count in totals, but do not enter gateway session aggregation, budgets,
limits, or routing. Legacy `source: "log"` rows are ignored. A held gateway
key is refused the global summary and gets only its own usage rows; browser
pages need a key even on this computer, and `client_ip` is left out of the
API.

### Bandwidth

Each gateway request records the bytes that went up on its tries, before
compression when known, and the bytes Pica read back from the vendor's
replies. A socket delta, a request whose images went by file, or an older
record can leave part of that split unknown. These counters are about Pica's
own traffic; they are not read from an agent's files.

### Local session history is not counted

An agent's native session file is not a usage source. Pica ignores legacy
`source: "log"` rows, does not backfill or re-price from local history, and
does not add a second row when the same work went through the gateway. A
session ID, model, token count, or subagent identity may come from request
headers or body metadata; none of those requires reading the conversation.

### Calls an app reports itself

An app or plugin can report a model call it made with
`POST /v1/magpie/usage/requests`. That is an explicit report, not a scan of
the app's history. The body is one record or up to 5,000 records (32 MiB at
most) and is all-or-nothing; it is deduplicated by `rid`. `t` (RFC 3339),
`agent`, `provider`, `model`, `rid`, and `status` (100–599) are required.
Allowed optional fields are `req`, `served`, `in`, `out`, `cache_read`,
`cache_write`, `cache_write_1h`, `reasoning`, `ms`, `ttft_ms`, `first_text_ms`,
`flow_ms`, `cost`, `effort`, `session`, and `err`. A timestamp may be as old
as `2000-01-01T00:00:00Z` and at most one hour in the future; accepting an
old timestamp does not mean Pica scans local files.

Reports need a gateway key from a browser and are refused from a held key.
They are written as `source: "reported"`, priced at Pica's prices when no
`cost` was sent, listed with `via=reported`, and counted in totals. They do
not spend a key budget, enter a subscription window, trigger an alert, or
take part in routing. A plugin's own vendor call can instead arrive through
`input.magpie.usage` / `magpie.usage`, which writes a `magpie` agent row; that
is a different counted path from `source: "reported"`.

### Calls to magpie's own MCP tools

A call to one of Pica's MCP tools is a `source: "mcp"` row. It is listed in
the request log with the tool, host, agent, duration, and error, never its
arguments, and it is counted in no usage total. A model request the tool
makes is a normal gateway request and is counted on its own.

### Claude Code's helper requests and the largest cache write

Claude Code's title, description, summary, and other helper requests are
gateway requests and are priced like any other row. The largest cache write
shown on the Usage page looks only at rows Pica served; legacy, reported,
and non-gateway rows are excluded from that figure.

### Requests magpie sends on its own

Provider tests, quota and model-list probes, and search API calls are listed
in the request log as `probe` or `search` rows but are counted in no total.
Model calls Pica makes for routing, System One, descriptions, and similar
work go through the gateway as ordinary model requests and are counted.

### The request feed

`GET /v1/magpie/usage/requests?cursor=...` is a change feed for an external
ledger. Rows are upserts by stable `id`; `deleted` carries ids to drop;
`next_cursor` and `has_more` say where to read next. `cursor=start` reads the
ledger as it is, and `cursor=now` starts after the moment of the request. A
cursor is tied to the key and filters it was given with: invalid, changed,
expired, and reset cursors get their documented 400 or 410 code rather than
a gap.

An active row's `origin` is `gateway` for a request Pica served, `reported`
for an explicit report, or empty for a local rejection or Pica's own
uncounted row. There is no `session` origin. `original_ids` contains only
values the source supplied: `request_id`, `client_response_id`, `session_id`,
and `native_session_id`. Legacy `response_id` and `message_id` values are not
part of an active feed row. A price change does not make a row new; `cost`
is the price at the time of the read. Deleted ids are kept 30 days, `client_ip`
is left out, and a held key gets only its own rows and deletions.
