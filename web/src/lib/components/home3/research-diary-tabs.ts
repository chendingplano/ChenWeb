export const AGENT_DOC_LINK_PREFIX = '#agent-doc:';

const AGENT_DOC_ID_EXACT_RE = /^\d{8}-\d{2,}-[a-z0-9][a-z0-9_-]{0,63}$/;
const FENCED_CODE_BLOCK_RE =
	/(^|\n)([ \t]*(?:```|~~~)[^\n]*\n[\s\S]*?\n[ \t]*(?:```|~~~)[ \t]*(?=\n|$))/g;

// Matches protected spans first (HTML links, HTML tags, Markdown links/images, URLs, inline code)
// so only bare agent doc IDs or inline-code doc IDs are converted to #agent-doc: links.
const INLINE_TOKEN_RE =
	/<a\b[^>]*>[\s\S]*?<\/a>|<[^>]+>|!?\[(?:[^\[\]]|\[[^\]]*\])*\]\([^)\n]+\)|https?:\/\/\S+|`([^`\n]+)`|(?<![/\w-])(\d{8}-\d{2,}-[a-z0-9][a-z0-9_-]{0,63})(?![\w-])/gi;

export interface AgentDocTab {
	diaryId: number;
	documentId: string;
	title: string;
	isOriginal: boolean;
}

/**
 * Returns true if `value` matches the canonical Agent Doc ID format (`YYYYMMDD-NN-<type_code>`).
 */
export function isAgentDocId(value: string): boolean {
	return AGENT_DOC_ID_EXACT_RE.test((value ?? '').trim());
}

/**
 * Rewrites Agent Doc ID references in Markdown into `#agent-doc:<id>` links,
 * leaving fenced code blocks, existing links, HTML tags, and URLs untouched.
 */
export function linkifyAgentDocRefs(source: string): string {
	if (!source) return '';
	const parts: string[] = [];
	let lastIndex = 0;

	for (const match of source.matchAll(FENCED_CODE_BLOCK_RE)) {
		const idx = match.index ?? 0;
		const prefixLen = match[1].length;
		const textChunk = source.slice(lastIndex, idx + prefixLen);
		if (textChunk) {
			parts.push(linkifyInlineChunk(textChunk));
		}
		parts.push(match[2]);
		lastIndex = idx + match[0].length;
	}

	if (lastIndex < source.length) {
		parts.push(linkifyInlineChunk(source.slice(lastIndex)));
	}

	return parts.join('');
}

function linkifyInlineChunk(chunk: string): string {
	return chunk.replace(INLINE_TOKEN_RE, (full, inlineCode?: string, bareDocId?: string) => {
		if (inlineCode !== undefined) {
			const trimmed = inlineCode.trim();
			if (isAgentDocId(trimmed)) {
				return `[\`${inlineCode}\`](${AGENT_DOC_LINK_PREFIX}${trimmed})`;
			}
			return full;
		}
		if (bareDocId !== undefined) {
			const normalized = bareDocId.toLowerCase();
			if (isAgentDocId(normalized)) {
				return `[${bareDocId}](${AGENT_DOC_LINK_PREFIX}${normalized})`;
			}
		}
		return full;
	});
}

/**
 * Extracts the Agent Doc ID from an `#agent-doc:<id>` href, or returns null.
 */
export function parseAgentDocHref(href: string | null | undefined): string | null {
	if (!href || !href.startsWith(AGENT_DOC_LINK_PREFIX)) return null;
	const docId = href.slice(AGENT_DOC_LINK_PREFIX.length).trim();
	return isAgentDocId(docId) ? docId : null;
}

/**
 * Opens `target` in the tab strip when viewing `original`.
 * If `target` is already open, switches to its existing tab.
 * Clicking `original` when no tabs are open keeps the non-tabbed single-doc view.
 */
export function openAgentDocTab(
	tabs: AgentDocTab[],
	original: Omit<AgentDocTab, 'isOriginal'>,
	target: Omit<AgentDocTab, 'isOriginal'>
): { tabs: AgentDocTab[]; activeDiaryId: number | null } {
	if (tabs.length === 0) {
		if (original.diaryId === target.diaryId) {
			return { tabs: [], activeDiaryId: null };
		}
		return {
			tabs: [
				{ ...original, isOriginal: true },
				{ ...target, isOriginal: false }
			],
			activeDiaryId: target.diaryId
		};
	}

	const existing = tabs.find((t) => t.diaryId === target.diaryId);
	if (existing) {
		return { tabs, activeDiaryId: existing.diaryId };
	}

	return {
		tabs: [...tabs, { ...target, isOriginal: false }],
		activeDiaryId: target.diaryId
	};
}

/**
 * Moves a non-original tab one slot left or right.
 * The original tab (index 0) is always pinned first and cannot be displaced.
 */
export function moveAgentDocTab(
	tabs: AgentDocTab[],
	diaryId: number,
	direction: 'left' | 'right'
): AgentDocTab[] {
	const idx = tabs.findIndex((t) => t.diaryId === diaryId);
	if (idx <= 0) return tabs;

	const targetIdx = direction === 'left' ? idx - 1 : idx + 1;
	if (targetIdx < 1 || targetIdx >= tabs.length) return tabs;

	const next = [...tabs];
	const [item] = next.splice(idx, 1);
	next.splice(targetIdx, 0, item);
	return next;
}

/**
 * Reorders a non-original tab to `toIndex`, clamped to `[1, tabs.length - 1]`
 * so the original tab always remains at index 0.
 */
export function reorderAgentDocTab(
	tabs: AgentDocTab[],
	fromDiaryId: number,
	toIndex: number
): AgentDocTab[] {
	const fromIdx = tabs.findIndex((t) => t.diaryId === fromDiaryId);
	if (fromIdx <= 0) return tabs;

	const clampedTo = Math.max(1, Math.min(tabs.length - 1, toIndex));
	if (clampedTo === fromIdx) return tabs;

	const next = [...tabs];
	const [item] = next.splice(fromIdx, 1);
	next.splice(clampedTo, 0, item);
	return next;
}

/**
 * Closes a non-original tab. If only the original tab remains, collapses
 * back to the non-tabbed single-doc view (`tabs: []`, `activeDiaryId: null`).
 */
export function closeAgentDocTab(
	tabs: AgentDocTab[],
	activeDiaryId: number | null,
	closeDiaryId: number
): { tabs: AgentDocTab[]; activeDiaryId: number | null } {
	const idx = tabs.findIndex((t) => t.diaryId === closeDiaryId);
	if (idx <= 0) return { tabs, activeDiaryId };

	const nextTabs = tabs.filter((_, i) => i !== idx);
	if (nextTabs.length <= 1) {
		return { tabs: [], activeDiaryId: null };
	}

	if (activeDiaryId === closeDiaryId) {
		const nextActive = nextTabs[Math.min(idx, nextTabs.length - 1)].diaryId;
		return { tabs: nextTabs, activeDiaryId: nextActive };
	}

	return { tabs: nextTabs, activeDiaryId };
}
