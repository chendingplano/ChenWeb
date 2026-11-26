## ADDED Requirements

### Requirement: Provider administration page
ChenWeb SHALL provide an admin-only page with one tab per harness (Claude Code, Codex, DeepSeek Harness, Pi) that lists the harness's providers with their plans, key status, enabled state and models, and lets an administrator add, edit and remove providers, plans and models.

#### Scenario: Add a provider
- **WHEN** an administrator adds a provider with a plan and models on a harness tab and saves
- **THEN** the provider appears in that harness's provider list and, once enabled, its models appear in the Chat model picker for that harness

#### Scenario: Remove a model
- **WHEN** an administrator removes a model
- **THEN** it disappears from the harness's model list for new sessions and live sessions are not interrupted

#### Scenario: Non-administrator
- **WHEN** a user without the admin role requests any provider route
- **THEN** the request is refused

#### Scenario: Gateway unavailable
- **WHEN** a harness's gateway cannot be reached
- **THEN** its tab shows the connection error and its fields are read-only

### Requirement: Provider administration contract
Every gateway SHALL implement `GET /v1/providers`, `PUT /v1/providers`, `PUT` and `DELETE /v1/providers/:id/plans/:plan/key`, and `POST /v1/providers/:id/check` with the same request and response shapes. A gateway SHALL reject a definition that its harness cannot use and SHALL say why.

#### Scenario: Unsupported wire
- **WHEN** a Codex provider is submitted with a Chat Completions wire
- **THEN** the gateway rejects it and the page shows the reason

#### Scenario: Same shape everywhere
- **WHEN** the page reads providers from any of the four gateways
- **THEN** it receives providers, plans, models, key status and last check in the same shape

### Requirement: Definitions storage by harness kind
Provider, plan and model definitions for Claude Code and Codex SHALL be stored in ChenWeb's database and pushed to the gateway, which keeps its last valid copy. For Pi and DeepSeek Harness the gateway SHALL read and write the harness's own configuration files and ChenWeb SHALL keep no copy.

#### Scenario: Push after edit
- **WHEN** a Claude Code provider is edited
- **THEN** ChenWeb pushes the new set to the gateway and the page shows whether the gateway accepted it

#### Scenario: Gateway restarts
- **WHEN** a gateway restarts while ChenWeb is down
- **THEN** it starts with its last valid copy

#### Scenario: Harness file edited by hand
- **WHEN** someone edits Pi's `models.json` by hand
- **THEN** the page shows the edited state on next load and does not overwrite it

### Requirement: Safe edits of harness-owned files
A gateway editing a harness's own configuration SHALL write atomically, keep a timestamped backup of the previous file, change only entries it manages, and preserve every entry and field it does not understand.

#### Scenario: Unknown content preserved
- **WHEN** Pi's `models.json` has a provider the page did not create and the page adds another
- **THEN** the unrelated provider is unchanged in the new file

#### Scenario: Failed write
- **WHEN** a write fails part way
- **THEN** the original file is intact

### Requirement: Write-only keys
A key SHALL be sent once from the browser to ChenWeb, forwarded to the gateway, and written by the gateway to the harness's login store or the owner-only key file. ChenWeb SHALL NOT store a key in the database, return it in any response, or write it to logs or request traces. Responses SHALL report only whether a key is set and when.

#### Scenario: Key never returned
- **WHEN** a key is set and the page is reloaded
- **THEN** the page shows "set" with the time and no part of the key

#### Scenario: Key not logged
- **WHEN** a key is submitted
- **THEN** it does not appear in ChenWeb logs, proxy traces, the database or gateway logs

#### Scenario: Remove key
- **WHEN** an administrator removes a key
- **THEN** the plan stops being used and the next plan with a key, if any, becomes active

### Requirement: Billing plans
A provider SHALL be able to have several plans (subscription or pay-as-you-go). The plan in use SHALL be the first by priority whose key is set, subscription before pay-as-you-go unless priorities say otherwise. The page SHALL show which plan is active.

#### Scenario: Subscription added
- **WHEN** a subscription plan and key are added to a provider that had only a pay-as-you-go key
- **THEN** new sessions use the subscription plan

### Requirement: Enable only after a live check
A provider SHALL be enableable only after a live check on its active plan has passed. The page SHALL show the time, models checked and any error, with secrets removed.

#### Scenario: Check fails
- **WHEN** the live check fails
- **THEN** the provider stays disabled and the error is shown

#### Scenario: Key changes
- **WHEN** the active plan or its key changes
- **THEN** the provider is marked unchecked until the check passes again

### Requirement: Disclosure
For a third-party provider the page SHALL state that the provider receives the workspace content the harness sends it.

#### Scenario: Disclosure shown
- **WHEN** an administrator views or enables a third-party provider
- **THEN** the disclosure is visible next to the enable control
