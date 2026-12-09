<script lang="ts">
	import { onDestroy, onMount, type Snippet } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { getLocale } from '$lib/paraglide/runtime';
	import NameValueVisualizer from '$lib/components/shared-ui/name-value/name-value-visualizer.svelte';
	import type { NameValueInput } from '$lib/components/shared-ui/name-value/name-value';

	export interface CollectionInfo {
		name: string;
		item_count: number;
		updated_at: string;
	}

	export interface ItemRecord {
		id: string;
		collection: string;
		user_id: string;
		model: string;
		language?: string;
		image_filename: string;
		source_type: string;
		source_url?: string;
		created_at: string;
		result: unknown;
	}

	export interface RecognizedObject {
		id?: number | string;
		name?: string;
		score?: number;
		position?: string;
		description?: Record<string, unknown>;
		bbox?: number[];
		mask?: number[];
	}

	let {
		darkMode = false,
		onDetailsChange
	}: {
		darkMode?: boolean;
		onDetailsChange?: (details: Snippet | null) => void;
	} = $props();

	const STORAGE_KEY = 'semos.image-viewer.state.v1';
	const BOX_COLORS = ['#f59e8b', '#5ec8e5', '#f6c453', '#6ee7b7', '#c4b5fd', '#f472b6'];

	let visionModels = $state<string[]>([]);
	let selectedModel = $state('');
	let collections = $state<CollectionInfo[]>([]);
	let selectedCollection = $state('');
	let items = $state<ItemRecord[]>([]);
	let selectedItemId = $state('');

	let newCollectionName = $state('');
	let newCollectionInputEl = $state<HTMLInputElement | null>(null);
	let renamingCollection = $state('');
	let renameValue = $state('');

	let uploadFile = $state<File | null>(null);
	let fileInputEl = $state<HTMLInputElement | null>(null);
	let imageUrl = $state('');

	let analyzing = $state(false);
	let busy = $state(false);
	let errorMsg = $state('');
	let showJson = $state(false);
	let showObjects = $state(false);
	let scanIndex = $state<number | null>(null);
	let detailsTab = $state<'image' | 'object'>('image');
	let zoom = $state(1);
	let rotation = $state(0);
	let imgWidth = $state(0);
	let imgHeight = $state(0);
	let viewportWidth = $state(0);
	let viewportHeight = $state(0);
	let viewerHeight = $state(448);
	let pageWidth = $state<number | null>(null);
	let pageContainerEl = $state<HTMLDivElement | null>(null);

	function bboxArea(obj: RecognizedObject): number {
		if (!Array.isArray(obj.bbox) || obj.bbox.length !== 4) return 0;
		return Math.max(0, obj.bbox[2] - obj.bbox[0]) * Math.max(0, obj.bbox[3] - obj.bbox[1]);
	}

	function itemImageSrc(collection: string, itemId: string): string {
		if (!collection || !itemId) return '';
		return `/api/v1/image-viewer/collections/${encodeURIComponent(collection)}/items/${encodeURIComponent(itemId)}/image`;
	}

	let selectedItem = $derived(items.find((it) => it.id === selectedItemId) ?? null);
	let selectedImageSrc = $derived(
		selectedItem ? itemImageSrc(selectedCollection, selectedItem.id) : ''
	);
	let recognizedObjects = $derived.by((): RecognizedObject[] => {
		const res = selectedItem?.result;
		if (!res || typeof res !== 'object' || !('objects' in res)) return [];
		const objs = (res as { objects?: unknown }).objects;
		return Array.isArray(objs) ? (objs as RecognizedObject[]) : [];
	});
	let sortedObjects = $derived([...recognizedObjects].sort((a, b) => bboxArea(b) - bboxArea(a)));
	let selectedObject = $derived(
		scanIndex !== null && scanIndex >= 0 && scanIndex < sortedObjects.length
			? sortedObjects[scanIndex]
			: null
	);
	let visibleObjects = $derived(selectedObject ? [selectedObject] : sortedObjects);
	let rotated = $derived(rotation % 180 !== 0);
	let frameWidth = $derived(rotated ? imgHeight : imgWidth);
	let frameHeight = $derived(rotated ? imgWidth : imgHeight);
	let fitScale = $derived(
		frameWidth && frameHeight && viewportWidth && viewportHeight
			? Math.min(
					1,
					Math.max(1, viewportWidth - 32) / frameWidth,
					Math.max(1, viewportHeight - 32) / frameHeight
				)
			: 1
	);
	let scale = $derived(fitScale * zoom);

	let imageDetailFields = $derived.by((): NameValueInput[] => {
		if (!selectedItem) return [];
		const fields: NameValueInput[] = [
			{ key: 'filename', label: m.imgv_detail_filename(), values: [selectedItem.image_filename] },
			{ key: 'collection', label: m.imgv_detail_collection(), values: [selectedItem.collection] },
			{
				key: 'model',
				label: m.imgv_detail_model(),
				values: [{ text: selectedItem.model, mono: true }]
			},
			{
				key: 'source_type',
				label: m.imgv_detail_source_type(),
				values: [selectedItem.source_type]
			},
			{
				key: 'source_url',
				label: m.imgv_detail_source_url(),
				values: selectedItem.source_url
					? [{ text: selectedItem.source_url, href: selectedItem.source_url }]
					: []
			},
			{ key: 'language', label: m.imgv_detail_language(), values: [selectedItem.language] },
			{
				key: 'created_at',
				label: m.imgv_detail_created_at(),
				values: [{ text: selectedItem.created_at, mono: true }]
			},
			{
				key: 'dimensions',
				label: m.imgv_detail_dimensions(),
				values:
					imgWidth > 0 && imgHeight > 0 ? [{ text: `${imgWidth} × ${imgHeight}`, mono: true }] : []
			},
			{
				key: 'object_count',
				label: m.imgv_detail_object_count(),
				values: [{ text: String(sortedObjects.length), mono: true }]
			}
		];

		const res = selectedItem.result;
		if (res && typeof res === 'object') {
			if ('scene' in res) {
				const scene = (res as { scene?: unknown }).scene;
				if (typeof scene === 'string' && scene.trim()) {
					fields.push({ key: 'scene', label: m.imgv_detail_scene(), values: [scene] });
				} else if (scene && typeof scene === 'object') {
					const parts = Object.entries(scene as Record<string, unknown>)
						.filter(([, v]) => v !== undefined && v !== null && String(v).trim())
						.map(([k, v]) => `${k}: ${String(v)}`);
					if (parts.length > 0) {
						fields.push({ key: 'scene', label: m.imgv_detail_scene(), values: parts });
					}
				}
			}
			if ('description' in res) {
				const desc = (res as { description?: unknown }).description;
				if (typeof desc === 'string' && desc.trim()) {
					fields.push({ key: 'description', label: m.imgv_detail_description(), values: [desc] });
				}
			}
		}
		return fields;
	});

	let objectDetailFields = $derived.by((): NameValueInput[] => {
		if (!selectedObject) return [];
		const fields: NameValueInput[] = [
			{ key: 'name', label: m.imgv_obj_name(), values: [selectedObject.name] },
			{
				key: 'id',
				label: m.imgv_obj_id(),
				values:
					selectedObject.id !== undefined && selectedObject.id !== null
						? [{ text: String(selectedObject.id), mono: true }]
						: []
			},
			{
				key: 'score',
				label: m.imgv_obj_score(),
				values:
					typeof selectedObject.score === 'number'
						? [{ text: `${Math.round(selectedObject.score * 100)}%`, mono: true }]
						: []
			},
			{ key: 'position', label: m.imgv_obj_position(), values: [selectedObject.position] }
		];

		if (selectedObject.description && typeof selectedObject.description === 'object') {
			for (const [k, v] of Object.entries(selectedObject.description)) {
				if (v !== undefined && v !== null && String(v).trim()) {
					fields.push({
						key: `desc_${k}`,
						label: k,
						values: [String(v)]
					});
				}
			}
		}

		if (Array.isArray(selectedObject.bbox) && selectedObject.bbox.length === 4) {
			fields.push({
				key: 'bbox',
				label: m.imgv_obj_bbox(),
				values: [{ text: `[${selectedObject.bbox.join(', ')}]`, mono: true }]
			});
		}
		if (Array.isArray(selectedObject.mask) && selectedObject.mask.length >= 4) {
			fields.push({
				key: 'mask',
				label: m.imgv_obj_mask_points(),
				values: [{ text: String(Math.floor(selectedObject.mask.length / 2)), mono: true }]
			});
		}
		return fields;
	});

	$effect(() => {
		selectedItemId;
		scanIndex = null;
		zoom = 1;
		rotation = 0;
		imgWidth = 0;
		imgHeight = 0;
	});

	function notifyDetails() {
		onDetailsChange?.(imageViewerDetails as unknown as Snippet);
	}

	function selectSavedItem(itemId: string) {
		selectedItemId = itemId;
		detailsTab = 'image';
		saveSessionState();
		notifyDetails();
	}

	function selectScannedObject(index: number) {
		showObjects = true;
		scanIndex = index;
		detailsTab = 'object';
		notifyDetails();
	}

	function formatObjectMeta(obj: RecognizedObject): string {
		const parts: string[] = [];
		if (obj.position) parts.push(obj.position);
		if (obj.description && typeof obj.description === 'object') {
			for (const [k, v] of Object.entries(obj.description)) {
				if (v !== undefined && v !== null && String(v).trim()) {
					parts.push(`${k}: ${String(v)}`);
				}
			}
		}
		return parts.join(' · ');
	}

	function toggleShowObjects() {
		showObjects = !showObjects;
		scanIndex = null;
	}

	function handleNextObject() {
		if (sortedObjects.length === 0) return;
		showObjects = true;
		if (scanIndex === null) {
			scanIndex = 0;
		} else {
			scanIndex = (scanIndex + 1) % sortedObjects.length;
		}
		detailsTab = 'object';
		notifyDetails();
	}

	function handlePrevObject() {
		if (sortedObjects.length === 0) return;
		showObjects = true;
		if (scanIndex === null) {
			scanIndex = sortedObjects.length - 1;
		} else {
			scanIndex = (scanIndex - 1 + sortedObjects.length) % sortedObjects.length;
		}
		detailsTab = 'object';
		notifyDetails();
	}

	function saveSessionState() {
		if (typeof sessionStorage === 'undefined') return;
		try {
			sessionStorage.setItem(
				STORAGE_KEY,
				JSON.stringify({
					selectedModel,
					selectedCollection,
					selectedItemId,
					imageUrl,
					viewerHeight,
					pageWidth
				})
			);
		} catch {
			// Ignore storage quota errors
		}
	}

	function restoreSessionState() {
		if (typeof sessionStorage === 'undefined') return;
		try {
			const raw = sessionStorage.getItem(STORAGE_KEY);
			if (!raw) return;
			const saved = JSON.parse(raw);
			if (typeof saved.selectedModel === 'string') selectedModel = saved.selectedModel;
			if (typeof saved.selectedCollection === 'string')
				selectedCollection = saved.selectedCollection;
			if (typeof saved.selectedItemId === 'string') selectedItemId = saved.selectedItemId;
			if (typeof saved.imageUrl === 'string') imageUrl = saved.imageUrl;
			if (typeof saved.viewerHeight === 'number' && saved.viewerHeight >= 220)
				viewerHeight = saved.viewerHeight;
			if (typeof saved.pageWidth === 'number' && saved.pageWidth >= 480)
				pageWidth = saved.pageWidth;
		} catch {
			// Ignore malformed storage
		}
	}

	function startResizeHeight(event: PointerEvent) {
		event.preventDefault();
		const startY = event.clientY;
		const startH = viewerHeight;
		const onMove = (e: PointerEvent) => {
			viewerHeight = Math.max(220, Math.min(1200, Math.round(startH + (e.clientY - startY))));
		};
		const onUp = () => {
			window.removeEventListener('pointermove', onMove);
			window.removeEventListener('pointerup', onUp);
			saveSessionState();
		};
		window.addEventListener('pointermove', onMove);
		window.addEventListener('pointerup', onUp);
	}

	function startResizeWidth(event: PointerEvent) {
		event.preventDefault();
		const startX = event.clientX;
		const startW = pageContainerEl?.getBoundingClientRect().width ?? 1152;
		const maxW = typeof window !== 'undefined' ? Math.max(480, window.innerWidth - 32) : 2400;
		const onMove = (e: PointerEvent) => {
			pageWidth = Math.max(480, Math.min(maxW, Math.round(startW + (e.clientX - startX) * 2)));
		};
		const onUp = () => {
			window.removeEventListener('pointermove', onMove);
			window.removeEventListener('pointerup', onUp);
			saveSessionState();
		};
		window.addEventListener('pointermove', onMove);
		window.addEventListener('pointerup', onUp);
	}

	async function loadConfig() {
		try {
			const res = await fetch('/api/v1/image-viewer/config', { credentials: 'include' });
			if (!res.ok) {
				errorMsg = m.imgv_err_load_config();
				return;
			}
			const data = await res.json();
			visionModels = Array.isArray(data.vision_models) ? data.vision_models : [];
			if (visionModels.length > 0 && !visionModels.includes(selectedModel)) {
				selectedModel = visionModels[0];
			}
		} catch {
			errorMsg = m.imgv_err_load_config();
		}
	}

	async function loadCollections(preserveSelection = true) {
		try {
			const res = await fetch('/api/v1/image-viewer/collections', { credentials: 'include' });
			if (!res.ok) {
				collections = [];
				selectedCollection = '';
				items = [];
				selectedItemId = '';
				return;
			}
			const data = await res.json();
			collections = Array.isArray(data.collections) ? data.collections : [];
			if (
				preserveSelection &&
				selectedCollection &&
				collections.some((c) => c.name === selectedCollection)
			) {
				await loadItems(selectedCollection);
			} else if (collections.length > 0) {
				selectedCollection = collections[0].name;
				await loadItems(selectedCollection);
			} else {
				selectedCollection = '';
				items = [];
				selectedItemId = '';
			}
		} catch {
			collections = [];
			selectedCollection = '';
			items = [];
			selectedItemId = '';
		}
	}

	async function loadItems(colName: string) {
		if (!colName) {
			items = [];
			selectedItemId = '';
			return;
		}
		const res = await fetch(
			`/api/v1/image-viewer/collections/${encodeURIComponent(colName)}/items`,
			{
				credentials: 'include'
			}
		);
		if (!res.ok) {
			items = [];
			selectedItemId = '';
			return;
		}
		const data = await res.json();
		items = Array.isArray(data.items) ? data.items : [];
		if (!items.some((it) => it.id === selectedItemId)) {
			selectedItemId = items.length > 0 ? items[0].id : '';
		}
	}

	async function handleSelectCollection(name: string) {
		selectedCollection = name;
		selectedItemId = '';
		detailsTab = 'image';
		errorMsg = '';
		saveSessionState();
		await loadItems(name);
	}

	async function handleCreateCollection(event: SubmitEvent) {
		event.preventDefault();
		const name = newCollectionName.trim();
		if (!name) {
			errorMsg = m.imgv_err_collection_name();
			return;
		}
		busy = true;
		errorMsg = '';
		try {
			const res = await fetch('/api/v1/image-viewer/collections', {
				method: 'POST',
				credentials: 'include',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ name })
			});
			const data = await res.json().catch(() => ({}));
			if (!res.ok) {
				errorMsg = data.error || m.imgv_err_request({ status: String(res.status) });
				return;
			}
			newCollectionName = '';
			selectedCollection = data.collection?.name ?? name;
			saveSessionState();
			await loadCollections(true);
		} finally {
			busy = false;
		}
	}

	function startRename(name: string) {
		renamingCollection = name;
		renameValue = name;
		errorMsg = '';
	}

	async function handleRenameCollection(oldName: string) {
		const newName = renameValue.trim();
		if (!newName) {
			errorMsg = m.imgv_err_collection_name();
			return;
		}
		busy = true;
		errorMsg = '';
		try {
			const res = await fetch(`/api/v1/image-viewer/collections/${encodeURIComponent(oldName)}`, {
				method: 'PUT',
				credentials: 'include',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ new_name: newName })
			});
			const data = await res.json().catch(() => ({}));
			if (!res.ok) {
				errorMsg = data.error || m.imgv_err_request({ status: String(res.status) });
				return;
			}
			if (selectedCollection === oldName) {
				selectedCollection = data.collection?.name ?? newName;
			}
			renamingCollection = '';
			renameValue = '';
			saveSessionState();
			await loadCollections(true);
		} finally {
			busy = false;
		}
	}

	async function handleDeleteCollection(name: string) {
		if (!confirm(m.imgv_collection_delete_confirm({ name }))) return;
		busy = true;
		errorMsg = '';
		try {
			const res = await fetch(`/api/v1/image-viewer/collections/${encodeURIComponent(name)}`, {
				method: 'DELETE',
				credentials: 'include'
			});
			const data = await res.json().catch(() => ({}));
			if (!res.ok) {
				errorMsg = data.error || m.imgv_err_request({ status: String(res.status) });
				return;
			}
			if (selectedCollection === name) {
				selectedCollection = '';
				selectedItemId = '';
			}
			saveSessionState();
			await loadCollections(true);
		} finally {
			busy = false;
		}
	}

	async function handleAnalyze(event: SubmitEvent) {
		event.preventDefault();
		errorMsg = '';
		if (!selectedCollection) {
			errorMsg = m.imgv_collection_select_prompt();
			newCollectionInputEl?.focus();
			return;
		}
		if (!uploadFile && !imageUrl.trim()) {
			errorMsg = m.imgv_err_no_image_input();
			return;
		}
		analyzing = true;
		try {
			const form = new FormData();
			form.append('model', selectedModel);
			form.append('language', getLocale());
			if (uploadFile) {
				form.append('image', uploadFile);
			} else {
				form.append('image_url', imageUrl.trim());
			}
			const res = await fetch(
				`/api/v1/image-viewer/collections/${encodeURIComponent(selectedCollection)}/analyze`,
				{
					method: 'POST',
					credentials: 'include',
					body: form
				}
			);
			const data = await res.json().catch(() => ({}));
			if (!res.ok) {
				errorMsg = data.error || m.imgv_err_request({ status: String(res.status) });
				return;
			}
			uploadFile = null;
			if (fileInputEl) fileInputEl.value = '';
			imageUrl = '';
			selectedItemId = data.item?.id ?? '';
			detailsTab = 'image';
			saveSessionState();
			await loadCollections(true);
			notifyDetails();
		} finally {
			analyzing = false;
		}
	}

	async function handleDeleteItem(itemId: string) {
		if (!selectedCollection) return;
		busy = true;
		errorMsg = '';
		try {
			const res = await fetch(
				`/api/v1/image-viewer/collections/${encodeURIComponent(selectedCollection)}/items/${encodeURIComponent(itemId)}`,
				{
					method: 'DELETE',
					credentials: 'include'
				}
			);
			const data = await res.json().catch(() => ({}));
			if (!res.ok) {
				errorMsg = data.error || m.imgv_err_request({ status: String(res.status) });
				return;
			}
			if (selectedItemId === itemId) {
				selectedItemId = '';
			}
			saveSessionState();
			await loadCollections(true);
		} finally {
			busy = false;
		}
	}

	function objectColor(index: number): string {
		return BOX_COLORS[index % BOX_COLORS.length];
	}

	function maskToPoints(mask: number[] | undefined): string {
		if (!Array.isArray(mask) || mask.length < 4) return '';
		const pts: string[] = [];
		for (let i = 0; i + 1 < mask.length; i += 2) {
			pts.push(`${mask[i]},${mask[i + 1]}`);
		}
		return pts.join(' ');
	}

	function formatResultText(result: unknown): string {
		if (result && typeof result === 'object' && 'description' in result) {
			const desc = (result as { description?: unknown }).description;
			if (typeof desc === 'string' && desc.trim()) return desc;
		}
		if (result && typeof result === 'object' && 'scene' in result) {
			const scene = (result as { scene?: unknown }).scene;
			if (typeof scene === 'string' && scene.trim()) return scene;
			if (scene && typeof scene === 'object') {
				const parts = Object.entries(scene as Record<string, unknown>)
					.filter(([, v]) => typeof v === 'string' && v.trim())
					.map(([k, v]) => `${k}: ${String(v)}`);
				if (parts.length > 0) return `${m.imgv_scene_label()} — ${parts.join(' · ')}`;
			}
		}
		return '';
	}

	onMount(async () => {
		restoreSessionState();
		notifyDetails();
		await Promise.all([loadConfig(), loadCollections(true)]);
	});

	onDestroy(() => {
		onDetailsChange?.(null);
	});
