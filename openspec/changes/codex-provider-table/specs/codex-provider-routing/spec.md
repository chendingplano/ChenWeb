## ADDED Requirements

### Requirement: Provider table
The Codex gateway SHALL receive its provider table from ChenWeb and SHALL keep the last valid table it received on disk, so that it works when ChenWeb is not running. Each provider entry SHALL give an ID, one or more plans (see Billing plans) and one or more models (picker alias, display name, upstream model ID, optional context window). The wire format SHALL be Responses only; an entry that asks for any other wire format SHALL be rejected. The table SHALL NOT contain keys.

#### Scenario: Table received
- **WHEN** ChenWeb sends a valid table
- **THEN** it replaces the stored table and applies to threads started afterwards; live threads and their processes are left alone

#### Scenario: Provider without key
- **WHEN** no plan of a provider has a key
- **THEN** that provider and its models are left out of the model list

#### Scenario: No table
- **WHEN** no table was ever received
- **THEN** the gateway behaves exactly as it did before this change

#### Scenario: Invalid entry
- **WHEN** a base URL is not https or the wire format is not Responses
- **THEN** the gateway rejects the table, names the entry, and keeps the previous one

### Requirement: Billing plans
A provider SHALL be able to have several plans, each with its own base URL, key name, billing kind (subscription or pay-as-you-go), optional extra environment and optional list of the models it covers. A thread SHALL use the plan with the highest priority whose key is present; subscription plans SHALL rank above pay-as-you-go unless the table says otherwise. Without a subscription key the pay-as-you-go plan is used, and without any key the provider is not offered.

#### Scenario: Subscription key present
- **WHEN** a provider has both a subscription key and a pay-as-you-go key
- **THEN** its threads use the subscription plan's base URL and key

#### Scenario: Only pay-as-you-go key
- **WHEN** only the pay-as-you-go key is present
- **THEN** its threads use the pay-as-you-go plan

#### Scenario: Model outside the plan
- **WHEN** the active plan lists models and a turn names a model it does not cover
- **THEN** the turn is refused with an error naming the plan, and nothing is sent upstream

#### Scenario: Plan shown in the list
- **WHEN** the model list is returned
- **THEN** each provider model carries the label of the plan that would serve it

#### Scenario: Billing plan changes with loaded threads
- **WHEN** a new active plan is selected while an existing thread remains loaded
- **THEN** new threads use a process configured for the new plan, while the loaded thread keeps its original plan and key until it unloads

### Requirement: One Codex process per provider
The gateway SHALL run a separate Codex app-server process for each provider in use, started on first use and restarted if it exits. On configuration changes it SHALL use the new configuration for new threads while retaining the previous process for its loaded threads; the previous process SHALL close when those threads unload. A provider's process SHALL be configured with that provider's definition through command-line config overrides, and SHALL have that provider's key, and no other provider's key, in its environment. The OpenAI process SHALL start with no provider key.

#### Scenario: Keys not shared
- **WHEN** a DeepSeek thread and a Kimi thread are live at the same time
- **THEN** each runs in its own process and neither process has the other's key

#### Scenario: User config untouched
- **WHEN** a provider process starts
- **THEN** `~/.codex/config.toml` is not modified

#### Scenario: Provider process fails
- **WHEN** a provider's process exits during a turn
- **THEN** the turn ends with an error naming the provider, and the next turn starts a new process

### Requirement: Threads name their provider
The gateway SHALL start every thread with both the model and the provider given explicitly, whatever `model_provider` and `model` `~/.codex/config.toml` hold. An OpenAI model, or no model, SHALL start on the OpenAI provider.

#### Scenario: Machine config names another provider
- **WHEN** `~/.codex/config.toml` has `model_provider` set to a third-party provider and a turn names an OpenAI model
- **THEN** the thread runs on OpenAI

