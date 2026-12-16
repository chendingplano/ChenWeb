export type DiaryTimePreset = 'all' | 'today' | '3d' | '7d' | '14d' | 'since' | 'before' | 'custom';

export interface DiaryFilterTarget {
	title: string;
	summary: string;
	user_id: string;
	user_name?: string;
	document_id?: string;
	diary_type?: string;
	action?: string;
	content: string;
	keywords?: string[];
	topics?: { term_id?: string; label: string; status?: string }[];
	created_at?: string;
	updated_at?: string;
}

export interface DiaryTextMatchOptions {
	wholeWord?: boolean;
	caseSensitive?: boolean;
}

export interface HighlightSegment {
	text: string;
	matched: boolean;
}

export interface HighlightTerm {
	query: string;
	wholeWord?: boolean;
	caseSensitive?: boolean;
}

export interface DiaryFilterCriteria {
	searchQuery: string;
	searchWholeWord?: boolean;
	searchCaseSensitive?: boolean;
	titleQuery?: string;
	titleWholeWord?: boolean;
	titleCaseSensitive?: boolean;
	keywordsQuery?: string;
	docType: string;
	timePreset: DiaryTimePreset;
	dateFrom: string;
	dateTo: string;
	docNoPattern: string;
}

const VALID_TIME_PRESETS = new Set<string>([
	'all',
	'today',
	'3d',
	'7d',
	'14d',
	'since',
	'before',
	'custom'
]);
const DAY_MS = 24 * 60 * 60 * 1000;

export function isDiaryTimePreset(value: unknown): value is DiaryTimePreset {
	return typeof value === 'string' && VALID_TIME_PRESETS.has(value);
}

function parseLocalDateBoundary(isoDate: string, endOfDay: boolean): number | null {
	const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(isoDate.trim());
	if (!match) return null;
	const year = Number(match[1]);
	const month = Number(match[2]) - 1;
	const day = Number(match[3]);
	const d = endOfDay
		? new Date(year, month, day, 23, 59, 59, 999)
		: new Date(year, month, day, 0, 0, 0, 0);
	if (d.getFullYear() !== year || d.getMonth() !== month || d.getDate() !== day) {
		return null;
	}
	return d.getTime();
}

export function matchesDocumentNoPattern(documentId: string, pattern: string): boolean {
	const trimmed = pattern.trim().toLowerCase();
	if (!trimmed) return true;
	const target = (documentId ?? '').trim().toLowerCase();
	if (!target) return false;
	if (!trimmed.includes('*') && !trimmed.includes('?')) {
		return target.includes(trimmed);
	}
	const escaped = trimmed.replace(/[.+^${}()|[\]\\]/g, '\\$&');
	const regexSrc = '^' + escaped.replace(/\*/g, '.*').replace(/\?/g, '.') + '$';
	return new RegExp(regexSrc).test(target);
}

export function matchesTimeFilter(
	isoTimestamp: string,
	preset: DiaryTimePreset,
	dateFrom: string,
	dateTo: string,
	now: Date = new Date()
): boolean {
	if (preset === 'all') return true;
	if (preset === 'custom' && !dateFrom.trim() && !dateTo.trim()) return true;
	if (preset === 'since' && !dateFrom.trim()) return true;
	if (preset === 'before' && !dateTo.trim()) return true;

	const parsed = new Date(isoTimestamp);
	const ts = parsed.getTime();
	if (Number.isNaN(ts)) return false;

	const startOfToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
	switch (preset) {
		case 'today':
			return ts >= startOfToday && ts < startOfToday + DAY_MS;
		case '3d':
			return ts >= startOfToday - 2 * DAY_MS;
		case '7d':
			return ts >= startOfToday - 6 * DAY_MS;
		case '14d':
			return ts >= startOfToday - 13 * DAY_MS;
		case 'since': {
			const fromMs = parseLocalDateBoundary(dateFrom, false);
			return fromMs === null || ts >= fromMs;
		}
		case 'before': {
			const toMs = parseLocalDateBoundary(dateTo, false);
			return toMs === null || ts < toMs;
		}
		case 'custom': {
			const fromMs = dateFrom.trim() ? parseLocalDateBoundary(dateFrom, false) : null;
			const toMs = dateTo.trim() ? parseLocalDateBoundary(dateTo, true) : null;
			if (fromMs !== null && ts < fromMs) return false;
			if (toMs !== null && ts > toMs) return false;
			return true;
		}
	}
}

const WORD_CHAR_START_RE = /^[\p{L}\p{N}_]/u;
const WORD_CHAR_END_RE = /[\p{L}\p{N}_]$/u;

