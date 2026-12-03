<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { browser } from '$app/environment';
	import { tick, untrack } from 'svelte';
	import type { Snippet } from 'svelte';
	import SearchIcon from '@lucide/svelte/icons/search';
	import RotateCcwIcon from '@lucide/svelte/icons/rotate-ccw';
	import Settings2Icon from '@lucide/svelte/icons/settings-2';
	import {
		getKbInput,
		listKbInputs,
		type KbInputRecord,
		type ListKbInputsParams
	} from '$lib/services/kbService';
	import { kbInputRecordKey } from './metric-benchmark-record';
	import KbInputSearchDialog from './kb-input-search-dialog.svelte';
	import { knowledgeStoreState } from './knowledge-store-state.svelte';
	import {
		KB_INPUT_RECORD_BROWSER_DEFAULT_HIGHLIGHT_COLOR,
		KB_INPUT_RECORD_BROWSER_DEFAULT_LIST_WIDTH,
		KB_INPUT_RECORD_BROWSER_DEFAULT_PAGE_SIZE,
		KB_INPUT_RECORD_BROWSER_HIGHLIGHT_PRESETS,
		KB_INPUT_RECORD_BROWSER_MAX_LIST_WIDTH,
		KB_INPUT_RECORD_BROWSER_MIN_LIST_WIDTH,
		clampKbInputRecordBrowserListWidth,
		clampKbInputRecordBrowserPageSize,
		readKbInputRecordBrowserSettings,
		writeKbInputRecordBrowserSettings
	} from './kb-input-record-browser-settings.js';
	import {
		buildTopicTreeListParams,
		createDefaultRecordBrowserFilters,
		hasActiveRecordBrowserFilters,
		resolveSelectedRecordId
	} from './topic-tree-record-browser.js';

	type RecordBrowserFilters = ReturnType<typeof createDefaultRecordBrowserFilters>;

	type BrowserRecordCard = {
		id: number;
		title: string;
		subtitle?: string;
		meta?: string[];
		status?: string;
		description?: string;
		badges?: string[];
		benchmarkRuns?: string[];
	};

	let {
		darkMode = true,
		instanceKey,
		title = 'kb.inputs',
		subtitle = '',
		emptyTitle = m.kb_input_record_browser_no_records_found(),
		emptySubtitle = m.kb_input_record_browser_use_search_or_retrieve_to(),
		pageSize = KB_INPUT_RECORD_BROWSER_DEFAULT_PAGE_SIZE,
		scopeToActiveStore = false,
		selectedRecordId = null,
		selectedRecordKey = null,
		autoSelectFirstRecord = true,
		defaultListWidth = KB_INPUT_RECORD_BROWSER_DEFAULT_LIST_WIDTH,
		renderMode = 'compact',
		fitPanel = false,
		mapRecord = defaultMapRecord,
		onSelect = () => {},
		onResultsChange = () => {},
		onError = () => {},
		onFiltersChange = () => {},
		onHighlightColorChange = () => {},
		extraControls,
		cardSubtitle,
		listParams,
		listPausedMessage = ''
	}: {
		darkMode?: boolean;
		instanceKey: string;
		title?: string;
		subtitle?: string;
		emptyTitle?: string;
		emptySubtitle?: string;
		pageSize?: number;
		scopeToActiveStore?: boolean;
		selectedRecordId?: number | null;
		selectedRecordKey?: string | null;
		autoSelectFirstRecord?: boolean;
		defaultListWidth?: number;
		renderMode?: 'compact' | 'cards';
		// Use the host panel width instead of the browser's saved width and resizer.
		fitPanel?: boolean;
		mapRecord?: (record: KbInputRecord) => BrowserRecordCard;
		onSelect?: (record: KbInputRecord) => void;
		onResultsChange?: (payload: { results: KbInputRecord[]; total: number; page: number }) => void;
		onError?: (error: Error) => void;
		onFiltersChange?: (filters: RecordBrowserFilters) => void;
		onHighlightColorChange?: (color: string) => void;
		// Host-specific filters rendered in the search block, below the record id field.
		extraControls?: Snippet;
		cardSubtitle?: Snippet<[KbInputRecord]>;
		// Host-specific list filters merged into every list request; a change reloads page 1.
		listParams?: Partial<ListKbInputsParams>;
		listPausedMessage?: string;
	} = $props();

	// Fallbacks only. The host view supplies the real tokens (--panel-bg, --ink-line,
	// --brass, ...) and they cascade in; these fill the gaps for hosts that define
	// only some of them. Every rule below reads --rb-*, never a raw color.
	let panelBg = $derived(darkMode ? '#161c2b' : '#ffffff');
	let panelAlt = $derived(darkMode ? '#0f172a' : '#eef2ff');
	let border = $derived(darkMode ? '#2b3548' : '#dbe3f0');
	let borderSoft = $derived(darkMode ? 'rgba(148, 163, 184, 0.16)' : 'rgba(100, 116, 139, 0.14)');
	let textMain = $derived(darkMode ? '#e2e8f0' : '#0f172a');
	let textMuted = $derived(darkMode ? '#94a3b8' : '#64748b');
	let accent = $derived(darkMode ? '#22c55e' : '#16a34a');
	let dangerLine = $derived(darkMode ? 'rgba(248, 113, 113, 0.25)' : 'rgba(185, 28, 28, 0.22)');
	let dangerBg = $derived(darkMode ? 'rgba(127, 29, 29, 0.18)' : 'rgba(254, 226, 226, 0.75)');
	let dangerText = $derived(darkMode ? '#fecaca' : '#991b1b');
	let pagerBg = $derived(darkMode ? '#202a3d' : '#f5f1e8');

	let searchOpen = $state(false);
	let resultListEl: HTMLDivElement | null = null;

	let settingsOpen = $state(false);
	let recordIdInput = $state('');
	let pinnedMode = $state(false);
	let results = $state<KbInputRecord[]>([]);
	let filters = $state<RecordBrowserFilters>(createDefaultRecordBrowserFilters());
	let loading = $state(true);
	let loadError = $state('');
	let listPage = $state(1);
	let listTotal = $state(0);
	let listJumpInput = $state('1');
	let listWidth = $state(clampKbInputRecordBrowserListWidth(untrack(() => defaultListWidth)));
	let selectedRecordIdInternal = $state<number | null>(untrack(() => selectedRecordId));
	let lastEmittedRecordId = $state<number | null>(null);
	let lastEmittedRecordKey: string | null = null;
	let justEmitted = $state(false);
	let resizing = $state(false);
	let settingsHydrated = $state(false);

	let highlightColor = $state(KB_INPUT_RECORD_BROWSER_DEFAULT_HIGHLIGHT_COLOR);
	$effect(() => onHighlightColorChange(highlightColor));
	let effectivePageSize = $state(clampKbInputRecordBrowserPageSize(untrack(() => pageSize)));
	let listTotalPages = $derived(Math.max(1, Math.ceil(listTotal / effectivePageSize)));
	let resetDisabled = $derived(!hasActiveRecordBrowserFilters(filters) && !pinnedMode && recordIdInput.trim() === '');

	$effect(() => {
		if (!settingsHydrated && browser) {
			const saved = readKbInputRecordBrowserSettings(localStorage, instanceKey);
			listWidth = clampKbInputRecordBrowserListWidth(saved.listWidth ?? defaultListWidth);
			effectivePageSize = clampKbInputRecordBrowserPageSize(saved.pageSize ?? pageSize);
			if (saved.highlightColor) highlightColor = saved.highlightColor;
			settingsHydrated = true;
		}
	});

	$effect(() => {
		if (
			selectedRecordId != null &&
			selectedRecordId !== selectedRecordIdInternal
		) {
			if (justEmitted) {
				// We just called onSelect() for a different record.
				// The parent's selectedRecordId prop still holds the old
				// value (the async handler hasn't finished yet).  Do NOT
				// sync the stale value back — that causes an oscillation
				// where the browser keeps toggling between two records.
				return;
			}
			selectedRecordIdInternal = selectedRecordId;
		}
	});

	// Clear justEmitted once the parent acknowledges our emit by
	// updating selectedRecordId to match.
	$effect(() => {
		if (justEmitted && selectedRecordId === lastEmittedRecordId) {
			justEmitted = false;
		}
	});

	// Initial load only — must not depend on selectedRecordIdInternal.
	// loadRecords() itself can reset selectedRecordIdInternal (e.g. when a
	// record isn't found on the reloaded page), which would otherwise
	// retrigger this effect and, combined with the prop-sync effect above,
	// flood the backend with repeated page-1 requests forever. Every other
	// place that needs a reload (pagination, search dialog, reset filters)
	// already calls loadRecords explicitly.
	$effect(() => {
		if (settingsHydrated) {
			untrack(() => void loadRecords(1, selectedRecordIdInternal));
		}
	});

	// Reload when the host's listParams change. The first run only records the
	// key: the initial-load effect above already fetched with these params.
	let listParamsKey = $derived(JSON.stringify([listParams ?? {}, listPausedMessage]));
	let lastListParamsKey: string | null = null;
	$effect(() => {
		const key = listParamsKey;
		if (!settingsHydrated) return;
		if (lastListParamsKey === null || key === lastListParamsKey) {
			lastListParamsKey = key;
			return;
		}
		lastListParamsKey = key;
		untrack(() => {
			if (listParams?.hasGoldMetrics) {
				emitSelectedRecord(null);
				results = [];
				pinnedMode = false;
				recordIdInput = '';
			}
			void loadRecords(1, selectedRecordIdInternal);
		});
	});

	function saveSettings(next: Partial<{ listWidth: number; pageSize: number; highlightColor: string }>) {
		const mergedWidth = clampKbInputRecordBrowserListWidth(next.listWidth ?? listWidth);
		const mergedPageSize = clampKbInputRecordBrowserPageSize(next.pageSize ?? effectivePageSize);
		const mergedHighlight =
			typeof next.highlightColor === 'string' && /^#[0-9a-fA-F]{6}$/.test(next.highlightColor)
				? next.highlightColor
				: highlightColor;
		listWidth = mergedWidth;
		effectivePageSize = mergedPageSize;
		highlightColor = mergedHighlight;
		if (browser) {
			writeKbInputRecordBrowserSettings(localStorage, instanceKey, {
				listWidth: mergedWidth,
				pageSize: mergedPageSize,
				highlightColor: mergedHighlight
			});
		}
	}

	function applyFilters(nextFilters: RecordBrowserFilters) {
		filters = { ...nextFilters };
		onFiltersChange(filters);
	}

	function formatMaybeDate(value?: string) {
		if (!value) return '—';
		return value.replace('T', ' ').slice(0, 19);
	}

	function statusText(record: KbInputRecord) {
		const matched = [...(record.status ?? [])].reverse().find((item) => item != null);
		if (!matched) return 'pending';
		return (
			matched.proc_status?.trim() ||
			matched['proc-status']?.trim() ||
			matched.status?.trim() ||
			'pending'
		);
	}

	function defaultMapRecord(record: KbInputRecord): BrowserRecordCard {
		return {
			id: record.id,
			title:
				record.title?.trim() ||
				record.name?.trim() ||
				record.file_name?.trim() ||
				m.kb_input_record_browser_record({ id: record.id }),
			subtitle: record.file_name?.trim() || record.name?.trim() || '—',
			meta: [record.doc_no?.trim() || '—', record.parser_name?.trim() || '—'],
			status: statusText(record),
			description: formatMaybeDate(record.create_time),
			badges: [record.type?.trim() || '—']
		};
	}

	function emitSelectedRecord(record: KbInputRecord | null, force = false) {
		selectedRecordIdInternal = record?.id ?? null;
		if (!record) {
			lastEmittedRecordId = null;
			lastEmittedRecordKey = null;
			justEmitted = false;
			return;
		}
		const key = kbInputRecordKey(record);
		if (!force && lastEmittedRecordKey === key) return;
		lastEmittedRecordId = record.id;
		lastEmittedRecordKey = key;
		justEmitted = true;
		onSelect(record);
	}

	async function scrollSelectedIntoView() {
		await tick();
		const list = resultListEl;
		if (!list) return;
		const card = list.querySelector('.record-browser-card.selected, .record-card.selected') as HTMLElement | null;
		if (!card) return;
		const listRect = list.getBoundingClientRect();
		const cardRect = card.getBoundingClientRect();
		const relativeTop = cardRect.top - listRect.top + list.scrollTop;
		const relativeBottom = relativeTop + cardRect.height;
		const visTop = list.scrollTop;
		const visBottom = visTop + list.clientHeight;
		if (relativeTop >= visTop && relativeBottom <= visBottom) return;
		const targetScrollTop = relativeTop - list.clientHeight / 2 + cardRect.height / 2;
		list.scrollTo({ top: Math.max(0, targetScrollTop), behavior: 'smooth' });
	}

	let listRequestVersion = 0;
	async function loadRecords(page = listPage, preferredRecordId = selectedRecordIdInternal) {
		const requestVersion = ++listRequestVersion;
		if (listPausedMessage) {
			results = [];
			listTotal = 0;
			listPage = 1;
			listJumpInput = '1';
			loading = false;
			loadError = '';
			emitSelectedRecord(null);
			onResultsChange({ results, total: 0, page: 1 });
			return;
		}
		loading = true;
		loadError = '';
		try {
			const response = await listKbInputs({
				...buildTopicTreeListParams({
					page,
					pageSize: effectivePageSize,
					activeStoreId: knowledgeStoreState.activeStore?.id ?? null,
					scopeToActiveStore,
					filters
				}),
				...listParams,
				...(listParams?.hasGoldMetrics && recordIdInput.trim() ? { recordId: recordIdInput.trim() } : {})
			});
			if (requestVersion !== listRequestVersion) return;
			results = response.results ?? [];
			listTotal = Math.max(0, response.total ?? 0);
			listPage = Math.max(1, response.page ?? page);
			listJumpInput = String(listPage);
			onResultsChange({ results, total: listTotal, page: listPage });

			const nextRecordId = resolveSelectedRecordId({
				records: results,
				selectedRecordId: preferredRecordId,
				autoSelectFirstRecord
			});
			const nextRecord = results.find((record) => record.id === nextRecordId && kbInputRecordKey(record) === selectedRecordKey)
				?? results.find((record) => record.id === nextRecordId) ?? null;
			emitSelectedRecord(nextRecord, nextRecordId !== preferredRecordId);
			void scrollSelectedIntoView();
		} catch (error) {
			if (requestVersion !== listRequestVersion) return;
			results = [];
			listTotal = 0;
			listPage = 1;
			listJumpInput = '1';
			loadError =
				error instanceof Error ? error.message : m.kb_input_record_browser_failed_to_load_kb_inputs();
			selectedRecordIdInternal = null;
			lastEmittedRecordId = null;
			onError(error instanceof Error ? error : new Error(loadError));
		} finally {
			if (requestVersion === listRequestVersion) loading = false;
		}
	}

	async function retrieveRecord() {
		if (listPausedMessage || listParams?.hasGoldMetrics) {
			const id = Number(recordIdInput.trim());
			await loadRecords(1, Number.isInteger(id) && id > 0 ? id : null);
			return;
		}
		const recordId = Number(recordIdInput.trim());
		loadError = '';
		if (recordIdInput.trim() === '') {
			await loadRecords(1, selectedRecordIdInternal);
			return;
		}
		if (!Number.isFinite(recordId) || recordId <= 0) {
			loadError = m.kb_input_record_browser_enter_a_valid_record_id();
			return;
		}

		loading = true;
		try {
			const response = await getKbInput(recordId);
			results = [response.record];
			listTotal = 1;
			listPage = 1;
			listJumpInput = '1';
			emitSelectedRecord(response.record, true);
			onResultsChange({ results, total: 1, page: 1 });
			void scrollSelectedIntoView();
		} catch (error) {
			results = [];
			listTotal = 0;
			selectedRecordIdInternal = null;
			loadError =
				error instanceof Error ? error.message : m.kb_input_record_browser_failed_to_retrieve_kb_inputs();
			onError(error instanceof Error ? error : new Error(loadError));
		} finally {
			loading = false;
		}
	}

	async function prevPage() {
		if (listPage <= 1 || loading || recordIdInput.trim() !== '' || pinnedMode) return;
		await loadRecords(listPage - 1, selectedRecordIdInternal);
	}

	async function nextPage() {
		if (listPage >= listTotalPages || loading || recordIdInput.trim() !== '' || pinnedMode) return;
		await loadRecords(listPage + 1, selectedRecordIdInternal);
	}

	async function jumpToPage() {
		if (loading || recordIdInput.trim() !== '' || pinnedMode) return;
		const parsed = Number(listJumpInput.trim());
		if (!Number.isFinite(parsed)) {
			listJumpInput = String(listPage);
			return;
		}
		const target = Math.max(1, Math.min(listTotalPages, Math.trunc(parsed)));
		listJumpInput = String(target);
		if (target === listPage) return;
		await loadRecords(target, selectedRecordIdInternal);
	}

	async function resetFilters() {
		if (resetDisabled) return;
		recordIdInput = '';
		pinnedMode = false;
		applyFilters(createDefaultRecordBrowserFilters());
		await loadRecords(1, null);
	}

	function chooseRecord(record: KbInputRecord) {
		emitSelectedRecord(record, true);
	}

	function startResize(event: PointerEvent) {
		event.preventDefault();
		const startX = event.clientX;
		const startWidth = listWidth;
		resizing = true;
		document.body.style.cursor = 'col-resize';
		document.body.style.userSelect = 'none';

		const handleMove = (moveEvent: PointerEvent) => {
			saveSettings({
				listWidth: clampKbInputRecordBrowserListWidth(startWidth + (moveEvent.clientX - startX))
			});
		};
		const handleUp = () => {
			resizing = false;
			document.body.style.cursor = '';
			document.body.style.userSelect = '';
			window.removeEventListener('pointermove', handleMove);
			window.removeEventListener('pointerup', handleUp);
			window.removeEventListener('pointercancel', handleUp);
		};

		window.addEventListener('pointermove', handleMove);
		window.addEventListener('pointerup', handleUp, { once: true });
		window.addEventListener('pointercancel', handleUp, { once: true });
	}

	function onResizerKeydown(event: KeyboardEvent) {
		if (event.key === 'ArrowLeft') {
			event.preventDefault();
			saveSettings({ listWidth: listWidth - 16 });
		} else if (event.key === 'ArrowRight') {
			event.preventDefault();
			saveSettings({ listWidth: listWidth + 16 });
		}
	}
