import { describe, expect, test } from 'bun:test';
import {
	closeAgentDocTab,
	isAgentDocId,
	linkifyAgentDocRefs,
	moveAgentDocTab,
	openAgentDocTab,
	parseAgentDocHref,
	reorderAgentDocTab,
	type AgentDocTab
} from './research-diary-tabs';

describe('isAgentDocId & parseAgentDocHref', () => {
	test('validates canonical agent doc IDs', () => {
		expect(isAgentDocId('20261211-01-rqmt')).toBe(true);
		expect(isAgentDocId('20261211-02-devdoc')).toBe(true);
		expect(isAgentDocId('20261211-100-user-manual')).toBe(true);
		expect(isAgentDocId('2026121101-devdoc-slug')).toBe(false);
		expect(isAgentDocId('not-a-doc')).toBe(false);
	});

	test('parses #agent-doc: hrefs', () => {
		expect(parseAgentDocHref('#agent-doc:20261211-01-rqmt')).toBe('20261211-01-rqmt');
		expect(parseAgentDocHref('#other')).toBeNull();
		expect(parseAgentDocHref('https://example.com')).toBeNull();
		expect(parseAgentDocHref(null)).toBeNull();
	});
});

describe('linkifyAgentDocRefs', () => {
	test('converts bare agent doc IDs and inline code IDs into #agent-doc links', () => {
		const input =
			'Builds On: 20261211-01-rqmt (Topics), `20261211-02-rqmt`, and 20261211-01-devdoc.';
		const out = linkifyAgentDocRefs(input);
		expect(out).toBe(
			'Builds On: [20261211-01-rqmt](#agent-doc:20261211-01-rqmt) (Topics), [`20261211-02-rqmt`](#agent-doc:20261211-02-rqmt), and [20261211-01-devdoc](#agent-doc:20261211-01-devdoc).'
		);
	});

	test('leaves fenced code blocks, existing links, HTML tags, and URLs untouched', () => {
		const input = [
			'See [doc](https://example.com/20261211-01-rqmt) and https://example.com/20261211-02-rqmt',
			'<a id="20261211-01-rqmt">anchor</a>',
			'```sql',
			"WHERE document_id = '20261211-01-rqmt'",
			'```',
			'After block: 20261211-03-rqmt'
		].join('\n');

		const out = linkifyAgentDocRefs(input);
		expect(out).toContain('[doc](https://example.com/20261211-01-rqmt)');
		expect(out).toContain('https://example.com/20261211-02-rqmt');
		expect(out).toContain('<a id="20261211-01-rqmt">anchor</a>');
		expect(out).toContain("WHERE document_id = '20261211-01-rqmt'");
		expect(out).toContain('After block: [20261211-03-rqmt](#agent-doc:20261211-03-rqmt)');
	});
});

describe('tab management', () => {
	const orig = { diaryId: 1, documentId: '20261211-03-rqmt', title: 'Original' };
	const docA = { diaryId: 2, documentId: '20261211-01-rqmt', title: 'Topics' };
	const docB = { diaryId: 3, documentId: '20261211-02-rqmt', title: 'Keywords' };
	const docC = { diaryId: 4, documentId: '20261211-01-devdoc', title: 'DevDoc' };

	test('opening a reference transitions to tab window with original first', () => {
		const first = openAgentDocTab([], orig, docA);
		expect(first.activeDiaryId).toBe(2);
		expect(first.tabs).toEqual([
			{ ...orig, isOriginal: true },
			{ ...docA, isOriginal: false }
		]);

		// Clicking an already-open tab focuses it without duplicating
		const dup = openAgentDocTab(first.tabs, orig, docA);
		expect(dup.tabs.length).toBe(2);
		expect(dup.activeDiaryId).toBe(2);

		// Clicking original focuses tab 0
		const backToOrig = openAgentDocTab(first.tabs, orig, orig);
		expect(backToOrig.tabs.length).toBe(2);
		expect(backToOrig.activeDiaryId).toBe(1);
	});

	test('clicking self when no tabs are open keeps single-doc view', () => {
		const res = openAgentDocTab([], orig, orig);
		expect(res.tabs).toEqual([]);
		expect(res.activeDiaryId).toBeNull();
	});

	test('moving tabs left and right never displaces the original first tab', () => {
		const tabs: AgentDocTab[] = [
			{ ...orig, isOriginal: true },
			{ ...docA, isOriginal: false },
			{ ...docB, isOriginal: false },
			{ ...docC, isOriginal: false }
		];

		// Original cannot move
		expect(moveAgentDocTab(tabs, 1, 'left')).toEqual(tabs);
		expect(moveAgentDocTab(tabs, 1, 'right')).toEqual(tabs);

		// Index 1 cannot move left into index 0
		expect(moveAgentDocTab(tabs, 2, 'left')).toEqual(tabs);

		// Index 2 moves left to index 1
		const movedLeft = moveAgentDocTab(tabs, 3, 'left');
		expect(movedLeft.map((t) => t.diaryId)).toEqual([1, 3, 2, 4]);

		// Index 1 moves right to index 2
		const movedRight = moveAgentDocTab(movedLeft, 3, 'right');
		expect(movedRight.map((t) => t.diaryId)).toEqual([1, 2, 3, 4]);

		// Last tab cannot move right
		expect(moveAgentDocTab(tabs, 4, 'right')).toEqual(tabs);

		// Drag-and-drop reorder clamps to >= 1
		expect(reorderAgentDocTab(tabs, 4, 0).map((t) => t.diaryId)).toEqual([1, 4, 2, 3]);
		expect(reorderAgentDocTab(tabs, 1, 2).map((t) => t.diaryId)).toEqual([1, 2, 3, 4]);
	});

	test('closing tabs updates active tab and collapses when only original remains', () => {
		const tabs: AgentDocTab[] = [
			{ ...orig, isOriginal: true },
			{ ...docA, isOriginal: false },
			{ ...docB, isOriginal: false }
		];

		// Original tab cannot be closed
		expect(closeAgentDocTab(tabs, 2, 1)).toEqual({ tabs, activeDiaryId: 2 });

		// Close active tab 2 -> activates adjacent tab 3
		const afterCloseA = closeAgentDocTab(tabs, 2, 2);
		expect(afterCloseA.tabs.map((t) => t.diaryId)).toEqual([1, 3]);
		expect(afterCloseA.activeDiaryId).toBe(3);

		// Close last remaining non-original tab 3 -> collapses back to single-doc view
		const afterCloseB = closeAgentDocTab(afterCloseA.tabs, afterCloseA.activeDiaryId, 3);
		expect(afterCloseB.tabs).toEqual([]);
		expect(afterCloseB.activeDiaryId).toBeNull();
	});
});
