## ADDED Requirements

### Requirement: /send-page is handled by ChenWeb
The chat SHALL recognise `/send-page` at the start of the composer text and handle it itself. The text `/send-page` SHALL never be sent to the agent. The composer's command list SHALL include `/send-page`.

#### Scenario: Command not forwarded
- **WHEN** the user types `/send-page` and presses Enter
- **THEN** no message is sent to the agent, and the page is captured and attached as described below

### Requirement: Page attached to the next message only
`/send-page` with no other text SHALL capture the page and show a removable chip ("Page attached: <page title> · picture") in the composer. The next message the user sends SHALL carry the capture, and the chip SHALL then disappear. `/send-page <text>` SHALL capture the page and send `<text>` with the capture at once. Messages after that SHALL NOT carry the page unless `/send-page` is used again.

#### Scenario: Attach, then send
- **WHEN** the user types `/send-page`, then types "make the summary box narrower" and sends
- **THEN** that message carries the page description and picture, and the chip is gone

#### Scenario: Following message has no page
- **WHEN** the user sends another message after that
- **THEN** the message carries no page description and no picture

#### Scenario: Remove the chip
- **WHEN** the user removes the chip before sending
- **THEN** the next message carries no page

#### Scenario: Send at once
- **WHEN** the user types `/send-page why is the list empty?` and presses Enter
- **THEN** "why is the list empty?" is sent at once with the page description and picture

### Requirement: Page description
The capture SHALL include a description block, written in English and starting with the page-context marker line. The block SHALL contain:
- the page address and title, and the menu view and child when present;
- the source file of the main content;
- each visible component ID with its source file and line;
- the text the user has selected, if any;
- an outline of the visible text, capped at 6,000 characters.

It SHALL NOT include the chat panel's own content or the value of any password field. In the transcript, the block SHALL be folded away under the user's message.

#### Scenario: Agent doc page
- **WHEN** the user sends the page from the Agent Docs page while viewing a doc
- **THEN** the block names the address, view `research` and child `research-diary`, the source file of the doc view, and outlines the doc title, summary and visible headings

#### Scenario: Password never sent
- **WHEN** the page has a filled password field
- **THEN** the outline shows the field's label but not its value

#### Scenario: Long page
- **WHEN** the visible text is longer than 6,000 characters
- **THEN** the outline is cut at 6,000 characters and ends with "(cut)"

### Requirement: Page picture
The capture SHALL include a picture of the visible part of the page, without the chat panel and its button. The picture's longer side SHALL be at most 1,600 pixels, and its size SHALL be at most 2 MB. Regions the browser cannot draw into the picture SHALL be listed in the description. For an agent that does not accept pictures, the picture SHALL be left out and the transcript SHALL say so.

#### Scenario: Picture sent to Claude Code
- **WHEN** the user sends a page to Claude Code
- **THEN** Claude Code receives the picture with the message, and the transcript shows a thumbnail

#### Scenario: Agent without pictures
- **WHEN** the user sends a page to Pi
- **THEN** Pi receives the description only, and the transcript notes that the picture was not sent

#### Scenario: Capture fails
- **WHEN** the picture cannot be made
- **THEN** the chip says "Page attached: description only" and the message still carries the description
