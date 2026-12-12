# ChenWeb Observability

ChenWeb uses one native OpenTelemetry Collector Contrib process for traces,
metrics and JSON logs. It forwards all three signals to the configured ClickHouse.
The collector runs directly on macOS or Linux as a user service.

## Startup and commands

Configure `CLICKHOUSE_HOST`, `CLICKHOUSE_USERNAME` and `CLICKHOUSE_PASSWORD` in
the untracked `mise.local.toml` `[env]` section. Telemetry uses
`CLICKHOUSE_NATIVE_PORT` (default `9000`); `CLICKHOUSE_PORT` remains the HTTP port.
The destination telemetry tables must already exist (`create_schema: false`).

```bash
mise obs-up        # install, validate, and start/restart the native user service
mise obs-status    # check service readiness
mise obs-logs      # follow the collector's diagnostic logs
mise obs-down      # stop and disable automatic startup
```

`mise obs-install` installs the pinned official Collector Contrib release
`0.153.0`, verifying its archive SHA-256, and builds the small service manager.
`mise obs-validate` validates `observability/otel-collector.yaml` without starting
listeners. `mise obs-run` runs the collector in the foreground after installation.

macOS uses a per-user LaunchAgent; Linux uses a systemd user service. Both launch
`mise obs-run` from this project, so credentials come from the existing local
configuration rather than service definitions or command arguments. These are
user-session services; Linux boot startup before login requires user lingering.
macOS may request Local Network permission for `otelcol-contrib`.

## Configuration and data flow

- OTLP HTTP: `http://localhost:14318`; OTLP gRPC: `localhost:14317`, bound to loopback.
- Logs: `OTEL_LOG_FILE`, defaulting to the configured backend `app.log` through
  `scripts/system-monitor-env.sh` and `GO_BACKEND_LOG_DIR`.
- State: `OTEL_COLLECTOR_STATE_DIR`, default `~/.local/state/chenweb-otel`.
  File-reading checkpoints and exporter queues persist across restarts.
- Readiness: `http://127.0.0.1:13134/`. This verifies collector readiness; use
  `mise clickhouse-status` to check authenticated database availability.
- Diagnostics: `collector.log` in the state directory on macOS, user journal on Linux.

The unified configuration receives traces and metrics over OTLP and reads JSON log
files directly. It batches all signals and retries failed exports with a persistent
queue. File reading starts at the end on its first run and resumes from saved
checkpoints afterward. Delivery is at least once; interruptions can cause duplicates.

ChenWeb keeps `OBSERVABILITY_ENABLED=true`, an appropriate `OTEL_SERVICE_NAME`, and
`OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:14318`. JSON file logging uses
`JIMO_LOG_FORMAT=json` and `FILE_LOGGER=lumberjack`. Existing application ports and
ClickHouse settings are unchanged by the switch to the native collector.

System Admin → System → System Monitor conditionally displays ClickHouse SQL
health, version and uptime. A separate HyperDX deployment can query stored telemetry.
Keep document content, prompts, tokens, cookies and secrets out of telemetry.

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
