# ontology-class-contracts Specification

## Purpose
TBD - created by archiving change canonical-metric-class-foundations. Update Purpose after archive.
## Requirements
### Requirement: Class contracts are append-only and capability-specific
The system SHALL store class-contract revisions append-only and SHALL record each enabled validation or comparison capability with its named validator, version, result, and evidence.

#### Scenario: Identity-only class has no unsupported capability
- **WHEN** a class has no passing validator for a capability
- **THEN** the class MAY receive instances but SHALL not advertise or execute that capability

### Requirement: Contract revision does not arise from raw observation union
The system SHALL create authoritative contract revisions only through a governed synthesis decision, not by copying every observed attribute or value form.

#### Scenario: Malformed observed value does not broaden a numeric contract
- **WHEN** an observed instance contains a raw string incompatible with a numeric contract
- **THEN** the observation remains preserved with its state and the numeric contract remains unchanged

### Requirement: Every resolved class term is anchored to a stable contract header
Whenever the metric class-resolution path selects or creates a class term — whether newly synthesized, matched by signature, or reused from an existing term created before this requirement existed — the system SHALL ensure that term has a `kb.ontology_term_headers` row and at least one contract revision, without appending a duplicate identity-only revision on repeated resolution of the same class.

#### Scenario: First resolution of a new class creates its header and identity-only revision
- **WHEN** a metric class term is resolved for the first time
- **THEN** the system SHALL create its `kb.ontology_term_headers` row and one `identity_only`
  contract revision

#### Scenario: Repeated resolution of the same class is idempotent
- **WHEN** a metric class term that already has a contract header is resolved again
- **THEN** the system SHALL NOT append another identity-only contract revision

#### Scenario: A pre-existing class term without a header is backfilled on next resolution
- **WHEN** a metric class term created before this requirement existed is resolved again
- **THEN** the system SHALL create its missing `kb.ontology_term_headers` row and identity-only
  contract revision at that time

