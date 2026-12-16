# knowledge-store-naming Specification

## Purpose
TBD - created by archiving change knowledge-store-naming. Update Purpose after archive.
## Requirements
### Requirement: Knowledge store table and field names
The knowledge store table SHALL be `kb.knowledge_stores`, with the fields `id`, `tenant_id`,
`store_type`, `name`, `description`, `sync_mode`, `sources`, `status`, `notes`, `error_msg`,
`public_info`, `private_info`, `create_time` and `modify_time`. The store
API (list, create, update, delete, default store) SHALL use the same field names in JSON.

#### Scenario: Store listed through the API
- **WHEN** a client lists knowledge stores
- **THEN** each record carries `name` and `description`, and no field starting with `ks_`

#### Scenario: Store created with new field names
- **WHEN** a client creates a store with `name` "Food safety" and `description` "National standards"
- **THEN** the row in `kb.knowledge_stores` holds those values in `name` and `description`

### Requirement: Store references are named after the store table
A field that references a knowledge store SHALL be named `knowledge_store_id`, except the
document's own store, which SHALL be `kb.inputs.home_knowledge_store_id`. This applies to
`kb.pipeline_bindings`, `kb.doc_facets`, and to every API request, query parameter and
response field that carries a store reference.

#### Scenario: Inputs filtered by store
- **WHEN** a client lists inputs with query parameter `knowledge_store_id=3`
- **THEN** only inputs whose `home_knowledge_store_id` is 3 are returned

#### Scenario: Upload names its store
- **WHEN** a client uploads files with form field `knowledge_store_id=3`
- **THEN** each created input has `home_knowledge_store_id` 3

### Requirement: No copied store description on documents
`kb.inputs` SHALL NOT hold a copy of the store description. Any response that shows a
document's store description SHALL read it from `kb.knowledge_stores`.

#### Scenario: Store description changes after upload
- **WHEN** a store's description changes after documents were uploaded into it
- **THEN** every place that shows those documents' store description shows the new text

### Requirement: Compatibility view for one release
For one release, a view `kb.knowledge_store` SHALL present `kb.knowledge_stores` with the old
column names (`ks_type`, `ks_name`, `ks_desc`, `ks_sync_mode`, `ks_sources`), so a query
missed by the rename keeps working. Application code SHALL NOT use the view.

#### Scenario: Old query still answers
- **WHEN** a query reads `ks_name` from `kb.knowledge_store`
- **THEN** it returns the store names from `kb.knowledge_stores`

### Requirement: Document sync refuses mismatched releases
The production-to-development document sync SHALL use the new field names and SHALL bump its
bundle contract version, so a bundle from a release with the old names is refused rather than
imported.

#### Scenario: Old bundle offered to new importer
- **WHEN** a sync bundle built with the previous contract version is imported
- **THEN** the import is refused with a contract-version mismatch, and nothing is written

