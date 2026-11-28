## 1. Migration

- [x] 1.1 Goose migration: `kb.knowledge_store_inputs`, store columns `subject` and `access_role`, membership backfill from home stores and duplicate records, agent-grant foreign key moved to membership; Down reverses it
- [x] 1.2 Dry-run Up and Down in a rolled-back transaction, then apply to the copy database

## 2. Access and store fields

- [x] 2.1 Store access helpers in `kbhandler`: load stores, `RoleAllowed` check, interim administrator test
- [x] 2.2 Store API: `subject` and `access_role` on list/create/update, `accessible` per store, interim guard, configured roles for new stores
- [x] 2.3 Start-up backfill of unset access-role lists
- [x] 2.4 Tests for the access check, guard and backfill

## 3. Membership on upload

- [x] 3.1 Upload: `knowledge_store_ids`, access check, memberships for new documents, MD5 join with `joined` IDs in the response
- [x] 3.2 Pending-file claims: same rules
- [x] 3.3 ZIP children in `doc-service`: inherit the archive's stores, MD5 join per child
- [x] 3.4 `PUT /api/v1/kb/inputs/:id/stores`
- [x] 3.5 Inputs list filters by membership and returns `knowledge_store_ids`
- [x] 3.6 Document sync import writes the home membership (done by the home-membership trigger; no code change)
- [x] 3.7 Tests for upload, join, claim, ZIP child, store edit and list

## 4. Search scope

- [x] 4.1 Engine filter `KnowledgeStoreIDs` over membership (word and meaning lists); agent search uses it
- [x] 4.2 Store resolver (IDs, subjects, access, transition rule) and use in every knowledge-base search handler
- [x] 4.3 `knowledge_store_ids` on results
- [x] 4.4 Exact meaning search under `SEARCH_EXACT_VECTOR_MAX_ROWS`, warning on short index results
- [x] 4.5 Agent granted stores also require access roles
- [x] 4.6 Tests for resolver rules, filter, exact path, warning and agent roles

## 5. Web

- [x] 5.1 `ChipPicker` component with tests
- [x] 5.2 `kbService.ts`: store `subject`, `access_role`, `accessible`; upload and claim store lists; document stores update; list membership fields
- [x] 5.3 Upload and claim dialogs use the store picker, starting with the active store
- [x] 5.4 Import Inputs shows each document's stores and lets the user change them
- [x] 5.5 Knowledge Stores view edits subject and access roles (access roles for administrators only)
- [x] 5.6 Search lab and metric searches send stores and subjects, and show each result's stores
- [x] 5.7 English and Chinese messages; `bun run check`: no errors in changed files (23 existing errors elsewhere), i18n and component-ID checks pass; affected `bun test` files pass. Not exercised in a browser: a full server would start background workers against the copy database

## 6. Verification and documentation

- [x] 6.1 `go build`, `go vet`, `go test` for changed packages (only failures that also occur on the parent revision remain)
- [x] 6.2 Against the copy database: upload into two stores, repeat upload joins, search by store and subject, access refused for a role outside the list, home membership check query returns nothing (live tests `TestKnowledgeStoreLiveMembership`, `TestKnowledgeStoreLiveSearchScope`, `TestVectorListLiveStoreScope`)
- [ ] 6.3 Update the Artifact Search module row and doc; register `ChipPicker` and the role check with `create-reusable-module`; run the catalogue check (after the merge: catalogue rows point at files under `ChenWeb/`)
- [x] 6.4 Update devdoc `2026112701-devdoc-knowledge-stores` to describe built behavior
- [ ] 6.5 Record a release item (`new feature`) (after the merge, so the notes do not list unmerged work)

## 7. Approved continuation (2026-11-28)

- [x] 7.1 Assign the 16 storeless development documents to the default store; add startup backfill and focused tests
- [x] 7.2 Scope reviewer similarity, deterministic sibling/object retrieval and compliance searches; add top-level `knowledge_stores` override and tests
- [x] 7.3 Scope object search by source-document memberships, before pagination; return searched store memberships; live two-store object test
- [x] 7.4 Agent multi-store/name/subject union, current grant checks during expansion, subject context, Pi gateway schema and tests
- [x] 7.5 Rebase onto committed provider work; update specs and devdoc
- [x] 7.6 Prepare main’s Import Inputs edits in the isolated workspace, adapted to `knowledgeStoreId`; keep default workspace originals untouched
- [ ] 7.7 Activate reconciled code in the default workspace, coordinate schema migration/server restart, browser checks, catalogue and release items