</script>

<div
	class="browser-shell"
	style={`--rb-panel: var(--panel-bg, ${panelBg}); --rb-panel-alt: var(--panel-bg-alt, ${panelAlt}); --rb-line: var(--ink-line, ${border}); --rb-line-soft: var(--ink-line-soft, ${borderSoft}); --rb-text: var(--text-primary, ${textMain}); --rb-muted: var(--text-secondary, ${textMuted}); --rb-accent: var(--brass, ${accent}); --rb-danger-line:${dangerLine}; --rb-danger-bg:${dangerBg}; --rb-danger-text:${dangerText}; --rb-pager-bg:${pagerBg}; --highlight:${highlightColor}; width:${fitPanel ? '100%' : `${listWidth}px`};`}
>
	<KbInputSearchDialog
		bind:open={searchOpen}
		initialFilters={filters}
		{scopeToActiveStore}
		{darkMode}
		onSelect={async (records, nextFilters) => {
			recordIdInput = '';
			applyFilters(nextFilters);
			if (listPausedMessage || listParams?.hasGoldMetrics) {
				pinnedMode = false;
				if (records.length === 1) recordIdInput = String(records[0].id);
				await loadRecords(1, records.length === 1 ? records[0].id : null);
				return;
			}
			if (records.length === 1) {
				// Pin the picked record and emit it directly. Re-querying page 1
				// here (loadRecords) silently drops the selection whenever the
				// picked record is not on the first page.
				pinnedMode = false;
				results = records;
				listTotal = 1;
				listPage = 1;
				listJumpInput = '1';
				onResultsChange({ results, total: 1, page: 1 });
				emitSelectedRecord(records[0], true);
			} else {
				pinnedMode = true;
				results = records;
				listTotal = records.length;
				listPage = 1;
				listJumpInput = '1';
				onResultsChange({ results, total: listTotal, page: 1 });
				const first = records[0] ?? null;
				emitSelectedRecord(first, true);
			}
		}}
	/>

	<div class="panel">
		<div class="left-controls">
			<label class="field">
				<span class="field-label">{m.kb_input_record_browser_record_id()}</span>
				<div class="field-row">
					<input
						type="text"
						inputmode="numeric"
						bind:value={recordIdInput}
						placeholder="e.g. 1042"
						onkeydown={(event) => {
							if (event.key === 'Enter') {
								void retrieveRecord();
							}
						}}
					/>
					<button type="button" class="ghost search-btn" onclick={() => (searchOpen = true)} title={m.kb_input_record_browser_search_records_from_kb_inputs()}>
						<SearchIcon class="h-4 w-4" />
						{m.kb_input_record_browser_search()}
					</button>
				</div>
			</label>

			{#if extraControls}
				{@render extraControls()}
			{/if}

			<div class="action-row">
				<button type="button" class="retrieve-btn" onclick={retrieveRecord} disabled={loading}>
					{#if loading}{m.kb_input_record_browser_loading()}{:else}<span class="retrieve-arrow">→</span>{m.kb_input_record_browser_retrieve()}{/if}
				</button>
				<button type="button" class="ghost reset-btn" onclick={() => void resetFilters()} disabled={resetDisabled}>
					<RotateCcwIcon class="h-4 w-4" />
					{m.kb_input_record_browser_reset()}
				</button>
				<button type="button" class="ghost settings-btn" onclick={() => (settingsOpen = !settingsOpen)}>
					<Settings2Icon class="h-4 w-4" />
					{m.kb_input_record_browser_settings()}
				</button>
			</div>

			{#if subtitle}
				<div class="control-copy">{subtitle}</div>
			{/if}

			{#if loadError}
				<div class="error">{loadError}</div>
			{/if}
		</div>

		<div class="left-meta">
			<div class="left-meta-title">{title}</div>
			<div class="left-meta-count">
				{#if pinnedMode}
					{m.kb_input_record_browser_pinned({ resultsCount: results.length })}
				{:else}
					{m.kb_input_record_browser_found({ listTotal })}
				{/if}
			</div>
		</div>

		{#if listTotal > effectivePageSize && !pinnedMode}
			<div class="list-pager">
				<button class="pager-btn" onclick={prevPage} disabled={listPage <= 1 || loading || recordIdInput.trim() !== ''}
					>{m.kb_input_record_browser_prev()}</button
				>
				<div class="pager-meta">
					<span>{m.kb_input_record_browser_page({ listPage, listTotalPages })}</span>
					<span>{m.kb_input_record_browser_on_page({ resultsCount: results.length })}</span>
					<div class="pager-jump">
						<label for={`kb-browser-jump-${instanceKey}`}>{m.kb_input_record_browser_go()}</label>
						<input
							id={`kb-browser-jump-${instanceKey}`}
							type="number"
							min="1"
							max={listTotalPages}
							bind:value={listJumpInput}
							disabled={recordIdInput.trim() !== ''}
							onkeydown={(event) => {
								if (event.key === 'Enter') {
									void jumpToPage();
								}
							}}
						/>
						<button class="pager-btn pager-go" onclick={jumpToPage} disabled={loading || recordIdInput.trim() !== ''}>
							{m.kb_input_record_browser_jump()}
						</button>
					</div>
				</div>
				<button class="pager-btn" onclick={nextPage} disabled={listPage >= listTotalPages || loading || recordIdInput.trim() !== ''}
					>{m.kb_input_record_browser_next()}</button
				>
			</div>
		{/if}

		<div class="result-list" bind:this={resultListEl}>
			{#if listPausedMessage}
				<div class="empty-state">{listPausedMessage}</div>
			{:else if loading}
				<div class="empty-state">{m.kb_input_record_browser_loading_records()}</div>
			{:else if results.length === 0}
				<div class="empty-state">
					<div class="empty-title">{emptyTitle}</div>
					<div class="empty-copy">{emptySubtitle}</div>
				</div>
			{:else if renderMode === 'cards'}
				{#each results as record (kbInputRecordKey(record))}
					{@const display = mapRecord(record)}
					<button
						type="button"
						class="record-card"
						class:selected={kbInputRecordKey(record) === (selectedRecordKey ?? String(selectedRecordIdInternal))}
						onclick={() => chooseRecord(record)}
					>
						<div class="record-head">
							<div>
								<div class="record-title">{display.title}</div>
								<div class="record-subtitle">{#if cardSubtitle}{@render cardSubtitle(record)}{:else}{display.subtitle || '—'}{/if}</div>
							</div>
							<div class="record-status">{display.status || '—'}</div>
						</div>
						<div class="record-meta">
							{#each display.meta ?? [] as meta}
								<span>{meta}</span>
							{/each}
						</div>
						<p>{display.description || m.kb_input_record_browser_select_this_record_to_continue()}</p>
					</button>
				{/each}
			{:else}
				{#each results as record, idx (kbInputRecordKey(record))}
					{@const display = mapRecord(record)}
					<button
						type="button"
						class="record-browser-card"
						class:selected={kbInputRecordKey(record) === (selectedRecordKey ?? String(selectedRecordIdInternal))}
						onclick={() => chooseRecord(record)}
					>
						<div class="card-rule" aria-hidden="true"></div>
						<div class="card-body">
							<div class="card-row-top">
								<div class="card-index">
									№ {String((listPage - 1) * effectivePageSize + idx + 1).padStart(3, '0')}
									<span class="card-id">{m.kb_input_record_browser_id({ id: record.id })}</span>
								</div>
								<div class="card-conf mono" title={m.kb_input_record_browser_type()}>{display.badges?.[0] || '—'}</div>
							</div>
							<div class="card-name">{display.title}</div>
							<div class="card-desc">{display.meta?.[0] ? m.kb_input_record_browser_doc_no({ meta: display.meta[0] }) : m.kb_input_record_browser_doc_no_2()}</div>
							{#each display.benchmarkRuns ?? [] as run}
								<div class="card-desc">{run}</div>
							{/each}
							<div class="card-foot">
								<span>{display.description || formatMaybeDate(record.create_time)}</span>
							</div>
						</div>
					</button>
				{/each}
			{/if}
		</div>
	</div>

	{#if !fitPanel}
		<button
			type="button"
			class="browser-resizer"
			class:active={resizing}
			aria-label={m.kb_input_record_browser_resize_record_browser()}
			onpointerdown={startResize}
			onkeydown={onResizerKeydown}
		>
			<span class="browser-resizer-grip" aria-hidden="true"></span>
		</button>
	{/if}

	{#if settingsOpen}
		<div class="settings-popover">
			<div class="settings-title">{m.kb_input_record_browser_record_browser_settings()}</div>
			<label class="field settings-field">
				<span class="field-label">{m.kb_input_record_browser_page_size({ effectivePageSize })}</span>
				<input
					type="range"
					min="10"
					max="200"
					step="5"
					value={effectivePageSize}
					oninput={(event) => {
						saveSettings({ pageSize: Number((event.currentTarget as HTMLInputElement).value) });
					}}
					onchange={() => void loadRecords(1, selectedRecordIdInternal)}
				/>
			</label>
			{#if !fitPanel}
				<label class="field settings-field">
					<span class="field-label">{m.kb_input_record_browser_list_width_px({ listWidth })}</span>
					<input
						type="range"
						min={KB_INPUT_RECORD_BROWSER_MIN_LIST_WIDTH}
						max={KB_INPUT_RECORD_BROWSER_MAX_LIST_WIDTH}
						step="4"
						value={listWidth}
						oninput={(event) => {
							saveSettings({ listWidth: Number((event.currentTarget as HTMLInputElement).value) });
						}}
					/>
				</label>
			{/if}
			<div class="field settings-field">
				<span class="field-label">{m.kb_input_record_browser_highlight_color()}</span>
				<div class="color-presets">
					{#each KB_INPUT_RECORD_BROWSER_HIGHLIGHT_PRESETS as preset}
						<button
							type="button"
							class="color-swatch"
							class:active={highlightColor === preset}
							style={`background: ${preset}`}
							title={preset}
							onclick={() => saveSettings({ highlightColor: preset })}
						></button>
					{/each}
				</div>
				<label class="color-custom-row">
					<input
						type="color"
						value={highlightColor}
						oninput={(e) => saveSettings({ highlightColor: (e.currentTarget as HTMLInputElement).value })}
					/>
					<span class="color-custom-label">{m.kb_input_record_browser_custom()}</span>
					<span class="color-custom-hex mono">{highlightColor}</span>
				</label>
			</div>
			<div class="settings-actions">
				<button type="button" class="ghost settings-close" onclick={() => (settingsOpen = false)}>{m.kb_input_record_browser_close()}</button>
			</div>
		</div>
	{/if}
</div>

<style>
	.browser-shell {
		position: relative;
		min-width: 0;
		height: 100%;
		display: flex;
		flex-direction: column;
	}
	.panel {
		display: flex;
		min-height: 0;
		flex: 1;
		flex-direction: column;
		border-radius: 24px;
		border: 1px solid var(--rb-line);
		background: var(--rb-panel);
		overflow: hidden;
	}
	.left-controls { padding: 1rem; border-bottom: 1px solid var(--rb-line-soft); }
	.field { display: block; }
	.field-label {
		display: block;
		margin-bottom: 0.6rem;
		font-size: 0.72rem;
		font-weight: 700;
		letter-spacing: 0.12em;
		text-transform: uppercase;
		color: var(--rb-muted);
	}
	.field-row { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 0.75rem; }
	.field-row input {
		width: 100%;
		min-width: 0;
		border-radius: 0;
		border: 1px solid var(--rb-line);
		background: var(--rb-panel-alt);
		padding: 0.95rem 1rem;
		font-size: 0.95rem;
		color: var(--rb-text);
	}
	.field-row input:focus-visible {
		outline: none;
		border-color: var(--rb-accent);
	}
	.ghost {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 0.45rem;
		border-radius: 14px;
		border: 1px solid var(--rb-line);
		background: var(--rb-panel-alt);
		color: var(--rb-text);
		cursor: pointer;
		transition: border-color 150ms, background 150ms;
	}
	.ghost:hover:not(:disabled) {
		border-color: var(--rb-accent);
		background: var(--rb-panel);
	}
	.ghost:disabled { opacity: 0.45; cursor: not-allowed; }
	.search-btn { padding-inline: 1rem; }
	.action-row { display: grid; grid-template-columns: minmax(0, 1fr) auto auto; gap: 0.6rem; margin-top: 1rem; }
	.retrieve-btn {
		width: 100%;
		height: 40px;
		border: 1px solid var(--rb-accent);
		border-radius: 14px;
		background: var(--rb-accent);
		color: var(--rb-panel);
		padding: 0 1rem;
		font-size: 1rem;
		font-weight: 700;
		cursor: pointer;
	}
	.retrieve-btn:disabled { opacity: 0.7; cursor: default; }
	.retrieve-arrow { margin-right: 0.45rem; }
	.reset-btn, .settings-btn { height: 40px; padding: 0 0.9rem; }
	.control-copy { margin-top: 0.85rem; font-size: 0.82rem; line-height: 1.5; color: var(--rb-muted); }
	.error {
		margin-top: 0.85rem;
		border-radius: 14px;
		border: 1px solid var(--rb-danger-line);
		background: var(--rb-danger-bg);
		padding: 0.75rem 0.9rem;
		color: var(--rb-danger-text);
		font-size: 0.86rem;
	}
	.left-meta {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		padding: 1rem;
		border-bottom: 1px solid var(--rb-line-soft);
	}
	.left-meta-title { font-size: 0.95rem; font-weight: 700; color: var(--rb-text); }
	.left-meta-count {
		font-size: 0.72rem;
		font-weight: 700;
		letter-spacing: 0.16em;
		text-transform: uppercase;
		color: var(--rb-accent);
	}
	.result-list {
		display: flex;
		min-height: 0;
		flex: 1;
		flex-direction: column;
		overflow: auto;
		padding: 0 1rem 1rem;
		gap: 0.8rem;
		scrollbar-width: thin;
		scrollbar-color: var(--rb-line) transparent;
	}
	.result-list::-webkit-scrollbar {
		width: 6px;
	}
	.result-list::-webkit-scrollbar-thumb {
		background: var(--rb-line);
		border-radius: 999px;
	}
	.result-list::-webkit-scrollbar-track {
		background: transparent;
	}
	.empty-state {
		display: grid;
		place-items: center;
		min-height: 260px;
		text-align: center;
		color: var(--rb-muted);
		padding: 1rem;
	}
	.empty-title { font-weight: 700; color: var(--rb-text); }
	.empty-copy { margin-top: 0.45rem; font-size: 0.85rem; line-height: 1.5; }
	.record-browser-card,
	.record-card {
		text-align: left;
		cursor: pointer;
		flex-shrink: 0;
		transition: border-color 150ms, background 150ms;
	}
	.record-browser-card {
		display: grid;
		grid-template-columns: 4px minmax(0, 1fr);
		padding: 0;
		border: 1px solid var(--rb-line-soft);
		background: var(--record-card-bg, var(--rb-panel-alt));
		overflow: hidden;
	}
	.record-browser-card:hover,
	.record-card:hover {
		border-color: var(--rb-accent);
		background: var(--rb-panel);
	}
	.record-browser-card:hover .card-rule { background: var(--rb-accent); }
	.record-browser-card.selected,
	.record-card.selected {
		border-color: var(--highlight);
		background: var(--highlight);
	}
	.card-rule { background: var(--rb-line); transition: background 150ms; }
	.record-browser-card.selected .card-rule { background: var(--rb-panel); }
	.record-browser-card.selected .card-index,
	.record-browser-card.selected .card-conf,
	.record-browser-card.selected .card-name,
	.record-browser-card.selected .card-desc,
	.record-browser-card.selected .card-foot { color: #fff !important; }
	.record-card.selected,
	.record-card.selected * { color: #fff !important; }
	.card-body { padding: 0.95rem 1rem 1rem; }
	.card-row-top, .record-head {
		display: flex;
		justify-content: space-between;
		gap: 0.75rem;
		align-items: flex-start;
	}
	.card-index, .record-status, .card-conf {
		font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
		font-size: 0.7rem;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--rb-muted);
	}
	.card-id { display: block; margin-top: 0.25rem; opacity: 0.7; }
	.card-name, .record-title { margin-top: 0.65rem; font-weight: 700; color: var(--rb-text); }.record-head > div:first-child { min-width: 0; flex: 1; }.record-title, .record-subtitle { white-space: normal; overflow-wrap: anywhere; }
	.record-subtitle, .card-desc, .record-meta, .record-card p, .card-foot { color: var(--rb-muted); }
	.card-desc { margin-top: 0.4rem; font-size: 0.84rem; }
	.card-foot { margin-top: 0.75rem; }
	.record-card {
		border: 1px solid var(--rb-line-soft);
		background: var(--record-card-bg, var(--rb-panel-alt));
		padding: 1rem;
	}
	.record-meta {
		display: flex;
		gap: 0.6rem;
		flex-wrap: wrap;
		margin-top: 0.6rem;
		font-size: 0.78rem;
	}
	.record-card p { margin: 0.8rem 0 0; font-size: 0.85rem; line-height: 1.5; }
	.list-pager {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		padding: 10px 16px 14px;
		border-top: 1px solid var(--rb-line-soft);
		border-bottom: 1px solid var(--rb-line-soft);
		background: var(--rb-pager-bg);
	}
	.pager-btn {
		font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
		font-size: 11px;
		padding: 6px 10px;
		border: 1px solid var(--rb-line);
		background: var(--rb-panel-alt);
		color: var(--rb-text);
		cursor: pointer;
	}
	.pager-btn:disabled { opacity: 0.45; cursor: not-allowed; }
	.pager-meta {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 2px;
		font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
		font-size: 10px;
		letter-spacing: 0.05em;
		color: var(--rb-muted);
	}
	.pager-jump { display: inline-flex; align-items: center; gap: 6px; margin-top: 4px; }
	.pager-jump label {
		font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
		font-size: 10px;
		color: var(--rb-muted);
		text-transform: uppercase;
		letter-spacing: 0.05em;
	}
	.pager-jump input {
		width: 58px;
		padding: 4px 6px;
		font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
		font-size: 11px;
		background: var(--rb-panel-alt);
		color: var(--rb-text);
		border: 1px solid var(--rb-line);
	}
	.pager-go { padding: 4px 8px; font-size: 10px; }
	.browser-resizer {
		position: absolute;
		top: 0;
		right: -8px;
		bottom: 0;
		width: 16px;
		padding: 0;
		border: 0;
		background: transparent;
		cursor: col-resize;
		outline: none;
	}
	.browser-resizer::before {
		content: '';
		position: absolute;
		top: 0;
		bottom: 0;
		left: 7px;
		width: 1px;
		background: var(--rb-line);
		opacity: 0.8;
	}
	.browser-resizer-grip {
		position: absolute;
		top: 50%;
		left: 50%;
		width: 8px;
		height: 52px;
		transform: translate(-50%, -50%);
		border-radius: 999px;
		background: radial-gradient(circle, var(--rb-muted) 22%, transparent 24%) center 6px / 6px 12px repeat-y, var(--rb-panel);
		border: 1px solid var(--rb-line-soft);
	}
	.browser-resizer.active .browser-resizer-grip,
	.browser-resizer:hover .browser-resizer-grip,
	.browser-resizer:focus-visible .browser-resizer-grip {
		border-color: var(--rb-accent);
	}
	.settings-popover {
		position: absolute;
		top: 1rem;
		right: 1rem;
		z-index: 20;
		width: min(320px, calc(100% - 2rem));
		border-radius: 18px;
		border: 1px solid var(--rb-line);
		background: var(--rb-panel);
		padding: 1rem;
		box-shadow: 0 30px 80px color-mix(in srgb, var(--rb-line) 45%, transparent);
	}
	.settings-title { font-size: 0.9rem; font-weight: 700; color: var(--rb-text); }
	.settings-field { margin-top: 1rem; }
	.settings-field input[type='range'] { width: 100%; }
	.settings-actions { display: flex; justify-content: flex-end; margin-top: 1rem; }
	.settings-close { padding: 0.65rem 0.9rem; }
	.color-presets {
		display: flex;
		flex-wrap: wrap;
		gap: 0.45rem;
		margin-top: 0.5rem;
	}
	.color-swatch {
		width: 24px;
		height: 24px;
		border-radius: 50%;
		border: 2px solid transparent;
		cursor: pointer;
		padding: 0;
		transition: transform 0.1s, border-color 0.1s;
	}
	.color-swatch:hover { transform: scale(1.15); }
	.color-swatch.active {
		border-color: var(--rb-text);
		transform: scale(1.15);
	}
	.color-custom-row {
		display: flex;
		align-items: center;
		gap: 0.6rem;
		margin-top: 0.65rem;
		cursor: pointer;
	}
	.color-custom-row input[type='color'] {
		width: 28px;
		height: 28px;
		border: none;
		border-radius: 50%;
		padding: 0;
		cursor: pointer;
		background: none;
	}
	.color-custom-label { font-size: 0.8rem; color: var(--rb-muted); }
	.color-custom-hex {
		font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
		font-size: 0.75rem;
		color: var(--rb-muted);
		opacity: 0.7;
	}
	@media (max-width: 980px) {
		.browser-shell { width: 100% !important; }
		.browser-resizer { display: none; }
	}
</style>
