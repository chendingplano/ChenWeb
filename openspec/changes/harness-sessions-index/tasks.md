## 1. Checks

- [x] 1.1 Confirm on a Chinese and an English sample that a `pg_search` BM25 index with the Jieba tokenizer finds the expected messages, and that filters apply in the same query
- [x] 1.2 Per gateway, check the list and history shapes and what `lastModified` follows (result: D9)
- [x] 1.3 Record results in design.md

## 2. Database

- [x] 2.1 Goose migration: add `provider`, `message_count`, `source_updated`, `synced_at`, removed-marker columns to `kb.harness_sessions`; add BM25 (Jieba) indexes on message text and title, following the ensure-after-`pg_search` pattern; keep existing rows
- [x] 2.2 Provider mapping from the model value, in one place, with a test

## 3. Sync service

- [x] 3.1 Sync one session: fetch history page by page, replace row and messages in one transaction, enforce a size limit with a truncated flag
- [x] 3.2 Sync one harness: list, compare `updated`, sync changed and new, mark and remove after two complete listings, skip unreachable gateways, record last good sync
- [x] 3.3 Hook the turn-end event of the host to sync that session
- [x] 3.4 Start-up and timer sync (interval from configuration); one sync at a time per harness; a failed harness is retried at the next interval
- [x] 3.5 Go tests with stand-in gateways: all four shapes, changed history, failure mid-session leaves old rows, gateway down keeps rows, two-listing removal, old Pi row replaced

## 4. Search and routes

- [x] 4.1 Search route on the BM25 indexes with filters harness, provider, model, directory, date; results with matching message and snippet
- [x] 4.2 List, detail, status, sync-now and delete-from-index routes, admin-only; retention and interval come from `HARNESS_SESSIONS_RETENTION_DAYS` and `HARNESS_SESSIONS_SYNC_MINUTES` (D10)
- [x] 4.5 Daily retention purge (90 days default, 0 keeps all); sync skips sessions older than the window; tests for purge, not re-added, used again
- [x] 4.3 Remove the Pi Sessions route (the page follows in 5.2); `chadsessionshandler` keeps serving Chad only
- [x] 4.4 Go tests: Chinese and English search, filters, admin-only, delete-from-index leaves the harness untouched

## 5. Frontend

- [x] 5.1 Harness Sessions page: list, filters, search with snippets, detail with Markdown Viewer, Delete from index, Sync now, per-harness sync status, sensitivity notice; filters, selection and scroll are restored on return
- [x] 5.2 Navigation: add Harness Sessions (admin-only page config), remove Pi Sessions; messages in en and zh-cn (Paraglide)
- [x] 5.3 Frontend tests and a browser check of search, filter, open and delete (`web/scripts/test-harness-sessions-page.py`, English and Chinese)
- [x] 5.4 Open in Chat: a button on a session that opens it in the Chat page through its harness (a small request store the Chat page takes once loaded; shown only for the four Chat harnesses; checked in the browser test)

## 6. Verification

- [x] 6.1 Run a sync against the four live gateways and check counts against each harness's own list (Claude Code: 212 listed, all indexed; Codex: 1069 listed, 574 within the 90-day window; DeepSeek Harness: 6 of 6; Pi: 5 of 9, the other 4 are older than 90 days). The first run found that Pi and DeepSeek Harness send fractional millisecond times, which the reader rejected; fixed with a test.
- [x] 6.2 Sessions started outside ChenWeb appear after a sync (the VS Code session this work ran in was indexed as a Claude Code session; Codex's 574 include CLI and VS Code threads)
- [x] 6.3 Chinese and English search on live data: a Chinese word found in Claude Code sessions, a two-word English query found sessions of both Claude Code and Codex

## 7. Documentation and catalogue

- [x] 7.1 Devdoc for the index (what it is, what it is not, sync rules) in KnowledgeStore (`2026112601-devdoc-harness-sessions-index.md`); the `pi-harness-frontend` note about the Pi Sessions page is updated. No user manual: the page is for administrators and the devdoc covers it
- [x] 7.2 Not registered as a reusable module: the sync service and index serve this one page; register them with create-reusable-module if a second feature (for example agent search of past sessions) starts to use them
- [x] 7.3 Coding-practice questions answered in the final summary
