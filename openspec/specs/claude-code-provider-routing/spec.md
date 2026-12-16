# claude-code-provider-routing Specification

## Purpose
TBD - created by archiving change claude-code-provider-table. Update Purpose after archive.
## Requirements
### Requirement: Provider table
The Claude Code gateway SHALL receive its provider table from ChenWeb and SHALL keep the last valid table it received on disk, so that it works when ChenWeb is not running. Each provider entry SHALL give an ID, one or more plans (see Billing plans) and one or more models. Each model SHALL give a picker alias, a display name, the upstream model ID, and optional tier mapping (opus, sonnet, haiku, subagent). The table SHALL NOT contain keys.

#### Scenario: Table received
- **WHEN** ChenWeb sends a valid table
- **THEN** it replaces the stored table, applies to sessions started afterwards, and leaves live sessions on the environment they started with

#### Scenario: Provider without key
- **WHEN** no plan of a provider has a key
- **THEN** that provider and its models are left out of the model list

#### Scenario: No table
- **WHEN** no table was ever received
- **THEN** the gateway behaves exactly as it did before this change

#### Scenario: Invalid table
- **WHEN** a received table is malformed or a base URL is not https
- **THEN** the gateway rejects it, names the offending entry, and keeps the previous table

### Requirement: Billing plans
A provider SHALL be able to have several plans, each with its own base URL, key name, billing kind (subscription or pay-as-you-go), optional extra environment and optional list of the models it covers. A session SHALL use the plan with the highest priority whose key is present; subscription plans SHALL rank above pay-as-you-go unless the table says otherwise. Without a subscription key the pay-as-you-go plan is used, and without any key the provider is not offered.

#### Scenario: Subscription key present
- **WHEN** a provider has both a subscription key and a pay-as-you-go key
- **THEN** its sessions use the subscription plan's base URL and key

#### Scenario: Only pay-as-you-go key
- **WHEN** only the pay-as-you-go key is present
- **THEN** its sessions use the pay-as-you-go plan

#### Scenario: Model outside the plan
- **WHEN** the active plan lists models and a turn names a model it does not cover
- **THEN** the turn is refused with an error naming the plan, and nothing is sent upstream

#### Scenario: Plan shown in the list
- **WHEN** the model list is returned
- **THEN** each provider model carries the label of the plan that would serve it

### Requirement: Per-session provider environment
A new session SHALL start Claude Code with the environment of the provider that owns the turn's model: its base URL, its key as the auth token, its extra environment, and the upstream model ID and tier mapping. A session whose model is an Anthropic model or has no model SHALL start with today's environment (subscription login, no provider variables).

#### Scenario: Third-party model
- **WHEN** a turn without a session names `deepseek:flash`
- **THEN** Claude Code starts with the DeepSeek base URL, the DeepSeek key and the upstream model ID, and its requests go to DeepSeek, not Anthropic

#### Scenario: Anthropic model
- **WHEN** a turn names an Anthropic model
- **THEN** Claude Code starts with the subscription login and no provider variable, whatever providers are configured

#### Scenario: Concurrent sessions
- **WHEN** an Anthropic session and a provider session are live at the same time
- **THEN** each uses only its own environment and neither sees the other's key

#### Scenario: Machine settings do not override the provider
- **WHEN** `~/.claude/settings.json` contains an `env` block that sets provider variables and a provider session starts
- **THEN** the session still uses the provider chosen by its model

#### Scenario: Conflicting machine settings on an Anthropic session
- **WHEN** a user, project or local settings file sets a managed provider variable and an Anthropic session is requested
- **THEN** the session is refused with an error naming the file and the variable, and nothing is sent to any provider

### Requirement: Provider keys are isolated
Provider keys SHALL be read from a key file outside the repository with owner-only permissions, and SHALL reach only the Claude Code process of a session of that provider. The gateway SHALL keep removing secret-like variables from the inherited environment, and SHALL refuse to read a key file that other users can read.

#### Scenario: Key not leaked across providers
- **WHEN** a Qwen session is running
- **THEN** its environment contains the Qwen key and no other provider's key

#### Scenario: Loose permissions
- **WHEN** the key file is readable by group or others
- **THEN** the gateway refuses to load it and says so

### Requirement: Combined model list
`GET /v1/models` SHALL return Claude Code's own model list followed by the configured provider models, each with a value of the form `<provider>:<alias>`, a display name and the provider ID. A failure to list Claude Code's own models SHALL NOT hide provider models.

#### Scenario: Both listed
- **WHEN** the client requests the model list with DeepSeek and Kimi enabled
- **THEN** the response contains Anthropic models, then DeepSeek and Kimi models

#### Scenario: Anthropic listing fails
- **WHEN** Claude Code cannot list its own models
- **THEN** the response still contains the provider models and marks the Anthropic part as unavailable

### Requirement: Session is bound to one provider
A session SHALL keep the provider it started with. The gateway SHALL record the binding so a resumed session starts with the same provider. A turn that names a model of a different provider on an existing session SHALL be refused before anything is sent to either provider.

#### Scenario: Model change inside a provider
- **WHEN** a DeepSeek session switches from `deepseek:flash` to `deepseek:pro`
- **THEN** the session continues on the new model

#### Scenario: Provider change
- **WHEN** a DeepSeek session is sent a turn naming an Anthropic model
- **THEN** the gateway answers with an error that tells the client to start a new session, and sends nothing upstream

#### Scenario: Resume after idle close
- **WHEN** a provider session is resumed after its process was closed for idleness
- **THEN** it restarts with the same provider environment

### Requirement: Provider failures are visible
Errors from a provider (authentication, unknown model, rate limit, unsupported feature) SHALL reach the client as `error` events naming the provider, without including the key or the request headers.

#### Scenario: Rejected key
- **WHEN** a provider answers 401
- **THEN** the turn ends with an error event that names the provider and says the key was rejected

### Requirement: Provider enablement needs a live check
A provider SHALL be marked enabled in the table only after a live check has run one tool-using turn and one model listing against it from the gateway. ChenWeb's admin page records the result of the check with the provider.

#### Scenario: Check recorded
- **WHEN** a provider is enabled
- **THEN** its entry shows the date, the model IDs checked and any limits found

