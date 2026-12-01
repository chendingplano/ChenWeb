## ADDED Requirements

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

### Requirement: Cost comes from the assistant, else from a configured price
When an assistant reports a cost greater than zero for a turn, the system SHALL record that cost. When it reports none, the system SHALL work the cost out from the turn's tokens and a price for the assistant and model in configuration (dollars per million input, cached-input and output tokens), and SHALL record the cost source as priced. Prices SHALL be read from configuration and SHALL NOT be written in code.

#### Scenario: A Codex turn with a configured price
- **WHEN** a Codex turn ends with 1,000,000 input and 100,000 output tokens, no reported cost, and the model's price is $2 per million input and $8 per million output
- **THEN** the recorded cost is $2.80 and the cost source is priced

#### Scenario: A turn whose model has no price
- **WHEN** a turn ends with tokens, no reported cost and no configured price for its model
- **THEN** it is recorded with cost $0, cost source unpriced, and a warning naming the model is logged once

#### Scenario: Missing prices never block
- **WHEN** a turn would run for a model that has no configured price
- **THEN** the turn is not refused for that reason

### Requirement: Spending can be summed over a rolling window
The system SHALL be able to total a user's recorded cost over the last 5 hours and the last 7 days, separately for turns on the system account and turns on the user's own accounts, and to count the unpriced turns in the same window.

#### Scenario: Window edges
- **WHEN** a user's turns cost $1 six hours ago, $2 four hours ago and $3 one hour ago on the system account
- **THEN** the 5-hour system total is $5 and the weekly system total is $6
