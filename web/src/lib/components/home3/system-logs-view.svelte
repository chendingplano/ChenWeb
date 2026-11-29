<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { onMount } from 'svelte';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import SearchIcon from '@lucide/svelte/icons/search';
	import ChevronDownIcon from '@lucide/svelte/icons/chevron-down';
	import ChevronUpIcon from '@lucide/svelte/icons/chevron-up';

	let { darkMode = true }: { darkMode?: boolean } = $props();

	// --- Design tokens ---
	let pageBg = $derived(darkMode ? '#171B26' : '#F2F4F7');
	let cardBg = $derived(darkMode ? '#1F2333' : '#FFFFFF');
	let surface2 = $derived(darkMode ? '#252A3A' : '#ECEEF2');
	let borderColor = $derived(darkMode ? '#2D3348' : '#E4E6EB');
	let accent = $derived(darkMode ? '#818CF8' : '#6366F1');
	let textPrimary = $derived(darkMode ? '#E2E8F0' : '#111827');
	let textSecondary = $derived(darkMode ? '#94A3B8' : '#6B7280');
	let textMuted = $derived(darkMode ? '#64748B' : '#9CA3AF');
	let inputBg = $derived(darkMode ? '#141824' : '#FFFFFF');

	const severityColor: Record<string, string> = {
		info: '#60A5FA',
		warning: '#F59E0B',
		error: '#F87171'
	};

	type EventRow = {
		id: number;
		occurred_at: string;
		category: string;
		event_type: string;
		severity: string;
		service: string;
		host: string;
		pid: number;
		build_number: string;
		message: string;
		details: string;
	};
	type Options = { category: string[]; event_type: string[]; service: string[]; severity: string[] };

	let rows = $state<EventRow[]>([]);
	let total = $state(0);
	let page = $state(1);
	let pageSize = $state(50);
	let loading = $state(false);
	let error = $state('');
	let expandedId = $state<number | null>(null);
	let options = $state<Options>({ category: [], event_type: [], service: [], severity: [] });

	type SelectKey = 'category' | 'event_type' | 'service' | 'severity';
	let selected = $state<Record<SelectKey, string>>({ category: '', event_type: '', service: '', severity: '' });
	let filterText = $state('');
	let filterDateFrom = $state('');
	let filterDateTo = $state('');

	async function readError(res: Response): Promise<string> {
		const body = (await res.json().catch(() => ({}))) as { error_msg?: string };
		return body.error_msg ?? `HTTP ${res.status}`;
	}

	async function loadOptions() {
		try {
			const res = await fetch('/api/v1/system-admin/system-events/filter-options');
			if (!res.ok) return; // The drop-downs stay empty; the list itself reports its own error.
			const data = (await res.json()) as { options?: Partial<Options> };
			options = {
				category: data.options?.category ?? [],
				event_type: data.options?.event_type ?? [],
				service: data.options?.service ?? [],
				severity: data.options?.severity ?? []
			};
		} catch {
			// Same: options are optional.
		}
	}

	async function load() {
		loading = true;
		error = '';
		try {
			const params = new URLSearchParams();
			for (const [key, value] of Object.entries(selected)) if (value) params.set(key, value);
			if (filterText.trim()) params.set('q', filterText.trim());
			if (filterDateFrom) params.set('since', new Date(filterDateFrom + 'T00:00:00').toISOString());
			if (filterDateTo) params.set('until', new Date(filterDateTo + 'T23:59:59').toISOString());
			params.set('page', String(page));
			params.set('page_size', String(pageSize));

			const res = await fetch(`/api/v1/system-admin/system-events?${params}`);
			if (!res.ok) throw new Error(await readError(res));
			const data = (await res.json()) as { results: EventRow[]; total: number };
			rows = data.results ?? [];
			total = data.total ?? 0;
		} catch (e) {
			error = m.syslog_load_failed({ reason: e instanceof Error ? e.message : String(e) });
		} finally {
			loading = false;
		}
	}

	function search() {
		page = 1;
		expandedId = null;
		load();
	}

	function formatDate(iso: string): string {
		try {
			return new Date(iso).toLocaleString();
		} catch {
			return iso;
		}
	}

	function prettyDetails(text: string): string {
		try {
			return JSON.stringify(JSON.parse(text), null, 2);
		} catch {
			return text;
		}
	}

	function toggle(id: number) {
		expandedId = expandedId === id ? null : id;
	}

	const selects = $derived<{ key: SelectKey; label: string; width: number }[]>([
		{ key: 'category', label: m.syslog_category(), width: 140 },
		{ key: 'event_type', label: m.syslog_event_type(), width: 190 },
		{ key: 'service', label: m.syslog_service(), width: 170 },
		{ key: 'severity', label: m.syslog_severity(), width: 120 }
	]);
	const totalPages = $derived(Math.max(1, Math.ceil(total / pageSize)));
	const inputStyle = $derived(
		`background:${inputBg}; border:1px solid ${borderColor}; color:${textPrimary}; border-radius:7px; padding:6px 10px; font-size:13px;`
	);

	onMount(() => {
		loadOptions();
		load();
	});
