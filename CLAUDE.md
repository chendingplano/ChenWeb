This file provides guidance to code in ChenWeb.

# 1. Coding Guidelines

## 1.1 Think Before Coding

**Don't assume. Don't hide confusion. Surface tradeoffs.**

Before implementing:
- State your assumptions explicitly. If uncertain, ask.
- If multiple interpretations exist, present them - don't pick silently.
- If a simpler approach exists, say so. Push back when warranted.
- If something is unclear, stop. Name what's confusing. Ask.

## 1.2 Simplicity First

**Minimum code that solves the problem. Nothing speculative.**

- No features beyond what was asked.
- No abstractions for single-use code.
- No "flexibility" or "configurability" that wasn't requested.
- No error handling for impossible scenarios.
- If you write 200 lines and it could be 50, rewrite it.

Ask yourself: "Would a senior engineer say this is overcomplicated?" If yes, simplify.

## 1.3 Surgical Changes

**Touch only what you must. Clean up only your own mess.**

When editing existing code:
- Don't "improve" adjacent code, comments, or formatting.
- Don't refactor things that aren't broken.
- Match existing style, even if you'd do it differently.
- If you notice unrelated dead code, mention it - don't delete it.

When your changes create orphans:
- Remove imports/variables/functions that YOUR changes made unused.
- Don't remove pre-existing dead code unless asked.

The test: Every changed line should trace directly to the user's request.

## 1.4 Goal-Driven Execution

**Define success criteria. Loop until verified.**

Transform tasks into verifiable goals:
- "Add validation" → "Write tests for invalid inputs, then make them pass"
- "Fix the bug" → "Write a test that reproduces it, then make it pass"
- "Refactor X" → "Ensure tests pass before and after"

For multi-step tasks, state a brief plan:
```
1. [Step] → verify: [check]
2. [Step] → verify: [check]
3. [Step] → verify: [check]
```

# 2. Prompts
* All prompts should be saved in `prompts`. File names must be prefixed with `prompt-` and endded with `-v<number>.md` (for markdown) or `_v<number>.txt` for other types. Example: `prompt-for-my-test-v1.md. Example: `prompt-for-my-test-v1.md`
* NEVER hard-code prompts in code

## Correction messages for document processors

Every document processor that asks a model for structured output should use the
shared `ExtractStructuredJSON` retry path. Use the response schema to check the
required fields and types. Put checks that need the document or task context in
the contract's `CheckParsed` hook so the same model gets a chance to correct its
answer within the configured retry limit.

When rejecting an answer in `CheckParsed`, identify the item and field, explain
what is wrong, and say what to return instead. Give the allowed values or source
labels when available. Report independent errors together so the model can fix
them in one attempt. For example, say “Item 2 cites row `10#r4`, which is absent
from the supplied table. Use an existing row from `10#r1` through `10#r3`.”

Keep these messages separate from the first-request prompt. Apply them to errors
the model can correct in its answer. Provider failures, canceled requests, and
database errors follow their existing handling. When adding a response check,
test that the next request includes the correction and that the software accepts
a corrected answer. The merged-product extraction path is a working example.

# 3. Internationalization (English + Chinese)
Every page must work in English and Chinese. Decision and rationale: ADR
`KnowledgeStore/doc-repo/adrs/202609/2026093001-adr-paraglide-standard-i18n.md`.

* **All user-visible text goes through Paraglide.** In `.svelte` files write `{m.<key>()}` (import
  `{ m } from '$lib/paraglide/messages.js'`), never literal text — this includes `placeholder`,
  `title`, `aria-label`, `alt`, button labels, menu labels, empty/error/status messages, and strings
  built in `<script>` that end up on screen.
* **Add each key to both `web/messages/en.json` and `web/messages/zh-cn.json` in the same change**,
  with a real Chinese translation (not a copy of the English). Prefix keys by page/feature (e.g.
  `mrv_*` for Review Metrics, `nav_*` for the side menu). Use parameters (`{count}`) instead of
  concatenating translated fragments.
