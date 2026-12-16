## Why

Each harness keeps its sessions in its own place and format (Claude Code transcripts, Codex rollouts, DeepSeek Harness zstd logs, Pi JSONL files). ChenWeb can list and open them one harness at a time through the gateways, but cannot show all sessions together, filter them by harness, provider or model, or search across their text. A first attempt used Pi and Chad writing into `kb.harness_sessions` and `kb.harness_messages`; the Pi writer was removed on 2026-10-20 when ChenWeb became a front end that stores no copy of a conversation, and the page that reads those tables (System Admin → LLM → Pi Sessions) now shows only stale rows.

## What Changes

- The existing harness-neutral tables `kb.harness_sessions` and `kb.harness_messages` become a **read-only index** of every session of every harness. The harness stays the owner and the source of truth: sessions are still opened, resumed and continued through the harness. Dropping the index loses no conversation.
- ChenWeb fills the index **by reading the gateways** (protocol v1 `GET /v1/sessions` and `GET /v1/sessions/:id/messages`), which already return one uniform shape for all four harnesses. No per-harness writer or extension is needed, and sessions started outside ChenWeb (VS Code, a terminal) are included, because the gateways list them.
- Sync runs after each turn that ends in ChenWeb, incrementally at start-up and on a timer, and on demand from the page. A changed session has its messages replaced in one transaction.
- Columns are added for the model's provider and for sync state; message text and titles get a **BM25 index (ParadeDB `pg_search`, Jieba tokenizer, as `kb.search_artifacts` already does)** so keyword search works for Chinese and English. Session text is **not** put into the existing Artifact Search index.
- New page **System Admin → LLM → Harness Sessions**: one list of all sessions with filters (harness, provider, model, directory, date) and a search box; opening a session shows its messages; an action opens the live session in Chat. It replaces the Pi Sessions page, which is removed.
- Admin only. The index holds conversation text sent to third-party providers, so it is treated as sensitive: admin access, an explicit delete-from-index action, no storage of thinking blocks, and **retention of 90 days by default**: sessions whose last activity is older than that are removed from the index (never from the harness) and are not synced back.

## Capabilities

### New Capabilities
- `harness-sessions-index`: the uniform session index, how it is filled, how it is searched, and the page that shows it.

### Modified Capabilities

(none: the harness front-end protocol v1 is used as it is)

## Impact

- Database: one goose migration extending `kb.harness_sessions` and `kb.harness_messages` (provider, sync columns, search index). The old Chad writer keeps working: its rows stay and show under harness `chad`.
- `server/api/harnessfrontend`: a sync service and hook at turn end. `server/api/chadsessionshandler`: generalised or replaced by a handler that lists all harnesses; the Pi Sessions route and page are removed.
- `web/`: new page, navigation entry, messages in en and zh-cn; Pi Sessions page and entry removed.
- Reusable modules: searched the catalogue (all capabilities; words session, history, search, transcript, message) and the code. **Artifact Search** (20261111-01) was considered and deliberately not used (decided: session text stays out of the artifact index); the search reuses its BM25 and Jieba approach on the sessions tables only. **Markdown Viewer** (20261109-01) is reused for message text and **KB Input Record Browser** (20261114-05) is the pattern for list-and-detail.
- No new cross-table IDs: tables keep their own `BIGSERIAL` keys and the `(harness_name, session_id)` identity.
