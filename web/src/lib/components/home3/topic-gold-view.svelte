<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import KbInputRecordBrowser from '$lib/components/home3/kb-input-record-browser.svelte';
	import GoldRunFilters from '$lib/components/home3/gold-run-filters.svelte';
	import PdfViewWindow from '$lib/components/home3/pdf-view-window.svelte';
	import { GoldRunFilter, goldRunBadges } from './gold-run-filter.svelte';
	import { kbInputRecordKey, metricBenchmarkSelection } from './metric-benchmark-record';
	import {
		getRawLines,
		listGoldTopics,
		type GoldTopicRecord,
		type KbInputRecord,
		type RawLine
	} from '$lib/services/kbService';
	import type { PdfPageViewport } from '$lib/components/home3/shared-pdf-viewer.svelte';
	import PanelLeftCloseIcon from '@lucide/svelte/icons/panel-left-close';
	import PanelLeftOpenIcon from '@lucide/svelte/icons/panel-left-open';
	import PanelRightCloseIcon from '@lucide/svelte/icons/panel-right-close';
	import PanelRightOpenIcon from '@lucide/svelte/icons/panel-right-open';
	import SearchIcon from '@lucide/svelte/icons/search';
	import XIcon from '@lucide/svelte/icons/x';
	import ChevronLeftIcon from '@lucide/svelte/icons/chevron-left';
	import ChevronRightIcon from '@lucide/svelte/icons/chevron-right';
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import RotateCwIcon from '@lucide/svelte/icons/rotate-cw';

	type LangMode = 'both' | 'zh' | 'en';
	type ResizeTarget = 'browser' | 'topics' | 'detail';

	let { darkMode = false }: { darkMode?: boolean } = $props();

	const gold = new GoldRunFilter('topics');

	let browserFolded = $state(false);
	let detailFolded = $state(false);
	let searchPanelWidth = $state(378);
	let topicsPanelWidth = $state(320);
	let detailPanelWidth = $state(360);
	let resizingPane = $state<ResizeTarget | null>(null);

	let currentInput = $state<KbInputRecord | null>(null);
	let activeRunId = $state('');
	let topics = $state<GoldTopicRecord[]>([]);
	let rawLines = $state<RawLine[]>([]);
	let selectedTopicSeq = $state<number | null>(null);
	let loading = $state(false);
	let error = $state('');
	let requestVersion = 0;

	let topicQuery = $state('');
	let activeType = $state<string>('');
	let langMode = $state<LangMode>('both');

	let docPage = $state(1);
	let pdfZoom = $state(0.75);
	let pdfNumPages = $state(0);

	const topicTypes = $derived.by(() => {
		const counts = new Map<string, number>();
		for (const item of topics) {
			const key = item.topic_type?.trim() || 'other';
			counts.set(key, (counts.get(key) ?? 0) + 1);
		}
		return [...counts.entries()].map(([type, count]) => ({ type, count }));
	});

	const filteredTopics = $derived.by(() => {
		const q = topicQuery.trim().toLowerCase();
		return topics.filter((item) => {
			if (activeType && (item.topic_type?.trim() || 'other') !== activeType) return false;
			if (!q) return true;
			const haystack = [
				item.topic_id,
				`#${item.topic_seq_no}`,
				item.topic_type,
				item.topic_label,
				item.topic_label_en,
				item.topic_desc,
				item.topic_desc_en,
				...(item.topic_keywords ?? []),
				...(item.topic_keywords_en ?? []),
				...(item.source_line_spans ?? [])
			]
				.filter(Boolean)
				.join(' ')
				.toLowerCase();
			return haystack.includes(q);
		});
	});

	const selectedTopic = $derived(
		topics.find((item) => item.topic_seq_no === selectedTopicSeq) ?? null
	);

	const selectedFilteredIndex = $derived(
		selectedTopic ? filteredTopics.findIndex((item) => item.topic_seq_no === selectedTopic.topic_seq_no) : -1
	);

	const selectedSourceLineNumbers = $derived(parseLineSpans(selectedTopic?.source_line_spans));

	const selectedRawLines = $derived.by(() => {
		if (selectedSourceLineNumbers.length === 0) return [] as RawLine[];
		const wanted = new Set(selectedSourceLineNumbers);
		return rawLines
			.filter((line) => wanted.has(line.line_number))
			.sort((a, b) => a.line_number - b.line_number);
	});

	const selectedLinesByPage = $derived.by(() => {
		const byPage = new Map<number, RawLine[]>();
		for (const line of selectedRawLines) {
			if (!Array.isArray(line.coords) || line.coords.length < 4) continue;
			const pageLines = byPage.get(line.page_number) ?? [];
			pageLines.push(line);
			byPage.set(line.page_number, pageLines);
		}
		return byPage;
	});

	const selectedPages = $derived([...selectedLinesByPage.keys()].sort((a, b) => a - b));
	const fileUrl = $derived(
		currentInput ? `/api/v1/kb/inputs/${currentInput.id}/file#page=${docPage}&zoom=page-width` : ''
	);
	const isPdf = $derived((currentInput?.type ?? '').toLowerCase() === 'pdf');
	const activeDocTitle = $derived(
		currentInput
			? currentInput.title?.trim() ||
					currentInput.name?.trim() ||
					currentInput.file_name?.trim() ||
					m.metric_mgmt_input({ id: currentInput.id })
			: ''
	);

	const showZh = $derived(langMode === 'both' || langMode === 'zh');
	const showEn = $derived(langMode === 'both' || langMode === 'en');

	const gridStyle = $derived.by(() => {
		const leftCols = browserFolded ? '42px' : `${searchPanelWidth}px 10px`;
		const middleCols = `${topicsPanelWidth}px 10px minmax(300px,1fr)`;
		const rightCols = detailFolded ? '42px' : `10px ${detailPanelWidth}px`;
		return `grid-template-columns:${leftCols} ${middleCols} ${rightCols}`;
	});

	$effect(() => {
		void gold.load();
	});

	$effect(() => {
		const firstPage = selectedPages[0];
		if (firstPage != null) docPage = firstPage;
	});

	function selectTopic(seqNo: number) {
		selectedTopicSeq = seqNo;
		if (detailFolded) detailFolded = false;
	}

	function mapBrowserRecord(record: KbInputRecord) {
		return {
			id: record.id,
			title:
				record.title?.trim() ||
				record.name?.trim() ||
				record.file_name?.trim() ||
				m.metric_mgmt_input({ id: record.id }),
			subtitle: record.doc_no?.trim() || record.file_name?.trim() || record.name?.trim() || '—',
			meta: [record.doc_no?.trim() || '—', record.parser_name?.trim() || '—'],
			status: record.type?.trim() || '—',
			description: record.create_time ? new Date(record.create_time).toLocaleString() : '—',
			badges: [record.type?.trim() || '—'],
			benchmarkRuns: goldRunBadges(record)
		};
	}

	function startResize(pane: ResizeTarget, event: PointerEvent) {
		event.preventDefault();
		const startX = event.clientX;
		const startWidth =
			pane === 'browser' ? searchPanelWidth : pane === 'topics' ? topicsPanelWidth : detailPanelWidth;
		resizingPane = pane;
		document.body.style.cursor = 'col-resize';
		document.body.style.userSelect = 'none';
		const onMove = (e: PointerEvent) => {
			const delta = e.clientX - startX;
			if (pane === 'browser') {
				searchPanelWidth = Math.max(340, Math.min(540, startWidth + delta));
			} else if (pane === 'topics') {
				topicsPanelWidth = Math.max(240, Math.min(540, startWidth + delta));
			} else {
				detailPanelWidth = Math.max(260, Math.min(560, startWidth - delta));
			}
		};
		const onEnd = () => {
			resizingPane = null;
			document.body.style.cursor = '';
			document.body.style.userSelect = '';
			window.removeEventListener('pointermove', onMove);
			window.removeEventListener('pointerup', onEnd);
			window.removeEventListener('pointercancel', onEnd);
		};
		window.addEventListener('pointermove', onMove);
		window.addEventListener('pointerup', onEnd, { once: true });
		window.addEventListener('pointercancel', onEnd, { once: true });
	}

	function resizeByKeyboard(pane: ResizeTarget, event: KeyboardEvent) {
		const step = event.key === 'ArrowLeft' ? -20 : event.key === 'ArrowRight' ? 20 : 0;
		if (!step) return;
		event.preventDefault();
		if (pane === 'browser') {
			searchPanelWidth = Math.max(340, Math.min(540, searchPanelWidth + step));
		} else if (pane === 'topics') {
			topicsPanelWidth = Math.max(240, Math.min(540, topicsPanelWidth + step));
		} else {
			detailPanelWidth = Math.max(260, Math.min(560, detailPanelWidth - step));
		}
	}

	function clearBenchmarkRecord() {
		requestVersion++;
		currentInput = null;
		activeRunId = '';
		topics = [];
		rawLines = [];
		selectedTopicSeq = null;
		topicQuery = '';
		activeType = '';
		docPage = 1;
		pdfNumPages = 0;
		loading = false;
		error = '';
	}

	async function loadRecord(record: KbInputRecord, force = false) {
		if (!force && currentInput && kbInputRecordKey(currentInput) === kbInputRecordKey(record)) return;
		const version = ++requestVersion;
		currentInput = record;
		activeRunId = '';
		topics = [];
		rawLines = [];
		selectedTopicSeq = null;
		topicQuery = '';
		activeType = '';
		docPage = 1;
		pdfNumPages = 0;
		loading = true;
		error = '';
		try {
			const filters = metricBenchmarkSelection(record, gold.skillVersion, gold.modelName);
			activeRunId = filters.runId ?? '';
			const [result, lineResult] = await Promise.all([
				listGoldTopics(record.id, activeRunId),
				getRawLines(record.id).catch(() => null)
			]);
			if (version !== requestVersion) return;
			topics = result.topics ?? [];
			rawLines = lineResult?.lines ?? [];
			selectedTopicSeq = topics[0]?.topic_seq_no ?? null;
		} catch (err) {
			if (version === requestVersion) {
				error = err instanceof Error ? err.message : m.tgv_failed();
			}
		} finally {
			if (version === requestVersion) loading = false;
		}
	}

	function stepTopic(direction: -1 | 1) {
		if (filteredTopics.length === 0) return;
		if (selectedFilteredIndex < 0) {
			selectedTopicSeq = filteredTopics[0].topic_seq_no;
			return;
		}
		const nextIndex = selectedFilteredIndex + direction;
		if (nextIndex >= 0 && nextIndex < filteredTopics.length) {
			selectedTopicSeq = filteredTopics[nextIndex].topic_seq_no;
		}
	}

	function handleTopicListKeydown(event: KeyboardEvent) {
		if (event.key === 'ArrowDown') {
			event.preventDefault();
			stepTopic(1);
		} else if (event.key === 'ArrowUp') {
			event.preventDefault();
			stepTopic(-1);
		}
	}

	function resetTopicFilters() {
		topicQuery = '';
		activeType = '';
	}

	function parseLineSpans(value: unknown): number[] {
		const found = new Set<number>();
		const addRange = (start: unknown, end?: unknown) => {
			const first = Number(start);
			const last = end == null ? first : Number(end);
			if (!Number.isInteger(first) || !Number.isInteger(last) || first < 1 || last < first || last - first > 200) return;
			for (let lineNo = first; lineNo <= last; lineNo++) found.add(lineNo);
		};
		const visit = (entry: unknown) => {
			if (typeof entry === 'number') {
				addRange(entry);
				return;
			}
			if (typeof entry === 'string') {
				const match = entry.trim().match(/^(\d+)\s*(?::|-|,)\s*(\d+)$/);
				if (match) addRange(match[1], match[2]);
				else if (/^\d+$/.test(entry.trim())) addRange(entry.trim());
				return;
			}
			if (Array.isArray(entry)) {
				for (const part of entry) visit(part);
				return;
			}
			if (entry && typeof entry === 'object') {
				const span = entry as Record<string, unknown>;
				const lineNo = span.line_number ?? span.line ?? span.line_no ?? span.lineNo;
				if (lineNo != null) addRange(lineNo);
				else if (span.start_line != null || span.start != null) {
					addRange(span.start_line ?? span.start, span.end_line ?? span.end);
				}
			}
		};
		visit(value);
		return [...found].sort((a, b) => a - b);
	}

	function renderTopicHighlights(pageNo: number, viewport: PdfPageViewport, overlay: HTMLDivElement) {
		for (const lineItem of selectedLinesByPage.get(pageNo) ?? []) {
			const [x1, y1, x2, y2] = lineItem.coords;
			const left = (Math.min(x1, x2) * viewport.width) / 1000;
			const top = Math.max(0, (Math.min(y1, y2) * viewport.height) / 1000 - 2);
			const width = (Math.abs(x2 - x1) * viewport.width) / 1000 + 16;
			const height = Math.max(2, (Math.abs(y2 - y1) * viewport.height) / 1000 + 4);
			const mark = document.createElement('div');
			mark.className = 'pdf-highlight';
			mark.style.left = `${left}px`;
			mark.style.top = `${top}px`;
			mark.style.width = `${width}px`;
			mark.style.height = `${height}px`;
			mark.title = `L${lineItem.line_number}`;
			overlay.appendChild(mark);
		}
	}

	function typeTone(type: string): string {
		const normalized = (type || '').trim().toLowerCase();
		if (normalized === 'cover' || normalized === 'title') return 'tone-indigo';
		if (normalized === 'foreword' || normalized === 'preface' || normalized === 'intro') return 'tone-teal';
		if (normalized === 'scope' || normalized === 'overview') return 'tone-blue';
		if (normalized === 'list' || normalized === 'references' || normalized === 'normative') return 'tone-amber';
		if (normalized === 'terms' || normalized === 'definitions' || normalized === 'definition') return 'tone-emerald';
		return 'tone-slate';
	}

	function previewTags(item: GoldTopicRecord): string[] {
		if (langMode === 'zh') return item.topic_keywords ?? [];
		if (langMode === 'en') return item.topic_keywords_en?.length ? item.topic_keywords_en : (item.topic_keywords ?? []);
		const zh = item.topic_keywords ?? [];
		const en = item.topic_keywords_en ?? [];
		return zh.length ? zh : en;
	}
