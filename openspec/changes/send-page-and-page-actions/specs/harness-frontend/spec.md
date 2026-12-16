## ADDED Requirements

### Requirement: A turn can carry one picture
A turn request SHALL accept one optional picture (JPEG or PNG, at most 3 MB encoded). The relay SHALL refuse other types and larger pictures. The Claude Code gateway SHALL give the picture to Claude Code with the message text. Gateways for agents that do not accept pictures SHALL refuse a turn that carries one, and the browser SHALL NOT send pictures to them.

#### Scenario: Picture accepted
- **WHEN** the browser sends a turn with a 400 KB JPEG to Claude Code
- **THEN** Claude Code receives the picture and the text in one user message

#### Scenario: Too large
- **WHEN** a turn carries a 5 MB picture
- **THEN** the relay answers "bad request" and the turn does not start

### Requirement: Page-action requests in the event stream
A turn's event stream SHALL be able to carry page-action requests, each with a request ID, an action name and its arguments. The browser SHALL answer each one with a success flag and a message through the relay, as it answers approval requests. The gateway SHALL pass the answer to the waiting tool, or the timeout message if no answer arrives within 15 seconds.

#### Scenario: Request and answer
- **WHEN** Claude Code calls open agent doc during a turn
- **THEN** the stream carries a page-action event, the browser answers through the relay, and the tool returns the browser's message to Claude Code

#### Scenario: Answer to an unknown request
- **WHEN** the browser answers a request ID that is not pending
- **THEN** the relay answers "not found" and nothing else happens
