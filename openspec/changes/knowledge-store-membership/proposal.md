## Why

A document belongs to exactly one knowledge store, the search page searches every store for
every signed-in user, and uploading an already-processed file into a second store creates an
unprocessed duplicate that the second store's searches never find. The agreed design (devdoc
`2026112701-devdoc-knowledge-stores`, decisions of 2026-11-27) lets a document belong to several
stores, processes and indexes it once, scopes every search to named stores, and limits search and
upload to the roles a store allows. Builds on `knowledge-store-naming`.

## What Changes

- Store membership: a new table lists every store of a document. The store of the first upload
  stays the document's home store (`kb.inputs.home_knowledge_store_id`) and decides processing.
- Upload, pending-file claims and ZIP children take an ordered list of stores
  (`knowledge_store_ids`; the first is the home store). Every store must be active and allowed for
  the user's roles.
- Repeat uploads join: a file whose content (MD5) matches an existing document adds the upload's
  stores to that document. Nothing is parsed, processed or indexed again. Files inside a ZIP join
  the same way; the archive itself is always extracted.
- An existing document's stores can be changed (add or remove, never the home store).
- Store fields `subject` (one per store) and `access_role` (list of roles; empty means no one).
  Existing stores get all configured roles at server start. Only `admin` and `root` may change a
  store's access roles until the separate store-management topic replaces this check.
- **BREAKING (search API):** search requests name stores (`knowledge_store_ids`) or subjects
  (`subjects`). Subjects expand to their stores; explicit stores the user may not search, and
  unknown subjects, refuse the request; stores reached only through a subject are skipped when not
  allowed. During a transition, a request with neither searches the default store and logs a
  warning naming the caller. Results carry the searched stores their document belongs to.
- Exact meaning search when the selected stores hold few indexed pieces, and a warning when the
  meaning index returns fewer candidates than requested.
- Agent runs: a store must pass both the user's access roles and the existing grants; agent search
  filters by membership.
- Web: a reusable chip picker; the upload dialog and pending-file claim use it for stores; Import
  Inputs lists the selected store's members and shows each document's stores; Knowledge Stores
  edits subject and access roles; the search pages send the selected stores and subjects and show
  each result's stores.

## Capabilities

### New Capabilities
- `knowledge-store-membership`: documents in several stores, home store, store lists on upload
  and claim, repeat-upload joining, changing a document's stores.
- `knowledge-store-access`: store subject and access roles, who may change access roles, the
  start-up backfill, and the access checks for upload, search and agent runs.
- `knowledge-store-search-scope`: how a search request names stores and subjects, how they
  resolve, the transition rule, results' store lists, exact search for small selections and the
  short-result warning.

### Modified Capabilities
(none — `hybrid-search-engine` gains a filter field and an internal search mode, but its stated
requirements do not change)

## Impact

- **Database:** migration adding `kb.knowledge_store_inputs`, store columns `subject` and
  `access_role`, backfilling memberships (home stores and existing duplicate records), and moving
  the agent-grant document foreign key from `kb.inputs` to the membership table.
- **Server:** `server/api/kbhandler/` (stores, upload, pending files, inputs list, search
  handlers, default store, new access and membership helpers), `server/api/searchengine/`
  (store filter, exact search, short-result warning), `server/api/agentservicehandler/` (roles in
  granted stores), `server/cmd/doc-service/` (ZIP children), `server/api/docsync/` (membership of
  imported documents), server start-up (access-role backfill).
- **Web:** new chip picker; `kb-import-view.svelte`, `knowledge-store-view.svelte`, the search
  lab and metric search views, `kbService.ts`, `kbArtifactSearch.ts`, `kbMetricSearch.ts`,
  English and Chinese messages.
- **Reused modules:** Artifact Search `20261111-01` is extended with the store-list filter.
  Searched for a multi-select pull-down: Ordered Multi-Picker `20261102-03` lists every choice
  with ticks and treats an empty value as all choices, so it is not used; a new chip picker is
  built from the page-config admin role editor's pattern and registered. The role check reuses
  `pageconfighandler.RoleAllowed` (uncatalogued, already shared with document groups; registered
  by this change). Content-hash detection reuses the MD5 that uploads already compute.
- **IDs:** no new IDs; the membership table's key is the pair of existing IDs.
- **Not in this change:** scoping grouping steps, global object statistics and graph APIs, index-size monitoring, index groups.
- **2026-11-28 continuation:** default home store backfill, reviewer scope with a configuration override, source-document membership for object search, and agent search across store names/IDs and subjects.
