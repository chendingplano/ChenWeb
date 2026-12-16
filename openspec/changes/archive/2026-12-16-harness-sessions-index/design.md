## Context

Findings from the code and database (2026-11-26):
- `kb.harness_sessions` and `kb.harness_messages` exist (migration `20260911000009`): harness name, session ID, title, updated, turns, directory, harness version, model, mode, meta (JSONB); messages with index, role, JSON, text, tool call. Current dev rows: 3 `pi`, 1 `chad`, all copied by writers on 2026-09-11. The development database is not representative of production.
- The Pi extension that copied sessions was removed (`pi-harness-frontend` change): the harness owns history and ChenWeb stores no copy. That is why this change defines the tables as an **index**, not a store.
- Each gateway already exposes `GET /v1/sessions?limit&offset` and `GET /v1/sessions/:id/messages?limit&offset` in one shape for all four harnesses, covering sessions started outside ChenWeb in the same workspace folder. Thinking text is omitted by every gateway.
- The ChenWeb Go host (`harnessfrontend.Host`) already proxies these calls and sees every turn end.
- Search infrastructure exists: `pg_search` (BM25) with the Jieba tokenizer is configured for `kb.search_artifacts` (migration `20260603000002`), and `pg_trgm` is installed. Decided: session text is not indexed through Artifact Search.

## Goals / Non-Goals

**Goals:**
- One list of all sessions of all harnesses with harness, provider, model, directory and time filters.
- Keyword search across session titles and message text, Chinese and English.
- Index stays correct without per-harness code, including sessions started elsewhere.
- Harness remains the source of truth; the index can be dropped and rebuilt.

**Non-Goals:**
- Editing, deleting or continuing a session from the index (continue goes through Chat and the harness).
- Storing thinking blocks, attachments or files.
- Semantic (embedding) search in the first version; designed so it can be added.
- Replacing the per-harness Sessions menu in Chat.

## Decisions

**D1. Pull through the gateways, not harness-side writers.**
A sync service in ChenWeb calls each gateway's list and history routes. Alternatives: per-harness writers (the failed first attempt: four formats, four code bases, only sessions that ran with the extension); reading harness files from ChenWeb (duplicates the gateways' parsers). The gateways are already the one place that understands each format.

**D2. Index tables are the existing ones, extended.**
`kb.harness_sessions` gains `provider`, `message_count`, `source_updated` (the harness's own timestamp), `synced_at`, and keeps `harness_name` values `claude-code`, `codex`, `deepseek-harness`, `pi` (and legacy `chad`). `kb.harness_messages` keeps role, text and tool-call columns; `message_json` holds the gateway's normalised message. The provider comes from the session's model value (`<provider>:<alias>` or the harness's own value); sessions whose provider is not reported get the harness's default (OpenAI, Anthropic, DeepSeek, …) by a small mapping kept in code and shown as "unknown" otherwise. Existing stale `pi` rows are overwritten by the first sync where IDs match, and removed by the first full sync if the gateway no longer lists them.

**D3. Sync triggers.**
1. Turn end: the host knows the harness and session ID and syncs that one session.
2. Start-up and timer (default 10 minutes): list each gateway, compare `updated` with `source_updated`, sync only changed or new sessions, and mark rows missing from the list as removed after two consecutive full lists (so a transient gateway error does not delete rows).
3. "Sync now" on the page, per harness or all.
One sync at a time per harness; a gateway that is down is skipped and its status shown with the time of its last good sync.

**D4. Replace messages in one transaction.**
Harness history can change under a session (Pi branches, Claude Code compaction), so appending by index is unsafe. A changed session's messages are deleted and re-inserted in one transaction together with the session row update. Large sessions are fetched page by page and written in batches inside that transaction.

**D5. Search: a BM25 index on the sessions tables, not Artifact Search.**
Decided: session text stays out of the artifact index. `kb.harness_messages` gets a ParadeDB BM25 index on `content_text` and `kb.harness_sessions` one on `title`, both with the Jieba tokenizer as `kb.search_artifacts` uses, so mixed Chinese and English text works and queries are tokenized the same way. Filters (harness, provider, model, directory, date) are applied in the same query. Results return session, matching message index and a snippet. Checked on `pg_search` 0.21.8 (2026-11-26): `pdb.match(term)` takes user text safely (the raw `@@@` query syntax fails on quotes and colons), `pdb.score` ranks, `pdb.snippet` highlights, and Chinese, English and mixed terms are found together with a filter. Jieba also indexes whitespace as a token, so a multi-word query must not be passed as one string (the space would match every English row); the handler splits the query on whitespace and ANDs one `pdb.match` per word, at most 8 words. `pg_trgm` is the fallback only for very short queries that tokenize to nothing. The migration follows the existing "ensure BM25 after `pg_search` is available" pattern so a database without the extension still migrates.

