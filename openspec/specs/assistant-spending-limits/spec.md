# assistant-spending-limits Specification

## Purpose
Rolling 5-hour and weekly dollar limits stop a Chat assistant turn before it starts: shared-key limits set by an administrator for turns on the system account, and own-account limits set by each user. A stopped turn says which limit, the amount used and when it can run again, and never switches accounts. Created by archiving change assistant-spending-limits (2026-12-02).
## Requirements
### Requirement: Shared-key limits are set by an administrator
An administrator SHALL be able to set a default 5-hour and weekly dollar limit for the shared key, and an override of either limit for a single user. Each limit SHALL be measured over a rolling window (the last 5 hours, the last 7 days) and SHALL count only the user's turns on the system account, across all assistants. A user SHALL NOT be able to change a shared-key limit. A user with no shared-key limit set, by default or override, SHALL have none.

#### Scenario: An override beats the default
- **WHEN** the default weekly limit is $20 and an administrator sets $50 for one user
- **THEN** that user's weekly shared-key limit is $50 and everyone else's is $20

#### Scenario: A user cannot raise their own shared-key limit
- **WHEN** a user who is not an administrator tries to change a shared-key limit
- **THEN** the change is refused and the limit stays as it was

#### Scenario: Own-account turns do not count
- **WHEN** a user's turns on their own Claude subscription cost $30 in the last 7 days and their shared-key limit is $20
- **THEN** the shared-key limit is not reached

### Requirement: Own-account limits are set by the user
Each user SHALL be able to set, in Chat Settings → Accounts, their own 5-hour and weekly dollar limits to any values, and to clear either. Own limits SHALL be measured over the same rolling windows and SHALL count only that user's turns on their own accounts (subscription or API key), across assistants. A user with no own limit SHALL have none. An administrator SHALL be able to see a user's own limits but SHALL NOT be able to change them. For a turn on a subscription, the dollar value counted is the notional pay-as-you-go value of the turn.

#### Scenario: A user caps their own use
- **WHEN** a user sets an own 5-hour limit of $2 and has spent $2.10 on their own accounts in the last 5 hours
- **THEN** their next turn on an own account is stopped

#### Scenario: The system account is not limited by own limits
- **WHEN** a user's own 5-hour limit is reached and they switch an assistant to the system account
- **THEN** a turn on the system account is checked against the shared-key limits only

### Requirement: A turn is stopped before it starts at a reached limit
Before a turn starts, the system SHALL check the limits that apply to the account the turn would use: shared-key limits for the system account, own limits for an own account. When any limit is reached, the system SHALL NOT start the turn, SHALL answer with a message that names which limit (shared key or own account; 5-hour or weekly), the amount used and the limit, and the time at which enough earlier spend has left the window for a turn to run again, and SHALL NOT use any other account. The message SHALL end with a message ID. A turn that has already started SHALL be allowed to finish, even if it passes a limit.

#### Scenario: Stopped with the time it can run again
- **WHEN** a user's shared-key 5-hour limit is $5, they have spent $4.80 in the last 5 hours, and a new turn's check finds the total at or above the limit
- **THEN** the turn does not start and the message gives the limit, the amount used and when the oldest spend ages out far enough

#### Scenario: No fallback
- **WHEN** a shared-key limit stops a turn and the user has their own account for that assistant
- **THEN** the turn is not run on the own account

#### Scenario: No limit set
- **WHEN** neither a default nor an override is set and the user has no own limit
- **THEN** no turn is stopped for spending

### Requirement: Users see their spending
Settings → Accounts SHALL show each user the spending of the last 5 hours and 7 days against the shared-key limits (read-only) and against their own limits (editable), shown separately, with a note when some turns are unpriced and a note that a subscription's dollar value is notional. The text SHALL be available in English and Chinese.

#### Scenario: Reading the screen
- **WHEN** a user with a $5 shared-key 5-hour limit and $1.25 spent opens Settings → Accounts
- **THEN** the screen shows $1.25 of $5.00 for the shared key in the last 5 hours and that the limit cannot be changed by the user

### Requirement: Administrators manage shared-key limits
A System Admin page SHALL list every user's spending (shared key and own accounts, 5-hour and weekly), their limits, and the number of unpriced turns, and SHALL let an administrator edit the shared-key default and each user's override. The page SHALL be available only to administrators, and each change SHALL be logged with who made it.

#### Scenario: An administrator raises one user's limit
- **WHEN** an administrator sets a user's weekly shared-key override to $50
- **THEN** the user's next turn is checked against $50 and the change is logged with the administrator's ID

#### Scenario: Not an administrator
- **WHEN** a user without the administrator role opens the page or calls its routes
- **THEN** they are refused
