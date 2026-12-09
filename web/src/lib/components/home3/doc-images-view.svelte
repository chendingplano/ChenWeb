<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { onDestroy, untrack, type Snippet } from 'svelte';
	import SearchIcon from '@lucide/svelte/icons/search';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import ImageIcon from '@lucide/svelte/icons/image';
	import KbInputRecordBrowser from './kb-input-record-browser.svelte';
	import PdfViewWindow from './pdf-view-window.svelte';
	import type { PdfPageViewport } from './shared-pdf-viewer.svelte';
	import ImageViewer from '$lib/components/shared-ui/image-viewer/image-viewer.svelte';
	import type { KbInputRecord } from '$lib/services/kbService';
	import {
		getInputImageDetail,
		listInputImages,
		type DocImageCounts,
		type DocImageListItem,
		type DocImageObject,
		type DocImageRelation
	} from '$lib/services/docImagesService';

	const MINERU_COORD_SIZE = 1000;

	let {
		darkMode = true,
		embedded = false,
		record = null,
		onSelectImage,
		onImageDetailsChange
	}: {
		darkMode?: boolean;
		embedded?: boolean;
		record?: KbInputRecord | null;
		onSelectImage?: (id: number | null) => void;
		onImageDetailsChange?: (details: Snippet | null) => void;
	} = $props();

	let selectedRecord = $state<KbInputRecord | null>(null);
	let items = $state<DocImageListItem[]>([]);
	let counts = $state<DocImageCounts>({
		total: 0,
		figures: 0,
		tables: 0,
		formulas: 0,
		analyzed: 0,
		skipped: 0,
		failed: 0
	});
	let analyzeStatus = $state('');
	let loadingList = $state(false);
	let listError = $state('');

	let categoryFilter = $state<'all' | 'figures' | 'tables' | 'formulas'>('all');
	let searchQuery = $state('');

	let selectedImageId = $state<number | null>(null);
	let selectedImage = $state<DocImageListItem | null>(null);
	let detailObjects = $state<DocImageObject[]>([]);
	let detailRelations = $state<DocImageRelation[]>([]);
	let loadingDetail = $state(false);
	let detailError = $state('');
	let detailTab = $state<'details' | 'objects' | 'relations'>('details');
	let highlightedObjectId = $state<number | null>(null);

	let centerMode = $state<'pdf' | 'image'>('pdf');
	let pdfPage = $state(1);
	let pdfZoom = $state(0.75);
	let pdfNumPages = $state(0);
	let highlightVersion = $state(0);

	let listAbort: AbortController | undefined;
	let detailAbort: AbortController | undefined;

	// Theme tokens
	let bg = $derived(darkMode ? '#141724' : '#F6F7FB');
	let panelBg = $derived(darkMode ? '#1B1F30' : '#FFFFFF');
	let cardBg = $derived(darkMode ? '#22273B' : '#F8FAFC');
	let cardActiveBg = $derived(darkMode ? 'rgba(129, 140, 248, 0.16)' : 'rgba(99, 102, 241, 0.10)');
	let borderColor = $derived(darkMode ? '#2B3148' : '#E2E8F0');
	let textPrimary = $derived(darkMode ? '#E2E8F0' : '#0F172A');
	let textSecondary = $derived(darkMode ? '#94A3B8' : '#475569');
	let accent = $derived(darkMode ? '#818CF8' : '#4F46E5');
	let badgeBg = $derived(darkMode ? '#2B3148' : '#E2E8F0');

	let filteredItems = $derived.by(() => {
		const q = searchQuery.trim().toLowerCase();
		return items.filter((item) => {
			if (categoryFilter === 'figures') {
				if (item.source_line_type === 'table-image' || item.source_line_type === 'equation-image') {
					return false;
				}
			} else if (categoryFilter === 'tables') {
				if (item.source_line_type !== 'table-image') return false;
			} else if (categoryFilter === 'formulas') {
				if (item.source_line_type !== 'equation-image') return false;
			}
			if (!q) return true;
			const hay = [
				item.title,
				item.caption,
				item.footnote,
				item.description,
				item.visible_text,
				item.image_type,
				item.relative_path,
				...(item.keywords ?? [])
			]
				.join(' ')
				.toLowerCase();
			return hay.includes(q);
		});
	});

	let highlightPages = $derived.by(() => {
		if (!selectedImage || !selectedImage.page_number || !selectedImage.page_bbox?.length) {
			return [] as number[];
		}
		return [selectedImage.page_number];
	});

	$effect(() => {
		if (!embedded) return;
		const next = record;
		if (next) {
			untrack(() => {
				void handleSelectRecord(next);
			});
		} else {
			untrack(() => {
				resetState();
			});
		}
	});

	$effect(() => {
		if (onImageDetailsChange) {
			onImageDetailsChange(selectedImage ? imageDetailsSnippet : null);
		}
	});

	onDestroy(() => {
		listAbort?.abort();
		detailAbort?.abort();
		onImageDetailsChange?.(null);
	});

	function resetState() {
		listAbort?.abort();
		detailAbort?.abort();
		selectedRecord = null;
		items = [];
		counts = { total: 0, figures: 0, tables: 0, formulas: 0, analyzed: 0, skipped: 0, failed: 0 };
		analyzeStatus = '';
		listError = '';
		selectedImageId = null;
		selectedImage = null;
		detailObjects = [];
		detailRelations = [];
		highlightedObjectId = null;
		onSelectImage?.(null);
	}

	async function handleSelectRecord(rec: KbInputRecord) {
		listAbort?.abort();
		detailAbort?.abort();
		selectedRecord = rec;
		selectedImageId = null;
		selectedImage = null;
		detailObjects = [];
		detailRelations = [];
		highlightedObjectId = null;
		centerMode = rec.type?.toLowerCase() === 'pdf' ? 'pdf' : 'image';
		pdfPage = 1;
		onSelectImage?.(null);
		await fetchImages(rec.id);
	}

	async function fetchImages(inputId: number) {
		listAbort?.abort();
		const ctrl = new AbortController();
		listAbort = ctrl;
		loadingList = true;
		listError = '';
		try {
			const resp = await listInputImages(inputId, undefined, ctrl.signal);
			if (ctrl.signal.aborted) return;
			items = resp.items ?? [];
			counts = resp.counts ?? counts;
			analyzeStatus = resp.analyze_images_status ?? '';
			if (items.length > 0) {
				const existing = items.find((it) => it.id === selectedImageId);
				void selectImage(existing ?? items[0]);
			}
		} catch (err) {
			if (ctrl.signal.aborted) return;
			listError = err instanceof Error ? err.message : String(err);
			items = [];
		} finally {
			if (!ctrl.signal.aborted) {
				loadingList = false;
			}
		}
	}

	async function selectImage(item: DocImageListItem) {
		selectedImageId = item.id;
		selectedImage = item;
		highlightedObjectId = null;
		detailTab = 'details';
		onSelectImage?.(item.id);

		const hasPdfCoords =
			selectedRecord?.type?.toLowerCase() === 'pdf' &&
			item.page_number != null &&
			item.page_number > 0 &&
			Array.isArray(item.page_bbox) &&
			item.page_bbox.length === 4;

		if (hasPdfCoords) {
			centerMode = 'pdf';
			pdfPage = item.page_number!;
			highlightVersion += 1;
		} else if (!selectedRecord || selectedRecord.type?.toLowerCase() !== 'pdf' || !item.page_number) {
			centerMode = 'image';
		} else {
			pdfPage = item.page_number;
			highlightVersion += 1;
		}

		if (!selectedRecord) return;
		detailAbort?.abort();
		const ctrl = new AbortController();
		detailAbort = ctrl;
		loadingDetail = true;
		detailError = '';
		try {
			const resp = await getInputImageDetail(selectedRecord.id, item.id, ctrl.signal);
			if (ctrl.signal.aborted) return;
			selectedImage = resp.image;
			detailObjects = resp.objects ?? [];
			detailRelations = resp.relations ?? [];
		} catch (err) {
			if (ctrl.signal.aborted) return;
			detailError = err instanceof Error ? err.message : String(err);
			detailObjects = [];
			detailRelations = [];
		} finally {
			if (!ctrl.signal.aborted) {
				loadingDetail = false;
			}
		}
	}

	function handleListKeydown(e: KeyboardEvent) {
		if (filteredItems.length === 0) return;
		if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
		e.preventDefault();
		const idx = filteredItems.findIndex((it) => it.id === selectedImageId);
		const nextIdx =
			e.key === 'ArrowDown'
				? Math.min(filteredItems.length - 1, idx < 0 ? 0 : idx + 1)
				: Math.max(0, idx <= 0 ? 0 : idx - 1);
		if (filteredItems[nextIdx]) {
			void selectImage(filteredItems[nextIdx]);
		}
	}

	function renderImageHighlight(pageNo: number, viewport: PdfPageViewport, overlay: HTMLDivElement) {
		if (!selectedImage || selectedImage.page_number !== pageNo) return;
		const c = selectedImage.page_bbox;
		if (!Array.isArray(c) || c.length < 4) return;
		const left = (Math.min(c[0], c[2]) * viewport.width) / MINERU_COORD_SIZE;
		const top = (Math.min(c[1], c[3]) * viewport.height) / MINERU_COORD_SIZE;
		const width = (Math.abs(c[2] - c[0]) * viewport.width) / MINERU_COORD_SIZE;
		const height = (Math.abs(c[3] - c[1]) * viewport.height) / MINERU_COORD_SIZE;
		if (width < 1 || height < 1) return;
		const box = document.createElement('div');
		box.className = 'pdf-highlight';
		box.style.position = 'absolute';
		box.style.boxSizing = 'border-box';
		box.style.pointerEvents = 'none';
		box.style.left = `${Math.max(0, left - 2)}px`;
		box.style.top = `${Math.max(0, top - 2)}px`;
		box.style.width = `${width + 4}px`;
		box.style.height = `${height + 4}px`;
		box.style.border = '2px solid #4F46E5';
		box.style.backgroundColor = 'rgba(79, 70, 229, 0.16)';
		box.style.borderRadius = '4px';
		overlay.appendChild(box);
	}

	function categoryLabel(sourceLineType: string): string {
		if (sourceLineType === 'table-image') return m.kb_images_filter_tables();
		if (sourceLineType === 'equation-image') return m.kb_images_filter_formulas();
		return m.kb_images_filter_figures();
	}

	function statusLabel(status: string): string {
		if (status === 'success') return m.kb_images_status_analyzed();
		if (status === 'skipped') return m.kb_images_status_skipped();
		return m.kb_images_status_failed();
	}

	function formatBytes(n: number): string {
		if (n < 1024) return `${n} B`;
		if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
		return `${(n / (1024 * 1024)).toFixed(2)} MB`;
	}

	function displayTitle(item: DocImageListItem): string {
		return item.title?.trim() || item.caption?.trim() || m.kb_images_untitled({ seq: item.image_seq_no });
	}
