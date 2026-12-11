<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { onMount, tick } from 'svelte';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import SearchIcon from '@lucide/svelte/icons/search';
	import PencilIcon from '@lucide/svelte/icons/pencil';
	import Trash2Icon from '@lucide/svelte/icons/trash-2';
	import TagIcon from '@lucide/svelte/icons/tag';
	import UserIcon from '@lucide/svelte/icons/user';
	import HashIcon from '@lucide/svelte/icons/hash';
	import CalendarIcon from '@lucide/svelte/icons/calendar';
	import BookOpenIcon from '@lucide/svelte/icons/book-open';
	import XIcon from '@lucide/svelte/icons/x';
	import CheckIcon from '@lucide/svelte/icons/check';
	import LoaderIcon from '@lucide/svelte/icons/loader';
	import AlertCircleIcon from '@lucide/svelte/icons/alert-circle';
	import PanelLeftCloseIcon from '@lucide/svelte/icons/panel-left-close';
	import PanelLeftOpenIcon from '@lucide/svelte/icons/panel-left-open';
	import RichTextEditor from '$lib/components/shared-ui/rich-text-editor/RichTextEditor.svelte';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';

	let { darkMode = true }: { darkMode: boolean } = $props();

	interface ResearchDiary {
		id: number;
		user_id: string;
		user_name: string;
		title: string;
		summary: string;
		keywords: string[];
		content: string;
		created_at: string;
		updated_at: string;
	}

	type PanelMode = 'view' | 'create' | 'edit';

	const STATE_KEY = 'research-diary-view-v1';
	const WIDTH_KEY = 'research-diary-page-width-v1';
	const MIN_PAGE_WIDTH = 480;

	// Design tokens — mirrors home3 palette
	let pageBg = $derived(darkMode ? '#171B26' : '#F2F4F7');
	let cardBg = $derived(darkMode ? '#1F2333' : '#FFFFFF');
	let surface2 = $derived(darkMode ? '#252A3A' : '#ECEEF2');
	let surface3 = $derived(darkMode ? '#2C3246' : '#E0E3EA');
	let borderColor = $derived(darkMode ? '#2D3348' : '#E4E6EB');
	let accent = $derived(darkMode ? '#818CF8' : '#6366F1');
	let accentTint = $derived(darkMode ? 'rgba(129,140,248,0.12)' : 'rgba(99,102,241,0.08)');
	let textPrimary = $derived(darkMode ? '#E2E8F0' : '#111827');
	let textSecondary = $derived(darkMode ? '#94A3B8' : '#6B7280');
	let textMuted = $derived(darkMode ? '#64748B' : '#9CA3AF');
	let inputBg = $derived(darkMode ? '#161B28' : '#F9FAFB');
	let danger = $derived(darkMode ? '#F87171' : '#DC2626');
	let dangerTint = $derived(darkMode ? 'rgba(248,113,113,0.12)' : 'rgba(220,38,38,0.06)');

	// List & search state
	let diaries = $state<ResearchDiary[]>([]);
	let loading = $state(false);
	let loadError = $state('');
	let searchQuery = $state('');
	let selectedId = $state<number | null>(null);
	let listCollapsed = $state(false);

	// Viewer / editor mode & form state
	let mode = $state<PanelMode>('view');
	let editingId = $state<number | null>(null);
	let formTitle = $state('');
	let formSummary = $state('');
	let formKeywords = $state<string[]>([]);
	let kwInput = $state('');
	let formContent = $state('');
	let saving = $state(false);
	let saveError = $state('');

	// Delete confirmation dialog state (MovableDialog)
	let deleteDialog = $state<HTMLDialogElement>();
	let deleteAnchor = $state<DOMRect>();
	let deleteTarget = $state<ResearchDiary | null>(null);
	let deleting = $state(false);
	let deleteError = $state('');
	const deleteTitleId = $props.id();

	// Scroll containers for state preservation
	let listEl = $state<HTMLDivElement>();
	let viewerEl = $state<HTMLElement>();
	let pageContainerEl = $state<HTMLElement>();
	let mounted = $state(false);

	// Adjustable page/content width (null = full 100%)
	let pageWidthPx = $state<number | null>(960);
	let resizingWidth = $state(false);

	let pageContainerStyle = $derived(
		pageWidthPx === null
			? 'width:100%; max-width:100%;'
			: `width:min(100%, ${pageWidthPx}px); max-width:100%;`
	);

	function saveWidthPref(width: number | null) {
		pageWidthPx = width;
		if (typeof localStorage !== 'undefined') {
			try {
				localStorage.setItem(WIDTH_KEY, width === null ? 'full' : String(width));
			} catch {
				// Ignore storage errors.
			}
		}
	}

	function startPageResize(event: PointerEvent) {
		if (!pageContainerEl || !viewerEl) return;
		event.preventDefault();
		const target = event.currentTarget as HTMLElement;
		target.setPointerCapture(event.pointerId);
		resizingWidth = true;

		const startX = event.clientX;
		const startWidth = pageContainerEl.getBoundingClientRect().width;
		const maxAvail = Math.max(MIN_PAGE_WIDTH, viewerEl.clientWidth - 48);

		function onMove(ev: PointerEvent) {
			const delta = (ev.clientX - startX) * 2;
			const next = Math.round(Math.min(maxAvail, Math.max(MIN_PAGE_WIDTH, startWidth + delta)));
			pageWidthPx = next;
		}

		function onUp(ev: PointerEvent) {
			resizingWidth = false;
			if (target.hasPointerCapture(ev.pointerId)) {
				target.releasePointerCapture(ev.pointerId);
			}
			window.removeEventListener('pointermove', onMove);
			window.removeEventListener('pointerup', onUp);
			saveWidthPref(pageWidthPx);
		}

		window.addEventListener('pointermove', onMove);
		window.addEventListener('pointerup', onUp);
	}

	let selectedDiary = $derived(diaries.find((d) => d.id === selectedId) ?? null);

	let filteredDiaries = $derived.by(() => {
		const q = searchQuery.trim().toLowerCase();
		if (!q) return diaries;
		return diaries.filter((d) => {
			return (
				d.title.toLowerCase().includes(q) ||
				d.summary.toLowerCase().includes(q) ||
				d.user_id.toLowerCase().includes(q) ||
				(d.user_name ?? '').toLowerCase().includes(q) ||
				d.content.toLowerCase().includes(q) ||
				(d.keywords ?? []).some((k) => k.toLowerCase().includes(q))
			);
		});
	});

	function persistState() {
		if (!mounted || typeof sessionStorage === 'undefined') return;
		try {
			sessionStorage.setItem(
				STATE_KEY,
				JSON.stringify({
					searchQuery,
					selectedId,
					listCollapsed,
					mode,
					editingId,
					formTitle,
					formSummary,
					formKeywords,
					kwInput,
					formContent,
					listScrollTop: listEl?.scrollTop ?? 0,
					viewerScrollTop: viewerEl?.scrollTop ?? 0
				})
			);
		} catch {
			// Ignore storage quota errors.
		}
	}

	function restoreState(): { listScrollTop?: number; viewerScrollTop?: number } {
		if (typeof sessionStorage === 'undefined') return {};
		try {
			const raw = sessionStorage.getItem(STATE_KEY);
			if (!raw) return {};
			const saved = JSON.parse(raw);
			if (typeof saved.searchQuery === 'string') searchQuery = saved.searchQuery;
			if (typeof saved.selectedId === 'number') selectedId = saved.selectedId;
			if (typeof saved.listCollapsed === 'boolean') listCollapsed = saved.listCollapsed;
			if (saved.mode === 'view' || saved.mode === 'create' || saved.mode === 'edit') {
				mode = saved.mode;
			}
			if (typeof saved.editingId === 'number') editingId = saved.editingId;
			if (typeof saved.formTitle === 'string') formTitle = saved.formTitle;
			if (typeof saved.formSummary === 'string') formSummary = saved.formSummary;
			if (Array.isArray(saved.formKeywords)) formKeywords = saved.formKeywords;
			if (typeof saved.kwInput === 'string') kwInput = saved.kwInput;
			if (typeof saved.formContent === 'string') formContent = saved.formContent;
			return {
				listScrollTop: typeof saved.listScrollTop === 'number' ? saved.listScrollTop : 0,
				viewerScrollTop: typeof saved.viewerScrollTop === 'number' ? saved.viewerScrollTop : 0
			};
		} catch {
			return {};
		}
	}

	$effect(() => {
		searchQuery;
		selectedId;
		listCollapsed;
		mode;
		editingId;
		formTitle;
		formSummary;
		formKeywords;
		kwInput;
		formContent;
		persistState();
	});

	$effect(() => {
		if (deleteDialog && deleteAnchor && !deleteDialog.open) {
			deleteDialog.showModal();
		}
	});

	async function loadDiaries(query = '') {
		loading = true;
		loadError = '';
		try {
			const qs = query.trim() ? `?q=${encodeURIComponent(query.trim())}` : '';
			const res = await fetch(`/api/v1/research/diaries${qs}`, { credentials: 'same-origin' });
			if (!res.ok) {
				let errMsg = m.research_diary_server_error({ status: res.status });
				try {
					const body = await res.json();
					if (body?.error) errMsg = body.error;
				} catch {
					// Use fallback message.
				}
				throw new Error(errMsg);
			}
			diaries = await res.json();
			if (selectedId !== null && !diaries.some((d) => d.id === selectedId) && mode === 'view') {
				selectedId = diaries[0]?.id ?? null;
			} else if (selectedId === null && diaries.length > 0 && mode === 'view') {
				selectedId = diaries[0].id;
			}
		} catch (e: any) {
			loadError = `${e?.message ?? m.research_diary_load_failed()} (MID-20261209-90)`;
		} finally {
			loading = false;
		}
	}

	onMount(async () => {
		if (typeof localStorage !== 'undefined') {
			try {
				const rawW = localStorage.getItem(WIDTH_KEY);
				if (rawW === 'full') pageWidthPx = null;
				else if (rawW) {
					const parsed = Number(rawW);
					if (Number.isFinite(parsed) && parsed >= MIN_PAGE_WIDTH) pageWidthPx = parsed;
				}
			} catch {
				// Ignore storage errors.
			}
		}
		const scroll = restoreState();
		mounted = true;
		await loadDiaries();
		await tick();
		if (listEl && scroll.listScrollTop) listEl.scrollTop = scroll.listScrollTop;
		if (viewerEl && scroll.viewerScrollTop) viewerEl.scrollTop = scroll.viewerScrollTop;
	});

	function selectDiary(diary: ResearchDiary) {
		selectedId = diary.id;
		mode = 'view';
		saveError = '';
	}

	function startCreate() {
		mode = 'create';
		editingId = null;
		formTitle = '';
		formSummary = '';
		formKeywords = [];
		kwInput = '';
		formContent = '';
		saveError = '';
	}

	function startEdit(diary: ResearchDiary) {
		selectedId = diary.id;
		mode = 'edit';
		editingId = diary.id;
		formTitle = diary.title;
		formSummary = diary.summary ?? '';
		formKeywords = [...(diary.keywords ?? [])];
		kwInput = '';
		formContent = diary.content ?? '';
		saveError = '';
	}

	function cancelForm() {
		mode = 'view';
		editingId = null;
		saveError = '';
	}

	function addKeyword() {
		const raw = kwInput.trim().replace(/,+$/, '').trim();
		if (!raw) return;
		if (!formKeywords.some((k) => k.toLowerCase() === raw.toLowerCase())) {
			formKeywords = [...formKeywords, raw];
		}
		kwInput = '';
	}

	function removeKeyword(kw: string) {
		formKeywords = formKeywords.filter((k) => k !== kw);
	}

	function handleKeywordKeydown(e: KeyboardEvent) {
		if (e.key === 'Enter' || e.key === ',') {
			e.preventDefault();
			addKeyword();
		}
	}

	async function handleSave(e: Event) {
		e.preventDefault();
		if (!formTitle.trim()) {
			saveError = `${m.research_diary_title_required()} (MID-20261209-63)`;
			return;
		}
		if (kwInput.trim()) {
			addKeyword();
		}
		saving = true;
		saveError = '';
		const payload = {
			title: formTitle.trim(),
			summary: formSummary.trim(),
			keywords: formKeywords,
			content: formContent
		};

		try {
			const isEdit = mode === 'edit' && editingId !== null;
			const url = isEdit ? `/api/v1/research/diaries/${editingId}` : '/api/v1/research/diaries';
			const res = await fetch(url, {
				method: isEdit ? 'PUT' : 'POST',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(payload)
			});
			if (!res.ok) {
				let errMsg = m.research_diary_server_error({ status: res.status });
				try {
					const body = await res.json();
					if (body?.error) errMsg = body.error;
				} catch {
					// Keep fallback.
				}
				throw new Error(errMsg);
			}
			const saved: ResearchDiary = await res.json();
			if (isEdit) {
				diaries = diaries.map((d) => (d.id === saved.id ? saved : d));
			} else {
				diaries = [saved, ...diaries];
			}
			selectedId = saved.id;
			mode = 'view';
			editingId = null;
		} catch (err: any) {
			saveError = `${err?.message ?? m.research_diary_save_failed()} (MID-20261209-09)`;
		} finally {
			saving = false;
		}
	}

	function requestDelete(diary: ResearchDiary, event: MouseEvent) {
		event.stopPropagation();
		deleteTarget = diary;
		deleteError = '';
		deleteAnchor = (event.currentTarget as HTMLElement).getBoundingClientRect();
	}

	function closeDeleteDialog() {
		deleteDialog?.close();
		deleteAnchor = undefined;
		deleteTarget = null;
		deleteError = '';
	}

	async function confirmDelete() {
		if (!deleteTarget) return;
		deleting = true;
		deleteError = '';
		try {
			const res = await fetch(`/api/v1/research/diaries/${deleteTarget.id}`, {
				method: 'DELETE',
				credentials: 'same-origin'
			});
			if (!res.ok) {
				let errMsg = m.research_diary_server_error({ status: res.status });
				try {
					const body = await res.json();
					if (body?.error) errMsg = body.error;
				} catch {
					// Keep fallback.
				}
				throw new Error(errMsg);
			}
			const removedId = deleteTarget.id;
			diaries = diaries.filter((d) => d.id !== removedId);
			if (selectedId === removedId) {
				selectedId = diaries[0]?.id ?? null;
			}
			if (mode === 'edit' && editingId === removedId) {
				mode = 'view';
				editingId = null;
			}
			closeDeleteDialog();
		} catch (err: any) {
			deleteError = `${err?.message ?? m.research_diary_delete_failed()} (MID-20261209-59)`;
		} finally {
			deleting = false;
		}
	}

	function formatDate(iso: string): string {
		if (!iso) return '—';
		const d = new Date(iso);
		if (Number.isNaN(d.getTime())) return iso;
		return d.toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' });
	}
