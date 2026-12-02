# assistant-spend-records Specification

## Purpose
Every finished Chat assistant turn is recorded per user and account with its tokens and its cost in dollars, worked out from the price defined for the assistant and model on the Price Management page, else from the cost the assistant reported, else recorded as unpriced. Created by archiving change assistant-spending-limits (2026-12-02).
## Requirements
### Requirement: Every finished assistant turn is recorded
The system SHALL record each Chat assistant turn that ends, whether it completed, was interrupted or failed. A record SHALL hold the user, the assistant, the model, the account mode (system or own), the credential kind (subscription or API key, for an own account), the session, the input, output, cache-read and cache-write token counts, the cost in dollars, how the cost was worked out (reported, priced or unpriced), the turn's status and the time it ended.

#### Scenario: A completed turn
- **WHEN** a user's Claude Code turn on the system account ends with a reported cost of $0.12 and 3,000 input tokens
- **THEN** a record exists for that user with account mode system, cost $0.12, cost source reported, and those tokens

#### Scenario: Re-attaching does not record again
- **WHEN** a browser re-attaches to a finished turn's event stream
- **THEN** no second record is made for that turn

#### Scenario: The browser leaves before the turn ends
- **WHEN** the browser disconnects while a turn is running and the turn later ends
- **THEN** the turn is still recorded

### Requirement: Cost comes from the price defined for the model, else from the assistant
When a price is defined for a turn's assistant and model on the Price Management page (dollars per million input, cached-input, cache-write and output tokens), the system SHALL work the cost out from the turn's tokens and that price and record the cost source as priced, whatever cost the assistant reported. When no price is defined and the assistant reported a cost greater than zero, the system SHALL record that cost as reported. Prices SHALL be read from the Price Management data, SHALL take effect within a minute of an edit without a restart, and SHALL NOT be written in code. For an assistant whose input token count includes its cached tokens (Codex), only the remaining input SHALL be charged at the input price.

#### Scenario: A Codex turn with a defined price
- **WHEN** a Codex turn ends with 1,000,000 input and 100,000 output tokens, no reported cost, and the model's price is $2 per million input and $8 per million output
- **THEN** the recorded cost is $2.80 and the cost source is priced

#### Scenario: A defined price beats a reported cost
- **WHEN** a Claude Code turn reports $0.50 and a price is defined for its model that makes the turn cost $0.40
- **THEN** the recorded cost is $0.40 and the cost source is priced

#### Scenario: No price defined, cost reported
- **WHEN** a Claude Code turn reports $0.12 and no price is defined for its model
- **THEN** the recorded cost is $0.12 and the cost source is reported

#### Scenario: An edited price applies without a restart
- **WHEN** an administrator changes a model's price on the Price Management page
- **THEN** turns that end more than a minute later are priced at the new price

#### Scenario: A turn whose model has no price
- **WHEN** a turn ends with tokens, no reported cost and no defined price for its model
- **THEN** it is recorded with cost $0, cost source unpriced, and a warning naming the model is logged once

#### Scenario: Missing prices never block
- **WHEN** a turn would run for a model that has no defined price
- **THEN** the turn is not refused for that reason

### Requirement: Spending can be summed over a rolling window
The system SHALL be able to total a user's recorded cost over the last 5 hours and the last 7 days, separately for turns on the system account and turns on the user's own accounts, and to count the unpriced turns in the same window.

#### Scenario: Window edges
- **WHEN** a user's turns cost $1 six hours ago, $2 four hours ago and $3 one hour ago on the system account
- **THEN** the 5-hour system total is $5 and the weekly system total is $6

### Requirement: A price definition can be tied to an assistant model
The Price Management page SHALL let an administrator make a price definition the price of one model of a Chat assistant (Claude Code or Codex) by choosing the assistant and then one of the models Chat lists for that assistant (the list its gateway reports; a third-party provider's models are not offered). A model already chosen on a saved price SHALL stay selectable even when it is no longer listed. There SHALL be at most one such definition for each assistant and model, compared without case. Such a definition SHALL be an LLM price in USD per million-tokens with no time span, and SHALL have an input item with a cache miss (the plain input price; a blank cache on an input item SHALL be stored as a miss) and an output item, which has no cache; an input item with a cache hit SHALL be the cached-input price and one with a cache write the cache-write price. The page SHALL offer an input item only the cache values miss, hit and write, and an output item none. A definition that breaks these rules SHALL be refused with a message that says which rule.

#### Scenario: Choosing an assistant
- **WHEN** an administrator chooses Codex and enters a model name on the Price Management page
- **THEN** the page offers input, cached-input, cache-write and output items in USD per million-tokens to fill in
- **AND** the Model box is a list of that assistant's models

#### Scenario: One price for each model
- **WHEN** an administrator saves a second definition for the same assistant and model, in another letter case
- **THEN** it is refused and the first stays

#### Scenario: Not dollars
- **WHEN** an assistant price has an item in another currency
- **THEN** it is refused
