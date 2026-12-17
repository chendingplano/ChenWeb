export interface SlashKeyEvent {
	key: string;
	shiftKey?: boolean;
	ctrlKey?: boolean;
	metaKey?: boolean;
	altKey?: boolean;
	isComposing?: boolean;
}

export type SlashKeyAction =
	| { type: 'complete'; command: string }
	| { type: 'select'; index: number }
	| { type: 'dismiss' }
	| null;

export function clampSlashIndex(index: number, matchCount: number): number {
	if (matchCount <= 0) return 0;
	if (index < 0) return 0;
	if (index >= matchCount) return matchCount - 1;
	return index;
}

export function resolveSlashKeydown(
	event: SlashKeyEvent,
	matches: readonly string[],
	selectedIndex: number
): SlashKeyAction {
	if (event.isComposing || matches.length === 0) return null;

	const current = clampSlashIndex(selectedIndex, matches.length);

	if (event.key === 'Tab' && !event.shiftKey && !event.ctrlKey && !event.metaKey && !event.altKey) {
		return { type: 'complete', command: matches[current] };
	}
	if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
		const delta = event.key === 'ArrowDown' ? 1 : -1;
		return {
			type: 'select',
			index: (current + delta + matches.length) % matches.length
		};
	}
	if (event.key === 'Escape') {
		return { type: 'dismiss' };
	}
	return null;
}
