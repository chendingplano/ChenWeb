## 1. Remaining Codex checks

- [x] 1.0 Confirmed 2026-11-26 (Codex 0.163.0): app-server honours `-c model_providers.*`; explicit `thread/start` `modelProvider` wins over `model_provider` in `config.toml`
- [x] 1.1 Check that `-c model_catalog_json=…` is honoured and read the model catalogue format and the thread record's `modelProvider` field
- [x] 1.2 Check that Codex's shell policy keeps an `env_key` variable out of model-run commands; set it explicitly if not
- [x] 1.3 Record results in design.md

## 2. Provider table and keys

- [x] 2.1 Use the `gateways/common/` key-file loader (created by the Claude Code change, or here if that has not landed): owner-only check, `CODEX_PROVIDER_KEYS_FILE` override, write-only key set/remove
- [x] 2.2 Validate a received table: https, Responses-only wire, unique IDs and aliases, plans; no secrets in it
- [x] 2.3 Keep the last valid table in the gateway state folder; load it at start
- [x] 2.4 Add routes `GET /v1/providers`, `PUT /v1/providers`, `PUT` and `DELETE /v1/providers/:id/plans/:plan/key` (contract in `harness-provider-admin`)
- [x] 2.5 Plan selection: first plan with a key, subscription before pay-as-you-go; refuse a model the plan does not cover
- [x] 2.6 Unit tests: valid and invalid tables, wrong wire, plan choice, missing key, loose permissions, key never returned

## 3. Per-provider processes

- [x] 3.1 Extend `appserver.ts` to start an app-server per provider with its overrides, key and generated catalogue; keep the OpenAI process unchanged
- [x] 3.2 Generate `catalog-<provider>.json` from the table (D6)
- [x] 3.3 Send `modelProvider` and `model` on every `thread/start`; OpenAI uses `modelProvider = "openai"`
- [x] 3.4 Restart a provider process that exits; end the turn with a provider-named error
- [x] 3.5 Tests with the scripted app-server stand-in: separate processes and keys, OpenAI thread unaffected by a custom default provider, restart after exit

## 4. Binding, models and errors

- [x] 4.1 Read a thread's provider from Codex's record; route resume to that provider's process
- [x] 4.2 Refuse a turn naming another provider's model on an existing thread (409, nothing sent)
- [x] 4.3 Make `/v1/models` return the union with `provider`; keep provider models when the OpenAI listing fails
- [x] 4.4 Scrub keys and authorization headers from relayed errors and logs; add the provider ID to error events
- [x] 4.5 Tests for binding, provider change, model change inside a provider, listing failure, scrubbing

## 5. ChenWeb side

- [x] 5.1 Confirm `harnessfrontend` passes `<provider>:<alias>` values and the `provider` field through; add a Go test
- [x] 5.2 Check the Chat page picker shows the combined list and starts a new thread on a provider change; fix if not

## 6. Live checks and enablement

- [x] 6.1 Add `--provider <id>` to `live-check.ts` (listing, read turn, approved write turn)
- [x] 6.2 Put keys in the key file; run the check for DeepSeek, then enable it
- [ ] 6.3 Repeat for Qwen, Kimi and Z.ai, each after its own check; record date, endpoint, model IDs and limits
- [x] 6.4 Leave disabled any provider whose check fails and record why on its admin-page entry

## 7. Documentation and catalogue

- [x] 7.1 Update `gateways/codex/README.md`: provider routes, key file, per-provider processes, binding, data-leaves-machine note, why Inkling is absent
- [x] 7.2 Register `gateways/common/` with the create-reusable-module skill if it is meant for reuse, and run the catalogue check
- [x] 7.3 Retire `server/cmd/switch-models` (shared with the Claude Code change; the user no longer uses it): delete the scripts and manual once both live checks have passed
- [x] 7.4 Answer the coding-practice questions (knowledge changed, docs updated, docs now stale, left undocumented) in the final summary


## Verification record (2026-11-28)

- Codex 0.163.0 accepts the generated catalogue and the shell environment overrides. `thread/start` and `thread/read` report the explicit provider.
- DeepSeek and Qwen passed listing, synthetic-file read, key absence in shell commands and an approved write outside the workspace. Both are enabled in the local table. The native OpenAI login passed the same check.
- Task 6.3 is partially complete: Qwen passed. Kimi and Z.ai have no configured keys, so their checks cannot run and their models are not offered. No provider check failed; the check records failures and leaves a failed candidate disabled. The future admin page will display the stored results.
- Gateway tests: 97 passed. Both gateway TypeScript checks passed. Go harnessfrontend tests and 14 frontend service/conversation tests passed. The existing Chat picker and provider-change rule apply to Codex without a UI change.
- Shared provider configuration is registered as module `20261128-01`. The catalogue check reports In sync.
- The Codex switch scripts and their manual are retired after successful Claude Code and Codex checks.
- The idle local Codex gateway was restarted. Its authenticated model route returns HTTP 200 with 10 native models plus DeepSeek Flash/Pro and Qwen Max.
- Independent review findings fixed and rechecked: new threads use updated billing plans while existing threads drain on their original process; saved history applies credential/header redaction.
