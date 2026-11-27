## Why

Knowledge store tables and fields are named in several inconsistent ways: a singular table
name among plural ones (`kb.knowledge_store`), a `ks_` prefix on some store fields but not
others, two names for the same reference (`ks_store_id` and `knowledge_store_id`), and a
copy of the store description on every document (`kb.inputs.ks_desc`) that goes stale. The
`knowledge-store-membership` change rewrites most store code; renaming first means that
change is written once, against final names. Design background: devdoc
`2026112701-devdoc-knowledge-stores` (section "Names").

## What Changes

- **BREAKING (database):** rename table `kb.knowledge_store` to `kb.knowledge_stores`, and its
  columns `ks_type`, `ks_name`, `ks_desc`, `ks_sync_mode`, `ks_sources` to `store_type`,
  `name`, `description`, `sync_mode`, `sources`. A compatibility view `kb.knowledge_store`
  with the old column names stays for one release.
- **BREAKING (database):** rename `ks_store_id` to `home_knowledge_store_id` in `kb.inputs`,
  and to `knowledge_store_id` in `kb.pipeline_bindings` and `kb.doc_facets`, with their
  constraints and indexes.
- **BREAKING (database):** drop the copied store description `kb.inputs.ks_desc`; readers get
  the description from the store.
- **BREAKING (API):** store records use `name`, `description`, `store_type`, `sync_mode`,
  `sources`. Document records use `home_knowledge_store_id`; list filters, uploads, pending-file
  claims, pipeline bindings and document facets use `knowledge_store_id`. The upload form no
  longer sends `ks_desc`.
- Production-to-development document sync: field names follow the rename and the bundle
  contract version is bumped, so mismatched releases refuse to sync instead of mixing names.
- Adopt a written naming rule for ChenWeb tables and fields (ChenWeb `CLAUDE.md`).

## Capabilities

### New Capabilities
- `knowledge-store-naming`: names of knowledge store tables, fields and API fields, the
  naming rule they follow, and the one-release compatibility view.

### Modified Capabilities
(none — no existing spec states these names as requirements)

## Impact

- **Database:** one goose migration in `project_migrations/` (renames, view, drop column).
  Down migration restores the old names and the empty `ks_desc` column.
- **Server:** `server/api/kbhandler/` (stores, default store, upload, pending files, inputs
  list, metrics, pipeline bindings, document facets, provisions, ontology analysis, search),
  `server/api/searchengine/`, `server/api/agentservicehandler/`, `server/api/doc-processing/`,
  `server/api/ontology/profiles/`, `server/api/cdm/`, `server/api/cdmhandler/`,
  `server/api/doc-benchmark/`, `server/api/docsync/`, `server/cmd/doc-service/`,
  `server/cmd/config/`. About 35 Go files plus tests.
- **Web:** `web/src/lib/services/kbService.ts` and the views that show or edit stores or the
  document's store (Knowledge Stores, Import Inputs, CDM, metrics, provisions, agent admin).
- **Not touched:** `public.doc_benchmark_admin_config.store_id` (benchmark configuration),
  `kb.agentic_knowledge_grants.knowledge_store_id` and
  `kb.ontology_review_scopes.knowledge_store_id` (already follow the rule).
- **Reused modules:** none. Searched the catalogue for naming or schema-migration helpers;
  nothing fits. Schema changes use goose as required.
- **IDs:** no new IDs.
