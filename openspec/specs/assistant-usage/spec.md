# assistant-usage Specification

## Purpose
A subscription's 5-hour and weekly usage is shown next to the harness label in Chat, read from the assistants themselves, and a reached limit stops the turn with the reset time without switching accounts. Created by archiving change assistant-accounts (2026-12-01).
## Requirements
### Requirement: Usage of a subscription is shown
For a session on a subscription, the Chat page SHALL show the subscription's usage for each window the assistant reports (for example 5 hours and weekly), as a percentage with the reset time, and the time of the reading. For Claude Code and Codex the figures SHALL come from the assistants themselves. When no reading is available, the meter SHALL be hidden rather than show a guess.

#### Scenario: Meter for Claude Code
- **WHEN** a user on their Claude subscription finishes a turn
- **THEN** the Chat page shows the 5-hour and weekly percentages with their reset times

#### Scenario: Meter before the first turn
- **WHEN** the assistant can report usage without a turn
- **THEN** the meter shows when Settings or Chat opens

#### Scenario: API key accounts
- **WHEN** the account in use is an API key
- **THEN** no usage meter is shown, only that a key is in use and its last four characters

### Requirement: Warn and abort at the limit
When the account in use is at its usage limit, SemOS SHALL stop the turn, tell the user which limit was reached and when it resets, and SHALL NOT switch to another subscription, key or account. A turn already running when the limit is hit SHALL end with the same message. A stale reading SHALL NOT block a turn.

#### Scenario: Limit reached
- **WHEN** a Claude Code turn is refused because the 5-hour limit is reached
- **THEN** the user sees that the 5-hour limit is reached and its reset time, and no other account is tried

#### Scenario: Warning only
- **WHEN** usage is near the limit but allowed
- **THEN** the meter shows a warning and the turn runs

### Requirement: Usage readings are per account
A usage reading SHALL belong to the account it was read from. A user SHALL see only the usage of the accounts their own sessions use.

#### Scenario: Another user's account
- **WHEN** user A asks for usage
- **THEN** the answer never contains user B's figures
