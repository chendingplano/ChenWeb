import type {
	CanonicalTopic,
	ResolveTopicResult,
	TopicCandidate
} from '$lib/services/ontologyTopicsService';

export interface SelectedTopic {
	term_id: string;
	label: string;
	status?: string;
}

export interface TopicOption {
	term_id: string;
	pref_label: string;
	matched_label?: string;
	status: string;
	definition?: string;
	score?: number;
	match_type?: string;
}

export const MAX_TOPIC_CANDIDATES = 10;

function isAlreadySelected(selected: SelectedTopic[], termId: string, label?: string): boolean {
	const cleanId = termId.trim();
	const cleanLabel = (label ?? '').trim().toLowerCase();
	return selected.some((item) => {
		if (cleanId && item.term_id && item.term_id === cleanId) return true;
		if (!cleanId && cleanLabel && item.label.trim().toLowerCase() === cleanLabel) return true;
		return false;
	});
}

function candidateToOption(c: TopicCandidate): TopicOption {
	return {
		term_id: c.term_id,
		pref_label: c.pref_label || c.matched_label || c.term_id,
		matched_label: c.matched_label,
		status: c.status || 'proposed',
		definition: c.definition,
		score: c.score,
		match_type: c.match_type
	};
}

/**
 * Merges exact matches and fuzzy/semantic candidates from a resolve response,
 * deduplicates by term_id, filters out already-selected topics, and caps at max (default 10).
 */
export function mergeResolveCandidates(
	res: ResolveTopicResult | null,
	selected: SelectedTopic[],
	max = MAX_TOPIC_CANDIDATES
): TopicOption[] {
	if (!res) return [];
	const seen = new Set<string>();
	const out: TopicOption[] = [];
	const combined = [...(res.exact_matches ?? []), ...(res.candidates ?? [])];
	for (const cand of combined) {
		if (!cand.term_id || seen.has(cand.term_id)) continue;
		if (isAlreadySelected(selected, cand.term_id, cand.pref_label)) continue;
		seen.add(cand.term_id);
		out.push(candidateToOption(cand));
		if (out.length >= max) break;
	}
	return out;
}

/**
 * Converts a list of CanonicalTopic records into pulldown options,
 * excluding already-selected topics and capping at max (default 10).
 */
export function topicsToOptions(
	topics: CanonicalTopic[],
	selected: SelectedTopic[],
	max = MAX_TOPIC_CANDIDATES
): TopicOption[] {
	const seen = new Set<string>();
	const out: TopicOption[] = [];
	for (const topic of topics) {
		if (!topic.term_id || seen.has(topic.term_id)) continue;
		if (isAlreadySelected(selected, topic.term_id, topic.display_label)) continue;
		seen.add(topic.term_id);
		out.push({
			term_id: topic.term_id,
			pref_label: topic.display_label || topic.term_id,
			status: topic.status || 'proposed',
			definition: topic.definition
		});
		if (out.length >= max) break;
	}
	return out;
}

/**
 * Returns true if the query already matches an exact canonical topic or an already-selected topic.
 */
export function hasExactTopicMatch(
	query: string,
	res: ResolveTopicResult | null,
	selected: SelectedTopic[]
): boolean {
	const trimmed = query.trim().toLowerCase();
	if (!trimmed) return true;
	if (selected.some((t) => t.label.trim().toLowerCase() === trimmed)) {
		return true;
	}
	if (res && (res.exact_matches?.length ?? 0) > 0) {
		return true;
	}
	return false;
}

export function addSelectedTopic(
	selected: SelectedTopic[],
	next: SelectedTopic
): SelectedTopic[] {
	const termId = next.term_id.trim();
	const label = next.label.trim();
	if (!termId && !label) return selected;
	if (isAlreadySelected(selected, termId, label)) return selected;
	return [
		...selected,
		{
			term_id: termId,
			label: label || termId,
			status: next.status?.trim() || undefined
		}
	];
}

export function removeSelectedTopic(
	selected: SelectedTopic[],
	target: SelectedTopic
): SelectedTopic[] {
	return selected.filter((item) => {
		if (target.term_id && item.term_id) {
			return item.term_id !== target.term_id;
		}
		return item.label.trim().toLowerCase() !== target.label.trim().toLowerCase();
	});
}