**D6. Page.**
List: harness, provider, model, title, directory, last updated, turns; filters; search box with snippets; sorted by last update or relevance. Detail: messages rendered with the Markdown Viewer, tool calls collapsed. Actions: Open in Chat (resume through the harness if the gateway is up), Delete from index (index only; the harness session is untouched), Sync now. The page states that the data is an index of what the harnesses hold.

**D7. Sensitivity and retention.**
Admin only. Thinking is never stored (the gateways omit it). Tool results can contain file contents and anything the user pasted, including secrets; the page shows a notice and the delete action. **Retention is 90 days by default** (a ChenWeb setting in days; 0 keeps everything): a daily purge deletes sessions whose source last-updated time is older than the window, with their messages, from the index only; sync ignores sessions older than the window, so a purged session does not come back, and a session that is used again (newer `updated`) is indexed again. Message text is not sent to any LLM by this change.

**D8. Pi Sessions page removed, Chad rows kept.**
The Pi Sessions page and route read only stale copies and are removed (the open question from `pi-harness-frontend`). Chad rows remain and appear in the new list under `chad`; the Chad Sessions page is untouched.

**D9. What the gateways report (checked 2026-11-26).**
All four gateways return list items `{sessionId, title, firstPrompt, lastModified (ms), gitBranch?, live}` and history messages `{uuid, role, parentToolUseId, blocks[]}` (blocks: text, tool_use, tool_result, image), so one parser serves all. `lastModified` is the harness file or thread modification time and moves when a message is appended. The list carries **no model, provider, directory or turn count**: the directory is the gateway's workspace folder (`/health` `cwd`), turns are counted as user messages that have a text block, and the model is taken from the `session` event of a turn that ends in ChenWeb (it carries the model). A session first seen from a terminal has an unknown model and provider, shown as "unknown", until a turn runs in Chat or a gateway starts reporting a model (an optional additive list field, not part of this change). Text for search is the text blocks plus the name and command of tool calls; tool results are stored (the gateways already cap them) but not searched.

**D10. Retention setting is configuration, not a page.** `HARNESS_SESSIONS_RETENTION_DAYS` (default 90, 0 keeps everything) and `HARNESS_SESSIONS_SYNC_MINUTES` (default 10); an administrator changes them with the other server settings. A settings page is left for later.

## Risks / Trade-offs

- **Large histories make sync slow or heavy.** → Incremental by `updated`, paged fetch, one session at a time, per-session size limit with a "truncated" flag, timer interval configurable.
- **A harness reports a wrong or missing `updated`.** → Fall back to comparing `turns` and last message count; a "Sync now" full resync always works.
- **Index drifts from the harness.** → Index is disposable; full resync rebuilds; the page shows last sync time per harness.
- **Sensitive text duplicated in one more place.** → Admin only, delete action, retention setting, notice; no thinking, no attachments.
- **Provider not reported by every harness.** → Provider is derived from the model value (`<provider>:<alias>`, or the harness's own provider for its default names); "unknown" is shown rather than guessed, notably for sessions first seen from a terminal.
- **Chinese search quality.** → BM25 with the Jieba tokenizer already used for `kb.search_artifacts`, plus trigram fallback; checked on a Chinese sample (task 1.1).
- **Sync load on gateways.** → One request at a time per gateway, backoff on error.

## Migration Plan

1. Migration extends the two tables and adds the search index; existing rows keep working.
2. Deploy the sync service; first run populates the index per harness.
3. Switch navigation to the new page and remove Pi Sessions.
4. Rollback: stop the service and drop the added columns and index; the harnesses are untouched.

## Open Questions

- Whether the `updated` of each gateway changes on every new message (affects incremental sync); checked per harness in the spike.
- Whether to also expose search to the Knowledge Desk agent (out of scope here).

## Reused modules

Searched the catalogue and code. Reused: **Markdown Viewer** (20261109-01) for message text. Considered and not used: **Artifact Search** (20261111-01), by decision (D5). The BM25 and Jieba setup of `kb.search_artifacts` is followed as a pattern. **KB Input Record Browser** (20261114-05) is the pattern for the list-and-detail layout, reused if its interface allows other record types. Not reused: `chadsessionshandler`, which reads one harness from the filesystem or database and is generalised or replaced here.
