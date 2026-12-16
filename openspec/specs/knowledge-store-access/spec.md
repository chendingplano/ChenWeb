# knowledge-store-access Specification

## Purpose
TBD - created by archiving change knowledge-store-membership. Update Purpose after archive.
## Requirements
### Requirement: Store subject
A store SHALL have at most one `subject`, a short text. Subjects SHALL be compared after trimming
and ignoring letter case. Several stores MAY share a subject.

#### Scenario: Subject saved trimmed
- **WHEN** a store is saved with subject "  Food Safety "
- **THEN** its subject is "Food Safety" and it matches a search for subject "food safety"

### Requirement: Store access roles
A store SHALL have an `access_role` list of role keys. A user MAY use a store (search it, upload
into it, add documents to it or remove documents from it) only when the store is active and the
user holds at least one role in the list that is also listed in `[system].access_roles`. An empty
list SHALL allow no one. The check SHALL be the one menus and document groups use.

#### Scenario: Role matches
- **WHEN** store 8 has access roles `admin` and `k_engineer`, and a user holds `k_engineer`
- **THEN** the user may use store 8

#### Scenario: Empty list
- **WHEN** store 8 has an empty access-role list
- **THEN** no user may use store 8

#### Scenario: Role not configured
- **WHEN** store 8 lists only `auditor`, which `[system].access_roles` does not list, and a user holds `auditor`
- **THEN** the user may not use store 8

### Requirement: Existing stores keep working
At server start, every store whose `access_role` has never been set SHALL get all roles listed in
`[system].access_roles`. A store created without `access_role` SHALL get the same list.

#### Scenario: First start after the migration
- **WHEN** the server starts and a store has no access-role list yet
- **THEN** the store's list becomes the configured roles, and users who could use it before still can

### Requirement: Only administrators change access roles
Creating a store with `access_role`, or changing a store's `access_role`, SHALL require a user who
is an administrator or owner, or holds the role `admin` or `root`. Other store fields keep their
current rules. A store list response SHALL say, for each store, whether the requesting user may
use it (`accessible`).

#### Scenario: Non-administrator changes access roles
- **WHEN** a user holding only `k_engineer` changes store 8's access roles
- **THEN** the request is refused and the store is unchanged

### Requirement: Agent runs need roles and grants
An agent run SHALL offer only stores that the user may use by access role and that the user holds an
active grant for within the agent profile's stores.

#### Scenario: Grant without role
- **WHEN** a user holds a grant for store 8 but none of store 8's access roles
- **THEN** the agent run does not offer store 8

