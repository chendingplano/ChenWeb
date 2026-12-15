import { describe, expect, it } from 'bun:test';
import {
	addSelectedTopic,
	hasExactTopicMatch,
	mergeResolveCandidates,
	removeSelectedTopic,
	topicsToOptions,
	type SelectedTopic
} from './topic-picker';
import type { CanonicalTopic, ResolveTopicResult } from '$lib/services/ontologyTopicsService';

function makeCandidate(i: number, status = 'approved') {
	return {
		term_id: `topic:demo:${i}`,
		pref_label: `Topic ${i}`,
		pref_label_lang: 'en',
		matched_label: `Topic ${i}`,
		matched_label_role: 'prefLabel',
		matched_lang: 'en',
		status,
		lexical_score: 0.9,
		semantic_score: 0.8,
		score: 0.85,
		match_type: 'hybrid'
	};
}

describe('topic-picker helpers', () => {
	it('merges exact matches and candidates, excludes selected, and caps at 10', () => {
		const res: ResolveTopicResult = {
			query: 'topic',
			normalized_key: 'topic',
			resolution: 'candidates',
			exact_matches: [makeCandidate(1, 'approved')],
			candidates: Array.from({ length: 14 }, (_, idx) => makeCandidate(idx + 1, 'proposed'))
		};
		const selected: SelectedTopic[] = [{ term_id: 'topic:demo:2', label: 'Topic 2' }];
		const merged = mergeResolveCandidates(res, selected);
		expect(merged.length).toBe(10);
		expect(merged[0].term_id).toBe('topic:demo:1');
		expect(merged.some((o) => o.term_id === 'topic:demo:2')).toBe(false);
	});

	it('converts canonical topics list to options and filters selected', () => {
		const topics: CanonicalTopic[] = [
			{
				id: 1,
				term_id: 'topic:demo:1',
				version: 1,
				tenant_id: 'demo',
				status: 'approved',
				source: 'manual',
				display_label: 'Hybrid Search',
				display_lang: 'en',
				labels: [],
				usage_count: 3,
				create_time: '',
				modify_time: ''
			},
			{
				id: 2,
				term_id: 'topic:demo:2',
				version: 1,
				tenant_id: 'demo',
				status: 'proposed',
				source: 'manual',
				display_label: 'Ontology',
				display_lang: 'en',
				labels: [],
				usage_count: 1,
				create_time: '',
				modify_time: ''
			}
		];
		const options = topicsToOptions(topics, [{ term_id: 'topic:demo:1', label: 'Hybrid Search' }]);
		expect(options.map((o) => o.term_id)).toEqual(['topic:demo:2']);
	});

	it('detects exact match vs new proposed topic', () => {
		const noMatch: ResolveTopicResult = {
			query: 'Brand New Topic',
			normalized_key: 'brand new topic',
			resolution: 'no_match'
		};
		expect(hasExactTopicMatch('Brand New Topic', noMatch, [])).toBe(false);
		expect(
			hasExactTopicMatch('Brand New Topic', noMatch, [
				{ term_id: 'topic:demo:5', label: 'brand new topic' }
			])
		).toBe(true);
		const exact: ResolveTopicResult = {
			query: 'Topic 1',
			normalized_key: 'topic 1',
			resolution: 'exact_unique',
			exact_matches: [makeCandidate(1)]
		};
		expect(hasExactTopicMatch('Topic 1', exact, [])).toBe(true);
	});

	it('adds and removes selected topics without duplicates', () => {
		let list: SelectedTopic[] = [];
		list = addSelectedTopic(list, { term_id: 'topic:demo:1', label: 'A', status: 'approved' });
		list = addSelectedTopic(list, { term_id: 'topic:demo:1', label: 'A', status: 'approved' });
		list = addSelectedTopic(list, { term_id: 'topic:demo:2', label: 'B', status: 'proposed' });
		expect(list.length).toBe(2);
		list = removeSelectedTopic(list, { term_id: 'topic:demo:1', label: 'A' });
		expect(list.map((t) => t.term_id)).toEqual(['topic:demo:2']);
	});
});
