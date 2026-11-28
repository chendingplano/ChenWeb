## Context

After `knowledge-store-naming`, each document has one store (`kb.inputs.home_knowledge_store_id`).
Store filters exist only in the agent's search, through that column. Uploads compute an MD5 per
file; duplicate detection happens later in the Python parser, which stamps the new record as a
duplicate and skips it. One search index serves every store; devdoc
`2026112701-devdoc-knowledge-stores` explains why it stays one index (section "Large indexes").

## Goals / Non-Goals

**Goals:**
- A document in several stores, processed and indexed once.
- Every search scoped to named stores, with access by role, without breaking pages that do not yet
  send stores.
- Searches of small stores that cannot come back short.

**Non-Goals:**
- Store management access and plan limits (separate topic). Only the interim access-role check.
- Scoping clustering steps’ own similarity searches to stores.
- Index groups, half-size or 1-bit vectors, index-size monitoring.
- Deleting existing duplicate records; they stay, and their originals gain the memberships.

## Decisions

**Membership table, home store kept on the document.** `kb.knowledge_store_inputs
(knowledge_store_id, input_id, added_by, added_at)`, primary key `(knowledge_store_id, input_id)`,
index on `input_id`, both foreign keys `ON DELETE CASCADE`. The home store stays on `kb.inputs`
because processing (pipeline bindings, store default pipeline, document facets) reads one store per
document; moving that to the list would need a rule for picking one. The invariant "home store is a
member" is kept by a trigger on `kb.inputs` (after insert, or after a change of the home store) and
backfilled by the migration. Alternative rejected: writing the membership in each code path. At least
six paths insert documents (upload, claim, ZIP child, document sync import, CDM drafts, benchmark
seeds, and the Python parser), so one missed path would break store-scoped search for its documents.

**Agent grants follow membership.** The grant's document foreign key moves from
`kb.inputs(id, home_knowledge_store_id)` to `kb.knowledge_store_inputs(input_id, knowledge_store_id)`,
so a grant can name a document in any of its stores. Agent search joins membership.

**Joining at upload, not at parse.** The upload handler already has each file's MD5 before it
inserts. It looks for `kb.inputs` with that MD5 (oldest first, using the existing MD5 index) and,
when found, inserts memberships and skips the row and the staged file. The parser's duplicate stamp
stays as a backstop for two uploads racing each other. Any processing state matches, as agreed;
reprocessing a failed document then serves every store. ZIP archives are not joined because a
second archive may hold different files; `doc-service` applies the same MD5 join to each child.

**Store lists in requests.** Upload and claim take `knowledge_store_ids` (ordered; first is home).
Search takes `knowledge_store_ids` and `subjects`. One resolver in `kbhandler` turns them into store
IDs and applies the rules in the `knowledge-store-search-scope` spec; all search handlers call it,
and the agent search accepts a union of store IDs or names and subjects, bounded by its run capability and current grants.

**Access check.** `pageconfighandler.RoleAllowed(store.access_role, user.Roles,
appconfig.GetAccessRoles(nil))`, the same call document groups make, plus `status = 'active'`. No
administrator bypass, matching menus: an administrator who empties a store's list must add a role
back to use it. The store list response computes `accessible` per store so pickers offer only usable
stores.

**Access-role backfill at start, not in SQL.** The migration cannot read `[system].access_roles`,
and production's roles may differ from development's. The column is added nullable; at start the
server sets every NULL list to the configured roles. The check treats NULL as no one, which only
matters before the first start. New stores without `access_role` get the configured roles.

**Interim guard.** Writing `access_role` requires `Admin`, `IsOwner`, or role `admin` or `root`,
the same test the document builder uses for its administration.

**Search filter in the engine.** `searchengine.Filters.KnowledgeStoreIDs []int64` replaces the
single `KnowledgeStoreID`. The clause is an `EXISTS` over membership joined to active stores, for both
the word and the meaning lists. Results get `knowledge_store_ids` by one membership query per page.

**Exact meaning search for small selections.** Before the meaning list, the engine counts pieces
with a meaning entry in the selection, stopping at the threshold plus one (a bounded count over
partitions already pruned by type). At or under the threshold it reads the selection through a
materialized subquery and orders by exact distance, which bypasses the index. The threshold is
`SEARCH_EXACT_VECTOR_MAX_ROWS` (default 20,000), alongside the existing `SEARCH_*` settings.
Otherwise it runs the existing iterative index scan and logs a warning when it returns fewer
candidates than asked.

**Transition rule.** Only the HTTP search handlers apply it: a request without stores or subjects
searches the default store and logs `knowledge store transition` with route and referer. Reviewers separately resolve the reviewed document’s memberships, or the top-level `knowledge_stores` names in `doc-review.local.toml`. Grouping steps retain their current behavior.