function escapeRegExp(value: string): string {
	return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function splitSearchWords(query: string, caseSensitive = false): string[] {
	const trimmed = query.trim();
	if (!trimmed) return [];
	return (caseSensitive ? trimmed : trimmed.toLowerCase()).split(/\s+/).filter(Boolean);
}

function containsWord(text: string, word: string, options: DiaryTextMatchOptions): boolean {
	const caseSensitive = Boolean(options.caseSensitive);
	if (!options.wholeWord) {
		const haystack = caseSensitive ? text : text.toLowerCase();
		const needle = caseSensitive ? word : word.toLowerCase();
		return haystack.includes(needle);
	}
	const prefix = WORD_CHAR_START_RE.test(word) ? '(?<![\\p{L}\\p{N}_])' : '';
	const suffix = WORD_CHAR_END_RE.test(word) ? '(?![\\p{L}\\p{N}_])' : '';
	const pattern = new RegExp(`${prefix}${escapeRegExp(word)}${suffix}`, caseSensitive ? 'u' : 'iu');
	return pattern.test(text);
}

function containsAllWords(
	text: string,
	words: string[],
	options: DiaryTextMatchOptions = {}
): boolean {
	return words.every((w) => containsWord(text, w, options));
}

export function matchesDiaryFilters(
	diary: DiaryFilterTarget,
	criteria: DiaryFilterCriteria,
	getTypeLabel: (code: string) => string,
	now: Date = new Date()
): boolean {
	if (criteria.docType) {
		const actualType = diary.diary_type?.trim() || 'diary';
		if (actualType !== criteria.docType) return false;
	}

	if (criteria.docNoPattern.trim()) {
		if (!matchesDocumentNoPattern(diary.document_id ?? '', criteria.docNoPattern)) {
			return false;
		}
	}

	if (criteria.timePreset !== 'all') {
		const ts = diary.updated_at || diary.created_at || '';
		if (!matchesTimeFilter(ts, criteria.timePreset, criteria.dateFrom, criteria.dateTo, now)) {
			return false;
		}
	}

	const titleOptions: DiaryTextMatchOptions = {
		wholeWord: criteria.titleWholeWord,
		caseSensitive: criteria.titleCaseSensitive
	};
	const titleWords = splitSearchWords(criteria.titleQuery ?? '', Boolean(titleOptions.caseSensitive));
	if (titleWords.length > 0 && !containsAllWords(diary.title, titleWords, titleOptions)) {
		return false;
	}

	const keywordWords = splitSearchWords(criteria.keywordsQuery ?? '');
	if (keywordWords.length > 0 && !containsAllWords((diary.keywords ?? []).join(' '), keywordWords)) {
		return false;
	}

	const searchOptions: DiaryTextMatchOptions = {
		wholeWord: criteria.searchWholeWord,
		caseSensitive: criteria.searchCaseSensitive
	};
	const words = splitSearchWords(criteria.searchQuery, Boolean(searchOptions.caseSensitive));
	if (words.length === 0) return true;

	const candidates = [
		diary.title,
		diary.summary,
		diary.user_id,
		diary.user_name ?? '',
		diary.document_id ?? '',
		diary.diary_type ?? '',
		getTypeLabel(diary.diary_type ?? ''),
		diary.action ?? '',
		diary.content,
		(diary.keywords ?? []).join(' '),
		(diary.topics ?? []).map((t) => t.label).join(' ')
	];
	return candidates.some((field) => containsAllWords(field, words, searchOptions));
}

export function extractDocNoHighlightTerms(pattern: string): HighlightTerm[] {
	const trimmed = pattern.trim();
	if (!trimmed) return [];
	if (!trimmed.includes('*') && !trimmed.includes('?')) {
		return [{ query: trimmed, wholeWord: false, caseSensitive: false }];
	}
	return trimmed
		.split(/[*?]+/)
		.filter(Boolean)
		.map((part) => ({ query: part, wholeWord: false, caseSensitive: false }));
}

export function getHighlightSegments(text: string, terms: HighlightTerm[]): HighlightSegment[] {
	if (!text) return [];
	if (terms.length === 0) return [{ text, matched: false }];

	const ranges: [number, number][] = [];
	for (const term of terms) {
		const caseSensitive = Boolean(term.caseSensitive);
		const words = splitSearchWords(term.query, caseSensitive);
		for (const word of words) {
			const prefix = term.wholeWord && WORD_CHAR_START_RE.test(word) ? '(?<![\\p{L}\\p{N}_])' : '';
			const suffix = term.wholeWord && WORD_CHAR_END_RE.test(word) ? '(?![\\p{L}\\p{N}_])' : '';
			const regex = new RegExp(
				`${prefix}${escapeRegExp(word)}${suffix}`,
				caseSensitive ? 'gu' : 'giu'
			);
			let match: RegExpExecArray | null;
			while ((match = regex.exec(text)) !== null) {
				if (match[0].length === 0) {
					regex.lastIndex += 1;
					continue;
				}
				ranges.push([match.index, match.index + match[0].length]);
			}
		}
	}

	if (ranges.length === 0) return [{ text, matched: false }];

	ranges.sort((a, b) => a[0] - b[0] || a[1] - b[1]);
	const merged: [number, number][] = [];
	for (const [start, end] of ranges) {
		const last = merged[merged.length - 1];
		if (last && start <= last[1]) {
			if (end > last[1]) last[1] = end;
		} else {
			merged.push([start, end]);
		}
	}

	const segments: HighlightSegment[] = [];
	let cursor = 0;
	for (const [start, end] of merged) {
		if (start > cursor) {
			segments.push({ text: text.slice(cursor, start), matched: false });
		}
		segments.push({ text: text.slice(start, end), matched: true });
		cursor = end;
	}
	if (cursor < text.length) {
		segments.push({ text: text.slice(cursor), matched: false });
	}
	return segments;
}
