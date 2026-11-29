## Why

On 2026-11-28 the document processor was restarted three times in two minutes. Nothing recorded who restarted it or why; the cause had to be rebuilt from the system journal. The process monitor restarted it because a database check failed, but the check could not tell a stopped database from a busy connection pool, and a restart fixes neither. Each restart cancelled documents in progress.

## What Changes

- Add `kb.system_events`: one row per system-level event (process start/stop, restart requested by the process monitor, deployment in progress/finished, database unavailable/recovered).
- Each long-running service records its start and stop. The process monitor records every restart it requests, with its reason; the web application copies those records into the table.
- `deploy-runner` records `deploying-in-progress` before a deployment runs and `deploy-finished` when it ends, whether it succeeded or failed.
- The database health check names the cause of a failure (busy pool, server starting, too many connections, unreachable, credentials rejected) and records each outage and recovery.
- A temporary cause no longer asks for a restart until it has lasted five minutes. A rejected password asks for operator action, not a restart. An unrecognised cause keeps the old restart.
- Raise the PostgreSQL pool limit from 10 to 30 in `config.toml`.

## Capabilities

### New Capabilities

- `system-event-log`: the table, who writes to it and which events exist.

### Modified Capabilities

None. The process-health report contract is unchanged; a service now reports `degraded` with recovery `none` for a passing database condition, which the monitor already treated as alarm-only.

## Impact

ChenWeb: `server/api/sysevents`, `server/processhealth` (`dbcheck.go`, `restarts.go`), the process monitor, the alarm bridge, `deploy-runner`, the four long-running services, one migration, `config.toml`. No change to the shared library.
