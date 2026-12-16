# metric-value-notation Specification

## Purpose
TBD - created by archiving change extract-metrics-conditions. Update Purpose after archive.
## Requirements
### Requirement: Symmetric tolerances are upper bounds

The system SHALL store a row whose `metric_value` is exactly `±x` as `upper_bound` when, after
range-type canonicalisation, its `value_range_type` is `exact` or `range`. The value keeps
its ± sign. A numeric row of the form `a±b` SHALL be `range`, retaining that value and deriving
endpoints `a-b` and `a+b` if its original comparator was `exact`, `lower_bound` or `upper_bound`.
Asymmetric tolerances SHALL NOT be changed.

#### Scenario: Tolerance stored as exact
- **WHEN** a row has `metric_value` `±2` and `value_range_type` `exact`
- **THEN** the row is stored with `metric_value` `±2` and `value_range_type` `upper_bound`

#### Scenario: Interval with tolerance is unchanged
- **WHEN** a row has `metric_value` `20±5` and `value_range_type` `range`
- **THEN** `value_range_type` stays `range`, and `value_min` 15 / `value_max` 25 are filled

#### Scenario: Centre with tolerance misclassified as an upper bound
- **WHEN** a row has `metric_value` `65±5` and `value_range_type` `upper_bound`
- **THEN** it becomes `range` with endpoints 60 and 70

#### Scenario: Non-range endpoints
- **WHEN** a numeric row has a comparator other than `range`
- **THEN** its `value_min` and `value_max` are NULL, even if the model supplied them

### Requirement: metric_value holds no unit or comparator

A copy of the row's own `metric_unit` written next to a number inside `metric_value` SHALL be
removed when the remaining value still parses, and a single leading comparator SHALL be removed
from a single-number value. A strict comparator (> or <) SHALL add the tag `strict_bound`.

#### Scenario: Unit repeated in a range
- **WHEN** a row has `metric_value` `5 s~25 s` and `metric_unit` `s`
- **THEN** it is stored as `5~25`

#### Scenario: Composite unit is not stripped partially
- **WHEN** a row has `metric_value` `120次/min` and `metric_unit` `次`
- **THEN** `metric_value` is unchanged

#### Scenario: Leading comparator
- **WHEN** a row has `metric_value` `≥500` and `value_range_type` `lower_bound`
- **THEN** it is stored as `500`

### Requirement: Range endpoints are derived when missing

A `range` row without both `value_min` and `value_max` SHALL get them from a `metric_value` that is
a plain interval (`a~b`, `a～b`, `a-b`) or `a±b`. Other values SHALL leave the endpoints NULL.

#### Scenario: Plain interval
- **WHEN** a `range` row has `metric_value` `100~9999` and no endpoints
- **THEN** `value_min` is 100 and `value_max` is 9999

### Requirement: Rows holding several values are reported
The system SHALL review unclassified combined Pass 2 values once against original candidate evidence. The response SHALL explicitly decide split, keep or unresolved with a reason per affected candidate. Split replacements SHALL contain distinct independently interpretable assertions, preserving source evidence and every original numeric token with sign and multiplicity. Keep SHALL retain one complete supported structured value for the candidate. Errored, missing, ambiguous or invalid decisions SHALL retain original rows as unresolved. Original non-combined siblings SHALL be preserved. Valid non-scalar structures SHALL NOT trigger a retry or multi-value warning merely for containing several numbers. Remaining unresolved combinations SHALL be reported.

#### Scenario: Merged cell values
- **WHEN** a row has 男300 mm、女250 mm
- **AND** review cannot return a valid explicit split
- **THEN** the original row SHALL remain unresolved and be reported

#### Scenario: Percentage positions and a point count
- **WHEN** a row holds 20%、80%及中间区段任意2~3个
- **AND** review identifies separate position and count properties
- **THEN** the position collection and count range SHALL preserve all values and source evidence

#### Scenario: Keep is successful
- **WHEN** review returns keep with one alternatives structure for 10、20、30
- **THEN** that row SHALL be accepted without requiring two replacements

