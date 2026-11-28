## 1. Settings precedence (decision D10)

- [x] 1.1 Test with a throwaway key that SDK flag-settings `env` outranks a `~/.claude/settings.json` `env` block (use a copied config folder, not the real one); record the result in design.md
- [x] 1.2 Implement the pre-start check for managed variables in user, project and local settings and the refusal error

## 2. Provider table and keys

- [x] 2.1 Add `gateways/claude-code/providers.ts`: validate a received table (https base URL, unique IDs and aliases, plans, tier mapping defaults); no secrets in it
- [x] 2.2 Add `gateways/common/` key-file loader (owner-only check, `CLAUDE_CODE_PROVIDER_KEYS_FILE` override, write-only key set/remove) shared with the Codex gateway
- [x] 2.3 Keep the last valid table in the gateway state folder; load it at start
- [x] 2.4 Add routes `GET /v1/providers`, `PUT /v1/providers`, `PUT` and `DELETE /v1/providers/:id/plans/:plan/key` (contract in `harness-provider-admin`)
- [x] 2.5 Plan selection: first plan with a key, subscription before pay-as-you-go; refuse a model the plan does not cover
- [x] 2.6 Unit tests: valid and invalid tables, plan choice, missing key, loose permissions, no table, key never returned

## 3. Per-session environment

- [x] 3.1 Build the provider session environment (D4) and keep the Anthropic environment unchanged
- [x] 3.2 Pass provider variables in the flag-settings layer; run the pre-start check for Anthropic sessions (D10)
- [x] 3.3 Start each `LiveSession` with the environment of its model's provider; error on an unknown provider prefix
- [x] 3.4 Tests with the scripted Claude Code stand-in: Anthropic session has no provider variable, provider session has only its own key, two live sessions stay separate

## 4. Binding and models

- [x] 4.1 Add the session-to-provider state file; use it on resume
- [x] 4.2 Refuse a turn that names another provider's model on a bound session (409, nothing sent)
- [x] 4.3 Make `/v1/models` return the union with `provider` field; keep provider models when the Anthropic listing fails
- [x] 4.4 Scrub keys and authorization headers from relayed errors and logs; add the provider ID to error events
- [x] 4.5 Tests for binding, provider change, model change inside a provider, listing failure, scrubbing

## 5. ChenWeb side

- [x] 5.1 Confirm `harnessfrontend` passes `<provider>:<alias>` model values and the new `provider` field through unchanged; add a Go test
- [x] 5.2 Check the Chat page picker shows the combined list and starts a new session on a provider change; fix if not

## 6. Live checks and enablement

- [x] 6.1 Add `--provider <id>` to `live-check.ts` (model listing plus one tool-using turn)
- [x] 6.2 Put keys in the key file; run the check for DeepSeek, then enable it
- [x] 6.3 Repeat for Qwen (done; see Live check results); Kimi and Z.ai are left for later by decision, with no key yet
- [x] 6.4 Leave disabled any provider whose check fails and record why on its admin-page entry

## 7. Documentation

- [x] 7.1 Update `gateways/claude-code/README.md`: provider table, key file, session binding, data-leaves-machine note, per-provider limits
- [x] 7.2 Retire the Claude Code half of `server/cmd/switch-models` (the Codex scripts stay until `codex-provider-table` retires them; the manual now says so), and note in the gateway README that a stale settings `env` block makes Anthropic sessions refuse to start
- [x] 7.3 Answer the coding-practice questions (knowledge changed, docs updated, docs now stale, left undocumented) in the final summary