#### Scenario: Third-party model
- **WHEN** a turn without a thread names `deepseek:flash`
- **THEN** the thread starts on the DeepSeek provider with its upstream model ID and its requests go to DeepSeek, not OpenAI

### Requirement: Thread is bound to one provider
A thread SHALL keep the provider it started with, read from Codex's own thread record. A turn that names a model of a different provider on an existing thread SHALL be refused before anything is sent to either provider.

#### Scenario: Model change inside a provider
- **WHEN** a Kimi thread switches between two Kimi models
- **THEN** the thread continues on the new model

#### Scenario: Provider change
- **WHEN** a DeepSeek thread is sent a turn naming an OpenAI model
- **THEN** the gateway answers with an error telling the client to start a new thread, and sends nothing upstream

#### Scenario: Resume after idle unload
- **WHEN** a provider thread is resumed after being unloaded
- **THEN** it resumes in that provider's process

### Requirement: Combined model list
`GET /v1/models` SHALL return Codex's own model list followed by the configured provider models, each with a value `<provider>:<alias>`, a display name and the provider ID. A failure to list Codex's own models SHALL NOT hide provider models.

#### Scenario: Both listed
- **WHEN** the client requests the list with DeepSeek and Z.ai enabled
- **THEN** the response has OpenAI models, then DeepSeek and Z.ai models

#### Scenario: OpenAI listing fails
- **WHEN** Codex cannot list its own models
- **THEN** provider models are still returned and the OpenAI part is flagged unavailable

### Requirement: Model metadata for provider models
For provider models that Codex does not know, the gateway SHALL give Codex a generated model catalogue built from the table so that Codex does not warn about missing metadata or assume a wrong context window.

#### Scenario: Unknown model
- **WHEN** a thread starts on a provider model that is not in Codex's built-in catalogue
- **THEN** Codex uses the context window from the table

### Requirement: Provider keys are isolated
Provider keys SHALL be read from a key file outside the repository with owner-only permissions. The gateway SHALL keep removing secret-like variables from the inherited environment and SHALL refuse to read a key file that other users can read. Codex's shell environment policy SHALL keep provider keys out of commands that Codex runs for the model.

#### Scenario: Loose permissions
- **WHEN** the key file is readable by group or others
- **THEN** the gateway refuses to load it and says so

#### Scenario: Key not visible to model commands
- **WHEN** a provider thread runs a shell command that prints its environment
- **THEN** the provider key is not in the output

### Requirement: Provider failures are visible
Errors from a provider (authentication, unknown model, rate limit, unsupported feature) SHALL reach the client as `error` events naming the provider, without the key or request headers. Redaction SHALL also apply to saved history, covering keys known through the current key file or a loaded thread’s retained configuration.

#### Scenario: Rejected key
- **WHEN** a provider answers 401
- **THEN** the turn ends with an error event that names the provider and says the key was rejected

#### Scenario: Saved history contains credentials
- **WHEN** the gateway returns a thread’s saved history
- **THEN** it removes authorization headers and every key still known through the key file or the live thread’s retained configuration

### Requirement: Provider enablement needs a live check
A provider SHALL be marked enabled in the table only after a live check has run one model listing and one tool-using turn (read a file, then write one, with an approval) against it from the gateway. ChenWeb's admin page records the result with the provider.

#### Scenario: Check recorded
- **WHEN** a provider is enabled
- **THEN** its entry shows the date, the model IDs checked, the endpoint used and any limits found


### Requirement: Harness instructions in generated catalogues
The gateway SHALL source Codex’s own instruction metadata from a local Codex catalogue when generating provider catalogues. If that source is missing, it SHALL report how to populate the cache or set `CODEX_PROVIDER_CATALOG_SOURCE` before starting a provider process.

#### Scenario: Missing instruction cache
- **WHEN** no readable catalogue contains Codex instruction metadata
- **THEN** the provider turn reports the source configuration needed and no provider process starts with empty agent instructions
