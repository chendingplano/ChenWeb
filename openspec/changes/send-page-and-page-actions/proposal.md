## Why

To change a web page today, the developer takes a screenshot, circles parts of it, pastes it into VS Code with an explanation, then goes back to the browser to check, and repeats. Each round means several app switches and a hand-made picture, and the coding agent still has to guess which source file draws each part. The SemOS desktop already has a chat with Claude Code, but the agent receives only the typed text ("I can't see the page"), and the chat exists only on the desktop page.

This change brings that loop into the browser. Design and decisions: agent doc 20261216-01-feature.

## What Changes

- **Chat on every page.** The desktop chat becomes a floating chat that every ChenWeb page can open, with the same agent session wherever you are. The desktop keeps showing it as today. It is for development builds and administrators only.
- **`/send-page` command.** Handled by ChenWeb; the agent never sees the command itself. It takes a picture of the page as you see it (without the chat panel) and writes a short description of the page:
  - the address and the menu view;
  - the source file that draws the main content;
  - a text outline of what is on screen;
  - any text you have selected;
  - each visible component ID with its source file and line.

  Both are attached to your **next message only**, shown as a removable chip in the composer. `/send-page <text>` sends straight away.
- **Pictures in agent messages.** The connection to Claude Code accepts a picture with a message. Agents that cannot take pictures still get the description, and the chat says the picture was left out.
- **Agent page actions.** Claude Code gets a small set of tools that act in the browser tab that sent the message. The first set:
  - **open agent doc:** opens the doc, given its document ID, in a window on the page. The window can be moved, resized and closed.
  - **open page:** goes to a ChenWeb page.
  - **highlight part:** scrolls to a component ID and outlines it.
  - **reload page.**

  Each action reports success or failure back to the agent, and the chat lists each action the agent took.
- **Reload after code changes.** After a turn in which the agent edited files, the chat offers a "Reload page" button. The chat comes back after the reload with the same conversation.
- **Look up an agent doc by document ID** in the Research API.
- Not in this change: pick mode (`/pick`), production use, page actions for Codex, DeepSeek Harness and Pi.

## Capabilities

### New Capabilities
- `page-chat`: the floating chat on every page (development builds, administrators): opening, keeping the session across pages and reloads, the "Reload page" button.
- `send-page-command`: the `/send-page` command: what is captured, what is described, how it is attached to the next message and shown in the transcript.
- `agent-page-actions`: tools an agent calls to act in the sending browser tab; the first four actions, their limits, results and display.
- `agent-doc-dialog`: a movable, resizable window that shows one agent doc by its document ID, on any page.

### Modified Capabilities
- `harness-frontend`: a turn can carry one picture; a turn's event stream can carry page-action requests whose results the browser sends back.

## Impact

- **Frontend (ChenWeb/web):**
  - The desktop chat (`routes/semos/desktop/components/DesktopChat*.svelte`) moves to a shared place and is mounted from the root layout.
  - The page-context helpers in `lib/page-tabs/` are reused.
  - The agent doc detail view in `lib/components/home3/research-diary-view.svelte` is extracted into a component that both the Agent Docs page and the new window use.
  - `html-to-image` (already a dependency) is used for the picture.
- **Claude Code gateway (ChenWeb/gateways/claude-code):**
  - The turn request gets an optional picture, sent to Claude Code as an image block.
  - An in-process tool server provides the page actions.
  - There is a new `page_action` event and a reply endpoint, built like the existing approval round trip.
- **Go relay (server/api/harnessfrontend):** passes the picture and the page-action replies through. It stays admin-only.
- **Research API (server/api/researchdiary):** gets a new read endpoint that looks up an agent doc by document ID.
- **No database changes.** No new IDs: page-action request IDs are short-lived and random, like approval request IDs, and are never stored.
- **Reused modules:** searched the catalogue for screenshot, floating or movable window, dialog, agent doc viewer, chat or harness composer, page context and tool server.
  - **20261120-01 Movable Dialog:** reused for the agent doc window.
  - **20261125-02 Chat Page Tabs:** its page-context block, component-ID lookup and reload pattern are reused and extended.
  - **20261109-01 Markdown Viewer:** reused, through the extracted agent doc view.
  - Nothing catalogued fits page capture or agent page actions. The code search found `lib/wpi/page-image.ts`, which already captures a page with `html-to-image`; its approach is reused.
