## 1. Checks

- [x] 1.1 Pi: confirm `models.json` changes are picked up without restart or on next session; list the accepted `api` values; confirm a rewrite while Pi runs is tolerated
- [x] 1.2 DeepSeek Harness: find the settings file and section that supply the `providers` profiles, prove a new profile is used by the next session, and confirm which fields it accepts; otherwise fall back to its patch layer or make the tab read-only
- [x] 1.3 Record results in design.md

## 2. Database and ChenWeb backend

- [x] 2.1 Goose migration: `kb.harness_providers`, `kb.harness_provider_plans`, `kb.harness_provider_models`, seeded with DeepSeek, Qwen, Kimi and Z.ai (disabled); tables also created in `database.CreateTables`
- [x] 2.2 Admin handler: list/edit definitions (Claude Code, Codex from the database; Pi, dsh passed through to the gateway), admin-only, with change logging through the default logger
- [x] 2.3 Push the definition set to the Claude Code and Codex gateways on connect and after each edit; record accepted or failed
- [x] 2.4 Key routes: forward to the gateway, never store; exclude key bodies from logs and proxy trace capture
- [x] 2.5 Check route: call the gateway check, store the result, enforce enable-after-check and un-check on key or plan change
- [x] 2.6 Go tests: admin-only, push, key never in database or logs, enable gate, gateway down

## 3. Gateway contract

- [x] 3.1 Define the shared request and response types for the provider routes in protocol v1 and document them in `gateways/*/README.md`
- [x] 3.2 Claude Code and Codex gateways: routes as specified in their changes (tasks 2.4)
- [x] 3.3 Pi gateway: read and write `models.json` and `auth.json` with atomic write, backup, managed-entry tag and preservation of unknown content
- [x] 3.4 DeepSeek Harness gateway: the same for its settings section and `~/.dsh/.env`, using the shared `gateways/common/pi-ai-profile.ts`, or read-only per check 1.2
- [x] 3.5 Gateway tests: unknown content preserved, failed write leaves the original, key write-only, unsupported wire rejected

## 4. Frontend

- [x] 4.1 Page with harness tabs, provider list and plan/model forms drawn with Property Editor (search the catalogue again before adding any new component)
- [x] 4.2 Key set/remove, check, enable controls; disclosure; active-plan and key-status display; read-only state when the gateway is down
- [x] 4.3 Navigation entry under System Admin → LLM and messages in en and zh-cn (Paraglide)
- [ ] 4.4 Frontend tests and a browser check of add, edit, remove, key and check on each tab

## 5. Verification

- [ ] 5.1 Add a provider on the page for Claude Code, set its key, pass the check, enable, and run a Chat turn on it
- [ ] 5.2 Repeat for Codex, Pi and DeepSeek Harness with one provider each

## 6. Documentation and catalogue

- [x] 6.1 Devdoc for the page and the gateway contract; user manual entry
- [x] 6.2 Update the four gateway READMEs; the page replaces `switch-models`, which the provider changes retire
- [x] 6.3 Register the backend and the contract with the create-reusable-module skill if reusable; run the catalogue check
- [x] 6.4 Answer the coding-practice questions (knowledge changed, docs updated, docs now stale, left undocumented) in the final summary


## Verification and remaining live checks

- Frontend: Property Editor forms, four tabs, keys/check/enable controls, English and Chinese messages, nonsecret draft restoration, read-only states and admin navigation configuration implemented.
- Managed definitions: migration, startup schema creation, first-connect import, persistence, push/retry, check invalidation and audit implemented. A synchronization-state table prevents resurrection after deleting all providers.
- Gateway contract: Claude Code/Codex CRUD plus bound live checks; Pi managed file edits, write-only auth, backups, unknown-content preservation and read-only legacy entries; DeepSeek Harness uses the planned read-only fallback.
- Task 4.4 is partially complete: browser provider CRUD, key set/remove, navigation draft restoration and password clearing passed on the running page; complete all-harness browser coverage remains pending.
- Task 5.1 awaits an idle Claude Code gateway restart; a loaded live session was preserved. Its file/configuration tests pass.
- Task 5.2 is partially complete: a real Codex/DeepSeek admin check passed. A real Pi provider-key check remains pending. DeepSeek Harness is intentionally read-only under task 1.2.
- The shared module is updated in its existing catalogue row rather than registered twice. The Go admin package is feature-specific; it is not a separate reusable library.
