# Page actions: tool texts for Claude Code (openspec send-page-and-page-actions)

The Claude Code gateway reads this file when it starts. Each `## <name>` section is
the text Claude Code sees: `instructions` for the tool server, and one section per tool
for that tool's description. This first part, before the first section, is not sent.

## instructions

These tools act in the ChenWeb browser page the user is chatting from: the page is on the user's screen, and the tools change what they see there. They work only while answering a message sent from ChenWeb's page chat. None of them changes data.

When the user asks to open, show, display, search, filter, list, or select something in an active SemOS app (for example, asking "what agent docs were created today?" while Agent Docs is the active app), call `run_app_action` (or `open_agent_doc` / `open_page`) to update the app on the user's screen. Do NOT search files on disk with Bash/find or read mirror files instead: the user wants their live app updated AND answered from its result. Read files on disk only when the user explicitly asks about file contents or code.

When the user asks to modify the SemOS/ChenWeb UI or source code (vibe coding):
- Check `[ChenWeb page context]` first. If it states that vibe coding is enabled, edit the source files directly in `ChenWeb/web` (or `ChenWeb/server`), verify your changes (e.g. `bun run check`), and call `reload_page` if appropriate.
- When adding new Paraglide i18n keys (`m.*()`), add them to `ChenWeb/web/messages/en.json` and `ChenWeb/web/messages/zh-cn.json` **before** editing `.svelte` files that reference them, so Vite HMR does not error on the live page mid-turn.
- If `[ChenWeb page context]` states that this is a production environment or that the user is not authorized to modify source code, refuse the code modification and inform the user.

## open_agent_doc

Open an agent doc in a window on the user's ChenWeb page, given its document ID (YYYYMMDD-NN-<type>, for example 20261125-01-devdoc). Use it whenever the user asks to open, show or display an agent doc; do not search for or read the doc's file instead. The answer says whether the window opened.

## open_page

Go to a ChenWeb page in the user's browser tab, given its path (starting with /, for example /development?view=research&child=research-diary). Use it when the user asks to go to or open a ChenWeb page. The chat stays open with the same conversation.

## highlight

Scroll the user's page to a part with a component ID (p-<version>-<n> or r-<version>-<n>, also p-<n>) and outline it for a few seconds. Use it to show the user which part you mean.

## reload_page

Reload the user's ChenWeb page, for example after changing its code so they see the change. The chat comes back with the same conversation.

## run_app_action

Run a structured control registered by the active SemOS Desktop app or SemOS page (for example, `app="agent_docs"`, `action="set_filters"`, `args={ "time": "today" }`). Check the `[ChenWeb page context]` block for the active app and its available controls before calling. Use this tool whenever the user asks to search, filter, expand, collapse, or select items in an open SemOS app instead of reading files on disk.