</script>

{#snippet imageViewerDetails()}
	<div class="space-y-3 select-text">
		<div
			role="tablist"
			aria-label={m.imgv_details_heading()}
			class={`grid grid-cols-2 gap-1 rounded-lg p-1 ${darkMode ? 'bg-[#252A3A]' : 'bg-stone-100'}`}
		>
			<button
				type="button"
				role="tab"
				aria-selected={detailsTab === 'image'}
				onclick={() => (detailsTab = 'image')}
				class={`cursor-pointer rounded-md px-2.5 py-1.5 text-xs font-semibold transition ${
					detailsTab === 'image'
						? darkMode
							? 'bg-[#1F2333] text-slate-100 shadow-xs'
							: 'bg-white text-stone-900 shadow-xs'
						: darkMode
							? 'text-slate-400 hover:text-slate-200'
							: 'text-stone-600 hover:text-stone-900'
				}`}
			>
				{m.imgv_tab_image_details()}
			</button>
			<button
				type="button"
				role="tab"
				aria-selected={detailsTab === 'object'}
				onclick={() => (detailsTab = 'object')}
				class={`cursor-pointer rounded-md px-2.5 py-1.5 text-xs font-semibold transition ${
					detailsTab === 'object'
						? darkMode
							? 'bg-[#1F2333] text-slate-100 shadow-xs'
							: 'bg-white text-stone-900 shadow-xs'
						: darkMode
							? 'text-slate-400 hover:text-slate-200'
							: 'text-stone-600 hover:text-stone-900'
				}`}
			>
				{m.imgv_tab_object_details()}
			</button>
		</div>

		{#if detailsTab === 'image'}
			{#if !selectedItem}
				<p
					class={`rounded-lg border border-dashed px-3 py-4 text-center text-xs ${darkMode ? 'border-slate-700 text-slate-400' : 'border-stone-300 text-stone-500'}`}
				>
					{m.imgv_detail_no_image_selected()}
				</p>
			{:else}
				<div class="space-y-3">
					<div
						class={`flex h-36 w-full items-center justify-center overflow-hidden rounded-lg border p-1.5 ${darkMode ? 'border-slate-700 bg-slate-950' : 'border-stone-200 bg-stone-100'}`}
					>
						<img
							src={selectedImageSrc}
							alt={m.imgv_image_alt({ name: selectedItem.image_filename })}
							class="h-full w-full object-contain"
						/>
					</div>
					<div
						class={`rounded-xl border p-3 ${darkMode ? 'border-[#2D3348] bg-[#252A3A]' : 'border-stone-200 bg-stone-50'}`}
					>
						<NameValueVisualizer
							fields={imageDetailFields}
							labelWidth="8.5rem"
							ariaLabel={m.imgv_tab_image_details()}
						/>
					</div>
				</div>
			{/if}
		{:else if !selectedObject}
			<p
				class={`rounded-lg border border-dashed px-3 py-4 text-center text-xs ${darkMode ? 'border-slate-700 text-slate-400' : 'border-stone-300 text-stone-500'}`}
			>
				{m.imgv_detail_no_object_selected()}
			</p>
		{:else}
			{@const color = objectColor(scanIndex ?? 0)}
			<div class="space-y-3">
				<div
					class={`flex items-center gap-2 rounded-lg border px-3 py-2 ${darkMode ? 'border-[#2D3348] bg-[#252A3A]' : 'border-stone-200 bg-stone-50'}`}
				>
					<span class="h-3 w-3 shrink-0 rounded-full" style={`background: ${color};`}></span>
					<span
						class={`truncate text-sm font-semibold ${darkMode ? 'text-slate-100' : 'text-stone-900'}`}
					>
						{selectedObject.name ?? `#${(scanIndex ?? 0) + 1}`}
					</span>
				</div>
				<div
					class={`rounded-xl border p-3 ${darkMode ? 'border-[#2D3348] bg-[#252A3A]' : 'border-stone-200 bg-stone-50'}`}
				>
					<NameValueVisualizer
						fields={objectDetailFields}
						labelWidth="8.5rem"
						ariaLabel={m.imgv_tab_object_details()}
					/>
				</div>
			</div>
		{/if}
	</div>
{/snippet}

<div
	bind:this={pageContainerEl}
	class="mx-auto px-4 py-6 select-text sm:px-6 lg:px-8"
	style:max-width={pageWidth ? `${pageWidth}px` : '72rem'}
>
	{#if errorMsg}
		<div
			class="mb-4 rounded-lg border border-red-300 bg-red-50 px-4 py-2.5 text-sm text-red-800 dark:border-red-900/60 dark:bg-red-950/40 dark:text-red-200"
			role="alert"
		>
			{errorMsg}
		</div>
	{/if}

	<div class="space-y-6">
		<!-- 1. Analyze Image -->
		<section
			class="rounded-xl border border-stone-200 bg-white p-4 shadow-sm dark:border-stone-800 dark:bg-stone-900/60"
		>
			<div class="mb-3 flex flex-wrap items-center justify-between gap-3">
				<h2
					class="text-sm font-semibold tracking-wide text-stone-600 uppercase dark:text-stone-400"
				>
					{m.imgv_input_heading()}
				</h2>
				<div class="flex items-center gap-2">
					<label
						for="imgv-model-select"
						class="text-xs font-medium text-stone-700 dark:text-stone-300"
					>
						{m.imgv_model_label()}
					</label>
					<select
						id="imgv-model-select"
						bind:value={selectedModel}
						onchange={saveSessionState}
						disabled={visionModels.length === 0 || analyzing}
						class="rounded-lg border border-stone-300 bg-white px-2.5 py-1 text-xs shadow-sm focus:border-blue-500 focus:outline-none dark:border-stone-700 dark:bg-stone-900"
					>
						{#if visionModels.length === 0}
							<option value="">{m.imgv_model_none()}</option>
						{:else}
							{#each visionModels as model (model)}
								<option value={model}>{model}</option>
							{/each}
						{/if}
					</select>
				</div>
			</div>
			<form onsubmit={handleAnalyze} class="grid grid-cols-1 gap-4 sm:grid-cols-2">
				<div>
					<label
						for="imgv-file-input"
						class="mb-1 block text-xs font-medium text-stone-600 dark:text-stone-400"
					>
						{m.imgv_upload_label()}
					</label>
					<input
						id="imgv-file-input"
						bind:this={fileInputEl}
						type="file"
						accept="image/*"
						onchange={(e) => {
							const files = e.currentTarget.files;
							uploadFile = files && files.length > 0 ? files[0] : null;
						}}
						disabled={analyzing}
						class="block w-full text-sm file:mr-3 file:rounded-lg file:border-0 file:bg-stone-100 file:px-3 file:py-1.5 file:text-sm file:font-medium hover:file:bg-stone-200 dark:file:bg-stone-800 dark:file:text-stone-200"
					/>
				</div>

				<div>
					<label
						for="imgv-url-input"
						class="mb-1 block text-xs font-medium text-stone-600 dark:text-stone-400"
					>
						{m.imgv_url_label()}
					</label>
					<input
						id="imgv-url-input"
						type="url"
						bind:value={imageUrl}
						oninput={saveSessionState}
						placeholder={m.imgv_url_placeholder()}
						disabled={analyzing}
						class="w-full rounded-lg border border-stone-300 bg-white px-3 py-1.5 text-sm focus:border-blue-500 focus:outline-none dark:border-stone-700 dark:bg-stone-950"
					/>
				</div>

				<div class="flex items-center justify-end gap-3 sm:col-span-2">
					<button
						type="submit"
						disabled={analyzing}
						class="inline-flex cursor-pointer items-center rounded-lg bg-[#17181c] px-4 py-2 text-sm font-semibold text-white shadow-sm transition hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-50 dark:bg-white dark:text-[#17181c]"
					>
						{analyzing ? m.imgv_analyzing() : m.imgv_analyze_btn()}
					</button>
				</div>
			</form>
		</section>

		<!-- 2. Analysis Result -->
		<section
			class="rounded-xl border border-stone-200 bg-white p-4 shadow-sm dark:border-stone-800 dark:bg-stone-900/60"
		>
			<h2
				class="mb-3 text-sm font-semibold tracking-wide text-stone-600 uppercase dark:text-stone-400"
			>
				{m.imgv_result_heading()}
			</h2>

			{#if !selectedItem}
				<p class="py-8 text-center text-sm text-stone-500 dark:text-stone-400">
					{m.imgv_result_empty()}
				</p>
			{:else}
				<div class="space-y-4">
					<div class="flex flex-wrap items-center justify-end gap-2">
						{#if scanIndex !== null && sortedObjects.length > 0}
							<span
								class="mr-auto rounded-md bg-stone-100 px-2.5 py-1 text-xs font-medium text-stone-700 dark:bg-stone-800 dark:text-stone-300"
							>
								{m.imgv_scan_indicator({
									current: String(scanIndex + 1),
									total: String(sortedObjects.length)
								})}
							</span>
						{/if}
						<button
							type="button"
							onclick={handlePrevObject}
							disabled={sortedObjects.length === 0}
							class="inline-flex cursor-pointer items-center rounded-lg border border-stone-300 bg-white px-3 py-1.5 text-sm font-medium text-stone-800 shadow-sm transition hover:bg-stone-50 disabled:cursor-not-allowed disabled:opacity-50 dark:border-stone-700 dark:bg-stone-900 dark:text-stone-200 dark:hover:bg-stone-800"
						>
							{m.imgv_prev()}
						</button>
						<button
							type="button"
							onclick={handleNextObject}
							disabled={sortedObjects.length === 0}
							class="inline-flex cursor-pointer items-center rounded-lg border border-stone-300 bg-white px-3 py-1.5 text-sm font-medium text-stone-800 shadow-sm transition hover:bg-stone-50 disabled:cursor-not-allowed disabled:opacity-50 dark:border-stone-700 dark:bg-stone-900 dark:text-stone-200 dark:hover:bg-stone-800"
						>
							{m.imgv_next()}
						</button>
						<button
							type="button"
							onclick={toggleShowObjects}
							disabled={sortedObjects.length === 0}
							class="inline-flex cursor-pointer items-center rounded-lg border border-stone-300 bg-white px-3 py-1.5 text-sm font-medium text-stone-800 shadow-sm transition hover:bg-stone-50 disabled:cursor-not-allowed disabled:opacity-50 dark:border-stone-700 dark:bg-stone-900 dark:text-stone-200 dark:hover:bg-stone-800"
						>
							{showObjects ? m.imgv_hide_objects() : m.imgv_show_objects()}
						</button>
						<button
							type="button"
							onclick={() => (showJson = !showJson)}
							class="inline-flex cursor-pointer items-center rounded-lg border border-stone-300 bg-white px-3 py-1.5 text-sm font-medium text-stone-800 shadow-sm transition hover:bg-stone-50 dark:border-stone-700 dark:bg-stone-900 dark:text-stone-200 dark:hover:bg-stone-800"
						>
							{showJson ? m.imgv_hide_json() : m.imgv_view_json()}
						</button>
					</div>

					<div
						class="relative overflow-hidden rounded-lg border border-stone-200 bg-[#17191e] text-[#f5f5f5] dark:border-stone-800"
					>
						<div class="flex flex-wrap items-center gap-2 bg-[#282b32] px-3 py-2 text-xs">
							<button
								type="button"
								onclick={() => (zoom = Math.max(0.25, zoom / 1.25))}
								title={m.shared_pdf_viewer_zoom_out()}
								aria-label={m.shared_pdf_viewer_zoom_out()}
								class="cursor-pointer rounded border border-[#626875] bg-[#393d47] px-2.5 py-1 hover:bg-[#505663]"
							>
								−
							</button>
							<span class="min-w-[3.2em] text-center" aria-live="polite"
								>{Math.round(zoom * 100)}%</span
							>
							<button
								type="button"
								onclick={() => (zoom = Math.min(8, zoom * 1.25))}
								title={m.shared_pdf_viewer_zoom_in()}
								aria-label={m.shared_pdf_viewer_zoom_in()}
								class="cursor-pointer rounded border border-[#626875] bg-[#393d47] px-2.5 py-1 hover:bg-[#505663]"
							>
								+
							</button>
							<button
								type="button"
								onclick={() => {
									zoom = 1;
									rotation = 0;
								}}
								class="cursor-pointer rounded border border-[#626875] bg-[#393d47] px-2.5 py-1 hover:bg-[#505663]"
							>
								{m.imgv_zoom_reset()}
							</button>
							<button
								type="button"
								onclick={() => (rotation = (rotation + 270) % 360)}
								class="cursor-pointer rounded border border-[#626875] bg-[#393d47] px-2.5 py-1 hover:bg-[#505663]"
							>
								{m.markdown_files_rotate_left()}
							</button>
							<button
								type="button"
								onclick={() => (rotation = (rotation + 90) % 360)}
								class="cursor-pointer rounded border border-[#626875] bg-[#393d47] px-2.5 py-1 hover:bg-[#505663]"
							>
								{m.markdown_files_rotate_right()}
							</button>
						</div>

						<div
							class="overflow-auto"
							style:height={`${viewerHeight}px`}
							bind:clientWidth={viewportWidth}
							bind:clientHeight={viewportHeight}
						>
							<div
								class="box-border flex h-max min-h-full w-max min-w-full items-center justify-center p-4"
							>
								<div
									class="relative flex-none"
									style:width={`${frameWidth * scale}px`}
									style:height={`${frameHeight * scale}px`}
								>
									<div
										class="absolute top-1/2 left-1/2"
										style:width={`${imgWidth * scale}px`}
										style:height={`${imgHeight * scale}px`}
										style:transform={`translate(-50%, -50%) rotate(${rotation}deg)`}
									>
										<img
											src={selectedImageSrc}
											alt={m.imgv_image_alt({ name: selectedItem.image_filename })}
											class="block h-full w-full max-w-none"
											onload={(event) => {
												imgWidth = event.currentTarget.naturalWidth;
												imgHeight = event.currentTarget.naturalHeight;
											}}
										/>
										{#if showObjects && visibleObjects.length > 0}
											<svg
												viewBox="0 0 1000 1000"
												preserveAspectRatio="none"
												class="pointer-events-none absolute inset-0 h-full w-full"
											>
												{#each visibleObjects as obj, idx (idx)}
													{@const colorIdx = scanIndex !== null ? scanIndex : idx}
													{@const color = objectColor(colorIdx)}
													{@const pts = maskToPoints(obj.mask)}
													{#if pts}
														<polygon
															points={pts}
															fill={color}
															fill-opacity="0.16"
															stroke={color}
															stroke-width="2"
															vector-effect="non-scaling-stroke"
														/>
													{/if}
													{#if Array.isArray(obj.bbox) && obj.bbox.length === 4}
														<rect
															x={obj.bbox[0]}
															y={obj.bbox[1]}
															width={Math.max(1, obj.bbox[2] - obj.bbox[0])}
															height={Math.max(1, obj.bbox[3] - obj.bbox[1])}
															fill="none"
															stroke={color}
															stroke-width="2"
															vector-effect="non-scaling-stroke"
														/>
													{/if}
												{/each}
											</svg>
											{#each visibleObjects as obj, idx (idx)}
												{#if Array.isArray(obj.bbox) && obj.bbox.length === 4}
													{@const colorIdx = scanIndex !== null ? scanIndex : idx}
													{@const color = objectColor(colorIdx)}
													{@const leftPct = Math.max(0, Math.min(95, obj.bbox[0] / 10))}
													{@const topPct = Math.max(0, Math.min(95, obj.bbox[1] / 10))}
													<div
														class="pointer-events-none absolute z-10 flex items-center gap-1.5 px-1.5 py-0.5 font-mono text-xs leading-tight whitespace-nowrap text-white shadow"
														style={`left: ${leftPct}%; top: ${topPct}%; transform: translateY(${obj.bbox[1] > 70 ? 'calc(-100% - 3px)' : '2px'}); background: rgba(23, 24, 28, 0.88); border: 1.5px solid ${color};`}
													>
														<span>{obj.name ?? ''}</span>
														{#if typeof obj.score === 'number'}
															<span
																style={`color: ${color}; border-left: 1px solid ${color}; padding-left: 5px;`}
															>
																{Math.round(obj.score * 100)}%
															</span>
														{/if}
													</div>
												{/if}
											{/each}
										{/if}
									</div>
								</div>
							</div>
						</div>

						<div
							role="separator"
							aria-orientation="vertical"
							aria-label={m.imgv_resize_width()}
							title={m.imgv_resize_width()}
							onpointerdown={startResizeWidth}
							class="absolute top-0 right-0 bottom-2 z-20 w-2 cursor-ew-resize transition-colors select-none hover:bg-blue-400/40"
						></div>
						<div
							role="separator"
							aria-orientation="horizontal"
							aria-label={m.imgv_resize_height()}
							title={m.imgv_resize_height()}
							onpointerdown={startResizeHeight}
							class="h-2 w-full cursor-ns-resize bg-[#282b32] transition-colors select-none hover:bg-blue-400/50"
						></div>
					</div>

					{#if formatResultText(selectedItem.result)}
						<div
							class="rounded-lg border border-stone-200 bg-stone-50 p-3 text-sm whitespace-pre-wrap dark:border-stone-800 dark:bg-stone-950"
						>
							{formatResultText(selectedItem.result)}
						</div>
					{/if}

					{#if sortedObjects.length > 0}
						<div
							class="rounded-lg border border-stone-200 bg-stone-50 p-3 dark:border-stone-800 dark:bg-stone-950"
						>
							<h3
								class="mb-2 text-xs font-semibold tracking-wide text-stone-600 uppercase dark:text-stone-400"
							>
								{m.imgv_recognized_objects_heading({ count: String(sortedObjects.length) })}
							</h3>
							<ul
								class="grid max-h-64 grid-cols-1 gap-1.5 overflow-y-auto sm:grid-cols-2 lg:grid-cols-3"
							>
								{#each sortedObjects as obj, idx (idx)}
									{@const color = objectColor(idx)}
									{@const isActive = showObjects && scanIndex === idx}
									{@const meta = formatObjectMeta(obj)}
									<li>
										<button
											type="button"
											onclick={() => selectScannedObject(idx)}
											aria-current={isActive ? 'true' : undefined}
											class={`flex w-full cursor-pointer items-center justify-between gap-2 rounded-lg border px-3 py-2 text-left text-sm transition ${
												isActive
													? 'border-2 border-[#17181c] bg-white font-medium shadow-sm dark:border-white dark:bg-stone-800'
													: 'border-stone-200 bg-white/70 hover:bg-white dark:border-stone-800 dark:bg-stone-900/60 dark:hover:bg-stone-900'
											}`}
										>
											<div class="flex min-w-0 items-center gap-2">
												<span
													class="h-2.5 w-2.5 shrink-0 rounded-full"
													style={`background: ${color};`}
												></span>
												<div class="min-w-0">
													<div class="truncate text-stone-900 dark:text-stone-100">
														{obj.name ?? `#${idx + 1}`}
													</div>
													{#if meta}
														<div class="truncate text-xs text-stone-500 dark:text-stone-400">
															{meta}
														</div>
													{/if}
												</div>
											</div>
											{#if typeof obj.score === 'number'}
												<span class="shrink-0 font-mono text-xs text-stone-600 dark:text-stone-400">
													{Math.round(obj.score * 100)}%
												</span>
											{/if}
										</button>
									</li>
								{/each}
							</ul>
						</div>
					{/if}

					{#if showJson}
						<div
							class="rounded-lg border border-stone-200 bg-stone-50 p-3 dark:border-stone-800 dark:bg-stone-950"
						>
							<pre class="max-h-96 overflow-auto text-xs">{JSON.stringify(
									selectedItem.result,
									null,
									2
								)}</pre>
						</div>
					{/if}
				</div>
			{/if}
		</section>

		<!-- 3. Collections -->
		<section
			class="rounded-xl border border-stone-200 bg-white p-4 shadow-sm dark:border-stone-800 dark:bg-stone-900/60"
		>
			<h2
				class="mb-3 text-sm font-semibold tracking-wide text-stone-600 uppercase dark:text-stone-400"
			>
				{m.imgv_collections_heading()}
			</h2>

			<form onsubmit={handleCreateCollection} class="mb-3 flex flex-wrap gap-2">
				<input
					type="text"
					bind:this={newCollectionInputEl}
					bind:value={newCollectionName}
					placeholder={m.imgv_collection_new_placeholder()}
					aria-label={m.imgv_collection_new_placeholder()}
					disabled={busy}
					class="min-w-0 flex-1 rounded-lg border border-stone-300 bg-white px-3 py-1.5 text-sm focus:border-blue-500 focus:outline-none dark:border-stone-700 dark:bg-stone-950"
				/>
				<button
					type="submit"
					disabled={busy}
					class="inline-flex shrink-0 cursor-pointer items-center rounded-lg bg-[#17181c] px-3.5 py-1.5 text-sm font-semibold text-white shadow-sm transition hover:opacity-90 disabled:opacity-50 dark:bg-white dark:text-[#17181c]"
				>
					{m.imgv_collection_create()}
				</button>
			</form>

			{#if collections.length === 0}
				<p
					class="rounded-lg border border-dashed border-stone-300 px-3 py-4 text-center text-sm text-stone-600 dark:border-stone-700 dark:text-stone-400"
				>
					{m.imgv_collections_empty()}
				</p>
			{:else}
				<ul class="space-y-1.5">
					{#each collections as col (col.name)}
						<li
							class={`rounded-lg border px-3 py-2 text-sm transition ${
								selectedCollection === col.name
									? 'border-2 border-[#17181c] bg-stone-100 font-medium dark:border-white dark:bg-stone-800'
									: 'border-stone-200 hover:bg-stone-50 dark:border-stone-800 dark:hover:bg-stone-800/50'
							}`}
						>
							{#if renamingCollection === col.name}
								<div class="flex items-center gap-1.5">
									<input
										type="text"
										bind:value={renameValue}
										placeholder={m.imgv_collection_rename_placeholder()}
										aria-label={m.imgv_collection_rename_placeholder()}
										class="min-w-0 flex-1 rounded border border-stone-300 bg-white px-2 py-1 text-xs dark:border-stone-700 dark:bg-stone-950"
									/>
									<button
										type="button"
										onclick={() => handleRenameCollection(col.name)}
										disabled={busy}
										class="rounded bg-[#17181c] px-2.5 py-1 text-xs font-medium text-white dark:bg-white dark:text-[#17181c]"
									>
										{m.imgv_collection_save()}
									</button>
									<button
										type="button"
										onclick={() => (renamingCollection = '')}
										class="rounded border border-stone-300 px-2 py-1 text-xs dark:border-stone-700"
									>
										{m.imgv_collection_cancel()}
									</button>
								</div>
							{:else}
								<div class="flex items-center justify-between gap-2">
									<button
										type="button"
										onclick={() => handleSelectCollection(col.name)}
										aria-current={selectedCollection === col.name ? 'true' : undefined}
										class="min-w-0 flex-1 cursor-pointer truncate text-left font-medium"
									>
										{col.name}
									</button>
									<span class="shrink-0 text-xs text-stone-500 dark:text-stone-400">
										{m.imgv_item_count({ count: String(col.item_count) })}
									</span>
								</div>
								<div class="mt-1.5 flex gap-3 text-xs">
									<button
										type="button"
										onclick={() => startRename(col.name)}
										class="cursor-pointer text-stone-600 hover:underline dark:text-stone-400"
									>
										{m.imgv_collection_rename()}
									</button>
									<button
										type="button"
										onclick={() => handleDeleteCollection(col.name)}
										class="cursor-pointer text-red-600 hover:underline dark:text-red-400"
									>
										{m.imgv_collection_delete()}
									</button>
								</div>
							{/if}
						</li>
					{/each}
				</ul>
			{/if}
		</section>

		<!-- 4. Saved Items -->
		<section
			class="rounded-xl border border-stone-200 bg-white p-4 shadow-sm dark:border-stone-800 dark:bg-stone-900/60"
		>
			<h2
				class="mb-3 text-sm font-semibold tracking-wide text-stone-600 uppercase dark:text-stone-400"
			>
				{m.imgv_items_heading()}
			</h2>
			{#if !selectedCollection}
				<p class="text-sm text-stone-500 dark:text-stone-400">
					{m.imgv_collection_select_prompt()}
				</p>
			{:else if items.length === 0}
				<p class="text-sm text-stone-500 dark:text-stone-400">{m.imgv_items_empty()}</p>
			{:else}
				<ul
					class="grid max-h-128 grid-cols-[repeat(auto-fill,minmax(180px,1fr))] gap-3 overflow-y-auto p-0.5"
				>
					{#each items as item (item.id)}
						<li
							class={`relative flex flex-col overflow-hidden rounded-lg border text-sm transition ${
								selectedItemId === item.id
									? 'border-2 border-[#17181c] bg-stone-100 shadow-sm dark:border-white dark:bg-stone-800'
									: 'border-stone-200 bg-white hover:border-stone-300 hover:bg-stone-50 dark:border-stone-800 dark:bg-stone-900/40 dark:hover:bg-stone-800/50'
							}`}
						>
							<button
								type="button"
								onclick={() => selectSavedItem(item.id)}
								aria-current={selectedItemId === item.id ? 'true' : undefined}
								class="flex min-w-0 flex-1 cursor-pointer flex-col text-left"
							>
								<div
									class="flex h-32 w-full items-center justify-center overflow-hidden bg-stone-100 p-1.5 dark:bg-stone-950"
								>
									<img
										src={itemImageSrc(selectedCollection, item.id)}
										alt={m.imgv_image_alt({ name: item.image_filename })}
										loading="lazy"
										class="h-full w-full object-contain"
									/>
								</div>
								<div class="min-w-0 space-y-0.5 p-2.5">
									<div class="truncate font-medium text-stone-900 dark:text-stone-100">
										{item.image_filename}
									</div>
									<div class="truncate text-xs text-stone-500 dark:text-stone-400">
										{item.model} · {item.created_at}
									</div>
								</div>
							</button>
							<button
								type="button"
								onclick={() => handleDeleteItem(item.id)}
								aria-label={m.imgv_item_delete()}
								title={m.imgv_item_delete()}
								class="absolute top-1.5 right-1.5 cursor-pointer rounded bg-white/85 px-1.5 py-0.5 text-xs leading-none text-red-600 shadow-sm backdrop-blur-xs hover:bg-red-50 dark:bg-stone-900/85 dark:text-red-400 dark:hover:bg-red-950/80"
							>
								×
							</button>
						</li>
					{/each}
				</ul>
			{/if}
		</section>
	</div>
</div>