</script>

{#snippet imageDetailsSnippet()}
	{#if !selectedImage}
		<div class="select-text p-4 text-xs" style="color:{textSecondary};">
			{m.kb_images_select_image_prompt()}
		</div>
	{:else}
		<div class="flex h-full flex-col overflow-hidden select-text" style="color:{textPrimary};">
			<div class="flex shrink-0 items-center gap-1 border-b px-3 py-2" style="border-color:{borderColor};">
				<button
					type="button"
					class="cursor-pointer rounded-md px-2.5 py-1 text-xs font-medium"
					style="background:{detailTab === 'details' ? accent : 'transparent'}; color:{detailTab === 'details' ? '#FFFFFF' : textSecondary};"
					onclick={() => (detailTab = 'details')}
				>
					{m.kb_images_tab_details()}
				</button>
				<button
					type="button"
					class="cursor-pointer rounded-md px-2.5 py-1 text-xs font-medium"
					style="background:{detailTab === 'objects' ? accent : 'transparent'}; color:{detailTab === 'objects' ? '#FFFFFF' : textSecondary};"
					onclick={() => (detailTab = 'objects')}
				>
					{m.kb_images_tab_objects()} ({detailObjects.length})
				</button>
				<button
					type="button"
					class="cursor-pointer rounded-md px-2.5 py-1 text-xs font-medium"
					style="background:{detailTab === 'relations' ? accent : 'transparent'}; color:{detailTab === 'relations' ? '#FFFFFF' : textSecondary};"
					onclick={() => (detailTab = 'relations')}
				>
					{m.kb_images_tab_relations()} ({detailRelations.length})
				</button>
			</div>

			<div class="min-h-0 flex-1 space-y-3 overflow-y-auto p-3 text-xs">
				{#if loadingDetail}
					<div style="color:{textSecondary};">{m.kb_images_loading()}</div>
				{:else if detailError}
					<div class="rounded-lg border border-red-500/40 bg-red-500/10 p-2.5 text-red-400">
						{detailError}
					</div>
				{:else if detailTab === 'details'}
					<div class="text-sm font-semibold">{displayTitle(selectedImage)}</div>

					{#if selectedImage.analysis_status === 'skipped'}
						<div class="rounded-lg border p-2.5" style="border-color:{borderColor}; background:{cardBg}; color:{textSecondary};">
							{m.kb_images_skipped_notice()}
						</div>
					{/if}

					<div class="grid grid-cols-2 gap-2 rounded-lg border p-2.5" style="border-color:{borderColor}; background:{cardBg};">
						<div>
							<div style="color:{textSecondary};">{m.kb_images_field_image_type()}</div>
							<div class="font-medium">{selectedImage.image_type || '-'}</div>
						</div>
						<div>
							<div style="color:{textSecondary};">{m.kb_images_field_source_type()}</div>
							<div class="font-medium">{categoryLabel(selectedImage.source_line_type)}</div>
						</div>
						<div>
							<div style="color:{textSecondary};">{m.kb_images_field_status()}</div>
							<div class="font-medium">{statusLabel(selectedImage.analysis_status)}</div>
						</div>
						<div>
							<div style="color:{textSecondary};">{m.kb_images_field_page()}</div>
							<div class="font-medium">{selectedImage.page_number ?? '-'}</div>
						</div>
						<div>
							<div style="color:{textSecondary};">{m.kb_images_field_dimensions()}</div>
							<div class="font-medium">
								{selectedImage.width && selectedImage.height ? `${selectedImage.width} × ${selectedImage.height}` : '-'}
							</div>
						</div>
						<div>
							<div style="color:{textSecondary};">{m.kb_images_field_file_size()}</div>
							<div class="font-medium">{formatBytes(selectedImage.file_size_bytes)}</div>
						</div>
						{#if selectedImage.vision_model}
							<div class="col-span-2">
								<div style="color:{textSecondary};">{m.kb_images_field_model()}</div>
								<div class="font-mono text-[11px]">{selectedImage.vision_model}</div>
							</div>
						{/if}
						{#if selectedImage.prompt_ref}
							<div class="col-span-2">
								<div style="color:{textSecondary};">{m.kb_images_field_prompt()}</div>
								<div class="font-mono text-[11px]">{selectedImage.prompt_ref}</div>
							</div>
						{/if}
					</div>

					{#if selectedImage.caption}
						<div>
							<div class="mb-1 font-semibold" style="color:{textSecondary};">{m.kb_images_section_caption()}</div>
							<p class="whitespace-pre-wrap leading-relaxed">{selectedImage.caption}</p>
						</div>
					{/if}

					{#if selectedImage.footnote}
						<div>
							<div class="mb-1 font-semibold" style="color:{textSecondary};">{m.kb_images_section_footnote()}</div>
							<p class="whitespace-pre-wrap leading-relaxed">{selectedImage.footnote}</p>
						</div>
					{/if}

					{#if selectedImage.description}
						<div>
							<div class="mb-1 font-semibold" style="color:{textSecondary};">{m.kb_images_section_description()}</div>
							<p class="whitespace-pre-wrap leading-relaxed">{selectedImage.description}</p>
						</div>
					{/if}

					{#if selectedImage.visible_text}
						<div>
							<div class="mb-1 font-semibold" style="color:{textSecondary};">{m.kb_images_section_visible_text()}</div>
							<pre class="overflow-x-auto rounded-lg border p-2 whitespace-pre-wrap font-mono text-[11px]" style="border-color:{borderColor}; background:{cardBg};">{selectedImage.visible_text}</pre>
						</div>
					{/if}

					{#if selectedImage.dominant_colors?.length}
						<div>
							<div class="mb-1 font-semibold" style="color:{textSecondary};">{m.kb_images_section_colors()}</div>
							<div class="flex flex-wrap gap-1.5">
								{#each selectedImage.dominant_colors as colorName (colorName)}
									<span class="rounded-full px-2 py-0.5 text-[11px]" style="background:{badgeBg};">{colorName}</span>
								{/each}
							</div>
						</div>
					{/if}

					{#if selectedImage.keywords?.length}
						<div>
							<div class="mb-1 font-semibold" style="color:{textSecondary};">{m.kb_images_section_keywords()}</div>
							<div class="flex flex-wrap gap-1.5">
								{#each selectedImage.keywords as kw (kw)}
									<span class="rounded-full px-2 py-0.5 text-[11px]" style="background:{badgeBg};">{kw}</span>
								{/each}
							</div>
						</div>
					{/if}

					{#if selectedImage.uncertainty_notes}
						<div class="rounded-lg border border-amber-500/40 bg-amber-500/10 p-2.5">
							<div class="mb-1 font-semibold text-amber-400">{m.kb_images_section_uncertainty()}</div>
							<p class="whitespace-pre-wrap leading-relaxed">{selectedImage.uncertainty_notes}</p>
						</div>
					{/if}
				{:else if detailTab === 'objects'}
					{#if detailObjects.length === 0}
						<div style="color:{textSecondary};">{m.kb_images_no_objects()}</div>
					{:else}
						{#each detailObjects as obj (obj.id)}
							<button
								type="button"
								class="w-full cursor-pointer rounded-lg border p-2.5 text-left transition"
								style="border-color:{highlightedObjectId === obj.id ? accent : borderColor}; background:{highlightedObjectId === obj.id ? cardActiveBg : cardBg};"
								onclick={() => (highlightedObjectId = highlightedObjectId === obj.id ? null : obj.id)}
							>
								<div class="flex items-center justify-between gap-2">
									<span class="font-semibold">{obj.object_name}</span>
									{#if obj.object_type}
										<span class="rounded px-1.5 py-0.5 text-[10px]" style="background:{badgeBg};">{obj.object_type}</span>
									{/if}
								</div>
								{#if obj.description}
									<p class="mt-1 leading-relaxed" style="color:{textSecondary};">{obj.description}</p>
								{/if}
								<div class="mt-1.5 flex flex-wrap gap-2 text-[11px]" style="color:{textSecondary};">
									{#if obj.color}
										<span>{m.kb_images_object_color()}: {obj.color}</span>
									{/if}
									{#if obj.confidence != null}
										<span>{m.kb_images_object_confidence()}: {Math.round(obj.confidence * 100)}%</span>
									{/if}
								</div>
								{#if obj.attributes && Object.keys(obj.attributes).length > 0}
									<div class="mt-1.5 space-y-0.5 border-t pt-1.5 text-[11px]" style="border-color:{borderColor}; color:{textSecondary};">
										{#each Object.entries(obj.attributes) as [k, v] (k)}
											<div><span class="font-medium">{k}:</span> {typeof v === 'object' ? JSON.stringify(v) : String(v)}</div>
										{/each}
									</div>
								{/if}
							</button>
						{/each}
					{/if}
				{:else}
					{#if detailRelations.length === 0}
						<div style="color:{textSecondary};">{m.kb_images_no_relations()}</div>
					{:else}
						{#each detailRelations as rel (rel.id)}
							<div
								class="rounded-lg border p-2.5"
								style="border-color:{highlightedObjectId && (rel.source_object_id === highlightedObjectId || rel.target_object_id === highlightedObjectId) ? accent : borderColor}; background:{cardBg};"
							>
								<div class="font-medium">
									<span>{rel.source_object_name || rel.source_local_id}</span>
									<span class="mx-1 rounded px-1.5 py-0.5 font-mono text-[10px]" style="background:{badgeBg}; color:{accent};">{rel.relation_type}</span>
									<span>{rel.target_object_name || rel.target_local_id}</span>
								</div>
								{#if rel.description}
									<p class="mt-1 leading-relaxed" style="color:{textSecondary};">{rel.description}</p>
								{/if}
								{#if rel.confidence != null}
									<div class="mt-1 text-[11px]" style="color:{textSecondary};">
										{m.kb_images_object_confidence()}: {Math.round(rel.confidence * 100)}%
									</div>
								{/if}
							</div>
						{/each}
					{/if}
				{/if}
			</div>
		</div>
	{/if}
{/snippet}

<div class="flex h-full min-h-0 w-full overflow-hidden select-text" style="background:{bg}; color:{textPrimary};">
	{#if !embedded}
		<div class="h-full shrink-0 border-r" style="border-color:{borderColor};">
			<KbInputRecordBrowser
				{darkMode}
				instanceKey="kb-images"
				selectedId={selectedRecord?.id ?? null}
				onSelect={(rec) => void handleSelectRecord(rec)}
			/>
		</div>
	{/if}

	<!-- Image list pane -->
	<!-- The keydown delegates ArrowUp/ArrowDown bubbling from the focused item buttons; the section itself is not focusable. -->
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<section
		class="flex h-full w-80 shrink-0 flex-col border-r"
		style="background:{panelBg}; border-color:{borderColor};"
		onkeydown={handleListKeydown}
	>
		<div class="space-y-2 border-b p-3" style="border-color:{borderColor};">
			<div class="flex items-center justify-between gap-2">
				<h2 class="text-sm font-semibold">{m.kb_images_title()} ({counts.total})</h2>
				{#if selectedRecord}
					<button
						type="button"
						class="flex cursor-pointer items-center gap-1 rounded-md px-2 py-1 text-xs"
						style="background:{cardBg}; color:{textSecondary}; border:1px solid {borderColor};"
						onclick={() => selectedRecord && void fetchImages(selectedRecord.id)}
						title={m.kb_images_refresh()}
					>
						<RefreshCwIcon class="h-3.5 w-3.5" />
						{m.kb_images_refresh()}
					</button>
				{/if}
			</div>

			<div class="flex flex-wrap gap-1">
				{#each [
					{ key: 'all', label: `${m.kb_images_filter_all()} (${counts.total})` },
					{ key: 'figures', label: `${m.kb_images_filter_figures()} (${counts.figures})` },
					{ key: 'tables', label: `${m.kb_images_filter_tables()} (${counts.tables})` },
					{ key: 'formulas', label: `${m.kb_images_filter_formulas()} (${counts.formulas})` }
				] as tab (tab.key)}
					<button
						type="button"
						class="cursor-pointer rounded-md px-2 py-1 text-[11px] font-medium"
						style="background:{categoryFilter === tab.key ? accent : cardBg}; color:{categoryFilter === tab.key ? '#FFFFFF' : textSecondary};"
						onclick={() => (categoryFilter = tab.key as 'all' | 'figures' | 'tables' | 'formulas')}
					>
						{tab.label}
					</button>
				{/each}
			</div>

			<div class="relative">
				<SearchIcon class="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2" style="color:{textSecondary};" />
				<input
					type="text"
					bind:value={searchQuery}
					placeholder={m.kb_images_search_placeholder()}
					class="w-full rounded-md border py-1.5 pr-2 pl-8 text-xs outline-none"
					style="background:{cardBg}; border-color:{borderColor}; color:{textPrimary};"
				/>
			</div>
		</div>

		<div class="min-h-0 flex-1 space-y-2 overflow-y-auto p-2.5">
			{#if !selectedRecord}
				<div class="p-4 text-center text-xs" style="color:{textSecondary};">
					{m.kb_images_select_document_prompt()}
				</div>
			{:else if loadingList}
				<div class="p-4 text-center text-xs" style="color:{textSecondary};">
					{m.kb_images_loading()}
				</div>
			{:else if listError}
				<div class="space-y-2 rounded-lg border border-red-500/40 bg-red-500/10 p-3 text-xs text-red-400">
					<div>{listError}</div>
					<button
						type="button"
						class="cursor-pointer rounded border border-red-400/50 px-2 py-1 text-xs"
						onclick={() => selectedRecord && void fetchImages(selectedRecord.id)}
					>
						{m.kb_images_retry()}
					</button>
				</div>
			{:else if items.length === 0}
				<div class="p-4 text-center text-xs" style="color:{textSecondary};">
					{analyzeStatus ? m.kb_images_empty_none_found() : m.kb_images_empty_not_analyzed()}
				</div>
			{:else if filteredItems.length === 0}
				<div class="p-4 text-center text-xs" style="color:{textSecondary};">
					{m.kb_images_empty_filtered()}
				</div>
			{:else}
				{#each filteredItems as item (item.id)}
					<button
						type="button"
						class="flex w-full cursor-pointer items-start gap-2.5 rounded-lg border p-2 text-left transition"
						style="border-color:{selectedImageId === item.id ? accent : borderColor}; background:{selectedImageId === item.id ? cardActiveBg : cardBg};"
						onclick={() => void selectImage(item)}
					>
						<img
							src={item.file_url}
							alt={displayTitle(item)}
							loading="lazy"
							class="h-14 w-14 shrink-0 rounded border object-cover"
							style="border-color:{borderColor}; background:{panelBg};"
						/>
						<div class="min-w-0 flex-1">
							<div class="truncate text-xs font-medium">{displayTitle(item)}</div>
							<div class="mt-1 flex flex-wrap gap-1 text-[10px]">
								<span class="rounded px-1.5 py-0.5" style="background:{badgeBg};">{categoryLabel(item.source_line_type)}</span>
								{#if item.image_type}
									<span class="rounded px-1.5 py-0.5" style="background:{badgeBg};">{item.image_type}</span>
								{/if}
								{#if item.page_number}
									<span class="rounded px-1.5 py-0.5" style="background:{badgeBg};">{m.kb_images_page_badge({ page: item.page_number })}</span>
								{/if}
								{#if item.object_count > 0}
									<span class="rounded px-1.5 py-0.5" style="background:{badgeBg}; color:{accent};">{m.kb_images_objects_count({ count: item.object_count })}</span>
								{/if}
							</div>
						</div>
					</button>
				{/each}
			{/if}
		</div>
	</section>

	<!-- Center viewer pane -->
	<section class="flex min-w-0 flex-1 flex-col overflow-hidden">
		{#if selectedRecord}
			<div class="flex shrink-0 items-center justify-between border-b px-3 py-2" style="background:{panelBg}; border-color:{borderColor};">
				<div class="flex items-center gap-1.5">
					{#if selectedRecord.type?.toLowerCase() === 'pdf'}
						<button
							type="button"
							class="flex cursor-pointer items-center gap-1.5 rounded-md px-2.5 py-1 text-xs font-medium"
							style="background:{centerMode === 'pdf' ? accent : cardBg}; color:{centerMode === 'pdf' ? '#FFFFFF' : textSecondary};"
							onclick={() => (centerMode = 'pdf')}
						>
							<FileTextIcon class="h-3.5 w-3.5" />
							{m.kb_images_view_pdf()}
						</button>
					{/if}
					<button
						type="button"
						class="flex cursor-pointer items-center gap-1.5 rounded-md px-2.5 py-1 text-xs font-medium"
						style="background:{centerMode === 'image' ? accent : cardBg}; color:{centerMode === 'image' ? '#FFFFFF' : textSecondary};"
						onclick={() => (centerMode = 'image')}
					>
						<ImageIcon class="h-3.5 w-3.5" />
						{m.kb_images_view_extracted()}
					</button>
				</div>
				{#if selectedImage && selectedRecord.type?.toLowerCase() === 'pdf' && (!selectedImage.page_number || !selectedImage.page_bbox?.length)}
					<span class="text-xs" style="color:{textSecondary};">{m.kb_images_no_pdf_coords()}</span>
				{/if}
			</div>

			<div class="flex min-h-0 flex-1 flex-col overflow-hidden">
				{#if centerMode === 'pdf' && selectedRecord.type?.toLowerCase() === 'pdf'}
					<PdfViewWindow
						inputId={selectedRecord.id}
						fileUrl={`/api/v1/kb/inputs/${selectedRecord.id}/file`}
						bind:page={pdfPage}
						bind:zoom={pdfZoom}
						bind:numPages={pdfNumPages}
						{darkMode}
						showSidebar={false}
						enableSelectionDialog={false}
						alignOverflowingHighlights={true}
						{highlightPages}
						highlightVersion={`${selectedImageId ?? 0}:${highlightVersion}`}
						renderHighlights={renderImageHighlight}
					/>
				{:else if selectedImage}
					<div class="h-full w-full p-2">
						<ImageViewer src={selectedImage.file_url} alt={displayTitle(selectedImage)} />
					</div>
				{:else}
					<div class="flex h-full items-center justify-center p-6 text-xs" style="color:{textSecondary};">
						{m.kb_images_select_image_prompt()}
					</div>
				{/if}
			</div>
		{:else}
			<div class="flex h-full items-center justify-center p-6 text-xs" style="color:{textSecondary};">
				{m.kb_images_select_document_prompt()}
			</div>
		{/if}
	</section>

	{#if !onImageDetailsChange && selectedImage}
		<aside class="h-full w-80 shrink-0 border-l" style="background:{panelBg}; border-color:{borderColor};">
			{@render imageDetailsSnippet()}
		</aside>
	{/if}
</div>
