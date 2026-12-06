# assistant-key-proxy Specification

## Purpose
No API key enters a session container: each gateway runs a key proxy and gives the container a token that works only through it while the container runs. Created by archiving change walled-off-sessions (2026-12-06).
## Requirements
### Requirement: No API key enters a container
In a walled session, no API key SHALL be placed in the container's environment, files or command lines. This covers the system account's key, keys of the provider table and a user's own API key. The container SHALL be given instead its gateway's key proxy address for each provider it may use and a token. A subscription sign-in is the user's own and is not an API key: its folder SHALL be added only to that user's containers.

#### Scenario: Asking the model for the key
- **WHEN** a user on the system account asks the assistant to print every environment variable and settings file it can find
- **THEN** no API key appears, only the proxy address and the token

### Requirement: Tokens work only through the proxy and only while the container runs
A gateway SHALL issue a random token for each container it starts, recording the user and the providers the container may use. The key proxy SHALL accept a request only with a token it issued. It SHALL replace the token with the real key for the provider named in the request's path and forward the request to that provider, streaming the answer back. When the container stops, the token SHALL be revoked and requests with it SHALL be refused with 401. A token SHALL be useless to any address other than the proxy.

#### Scenario: Token used after the session
- **WHEN** a user copies the token from a session and uses it through the proxy after the container has stopped
- **THEN** the proxy refuses the request with 401

#### Scenario: Provider not allowed
- **WHEN** a container's token is used for a provider that the container was not given
- **THEN** the proxy refuses the request

#### Scenario: A streamed answer
- **WHEN** Claude Code in a container sends a streaming request through the proxy
- **THEN** the answer streams back to it event by event

### Requirement: The proxy logs without keys or content
The proxy SHALL log each forwarded request with the user, the provider, the status and the time taken, ending with a message ID. It SHALL NOT log a key, a token, or a request or answer body.

#### Scenario: Log line
- **WHEN** a request is forwarded to the provider and answered with 200
- **THEN** the gateway log has a line with the user ID, the provider ID, 200 and the time taken, and no key or body
