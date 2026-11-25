/** Host adapter contract: reviewers and artifact pages own their save operation. */
export type GroundingItem = {
	id: string;
	label: string;
	name: string;
	nameEN?: string;
	nameZH?: string;
	kind: string;
	aliases?: string[];
	description?: string;
	details?: { label: string; value: string }[];
};

export type GroundingInput = {
	object_id?: string;
	concept_id?: string;
	term_id?: string;
	create?: boolean;
	name?: string;
	name_en?: string;
	name_zh?: string;
	aliases?: string[];
	description?: string;
};

/** A canonical object proposed for an ungrounded item by the host's search. */
export type GroundingCandidate = {
	/** What it is: a canonical object (default), keyword concept or ontology term. */
	kind?: 'object' | 'concept' | 'term';
	/** object_id, concept_id or term_id according to kind. */
	id?: string;
	object_id: string;
	canonical_name: string;
	canonical_name_en: string;
	object_type: string;
	reconcile_status: string;
	/** Fused rank score; only meaningful for ordering within one result list. */
	score?: number;
	/** Cosine similarity to the query (0–1) when the semantic half matched. */
	vector_sim?: number;
	/** Why it was proposed: exact | keyword | fuzzy | semantic. */
	signals?: string[];
};

export type GroundingSearchResult = {
	rows: GroundingCandidate[];
	/** false when the query could not be embedded (keyword-only search). */
	semantic?: boolean;
	/** Kinds with no embeddings yet, so they cannot be matched by meaning. */
	semantic_missing?: ('object' | 'concept' | 'term')[];
};