**Web.** A `ChipPicker` component (chips with remove buttons, an add pull-down, optional "home"
mark on the first chip, minimum count) generalizes the page-config role editor's pattern and serves
the store picker and the access-role editor. The upload dialog and claim dialog start with the
active store. The search lab and metric search views send the active store by default and offer the
chip picker plus a subject field; results show their stores.

## Reused modules

- **Artifact Search `20261111-01`** — extended: store-list filter, exact meaning search, short
  warning, `knowledge_store_ids` on results. Its row and doc are updated.
- **Ordered Multi-Picker `20261102-03`** — not used: it lists every choice with ticks rather than
  a pull-down, and an empty value means all choices, which is wrong for stores. Extending it would
  change a WPI value editor's contract. The new `ChipPicker` is registered instead.
- **`pageconfighandler.RoleAllowed`** — reused as the access check (uncatalogued; registered by this
  change as the shared role check).
- **Page-config admin role editor** — its inline chip pattern is the model for `ChipPicker`; the
  view itself is not changed here.

## Risks / Trade-offs

- [The search page now shows only the selected store] → intended; the picker and subjects widen it.
- [Old callers silently narrowed to the default store] → the transition warning names them; the
  rule is removed once warnings stop.
- [MD5 join across stores reveals that a file already exists] → the response says "joined" without
  naming the other stores; the user only gains membership for stores they may use.
- [Exact count adds a query per search] → bounded by the threshold; skipped when no store filter.
- [Memberships without the home store] → the trigger; a check query in the verification tasks.
- [Shared dev database] → as in `knowledge-store-naming`, test against the copy database only.

## Migration Plan

1. Migration: create the table and the home-membership trigger, add the columns, backfill memberships
   from home stores and from duplicate records, move the grant foreign key. Down drops them and
   restores the grant key.
2. Server start backfills access roles.
3. Rollback: goose down; memberships added after deployment are lost (documents keep their home
   store).

## Decisions approved on 2026-11-28

- At startup, documents with no home store receive the configured default home store; the membership trigger adds their membership. Log the affected count. An absent, ambiguous or inactive default fails the backfill without assigning documents elsewhere.
- Reviewer cross-document searches use the document memberships by default. Top-level `knowledge_stores = ["Research", "Manuals"]` in `doc-review.local.toml` overrides the scope by exact store name. Empty means default. Unknown, ambiguous or inactive configured stores fail the review. Similarity searches, name/category siblings, object-anchored peers and compliance retrieval all apply scope before bounded retrieval. Grouping steps are unchanged. Reviewer source-context and document-metadata tools enforce the same scope on cross-document reads. Existing stored reports are not regenerated.
- An object belongs to every store holding at least one `kb.artifact_objects.source_record_id` linked to its object ID. Object search uses the shared store/subject access resolver, filters before pagination, and returns the matched searched stores. Mention rows use their own source document. Global statistics, connectivity and graph-detail APIs retain their existing contracts.
- Agent `search_knowledge` accepts `knowledge_store_ids` (string IDs or exact names) and `subjects` arrays, optionally alongside legacy `knowledge_store_id`. Resolve the union once and rank once. Explicit forbidden stores fail; subjects skip stores outside the run capability or current grants. Returned evidence retains one authorized store ID for subsequent citation and read calls. Other knowledge tools retain one store per call. The granted-store prompt lists each store subject.

## Verification and development integration

The 16 storeless documents in the running development database were assigned its configured default store on 2026-11-28; zero remain. Both knowledge-store migrations are now applied. Startup filled access roles; checks returned zero missing home memberships and zero unset role lists.

The knowledge-store line was rebased onto committed provider administration and integrated into the default workspace, retaining unrelated pending edits. The API and document workers were rebuilt and restarted with user approval. The copy workspace and database remain available for regression tests.

Authenticated browser checks verified upload into two stores, duplicate joining, membership edits, home-store protection, subjects, access roles, denied access, subject expansion, metric requests and the Search Lab. The final UI fixes keep the home store in a draft, add the lab selectors and result-store labels, and preserve navigation controls while re-fetching evidence under current authentication. Browser snapshots never store evidence. Comma-only subjects cannot trigger the default-store transition.

Chip Picker and the shared role check are registered; Artifact Search is version 2.0.0. The module catalogue is in sync. Release items 120 and 121 are recorded. Go build/vet, focused scope tests, the frontend build and full frontend check passed. Broader Go test failures are documented in the private hand-off rather than treated as new scope failures. Production rollout and OpenSpec archive are separate actions.
