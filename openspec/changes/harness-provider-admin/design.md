## Context

Four gateways front four harnesses. Two kinds of provider configuration exist:
- **Harness-owned** (Pi, DeepSeek Harness): Pi keeps providers and models in `~/.pi/agent/models.json` (`providers.<id>` with `baseUrl`, `api`, `authHeader`, `compat`, `models[]`, optional `apiKey`) and logins in `auth.json`; it also lists a model whose key is only named. DeepSeek Harness is built on the same `pi-ai` library: its provider routes (`dsh-llm-pi-ai` plugin, `providers` keyed by route, each with `apiKeyEnv`, `displayName`, `api`, `baseURL`, `models[]`) are supplied by a settings section, with the credential named by `apiKeyEnv` and stored in `~/.dsh/.env`. Its YAML profiles also have a user patch layer (`cordis.patch.yml`).
- **Gateway-owned** (Claude Code, Codex): the harness takes its endpoint from environment or command-line configuration, so the gateway needs a table. The two provider changes consume it.

ChenWeb already has an admin-only route group for harnesses (`/api/v1/harness-frontend/:harness/...`) and a Go host per gateway.

## Goals / Non-Goals

**Goals:**
- One page to add, edit and remove providers, plans and models for all four harnesses, and to set or remove keys.
- Keys never stored in ChenWeb's database or logs and never returned.
- A provider is usable only after a passed live check.
- A gateway keeps working with its last configuration when ChenWeb is down.

**Non-Goals:**
- Replacing the harness's own configuration tools; editing by hand stays possible.
- Managing the Knowledge Desk's Pi profiles (existing page).
- Provider usage or cost reporting.
- Providers that cannot speak the harness's API (Inkling for Codex): the page rejects them with the reason.

## Decisions

**D1. One contract, four implementations.**
Added to protocol v1: `GET /v1/providers` returns providers, plans (billing kind, base URL, key status, which is active), models and the last check result; `PUT /v1/providers` replaces the editable definition set; `PUT`/`DELETE /v1/providers/:id/plans/:plan/key` sets or removes a key (write-only; the response says only set/unset); `POST /v1/providers/:id/check` runs the live check. ChenWeb's page and Go host see no harness-specific shapes except an optional `api` field (the wire kind: `anthropic-messages`, `openai-responses`, `openai-completions`, …) that each gateway validates against what its harness supports.

**D2. Claude Code and Codex: definitions in the database, pushed.**
Tables `kb.harness_providers` (harness, provider ID, display name, enabled, last check), `kb.harness_provider_plans` (provider, plan ID, label, billing kind, base URL, key name, extra environment, priority, optional model list) and `kb.harness_provider_models` (provider, alias, display name, upstream model ID, context window, tier mapping). Seeded by migration with DeepSeek, Qwen, Kimi and Z.ai, disabled. ChenWeb pushes the set to the gateway on connect and after every edit; a failed push is shown on the page and retried at the next connect. Data in the database rather than in git matches how the rest of ChenWeb keeps editable data.

**D3. Pi and DeepSeek Harness: the harness's files stay the source of truth.**
The gateway reads and writes the harness's own configuration and ChenWeb keeps no copy, matching the front-end model in which the harness owns its configuration. Pi: `~/.pi/agent/models.json`. DeepSeek Harness (decided): the provider-profile section of dsh's settings, not the YAML patch layer, because that section is what dsh's provider plugin reads and its entries have the same fields as Pi's (`baseURL`, `api`, `models[]`, credential name), so both gateways use one shared module `gateways/common/pi-ai-profile.ts` to map the contract's provider to a profile and back. dsh's patch layer is a fallback only if the settings section cannot be written. Writes are atomic (temp file, rename), keep one timestamped backup, touch only entries the page manages (tagged `chenweb`), and never reformat or drop what they do not understand. Pi picks up changes when it starts a session or opens its model list; DeepSeek Harness on the next session. Live sessions are not changed.

**D4. Keys are write-only and written by the gateway.**
The browser sends a key once to ChenWeb, which forwards it to the gateway with the gateway secret over loopback and forgets it; request bodies of key routes are excluded from logs and traces (including the existing proxy trace capture). The gateway writes it where the harness expects it: Pi `auth.json`, dsh `~/.dsh/.env` (mode 600), Claude Code and Codex the shared `provider-keys.env`. Reads return set/unset and the time it was set.

**D5. Plans.**
Each provider has ordered plans; a plan is billing kind, base URL, key name and optional model list. The active plan is the first with a key set, subscription before pay-as-you-go. A subscription is added by adding a plan and its key; removing the key falls back. Pi and dsh express plans as separate provider entries (they have no plan concept), which the gateway presents as plans of one provider when they share a name prefix and a model list; otherwise they appear as separate providers.

**D6. Live check.**
`POST …/check` runs the harness-specific check from the provider changes (model listing plus a tool-using turn) with the active plan, in a scratch folder, with a cost cap (one short turn), and returns the result. A provider can be enabled only after a pass. The result (time, models checked, error text with secrets scrubbed) is shown and kept: in the database for Claude Code and Codex; for Pi and dsh in the gateway state folder.