</script>

<div
	class="flex h-full w-full flex-col overflow-hidden select-text"
	style="background:{pageBg}; color:{textPrimary};"
>
	<div class="flex min-h-0 flex-1 overflow-hidden">
		<!-- Left Panel: List-Search Panel -->
		{#if listCollapsed}
			<aside
				aria-label={m.research_diary_list_panel()}
				class="flex h-full w-11 shrink-0 flex-col items-center gap-2 border-r py-3"
				style="background:{cardBg}; border-color:{borderColor};"
			>
				<button
					type="button"
					onclick={() => (listCollapsed = false)}
					aria-label={m.research_diary_show_list()}
					title={m.research_diary_show_list()}
					aria-expanded="false"
					class="inline-flex h-7 w-7 items-center justify-center rounded-lg border transition-colors hover:opacity-85"
					style="background:{surface2}; border-color:{borderColor}; color:{textSecondary};"
				>
					<PanelLeftOpenIcon class="h-4 w-4" />
				</button>
				<button
					type="button"
					onclick={startCreate}
					aria-label={m.research_diary_new_diary()}
					title={m.research_diary_new_diary()}
					class="inline-flex h-7 w-7 items-center justify-center rounded-lg text-white transition-opacity hover:opacity-90"
					style="background:{accent};"
				>
					<PlusIcon class="h-3.5 w-3.5" />
				</button>
			</aside>
		{:else}
		<section
			aria-label={m.research_diary_list_panel()}
			class="flex h-full w-95 shrink-0 flex-col border-r"
			style="background:{cardBg}; border-color:{borderColor};"
		>
			<!-- Header + Add button -->
			<div
				class="flex items-center justify-between gap-2 border-b px-4 py-3"
				style="border-color:{borderColor};"
			>
				<div class="flex min-w-0 items-center gap-2">
					<button
						type="button"
						onclick={() => (listCollapsed = true)}
						aria-label={m.research_diary_hide_list()}
						title={m.research_diary_hide_list()}
						aria-expanded="true"
						class="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border transition-colors hover:opacity-85"
						style="background:{surface2}; border-color:{borderColor}; color:{textSecondary};"
					>
						<PanelLeftCloseIcon class="h-4 w-4" />
					</button>
					<div class="min-w-0">
						<h1 class="truncate text-sm font-semibold" style="color:{textPrimary};">
							{m.research_diary_title()}
						</h1>
						<p class="truncate text-xs" style="color:{textMuted};">
							{m.research_diary_count({ count: filteredDiaries.length })}
						</p>
					</div>
				</div>
				<button
					type="button"
					onclick={startCreate}
					class="inline-flex shrink-0 items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium text-white transition-opacity hover:opacity-90"
					style="background:{accent};"
				>
					<PlusIcon class="h-3.5 w-3.5" />
					{m.research_diary_new_diary()}
				</button>
			</div>

			<!-- Search bar -->
			<div class="border-b px-3 py-2.5" style="border-color:{borderColor};">
				<div
					class="flex items-center gap-2 rounded-lg border px-2.5 py-1.5"
					style="background:{inputBg}; border-color:{borderColor};"
				>
					<SearchIcon class="h-3.5 w-3.5 shrink-0" style="color:{textMuted};" />
					<input
						type="text"
						bind:value={searchQuery}
						placeholder={m.research_diary_search_placeholder()}
						aria-label={m.research_diary_search_placeholder()}
						class="w-full bg-transparent text-xs outline-none"
						style="color:{textPrimary};"
					/>
					{#if searchQuery}
						<button
							type="button"
							onclick={() => (searchQuery = '')}
							aria-label={m.research_diary_clear_search()}
							class="rounded p-0.5 transition-colors hover:opacity-80"
							style="color:{textMuted};"
						>
							<XIcon class="h-3.5 w-3.5" />
						</button>
					{/if}
				</div>
			</div>

			<!-- Diary list -->
			<div bind:this={listEl} onscroll={persistState} class="min-h-0 flex-1 overflow-y-auto p-2">
				{#if loading && diaries.length === 0}
					<div
						class="flex flex-col items-center justify-center gap-2 py-12 text-xs"
						style="color:{textMuted};"
					>
						<LoaderIcon class="h-5 w-5 animate-spin" style="color:{accent};" />
						<span>{m.research_diary_loading()}</span>
					</div>
				{:else if loadError}
					<div
						class="m-2 flex flex-col gap-2 rounded-lg border p-3 text-xs"
						style="background:{dangerTint}; border-color:{danger}; color:{danger};"
					>
						<div class="flex items-start gap-2">
							<AlertCircleIcon class="mt-0.5 h-4 w-4 shrink-0" />
							<span>{loadError}</span>
						</div>
						<button
							type="button"
							onclick={() => loadDiaries()}
							class="self-start rounded px-2.5 py-1 text-xs font-medium text-white"
							style="background:{danger};"
						>
							{m.research_diary_retry()}
						</button>
					</div>
				{:else if filteredDiaries.length === 0}
					<div class="flex flex-col items-center justify-center px-4 py-12 text-center">
						<BookOpenIcon class="mb-2 h-7 w-7" style="color:{textMuted};" />
						<p class="text-xs font-medium" style="color:{textSecondary};">
							{diaries.length === 0 ? m.research_diary_empty() : m.research_diary_no_matches()}
						</p>
						<p class="mt-1 text-[11px]" style="color:{textMuted};">
							{diaries.length === 0
								? m.research_diary_empty_hint()
								: m.research_diary_no_matches_hint()}
						</p>
					</div>
				{:else}
					<div class="flex flex-col gap-1.5">
						{#each filteredDiaries as diary (diary.id)}
							{@const isSelected = selectedId === diary.id && mode !== 'create'}
							<div
								role="button"
								tabindex="0"
								onclick={() => selectDiary(diary)}
								onkeydown={(e) => {
									if (e.key === 'Enter' || e.key === ' ') {
										e.preventDefault();
										selectDiary(diary);
									}
								}}
								class="group flex cursor-pointer flex-col gap-1.5 rounded-lg border p-3 transition-colors"
								style="background:{isSelected ? accentTint : surface2}; border-color:{isSelected
									? accent
									: 'transparent'};"
							>
								<div class="flex items-start justify-between gap-2">
									<h2 class="line-clamp-1 text-xs font-semibold" style="color:{textPrimary};">
										{diary.title}
									</h2>
									<div
										class="flex shrink-0 items-center gap-1 opacity-75 transition-opacity group-hover:opacity-100"
									>
										<button
											type="button"
											onclick={(e) => {
												e.stopPropagation();
												startEdit(diary);
											}}
											title={m.research_diary_edit()}
											aria-label={m.research_diary_edit()}
											class="rounded p-1 transition-colors"
											style="color:{textSecondary};"
										>
											<PencilIcon class="h-3.5 w-3.5" />
										</button>
										<button
											type="button"
											onclick={(e) => requestDelete(diary, e)}
											title={m.research_diary_delete()}
											aria-label={m.research_diary_delete()}
											class="rounded p-1 transition-colors"
											style="color:{danger};"
										>
											<Trash2Icon class="h-3.5 w-3.5" />
										</button>
									</div>
								</div>

								{#if diary.summary}
									<p
										class="line-clamp-2 text-[11px] leading-relaxed"
										style="color:{textSecondary};"
									>
										{diary.summary}
									</p>
								{/if}

								{#if diary.keywords?.length}
									<div class="flex flex-wrap gap-1">
										{#each diary.keywords.slice(0, 4) as kw}
											<span
												class="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px]"
												style="background:{surface3}; color:{textSecondary};"
											>
												<TagIcon class="h-2.5 w-2.5" />
												{kw}
											</span>
										{/each}
										{#if diary.keywords.length > 4}
											<span class="text-[10px]" style="color:{textMuted};">
												+{diary.keywords.length - 4}
											</span>
										{/if}
									</div>
								{/if}

								<span class="inline-flex items-center gap-1 text-[10px]" style="color:{textMuted};">
									<HashIcon class="h-2.5 w-2.5" />
									{m.research_diary_id()}: {diary.id}
								</span>
								<div
									class="flex items-center justify-between text-[10px]"
									style="color:{textMuted};"
								>
									<span class="inline-flex items-center gap-1 truncate">
										<UserIcon class="h-2.5 w-2.5 shrink-0" />
										{diary.user_name || '—'}
									</span>
									<span class="inline-flex shrink-0 items-center gap-1">
										<CalendarIcon class="h-2.5 w-2.5" />
										{formatDate(diary.updated_at)}
									</span>
								</div>
							</div>
						{/each}
					</div>
				{/if}
			</div>
		</section>
		{/if}

		<!-- Right Panel: Diary Viewer / Create-Edit Panel -->
		<section
			aria-label={m.research_diary_viewer_panel()}
			bind:this={viewerEl}
			onscroll={persistState}
			class="min-w-0 flex-1 overflow-y-auto p-6"
		>
			{#if mode === 'create' || mode === 'edit'}
				<div class="relative mx-auto" style={pageContainerStyle} bind:this={pageContainerEl}>
					<form onsubmit={handleSave} class="flex flex-col gap-4">
						<div
							class="flex flex-wrap items-center justify-between gap-2 border-b pb-3"
							style="border-color:{borderColor};"
						>
							<h2 class="text-base font-semibold" style="color:{textPrimary};">
								{mode === 'create'
									? m.research_diary_create_heading()
									: m.research_diary_edit_heading()}
							</h2>
							<div class="flex flex-wrap items-center gap-2">
								<div
									class="inline-flex items-center gap-1 rounded-lg border px-1.5 py-1 text-[11px]"
									style="background:{cardBg}; border-color:{borderColor}; color:{textSecondary};"
									title={m.research_diary_page_width()}
								>
									<span class="px-1" style="color:{textMuted};">{m.research_diary_page_width()}:</span>
									{#each [{ label: '768', val: 768 }, { label: '960', val: 960 }, { label: '1280', val: 1280 }, { label: m.research_diary_width_full(), val: null }] as preset}
										<button
											type="button"
											onclick={() => saveWidthPref(preset.val)}
											class="rounded px-1.5 py-0.5 transition-colors"
											style="background:{pageWidthPx === preset.val ? accentTint : 'transparent'}; color:{pageWidthPx === preset.val ? accent : textSecondary}; font-weight:{pageWidthPx === preset.val ? '600' : '400'};"
										>
											{preset.label}
										</button>
									{/each}
								</div>
								<button
									type="button"
									onclick={cancelForm}
									disabled={saving}
									class="rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors"
									style="border-color:{borderColor}; color:{textSecondary}; background:{cardBg};"
								>
									{m.research_diary_cancel()}
								</button>
								<button
									type="submit"
									disabled={saving || !formTitle.trim()}
									class="inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-medium text-white transition-opacity disabled:opacity-50"
									style="background:{accent};"
								>
									{#if saving}
										<LoaderIcon class="h-3.5 w-3.5 animate-spin" />
										{m.research_diary_saving()}
									{:else}
										<CheckIcon class="h-3.5 w-3.5" />
										{m.research_diary_save()}
									{/if}
								</button>
							</div>
						</div>

						{#if saveError}
							<div
								class="flex items-center gap-2 rounded-lg border px-3 py-2 text-xs"
								style="background:{dangerTint}; border-color:{danger}; color:{danger};"
							>
								<AlertCircleIcon class="h-4 w-4 shrink-0" />
								<span>{saveError}</span>
							</div>
						{/if}

						<!-- Title -->
						<div class="flex flex-col gap-1.5">
							<label
								for="research-diary-title"
								class="text-xs font-semibold"
								style="color:{textSecondary};"
							>
								{m.research_diary_field_title()} <span style="color:{danger};">*</span>
							</label>
							<input
								id="research-diary-title"
								type="text"
								bind:value={formTitle}
								required
								placeholder={m.research_diary_title_placeholder()}
								class="rounded-lg border px-3 py-2 text-sm outline-none"
								style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
							/>
						</div>

						<!-- Summary -->
						<div class="flex flex-col gap-1.5">
							<label
								for="research-diary-summary"
								class="text-xs font-semibold"
								style="color:{textSecondary};"
							>
								{m.research_diary_field_summary()}
							</label>
							<textarea
								id="research-diary-summary"
								rows={2}
								bind:value={formSummary}
								placeholder={m.research_diary_summary_placeholder()}
								class="rounded-lg border px-3 py-2 text-xs outline-none"
								style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
							></textarea>
						</div>

						<!-- Keywords -->
						<div class="flex flex-col gap-1.5">
							<label
								for="research-diary-keywords"
								class="text-xs font-semibold"
								style="color:{textSecondary};"
							>
								{m.research_diary_field_keywords()}
							</label>
							<div class="flex gap-2">
								<input
									id="research-diary-keywords"
									type="text"
									bind:value={kwInput}
									onkeydown={handleKeywordKeydown}
									placeholder={m.research_diary_keywords_placeholder()}
									class="flex-1 rounded-lg border px-3 py-1.5 text-xs outline-none"
									style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
								/>
								<button
									type="button"
									onclick={addKeyword}
									class="rounded-lg border px-3 py-1.5 text-xs font-medium"
									style="background:{surface2}; border-color:{borderColor}; color:{textPrimary};"
								>
									{m.research_diary_add_keyword()}
								</button>
							</div>
							{#if formKeywords.length > 0}
								<div class="mt-1 flex flex-wrap gap-1.5">
									{#each formKeywords as kw}
										<span
											class="inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-xs"
											style="background:{accentTint}; color:{accent};"
										>
											{kw}
											<button
												type="button"
												onclick={() => removeKeyword(kw)}
												aria-label={m.research_diary_remove_keyword({ keyword: kw })}
												class="rounded-full p-0.5 hover:opacity-75"
											>
												<XIcon class="h-3 w-3" />
											</button>
										</span>
									{/each}
								</div>
							{/if}
						</div>

						<!-- Content (Rich Text Editor) -->
						<div class="flex flex-col gap-1.5">
							<div class="flex items-center justify-between">
								<span class="text-xs font-semibold" style="color:{textSecondary};">
									{m.research_diary_field_content()}
								</span>
								<span class="text-[11px]" style="color:{textMuted};">
									{pageWidthPx === null ? m.research_diary_width_full() : `${pageWidthPx}px`}
								</span>
							</div>
							<RichTextEditor
								value={formContent}
								{darkMode}
								placeholder={m.research_diary_content_placeholder()}
								minHeight="360px"
								onChange={(html) => (formContent = html)}
							/>
						</div>
					</form>
					<div
						role="separator"
						aria-orientation="vertical"
						aria-label={m.research_diary_resize_width()}
						title={m.research_diary_resize_width()}
						onpointerdown={startPageResize}
						class="select-none absolute top-0 -right-2.5 bottom-0 flex w-3 cursor-ew-resize items-center justify-center opacity-0 transition-opacity hover:opacity-100"
						style={resizingWidth ? 'opacity:1;' : ''}
					>
						<div class="h-12 w-1 rounded-full" style="background:{accent};"></div>
					</div>
				</div>
			{:else if selectedDiary}
				<div class="relative mx-auto" style={pageContainerStyle} bind:this={pageContainerEl}>
					<article class="flex flex-col gap-5">
						<header
							class="flex flex-wrap items-start justify-between gap-4 border-b pb-4"
							style="border-color:{borderColor};"
						>
							<div class="min-w-0 flex-1">
								<h2 class="text-xl font-bold" style="color:{textPrimary};">
									{selectedDiary.title}
								</h2>
								<div
									class="mt-2 flex flex-col items-start gap-1 text-xs"
									style="color:{textMuted};"
								>
									<span class="inline-flex items-center gap-1.5">
										<HashIcon class="h-3.5 w-3.5" />
										{m.research_diary_id()}: {selectedDiary.id}
									</span>
									<span class="inline-flex items-center gap-1.5">
										<UserIcon class="h-3.5 w-3.5" />
										{m.research_diary_author()}:
										<strong style="color:{textSecondary};">{selectedDiary.user_name || '—'}</strong>
									</span>
									<span class="inline-flex items-center gap-1.5">
										<CalendarIcon class="h-3.5 w-3.5" />
										{m.research_diary_created()}: {formatDate(selectedDiary.created_at)}
									</span>
									{#if formatDate(selectedDiary.updated_at) !== formatDate(selectedDiary.created_at)}
										<span class="inline-flex items-center gap-1.5">
											<CalendarIcon class="h-3.5 w-3.5" />
											{m.research_diary_updated()}: {formatDate(selectedDiary.updated_at)}
										</span>
									{/if}
								</div>
							</div>
							<div class="flex shrink-0 flex-wrap items-center gap-2">
								<div
									class="inline-flex items-center gap-1 rounded-lg border px-1.5 py-1 text-[11px]"
									style="background:{cardBg}; border-color:{borderColor}; color:{textSecondary};"
									title={m.research_diary_page_width()}
								>
									<span class="px-1" style="color:{textMuted};">{m.research_diary_page_width()}:</span>
									{#each [{ label: '768', val: 768 }, { label: '960', val: 960 }, { label: '1280', val: 1280 }, { label: m.research_diary_width_full(), val: null }] as preset}
										<button
											type="button"
											onclick={() => saveWidthPref(preset.val)}
											class="rounded px-1.5 py-0.5 transition-colors"
											style="background:{pageWidthPx === preset.val ? accentTint : 'transparent'}; color:{pageWidthPx === preset.val ? accent : textSecondary}; font-weight:{pageWidthPx === preset.val ? '600' : '400'};"
										>
											{preset.label}
										</button>
									{/each}
								</div>
								<button
									type="button"
									onclick={() => startEdit(selectedDiary!)}
									class="inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium"
									style="background:{cardBg}; border-color:{borderColor}; color:{textPrimary};"
								>
									<PencilIcon class="h-3.5 w-3.5" />
									{m.research_diary_edit()}
								</button>
								<button
									type="button"
									onclick={(e) => requestDelete(selectedDiary!, e)}
									class="inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium"
									style="background:{dangerTint}; border-color:{danger}; color:{danger};"
								>
									<Trash2Icon class="h-3.5 w-3.5" />
									{m.research_diary_delete()}
								</button>
							</div>
						</header>

						{#if selectedDiary.summary}
							<div
								class="rounded-lg border p-3.5"
								style="background:{cardBg}; border-color:{borderColor};"
							>
								<div
									class="mb-1 text-[11px] font-semibold tracking-wider uppercase"
									style="color:{textMuted};"
								>
									{m.research_diary_field_summary()}
								</div>
								<p class="text-sm leading-relaxed" style="color:{textSecondary};">
									{selectedDiary.summary}
								</p>
							</div>
						{/if}

						{#if selectedDiary.keywords?.length}
							<div class="flex flex-wrap items-center gap-1.5">
								<span class="mr-1 text-xs font-semibold" style="color:{textMuted};">{m.research_diary_field_keywords()}:</span>
								{#each selectedDiary.keywords as kw}
									<span
										class="inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-xs"
										style="background:{accentTint}; color:{accent};"
									>
										<TagIcon class="h-3 w-3" />
										{kw}
									</span>
								{/each}
							</div>
						{/if}

						<div
							class="rounded-xl border p-5"
							style="background:{cardBg}; border-color:{borderColor};"
						>
							<div
								class="mb-3 text-[11px] font-semibold tracking-wider uppercase"
								style="color:{textMuted};"
							>
								{m.research_diary_field_content()}
							</div>
							{#if selectedDiary.content?.trim()}
								<RichTextEditor
									value={selectedDiary.content}
									editable={false}
									{darkMode}
								/>
							{:else}
								<p class="text-xs italic" style="color:{textMuted};">
									{m.research_diary_no_content()}
								</p>
							{/if}
						</div>
					</article>
					<div
						role="separator"
						aria-orientation="vertical"
						aria-label={m.research_diary_resize_width()}
						title={m.research_diary_resize_width()}
						onpointerdown={startPageResize}
						class="select-none absolute top-0 -right-2.5 bottom-0 flex w-3 cursor-ew-resize items-center justify-center opacity-0 transition-opacity hover:opacity-100"
						style={resizingWidth ? 'opacity:1;' : ''}
					>
						<div class="h-12 w-1 rounded-full" style="background:{accent};"></div>
					</div>
				</div>
			{:else}
				<div class="flex h-full flex-col items-center justify-center text-center">
					<BookOpenIcon class="mb-3 h-10 w-10" style="color:{textMuted};" />
					<p class="text-sm font-medium" style="color:{textSecondary};">
						{m.research_diary_select_prompt()}
					</p>
					<button
						type="button"
						onclick={startCreate}
						class="mt-4 inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-medium text-white"
						style="background:{accent};"
					>
						<PlusIcon class="h-3.5 w-3.5" />
						{m.research_diary_new_diary()}
					</button>
				</div>
			{/if}
		</section>
	</div>
</div>

{#if deleteAnchor && deleteTarget}
	<dialog
		bind:this={deleteDialog}
		aria-labelledby={deleteTitleId}
		onclose={closeDeleteDialog}
		class="fixed m-0 max-w-110 min-w-75 resize overflow-auto rounded-xl border p-0 shadow-2xl"
		style="background:{cardBg}; border-color:{borderColor}; color:{textPrimary};"
	>
		<header
			use:movableDialog={deleteAnchor}
			class="flex cursor-move items-center justify-between border-b px-4 py-3"
			style="border-color:{borderColor}; touch-action:none;"
		>
			<h2 id={deleteTitleId} class="text-sm font-semibold" style="color:{textPrimary};">
				{m.research_diary_delete_confirm_title()}
			</h2>
			<button
				type="button"
				onclick={closeDeleteDialog}
				aria-label={m.research_diary_cancel()}
				class="rounded p-1"
				style="color:{textMuted};"
			>
				<XIcon class="h-4 w-4" />
			</button>
		</header>
		<div class="flex flex-col gap-3 p-4">
			<p class="text-xs leading-relaxed" style="color:{textSecondary};">
				{m.research_diary_delete_confirm_body({ title: deleteTarget.title })}
			</p>
			{#if deleteError}
				<p class="text-xs" style="color:{danger};">{deleteError}</p>
			{/if}
			<div class="flex justify-end gap-2 pt-1">
				<button
					type="button"
					onclick={closeDeleteDialog}
					disabled={deleting}
					class="rounded-lg border px-3 py-1.5 text-xs font-medium"
					style="border-color:{borderColor}; color:{textSecondary}; background:{surface2};"
				>
					{m.research_diary_cancel()}
				</button>
				<button
					type="button"
					onclick={confirmDelete}
					disabled={deleting}
					class="inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium text-white disabled:opacity-50"
					style="background:{danger};"
				>
					{#if deleting}
						<LoaderIcon class="h-3.5 w-3.5 animate-spin" />
					{/if}
					{m.research_diary_delete()}
				</button>
			</div>
		</div>
	</dialog>
{/if}
