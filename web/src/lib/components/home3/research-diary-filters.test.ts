import { describe, expect, it } from 'vitest';
import {
	isDiaryTimePreset,
	matchesDiaryFilters,
	matchesDocumentNoPattern,
	matchesTimeFilter,
	type DiaryFilterCriteria,
	type DiaryFilterTarget
} from './research-diary-filters';

const BASE_CRITERIA: DiaryFilterCriteria = {
	searchQuery: '',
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
		expect(matchesTimeFilter('2026-12-05T00:00:00', '7d', '', '', now)).toBe(true);
		expect(matchesTimeFilter('2026-12-04T23:59:59', '7d', '', '', now)).toBe(false);
		expect(matchesTimeFilter('2026-11-12T00:00:00', '30d', '', '', now)).toBe(true);
		expect(matchesTimeFilter('2026-11-11T23:59:59', '30d', '', '', now)).toBe(false);
		expect(matchesTimeFilter('2026-01-01T00:00:00', 'year', '', '', now)).toBe(true);
		expect(matchesTimeFilter('2025-12-31T23:59:59', 'year', '', '', now)).toBe(false);
	});

	it('handles custom inclusive date ranges', () => {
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
		expect(isDiaryTimePreset('7d')).toBe(true);
		expect(isDiaryTimePreset('custom')).toBe(true);
		expect(isDiaryTimePreset('invalid')).toBe(false);
	});
});
