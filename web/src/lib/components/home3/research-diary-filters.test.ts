import { describe, expect, it } from 'vitest';
import {
	extractDocNoHighlightTerms,
	getHighlightSegments,
	isDiaryTimePreset,
	matchesDiaryFilters,
	matchesDocumentNoPattern,
	matchesTimeFilter,
	type DiaryFilterCriteria,
	type DiaryFilterTarget
} from './research-diary-filters';

const BASE_CRITERIA: DiaryFilterCriteria = {
	searchQuery: '',
	titleQuery: '',
	keywordsQuery: '',
	docType: '',
	timePreset: 'all',
	dateFrom: '',
	dateTo: '',
	docNoPattern: ''
};

function makeDiary(overrides: Partial<DiaryFilterTarget> = {}): DiaryFilterTarget {
	return {
		title: 'Langfuse Evaluation',
		summary: 'Observability platform notes',
		user_id: 'u1',
		user_name: 'Alice',
		document_id: '20261211-01-devdoc',
		diary_type: 'devdoc',
		action: 'none',
		content: '<p>Details here</p>',
		keywords: ['llm', 'observability'],
		created_at: '2026-12-10T10:00:00',
		updated_at: '2026-12-11T09:30:00',
		...overrides
	};
}

describe('matchesDocumentNoPattern', () => {
	it('matches everything when pattern is blank', () => {
		expect(matchesDocumentNoPattern('20261211-01-devdoc', '')).toBe(true);
		expect(matchesDocumentNoPattern('', '   ')).toBe(true);
	});

	it('performs case-insensitive substring matching without wildcards', () => {
		expect(matchesDocumentNoPattern('20261211-01-devdoc', '20261211')).toBe(true);
		expect(matchesDocumentNoPattern('20261211-01-devdoc', '01-DEVDOC')).toBe(true);
		expect(matchesDocumentNoPattern('20261211-01-devdoc', '20261210')).toBe(false);
		expect(matchesDocumentNoPattern('', '2026')).toBe(false);
	});

	it('supports * and ? wildcard patterns', () => {
		expect(matchesDocumentNoPattern('20261211-01-devdoc', '20261211-*-devdoc')).toBe(true);
		expect(matchesDocumentNoPattern('20261211-01-devdoc', '202612??-01-*')).toBe(true);
		expect(matchesDocumentNoPattern('20261211-01-devdoc', '*-01-*')).toBe(true);
		expect(matchesDocumentNoPattern('20261211-01-devdoc', '20261211-02-*')).toBe(false);
		expect(matchesDocumentNoPattern('20261211-01-devdoc', '202612?-01-*')).toBe(false);
	});
});

describe('matchesTimeFilter', () => {
	const now = new Date(2026, 11, 11, 14, 0, 0); // 2026-12-11 14:00 local

	it('handles presets relative to local today', () => {
		expect(matchesTimeFilter('2026-12-11T08:00:00', 'today', '', '', now)).toBe(true);
		expect(matchesTimeFilter('2026-12-10T23:59:59', 'today', '', '', now)).toBe(false);
		expect(matchesTimeFilter('2026-12-09T00:00:00', '3d', '', '', now)).toBe(true);
		expect(matchesTimeFilter('2026-12-08T23:59:59', '3d', '', '', now)).toBe(false);
		expect(matchesTimeFilter('2026-12-05T00:00:00', '7d', '', '', now)).toBe(true);
		expect(matchesTimeFilter('2026-12-04T23:59:59', '7d', '', '', now)).toBe(false);
		expect(matchesTimeFilter('2026-11-28T00:00:00', '14d', '', '', now)).toBe(true);
		expect(matchesTimeFilter('2026-11-27T23:59:59', '14d', '', '', now)).toBe(false);
	});

	it('handles since, before, and custom inclusive date ranges', () => {
		expect(matchesTimeFilter('2026-12-08T00:00:00', 'since', '2026-12-08', '', now)).toBe(true);
		expect(matchesTimeFilter('2026-12-07T23:59:59', 'since', '2026-12-08', '', now)).toBe(false);
		expect(matchesTimeFilter('2026-12-08T12:00:00', 'since', '', '', now)).toBe(true);

		expect(matchesTimeFilter('2026-12-09T23:59:59', 'before', '', '2026-12-10', now)).toBe(true);
		expect(matchesTimeFilter('2026-12-10T00:00:00', 'before', '', '2026-12-10', now)).toBe(false);
		expect(matchesTimeFilter('2026-12-08T12:00:00', 'before', '', '', now)).toBe(true);

		expect(matchesTimeFilter('2026-12-08T12:00:00', 'custom', '2026-12-08', '2026-12-10', now)).toBe(true);
		expect(matchesTimeFilter('2026-12-10T23:59:59', 'custom', '2026-12-08', '2026-12-10', now)).toBe(true);
		expect(matchesTimeFilter('2026-12-07T23:59:59', 'custom', '2026-12-08', '2026-12-10', now)).toBe(false);
		expect(matchesTimeFilter('2026-12-11T00:00:00', 'custom', '2026-12-08', '2026-12-10', now)).toBe(false);
		expect(matchesTimeFilter('2026-12-08T12:00:00', 'custom', '', '', now)).toBe(true);
	});
});

