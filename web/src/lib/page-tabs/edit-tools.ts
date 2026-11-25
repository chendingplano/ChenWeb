// What a page tab does when a harness turn ends: reload the page when the turn
// edited files, highlight the Reload button when it ran other tools (a shell
// command may also have changed files), and leave the page alone otherwise.

// File-edit tools by name, compared without case: Claude Code (Edit, Write,
// MultiEdit, NotebookEdit), Codex (its gateway reports file changes as Edit)
// and pi (edit, write).
const EDIT_TOOLS = new Set(['edit', 'write', 'multiedit', 'notebookedit']);

export type AfterTurn = 'reload' | 'highlight' | 'none';

/** Decides from the names of the tool calls made during the turn. */
export function afterTurn(toolNames: string[]): AfterTurn {
	if (toolNames.some((name) => EDIT_TOOLS.has(name.toLowerCase()))) return 'reload';
	return toolNames.length ? 'highlight' : 'none';
}
