<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { onMount, untrack } from 'svelte';
	import { afterNavigate, goto, replaceState } from '$app/navigation';
	import { page } from '$app/state';
	import { getLocale, locales, setLocale } from '$lib/paraglide/runtime.js';
	import SearchIcon from '@lucide/svelte/icons/search';
	import XIcon from '@lucide/svelte/icons/x';
	import ChevronLeftIcon from '@lucide/svelte/icons/chevron-left';
	import ChevronRightIcon from '@lucide/svelte/icons/chevron-right';
	import {
		buildKbSearchPageHref,
		matchesKbSearchHistorySnapshot,
		parseKbSearchArtifactType,
		searchKbArtifacts,
		type KbSearchArtifactType,
		type KbSearchHistorySnapshot,
		type KbSearchResponse,
		type KbSearchResult
	} from '$lib/services/kbArtifactSearch';
	import { buildArtifactWikiHref } from '$lib/services/artifactWikiService';
	import { kbSearchArtifactOptions } from '$lib/components/home3/kb-search-lab-state';
	import {
		buildKbSearchPaginationItems,
		clampKbSearchPage
	} from '$lib/components/home3/kb-search-pagination';
	import { getKbFrontendConfig, listKnowledgeStores, type KnowledgeStoreRecord } from '$lib/services/kbService';
	import { knowledgeStoreState } from '$lib/components/home3/knowledge-store-state.svelte';
	import ChipPicker from '$lib/components/shared-ui/chip-picker/ChipPicker.svelte';
	import type { ChipOption, ChipValue } from '$lib/components/shared-ui/chip-picker/chip-picker';

	let {
		darkMode = true,
		initialQuery = '',
		initialPage = 1,
		initialArtifactType = 'all'
	}: {
		darkMode: boolean;
		initialQuery?: string;
		initialPage?: number;
		initialArtifactType?: KbSearchArtifactType;
	} = $props();

	function normalizeRequestedPage(page: number): number {
		return Number.isFinite(page) ? Math.max(1, Math.trunc(page)) : 1;
	}

	const PAGE_SIZE = 20;
	const LOCALE_LABELS: Record<string, string> = { en: 'English', 'zh-cn': '中文' };
	const artifactOptions = kbSearchArtifactOptions.map((option) => ({
		...option,
		label: option.value === 'all' ? m.kb_search_results_all() : option.label
	}));

	let query = $state(untrack(() => initialQuery.trim()));
	let submittedQuery = $state(untrack(() => initialQuery.trim()));
	let artifactType = $state<KbSearchArtifactType>(parseKbSearchArtifactType(untrack(() => initialArtifactType)));
	let pageNumber = $state(normalizeRequestedPage(untrack(() => initialPage)));
	let currentLocale = $state<string>('en');
	let supportedLanguages = $state<string[]>(['en', 'zh-cn']);
	let loading = $state(false);
	let error = $state('');
	let payload = $state<KbSearchResponse | null>(null);
	// The stores and subjects searched (openspec knowledge-store-membership); the selected store
	// on the Knowledge page is the starting point.
	let knowledgeStores = $state<KnowledgeStoreRecord[]>([]);
	let searchStoreIds = $state<ChipValue[]>(
		untrack(() => (knowledgeStoreState.activeStoreId != null ? [knowledgeStoreState.activeStoreId] : []))
	);
	let subjectsText = $state('');
	let storeOptions = $derived<ChipOption[]>(
		knowledgeStores
			.filter((store) => (store.accessible && store.status === 'active') || searchStoreIds.includes(store.id))
			.map((store) => ({ value: store.id, label: store.name, hint: store.subject ?? undefined }))
	);
	let lastRequestKey = '';
	let didInitialSearch = false;
	let lastPersistedSnapshot = '';
	let routerReady = $state(false);

	afterNavigate(() => {
		routerReady = true;
	});

	let total = $derived(payload?.total ?? 0);
	let results = $derived(payload?.results ?? []);
	let totalPages = $derived(Math.max(1, Math.ceil(total / PAGE_SIZE)));
	let firstResult = $derived(total === 0 ? 0 : (pageNumber - 1) * PAGE_SIZE + 1);
	let lastResult = $derived(Math.min(pageNumber * PAGE_SIZE, total));
	let hasQuery = $derived(submittedQuery.trim().length > 0);
	let paginationItems = $derived(buildKbSearchPaginationItems(pageNumber, totalPages));

	let pageBg = $derived(darkMode ? 'oklch(16% 0.013 250)' : 'oklch(96% 0.012 84)');
	let surface = $derived(darkMode ? 'oklch(20% 0.018 250)' : 'oklch(99% 0.006 84)');
	let surfaceSoft = $derived(darkMode ? 'oklch(24% 0.02 250)' : 'oklch(94% 0.012 84)');
	let border = $derived(darkMode ? 'oklch(31% 0.026 250)' : 'oklch(84% 0.018 84)');
	let borderStrong = $derived(darkMode ? 'oklch(42% 0.04 250)' : 'oklch(74% 0.024 84)');
	let textPrimary = $derived(darkMode ? 'oklch(92% 0.01 250)' : 'oklch(20% 0.018 250)');
	let textSecondary = $derived(darkMode ? 'oklch(72% 0.022 250)' : 'oklch(45% 0.026 250)');
	let textMuted = $derived(darkMode ? 'oklch(56% 0.027 250)' : 'oklch(57% 0.025 250)');
	let accent = $derived(darkMode ? 'oklch(74% 0.16 190)' : 'oklch(58% 0.15 190)');
	let accentSoft = $derived(darkMode ? 'oklch(31% 0.055 190)' : 'oklch(92% 0.045 190)');
	let danger = $derived(darkMode ? 'oklch(72% 0.15 25)' : 'oklch(55% 0.16 25)');

	function resultTitle(result: KbSearchResult, index: number): string {
		const candidate =
			result.primary_label ??
			result.metric_name ??
			result.topicText ??
			result.summaryText ??
			result.provisionText ??
			result.productName ??
			result.artifact_id ??
			m.kb_search_results_result({ value: firstResult + index });
		return String(candidate).trim() || m.kb_search_results_result({ value: firstResult + index });
	}

	function resultType(result: KbSearchResult): string {
		const raw = String(result.artifact_type ?? payload?.artifact_type ?? artifactType);
		return raw
			.replace(/-/g, ' ')
			.replace(/_/g, ' ')
			.replace(/\b\w/g, (letter) => letter.toUpperCase());
	}

	function resultSource(result: KbSearchResult): string {
		const source = result.source_title ?? result.source_filename ?? result.secondary_label;
		return source ? String(source) : m.kb_search_results_semos_kb();
	}

	function resultRecord(result: KbSearchResult): string {
		const recordId = result.input_record_id ?? result.inputId;
		if (!recordId) return '';
		return `record ${recordId}`;
	}

	function resultSnippet(result: KbSearchResult): string {
		const snippet =
			result.snippet ??
			result.search_document ??
			result.metric_desc ??
			result.metric_context ??
			result.summaryText ??
			result.topicText;
		return String(snippet ?? '').trim();
	}

	function formatScore(result: KbSearchResult): string {
		return typeof result.score === 'number' ? result.score.toFixed(3) : '';
	}

	// resultHref links a result to its generic wiki page whenever the search row
	// has both artifact_type and artifact_id. Unsupported rows fall back to the
	// current search page.
	function resultHref(result: KbSearchResult): string {
		const resolvedArtifactType = String(
			result.artifact_type ?? payload?.artifact_type ?? artifactType
		).trim();
		const resolvedArtifactID = String(result.artifact_id ?? '').trim();
		if (resolvedArtifactType && resolvedArtifactID) {
			return buildArtifactWikiHref({
				artifactType: resolvedArtifactType,
				artifactId: resolvedArtifactID,
				lang: currentLocale
			});
		}
		return buildSearchUrl(submittedQuery, pageNumber);
	}

	function buildSearchUrl(q: string, nextPage = 1): string {
		return buildKbSearchPageHref({
			q,
			page: nextPage,
			artifactType
		});
	}

	function buildHistorySnapshot(): KbSearchHistorySnapshot {
		return {
			query,
			submittedQuery,
			artifactType,
			pageNumber,
			currentLocale,
			error,
			payload,
			knowledgeStoreIds: searchStoreIds.map(Number),
			subjectsText
		};
	}

	function toPlainHistorySnapshot(snapshot: KbSearchHistorySnapshot): KbSearchHistorySnapshot {
		return JSON.parse(JSON.stringify(snapshot)) as KbSearchHistorySnapshot;
	}

	function restoreFromHistorySnapshot(snapshot: KbSearchHistorySnapshot) {
		query = snapshot.query;
		submittedQuery = snapshot.submittedQuery;
		artifactType = snapshot.artifactType;
		pageNumber = normalizeRequestedPage(snapshot.pageNumber);
		currentLocale = snapshot.currentLocale || currentLocale;
		error = snapshot.error;
		payload = snapshot.payload;
		if (snapshot.knowledgeStoreIds) searchStoreIds = snapshot.knowledgeStoreIds;
		if (snapshot.subjectsText != null) subjectsText = snapshot.subjectsText;
		loading = false;
	}

	function searchSubjects(): string[] {
		return subjectsText
			.split(',')
			.map((subject) => subject.trim())
			.filter(Boolean);
	}

	function storeNames(ids: number[] | undefined): string {
		return (ids ?? []).map((id) => knowledgeStores.find((store) => store.id === id)?.name ?? String(id)).join(', ');
	}

	function changeSearchScope() {
		if (submittedQuery.trim()) void fetchResults(submittedQuery, 1);
	}

	function getMatchingHistorySnapshot(
		nextQuery: string,
		nextPage: number,
		nextArtifactType: KbSearchArtifactType
	): KbSearchHistorySnapshot | null {
		const snapshot = page.state?.kbSearchResults;
		return matchesKbSearchHistorySnapshot(snapshot, {
			query: nextQuery,
			pageNumber: nextPage,
			artifactType: nextArtifactType
		})
			? snapshot
			: null;
	}

	async function fetchResults(nextQuery = submittedQuery, nextPage = pageNumber) {
		const trimmed = nextQuery.trim();
		if (!trimmed) {
			payload = null;
			error = '';
			return;
		}
		const requestKey = `${artifactType}:${trimmed}:${nextPage}:${searchStoreIds.join(',')}:${subjectsText}`;
		lastRequestKey = requestKey;
		loading = true;
		error = '';
		try {
			const nextPayload = await searchKbArtifacts(artifactType, {
				q: trimmed,
				page: nextPage,
				pageSize: PAGE_SIZE,
				knowledgeStoreIds: searchStoreIds.map(Number),
				subjects: searchSubjects()
			});
			if (lastRequestKey === requestKey) {
				const resolvedTotalPages = Math.max(
					1,
					Math.ceil((nextPayload.total ?? nextPayload.results?.length ?? 0) / PAGE_SIZE)
				);
				const resolvedPage = clampKbSearchPage(nextPage, resolvedTotalPages);
				if (resolvedPage !== nextPage && (nextPayload.total ?? 0) > 0) {
					pageNumber = resolvedPage;
					goto(buildSearchUrl(trimmed, resolvedPage));
					void fetchResults(trimmed, resolvedPage);
					return;
				}
				pageNumber = resolvedPage;
				payload = nextPayload;
			}
		} catch (err) {
			if (lastRequestKey === requestKey) {
				error = err instanceof Error ? err.message : m.kb_search_results_search_failed();
				payload = null;
			}
		} finally {
			if (lastRequestKey === requestKey) {
				loading = false;
			}
		}
	}

	function submitSearch(event: SubmitEvent) {
		event.preventDefault();
		const trimmed = query.trim();
		pageNumber = 1;
		submittedQuery = trimmed;
		goto(buildSearchUrl(trimmed, 1));
		void fetchResults(trimmed, 1);
	}

	function clearSearch() {
		query = '';
		submittedQuery = '';
		pageNumber = 1;
		payload = null;
		error = '';
		goto(buildSearchUrl('', 1));
	}

	function selectArtifactType(nextType: KbSearchArtifactType) {
		if (artifactType === nextType) return;
		artifactType = nextType;
		pageNumber = 1;
		goto(buildSearchUrl(submittedQuery, 1));
		void fetchResults(submittedQuery, 1);
	}

	function goToPage(nextPage: number) {
		if (nextPage < 1 || nextPage > totalPages || loading) return;
		pageNumber = nextPage;
		goto(buildSearchUrl(submittedQuery, nextPage));
		void fetchResults(submittedQuery, nextPage);
	}

	function changeLocale(event: Event) {
		const next = (event.target as HTMLSelectElement).value;
		currentLocale = next;
		try {
			setLocale(next as (typeof locales)[number]);
		} catch {
			/* setLocale owns its own reload strategy. */
		}
	}

	$effect(() => {
		const next = initialQuery.trim();
		const nextPage = normalizeRequestedPage(initialPage);
		const nextArtifactType = parseKbSearchArtifactType(initialArtifactType);
		if (!didInitialSearch) {
			didInitialSearch = true;
			artifactType = nextArtifactType;
			pageNumber = nextPage;
			const snapshot = getMatchingHistorySnapshot(next, nextPage, nextArtifactType);
			if (snapshot) {
				restoreFromHistorySnapshot(snapshot);
				return;
			}
			if (next) void fetchResults(next, nextPage);
			return;
		}
		if (
			next !== submittedQuery ||
			nextPage !== pageNumber ||
			nextArtifactType !== artifactType
		) {
			query = next;
			submittedQuery = next;
			artifactType = nextArtifactType;
			pageNumber = nextPage;
			const snapshot = getMatchingHistorySnapshot(next, nextPage, nextArtifactType);
			if (snapshot) {
				restoreFromHistorySnapshot(snapshot);
				return;
			}
			void fetchResults(next, nextPage);
		}
	});

	$effect(() => {
		if (!routerReady) return;
		const snapshot = toPlainHistorySnapshot(buildHistorySnapshot());
		const serialized = JSON.stringify(snapshot);
		if (serialized === lastPersistedSnapshot) return;
		lastPersistedSnapshot = serialized;
		const currentState = page.state ? JSON.parse(JSON.stringify(page.state)) : {};
		replaceState('', { ...currentState, kbSearchResults: snapshot });
	});

	onMount(() => {
		try {
			currentLocale = getLocale();
		} catch {
			currentLocale = 'en';
		}

		void listKnowledgeStores()
			.then((result) => {
				knowledgeStores = result.results ?? [];
			})
			.catch(() => {
				// Without the store list, chosen stores show by ID.
			});
		void getKbFrontendConfig()
			.then((config) => {
				const configured = (config.supported_languages ?? [])
					.map((lang) => lang.trim().toLowerCase())
					.filter(Boolean);
				supportedLanguages =
					configured.length > 0 ? configured : Array.from(new Set([currentLocale, 'en', 'zh-cn']));
				if (!supportedLanguages.includes(currentLocale)) {
					supportedLanguages = Array.from(new Set([currentLocale, ...supportedLanguages]));
				}
			})
			.catch(() => {
				supportedLanguages = Array.from(new Set([currentLocale, 'en', 'zh-cn']));
			});
	});
