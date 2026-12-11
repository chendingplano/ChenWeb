# ChenWeb Observability

ChenWeb sends traces, metrics and JSON logs through local OpenTelemetry Collectors
to the configured remote ClickHouse. The compose stack runs collectors only.

## Startup

Set `CLICKHOUSE_HOST`, `CLICKHOUSE_PORT`, `CLICKHOUSE_USERNAME`, and
`CLICKHOUSE_PASSWORD` in the untracked `mise.local.toml` `[env]` section.
`CLICKHOUSE_PORT` is the HTTP port (normally `8123`); telemetry exporters use
`CLICKHOUSE_NATIVE_PORT` (normally `9000`). Existing telemetry tables must exist
on the destination because automatic schema creation is disabled.

```bash
mise clickhouse-status
mise obs-up
```

Run ChenWeb with `OBSERVABILITY_ENABLED=true`, an appropriate `OTEL_SERVICE_NAME`,
and `OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:14318`. The local collectors do
not require a ClickStack ingestion key. JSON log collection expects
`JIMO_LOG_FORMAT=json`, `FILE_LOGGER=lumberjack`, and the configured log directory.
The log mount prefers `GO_BACKEND_LOG_DIR`, then `CHENWEB_LOG_DIR`, then the existing default.

## Endpoints and monitoring

- OTLP HTTP: `http://localhost:14318`.
- OTLP gRPC: `localhost:14317`.
- Database: the configured remote ClickHouse; no local database or HyperDX UI is started.
- System Admin → System → System Monitor: ClickHouse appears when configured,
  with SQL health, version and uptime. Process health monitoring checks the same endpoint.

Use `mise obs-logs` and `mise obs-down` to inspect or stop the collectors.
A separate HyperDX deployment may still be used to query the destination.
Keep document content, prompts, tokens, cookies, and secrets out of logs. Prefer
IDs, counts, durations, statuses and error categories. Operator migration details
are in private machine documentation; no credentials belong in this repository.

## Agent Run Trace Normalization

ChenWeb has a reusable agent trace module in `server/api/agenttrace`. It treats
each agent runtime as a plugin: built-in adapters currently cover `codex` JSONL
and `claude_code` transcript-style JSONL, while future runtimes such as
QwenCode, OpenClaw, and OpenCode can register their own adapters. The module
normalizes tool calls, final output, token usage, and metadata into one `Trace`
schema, then runs deterministic scorers for CI or runtime checks.

The agent-platform worker stores normalized traces in `ap_agent_trace` and
serves them through:

```text
GET /api/v1/ap/w/:slug/traces?agent_kind=codex&limit=100
GET /api/v1/ap/w/:slug/runs/:id/trace
POST /api/v1/ap/w/:slug/runs/:id/trace/evaluate
```

The evaluation endpoint accepts deterministic checks such as expected answer
fragments, required tools, forbidden tools, and a max token limit. This mirrors
the AgentDog-style workflow: normalize a run, then score behavior separately
from capture.

It also emits an OpenTelemetry span named `agent_platform.agent_trace` for
HyperDX. Search HyperDX for:

```text
span.name:"agent_platform.agent_trace"
```

Default span fields include agent kind, run id, provider trace id, trace format,
event count, tool names/count, retrieved-context count, token usage, output
length, latency, and cost. Full prompt/output content is excluded unless
`AGENT_TRACE_OTEL_INCLUDE_CONTENT=true` is set before starting ChenWeb.

Use this module for agent behavior evaluation and API access. Use OpenTelemetry
for transport, storage, and dashboards.

## VS Code Proxy Capture

For Claude Code or Codex sessions launched directly from VS Code, ChenWeb can
also ingest `mitmproxy`-captured LLM HTTP traffic and emit it to HyperDX as
`agent_proxy.http_exchange` spans.

The local ingest endpoint is:

```text
POST /api/internal/mitmproxy/ingest
```

It is protected by the `MITM_TRACE_INGEST_TOKEN` environment variable and is
intended for local-only use with the helper addon in:

```text
tools/mitmproxy/
```

Search HyperDX for:

```text
span.name:"agent_proxy.http_exchange"
```