</script>

<svelte:head>
	<title>{m.nav_sysadmin_llm_topics_gold()}</title>
</svelte:head>

<div class="tgv-root select-text" class:dark={darkMode}>
	<header class="tgv-topbar">
		<div class="tgv-topbar-left">
			<h1 class="tgv-title">{m.nav_sysadmin_llm_topics_gold()}</h1>
			{#if currentInput}
				<span class="tgv-divider" aria-hidden="true"></span>
				<span class="tgv-doc-chip" title={activeDocTitle}>
					<FileTextIcon size={13} />
					<span class="tgv-doc-chip-text">{activeDocTitle}</span>
				</span>
			{/if}
		</div>

		<div class="tgv-topbar-right">
			<div class="tgv-meta-strip">
				{#if currentInput}
					<span class="tgv-pill tgv-pill-mono">{m.tgv_record_pill({ id: currentInput.id })}</span>
				{/if}
				{#if gold.skillVersion}
					<span class="tgv-pill tgv-pill-mono">v{gold.skillVersion}</span>
				{/if}
				{#if gold.modelName}
					<span class="tgv-pill tgv-pill-mono">{gold.modelName}</span>
				{/if}
				<span class="tgv-pill tgv-pill-accent">{m.tgv_topics_count({ count: topics.length })}</span>
			</div>

			<div class="tgv-lang-group" role="group" aria-label={m.tgv_lang_mode_aria()}>
				<button
					type="button"
					class="tgv-lang-btn"
					class:active={langMode === 'both'}
					aria-pressed={langMode === 'both'}
					onclick={() => (langMode = 'both')}
				>
					{m.tgv_lang_both()}
				</button>
				<button
					type="button"
					class="tgv-lang-btn"
					class:active={langMode === 'zh'}
					aria-pressed={langMode === 'zh'}
					onclick={() => (langMode = 'zh')}
				>
					{m.tgv_lang_zh()}
				</button>
				<button
					type="button"
					class="tgv-lang-btn"
					class:active={langMode === 'en'}
					aria-pressed={langMode === 'en'}
					onclick={() => (langMode = 'en')}
				>
					{m.tgv_lang_en()}
				</button>
			</div>
		</div>
	</header>

	<div class="tgv-workbench" class:browser-folded={browserFolded} class:detail-folded={detailFolded} style={gridStyle}>
		{#if browserFolded}
			<div class="tgv-rail tgv-rail-left">
				<button
					type="button"
					class="tgv-icon-btn"
					onclick={() => (browserFolded = false)}
					title={m.metric_mgmt_unfold_record_list()}
					aria-label={m.metric_mgmt_unfold_record_list()}
				>
					<PanelLeftOpenIcon size={16} />
				</button>
				<span class="tgv-rail-label">{m.metric_mgmt_record_2()}</span>
			</div>
		{:else}
			<div class="tgv-browser-pane">
				<button
					type="button"
					class="tgv-fold-btn"
					onclick={() => (browserFolded = true)}
					title={m.metric_mgmt_fold_record_list()}
					aria-label={m.metric_mgmt_fold_record_list()}
				>
					<PanelLeftCloseIcon size={15} />
				</button>
				<KbInputRecordBrowser
					{darkMode}
					fitPanel
					instanceKey="gold-topic-record-browser"
					title={m.metric_mgmt_kb_inputs()}
					subtitle={m.tgv_browser_subtitle()}
					emptyTitle={m.metric_mgmt_no_records_yet()}
					emptySubtitle={m.metric_mgmt_use_search_or_retrieve_to()}
					autoSelectFirstRecord={true}
					selectedRecordId={currentInput?.id ?? null}
					selectedRecordKey={currentInput ? kbInputRecordKey(currentInput) : null}
					listPausedMessage={gold.pausedMessage}
					mapRecord={mapBrowserRecord}
					onSelect={(rec) => void loadRecord(rec)}
					onError={(e) => (error = e.message)}
					listParams={gold.listParams}
				>
					{#snippet extraControls()}
						<GoldRunFilters filter={gold} onChange={clearBenchmarkRecord} />
					{/snippet}
				</KbInputRecordBrowser>
			</div>

			<button
				type="button"
				class="tgv-splitter select-none"
				class:active={resizingPane === 'browser'}
				aria-label={m.kb_input_record_browser_resize_record_browser()}
				onpointerdown={(e) => startResize('browser', e)}
				onkeydown={(e) => resizeByKeyboard('browser', e)}
			>
				<span class="tgv-splitter-bar" aria-hidden="true"></span>
			</button>
		{/if}

		<aside class="tgv-topics-pane">
			<div class="tgv-topics-header">
				<div class="tgv-topics-heading-row">
					<h2>{m.nav_sysadmin_llm_topics()}</h2>
					<span class="tgv-count-badge">
						{#if topicQuery.trim() || activeType}
							{m.tgv_count_filtered({ shown: filteredTopics.length, total: topics.length })}
						{:else}
							{topics.length}
						{/if}
					</span>
				</div>

				<div class="tgv-search-box">
					<SearchIcon size={14} class="tgv-search-icon" />
					<input
						type="search"
						bind:value={topicQuery}
						placeholder={m.tgv_search_placeholder()}
						aria-label={m.tgv_search_placeholder()}
					/>
					{#if topicQuery}
						<button
							type="button"
							class="tgv-search-clear"
							onclick={() => (topicQuery = '')}
							aria-label={m.tgv_clear_search()}
							title={m.tgv_clear_search()}
						>
							<XIcon size={13} />
						</button>
					{/if}
				</div>

				{#if topicTypes.length > 1}
					<div class="tgv-type-chips">
						<button
							type="button"
							class="tgv-chip"
							class:active={activeType === ''}
							onclick={() => (activeType = '')}
						>
							{m.tgv_all_types()}
							<span class="tgv-chip-count">{topics.length}</span>
						</button>
						{#each topicTypes as entry (entry.type)}
							<button
								type="button"
								class="tgv-chip"
								class:active={activeType === entry.type}
								onclick={() => (activeType = activeType === entry.type ? '' : entry.type)}
							>
								{entry.type}
								<span class="tgv-chip-count">{entry.count}</span>
							</button>
						{/each}
					</div>
				{/if}
			</div>

			{#if error}
				<div class="tgv-error" role="alert">
					<span>{error}</span>
					{#if currentInput}
						<button type="button" class="tgv-retry-btn" onclick={() => currentInput && void loadRecord(currentInput, true)}>
							<RotateCwIcon size={12} />
							{m.tgv_retry()}
						</button>
					{/if}
				</div>
			{/if}

			{#if loading}
				<div class="tgv-skeleton-list" role="status" aria-label={m.tgv_loading()}>
					{#each [1, 2, 3, 4, 5, 6] as idx (idx)}
						<div class="tgv-skeleton-card">
							<div class="tgv-skel-row">
								<span class="tgv-skel tgv-skel-sm"></span>
								<span class="tgv-skel tgv-skel-xs"></span>
							</div>
							<span class="tgv-skel tgv-skel-title"></span>
							<span class="tgv-skel tgv-skel-sub"></span>
							<span class="tgv-skel tgv-skel-body"></span>
						</div>
					{/each}
				</div>
			{:else if !currentInput}
				<div class="tgv-empty-state">
					<p>{m.tgv_select_document()}</p>
				</div>
			{:else if topics.length === 0}
				<div class="tgv-empty-state">
					<p>{m.tgv_empty()}</p>
				</div>
			{:else if filteredTopics.length === 0}
				<div class="tgv-empty-state">
					<p>{m.tgv_no_matches()}</p>
					<button type="button" class="tgv-secondary-btn" onclick={resetTopicFilters}>
						{m.tgv_reset_filters()}
					</button>
				</div>
			{:else}
				<div
					class="tgv-topic-list"
					role="listbox"
					tabindex="0"
					aria-label={m.nav_sysadmin_llm_topics()}
					onkeydown={handleTopicListKeydown}
				>
					{#each filteredTopics as item (item.topic_id)}
						{@const isSelected = selectedTopicSeq === item.topic_seq_no}
						{@const tags = previewTags(item)}
						<button
							type="button"
							role="option"
							aria-selected={isSelected}
							class="tgv-topic-card"
							class:selected={isSelected}
							onclick={() => selectTopic(item.topic_seq_no)}
						>
							<div class="tgv-card-meta">
								<div class="tgv-card-meta-left">
									<span class="tgv-seq">#{String(item.topic_seq_no).padStart(2, '0')}</span>
									<span class="tgv-type-badge {typeTone(item.topic_type)}">{item.topic_type}</span>
								</div>
								{#if item.source_line_spans?.length}
									<span class="tgv-span-pill">L{item.source_line_spans.join(', ')}</span>
								{/if}
							</div>

							<div class="tgv-card-titles">
								{#if showZh && item.topic_label}
									<div class="tgv-label-zh">{item.topic_label}</div>
								{/if}
								{#if showEn && item.topic_label_en}
									<div class="tgv-label-en" class:primary={!showZh}>{item.topic_label_en}</div>
								{/if}
							</div>

							{#if showZh && item.topic_desc}
								<p class="tgv-desc-preview">{item.topic_desc}</p>
							{:else if showEn && item.topic_desc_en}
								<p class="tgv-desc-preview">{item.topic_desc_en}</p>
							{/if}

							{#if tags.length > 0}
								<div class="tgv-tag-row">
									{#each tags.slice(0, 3) as tag, tagIdx (`${item.topic_seq_no}-${tagIdx}-${tag}`)}
										<span class="tgv-tag">{tag}</span>
									{/each}
									{#if tags.length > 3}
										<span class="tgv-tag tgv-tag-more">+{tags.length - 3}</span>
									{/if}
								</div>
							{/if}
						</button>
					{/each}
				</div>
			{/if}
		</aside>

		<button
			type="button"
			class="tgv-splitter select-none"
			class:active={resizingPane === 'topics'}
			aria-label={m.tgv_resize_topics()}
			onpointerdown={(e) => startResize('topics', e)}
			onkeydown={(e) => resizeByKeyboard('topics', e)}
		>
			<span class="tgv-splitter-bar" aria-hidden="true"></span>
		</button>

		<section class="tgv-evidence-pane">
			{#if currentInput}
				<div class="tgv-pdf-wrap">
					{#if isPdf}
						<PdfViewWindow
							inputId={currentInput.id}
							{fileUrl}
							bind:page={docPage}
							bind:zoom={pdfZoom}
							bind:numPages={pdfNumPages}
							{darkMode}
							enableSelectionDialog={false}
							highlightPages={selectedPages}
							highlightVersion={selectedTopicSeq ?? 0}
							renderHighlights={renderTopicHighlights}
						/>
					{:else}
						<iframe
							class="tgv-doc-frame"
							title={currentInput.file_name ?? m.metric_mgmt_record_4({ id: currentInput.id })}
							src={fileUrl}
						></iframe>
					{/if}
				</div>
			{:else}
				<div class="tgv-empty-state tgv-evidence-empty">
					<p>{m.tgv_select_document()}</p>
				</div>
			{/if}
		</section>

		{#if detailFolded}
			<div class="tgv-rail tgv-rail-right">
				<button
					type="button"
					class="tgv-icon-btn"
					onclick={() => (detailFolded = false)}
					title={m.tgv_unfold_detail()}
					aria-label={m.tgv_unfold_detail()}
				>
					<PanelRightOpenIcon size={16} />
				</button>
				<span class="tgv-rail-label">{m.tgv_detail_title()}</span>
			</div>
		{:else}
			<button
				type="button"
				class="tgv-splitter select-none"
				class:active={resizingPane === 'detail'}
				aria-label={m.tgv_resize_detail()}
				onpointerdown={(e) => startResize('detail', e)}
				onkeydown={(e) => resizeByKeyboard('detail', e)}
			>
				<span class="tgv-splitter-bar" aria-hidden="true"></span>
			</button>

			<aside class="tgv-detail-pane" aria-label={m.tgv_detail_title()}>
				<div class="tgv-detail-header">
					<div class="tgv-detail-header-left">
						<h2>{m.tgv_detail_title()}</h2>
						{#if selectedTopic}
							<span class="tgv-seq tgv-seq-lg">{selectedTopic.topic_id}</span>
						{/if}
					</div>

					<div class="tgv-detail-header-actions">
						{#if selectedTopic && filteredTopics.length > 0}
							<div class="tgv-stepper">
								<button
									type="button"
									class="tgv-step-btn"
									disabled={selectedFilteredIndex <= 0}
									onclick={() => stepTopic(-1)}
									title={m.tgv_prev_topic()}
									aria-label={m.tgv_prev_topic()}
								>
									<ChevronLeftIcon size={14} />
								</button>
								<span class="tgv-step-pos">
									{selectedFilteredIndex >= 0 ? selectedFilteredIndex + 1 : '—'}/{filteredTopics.length}
								</span>
								<button
									type="button"
									class="tgv-step-btn"
									disabled={selectedFilteredIndex < 0 || selectedFilteredIndex >= filteredTopics.length - 1}
									onclick={() => stepTopic(1)}
									title={m.tgv_next_topic()}
									aria-label={m.tgv_next_topic()}
								>
									<ChevronRightIcon size={14} />
								</button>
							</div>
						{/if}

						<button
							type="button"
							class="tgv-icon-btn"
							onclick={() => (detailFolded = true)}
							title={m.tgv_fold_detail()}
							aria-label={m.tgv_fold_detail()}
						>
							<PanelRightCloseIcon size={15} />
						</button>
					</div>
				</div>

				{#if selectedTopic}
					<div class="tgv-detail-scroll">
						<div class="tgv-detail-hero">
							<div class="tgv-detail-badges">
								<span class="tgv-type-badge {typeTone(selectedTopic.topic_type)}">{selectedTopic.topic_type}</span>
								{#if selectedTopic.source_line_spans?.length}
									<span class="tgv-span-pill">
										{m.tgv_source_lines({ spans: selectedTopic.source_line_spans.join(', ') })}
									</span>
								{/if}
							</div>

							{#if (showZh && selectedTopic.topic_label) || (showEn && selectedTopic.topic_label_en)}
								<div class="tgv-detail-label-heading">{m.tgv_topic_label()}</div>
							{/if}
							{#if showZh && selectedTopic.topic_label}
								<h3 class="tgv-detail-label-zh">{selectedTopic.topic_label}</h3>
							{/if}
							{#if showEn && selectedTopic.topic_label_en}
								<p class="tgv-detail-label-en" class:primary={!showZh}>{selectedTopic.topic_label_en}</p>
							{/if}
						</div>

						{#if showZh && selectedTopic.topic_desc}
							<section class="tgv-detail-section">
								<h4>{m.tgv_desc_zh()}</h4>
								<p class="tgv-detail-prose">{selectedTopic.topic_desc}</p>
							</section>
						{/if}

						{#if showEn && selectedTopic.topic_desc_en}
							<section class="tgv-detail-section">
								<h4>{m.tgv_desc_en()}</h4>
								<p class="tgv-detail-prose tgv-detail-prose-en">{selectedTopic.topic_desc_en}</p>
							</section>
						{/if}

						{#if showZh && selectedTopic.topic_keywords?.length}
							<section class="tgv-detail-section">
								<h4>{m.tgv_keywords_zh()}</h4>
								<div class="tgv-detail-tags">
									{#each selectedTopic.topic_keywords as kw, idx (`d-zh-${idx}-${kw}`)}
										<span class="tgv-tag">{kw}</span>
									{/each}
								</div>
							</section>
						{/if}

						{#if showEn && selectedTopic.topic_keywords_en?.length}
							<section class="tgv-detail-section">
								<h4>{m.tgv_keywords_en()}</h4>
								<div class="tgv-detail-tags">
									{#each selectedTopic.topic_keywords_en as kw, idx (`d-en-${idx}-${kw}`)}
										<span class="tgv-tag tgv-tag-en">{kw}</span>
									{/each}
								</div>
							</section>
						{/if}

						<section class="tgv-detail-section">
							<div class="tgv-section-head">
								<h4>{m.tgv_source_evidence()}</h4>
								{#if selectedPages.length > 0}
									<div class="tgv-evidence-jumps">
										{#each selectedPages as pageNo (pageNo)}
											<button
												type="button"
												class="tgv-page-btn"
												class:active={docPage === pageNo}
												onclick={() => (docPage = pageNo)}
											>
												{m.tgv_page_jump({ page: pageNo })}
											</button>
										{/each}
									</div>
								{/if}
							</div>

							{#if selectedRawLines.length > 0}
								<div class="tgv-source-lines" aria-label={m.tgv_source_text()}>
									{#each selectedRawLines as lineItem (lineItem.line_number)}
										<button
											type="button"
											class="tgv-source-line"
											class:active-page={docPage === lineItem.page_number}
											onclick={() => (docPage = lineItem.page_number)}
										>
											<span class="tgv-line-no">L{lineItem.line_number}</span>
											<span class="tgv-line-text">{lineItem.content}</span>
										</button>
									{/each}
								</div>
							{:else}
								<p class="tgv-muted-note">{m.tgv_no_source_lines()}</p>
							{/if}
						</section>

						<section class="tgv-detail-section">
							<h4>{m.tgv_metadata()}</h4>
							<dl class="tgv-meta-grid">
								<div>
									<dt>{m.topic_category_tab_topic_id()}</dt>
									<dd>{selectedTopic.topic_id}</dd>
								</div>
								<div>
									<dt>{m.tgv_field_seq()}</dt>
									<dd>#{selectedTopic.topic_seq_no}</dd>
								</div>
								<div>
									<dt>{m.tgv_field_type()}</dt>
									<dd>{selectedTopic.topic_type || '—'}</dd>
								</div>
								<div>
									<dt>{m.metric_mgmt_record()}</dt>
									<dd>{currentInput?.id ?? '—'}</dd>
								</div>
								<div>
									<dt>{m.tgv_field_doc_no()}</dt>
									<dd>{currentInput?.doc_no?.trim() || '—'}</dd>
								</div>
								<div>
									<dt>{m.metric_mgmt_version_label()}</dt>
									<dd>{gold.skillVersion || '—'}</dd>
								</div>
								<div>
									<dt>{m.metric_mgmt_model_label()}</dt>
									<dd>{gold.modelName || '—'}</dd>
								</div>
								{#if activeRunId}
									<div class="tgv-meta-full">
										<dt>{m.tgv_field_run_id()}</dt>
										<dd>{activeRunId}</dd>
									</div>
								{/if}
							</dl>
						</section>
					</div>
				{:else}
					<div class="tgv-empty-state">
						<p>{m.tgv_select_topic()}</p>
					</div>
				{/if}
			</aside>
		{/if}
	</div>
</div>

<style>
	.tgv-root {
		--tgv-bg: #f4f6fa;
		--tgv-surface: #ffffff;
		--tgv-surface-alt: #f8fafc;
		--tgv-surface-hover: #f1f5f9;
		--tgv-border: #e2e8f0;
		--tgv-border-strong: #cbd5e1;
		--tgv-text: #0f172a;
		--tgv-text-secondary: #475569;
		--tgv-text-muted: #64748b;
		--tgv-accent: #2563eb;
		--tgv-accent-soft: #eff6ff;
		--tgv-accent-border: #93c5fd;
		--tgv-danger-bg: #fef2f2;
		--tgv-danger-border: #fecaca;
		--tgv-danger-text: #b91c1c;
		--tgv-font-sans: 'Inter', -apple-system, BlinkMacSystemFont, 'Segoe UI', system-ui, sans-serif;
		--tgv-font-mono: 'JetBrains Mono', 'SF Mono', ui-monospace, monospace;

		/* Cascade clean modern tokens to KbInputRecordBrowser, GoldRunFilters, and PdfViewWindow */
		--page-bg: var(--tgv-bg);
		--panel-bg: var(--tgv-surface);
		--panel-bg-alt: var(--tgv-surface-alt);
		--ink-line: var(--tgv-border);
		--ink-line-soft: var(--tgv-border);
		--text-primary: var(--tgv-text);
		--text-secondary: var(--tgv-text-secondary);
		--text-muted: var(--tgv-text-muted);
		--brass: var(--tgv-accent);
		--brass-faint: var(--tgv-accent-soft);
		--font-sans: var(--tgv-font-sans);
		--font-mono: var(--tgv-font-mono);

		display: flex;
		flex-direction: column;
		height: 100%;
		min-height: 0;
		min-width: 0;
		overflow: hidden;
		background: var(--tgv-bg);
		color: var(--tgv-text);
		font-family: var(--tgv-font-sans);
	}

	.tgv-root.dark {
		--tgv-bg: #0b1120;
		--tgv-surface: #111827;
		--tgv-surface-alt: #182234;
		--tgv-surface-hover: #1e293b;
		--tgv-border: #243044;
		--tgv-border-strong: #334155;
		--tgv-text: #f1f5f9;
		--tgv-text-secondary: #cbd5e1;
		--tgv-text-muted: #94a3b8;
		--tgv-accent: #60a5fa;
		--tgv-accent-soft: rgba(59, 130, 246, 0.16);
		--tgv-accent-border: rgba(96, 165, 250, 0.55);
		--tgv-danger-bg: rgba(127, 29, 29, 0.24);
		--tgv-danger-border: rgba(248, 113, 113, 0.35);
		--tgv-danger-text: #fca5a5;
	}

	/* Top Bar */
	.tgv-topbar {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 16px;
		min-height: 50px;
		padding: 8px 16px;
		border-bottom: 1px solid var(--tgv-border);
		background: var(--tgv-surface);
		flex-shrink: 0;
	}

	.tgv-topbar-left {
		display: flex;
		align-items: center;
		gap: 10px;
		min-width: 0;
	}

	.tgv-title {
		margin: 0;
		font-size: 15px;
		font-weight: 600;
		letter-spacing: -0.01em;
		color: var(--tgv-text);
		white-space: nowrap;
	}

	.tgv-divider {
		width: 1px;
		height: 16px;
		background: var(--tgv-border-strong);
		flex-shrink: 0;
	}

	.tgv-doc-chip {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		min-width: 0;
		max-width: 380px;
		padding: 3px 10px;
		border-radius: 999px;
		border: 1px solid var(--tgv-border);
		background: var(--tgv-surface-alt);
		color: var(--tgv-text-secondary);
		font-size: 12px;
		font-weight: 500;
	}

	.tgv-doc-chip-text {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.tgv-topbar-right {
		display: flex;
		align-items: center;
		gap: 12px;
		flex-shrink: 0;
	}

	.tgv-meta-strip {
		display: flex;
		align-items: center;
		gap: 6px;
		flex-wrap: wrap;
	}

	.tgv-pill {
		display: inline-flex;
		align-items: center;
		padding: 3px 8px;
		border-radius: 6px;
		border: 1px solid var(--tgv-border);
		background: var(--tgv-surface-alt);
		color: var(--tgv-text-secondary);
		font-size: 11px;
		font-weight: 500;
		white-space: nowrap;
	}

	.tgv-pill-mono {
		font-family: var(--tgv-font-mono);
	}

	.tgv-pill-accent {
		border-color: var(--tgv-accent-border);
		background: var(--tgv-accent-soft);
		color: var(--tgv-accent);
		font-weight: 600;
	}

	.tgv-lang-group {
		display: inline-flex;
		padding: 2px;
		border-radius: 8px;
		border: 1px solid var(--tgv-border);
		background: var(--tgv-surface-alt);
	}

	.tgv-lang-btn {
		border: 0;
		border-radius: 6px;
		background: transparent;
		color: var(--tgv-text-muted);
		padding: 4px 9px;
		font-size: 11.5px;
		font-weight: 500;
		cursor: pointer;
		transition: background 150ms ease, color 150ms ease;
	}

	.tgv-lang-btn:hover {
		color: var(--tgv-text);
	}

	.tgv-lang-btn.active {
		background: var(--tgv-surface);
		color: var(--tgv-accent);
		box-shadow: 0 1px 2px rgba(15, 23, 42, 0.08);
		font-weight: 600;
	}

	/* Workbench Grid */
	.tgv-workbench {
		display: grid;
		grid-template-rows: minmax(0, 1fr);
		flex: 1;
		min-height: 0;
		min-width: 0;
		overflow: hidden;
	}

	.tgv-browser-pane {
		position: relative;
		min-width: 0;
		min-height: 0;
		overflow: hidden;
		background: var(--tgv-surface);
	}

	.tgv-fold-btn {
		position: absolute;
		top: 10px;
		right: 10px;
		z-index: 6;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 28px;
		height: 28px;
		border-radius: 7px;
		border: 1px solid var(--tgv-border);
		background: var(--tgv-surface-alt);
		color: var(--tgv-text-secondary);
		cursor: pointer;
		transition: border-color 150ms ease, color 150ms ease, background 150ms ease;
	}

	.tgv-fold-btn:hover,
	.tgv-fold-btn:focus-visible {
		border-color: var(--tgv-accent);
		color: var(--tgv-accent);
		background: var(--tgv-accent-soft);
		outline: none;
	}

	.tgv-rail {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: space-between;
		padding: 10px 0 18px;
		background: var(--tgv-surface);
	}

	.tgv-rail-left {
		border-right: 1px solid var(--tgv-border);
	}

	.tgv-rail-right {
		border-left: 1px solid var(--tgv-border);
	}

	.tgv-rail-label {
		writing-mode: vertical-rl;
		transform: rotate(180deg);
		font-family: var(--tgv-font-mono);
		font-size: 10px;
		letter-spacing: 0.14em;
		text-transform: uppercase;
		color: var(--tgv-text-muted);
	}

	.tgv-icon-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 28px;
		height: 28px;
		border-radius: 7px;
		border: 1px solid var(--tgv-border);
		background: var(--tgv-surface-alt);
		color: var(--tgv-text-secondary);
		cursor: pointer;
		transition: border-color 150ms ease, color 150ms ease, background 150ms ease;
	}

	.tgv-icon-btn:hover,
	.tgv-icon-btn:focus-visible {
		border-color: var(--tgv-accent);
		color: var(--tgv-accent);
		background: var(--tgv-accent-soft);
		outline: none;
	}

	/* Splitters */
	.tgv-splitter {
		position: relative;
		padding: 0;
		border: 0;
		background: transparent;
		cursor: col-resize;
		touch-action: none;
		outline: none;
	}

	.tgv-splitter::before {
		content: '';
		position: absolute;
		top: 0;
		bottom: 0;
		left: 4px;
		width: 1px;
		background: var(--tgv-border);
		transition: background 150ms ease, width 150ms ease;
	}

	.tgv-splitter:hover::before,
	.tgv-splitter.active::before,
	.tgv-splitter:focus-visible::before {
		width: 2px;
		background: var(--tgv-accent);
	}

	.tgv-splitter-bar {
		position: absolute;
		top: 50%;
		left: 50%;
		width: 4px;
		height: 36px;
		transform: translate(-50%, -50%);
		border-radius: 999px;
		background: var(--tgv-border-strong);
		opacity: 0;
		transition: opacity 150ms ease, background 150ms ease;
	}

	.tgv-splitter:hover .tgv-splitter-bar,
	.tgv-splitter.active .tgv-splitter-bar,
	.tgv-splitter:focus-visible .tgv-splitter-bar {
		opacity: 1;
		background: var(--tgv-accent);
	}

	/* Topics Pane */
	.tgv-topics-pane {
		display: flex;
		flex-direction: column;
		min-width: 0;
		min-height: 0;
		overflow: hidden;
		background: var(--tgv-surface);
	}

	.tgv-topics-header {
		display: flex;
		flex-direction: column;
		gap: 10px;
		padding: 12px 14px 10px;
		border-bottom: 1px solid var(--tgv-border);
		background: var(--tgv-surface);
		flex-shrink: 0;
	}

	.tgv-topics-heading-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
	}

	.tgv-topics-heading-row h2 {
		margin: 0;
		font-size: 13.5px;
		font-weight: 600;
		color: var(--tgv-text);
	}

	.tgv-count-badge {
		padding: 2px 7px;
		border-radius: 999px;
		background: var(--tgv-surface-alt);
		border: 1px solid var(--tgv-border);
		font-family: var(--tgv-font-mono);
		font-size: 11px;
		color: var(--tgv-text-muted);
	}

	.tgv-search-box {
		position: relative;
		display: flex;
		align-items: center;
	}

	.tgv-search-box :global(.tgv-search-icon) {
		position: absolute;
		left: 10px;
		color: var(--tgv-text-muted);
		pointer-events: none;
	}

	.tgv-search-box input {
		width: 100%;
		min-width: 0;
		height: 34px;
		padding: 0 30px 0 31px;
		border-radius: 8px;
		border: 1px solid var(--tgv-border);
		background: var(--tgv-surface-alt);
		color: var(--tgv-text);
		font-size: 12.5px;
		transition: border-color 150ms ease, background 150ms ease;
	}

	.tgv-search-box input::placeholder {
		color: var(--tgv-text-muted);
	}

	.tgv-search-box input:focus {
		outline: none;
		border-color: var(--tgv-accent);
		background: var(--tgv-surface);
	}

	.tgv-search-clear {
		position: absolute;
		right: 6px;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 22px;
		height: 22px;
		border: 0;
		border-radius: 5px;
		background: transparent;
		color: var(--tgv-text-muted);
		cursor: pointer;
	}

	.tgv-search-clear:hover {
		background: var(--tgv-surface-hover);
		color: var(--tgv-text);
	}

	.tgv-type-chips {
		display: flex;
		align-items: center;
		gap: 6px;
		overflow-x: auto;
		padding-bottom: 2px;
		scrollbar-width: thin;
	}

	.tgv-chip {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		padding: 3px 9px;
		border-radius: 999px;
		border: 1px solid var(--tgv-border);
		background: var(--tgv-surface-alt);
		color: var(--tgv-text-secondary);
		font-size: 11.5px;
		font-weight: 500;
		white-space: nowrap;
		cursor: pointer;
		transition: border-color 150ms ease, background 150ms ease, color 150ms ease;
	}

	.tgv-chip:hover {
		border-color: var(--tgv-border-strong);
		color: var(--tgv-text);
	}

	.tgv-chip.active {
		border-color: var(--tgv-accent-border);
		background: var(--tgv-accent-soft);
		color: var(--tgv-accent);
		font-weight: 600;
	}

	.tgv-chip-count {
		font-family: var(--tgv-font-mono);
		font-size: 10px;
		opacity: 0.78;
	}

	/* Topic List & Cards */
	.tgv-topic-list {
		display: flex;
		flex-direction: column;
		gap: 8px;
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		padding: 10px 12px 16px;
	}

	.tgv-topic-card {
		display: flex;
		flex-direction: column;
		gap: 6px;
		width: 100%;
		padding: 11px 12px;
		border-radius: 10px;
		border: 1px solid var(--tgv-border);
		background: var(--tgv-surface);
		color: var(--tgv-text);
		text-align: left;
		cursor: pointer;
		transition: border-color 150ms ease, background 150ms ease, box-shadow 150ms ease;
	}

	.tgv-topic-card:hover {
		border-color: var(--tgv-border-strong);
		background: var(--tgv-surface-alt);
	}

	.tgv-topic-card:focus-visible {
		outline: 2px solid var(--tgv-accent);
		outline-offset: 1px;
	}

	.tgv-topic-card.selected {
		border-color: var(--tgv-accent);
		background: var(--tgv-accent-soft);
		box-shadow: 0 1px 3px rgba(37, 99, 235, 0.1);
	}

	.tgv-card-meta {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
	}

	.tgv-card-meta-left {
		display: flex;
		align-items: center;
		gap: 6px;
		min-width: 0;
	}

	.tgv-seq {
		font-family: var(--tgv-font-mono);
		font-size: 11px;
		font-weight: 600;
		color: var(--tgv-text-muted);
	}

	.tgv-seq-lg {
		font-size: 12px;
		color: var(--tgv-accent);
	}

	.tgv-type-badge {
		display: inline-flex;
		align-items: center;
		padding: 1px 7px;
		border-radius: 5px;
		font-family: var(--tgv-font-mono);
		font-size: 10.5px;
		font-weight: 500;
		text-transform: lowercase;
		border: 1px solid transparent;
	}

	.tone-indigo {
		background: rgba(99, 102, 241, 0.1);
		color: #4f46e5;
		border-color: rgba(99, 102, 241, 0.22);
	}
	.tone-blue {
		background: rgba(37, 99, 235, 0.1);
		color: #1d4ed8;
		border-color: rgba(37, 99, 235, 0.22);
	}
	.tone-teal {
		background: rgba(13, 148, 136, 0.1);
		color: #0f766e;
		border-color: rgba(13, 148, 136, 0.22);
	}
	.tone-emerald {
		background: rgba(5, 150, 105, 0.1);
		color: #047857;
		border-color: rgba(5, 150, 105, 0.22);
	}
	.tone-amber {
		background: rgba(217, 119, 6, 0.1);
		color: #b45309;
		border-color: rgba(217, 119, 6, 0.22);
	}
	.tone-slate {
		background: var(--tgv-surface-alt);
		color: var(--tgv-text-secondary);
		border-color: var(--tgv-border);
	}

	.tgv-root.dark .tone-indigo {
		color: #a5b4fc;
	}
	.tgv-root.dark .tone-blue {
		color: #93c5fd;
	}
	.tgv-root.dark .tone-teal {
		color: #5eead4;
	}
	.tgv-root.dark .tone-emerald {
		color: #6ee7b7;
	}
	.tgv-root.dark .tone-amber {
		color: #fcd34d;
	}

	.tgv-span-pill {
		font-family: var(--tgv-font-mono);
		font-size: 10.5px;
		color: var(--tgv-text-muted);
		padding: 1px 6px;
		border-radius: 5px;
		background: var(--tgv-surface-alt);
		border: 1px solid var(--tgv-border);
		white-space: nowrap;
	}

	.tgv-card-titles {
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.tgv-label-zh {
		font-size: 13.5px;
		font-weight: 600;
		line-height: 1.35;
		color: var(--tgv-text);
	}

	.tgv-label-en {
		font-size: 12px;
		font-weight: 500;
		line-height: 1.35;
		color: var(--tgv-text-secondary);
	}

	.tgv-label-en.primary {
		font-size: 13.5px;
		font-weight: 600;
		color: var(--tgv-text);
	}

	.tgv-desc-preview {
		margin: 0;
		font-size: 12px;
		line-height: 1.45;
		color: var(--tgv-text-muted);
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		overflow: hidden;
	}

	.tgv-tag-row {
		display: flex;
		flex-wrap: wrap;
		gap: 4px;
		margin-top: 2px;
	}

	.tgv-tag {
		display: inline-flex;
		align-items: center;
		padding: 2px 7px;
		border-radius: 5px;
		background: var(--tgv-surface-alt);
		border: 1px solid var(--tgv-border);
		color: var(--tgv-text-secondary);
		font-size: 11px;
		line-height: 1.3;
	}

	.tgv-tag-en {
		background: transparent;
		color: var(--tgv-text-muted);
	}

	.tgv-tag-more {
		font-family: var(--tgv-font-mono);
		font-size: 10px;
		color: var(--tgv-text-muted);
	}

	/* PDF Evidence Pane */
	.tgv-evidence-pane {
		display: flex;
		flex-direction: column;
		min-width: 0;
		min-height: 0;
		overflow: hidden;
		background: var(--tgv-bg);
	}

	.tgv-pdf-wrap {
		display: flex;
		flex: 1;
		flex-direction: column;
		min-height: 0;
		padding: 10px 12px 12px;
		overflow: hidden;
	}

	.tgv-doc-frame {
		flex: 1;
		width: 100%;
		min-width: 0;
		min-height: 0;
		border-radius: 10px;
		border: 1px solid var(--tgv-border);
		background: var(--tgv-surface);
	}

	/* Right Detail Panel */
	.tgv-detail-pane {
		display: flex;
		flex-direction: column;
		min-width: 0;
		min-height: 0;
		overflow: hidden;
		background: var(--tgv-surface);
	}

	.tgv-detail-header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		padding: 10px 14px;
		border-bottom: 1px solid var(--tgv-border);
		background: var(--tgv-surface);
		flex-shrink: 0;
	}

	.tgv-detail-header-left {
		display: flex;
		align-items: center;
		gap: 8px;
		min-width: 0;
	}

	.tgv-detail-header-left h2 {
		margin: 0;
		font-size: 13.5px;
		font-weight: 600;
		color: var(--tgv-text);
		white-space: nowrap;
	}

	.tgv-detail-header-actions {
		display: flex;
		align-items: center;
		gap: 6px;
		flex-shrink: 0;
	}

	.tgv-stepper {
		display: inline-flex;
		align-items: center;
		border-radius: 7px;
		border: 1px solid var(--tgv-border);
		background: var(--tgv-surface-alt);
		overflow: hidden;
	}

	.tgv-step-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 26px;
		height: 26px;
		border: 0;
		background: transparent;
		color: var(--tgv-text-secondary);
		cursor: pointer;
	}

	.tgv-step-btn:hover:not(:disabled) {
		background: var(--tgv-surface-hover);
		color: var(--tgv-accent);
	}

	.tgv-step-btn:disabled {
		opacity: 0.35;
		cursor: not-allowed;
	}

	.tgv-step-pos {
		padding: 0 7px;
		border-inline: 1px solid var(--tgv-border);
		font-family: var(--tgv-font-mono);
		font-size: 11px;
		color: var(--tgv-text-muted);
	}

	.tgv-detail-scroll {
		display: flex;
		flex-direction: column;
		gap: 16px;
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		padding: 14px 16px 24px;
	}

	.tgv-detail-hero {
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding-bottom: 14px;
		border-bottom: 1px solid var(--tgv-border);
	}

	.tgv-detail-badges {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 6px;
	}

	.tgv-detail-label-zh {
		margin: 2px 0 0;
		font-size: 16px;
		font-weight: 600;
		line-height: 1.35;
		color: var(--tgv-text);
	}

	.tgv-detail-label-en {
		margin: 0;
		font-size: 13.5px;
		font-weight: 500;
		line-height: 1.4;
		color: var(--tgv-text-secondary);
	}

	.tgv-detail-label-en.primary {
		margin-top: 2px;
		font-size: 16px;
		font-weight: 600;
		color: var(--tgv-text);
	}

	.tgv-detail-section {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.tgv-detail-label-heading,
	.tgv-detail-section h4 {
		margin: 0;
		font-size: 11px;
		font-weight: 600;
		letter-spacing: 0.06em;
		text-transform: uppercase;
		color: var(--tgv-text-muted);
	}

	.tgv-detail-label-heading {
		margin-top: 4px;
	}

	.tgv-section-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		flex-wrap: wrap;
		gap: 8px;
	}

	.tgv-detail-prose {
		margin: 0;
		padding: 10px 12px;
		border-radius: 8px;
		border: 1px solid var(--tgv-border);
		background: var(--tgv-surface-alt);
		font-size: 13px;
		line-height: 1.6;
		color: var(--tgv-text);
		white-space: pre-wrap;
	}

	.tgv-detail-prose-en {
		color: var(--tgv-text-secondary);
	}

	.tgv-detail-tags {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.tgv-evidence-jumps {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 5px;
	}

	.tgv-page-btn {
		padding: 2px 8px;
		border-radius: 6px;
		border: 1px solid var(--tgv-border);
		background: var(--tgv-surface-alt);
		color: var(--tgv-text-secondary);
		font-family: var(--tgv-font-mono);
		font-size: 11px;
		font-weight: 500;
		cursor: pointer;
		transition: border-color 150ms ease, background 150ms ease, color 150ms ease;
	}

	.tgv-page-btn:hover {
		border-color: var(--tgv-accent);
		color: var(--tgv-accent);
	}

	.tgv-page-btn.active {
		border-color: var(--tgv-accent);
		background: var(--tgv-accent-soft);
		color: var(--tgv-accent);
		font-weight: 600;
	}

	.tgv-source-lines {
		display: flex;
		flex-direction: column;
		gap: 4px;
		max-height: 260px;
		overflow-y: auto;
		padding: 6px;
		border-radius: 8px;
		border: 1px solid var(--tgv-border);
		background: var(--tgv-surface-alt);
	}

	.tgv-source-line {
		display: grid;
		grid-template-columns: 44px minmax(0, 1fr);
		gap: 8px;
		align-items: baseline;
		width: 100%;
		padding: 5px 7px;
		border: 1px solid transparent;
		border-radius: 6px;
		background: transparent;
		color: var(--tgv-text);
		text-align: left;
		cursor: pointer;
		transition: background 120ms ease, border-color 120ms ease;
	}

	.tgv-source-line:hover {
		background: var(--tgv-surface);
		border-color: var(--tgv-border);
	}

	.tgv-source-line.active-page {
		background: var(--tgv-surface);
		border-color: var(--tgv-accent-border);
	}

	.tgv-line-no {
		font-family: var(--tgv-font-mono);
		font-size: 10.5px;
		font-weight: 600;
		color: var(--tgv-accent);
	}

	.tgv-line-text {
		font-size: 12px;
		line-height: 1.45;
		color: var(--tgv-text-secondary);
		overflow-wrap: anywhere;
	}

	.tgv-muted-note {
		margin: 0;
		font-size: 12px;
		color: var(--tgv-text-muted);
	}

	.tgv-meta-grid {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 6px;
		margin: 0;
	}

	.tgv-meta-grid div {
		padding: 7px 9px;
		border-radius: 7px;
		border: 1px solid var(--tgv-border);
		background: var(--tgv-surface-alt);
		min-width: 0;
	}

	.tgv-meta-grid .tgv-meta-full {
		grid-column: 1 / -1;
	}

	.tgv-meta-grid dt {
		font-size: 10px;
		font-weight: 600;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--tgv-text-muted);
	}

	.tgv-meta-grid dd {
		margin: 3px 0 0;
		font-family: var(--tgv-font-mono);
		font-size: 11.5px;
		color: var(--tgv-text);
		overflow-wrap: anywhere;
	}

	/* States */
	.tgv-error {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		margin: 10px 12px 0;
		padding: 9px 11px;
		border-radius: 8px;
		border: 1px solid var(--tgv-danger-border);
		background: var(--tgv-danger-bg);
		color: var(--tgv-danger-text);
		font-size: 12px;
	}

	.tgv-retry-btn {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		padding: 4px 8px;
		border-radius: 6px;
		border: 1px solid var(--tgv-danger-border);
		background: var(--tgv-surface);
		color: var(--tgv-danger-text);
		font-size: 11.5px;
		font-weight: 500;
		cursor: pointer;
		flex-shrink: 0;
	}

	.tgv-empty-state {
		display: flex;
		flex: 1;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 12px;
		padding: 32px 24px;
		text-align: center;
		color: var(--tgv-text-muted);
		font-size: 13px;
		line-height: 1.55;
	}

	.tgv-empty-state p {
		margin: 0;
		max-width: 34ch;
	}

	.tgv-secondary-btn {
		padding: 6px 12px;
		border-radius: 7px;
		border: 1px solid var(--tgv-border-strong);
		background: var(--tgv-surface);
		color: var(--tgv-text);
		font-size: 12px;
		font-weight: 500;
		cursor: pointer;
	}

	.tgv-secondary-btn:hover {
		border-color: var(--tgv-accent);
		color: var(--tgv-accent);
	}

	/* Skeleton Loading */
	.tgv-skeleton-list {
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding: 10px 12px;
		overflow: hidden;
	}

	.tgv-skeleton-card {
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding: 12px;
		border-radius: 10px;
		border: 1px solid var(--tgv-border);
		background: var(--tgv-surface);
	}

	.tgv-skel-row {
		display: flex;
		justify-content: space-between;
	}

	.tgv-skel {
		display: block;
		border-radius: 4px;
		background: var(--tgv-surface-hover);
		animation: tgv-pulse 1.4s ease-in-out infinite;
	}

	.tgv-skel-sm {
		width: 84px;
		height: 14px;
	}

	.tgv-skel-xs {
		width: 48px;
		height: 14px;
	}

	.tgv-skel-title {
		width: 72%;
		height: 16px;
	}

	.tgv-skel-sub {
		width: 56%;
		height: 13px;
	}

	.tgv-skel-body {
		width: 94%;
		height: 28px;
	}

	@keyframes tgv-pulse {
		0%,
		100% {
			opacity: 1;
		}
		50% {
			opacity: 0.45;
		}
	}

	@media (max-width: 1100px) {
		.tgv-doc-chip {
			max-width: 200px;
		}
	}

	@media (max-width: 1024px) {
		.tgv-topbar {
			flex-wrap: wrap;
		}
		.tgv-workbench,
		.tgv-workbench.browser-folded,
		.tgv-workbench.detail-folded {
			grid-template-columns: minmax(0, 1fr) !important;
			grid-template-rows: minmax(260px, 34vh) minmax(240px, 30vh) minmax(380px, 46vh) minmax(280px, auto);
			overflow: auto;
		}
		.tgv-splitter,
		.tgv-rail {
			display: none;
		}
		.tgv-browser-pane,
		.tgv-topics-pane,
		.tgv-evidence-pane {
			border-bottom: 1px solid var(--tgv-border);
		}
	}
</style>