**D7. The page.**
One tab per harness. Left: providers (enabled badge, active plan, key status); right: plan and model forms drawn with Property Editor, plus "Set key", "Remove key", "Check", "Enable". The page warns that a third-party provider receives the workspace content its harness sends it, and shows the unsupported reason where a provider cannot be used. Unavailable gateway: the tab shows the connection error and stays read-only.

**D8. Access and audit.**
Admin only. Every change (who, when, harness, provider, kind of change, never the key) is logged through the default logger.

## Risks / Trade-offs

- **Editing files a running harness also reads.** → Atomic writes, backup, edit only managed entries, take effect for new sessions; a spike per harness checks that the harness tolerates a rewrite.
- **dsh's settings file and section name are not yet identified.** → Task 1.2 finds them in dsh's docs and source and proves a hot-load; if they cannot be written safely the dsh tab ships read-only with instructions, and the rest ships.
- **Key exposure on the way.** → Write-only, loopback, excluded from logs and trace capture, never in the database; tests assert the key never appears in logs, responses or the database.
- **Push to a gateway fails or the gateway is down.** → Page shows the pending state; gateway keeps its last copy; the push is repeated on connect.
- **Provider claims Responses/Anthropic support it does not have.** → Live check gates enablement and records limits.
- **Pi's `set_model` rewrites Pi's default model** (known Pi behaviour). → Not changed here; the check does not call it.

## Migration Plan

1. Migration adds the three tables and seeds disabled providers; nothing changes until a key is set and a check passes.
2. Gateways gain the routes; ChenWeb pushes tables to Claude Code and Codex gateways once their provider changes are in.
3. Rollback: drop the tables (down migration); gateways keep their last received copy; Pi and dsh files are unchanged except for entries the page added, which a backup restores.

## Open Questions

- dsh: the exact settings file and section that carries the `providers` profiles, and whether a changed file is picked up on the next session (task 1.2).
- Pi: does it re-read `models.json` without restart (spike); the exact `api` values it accepts.
- Whether the live check for Pi and dsh may run a tool-using turn through their gateways without altering the user's default model.

## Reused modules

Reuses **Property Editor** (20261102-01) and its value editors for the forms. Pi and DeepSeek Harness share the `pi-ai` profile mapping module in `gateways/common/`. Searched the catalogue and code for an existing provider or model configuration backend: none. `server/api/llmadminhandler` edits Go-side `.models.toml` profiles and is a different store; `pi-harness-admin-view.svelte` manages Knowledge Desk profiles. The backend and the gateway contract are new; registration of the contract as a module is task 6.3.


## Implementation findings (2026-11-28)

The admin page reuses Property Editor and the shared Harness Provider Configuration module (20261128-01). Claude Code and Codex use database definitions and their gateway key files. Pi safely manages entries tagged under `models.json.chenweb`; unmanaged profiles are projected read-only, never copied wholesale into API replies. Its installed model loader accepted the emitted schema and metadata. Pi rereads configuration for new CLI sessions. The accepted API wires are anthropic-messages, openai-responses and openai-completions.

The installed DeepSeek Harness uses bundle-composed profiles and a patch layer. A stable writable provider-plugin settings section has not been established. Its tab lists available models grouped as read-only providers and explains that changes must use the harness's configuration tools. This is the planned read-only fallback rather than an unverified file writer.

A fourth table, `kb.harness_provider_state`, stores first-import and push status separately from provider rows. This is needed so that removing every provider does not cause a later reconnect to reimport the gateway's stale table. On first successful connection the backend imports existing definitions before pushing, preserving working configuration. The migration seeds only disabled empty placeholders; model IDs remain operator configuration. The same SQL schema is embedded for idempotent `database.CreateTables` initialization, without rerunning seeds.

Checks run in a disposable workspace with a short read-only tool probe, a timeout and process-group cleanup. Public check results exclude the gateway's private binding, which covers the definition, active plan and key. Clients cannot forge a pass. Key/definition changes invalidate the result; stale results from another gateway's shared-key edit are reconciled into the database. Legacy already-enabled imports can remain enabled unchanged, but a disabled provider cannot be enabled without a fresh check.

Provider key requests use a dedicated loopback-only HTTP client with proxying disabled. The application persists only definition data and check metadata, audits the actor and operation kind, strips key-route responses to status fields, and discards provider-key exchanges before proxy trace recording. Password inputs are DOM-only and clear at request start or navigation. Page drafts persist only whitelisted nonsecret definition fields per browser tab.

Verification: gateway suites, TypeScript checks, Go handler validation and authorization tests, proxy-trace exclusion tests, and frontend diagnostics. The migration passed up/down/up in a rolled-back isolated schema. Browser checks exercised provider add/save/remove, dummy key set/remove, draft navigation restoration and password clearing. Codex/DeepSeek completed a real admin live check. Claude Code's loaded session was preserved; its running gateway needs an idle restart to load the new check route. Pi live provider enablement remains unverified with a real provider key. DeepSeek Harness intentionally has no write/check actions.