</script>

{#snippet paginationControls(position: 'top' | 'bottom')}
	{#if totalPages > 1}
		<nav class="pagination {position}" aria-label={m.kb_search_results_search_result_pages()}>
			<button type="button" onclick={() => goToPage(pageNumber - 1)} disabled={pageNumber <= 1}>
				<ChevronLeftIcon size={18} />
				{m.kb_search_results_previous()}
			</button>
			<div class="pagination-pages" aria-label={m.kb_search_results_page_numbers()}>
				{#each paginationItems as item}
					{#if item === 'ellipsis'}
						<span class="pagination-ellipsis" aria-hidden="true">...</span>
					{:else}
						<button
							type="button"
							class:current={item === pageNumber}
							aria-current={item === pageNumber ? 'page' : undefined}
							aria-label={m.kb_search_results_go_to_page({ item })}
							onclick={() => goToPage(item)}
						>
							{item}
						</button>
					{/if}
				{/each}
			</div>
			<span class="pagination-summary">{m.kb_search_results_page_of({ pageNumber, totalPages })}</span>
			<button
				type="button"
				onclick={() => goToPage(pageNumber + 1)}
				disabled={pageNumber >= totalPages}
			>
				{m.kb_search_results_next()}
				<ChevronRightIcon size={18} />
			</button>
		</nav>
	{/if}
{/snippet}

<section
	class="search-page"
	style="--page-bg:{pageBg}; --surface:{surface}; --surface-soft:{surfaceSoft}; --border:{border}; --border-strong:{borderStrong}; --text-primary:{textPrimary}; --text-secondary:{textSecondary}; --text-muted:{textMuted}; --accent:{accent}; --accent-soft:{accentSoft}; --danger:{danger};"
>
	<div class="search-shell">
		<header class="search-header">
			<div>
				<p class="eyebrow">{m.kb_search_results_semos_knowledge_index()}</p>
				<h1>{m.kb_search_results_search_results()}</h1>
			</div>
			{#if payload && hasQuery}
				<p class="result-range">{m.kb_search_results_results_of({ firstResult, lastResult, total })}</p>
			{/if}
		</header>

		<form class="search-form" role="search" onsubmit={submitSearch}>
			<SearchIcon class="search-icon" size={20} strokeWidth={1.8} />
			<input
				type="search"
				bind:value={query}
				placeholder={m.kb_search_results_search_the_knowledge_base()}
				aria-label={m.kb_search_results_search_the_knowledge_base()}
				autocomplete="off"
			/>
			{#if query}
				<button type="button" class="icon-button" onclick={clearSearch} aria-label={m.kb_search_results_clear_search()}>
					<XIcon size={16} />
				</button>
			{/if}
			<label class="language-select">
				<span class="sr-only">{m.kb_search_results_language()}</span>
				<select value={currentLocale} onchange={changeLocale} aria-label={m.kb_search_results_select_language()}>
					{#each supportedLanguages as code (code)}
						<option value={code}>{LOCALE_LABELS[code] ?? code.toUpperCase()}</option>
					{/each}
				</select>
			</label>
			<button class="submit-button" type="submit" disabled={loading || !query.trim()}>
				{loading ? m.kb_search_results_searching() : m.kb_search_results_search()}
			</button>
		</form>

		<div class="store-scope-row">
			<span>{m.kb_search_results_in_stores_label()}</span>
			<ChipPicker
				options={storeOptions}
				value={searchStoreIds}
				onChange={(next) => {
					searchStoreIds = next;
					changeSearchScope();
				}}
				addLabel={m.kb_search_results_add_store()}
				emptyLabel={m.kb_search_results_no_store_chosen()}
				{darkMode}
			/>
			<input
				class="subjects-input"
				type="text"
				bind:value={subjectsText}
				onchange={changeSearchScope}
				placeholder={m.kb_search_results_subjects_placeholder()}
				aria-label={m.kb_search_results_subjects_placeholder()}
			/>
		</div>

		<div class="scope-row" aria-label={m.kb_search_results_search_scope()}>
			<span>{m.kb_search_results_search_in()}</span>
			<div class="scope-tabs">
				{#each artifactOptions as option}
					<button
						type="button"
						class:active={artifactType === option.value}
						onclick={() => selectArtifactType(option.value)}
					>
						{option.label}
					</button>
				{/each}
			</div>
		</div>

		{#if error}
			<div class="status error">{error}</div>
		{:else if loading}
			<div class="result-list" aria-label={m.kb_search_results_loading_search_results()}>
				{#each Array(5) as _, index}
					<div class="skeleton-result" aria-hidden="true">
						<span class="skeleton-title" style="width:{index === 0 ? '44%' : '32%'};"></span>
						<span class="skeleton-line"></span>
						<span class="skeleton-line short"></span>
					</div>
				{/each}
			</div>
		{:else if hasQuery && results.length > 0}
			<div class="suggestion">
				{m.kb_search_results_showing_results_for()} <strong>{submittedQuery}</strong>{m.kb_search_results_refine_by_artifact_type_when()}
			</div>

			{@render paginationControls('top')}

			<div class="result-scroll" aria-label={m.kb_search_results_search_results_page()}>
				<div class="result-list" aria-label={m.kb_search_results_search_results()}>
					{#each results as result, index}
						<article class="result-item">
							<div class="thumb" aria-hidden="true">{resultType(result).slice(0, 1)}</div>
							<div class="result-body">
								<a class="result-title" href={resultHref(result)}>
									{resultTitle(result, index)}
								</a>
								<div class="meta-line">
									<span>{resultType(result)}</span>
									{#if resultRecord(result)}
										<span>{resultRecord(result)}</span>
									{/if}
									<span>{resultSource(result)}</span>
									{#if result.knowledge_store_ids?.length}
										<span>{m.kb_search_results_result_stores({ stores: storeNames(result.knowledge_store_ids) })}</span>
									{/if}
									{#if formatScore(result)}
										<span>{m.kb_search_results_score({ result: formatScore(result) })}</span>
									{/if}
								</div>
								{#if resultSnippet(result)}
									<p class="snippet">{resultSnippet(result)}</p>
								{/if}
							</div>
						</article>
					{/each}
				</div>

				{@render paginationControls('bottom')}
			</div>
		{:else if hasQuery}
			<div class="empty-state">
				<h2>{m.kb_search_results_no_results_found()}</h2>
				<p>
					{m.kb_search_results_no_indexed_artifact_matched()} <strong>{submittedQuery}</strong>{m.kb_search_results_try_a_shorter_phrase_another()}
				</p>
			</div>
		{:else}
			<div class="empty-state">
				<h2>{m.kb_search_results_enter_a_query_to_search()}</h2>
				<p>
					{m.kb_search_results_search_across_topics_metrics_summaries()}
				</p>
			</div>
		{/if}
	</div>
</section>

<style>
	.search-page {
		min-height: 100%;
		height: 100%;
		overflow: auto;
		background:
			radial-gradient(
				circle at 52% 0%,
				color-mix(in oklch, var(--accent) 10%, transparent),
				transparent 34rem
			),
			var(--page-bg);
		color: var(--text-primary);
	}

	.search-shell {
		width: min(1120px, calc(100% - 48px));
		min-height: 0;
		height: 100%;
		box-sizing: border-box;
		margin: 0 auto;
		padding: 48px 0 72px;
		display: flex;
		flex-direction: column;
	}

	.search-header {
		flex-shrink: 0;
		display: flex;
		align-items: end;
		justify-content: space-between;
		gap: 24px;
		padding-bottom: 16px;
		border-bottom: 1px solid var(--border-strong);
	}

	.eyebrow {
		margin: 0 0 8px;
		color: var(--text-muted);
		font-size: 0.72rem;
		font-weight: 700;
		letter-spacing: 0.14em;
		text-transform: uppercase;
	}

	h1 {
		margin: 0;
		font-family: Georgia, 'Times New Roman', serif;
		font-size: 2.1rem;
		font-weight: 650;
		letter-spacing: 0;
	}

	.result-range {
		margin: 0 0 5px;
		color: var(--text-secondary);
		font-size: 0.9rem;
		white-space: nowrap;
	}

	.search-form {
		flex-shrink: 0;
		display: grid;
		grid-template-columns: auto minmax(0, 1fr) auto auto auto;
		align-items: center;
		height: 46px;
		min-height: 46px;
		margin-top: 22px;
		background: var(--surface);
		border: 1px solid var(--border-strong);
		border-radius: 8px;
		overflow: hidden;
	}

	.search-form :global(.search-icon) {
		margin-left: 14px;
		color: var(--text-muted);
	}

	.search-form input {
		min-width: 0;
		height: 46px;
		padding: 0 12px;
		background: transparent;
		border: 0;
		color: var(--text-primary);
		font-size: 0.95rem;
		outline: none;
	}

	.search-form input::placeholder {
		color: var(--text-muted);
	}

	.icon-button {
		display: grid;
		place-items: center;
		width: 32px;
		height: 32px;
		margin-right: 6px;
		border: 0;
		border-radius: 6px;
		background: transparent;
		color: var(--text-muted);
		cursor: pointer;
	}

	.icon-button:hover {
		background: var(--surface-soft);
		color: var(--text-primary);
	}

	.language-select {
		position: relative;
		display: flex;
		align-items: center;
		height: 100%;
	}

	.language-select::after {
		content: '';
		position: absolute;
		right: 14px;
		width: 8px;
		height: 8px;
		border-right: 1.6px solid currentColor;
		border-bottom: 1.6px solid currentColor;
		transform: translateY(-30%) rotate(45deg);
		pointer-events: none;
		opacity: 0.72;
	}

	.language-select select {
		appearance: none;
		min-width: 88px;
		height: 100%;
		padding: 0 34px 0 14px;
		border: 0;
		border-left: 1px solid var(--border);
		background: var(--surface);
		color: var(--text-primary);
		font: inherit;
		font-size: 0.95rem;
		cursor: pointer;
		outline: none;
	}

	.language-select select:hover {
		background: var(--surface-soft);
	}

	.language-select select:focus-visible {
		background: color-mix(in oklch, var(--surface) 72%, var(--accent-soft));
	}

	.submit-button {
		height: 46px;
		padding: 0 22px;
		border: 0;
		background: var(--accent);
		color: oklch(16% 0.012 250);
		font-size: 0.9rem;
		font-weight: 800;
		cursor: pointer;
	}

	.submit-button:disabled {
		cursor: not-allowed;
		opacity: 0.55;
	}

	.store-scope-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 10px;
		margin-top: 10px;
		font-size: 13px;
	}
	.subjects-input {
		min-width: 220px;
		padding: 4px 10px;
		border: 1px solid rgba(148, 163, 184, 0.4);
		border-radius: 999px;
		background: transparent;
		color: inherit;
		font-size: 12px;
	}
	.scope-row {
		flex-shrink: 0;
		display: flex;
		align-items: center;
		gap: 12px;
		margin-top: 10px;
		padding: 8px 0 16px;
		border-bottom: 1px solid var(--border);
		color: var(--text-secondary);
		font-size: 0.86rem;
	}

	.scope-tabs {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
	}

	.scope-tabs button {
		height: 30px;
		padding: 0 11px;
		border: 1px solid var(--border);
		border-radius: 999px;
		background: transparent;
		color: var(--text-secondary);
		font-size: 0.82rem;
		cursor: pointer;
	}

	.scope-tabs button:hover,
	.scope-tabs button.active {
		border-color: color-mix(in oklch, var(--accent) 65%, var(--border));
		background: var(--accent-soft);
		color: var(--text-primary);
	}

	.suggestion,
	.status {
		flex-shrink: 0;
		max-width: 75ch;
		margin-top: 22px;
		color: var(--text-secondary);
		font-size: 0.95rem;
		line-height: 1.55;
	}

	.status.error {
		padding: 16px 18px;
		background: color-mix(in oklch, var(--danger) 10%, transparent);
		border: 1px solid color-mix(in oklch, var(--danger) 45%, var(--border));
		border-radius: 8px;
		color: var(--danger);
	}

	.result-list {
		margin-top: 0;
	}

	.result-scroll {
		flex: 1 1 auto;
		min-height: 0;
		margin-top: 18px;
		padding-right: 10px;
		overflow-y: auto;
		scrollbar-width: thin;
		scrollbar-color: color-mix(in oklch, var(--accent) 42%, var(--border)) transparent;
	}

	.result-scroll::-webkit-scrollbar {
		width: 10px;
	}

	.result-scroll::-webkit-scrollbar-thumb {
		background: color-mix(in oklch, var(--accent) 38%, var(--border));
		border: 3px solid transparent;
		border-radius: 999px;
		background-clip: padding-box;
	}

	.result-item {
		display: grid;
		grid-template-columns: 72px minmax(0, 1fr);
		gap: 16px;
		padding: 14px 0 18px;
		border-bottom: 1px solid var(--border);
	}

	.thumb {
		display: grid;
		place-items: center;
		width: 72px;
		height: 72px;
		background: var(--surface-soft);
		border: 1px solid var(--border);
		border-radius: 6px;
		color: var(--accent);
		font-size: 1.4rem;
		font-weight: 800;
	}

	.result-title {
		color: var(--accent);
		font-size: 1.05rem;
		font-weight: 750;
		line-height: 1.35;
		text-decoration: none;
	}

	.result-title:hover {
		text-decoration: underline;
	}

	.meta-line {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		margin-top: 5px;
		color: var(--text-muted);
		font-size: 0.78rem;
	}

	.meta-line span:not(:last-child)::after {
		content: '·';
		margin-left: 8px;
		color: var(--border-strong);
	}

	.snippet {
		max-width: 76ch;
		margin: 8px 0 0;
		color: var(--text-secondary);
		font-size: 0.92rem;
		line-height: 1.55;
	}

	.pagination {
		flex-shrink: 0;
		display: flex;
		align-items: center;
		justify-content: flex-end;
		flex-wrap: wrap;
		gap: 14px;
		margin-top: 28px;
		color: var(--text-secondary);
		font-size: 0.86rem;
	}

	.pagination.top {
		justify-content: space-between;
		margin-top: 16px;
		padding: 12px 0 2px;
		border-top: 1px solid var(--border);
	}

	.pagination.bottom {
		margin-top: 28px;
	}

	.pagination button {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		height: 34px;
		padding: 0 12px;
		border: 1px solid var(--border);
		border-radius: 7px;
		background: var(--surface);
		color: var(--text-primary);
		cursor: pointer;
	}

	.pagination-pages {
		display: inline-flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 8px;
	}

	.pagination-pages button {
		min-width: 34px;
		justify-content: center;
		padding: 0 10px;
	}

	.pagination-pages button.current {
		border-color: color-mix(in oklch, var(--accent) 70%, var(--border));
		background: var(--accent-soft);
		color: var(--text-primary);
	}

	.pagination-ellipsis {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: 18px;
		color: var(--text-muted);
	}

	.pagination-summary {
		white-space: nowrap;
	}

	.pagination button:disabled {
		cursor: not-allowed;
		opacity: 0.45;
	}

	.empty-state {
		margin-top: 36px;
		padding: 28px;
		background: var(--surface);
		border: 1px dashed var(--border-strong);
		border-radius: 8px;
	}

	.empty-state h2 {
		margin: 0 0 8px;
		font-size: 1rem;
		font-weight: 750;
	}

	.empty-state p {
		max-width: 64ch;
		margin: 0;
		color: var(--text-secondary);
		font-size: 0.92rem;
		line-height: 1.55;
	}

	.skeleton-result {
		padding: 16px 0 20px;
		border-bottom: 1px solid var(--border);
	}

	.skeleton-title,
	.skeleton-line {
		display: block;
		height: 14px;
		border-radius: 999px;
		background: linear-gradient(90deg, var(--surface-soft), var(--border), var(--surface-soft));
		background-size: 220% 100%;
		animation: shimmer 1.2s ease-in-out infinite;
	}

	.skeleton-title {
		height: 18px;
		margin-bottom: 12px;
	}

	.skeleton-line {
		width: min(100%, 720px);
		margin-top: 8px;
	}

	.skeleton-line.short {
		width: min(64%, 460px);
	}

	@keyframes shimmer {
		from {
			background-position: 120% 0;
		}
		to {
			background-position: -120% 0;
		}
	}

	@media (max-width: 760px) {
		.search-shell {
			width: min(100% - 28px, 1120px);
			padding-top: 28px;
			padding-bottom: 36px;
		}

		.search-header {
			display: block;
		}

		h1 {
			font-size: 1.7rem;
		}

		.result-range {
			margin-top: 10px;
			white-space: normal;
		}

		.search-form {
			grid-template-columns: auto minmax(0, 1fr) auto auto;
		}

		.language-select {
			grid-column: 1 / -1;
			height: 44px;
			border-top: 1px solid var(--border);
		}

		.language-select select {
			width: 100%;
			border-left: 0;
		}

		.submit-button {
			grid-column: 1 / -1;
			width: 100%;
		}

		.scope-row {
			align-items: flex-start;
			flex-direction: column;
		}

		.result-item {
			grid-template-columns: 48px minmax(0, 1fr);
			gap: 12px;
		}

		.thumb {
			width: 48px;
			height: 48px;
			font-size: 1rem;
		}

		.pagination {
			justify-content: space-between;
		}
	}
</style>
