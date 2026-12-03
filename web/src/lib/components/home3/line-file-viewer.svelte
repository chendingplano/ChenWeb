<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import SearchIcon from '@lucide/svelte/icons/search';
	import SettingsIcon from '@lucide/svelte/icons/settings';
	import type { Snippet } from 'svelte';
	import type { DocStructureLine } from '$lib/services/kbService';
	import { matchesDocStructureFilter } from './doc-structure-filters.js';

	type LineItem = { line: DocStructureLine; lineKey: string; uiKey?: string };
	type FilterOption = { value: string; label: string };

	let {
		lines,
		totalCount = lines.length,
		searchBaseCount = totalCount,
		selectedLineKey = null,
		lineFilter = 'all',
		filterOptions = [],
		lineSearch = '',
		onFilterChange,
		onSearchChange,
		onSelect,
		onSettings,
		loading = false,
		errorText = '',
		emptyTitle = m.doc_structure_no_lines_loaded(),
		emptyText = m.doc_structure_select_a_record_to_load(),
		summaryText = '',
		searchTips = '',
		searchCountText = '',
		row,
		headerActions,
		listElement = $bindable<HTMLDivElement | null>(null),
		darkMode = true,
		showToolbar = true,
		showSearch = true,
		initialRenderCount = 100
	}: {
		lines: LineItem[];
		totalCount?: number;
		searchBaseCount?: number;
		selectedLineKey?: string | null;
		lineFilter?: string;
		filterOptions?: FilterOption[];
		lineSearch?: string;
		onFilterChange?: ((value: string) => void) | null;
		onSearchChange?: ((value: string) => void) | null;
		onSelect?: ((item: LineItem) => void) | null;
		onSettings?: (() => void) | null;
		loading?: boolean;
		errorText?: string;
		emptyTitle?: string;
		emptyText?: string;
		summaryText?: string;
		searchTips?: string;
		searchCountText?: string;
		row?: Snippet<[LineItem]>;
		headerActions?: Snippet;
		listElement?: HTMLDivElement | null;
		darkMode?: boolean;
		showToolbar?: boolean;
		showSearch?: boolean;
		initialRenderCount?: number;
	} = $props();

	let localFilter = $state('all');
	let localSearch = $state('');
	let localSelectedLineKey = $state<string | null>(null);
	let activeFilter = $derived(onFilterChange ? lineFilter : localFilter);
	let activeSearch = $derived(onSearchChange ? lineSearch : localSearch);
	let visibleLines = $derived.by(() => {
		if (onFilterChange || onSearchChange) return lines;
		const query = activeSearch.trim().toLocaleLowerCase();
		return lines.filter(({ line }) => {
			const matchesFilter = matchesDocStructureFilter(line, activeFilter);
			const matchesSearch = !query || (line.content ?? '').toLocaleLowerCase().includes(query);
			return matchesFilter && matchesSearch;
		});
	});
	let shownCount = $derived(visibleLines.length);
	let renderLimit = $state(initialRenderCount);
	let renderedLines = $derived(visibleLines.slice(0, Math.max(renderLimit, selectedIndex + 1)));
	let selectedIndex = $derived(selectedKey ? visibleLines.findIndex((item) => item.lineKey === selectedKey) : -1);
	let selectedKey = $derived(selectedLineKey ?? localSelectedLineKey);
	let colors = $derived(darkMode
		? { panel: '#161A22', panelAlt: '#1C212C', line: '#2A3140', lineSoft: '#1F2530', text: '#EDE7D3', secondary: '#B5AE94', muted: '#7C7560', brass: '#D4A24C', brassFaint: 'rgba(212,162,76,0.12)' }
		: { panel: '#FBF8F0', panelAlt: '#F0EADB', line: '#D7CFB8', lineSoft: '#E5DEC8', text: '#1A1410', secondary: '#5C5345', muted: '#8F8472', brass: '#B8801E', brassFaint: 'rgba(184,128,30,0.10)' });

	function updateFilter(value: string) {
		if (onFilterChange) onFilterChange(value);
		else localFilter = value;
	}

	function updateSearch(value: string) {
		if (onSearchChange) onSearchChange(value);
		else localSearch = value;
	}

	$effect(() => {
		lines;
		activeFilter;
		activeSearch;
		renderLimit = initialRenderCount;
		if (listElement) listElement.scrollTop = 0;
	});

	function handleListScroll() {
		if (!listElement || renderLimit >= visibleLines.length) return;
		if (listElement.scrollTop + listElement.clientHeight >= listElement.scrollHeight - 240) {
			renderLimit = Math.min(visibleLines.length, renderLimit + initialRenderCount);
		}
	}

	function selectItem(item: LineItem) {
		localSelectedLineKey = item.lineKey;
		onSelect?.(item);
	}

	function displayLineType(line: DocStructureLine): string {
		const corrected = line.corrected_line_type?.trim().toLowerCase();
		const type = corrected && corrected !== 'unchanged' ? corrected : line.line_type?.trim().toLowerCase();
		return type || 'unknown';
	}
