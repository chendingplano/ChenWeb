## 1. Test database

- [x] 1.1 Copy the development database `miner` into a separate database for this workspace, and point this workspace's commands at it (never migrate `miner` from here)

## 2. Migration

- [x] 2.1 Write the goose migration: rename table, store columns, `ks_store_id` columns and their foreign keys and indexes; drop `kb.inputs.ks_desc`; create the compatibility view `kb.knowledge_store`; Down reverses all of it
- [x] 2.2 Dry-run Up and Down inside a rolled-back transaction, then apply Up to the copy database

## 3. Server

- [x] 3.1 Stores, default store and the store-table resolver (`kbhandler`)
- [x] 3.2 Upload, pending-file claims and ZIP children (`kbhandler`, `cmd/doc-service`): write `home_knowledge_store_id`, stop writing the description copy, accept `knowledge_store_id`
- [x] 3.3 Inputs list, metrics, provisions, ontology analysis, document facets, pipeline bindings and processing DAG handlers (`kbhandler`)
- [x] 3.4 Search filter, agent search and agent grants (`searchengine`, `kbhandler`, `agentservicehandler`)
- [x] 3.5 Processing and ontology code (`doc-processing`, `ontology/profiles`), CDM and benchmark adapters (`cdm`, `cdmhandler`, `doc-benchmark`), configuration comments (`cmd/config`)
- [x] 3.6 Document sync: field names and bundle contract version (`docsync`)
- [x] 3.7 Update Go tests for the new names; `go build`, `go vet` and `go test` for the changed packages pass, apart from tests that fail the same way on the parent revision (model configuration, product and provision processors, the metrics guard, related metrics) and one topics test that fails only intermittently

## 4. Web

- [x] 4.1 Update `kbService.ts` types and requests, and every view that reads store or document store fields
- [x] 4.2 Remove the store-description field from the upload form
- [x] 4.3 `bun run check`: no errors in changed files (23 existing errors in other files), i18n and component-ID checks pass; the affected `bun test` file passes

## 5. Checks and documentation

- [x] 5.1 Grep check: old names appear only in migrations, the view and change documents
- [x] 5.2 Check the handlers against the copy database: list, create, edit and delete a store; upload a file; list inputs by store (live test `TestKnowledgeStoreLiveNames`, run with `KNOWLEDGE_STORE_LIVE_DSN`; a full server was not started because its background workers would act on the copy database)
- [x] 5.3 Add the naming rule to ChenWeb `CLAUDE.md`
- [ ] 5.4 Record a release item (`improvement`) (after the merge, so the notes do not list unmerged work)
