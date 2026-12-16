# knowledge-store-search-scope Specification

## Purpose
TBD - created by archiving change knowledge-store-membership. Update Purpose after archive.
## Requirements
### Requirement: Search requests name stores or subjects
Every knowledge-base search route over document pieces SHALL accept `knowledge_store_ids` and
`subjects`, each a comma-separated list or a repeated parameter. This covers all artifacts, each
artifact type, metrics and object search. The server SHALL resolve them to a list of stores:

1. every store whose subject matches a requested subject is added to the requested store IDs, once;
2. a requested subject that no store has refuses the request, naming the subject;
3. a requested store ID that does not exist, is not active, or that the user may not use refuses
   the request, naming the store;
4. a store reached only through a subject that is not active or that the user may not use is
   skipped;
5. if no store remains, the request is refused.

The search SHALL return only pieces whose document is a member of at least one resolved store.

#### Scenario: Store and subject together
- **WHEN** a request names store 3 and subject "food safety", and stores 3 and 8 have that subject
- **THEN** the search covers stores 3 and 8, each once

#### Scenario: Unknown subject
- **WHEN** a request names subject "fod safety" and no store has it
- **THEN** the request is refused and the message names "fod safety"

#### Scenario: Subject reaches a store the user may not use
- **WHEN** subject "food safety" covers stores 3 and 8, and the user may use only store 3
- **THEN** the search covers store 3 only

### Requirement: Transition for requests without stores
A search request that names neither stores nor subjects SHALL search the store named by
`[frontend].default_knowledge_store`, if it resolves to exactly one store the user may use, and SHALL
log a warning with the route and the requesting page. Otherwise it SHALL be refused.

#### Scenario: Old caller without stores
- **WHEN** a request without stores or subjects arrives and the default store resolves and is allowed
- **THEN** the search covers the default store, and a warning names the route

### Requirement: Results carry their stores
Each search result SHALL carry `knowledge_store_ids`: the resolved stores its document belongs to.

#### Scenario: Document in two searched stores
- **WHEN** a result's document is a member of stores 3 and 8, and the search covered 3, 8 and 12
- **THEN** the result carries `knowledge_store_ids` 3 and 8

### Requirement: Exact meaning search for small selections
The meaning search SHALL compare the query with each selected piece directly, instead of walking
the meaning index, when the named stores' documents hold at most `SEARCH_EXACT_VECTOR_MAX_ROWS`
pieces with a meaning entry (default 20,000), so such a search cannot come back short.

#### Scenario: Small store in a large index
- **WHEN** a search names one store holding 500 pieces with a meaning entry, and asks for 200 candidates
- **THEN** the meaning search returns the 200 closest of those 500 pieces

### Requirement: Warning when the meaning index comes back short
The server SHALL log a warning with the stores, the number requested and the number returned when
the meaning index returns fewer candidates than requested for a store-scoped search that did not use
exact search.

#### Scenario: Narrow search in a large index
- **WHEN** the meaning index returns 120 of 200 requested candidates for stores holding 50,000 pieces
- **THEN** a warning is logged with the stores, 200 and 120

### Requirement: Reviewer search scope
Cross-document reviewer retrieval SHALL use active stores containing the reviewed document unless top-level `knowledge_stores` in `doc-review.local.toml` lists exact store names. A nonempty override SHALL resolve every name to exactly one active store or fail. An empty resolved scope SHALL fail rather than search globally. Scope SHALL cover similarity searches, name and category siblings, object peers (including comparable-object selection before its limit), and compliance searches including cited-document searches. Cross-document source-context and document-metadata tool reads SHALL enforce the same scope. Existing reports SHALL remain unchanged.

#### Scenario: Default review scope
- **WHEN** document 41 belongs to stores 3 and 8 and no override is configured
- **THEN** the reviewer searches only documents belonging to store 3 or 8

#### Scenario: Configured reviewer stores
- **WHEN** `knowledge_stores = ["Manuals"]` is configured and Manuals is active
- **THEN** every cross-document reviewer retrieval searches Manuals instead of the reviewed document stores

#### Scenario: Invalid configured reviewer store
- **WHEN** any configured store name is absent, ambiguous or inactive
- **THEN** retrieval fails without a global fallback

### Requirement: Object stores follow source documents
A canonical object SHALL be searchable in every store holding at least one source document of an artifact-object mention linked to its object ID. A mention row SHALL follow its own source document. Object search SHALL apply the shared store/subject resolver and filter before pagination and record-ID lookup. Results SHALL carry the intersecting searched `knowledge_store_ids`.

#### Scenario: Object described in two stores
- **WHEN** object P has mentions sourced from documents in stores 3 and 8
- **THEN** searching either store finds P once, searching both finds P once with both store IDs, and searching an unrelated store does not find P

### Requirement: Agent search combines stores and subjects
`search_knowledge` SHALL accept `knowledge_store_ids` as a list of string IDs or exact names, and `subjects` as a list of subjects. Legacy `knowledge_store_id` SHALL remain accepted and join the union when supplied. Unknown or ambiguous explicit selectors SHALL fail. Explicit forbidden stores SHALL fail. Subjects SHALL skip stores outside the run capability or current authorization, and unknown subjects SHALL fail. Search SHALL rank once across the resolved union, preserving profile, role and grant restrictions. A gateway SHALL add the default store only when no explicit store or subject selection is present. The granted-store prompt SHALL list the subject of each available store. Other knowledge tools SHALL continue requiring a single store.

#### Scenario: Agent combines name and subject
- **WHEN** an agent selects Research and subject Safety and is authorized for stores 3 and 8
- **THEN** it searches their deduplicated union in one call, without silently adding the default store

#### Scenario: Grant expires during subject expansion
- **WHEN** Safety includes stores 3 and 8, and store 8's grant has expired since capability issuance
- **THEN** the subject search covers store 3 and skips store 8

