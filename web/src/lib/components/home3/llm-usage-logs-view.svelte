<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { onMount } from 'svelte';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import CircleAlertIcon from '@lucide/svelte/icons/circle-alert';
	import XIcon from '@lucide/svelte/icons/x';
	import ArrowUpIcon from '@lucide/svelte/icons/arrow-up';
	import ArrowDownIcon from '@lucide/svelte/icons/arrow-down';
	import ArrowUpDownIcon from '@lucide/svelte/icons/arrow-up-down';

	let { darkMode = true }: { darkMode: boolean } = $props();

	// --- Design tokens ---
	let pageBg = $derived(darkMode ? '#171B26' : '#F2F4F7');
	let cardBg = $derived(darkMode ? '#1F2333' : '#FFFFFF');
	let surface2 = $derived(darkMode ? '#252A3A' : '#ECEEF2');
	let borderColor = $derived(darkMode ? '#2D3348' : '#E4E6EB');
	let accent = $derived(darkMode ? '#818CF8' : '#6366F1');
	let textPrimary = $derived(darkMode ? '#E2E8F0' : '#111827');
	let textSecondary = $derived(darkMode ? '#94A3B8' : '#6B7280');
	let textMuted = $derived(darkMode ? '#64748B' : '#9CA3AF');
	let success = $derived(darkMode ? '#34D399' : '#059669');
	let danger = $derived(darkMode ? '#F87171' : '#DC2626');
	let overlay = $derived(darkMode ? '#0D1117E6' : '#00000066');

	// --- Types ---
	type UsageEventRow = {
		id: string;
		account_id: string | null;
		account_name: string | null;
		profile_id: string | null;
		record_id: number | null;
		run_id: number | null;
		provider: string;
		model_name: string;
		prompt_name: string;
		call_reason: string;
		call_loc: string;
		request_started_at: string;
		input_tokens: number;
		output_tokens: number;
		total_tokens: number;
		prompt_cache_hit_tokens: number;
		prompt_cache_miss_tokens: number;
		latency_ms: number;
		error_message: string;
		input_body_ref: string;
		output_body_ref: string;
		metadata_json: Record<string, unknown> | null;
		event_kind: string;
	};

	// Column settings are scoped to this page and browser tab.
	const columnDefaults = {
		started_at: 185,
		model: 140,
		prompt: 220,
		metadata: 100,
		call_reason: 180,
		call_loc: 250,
		run_id: 85,
		in_tok: 90,
		out_tok: 90,
		cache_hit: 105,
		cache_miss: 110,
		latency: 90,
		error: 120,
		input_body: 110,
		output_body: 110,
		details: 100
	};
	type ColumnKey = keyof typeof columnDefaults;
	const sortableColumns = new Set<ColumnKey>([
		'started_at',
		'model',
		'prompt',
		'call_reason',
		'call_loc',
		'run_id',
		'in_tok',
		'out_tok',
		'cache_hit',
		'cache_miss',
		'latency',
		'error'
	]);
	let sortBy = $state<ColumnKey>('started_at');
	let sortDir = $state<'asc' | 'desc'>('desc');
	let columnWidths = $state<Record<ColumnKey, number>>({ ...columnDefaults });
	let hiddenColumns = $state<ColumnKey[]>([]);
	let columns = $derived([
		{ key: 'started_at' as const, label: m.llm_usage_logs_started_at() },
		{ key: 'model' as const, label: m.llm_usage_logs_model() },
		{ key: 'prompt' as const, label: m.llm_usage_logs_prompt() },
		{ key: 'metadata' as const, label: m.llm_usage_logs_metadata() },
		{ key: 'call_reason' as const, label: m.llm_usage_logs_call_reason() },
		{ key: 'call_loc' as const, label: m.llm_usage_logs_call_loc() },
		{ key: 'run_id' as const, label: m.llm_usage_logs_run_id() },
		{ key: 'in_tok' as const, label: m.llm_usage_logs_in_tok() },
		{ key: 'out_tok' as const, label: m.llm_usage_logs_out_tok() },
		{ key: 'cache_hit' as const, label: m.llm_usage_logs_cache_hit() },
		{ key: 'cache_miss' as const, label: m.llm_usage_logs_cache_miss() },
		{ key: 'latency' as const, label: m.llm_usage_logs_latency() },
		{ key: 'error' as const, label: m.llm_usage_logs_error() },
		{ key: 'input_body' as const, label: m.llm_usage_logs_input_body() },
		{ key: 'output_body' as const, label: m.llm_usage_logs_output_body() },
		{ key: 'details' as const, label: m.llm_usage_logs_details() }
	]);
	let visibleColumns = $derived(columns.filter((column) => !hiddenColumns.includes(column.key)));
	function saveColumns() {
		try {
			sessionStorage.setItem(
				'llmUsageLogsColumns',
				JSON.stringify({ widths: columnWidths, hidden: hiddenColumns })
			);
		} catch {
			/* storage unavailable */
		}
	}
	function toggleColumn(key: ColumnKey) {
		if (hiddenColumns.includes(key)) hiddenColumns = hiddenColumns.filter((item) => item !== key);
		else if (visibleColumns.length > 1) hiddenColumns = [...hiddenColumns, key];
		saveColumns();
	}
	function resizeColumn(key: ColumnKey, width: number) {
		columnWidths[key] = Math.max(64, Math.min(1000, width));
		saveColumns();
	}
	function startColumnResize(event: PointerEvent, key: ColumnKey) {
		if (event.button !== 0) return;
		event.preventDefault();
		const startX = event.clientX,
			startWidth = columnWidths[key];
		const move = (e: PointerEvent) => resizeColumn(key, startWidth + e.clientX - startX);
		const stop = () => {
			window.removeEventListener('pointermove', move);
			window.removeEventListener('pointerup', stop);
			window.removeEventListener('pointercancel', stop);
		};
		window.addEventListener('pointermove', move);
		window.addEventListener('pointerup', stop);
		window.addEventListener('pointercancel', stop);
	}

	// --- Filter state ---
	let filterID = $state('');
	let filterModel = $state('');
	let filterPrompt = $state('');
	let filterCallReason = $state('');
	let filterCallLoc = $state('');
	let filterRunID = $state('');
	let filterStartedFrom = $state('');
	let filterStartedTo = $state('');
	let filterInTokMin = $state('');
	let filterInTokMax = $state('');
	let filterOutTokMin = $state('');
	let filterOutTokMax = $state('');
	let filterMetaKey = $state('');
	let filterMetaValue = $state('');
	let excludeProviderBalance = $state(true);
	let excludeEmbeddingNoPrompt = $state(true);

	function applyFilters() {
		page = 1;
		load();
	}

	function clearFilters() {
		filterID = '';
		filterModel = '';
		filterPrompt = '';
		filterCallReason = '';
		filterCallLoc = '';
		filterRunID = '';
		filterStartedFrom = '';
		filterStartedTo = '';
		filterInTokMin = '';
		filterInTokMax = '';
		filterOutTokMin = '';
		filterOutTokMax = '';
		filterMetaKey = '';
		filterMetaValue = '';
		excludeProviderBalance = true;
		excludeEmbeddingNoPrompt = true;
		page = 1;
		load();
	}

	// --- State ---
	let rows = $state<UsageEventRow[]>([]);
	let selectedRowId = $state('');
	let total = $state(0);
	let page = $state(1);
	let pageSize = $state(50);
	let loading = $state(false);
	let error = $state('');

	// Modal state for body viewer
	let modalVisible = $state(false);
	let modalTitle = $state('');
	let modalContent = $state('');
	let modalLoading = $state(false);
	let modalError = $state('');

	let totalPages = $derived(Math.ceil(total / pageSize) || 1);

	// --- Data loading ---
	function toRFC3339(localDateTime: string): string {
		return new Date(localDateTime).toISOString();
	}

	async function load() {
		loading = true;
		error = '';
		try {
			const params = new URLSearchParams({
				page: String(page),
				page_size: String(pageSize),
				sort_by: sortBy,
				sort_dir: sortDir
			});
			if (filterID.trim()) params.set('id', filterID.trim());
			if (filterModel) params.set('model', filterModel);
			if (filterPrompt) params.set('prompt', filterPrompt);
			if (filterCallReason) params.set('call_reason', filterCallReason);
			if (filterCallLoc) params.set('call_loc', filterCallLoc);
			if (filterRunID) params.set('run_id', filterRunID);
			if (filterStartedFrom) params.set('started_from', toRFC3339(filterStartedFrom));
			if (filterStartedTo) params.set('started_to', toRFC3339(filterStartedTo));
			if (filterInTokMin) params.set('in_tok_min', filterInTokMin);
			if (filterInTokMax) params.set('in_tok_max', filterInTokMax);
			if (filterOutTokMin) params.set('out_tok_min', filterOutTokMin);
			if (filterOutTokMax) params.set('out_tok_max', filterOutTokMax);
			if (filterMetaKey && filterMetaValue) {
				params.set('meta_key', filterMetaKey);
				params.set('meta_value', filterMetaValue);
			}
			if (excludeProviderBalance) params.set('exclude_provider_balance', 'true');
			if (excludeEmbeddingNoPrompt) params.set('exclude_embedding_no_prompt', 'true');
			const res = await fetch(`/api/v1/llm/usage-events-admin?${params}`, {
				credentials: 'same-origin'
			});
			const data = await res.json();
			if (!res.ok) throw new Error(data.message ?? m.llm_usage_logs_failed_to_load());
			rows = data.events ?? [];
			total = data.total ?? 0;
		} catch (err) {
			error = err instanceof Error ? err.message : String(err);
			rows = [];
			total = 0;
		} finally {
			loading = false;
		}
	}

	function prevPage() {
		if (page > 1) {
			page--;
			load();
		}
	}
	function nextPage() {
		if (page < totalPages) {
			page++;
			load();
		}
	}
	function toggleSort(key: ColumnKey) {
		if (!sortableColumns.has(key)) return;
		if (sortBy === key) {
			sortDir = sortDir === 'asc' ? 'desc' : 'asc';
		} else {
			sortBy = key;
			sortDir = key === 'started_at' ? 'desc' : 'asc';
		}
		try {
			sessionStorage.setItem('llmUsageLogsSort', JSON.stringify({ sortBy, sortDir }));
		} catch {
			/* storage unavailable */
		}
		page = 1;
		load();
	}
	function changePageSize(value: number) {
		pageSize = value;
		try {
			sessionStorage.setItem('llmUsageLogsPageSize', String(value));
		} catch {
			/* storage unavailable */
		}
		page = 1;
		load();
	}

	onMount(() => {
		try {
			selectedRowId = sessionStorage.getItem('llmUsageLogsSelectedRow') || '';
			const settings = JSON.parse(sessionStorage.getItem('llmUsageLogsColumns') || '{}');
			for (const key of Object.keys(columnDefaults) as ColumnKey[]) {
				const width = settings.widths?.[key];
				if (typeof width === 'number' && Number.isFinite(width))
					columnWidths[key] = Math.max(64, Math.min(1000, width));
			}
			if (Array.isArray(settings.hidden)) {
				const hidden = (Object.keys(columnDefaults) as ColumnKey[]).filter((key) =>
					settings.hidden.includes(key)
				);
				if (hidden.length < columns.length) hiddenColumns = hidden;
			}
			const saved = Number(sessionStorage.getItem('llmUsageLogsPageSize'));
			if ([20, 50, 100, 200, 500, 1000].includes(saved)) pageSize = saved;
			const savedSort = JSON.parse(sessionStorage.getItem('llmUsageLogsSort') || '{}');
			if (sortableColumns.has(savedSort.sortBy)) sortBy = savedSort.sortBy;
			if (savedSort.sortDir === 'asc' || savedSort.sortDir === 'desc') sortDir = savedSort.sortDir;
		} catch {
			/* storage unavailable */
		}
		load();
		const onSelChange = () => {
			const sel = window.getSelection();
			hasSelection = !!sel && sel.toString().trim().length > 0;
		};
		document.addEventListener('selectionchange', onSelChange);
		return () => document.removeEventListener('selectionchange', onSelChange);
	});

	// --- Body viewer ---
	async function openBody(row: UsageEventRow, type: 'input' | 'output') {
		const ref = type === 'input' ? row.input_body_ref : row.output_body_ref;
		if (!ref) return;
		modalVisible = true;
		modalLoading = true;
		modalError = '';
		modalContent = '';
		modalTitle = (
			type === 'input' ? m.llm_usage_logs_input_body_title : m.llm_usage_logs_output_body_title
		)({ id: row.id.slice(0, 12) });
		try {
			const res = await fetch(`/api/v1/llm/usage-events/${row.id}/body?type=${type}`, {
				credentials: 'same-origin'
			});
			const text = await res.text();
			if (!res.ok) {
				const msg = (() => {
					try {
						return JSON.parse(text).message;
					} catch {
						return text;
					}
				})();
				throw new Error(msg ?? m.llm_usage_logs_failed_to_load_body());
			}
			// Pretty-print JSON
			try {
				modalContent = JSON.stringify(JSON.parse(text), null, 2);
			} catch {
				modalContent = text;
			}
		} catch (err) {
			modalError = err instanceof Error ? err.message : String(err);
		} finally {
			modalLoading = false;
		}
	}

	// eventKindLabel names a peak-control lifecycle row (llm_usage_event.event_kind);
	// '' for an ordinary provider request.
	function eventKindLabel(kind: string | undefined): string {
		switch (kind) {
			case 'llm_hold':
				return m.llm_usage_event_kind_llm_hold();
			case 'llm_resume':
				return m.llm_usage_event_kind_llm_resume();
			case 'llm_hold_cancelled':
				return m.llm_usage_event_kind_llm_hold_cancelled();
			default:
				return '';
		}
	}

	function metadataText(row: UsageEventRow): string {
		try {
			return JSON.stringify(row.metadata_json ?? {}, null, 2);
		} catch {
			return '{}';
		}
	}

	function openMetadata(row: UsageEventRow) {
		modalVisible = true;
		modalLoading = false;
		modalError = '';
		modalTitle = m.llm_usage_logs_metadata_2({ id: row.id.slice(0, 12) });
		modalContent = metadataText(row);
	}

	function openDetails(row: UsageEventRow) {
		modalVisible = true;
		modalLoading = false;
		modalError = '';
		modalTitle = m.llm_usage_logs_details_2({ id: row.id.slice(0, 12) });
		modalContent = JSON.stringify(row, null, 2);
	}

	let hasSelection = $state(false);
	let showingSelection = $state(false);
	let selectionHtml = $state('');
	let selectionError = $state('');

	function closeModal() {
		modalVisible = false;
		showingSelection = false;
		selectionHtml = '';
		selectionError = '';
	}

	function showSelected() {
		const sel = window.getSelection();
		if (!sel) return;
		const text = sel.toString().trim();
		if (!text) return;
		selectionHtml = '';
		selectionError = '';
		try {
			const parsed = JSON.parse(text);
			selectionHtml = renderJsonHtml(parsed, 0);
		} catch (err) {
			const looksLikeJson = text.startsWith('{') || text.startsWith('[');
			selectionError = looksLikeJson
				? m.llm_usage_logs_invalid_json({ value: err instanceof Error ? err.message : String(err) })
				: m.llm_usage_logs_only_json_content_can_be();
		}
		showingSelection = true;
	}

	function backToFull() {
		showingSelection = false;
		selectionHtml = '';
		selectionError = '';
	}

	// --- Helpers ---
	function formatTime(iso: string): string {
		if (!iso) return '—';
		return new Date(iso).toLocaleString();
	}

	function formatLatency(ms: number): string {
		if (ms < 1000) return `${ms}ms`;
		return `${(ms / 1000).toFixed(1)}s`;
	}

	function isEmbeddingCall(row: UsageEventRow): boolean {
		return row.prompt_name === 'embedding_no_prompt';
	}

	function escHtml(s: string): string {
		return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
	}

	function findJsonEnd(text: string, start: number): number | null {
		const stack: string[] = [];
		let inString = false;
		let escaped = false;
		for (let i = start; i < text.length; i++) {
			const char = text[i];
			if (inString) {
				if (escaped) escaped = false;
				else if (char === '\\') escaped = true;
				else if (char === '"') inString = false;
				continue;
			}
			if (char === '"') inString = true;
			else if (char === '{' || char === '[') stack.push(char);
			else if (char === '}' || char === ']') {
				const opening = stack.pop();
				if ((char === '}' && opening !== '{') || (char === ']' && opening !== '[')) return null;
				if (stack.length === 0) return i + 1;
			}
		}
		return null;
	}

	function renderStringWithJson(value: string, depth: number): string {
		const parts: string[] = [];
		let textStart = 0;
		let i = 0;
		while (i < value.length) {
			if (value[i] !== '{' && value[i] !== '[') {
				i++;
				continue;
			}
			const end = findJsonEnd(value, i);
			if (end === null) {
				i++;
				continue;
			}
			try {
				const parsed: unknown = JSON.parse(value.slice(i, end));
				const prose = value.slice(textStart, i);
				if (prose)
					parts.push(
						`<div style="color:${textSecondary}; font-family:monospace; font-size:12px; white-space:pre-wrap; line-height:1.5;">${escHtml(prose)}</div>`
					);
				parts.push(
					`<div style="display:block; width:100%; min-width:0;">${renderJsonHtml(parsed, depth)}</div>`
				);
				textStart = end;
				i = end;
			} catch {
				i++;
			}
		}
		if (textStart === 0)
			return `<span style="color:${textSecondary}; font-family:monospace; font-size:12px; word-break:break-word; white-space:pre-wrap; line-height:1.5;">${escHtml(value)}</span>`;
		const trailingText = value.slice(textStart);
		if (trailingText)
			parts.push(
				`<div style="color:${textSecondary}; font-family:monospace; font-size:12px; white-space:pre-wrap; line-height:1.5;">${escHtml(trailingText)}</div>`
			);
		return `<div style="display:block; width:100%; min-width:0;">${parts.join('')}</div>`;
	}

	function renderJsonHtml(value: unknown, depth: number): string {
		const indent = depth * 4;

		if (value === null)
			return `<span style="color:${textMuted}; font-family:monospace; font-size:12px;">null</span>`;
		if (typeof value === 'boolean')
			return `<span style="color:${accent}; font-family:monospace; font-size:12px;">${value}</span>`;
		if (typeof value === 'number')
			return `<span style="color:${accent}; font-family:monospace; font-size:12px;">${value}</span>`;
		if (typeof value === 'string') {
			return renderStringWithJson(value, depth);
		}

		if (Array.isArray(value)) {
			if (value.length === 0) return `<span style="color:${textMuted}; font-size:12px;">[]</span>`;
			return value
				.map((item, i) => {
					const isComplex = item !== null && typeof item === 'object';
					if (isComplex) {
						return `<div style="display:block; min-width:0; padding-left:${indent + 4}px; margin-top:4px;">
						<div style="color:${textMuted}; font-size:11px; font-family:monospace; margin-bottom:2px;">[${i}]</div>
						${renderJsonHtml(item, depth + 1)}
					</div>`;
					}
					return `<div style="display:flex; min-width:0; gap:8px; padding-left:${indent + 4}px; padding-top:1px; padding-bottom:1px; align-items:flex-start;">
					<span style="color:${textMuted}; font-size:11px; font-family:monospace; flex-shrink:0;">[${i}]</span>
					${renderJsonHtml(item, depth + 1)}
				</div>`;
				})
				.join('');
		}

		if (typeof value === 'object' && value !== null) {
			const entries = Object.entries(value as Record<string, unknown>);
			if (entries.length === 0) return `<span style="color:${textMuted}; font-size:12px;">—</span>`;
			return entries
				.map(([k, v]) => {
					let renderedValue = v;
					if (
						k === 'content' &&
						typeof v === 'string' &&
						typeof (value as Record<string, unknown>).role === 'string'
					) {
						try {
							renderedValue = JSON.parse(v);
						} catch {
							/* Keep non-JSON content as a string. */
						}
					}
					const isComplex = renderedValue !== null && typeof renderedValue === 'object';
					if (isComplex) {
						return `<div style="display:block; min-width:0; width:100%; padding-left:${indent}px; margin-top:5px;">
						<div style="color:${textMuted}; font-size:12px; font-family:monospace; font-weight:500; margin-bottom:2px;">${escHtml(k)}</div>
						${renderJsonHtml(renderedValue, depth + 1)}
					</div>`;
					}
					return `<div style="display:flex; min-width:0; width:100%; align-items:flex-start; gap:10px; padding-left:${indent}px; padding-top:2px; padding-bottom:2px;">
					<span style="color:${textMuted}; font-family:monospace; font-size:12px; flex:0 0 110px;">${escHtml(k)}</span>
					<div style="min-width:0; flex:1;">
					${renderJsonHtml(renderedValue, depth)}
					</div>
				</div>`;
				})
				.join('');
		}

		return `<span style="color:${textSecondary}; font-size:12px;">${escHtml(String(value))}</span>`;
	}

	let modalHtml = $derived.by(() => {
		if (!modalContent) return '';
		try {
			const parsed = JSON.parse(modalContent);
			return renderJsonHtml(parsed, 0);
		} catch {
			return `<pre style="color:${textSecondary}; white-space:pre-wrap; word-break:break-word; font-family:monospace; font-size:12px; line-height:1.5;">${escHtml(modalContent)}</pre>`;
		}
	});
