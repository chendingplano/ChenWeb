import type { HarnessItem } from '$lib/components/shared-ui/harness-conversation';
import { afterTurn } from '$lib/page-tabs/edit-tools';

export const COMMIT_COMMAND = '/commit';

export interface ParsedCommitCommand {
	extraText: string;
}

export interface CommitSessionSnapshot {
	harness?: string;
	harnessSessionId?: string;
	items?: HarnessItem[];
}

/** Parses `/commit [extra instructions]` at the start of a chat message. */
export function parseCommitCommand(input: string): ParsedCommitCommand | null {
	const match = /^\/commit(?:\s+([\s\S]*))?$/.exec(input.trim());
	if (!match) return null;
	return { extraText: (match[1] ?? '').trim() };
}

/**
 * Returns true when the active harness session may have made code changes.
 * A brand-new session with no turns or a session with no tool calls cannot have
 * changed code, so `/commit` does nothing.
 */
export function sessionMayHaveCodeChanges(session: CommitSessionSnapshot | undefined): boolean {
	if (!session?.harness) return false;
	const items = session.items ?? [];
	if (items.length === 0) {
		return Boolean(session.harnessSessionId);
	}
	const toolNames = items
		.filter((item): item is Extract<HarnessItem, { kind: 'tool' }> => item.kind === 'tool')
		.map((item) => item.name);
	return afterTurn(toolNames) !== 'none';
}

/** Builds the agent instruction for `/commit`, without attaching any screenshot. */
export function buildCommitPrompt(extraText?: string): string {
	const base =
		'Commit the code changes this session made (following the repository commit rules). If no code was changed, do nothing and do not create a commit.';
	const extra = extraText?.trim();
	return extra ? `${base}\n\nAdditional instructions: ${extra}` : base;
}
