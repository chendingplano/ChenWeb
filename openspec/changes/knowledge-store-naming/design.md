## Context

The knowledge store table was created as `kb.knowledge_store` with `ks_`-prefixed fields, and
later tables referenced it as `ks_store_id` or `knowledge_store_id`. Uploads copy the store
description onto each document (`kb.inputs.ks_desc`). The code also accepts a plural table
name `kb.knowledge_stores` that never existed. The follow-up change `knowledge-store-membership`
adds a store list per document, store subjects and access roles, and touches most of this
code. Devdoc `2026112701-devdoc-knowledge-stores` (section "Names") records the agreed rule.

## Goals / Non-Goals

**Goals:**
- One name per thing, the same in the database, the API, Go, TypeScript and the screens.
- A rename that keeps data in place (no copies) and can be rolled back.
- A safety net for queries the rename misses.

**Non-Goals:**
- Any behavior change. Every request answers as before, under the new names.
- Renaming `tenant_id` on stores; its meaning belongs to the store-management topic.
- Renaming benchmark configuration (`public.doc_benchmark_admin_config.store_id`).
- Renaming generated constraint names of the store table (cosmetic only).

## Decisions

**The naming rule** (added to ChenWeb `CLAUDE.md`): plural table names; a field does not repeat
its table's name; a reference is `<referenced table, singular>_id`, with a role word in front
when needed; a database keyword gets the singular table name in front (`store_type`); one name
across database, API, code and screens; role lists are `access_role`.

**Renames in place, one migration.** `ALTER TABLE ... RENAME` keeps data, foreign keys and
grants; constraints that point at the table follow it. Foreign keys and indexes whose names
contain `ks_store_id` are renamed so `\d` output stays truthful.

| Before | After |
|---|---|
| `kb.knowledge_store` | `kb.knowledge_stores` |
| `ks_type`, `ks_name`, `ks_desc`, `ks_sync_mode`, `ks_sources` | `store_type`, `name`, `description`, `sync_mode`, `sources` |
| `kb.inputs.ks_store_id` | `kb.inputs.home_knowledge_store_id` |
| `kb.pipeline_bindings.ks_store_id`, `kb.doc_facets.ks_store_id` | `knowledge_store_id` |
| `kb.inputs.ks_desc` | dropped |

`home_knowledge_store_id` is chosen now, not `knowledge_store_id`, because the next change keeps
this column as the store that decides processing while a separate table lists every store of a
document. Naming it once avoids a second rename.

**Compatibility view.** `kb.knowledge_store` becomes a view over `kb.knowledge_stores` with the
old column names. It is auto-updatable (one table, plain columns), so old reads and writes keep
working. Application code stops using it; the store-table resolver that preferred the singular
name is removed, because it would pick the view. The view is dropped one release after this
change reaches production, by a separate migration; the devdoc lists it as follow-up work. Alternative rejected: no view. A missed raw query would then fail
in production instead of in a log review.

**Drop the copied description.** Readers that showed `kb.inputs.ks_desc` drop the field: no page
displays it from the document record. Uploads, pending-file claims, ZIP children and the
document sync stop writing it. Alternative rejected: keep and refresh it on store edits. A copy
that must be kept in step is the problem being removed.

**API and frontend change together.** The web app ships in the same binary as the API, so there
is no old client to keep working. JSON fields and query parameters change in the same commit as
the TypeScript that uses them.

**Document sync.** Field names in `server/api/docsync` follow the rename and
`bundleContractVersion` is bumped. A bundle from the other release is then refused by the
existing version check instead of being imported with wrong field names.

## Reused modules

None used or extended. The catalogue has no schema or naming helper; goose migrations are the
required path for schema changes.

## Risks / Trade-offs

- [A raw SQL string still uses an old name] → the view covers the store table; column renames on
  `kb.inputs`, `kb.pipeline_bindings` and `kb.doc_facets` fail loudly. A grep check over `server/`,
  `python/` and `web/src/` must find old names only in migrations, the view and this change's docs.
- [The shared development database `miner` serves another session's running dev server with the
  old code] → do not migrate `miner` from this workspace. Test against a copy of it; migrate
  `miner` only when this change is merged and the other session's server runs the new code.
- [Another session has uncommitted Import Inputs work using the old list parameter] → resolve
  when merging; the TypeScript compiler flags the old parameter name.
- [Production and development run different releases] → the document sync refuses to run until
  both run this release.

## Migration Plan

1. The migration runs at server start, as all goose migrations do.
2. Rollback: goose down renames everything back and re-adds an empty `kb.inputs.ks_desc`
   (the dropped copies are not restored; uploads refill nothing, since no reader needs it).
3. Production: deploy normally; the view keeps any missed query working for one release.

## Open Questions

None.
