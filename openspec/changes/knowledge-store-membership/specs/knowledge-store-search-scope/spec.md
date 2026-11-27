## ADDED Requirements

### Requirement: Search requests name stores or subjects
Every knowledge-base search route over document pieces SHALL accept `knowledge_store_ids` and
`subjects`, each a comma-separated list or a repeated parameter. This covers all artifacts, each
artifact type and metrics, but not object search. The server SHALL resolve them to a list of stores:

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
