## Why

Which providers and models a harness can use is configuration that today lives in files on the machine (Pi's `models.json` and `auth.json`, DeepSeek Harness's profiles, and, with the new Claude Code and Codex provider changes, a table that has nowhere to be edited). Adding a provider or model means editing files by hand and restarting. Provider access should be managed on one ChenWeb admin page for all four harnesses.

## What Changes

- New admin page **System Admin → LLM → Harness Providers**, with one tab per harness (Claude Code, Codex, DeepSeek Harness, Pi). Each tab lists providers with their plans (subscription or pay-as-you-go), key status (set or unset, never the key), enabled state and models; an admin can add, edit and remove providers, plans and models, set or remove a key, and run a live check.
- **Claude Code and Codex:** the definitions are stored in ChenWeb's database (new tables for providers, plans and models) and pushed to the gateway, which keeps its own last copy. This is the table the `claude-code-provider-table` and `codex-provider-table` changes consume.
- **Pi and DeepSeek Harness:** these harnesses already own their provider and model configuration. Their gateways edit the harness's own files on the page's behalf (Pi: `~/.pi/agent/models.json` and `auth.json`; DeepSeek Harness: its profile and `~/.dsh` login). ChenWeb stores no copy; the page reads the current state from the gateway.
- One **provider administration contract** added to harness front-end protocol v1, implemented by all four gateways: `GET /v1/providers`, `PUT /v1/providers`, `PUT`/`DELETE /v1/providers/:id/plans/:plan/key`, `POST /v1/providers/:id/check`. Keys are write-only.
- Billing: a provider may have several plans; the one used is the first whose key is set, subscription before pay-as-you-go.
- ChenWeb never stores or logs a key. A key goes from the browser through ChenWeb to the gateway over loopback and is written by the gateway to the harness's own login store or the shared owner-only key file.
- Admin only, like every harness front-end route.

## Capabilities

### New Capabilities
- `harness-provider-admin`: managing providers, plans, models and keys of each harness from the admin page, and the gateway contract behind it.

### Modified Capabilities

(none)

## Impact

- ChenWeb: goose migration (three tables in `kb`), Go admin handler under `server/api/harnessfrontend` (or a sibling package), routes, Svelte page and navigation entry, messages for en and zh-cn.
- All four gateways: the provider administration routes. Claude Code and Codex are specified in their own changes; Pi and DeepSeek Harness are specified here.
- Reusable modules: searched the catalogue (all capabilities; words edit, form, definition, provider, model, harness) and the code. The page reuses **Property Editor** (20261102-01, property-forms) for the provider, plan and model forms and its value editors; no catalogued module manages provider configuration, and `llmadminhandler` configures Go-side profiles (a different store), so the backend is new. The existing Pi harness admin page (`pi-harness-admin-view.svelte`) manages Knowledge Desk profiles, a different thing, and is untouched.
- Reuses the shared ID rule: the new tables use their own `BIGSERIAL` primary keys; no cross-table IDs.
