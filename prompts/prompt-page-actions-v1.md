# Page actions: tool texts for Claude Code (openspec send-page-and-page-actions)

The Claude Code gateway reads this file when it starts. Each `## <name>` section is
the text Claude Code sees: `instructions` for the tool server, and one section per tool
for that tool's description. This first part, before the first section, is not sent.

## instructions

These tools act in the ChenWeb browser page the user is chatting from: the page is on the user's screen, and the tools change what they see there. They work only while answering a message sent from ChenWeb's page chat. None of them changes data.

When the user asks to open, show or display something these tools can open, call the tool. Do not look for the file on disk or read it yourself to answer: the user wants to see it on their page. Read files only when the user asks about their content.

## open_agent_doc

Open an agent doc in a window on the user's ChenWeb page, given its document ID (YYYYMMDD-NN-<type>, for example 20261125-01-devdoc). Use it whenever the user asks to open, show or display an agent doc; do not search for or read the doc's file instead. The answer says whether the window opened.

## open_page

Go to a ChenWeb page in the user's browser tab, given its path (starting with /, for example /development?view=research&child=research-diary). Use it when the user asks to go to or open a ChenWeb page. The chat stays open with the same conversation.

## highlight

Scroll the user's page to a part with a component ID (p-<version>-<n> or r-<version>-<n>, also p-<n>) and outline it for a few seconds. Use it to show the user which part you mean.

## reload_page

Reload the user's ChenWeb page, for example after changing its code so they see the change. The chat comes back with the same conversation.