* **Do not add `kb.page_config` rows to translate text.** `kb.page_config` is only for
  operator-controlled visibility, role-based access, and runtime label overrides.
* **New menu item** in `nav-rail.svelte`: `label: m.nav_<id>()` (id with `-` → `_`) plus both keys.
* **Menu tree presentation:** folders precede non-folder siblings at every level, within each
  top-level section. Preserve configured order within folders and within pages. Every entry
  displays an icon: keep the top-level feature icons; nested folders use a folder icon and
  nested pages use a file icon. Apply ordering after visibility filtering.
* **Verify with `bun run check`** (from `web/`). It fails when the two message files differ or when a
  `.svelte` file has more hard-coded text than `web/i18n-baseline.json` allows (new files: zero).
  Hard-coded text = markup text, `placeholder`/`title`/`aria-label`/`alt`/`label` text, text props
  on components (`itemLabelPlural="…"`, `heroTitle="…"`), text-like string literals inside markup
  expressions (`{busy ? 'Saving…' : 'Save'}`) and `confirm`/`alert`/`prompt` text in event
  handlers. It cannot see strings in `<script>`; those are still your responsibility. `bun scripts/check-i18n.ts --list <file>` shows
  what it found. After converting a page, run `bun scripts/check-i18n.ts --update` to lower its
  baseline — never to allow new hard-coded text.
* **Converting an existing page** — use `web/scripts/i18n-extract.ts` (see its header):
  1. `bun scripts/i18n-extract.ts --pending p.json <files>` converts markup (sentences with values
     become one message with named params; `{n === 1 ? '' : 's'}` becomes `{plural}`).
  2. `--script-candidates <files> > c.json`, delete entries that are not displayed text (ids, log
     lines, sample data, values sent to the API), then `--script-apply c.json p.json`.
  3. `--fix-params` wraps message params svelte-check rejects (`String(err)`, `x ?? ''`).
  4. `--suggest p.json > tm.json` pre-fills translations already used elsewhere; write the Chinese
     (or English, for Chinese source text) for the rest and apply with `--apply`. Keep params
     identical; `{plural}` may be dropped in Chinese.
  Keys are prefixed by file name (`mrv_*`), route files by route path (`home3_knowledge_*`).
  5. Check for English grammar passed as a param (`' has' : 's have'`, `` ` in ${name}` ``) and fix
     by hand. A file that already uses `m` as a local name gets `import { m as msg }` instead.
  6. `bun run check`, then `--update` the baseline.
* **Text generated on the server** (LLM output, reports) is not covered by Paraglide: pass
  `getLocale()` to the API and produce/store it per language (see Review Metrics, `lang`).
* Locale in code: `getLocale()` from `$lib/paraglide/runtime` (`en` | `zh-cn`). The root layout
  installs the reactive client locale bridge in `web/src/lib/stores/locale.svelte.ts`:
  language switches persist the cookie and update mounted components without a reload.
  Keep translated menu arrays and other computed copy in `$derived`, not one-time constants.
  Dashboard menus store stable IDs in `view`/`child` query parameters; Knowledge Base uses
  `section`. These also preserve the selected view across ordinary reloads.

# 4. Reusable modules and IDs
* Before writing a new component, backend package, script or helper, search for one that already
  does the job with the `find-reusable-module` skill; it searches the module catalogue and then
  the code. The full rule is in the workspace `CLAUDE.md`, section "Reusable modules".
* IDs that are not the inserted row's own primary key (run, batch, job or correlation IDs)
  come from `shared/go/api/idmanager`; `llmrun.Provision` shows how an application provisions
  its sequence. `server/api/llmrun/id_allocation_guard_test.go` fails on a new
  `CREATE SEQUENCE`, `nextval(` or `MAX(x)+1` unless the file is allowlisted with a reason.
