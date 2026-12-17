# assistant-accounts Specification

## Purpose
Each user chooses, per assistant (Claude Code, Codex, Google Gemini), whether sessions use the system's pay-as-you-go account (default) or their own subscription or API key; credentials are stored encrypted and never shown back, and an own account never falls back to the system account. Created by archiving change assistant-accounts (2026-12-01).
## Requirements
### Requirement: Account mode per user and assistant
For each assistant, a user SHALL be able to choose **Use system account** or **Use own account** in the Chat Settings tab. A user with no choice for an assistant SHALL be on **Use system account**. The list of assistants that have a choice SHALL be configuration, so that a new assistant can be added without changing the rules.

#### Scenario: No choice made
- **WHEN** a new user starts a Claude Code session
- **THEN** the session uses the system account

#### Scenario: Different modes
- **WHEN** a user chooses own account for Codex and system account for Claude Code
- **THEN** Codex sessions use the user's own account and Claude Code sessions the system account

### Requirement: The system account is a pay-as-you-go API key
The system account SHALL use only a pay-as-you-go plan's API key from the provider table or, for Gemini, the gateway's `GEMINI_SYSTEM_API_KEY`. It SHALL NOT use a subscription, whether in the table or signed in on the server machine.

#### Scenario: System account with a key
- **WHEN** the provider table has a pay-as-you-go key for Codex and the user is on the system account
- **THEN** the turn uses that key

#### Scenario: System account without a key
- **WHEN** no pay-as-you-go key exists for the assistant
- **THEN** the turn is refused with a message that the system account has no API key, and nothing is sent to the model

### Requirement: Own account order
For a user on their own account, the turn SHALL use their subscription if they have set one, otherwise their API key, otherwise be refused with a message naming what is missing. The user's account SHALL NOT fall back to the system account.

#### Scenario: Subscription and key both set
- **WHEN** a user has set both
- **THEN** the turn uses the subscription

#### Scenario: Nothing set
- **WHEN** a user on own account has set neither
- **THEN** the turn is refused and the message tells them to add a subscription or API key in Settings

#### Scenario: Google Gemini personal subscription
- **WHEN** a user chooses their own Gemini account and completes Google sign-in through Antigravity CLI
- **THEN** the gateway lists the Gemini models available to that Google account and runs subscription turns in that user's CLI home
- **AND** a failed sign-in, expired session or exhausted quota never triggers an API-key retry
- **AND** removing the sign-in lets the user select their saved personal API key again

#### Scenario: Google saves credentials before the completion response fails
- **WHEN** a Gemini code submission fails after the CLI saved the Google account
- **THEN** Chat checks the saved sign-in, shows the connected account and refreshes models without resubmitting the code
- **AND** a failed verification clears the submitted code and shows a retry message in the Gemini card

### Requirement: Credentials are private
A user's subscription and API key SHALL be stored encrypted, SHALL be changeable and removable by that user only, and SHALL never be returned by any endpoint or written to any log. Endpoints SHALL show only whether one is set and its last four characters. System administrators SHALL NOT be able to read them.

#### Scenario: Reading back
- **WHEN** a user opens Settings after saving an API key
- **THEN** the page shows that a key is set and its last four characters, not the key

### Requirement: A session keeps one account
The account SHALL be fixed when a session starts and given to that session's assistant alone. One user's account SHALL NOT be used by another user's session. When a user changes the mode or credentials for an assistant, their running sessions for that assistant SHALL be restarted.

#### Scenario: Two users
- **WHEN** users A and B run Codex at the same time on their own accounts
- **THEN** each session uses its own user's account

#### Scenario: Credential removed
- **WHEN** a user removes their subscription while a session runs
- **THEN** that session restarts and the next turn follows the order above