describe('matchesDiaryFilters', () => {
	const now = new Date(2026, 11, 11, 14, 0, 0);
	const getLabel = (code: string) => (code === 'devdoc' ? 'Development Document (devdoc)' : code);

	it('combines type, time, document no, and text search with AND', () => {
		const diary = makeDiary();
		expect(
			matchesDiaryFilters(
				diary,
				{
					...BASE_CRITERIA,
					docType: 'devdoc',
					timePreset: 'today',
					docNoPattern: '20261211-*-devdoc',
					searchQuery: 'langfuse'
				},
				getLabel,
				now
			)
		).toBe(true);

		expect(
			matchesDiaryFilters(diary, { ...BASE_CRITERIA, docType: 'rqmt' }, getLabel, now)
		).toBe(false);

		expect(
			matchesDiaryFilters(diary, { ...BASE_CRITERIA, docNoPattern: '20261210-*' }, getLabel, now)
		).toBe(false);
	});

	it('validates time presets', () => {
		expect(isDiaryTimePreset('3d')).toBe(true);
		expect(isDiaryTimePreset('7d')).toBe(true);
		expect(isDiaryTimePreset('14d')).toBe(true);
		expect(isDiaryTimePreset('since')).toBe(true);
		expect(isDiaryTimePreset('before')).toBe(true);
		expect(isDiaryTimePreset('custom')).toBe(true);
		expect(isDiaryTimePreset('invalid')).toBe(false);
	});

	it('matches multi-word queries in any order within a single attribute', () => {
		const diary = makeDiary({
			title: 'Ontology - Topics',
			summary: 'Canonical topic requirements',
			user_name: 'Chen Ding',
			content: '<p>Canonical ontology objects for topics</p>',
			keywords: ['ontology', 'topics']
		});

		expect(
			matchesDiaryFilters(diary, { ...BASE_CRITERIA, searchQuery: 'topics ontology' }, getLabel, now)
		).toBe(true);
		expect(
			matchesDiaryFilters(diary, { ...BASE_CRITERIA, searchQuery: '  ding   chen ' }, getLabel, now)
		).toBe(true);
		expect(
			matchesDiaryFilters(
				diary,
				{ ...BASE_CRITERIA, searchQuery: 'requirements canonical' },
				getLabel,
				now
			)
		).toBe(true);
	});

	it('requires all words to appear in the same attribute', () => {
		const diary = makeDiary({
			title: 'Topics Guide',
			summary: 'Ontology overview',
			user_name: 'Chen Ding',
			content: '<p>Unrelated body</p>',
			keywords: ['guide']
		});

		expect(
			matchesDiaryFilters(diary, { ...BASE_CRITERIA, searchQuery: 'topics ontology' }, getLabel, now)
		).toBe(false);
	});

	it('filters by title only using multi-word matching', () => {
		const diary = makeDiary({
			title: 'Ontology - Topics',
			summary: 'Unrelated summary',
			content: '<p>Unrelated body</p>',
			keywords: ['other']
		});

		expect(
			matchesDiaryFilters(diary, { ...BASE_CRITERIA, titleQuery: 'topics ontology' }, getLabel, now)
		).toBe(true);
		expect(
			matchesDiaryFilters(diary, { ...BASE_CRITERIA, titleQuery: 'unrelated' }, getLabel, now)
		).toBe(false);
		expect(
			matchesDiaryFilters(diary, { ...BASE_CRITERIA, titleQuery: 'other' }, getLabel, now)
		).toBe(false);
	});

	it('filters by keywords only using multi-word matching', () => {
		const diary = makeDiary({
			title: 'Unrelated Title',
			summary: 'Unrelated summary',
			content: '<p>Unrelated body</p>',
			keywords: ['canonical topics', 'ontology']
		});

		expect(
			matchesDiaryFilters(
				diary,
				{ ...BASE_CRITERIA, keywordsQuery: 'ontology topics' },
				getLabel,
				now
			)
		).toBe(true);
		expect(
			matchesDiaryFilters(diary, { ...BASE_CRITERIA, keywordsQuery: 'unrelated' }, getLabel, now)
		).toBe(false);
	});

	it('supports whole-word and case-sensitive matching for main search', () => {
		const diary = makeDiary({
			title: 'Table Description - kb_topics',
			summary: 'Schema reference for tables',
			content: '<p>Contains table_name and C++ notes</p>',
			keywords: ['table']
		});

		// Default: substring + case-insensitive
		expect(
			matchesDiaryFilters(diary, { ...BASE_CRITERIA, searchQuery: 'tabl' }, getLabel, now)
		).toBe(true);

		// Whole word: 'tabl' does not match 'Table' or 'tables' or 'table_name'
		expect(
			matchesDiaryFilters(
				diary,
				{ ...BASE_CRITERIA, searchQuery: 'tabl', searchWholeWord: true },
				getLabel,
				now
			)
		).toBe(false);
		expect(
			matchesDiaryFilters(
				diary,
				{ ...BASE_CRITERIA, searchQuery: 'table_name', searchWholeWord: true },
				getLabel,
				now
			)
		).toBe(true);
		expect(
			matchesDiaryFilters(
				diary,
				{ ...BASE_CRITERIA, searchQuery: 'table', searchWholeWord: true },
				getLabel,
				now
			)
		).toBe(true);
		// Punctuation boundary with wholeWord
		expect(
			matchesDiaryFilters(
				diary,
				{ ...BASE_CRITERIA, searchQuery: 'c++', searchWholeWord: true },
				getLabel,
				now
			)
		).toBe(true);

		// Case sensitive
		expect(
			matchesDiaryFilters(
				diary,
				{ ...BASE_CRITERIA, searchQuery: 'Table', searchCaseSensitive: true },
				getLabel,
				now
			)
		).toBe(true);
		expect(
			matchesDiaryFilters(
				diary,
				{ ...BASE_CRITERIA, searchQuery: 'TABLE', searchCaseSensitive: true },
				getLabel,
				now
			)
		).toBe(false);

		// Combined whole-word + case-sensitive
		expect(
			matchesDiaryFilters(
				diary,
				{
					...BASE_CRITERIA,
					searchQuery: 'Table',
					searchWholeWord: true,
					searchCaseSensitive: true
				},
				getLabel,
				now
			)
		).toBe(true);
		expect(
			matchesDiaryFilters(
				diary,
				{
					...BASE_CRITERIA,
					searchQuery: 'Schema',
					searchWholeWord: true,
					searchCaseSensitive: true
				},
				getLabel,
				now
			)
		).toBe(true);
		expect(
			matchesDiaryFilters(
				diary,
				{
					...BASE_CRITERIA,
					searchQuery: 'schema',
					searchWholeWord: true,
					searchCaseSensitive: true
				},
				getLabel,
				now
			)
		).toBe(false);
	});

	it('supports whole-word and case-sensitive matching for title filter independently', () => {
		const diary = makeDiary({
			title: 'Table Description - kb_topics',
			summary: 'Unrelated summary',
			content: '<p>Unrelated body</p>',
			keywords: ['unrelated']
		});

		expect(
			matchesDiaryFilters(
				diary,
				{ ...BASE_CRITERIA, titleQuery: 'tabl', titleWholeWord: true },
				getLabel,
				now
			)
		).toBe(false);
		expect(
			matchesDiaryFilters(
				diary,
				{ ...BASE_CRITERIA, titleQuery: 'table', titleWholeWord: true },
				getLabel,
				now
			)
		).toBe(true);
		expect(
			matchesDiaryFilters(
				diary,
				{ ...BASE_CRITERIA, titleQuery: 'table', titleCaseSensitive: true },
				getLabel,
				now
			)
		).toBe(false);
		expect(
			matchesDiaryFilters(
				diary,
				{
					...BASE_CRITERIA,
					titleQuery: 'Table',
					titleWholeWord: true,
					titleCaseSensitive: true
				},
				getLabel,
				now
			)
		).toBe(true);

		// Title options do not leak into main search and vice versa
		expect(
			matchesDiaryFilters(
				diary,
				{
					...BASE_CRITERIA,
					searchQuery: 'table',
					searchCaseSensitive: false,
					titleQuery: 'Table',
					titleCaseSensitive: true
				},
				getLabel,
				now
			)
		).toBe(true);
	});
});