* Exception: `kb.doc_process_runs.id` is the run ID itself and comes from the shared sequence
  `doc_process_run` in `shared.id_mgr` (see the amendment in
  [ADR 2026071201](../KnowledgeStore/doc-repo/adrs/202607/2026071201-adr-doc-process-runs.md#run-id-shared-sequence)).

# 5. Release items
Every bug fix, improvement or feature that will ship is recorded as a release item on the
build machine, so the next build's release notes list it (openspec `release-versioning`):

```bash
mise exec -- go run ./server/cmd/release-tool add-item --type "bug fix" --component ChenWeb --issue 142 "Short description of the bug"
```

`--type` is `bug fix`, `improvement` or `new feature`; `--component shared` for a change in
the shared library; `--issue` only when a GitHub issue exists (its number only). Items can
also be added on Development → System Admin → System → Releases. Do not create majors or
minors unless asked; each successful build becomes the next revision by itself.

# 6. Table and field names
New tables and fields, and renames of existing ones, follow one rule (openspec
`knowledge-store-naming`; `kb.knowledge_stores` is the worked example):

* Table names are plural: `kb.knowledge_stores`, `kb.inputs`.
* A field does not repeat its table's name: `kb.knowledge_stores.name`, not `ks_name`.
* A reference to another table is that table's singular name plus `_id`
  (`knowledge_store_id`), with a word in front when its role needs saying
  (`kb.inputs.home_knowledge_store_id`).
* A field whose plain name is a SQL keyword gets the singular table name in front (`store_type`).
* The database, the API JSON and query parameters, Go, TypeScript and the screens use the
  same name for the same thing.
* A list of role keys is `access_role` (JSONB array), as in `kb.page_config` and `kb.doc_groups`.

# Development servers

The developer starts the development stack with `mise dev` (API under air, plus Vite).
Agents must not start, restart or supervise it.

* Do not run `mise dev`, `mise dev-server`, `mise dev-web`, `go tool air` or
  `server.exe serve` in the background, detached, or with `nohup`, `setsid`,
  `start_new_session` or similar. This applies to every agent (Claude Code, Codex, others).
* Do not kill the developer's running dev processes to load new settings. Say that a
  restart is needed (new environment variables, config, migrations) and let the developer run it.
* If you must check running code, run a short-lived command (`go build`, `go test`,
  `go vet`) or a server on a different port that you stop before finishing.

Why: a detached air keeps the environment it was launched with, so later `.env` and
`mise.local.toml` changes never reach it. It has no Vite, so pages hang. It also holds
:8080, so the developer's next `mise dev` fails with "port in use". A Codex session did this
on 2026-12-11 and the leftover server ran for three days.

# Root account bootstrap

When `AUTH_USE_KRATOS=true`, the web server (`server/cmd/deepdoc`) makes sure a root account
exists in Kratos at every start, after migrations (`server/api/rootaccount`, openspec
`root-account-bootstrap`). It only creates a missing account; an existing one is never
changed, so a new password has no effect after the first start.

* Settings, in `mise.local.toml` `[env]` or `.env` (both untracked):
  `CHENWEB_ROOT_ACCOUNT_USERNAME` (default `root`),
  `CHENWEB_ROOT_ACCOUNT_PASSWORD` (required; empty means skip, with a warning) and
  `CHENWEB_ROOT_ACCOUNT_EMAIL` (default `root@chenweb.local`). See `.env.example`.
* The account has both identifiers, `admin`, `is_owner` (cannot be deleted or demoted in
  user management) and roles `root` + `admin`.
* The login form accepts only emails, so log in with `root@chenweb.local` until username
  login is added.
* A Kratos error is logged and the server keeps starting. `server/cmd/create-admin` is the
  manual fallback.

# Frontend production builds

From `web/`, install with `bun install --frozen-lockfile` and build with `bun run build`.
`mise build-web` also copies the completed static build into the Go embed directory.
The shared frontend dependency uses `file:../../shared/svelte`, so installation does
not depend on a globally registered Bun link.

Svelte is pinned to 5.48.4, which provides the `fork` export used by SvelteKit.
Keep Paraglide's `outputStructure: 'locale-modules'` in `web/vite.config.ts` for both
development and production. With 8,889 messages, per-message output exhausted a
16 GB Node heap during client chunk rendering. Per-locale output reduced the client
graph from 16,164 to 7,277 modules and completed the same build in 69 seconds with
about 5.2 GB peak resident memory. This is a measured baseline, not a memory limit.
The normal build without a heap override also passed in 68 seconds with about
4.8 GB peak resident memory. Locale modules can reduce tree-shaking efficiency;
check production bundle sizes when changing the translation setup.
Keep `cleanOutdir: false` so concurrent builds preserve the dev server's generated imports.

# Balance Query Usage Attribution

`[model-balance-queries]` in `config.toml` / `config.local.toml` maps provider IDs
to model names recorded in balance-query usage events. For example:

```toml
[model-balance-queries]
deepseek = "deepseek-flash-processor"
```

The DeepSeek reconciliation adapter passes this name to the shared balance client
for successful and failed reads. The usage sink resolves the model profile within
the account using this name, first matching `model_name` and then `profile_name`.
A matching `llm_account_model_profile` row is needed for profile linkage. An
absent setting preserves the empty model name.
Restart the API after changing this configuration. This setting controls usage
attribution; the provider request remains `GET /user/balance`.

# Model configuration

In model definitions, `thinking_type = "enable"` is an alias for `"enabled"` and sends `thinking.type = "enabled"` to the provider. An empty value omits the field; individual features may override the profile.

Model selections and defaults in application code must come from environment variables.
Never embed a concrete model name or profile reference in code, including fallback values,
UI examples, and fixed option lists. Resolve configured profile references through
`MODEL_DEF_FILE`; model definitions and operator-maintained configuration stay outside code.
Missing model configuration must report the variable to set rather than select a model.
Tests use explicit environment variables with synthetic model profiles.

Model settings used by the affected features:

- Benchmark analysis: `ANALYZE_BENCHMARK_MODEL_NAME` (required; replaces `analyze --model`).
- Document classification: `DOCBUILDER_MODEL`; category decisions: `CATEGORY_DECISION_MODEL`.
- Chunk topics: `EXTRACT_TOPIC_MODEL_NAME`; chunk summaries: `CHUNK_SUMMARY_MODEL_NAME`
  with `EXTRACT_TOPIC_MODEL_NAME` as the environment-only fallback.
- Search keywords: `SEARCH_QUERY_KEYWORDS_MODEL_NAME`; search effort:
  `HYBRID_SEARCH_EFFORT_MODEL_NAME`; question generation: `QUESTION_GEN_MODEL_NAME`.
- Image generation: `OPENAI_IMAGE_GEN_MODEL`, or `QWEN_IMAGE_GEN_MODEL` with
  `IMAGE_GEN_MODEL` as its environment-only fallback.
- Agent profiles: `PI_KNOWLEDGE_GUIDE_MODEL` and `PI_PROBLEM_DIAGNOSTICS_MODEL`.
- Review model suggestions: `DOC_REVIEW_<ASPECT>_MODEL_NAME` (uppercase aspect name),
  falling back to `DOC_REVIEW_MODEL_NAME`. Reviewer execution retains its operator-maintained
  reviewer/package configuration.
- Canvas node defaults: `FLOW_ASSISTANT_MODEL_NAME`.
- Assistant dashboard settings: `AI_ASSISTANT_MODEL_NAME` and
  `AI_ASSISTANT_FALLBACK_MODEL_NAME`.

Set these in the launch environment (or the application's loaded `.env`) before using the
corresponding feature. Optional UI suggestions stay empty when unset.

## Human-readable LLM response diagnostics

When reporting validation errors or corrections for compact LLM responses, include
both the shorthand and its full meaning: `r (relationship)`, `o (obligation)`,
`t (product type)`, and `p (permitted)` for an obligation value. Use the meaning
from that response contract; the same shorthand may mean different things in
another contract or nested object. Explain allowed compact values as well.
Keep the compact JSON keys sent to and returned by the model unchanged.
Recovered structured-output alerts state the concrete mismatch (what the model returned and what was expected), followed by which attempt succeeded. Keep correction instructions, repeated validation details and model metadata in diagnostic attributes. Do not add generic reassurance or accuracy disclaimers to the message.