</script>

<div
	class="flex h-full flex-col space-y-4 overflow-hidden p-6 select-text"
	style="background:{pageBg};"
>
	<!-- Header card -->
	<div class="shrink-0 rounded-xl p-5" style="background:{cardBg}; border:1px solid {borderColor};">
		<div class="flex flex-wrap items-start justify-between gap-3">
			<div>
				<h2 style="font-size:18px; font-weight:600; color:{textPrimary};">
					{m.llm_usage_logs_llm_usage_logs()}
				</h2>
				<p style="font-size:13px; color:{textSecondary}; margin-top:2px;">
					{m.llm_usage_logs_all_llm_call_events_from()}
					<code style="font-size:12px; color:{accent};">public.llm_usage_event</code
					>{m.llm_usage_logs_ordered_by_start_time_double()}
				</p>
			</div>
			<button
				onclick={load}
				disabled={loading}
				class="inline-flex cursor-pointer items-center gap-2 rounded-lg px-3 py-2"
				style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
			>
				<RefreshCwIcon class="h-4 w-4 {loading ? 'animate-spin' : ''}" />
				{m.llm_usage_logs_refresh()}
			</button>
		</div>
	</div>

	<!-- Filter section -->
	<div class="shrink-0 rounded-xl p-5" style="background:{cardBg}; border:1px solid {borderColor};">
		<div class="grid gap-3" style="grid-template-columns:repeat(auto-fill, minmax(160px, 1fr));">
			<label class="flex flex-col gap-1">
				<span style="font-size:11px; color:{textMuted};">{m.llm_usage_logs_model()}</span>
				<input
					type="text"
					bind:value={filterModel}
					placeholder={m.llm_usage_logs_contains()}
					class="rounded px-2 py-1.5 text-sm"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span style="font-size:11px; color:{textMuted};">{m.llm_usage_logs_prompt()}</span>
				<input
					type="text"
					bind:value={filterPrompt}
					placeholder={m.llm_usage_logs_contains()}
					class="rounded px-2 py-1.5 text-sm"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span style="font-size:11px; color:{textMuted};">{m.llm_usage_logs_call_reason()}</span>
				<input
					type="text"
					bind:value={filterCallReason}
					placeholder={m.llm_usage_logs_contains()}
					class="rounded px-2 py-1.5 text-sm"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span style="font-size:11px; color:{textMuted};">{m.llm_usage_logs_call_loc()}</span>
				<input
					type="text"
					bind:value={filterCallLoc}
					placeholder={m.llm_usage_logs_contains()}
					class="rounded px-2 py-1.5 text-sm"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span style="font-size:11px; color:{textMuted};">{m.llm_usage_logs_id()}</span>
				<input
					type="text"
					bind:value={filterID}
					placeholder={m.llm_usage_logs_exact()}
					class="rounded px-2 py-1.5 text-sm"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span style="font-size:11px; color:{textMuted};">{m.llm_usage_logs_run_id()}</span>
				<input
					type="number"
					bind:value={filterRunID}
					placeholder={m.llm_usage_logs_exact()}
					class="rounded px-2 py-1.5 text-sm"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span style="font-size:11px; color:{textMuted};">{m.llm_usage_logs_started_from()}</span>
				<input
					type="datetime-local"
					bind:value={filterStartedFrom}
					class="rounded px-2 py-1.5 text-sm"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span style="font-size:11px; color:{textMuted};">{m.llm_usage_logs_started_to()}</span>
				<input
					type="datetime-local"
					bind:value={filterStartedTo}
					class="rounded px-2 py-1.5 text-sm"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span style="font-size:11px; color:{textMuted};">{m.llm_usage_logs_in_tok_min()}</span>
				<input
					type="number"
					bind:value={filterInTokMin}
					class="rounded px-2 py-1.5 text-sm"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span style="font-size:11px; color:{textMuted};">{m.llm_usage_logs_in_tok_max()}</span>
				<input
					type="number"
					bind:value={filterInTokMax}
					class="rounded px-2 py-1.5 text-sm"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span style="font-size:11px; color:{textMuted};">{m.llm_usage_logs_out_tok_min()}</span>
				<input
					type="number"
					bind:value={filterOutTokMin}
					class="rounded px-2 py-1.5 text-sm"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span style="font-size:11px; color:{textMuted};">{m.llm_usage_logs_out_tok_max()}</span>
				<input
					type="number"
					bind:value={filterOutTokMax}
					class="rounded px-2 py-1.5 text-sm"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span style="font-size:11px; color:{textMuted};">{m.llm_usage_logs_metadata_key()}</span>
				<input
					type="text"
					bind:value={filterMetaKey}
					placeholder={m.llm_usage_logs_e_g_capture_source()}
					class="rounded px-2 py-1.5 text-sm"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span style="font-size:11px; color:{textMuted};">{m.llm_usage_logs_metadata_value()}</span>
				<input
					type="text"
					bind:value={filterMetaValue}
					placeholder={m.llm_usage_logs_contains()}
					class="rounded px-2 py-1.5 text-sm"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
				/>
			</label>
			<label class="flex items-center gap-2 self-end pb-2 text-sm" style="color:{textSecondary};">
				<input type="checkbox" bind:checked={excludeProviderBalance} />
				{m.llm_usage_logs_exclude_provider_balance()}
			</label>
			<label class="flex items-center gap-2 self-end pb-2 text-sm" style="color:{textSecondary};">
				<input type="checkbox" bind:checked={excludeEmbeddingNoPrompt} />
				{m.llm_usage_logs_exclude_embedding_no_prompt()}
			</label>
		</div>
		<div class="mt-4 flex items-center gap-2">
			<button
				onclick={applyFilters}
				disabled={loading}
				class="cursor-pointer rounded-lg px-3 py-2 text-sm"
				style="background:{accent}; color:white;">{m.llm_usage_logs_apply_filters()}</button
			>
			<button
				onclick={clearFilters}
				disabled={loading}
				class="cursor-pointer rounded-lg px-3 py-2 text-sm"
				style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
				>{m.llm_usage_logs_clear()}</button
			>
		</div>
	</div>

	<!-- Error banner -->
	{#if error}
		<div
			class="flex shrink-0 items-start gap-2 rounded-xl p-4"
			style="background:{danger}20; border:1px solid {danger}70; color:{danger};"
		>
			<CircleAlertIcon class="mt-0.5 h-4 w-4 shrink-0" />
			<span style="font-size:13px;">{error}</span>
		</div>
	{/if}

	<!-- Table card -->
	<div
		class="flex min-h-0 flex-1 flex-col rounded-xl"
		style="background:{cardBg}; border:1px solid {borderColor};"
	>
		<!-- Pagination bar -->
		<div
			class="flex shrink-0 items-center justify-between px-5 py-3"
			style="border-bottom:1px solid {borderColor};"
		>
			<span style="font-size:13px; color:{textMuted};">
				{m.llm_usage_logs_total_events({ total })}
				{#if total > 0}
					{m.llm_usage_logs_page_of({ page, totalPages })}{/if}
			</span>
			<div class="flex items-center gap-2">
				<details class="column-menu">
					<summary
						style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
						>{m.llm_usage_logs_columns()}</summary
					>
					<div
						class="column-options"
						style="background:{cardBg}; color:{textPrimary}; border:1px solid {borderColor};"
					>
						{#each columns as column (column.key)}
							<label
								><input
									type="checkbox"
									checked={!hiddenColumns.includes(column.key)}
									disabled={visibleColumns.length === 1 && !hiddenColumns.includes(column.key)}
									onchange={() => toggleColumn(column.key)}
								/>
								{column.label}</label
							>
						{/each}
					</div>
				</details>
				<label class="flex items-center gap-2" style="color:{textSecondary}; font-size:12px;">
					{m.alert_logs_page_size()}
					<select
						value={pageSize}
						onchange={(event) => changePageSize(Number(event.currentTarget.value))}
						disabled={loading}
						style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor}; border-radius:4px; padding:4px;"
					>
						{#each [20, 50, 100, 200, 500, 1000] as size}<option value={size}>{size}</option>{/each}
					</select>
				</label>
				<button
					onclick={load}
					disabled={loading}
					class="inline-flex cursor-pointer items-center gap-2 rounded px-3 py-1 text-sm disabled:opacity-40"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
				>
					<RefreshCwIcon class="h-3 w-3 {loading ? 'animate-spin' : ''}" />
					{m.llm_usage_logs_refresh()}
				</button>
				<button
					onclick={prevPage}
					disabled={page <= 1 || loading}
					class="cursor-pointer rounded px-3 py-1 text-sm disabled:opacity-40"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
					>{m.llm_usage_logs_prev()}</button
				>
				<button
					onclick={nextPage}
					disabled={page >= totalPages || loading}
					class="cursor-pointer rounded px-3 py-1 text-sm disabled:opacity-40"
					style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
					>{m.llm_usage_logs_next()}</button
				>
			</div>
		</div>

		{#if loading}
			<div class="px-5 py-8 text-center" style="color:{textMuted}; font-size:14px;">
				{m.llm_usage_logs_loading()}
			</div>
		{:else if rows.length === 0}
			<div class="px-5 py-8 text-center" style="color:{textMuted}; font-size:14px;">
				{m.llm_usage_logs_no_events_found()}
			</div>
		{:else}
			<div class="min-h-0 flex-1 overflow-auto" style="user-select:text;">
				<table
					class="usage-table text-sm"
					style="width:{visibleColumns.reduce(
						(sum, column) => sum + columnWidths[column.key],
						0
					)}px; border-collapse:separate; border-spacing:0; table-layout:fixed;"
				>
					<colgroup
						>{#each visibleColumns as column (column.key)}<col
								style="width:{columnWidths[column.key]}px;"
							/>{/each}</colgroup
					>
					<thead
						><tr style="background:{surface2};">
							{#each visibleColumns as column (column.key)}
								<th
									class="column-header sticky top-0 z-10 px-4 py-3 text-left"
									aria-sort={sortableColumns.has(column.key)
										? sortBy === column.key
											? sortDir === 'asc'
												? 'ascending'
												: 'descending'
											: 'none'
										: undefined}
									style="color:{textMuted}; background:{surface2}; border-bottom:1px solid {borderColor};"
								>
									{#if sortableColumns.has(column.key)}
										<button
											type="button"
											onclick={() => toggleSort(column.key)}
											class="-ml-1.5 inline-flex max-w-full cursor-pointer items-center gap-1 rounded px-1.5 py-0.5"
											style="
											color:{sortBy === column.key ? textPrimary : textMuted};
											background:{sortBy === column.key ? accent + '18' : 'transparent'};
											border:1px solid {sortBy === column.key ? accent + '55' : 'transparent'};
											font-weight:500;
										"
											title={m.llm_usage_logs_sort_by({ label: column.label })}
											aria-label={m.llm_usage_logs_sort_by({ label: column.label })}
										>
											<span>{column.label}</span>
											{#if sortBy === column.key && sortDir === 'asc'}
												<ArrowUpIcon class="h-3.5 w-3.5 shrink-0" />
											{:else if sortBy === column.key && sortDir === 'desc'}
												<ArrowDownIcon class="h-3.5 w-3.5 shrink-0" />
											{:else}
												<ArrowUpDownIcon class="h-3.5 w-3.5 shrink-0 opacity-60" />
											{/if}
										</button>
									{:else}
										<span>{column.label}</span>
									{/if}
									<button
										class="column-resizer"
										type="button"
										aria-label={m.llm_usage_logs_resize_column({ label: column.label })}
										onpointerdown={(event) => startColumnResize(event, column.key)}
										onkeydown={(event) => {
											if (event.key === 'ArrowLeft' || event.key === 'ArrowRight') {
												event.preventDefault();
												resizeColumn(
													column.key,
													columnWidths[column.key] + (event.key === 'ArrowLeft' ? -16 : 16)
												);
											}
										}}
									></button>
								</th>
							{/each}
						</tr></thead
					>
					<tbody>
						{#each rows as row (row.id)}
							<!-- svelte-ignore a11y_click_events_have_key_events a11y_no_noninteractive_element_interactions -->
							<tr
								class="transition-colors hover:bg-white/5"
								style:background={selectedRowId === row.id
									? darkMode
										? '#343a50'
										: '#e0e7ff'
									: undefined}
								onclick={() => {
									selectedRowId = row.id;
									try {
										sessionStorage.setItem('llmUsageLogsSelectedRow', row.id);
									} catch {
										/* storage unavailable */
									}
								}}
							>
								{#if !hiddenColumns.includes('started_at')}<td
										class="px-4 py-2.5"
										style="border-bottom:1px solid {borderColor}; color:{textMuted}; white-space:nowrap; font-size:12px;"
										>{formatTime(row.request_started_at)}</td
									>{/if}
								{#if !hiddenColumns.includes('model')}<td
										class="px-4 py-2.5"
										style="border-bottom:1px solid {borderColor}; color:{textSecondary}; white-space:nowrap; font-size:13px;"
										>{row.model_name || '—'}</td
									>{/if}
								{#if !hiddenColumns.includes('prompt')}<td
										class="px-4 py-2.5"
										style="border-bottom:1px solid {borderColor}; color:{textSecondary}; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; font-size:12px;"
										title={row.prompt_name}
										>{row.prompt_name || '—'}{#if eventKindLabel(row.event_kind)}<div
												style="color:{accent}; font-size:11px;"
											>
												{eventKindLabel(row.event_kind)}
											</div>{/if}</td
									>{/if}

								<!-- Metadata -->
								{#if !hiddenColumns.includes('metadata')}<td
										class="px-4 py-2.5"
										style="border-bottom:1px solid {borderColor};"
									>
										<button
											onclick={() => openMetadata(row)}
											class="cursor-pointer rounded px-2 py-1 text-left"
											style="background:{surface2}; color:{accent}; border:1px solid {borderColor}; font-size:11px; font-family:monospace;"
											title={metadataText(row)}>{'{ }'}</button
										>
									</td>{/if}

								{#if !hiddenColumns.includes('call_reason')}<td
										class="px-4 py-2.5"
										style="border-bottom:1px solid {borderColor}; color:{textSecondary}; white-space:nowrap; font-size:12px;"
										>{row.call_reason || '—'}</td
									>{/if}
								{#if !hiddenColumns.includes('call_loc')}<td
										class="px-4 py-2.5"
										style="border-bottom:1px solid {borderColor}; color:{textSecondary}; white-space:nowrap; font-size:12px;"
										>{row.call_loc || '—'}</td
									>{/if}
								{#if !hiddenColumns.includes('run_id')}<td
										class="px-4 py-2.5 text-right"
										style="border-bottom:1px solid {borderColor}; color:{textSecondary}; font-size:12px; font-variant-numeric:tabular-nums;"
										>{row.run_id ?? '—'}</td
									>{/if}

								{#if !hiddenColumns.includes('in_tok')}<td
										class="px-4 py-2.5 text-right"
										style="border-bottom:1px solid {borderColor}; color:{textSecondary}; font-size:12px; font-variant-numeric:tabular-nums;"
										>{row.input_tokens.toLocaleString()}</td
									>{/if}
								{#if !hiddenColumns.includes('out_tok')}<td
										class="px-4 py-2.5 text-right"
										style="border-bottom:1px solid {borderColor}; color:{textSecondary}; font-size:12px; font-variant-numeric:tabular-nums;"
										>{row.output_tokens.toLocaleString()}</td
									>{/if}
								{#if !hiddenColumns.includes('cache_hit')}<td
										class="px-4 py-2.5 text-right"
										style="border-bottom:1px solid {borderColor}; color:{textSecondary}; font-size:12px; font-variant-numeric:tabular-nums;"
										>{row.prompt_cache_hit_tokens.toLocaleString()}</td
									>{/if}
								{#if !hiddenColumns.includes('cache_miss')}<td
										class="px-4 py-2.5 text-right"
										style="border-bottom:1px solid {borderColor}; color:{textSecondary}; font-size:12px; font-variant-numeric:tabular-nums;"
										>{row.prompt_cache_miss_tokens.toLocaleString()}</td
									>{/if}
								{#if !hiddenColumns.includes('latency')}<td
										class="px-4 py-2.5 text-right"
										style="border-bottom:1px solid {borderColor}; color:{textMuted}; font-size:12px; white-space:nowrap;"
										>{formatLatency(row.latency_ms)}</td
									>{/if}

								{#if !hiddenColumns.includes('error')}<td
										class="px-4 py-2.5"
										style="border-bottom:1px solid {borderColor};"
									>
										{#if row.error_message}
											<span
												style="color:{row.error_message.startsWith('correcting call: ')
													? success
													: danger}; font-size:12px; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; display:block;"
												title={row.error_message}>{row.error_message}</span
											>
										{:else}
											<span style="color:{success}; font-size:12px;">{m.llm_usage_logs_ok()}</span>
										{/if}
									</td>{/if}

								<!-- Input Body -->
								{#if !hiddenColumns.includes('input_body')}<td
										class="px-4 py-2.5"
										style="border-bottom:1px solid {borderColor};"
									>
										{#if row.input_body_ref}
											<button
												onclick={() => openBody(row, 'input')}
												class="cursor-pointer rounded px-2 py-1 text-xs"
												style="background:{surface2}; color:{accent}; border:1px solid {borderColor};"
												title={row.input_body_ref}>{m.llm_usage_logs_view()}</button
											>
										{:else}
											<span style="color:{textMuted}; font-size:12px;">—</span>
										{/if}
									</td>{/if}

								<!-- Output Body -->
								{#if !hiddenColumns.includes('output_body')}<td
										class="px-4 py-2.5"
										style="border-bottom:1px solid {borderColor};"
									>
										{#if row.output_body_ref}
											<button
												onclick={() => openBody(row, 'output')}
												disabled={isEmbeddingCall(row)}
												class="cursor-pointer rounded px-2 py-1 text-xs disabled:cursor-not-allowed disabled:opacity-40"
												style="background:{surface2}; color:{accent}; border:1px solid {borderColor};"
												title={isEmbeddingCall(row)
													? 'Not applicable for embedding calls'
													: row.output_body_ref}>{m.llm_usage_logs_view()}</button
											>
										{:else}
											<span style="color:{textMuted}; font-size:12px;">—</span>
										{/if}
									</td>{/if}

								<!-- Details -->
								{#if !hiddenColumns.includes('details')}<td
										class="px-4 py-2.5"
										style="border-bottom:1px solid {borderColor};"
									>
										<button
											onclick={() => openDetails(row)}
											class="cursor-pointer rounded px-2 py-1 text-xs"
											style="background:{surface2}; color:{accent}; border:1px solid {borderColor};"
											>{m.llm_usage_logs_details()}</button
										>
									</td>{/if}
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</div>
</div>

<!-- Body viewer modal -->
{#if modalVisible}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div
		class="fixed inset-0 z-50 flex items-center justify-center p-6"
		style="background:{overlay};"
		onpointerdown={(e) => {
			if (e.target === e.currentTarget) closeModal();
		}}
	>
		<div
			class="flex flex-col rounded-xl"
			style="background:{cardBg}; border:1px solid {borderColor}; width:min(900px, calc(100vw - 3rem)); height:min(80vh, 760px); min-width:min(420px, calc(100vw - 3rem)); min-height:min(240px, calc(100vh - 3rem)); max-width:calc(100vw - 3rem); max-height:calc(100vh - 3rem); resize:both; overflow:hidden;"
		>
			<!-- Modal header -->
			<div
				class="flex items-center justify-between px-5 py-4"
				style="border-bottom:1px solid {borderColor};"
			>
				<span style="font-size:14px; font-weight:600; color:{textPrimary}; font-family:monospace;"
					>{modalTitle}</span
				>
				<div class="flex items-center gap-2">
					{#if showingSelection}
						<button
							onclick={backToFull}
							class="inline-flex cursor-pointer items-center rounded px-3 py-1.5 text-xs"
							style="background:{surface2}; color:{textSecondary}; border:1px solid {borderColor};"
							>{m.llm_usage_logs_full()}</button
						>
					{:else}
						<button
							onclick={showSelected}
							disabled={!hasSelection}
							class="inline-flex cursor-pointer items-center rounded px-3 py-1.5 text-xs disabled:cursor-default disabled:opacity-40"
							style="background:{surface2}; color:{accent}; border:1px solid {borderColor};"
							>{m.llm_usage_logs_show_selected()}</button
						>
					{/if}
					<button
						onclick={closeModal}
						class="cursor-pointer rounded p-1.5"
						style="background:{surface2}; color:{textMuted}; border:1px solid {borderColor};"
						aria-label={m.llm_usage_logs_close()}><XIcon class="h-4 w-4" /></button
					>
				</div>
			</div>

			<!-- Modal body -->
			<div class="flex-1 overflow-auto p-5">
				{#if modalLoading}
					<div style="color:{textMuted}; font-size:14px; text-align:center; padding:2rem;">
						{m.llm_usage_logs_loading()}
					</div>
				{:else if modalError}
					<div
						class="flex items-start gap-2 rounded-lg p-4"
						style="background:{danger}15; border:1px solid {danger}40; color:{danger};"
					>
						<CircleAlertIcon class="mt-0.5 h-4 w-4 shrink-0" />
						<span style="font-size:13px;">{modalError}</span>
					</div>
				{:else if showingSelection}
					{#if selectionError}
						<div
							class="flex items-start gap-2 rounded-lg p-4"
							style="background:{danger}15; border:1px solid {danger}40; color:{danger};"
						>
							<CircleAlertIcon class="mt-0.5 h-4 w-4 shrink-0" />
							<span style="font-size:13px;">{selectionError}</span>
						</div>
					{:else}
						<div class="text-xs" style="line-height:1.6; user-select:text;">
							{@html selectionHtml}
						</div>
					{/if}
				{:else}
					<div class="text-xs" style="line-height:1.6; user-select:text;">
						{@html modalHtml}
					</div>
				{/if}
			</div>
		</div>
	</div>
{/if}

<style>
	.column-menu {
		position: relative;
	}
	.column-menu summary {
		cursor: pointer;
		border-radius: 4px;
		padding: 4px 10px;
		font-size: 14px;
		list-style: none;
	}
	.column-options {
		position: absolute;
		z-index: 30;
		right: 0;
		top: calc(100% + 4px);
		min-width: 190px;
		max-height: 60vh;
		overflow: auto;
		padding: 10px;
		border-radius: 6px;
		box-shadow: 0 8px 24px #0004;
	}
	.column-options label {
		display: flex;
		align-items: center;
		gap: 8px;
		padding: 4px;
		font-size: 13px;
		white-space: nowrap;
	}
	.column-header {
		position: sticky;
		font-weight: 500;
		white-space: nowrap;
		font-size: 12px;
	}
	.column-header span {
		display: block;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.column-resizer {
		position: absolute;
		right: 0;
		top: 0;
		width: 10px;
		height: 100%;
		cursor: col-resize;
		touch-action: none;
		user-select: none;
		background: transparent;
		border: 0;
	}
	.column-resizer:hover,
	.column-resizer:focus-visible {
		background: #818cf866;
	}
	.usage-table td {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
</style>