</script>

<div class="flex h-full flex-col overflow-auto p-6 select-text" style="background:{pageBg};">
	<div class="mb-5">
		<h1 style="font-size:20px; font-weight:600; color:{textPrimary}; margin-bottom:4px;">
			{m.syslog_title()}
		</h1>
		<p style="font-size:13px; color:{textSecondary};">{m.syslog_subtitle()}</p>
	</div>

	<div class="mb-5 rounded-xl p-5" style="background:{cardBg}; border:1px solid {borderColor};">
		<div class="flex flex-wrap items-end gap-3">
			{#each selects as f (f.key)}
				<div class="flex flex-col gap-1">
					<label for="syslog-{f.key}" style="font-size:12px; font-weight:500; color:{textMuted};">{f.label}</label>
					<select id="syslog-{f.key}" bind:value={selected[f.key]} style="{inputStyle} min-width:{f.width}px;">
						<option value="">{m.syslog_all()}</option>
						{#each options[f.key] as v (v)}<option value={v}>{v}</option>{/each}
					</select>
				</div>
			{/each}
			<div class="flex flex-col gap-1">
				<label for="syslog-text" style="font-size:12px; font-weight:500; color:{textMuted};">{m.syslog_message()}</label>
				<input
					id="syslog-text"
					type="text"
					bind:value={filterText}
					placeholder={m.syslog_search_message()}
					onkeydown={(e) => {
						if (e.key === 'Enter') search();
					}}
					style="{inputStyle} min-width:220px;"
				/>
			</div>
			<div class="flex flex-col gap-1">
				<label for="syslog-from" style="font-size:12px; font-weight:500; color:{textMuted};">{m.syslog_from()}</label>
				<input id="syslog-from" type="date" bind:value={filterDateFrom} style={inputStyle} />
			</div>
			<div class="flex flex-col gap-1">
				<label for="syslog-to" style="font-size:12px; font-weight:500; color:{textMuted};">{m.syslog_to()}</label>
				<input id="syslog-to" type="date" bind:value={filterDateTo} style={inputStyle} />
			</div>
			<div class="flex gap-2">
				<button
					onclick={search}
					disabled={loading}
					style="display:flex; align-items:center; gap:6px; padding:7px 16px; border-radius:7px; border:none; cursor:pointer; font-size:13px; font-weight:500; background:{accent}; color:white; opacity:{loading ? 0.6 : 1};"
				>
					<SearchIcon style="width:13px; height:13px;" />
					{m.syslog_search()}
				</button>
				<button
					onclick={() => {
						loadOptions();
						load();
					}}
					disabled={loading}
					title={m.syslog_refresh()}
					aria-label={m.syslog_refresh()}
					style="display:flex; align-items:center; justify-content:center; width:34px; height:34px; border-radius:7px; border:none; cursor:pointer; background:{surface2}; color:{textSecondary}; opacity:{loading ? 0.6 : 1};"
				>
					<RefreshCwIcon style="width:14px; height:14px;{loading ? ' animation:spin 1s linear infinite;' : ''}" />
				</button>
			</div>
		</div>
	</div>

	{#if error}
		<div
			class="mb-4 rounded-xl p-4"
			style="background:rgba(248,113,113,0.08); border:1px solid rgba(248,113,113,0.25); color:#F87171; font-size:13px;"
		>
			{error}
		</div>
	{/if}

	<div class="overflow-hidden rounded-xl" style="background:{cardBg}; border:1px solid {borderColor};">
		<div
			class="grid"
			style="grid-template-columns: 170px 110px 190px 80px 160px 1fr 36px; padding:10px 16px; background:{surface2}; border-bottom:1px solid {borderColor}; font-size:12px; font-weight:600; color:{textMuted};"
		>
			<span>{m.syslog_time()}</span>
			<span>{m.syslog_category()}</span>
			<span>{m.syslog_event_type()}</span>
			<span>{m.syslog_severity()}</span>
			<span>{m.syslog_service()}</span>
			<span>{m.syslog_message()}</span>
			<span></span>
		</div>

		{#if loading && rows.length === 0}
			<div class="p-8 text-center" style="font-size:13px; color:{textMuted};">{m.syslog_loading()}</div>
		{:else if rows.length === 0}
			<div class="p-8 text-center" style="font-size:13px; color:{textMuted};">{m.syslog_none()}</div>
		{:else}
			{#each rows as row (row.id)}
				<div
					class="grid items-center"
					style="grid-template-columns: 170px 110px 190px 80px 160px 1fr 36px; padding:10px 16px; border-bottom:1px solid {borderColor}; font-size:13px; cursor:pointer;"
					role="button"
					tabindex="0"
					onclick={() => toggle(row.id)}
					onkeydown={(e) => {
						if (e.key === 'Enter' || e.key === ' ') {
							e.preventDefault();
							toggle(row.id);
						}
					}}
				>
					<span style="color:{textMuted}; font-size:12px;">{formatDate(row.occurred_at)}</span>
					<span style="color:{textSecondary}; font-size:12px;">{row.category}</span>
					<span style="color:{accent}; font-family:monospace; font-size:12px; overflow:hidden; text-overflow:ellipsis; white-space:nowrap;">{row.event_type}</span>
					<span style="color:{severityColor[row.severity] ?? textSecondary}; font-size:12px; font-weight:600;">{row.severity}</span>
					<span style="color:{textSecondary}; font-size:12px; overflow:hidden; text-overflow:ellipsis; white-space:nowrap;">{row.service}</span>
					<span style="color:{textPrimary}; font-size:12px; overflow:hidden; text-overflow:ellipsis; white-space:nowrap;" title={row.message}>{row.message}</span>
					<span style="display:flex; justify-content:center; color:{textMuted};">
						{#if expandedId === row.id}
							<ChevronUpIcon style="width:14px; height:14px;" />
						{:else}
							<ChevronDownIcon style="width:14px; height:14px;" />
						{/if}
					</span>
				</div>

				{#if expandedId === row.id}
					<div style="padding:12px 16px 14px 32px; border-bottom:1px solid {borderColor}; background:{surface2};">
						<div class="mb-3 flex flex-wrap gap-x-8 gap-y-1" style="font-size:12px; color:{textSecondary};">
							<span><b style="color:{textMuted};">{m.syslog_host()}:</b> {row.host || '-'}</span>
							<span><b style="color:{textMuted};">{m.syslog_pid()}:</b> {row.pid || '-'}</span>
							<span><b style="color:{textMuted};">{m.syslog_build()}:</b> {row.build_number || '-'}</span>
						</div>
						<p style="font-size:13px; color:{textPrimary}; margin:0 0 10px 0; white-space:pre-wrap;">{row.message}</p>
						<div style="font-size:11px; font-weight:600; color:{textMuted}; margin-bottom:6px; text-transform:uppercase; letter-spacing:0.05em;">{m.syslog_details()}</div>
						<pre style="font-size:12px; color:{textPrimary}; background:{inputBg}; border:1px solid {borderColor}; border-radius:6px; padding:10px 12px; overflow-x:auto; margin:0;">{prettyDetails(row.details)}</pre>
					</div>
				{/if}
			{/each}
		{/if}
	</div>

	{#if total > 0}
		<div class="mt-4 flex items-center justify-between" style="font-size:13px; color:{textSecondary};">
			<span>{m.syslog_total({ total })}</span>
			<div class="flex items-center gap-2">
				<button
					onclick={() => {
						page = Math.max(1, page - 1);
						load();
					}}
					disabled={page <= 1 || loading}
					style="padding:5px 12px; border-radius:6px; border:1px solid {borderColor}; background:{surface2}; color:{textPrimary}; cursor:pointer; font-size:13px; opacity:{page <= 1 || loading ? 0.4 : 1};"
				>{m.syslog_prev()}</button>
				<span>{m.syslog_page_of({ page, totalPages })}</span>
				<button
					onclick={() => {
						page = Math.min(totalPages, page + 1);
						load();
					}}
					disabled={page >= totalPages || loading}
					style="padding:5px 12px; border-radius:6px; border:1px solid {borderColor}; background:{surface2}; color:{textPrimary}; cursor:pointer; font-size:13px; opacity:{page >= totalPages || loading ? 0.4 : 1};"
				>{m.syslog_next()}</button>
			</div>
		</div>
	{/if}
</div>

<style>
	@keyframes spin {
		from {
			transform: rotate(0deg);
		}
		to {
			transform: rotate(360deg);
		}
	}
</style>