</script>


<div class="line-file-viewer" class:standalone={showToolbar || showSearch} style="--panel-bg:{colors.panel};--panel-bg-alt:{colors.panelAlt};--ink-line:{colors.line};--ink-line-soft:{colors.lineSoft};--text-primary:{colors.text};--text-secondary:{colors.secondary};--text-muted:{colors.muted};--brass:{colors.brass};--brass-faint:{colors.brassFaint};">
	{#if showToolbar}
	<div class="line-viewer-header">
		<div class="line-viewer-title-group">
			<div class="line-viewer-title">{m.doc_structure_lines()}</div>
			<div class="line-viewer-summary">{summaryText || m.doc_structure_shown_total({ filteredLinesCount: shownCount, linesCount: totalCount, lineFilter: activeFilter })}</div>
		</div>
		<div class="line-viewer-controls">
			{#if filterOptions.length}
				<label class="filter-field">
					<span class="sr-only">{m.doc_structure_filter_lines_by_type()}</span>
					<select value={activeFilter} onchange={(event) => updateFilter(event.currentTarget.value)}>
						{#each filterOptions as option (option.value)}<option value={option.value}>{option.label}</option>{/each}
					</select>
				</label>
			{/if}
			{#if headerActions}{@render headerActions()}{/if}
			{#if onSettings}
				<button class="viewer-settings" type="button" onclick={onSettings}><SettingsIcon size={14} />{m.doc_structure_settings()}</button>
			{/if}
		</div>
	</div>
	{/if}
	{#if showSearch}
	<div class="search-bar">
		<div class="search-row" title={searchTips}>
			<SearchIcon size={13} aria-hidden="true" />
			<input
				type="search"
				placeholder={m.doc_structure_search_lines()}
				value={activeSearch}
				spellcheck="false"
				aria-label={m.doc_structure_search_line_content()}
				oninput={(event) => updateSearch(event.currentTarget.value)}
			/>
			{#if activeSearch}
				<span class="search-count">{searchCountText || m.doc_structure_of({ filteredLinesCount: shownCount, linesCount: searchBaseCount })}</span>
				<button class="search-clear" type="button" onclick={() => updateSearch('')} aria-label={m.doc_structure_clear_search()}>&times;</button>
			{/if}
		</div>
	</div>
	{/if}
	<div class="line-list" bind:this={listElement} onscroll={handleListScroll}>
		{#if errorText}
			<div class="line-viewer-error">{errorText}</div>
		{:else if !loading && visibleLines.length === 0}
			<div class="line-viewer-empty"><strong>{emptyTitle}</strong><span>{emptyText}</span></div>
		{:else}
			<div class="line-list-head" aria-hidden="true">
				<span>{m.doc_structure_line()}</span><span>{m.doc_structure_content()}</span><span>{m.doc_structure_line_type()}</span>
			</div>
			{#each renderedLines as item (item.uiKey ?? item.lineKey)}
				{#if row}
					{@render row(item)}
				{:else}
					<div
						class="line-item"
						class:selected={selectedKey === item.lineKey}
						role="button"
						tabindex="0"
						title={m.doc_structure_page_line({ page_number: item.line.page_number, line_number: item.line.line_number })}
						onclick={() => selectItem(item)}
						onkeydown={(event) => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); selectItem(item); } }}
					>
						<span class="line-number">{item.line.line_number < 0 ? 'new' : `L${item.line.line_number}`}</span>
						<span class="line-content">{item.line.content || '—'}</span>
						<span class="line-type">{displayLineType(item.line)}</span>
					</div>
				{/if}
			{/each}
		{/if}
	</div>
</div>

<style>
	.line-file-viewer { display:flex; flex-direction:column; min-width:0; min-height:0; height:100%; overflow:hidden; container-type:inline-size; --line-type-width:clamp(20px, calc(100cqi - 500px), 132px); --line-number-width:clamp(20px, calc(100cqi - 464px), 56px); background:var(--panel-bg); color:var(--text-primary); font-family:var(--font-sans, system-ui, sans-serif); }
	.line-file-viewer:not(.standalone) { background:transparent; }
	.line-viewer-header { display:flex; align-items:center; justify-content:space-between; gap:10px; padding:12px 14px; border-bottom:1px solid var(--ink-line-soft); }
	.line-viewer-title-group { min-width:0; }
	.line-viewer-title { font-size:14px; font-weight:700; color:var(--text-primary); }
	.line-viewer-summary { margin-top:3px; font-size:10px; color:var(--text-muted); text-transform:uppercase; letter-spacing:.06em; }
	.line-viewer-controls { display:flex; align-items:center; justify-content:flex-end; gap:8px; flex-wrap:wrap; }
	.filter-field select,.viewer-settings,.search-row input { border:1px solid var(--ink-line); background:var(--panel-bg-alt); color:var(--text-primary); }
	.filter-field select,.viewer-settings { min-height:34px; padding:0 10px; border-radius:8px; font-size:12px; }
	.viewer-settings { display:inline-flex; align-items:center; gap:6px; cursor:pointer; }
	.search-bar { flex:none; padding:8px 12px; border-bottom:1px solid var(--ink-line-soft); }
	.search-row { display:flex; align-items:center; gap:8px; min-height:34px; padding:0 10px; border:1px solid var(--ink-line); border-radius:8px; background:var(--panel-bg-alt); color:var(--text-muted); }
	.search-row input { flex:1; min-width:0; border:0; outline:none; background:transparent; color:var(--text-primary); font-size:12px; }
	.search-count { flex:none; font-size:10px; color:var(--text-muted); }
	.search-clear { border:0; background:transparent; color:var(--text-muted); cursor:pointer; }
	.line-list { display:flex; flex:1; min-height:0; flex-direction:column; gap:8px; overflow:auto; padding:10px; scrollbar-width:thin; scrollbar-color:var(--ink-line) transparent; }
	.line-list::-webkit-scrollbar { width:6px; }
	.line-list::-webkit-scrollbar-thumb { border-radius:999px; background:var(--ink-line); }
	.line-list::-webkit-scrollbar-track { background:transparent; }
	.line-list-head,.line-item { display:grid; grid-template-columns:var(--line-number-width) minmax(0,1fr) var(--line-type-width); gap:8px; align-items:center; }
	.line-list-head { flex:none; padding:0 10px 6px; color:var(--text-muted); font-size:10px; letter-spacing:.12em; text-transform:uppercase; }
	.line-item { flex:none; min-height:58px; padding:8px 10px; border:1px solid var(--ink-line-soft); border-radius:12px; background:var(--panel-bg-alt); cursor:pointer; }
	.line-item.selected { border-color:var(--brass); box-shadow:0 0 0 1px var(--brass-faint) inset; }
	.line-number,.line-type { color:var(--brass); font-family:var(--font-mono,monospace); font-size:11px; }
	.line-number { min-width:0; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
	.line-content { min-width:0; overflow:hidden; color:var(--text-primary); font-size:12px; text-overflow:ellipsis; white-space:nowrap; }
	.line-type { overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
	.line-viewer-empty { display:grid; gap:6px; place-content:center; flex:1; min-height:180px; color:var(--text-muted); text-align:center; font-size:12px; }
	.line-viewer-empty strong { color:var(--text-primary); }
	.line-viewer-error { padding:12px; color:var(--error-text,var(--crimson)); }
	.sr-only { position:absolute; width:1px; height:1px; padding:0; margin:-1px; overflow:hidden; clip:rect(0,0,0,0); white-space:nowrap; border:0; }
	@media(max-width:700px) { .line-viewer-header { align-items:flex-start; flex-direction:column; } .line-viewer-controls { justify-content:flex-start; } }
</style>