describe('getHighlightSegments', () => {
	it('returns empty array for empty text and unhighlighted text when no terms', () => {
		expect(getHighlightSegments('', [{ query: 'foo' }])).toEqual([]);
		expect(getHighlightSegments('Compliance Review', [])).toEqual([
			{ text: 'Compliance Review', matched: false }
		]);
		expect(getHighlightSegments('Compliance Review', [{ query: '   ' }])).toEqual([
			{ text: 'Compliance Review', matched: false }
		]);
	});

	it('highlights case-insensitive matches while preserving original casing', () => {
		expect(
			getHighlightSegments('Compliance Review: compliance rules', [{ query: 'compliance' }])
		).toEqual([
			{ text: 'Compliance', matched: true },
			{ text: ' Review: ', matched: false },
			{ text: 'compliance', matched: true },
			{ text: ' rules', matched: false }
		]);
	});

	it('respects caseSensitive and wholeWord options', () => {
		expect(
			getHighlightSegments('Table table tabular', [
				{ query: 'Table', caseSensitive: true, wholeWord: true }
			])
		).toEqual([
			{ text: 'Table', matched: true },
			{ text: ' table tabular', matched: false }
		]);

		expect(
			getHighlightSegments('Table table tabular', [
				{ query: 'table', caseSensitive: false, wholeWord: true }
			])
		).toEqual([
			{ text: 'Table', matched: true },
			{ text: ' ', matched: false },
			{ text: 'table', matched: true },
			{ text: ' tabular', matched: false }
		]);
	});

	it('merges overlapping and adjacent matches across multiple terms', () => {
		expect(
			getHighlightSegments('compliance review', [{ query: 'comp' }, { query: 'compliance' }])
		).toEqual([
			{ text: 'compliance', matched: true },
			{ text: ' review', matched: false }
		]);

		expect(
			getHighlightSegments('foobar', [{ query: 'foo' }, { query: 'bar' }])
		).toEqual([{ text: 'foobar', matched: true }]);
	});

	it('extracts literal highlight terms from document ID wildcard patterns', () => {
		expect(extractDocNoHighlightTerms('')).toEqual([]);
		expect(extractDocNoHighlightTerms('*')).toEqual([]);
		expect(extractDocNoHighlightTerms('20261215')).toEqual([
			{ query: '20261215', wholeWord: false, caseSensitive: false }
		]);
		const terms = extractDocNoHighlightTerms('20261215-*-devdoc');
		expect(getHighlightSegments('20261215-03-devdoc', terms)).toEqual([
			{ text: '20261215-', matched: true },
			{ text: '03', matched: false },
			{ text: '-devdoc', matched: true }
		]);
	});
});
