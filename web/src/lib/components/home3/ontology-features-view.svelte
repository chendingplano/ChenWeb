<script lang="ts">
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import { ontologyFeaturesState } from '$lib/stores/ontologyFeaturesState.svelte';
	import {
		listFeatures,
		getFeature,
		createFeature,
		updateFeature,
		deleteFeature,
		addFeatureDocument,
		deleteFeatureDocument,
		addFeatureModule,
		deleteFeatureModule,
		addFeatureRelation,
		deleteFeatureRelation,
		listFeatureStatuses,
		createFeatureStatus,
		deleteFeatureStatus,
		listFeatureTypes,
		createFeatureType,
		deleteFeatureType,
		createFeatureSubtype,
		deleteFeatureSubtype,
		type OntologyFeature,
		type OntologyFeatureDetail,
		type FeatureStatusOption,
		type FeatureTypeOption,
		type FeatureReferenceLink
	} from '$lib/services/ontologyFeaturesService';

	interface Props {
		darkMode?: boolean;
	}
	let { darkMode = false }: Props = $props();

	const PAGE_SIZES = [20, 50, 100, 200, 500, 1000] as const;

	let features = $state<OntologyFeature[]>([]);
	let total = $state(0);
	let loading = $state(false);
	let errorMsg = $state('');
	let statusBanner = $state('');

	let totalPages = $derived(Math.max(1, Math.ceil(total / ontologyFeaturesState.pageSize)));
	let pageStart = $derived(
		total === 0 ? 0 : (ontologyFeaturesState.page - 1) * ontologyFeaturesState.pageSize + 1
	);
	let pageEnd = $derived(
		Math.min(
			total,
			(ontologyFeaturesState.page - 1) * ontologyFeaturesState.pageSize + features.length
		)
	);

	let statuses = $state<FeatureStatusOption[]>([]);
	let types = $state<FeatureTypeOption[]>([]);
	let canManageVocab = $state(false);

	let detail = $state<OntologyFeatureDetail | null>(null);
	let loadingDetail = $state(false);
	let saving = $state(false);

	// Editable draft for the selected feature
	let editName = $state('');
	let editSummary = $state('');
	let editDescription = $state('');
	let editStatus = $state('proposal');
	let editStatusReason = $state('');
	let editType = $state('general');
	let editSubtype = $state('');
	let editPriority = $state('');
	let editKeywords = $state('');
	let editTargetApps = $state('');
	let editSourceType = $state('');
	let editSourceDetail = $state('');
	let editSourceRef = $state('');

	// Sub-resource add forms
	let newDocKind = $state('agent_doc');
	let newDocRef = $state('');
	let newDocRole = $state('rqmt');
	let newModId = $state('');
	let newModRole = $state('uses');
	let newLinkUrl = $state('');
	let newLinkTitle = $state('');
	let newLinkType = $state('reference');
	let newRelTarget = $state('');
	let newRelType = $state('depends_on');

	// Movable dialogs
	let createDialogEl = $state<HTMLDialogElement | null>(null);
	let createAnchor = $state<DOMRect | undefined>(undefined);
	let createOpen = $state(false);
	let creating = $state(false);
	let createName = $state('');
	let createSummary = $state('');
	let createType = $state('general');
	let createStatus = $state('proposal');
	let createKeywords = $state('');
	let createSourceType = $state('');
	let createSourceDetail = $state('');

	let vocabDialogEl = $state<HTMLDialogElement | null>(null);
	let vocabAnchor = $state<DOMRect | undefined>(undefined);
	let vocabOpen = $state(false);
	let vocabTab = $state<'statuses' | 'types'>('statuses');
	let vStatusCode = $state('');
	let vStatusLabel = $state('');
	let vStatusPhase = $state('ideation');
	let vStatusColor = $state('#6366f1');
	let vTypeCode = $state('');
	let vTypeLabel = $state('');
	let vSubTypeParent = $state('general');
	let vSubCode = $state('');
	let vSubLabel = $state('');

	const statusMap = $derived(new Map(statuses.map((s) => [s.code, s])));
	const typeMap = $derived(new Map(types.map((t) => [t.code, t])));
	const editSubtypes = $derived(typeMap.get(editType)?.subtypes ?? []);

	const sourceTypeOptions = $derived([
		{ value: '', label: m.oft_none() },
		{ value: 'user_request', label: m.oft_src_user_request() },
		{ value: 'internal_research', label: m.oft_src_internal_research() },
		{ value: 'customer_feedback', label: m.oft_src_customer_feedback() },
		{ value: 'competitor_analysis', label: m.oft_src_competitor_analysis() },
		{ value: 'bug_report', label: m.oft_src_bug_report() },
		{ value: 'agent_suggestion', label: m.oft_src_agent_suggestion() },
		{ value: 'external_article', label: m.oft_src_external_article() },
		{ value: 'other', label: m.oft_src_other() }
	]);

	function statusLabel(code: string): string {
		return statusMap.get(code)?.label || code;
	}

	function statusColor(code: string): string {
		return statusMap.get(code)?.color || '#64748b';
	}

	function typeLabel(code: string): string {
		return typeMap.get(code)?.label || code;
	}

	function parseCsv(raw: string): string[] {
		return raw
			.split(',')
			.map((s) => s.trim())
			.filter(Boolean);
	}

	function syncEditFields(d: OntologyFeatureDetail) {
		editName = d.name;
		editSummary = d.summary;
		editDescription = d.description;
		editStatus = d.status;
		editStatusReason = d.status_reason;
		editType = d.feature_type;
		editSubtype = d.feature_subtype;
		editPriority = d.priority;
		editKeywords = (d.keywords ?? []).join(', ');
		editTargetApps = (d.target_apps ?? []).join(', ');
		editSourceType = d.source_type;
		editSourceDetail = d.source_detail;
		editSourceRef = d.source_ref;
	}

	async function loadVocabularies() {
		const [stRes, tyRes] = await Promise.all([listFeatureStatuses(), listFeatureTypes()]);
		statuses = stRes.items ?? [];
		types = tyRes.items ?? [];
		canManageVocab = Boolean(stRes.can_manage || tyRes.can_manage);
		if (types.length > 0 && !types.some((t) => t.code === vSubTypeParent)) {
			vSubTypeParent = types[0].code;
		}
	}

	function formatFeatureTime(value?: string): string {
		if (!value) return '—';
		const d = new Date(value);
		return Number.isNaN(d.getTime()) ? value : d.toLocaleString();
	}

	async function loadFeatures() {
		loading = true;
		errorMsg = '';
		try {
			const pageSize = ontologyFeaturesState.pageSize;
			const res = await listFeatures({
				search: ontologyFeaturesState.search,
				status: ontologyFeaturesState.statusFilter,
				feature_type: ontologyFeaturesState.typeFilter,
				include_abandoned: ontologyFeaturesState.includeAbandoned,
				limit: pageSize,
				offset: (ontologyFeaturesState.page - 1) * pageSize
			});
			features = res.items ?? [];
			total = res.total ?? features.length;
			const maxPage = Math.max(1, Math.ceil(total / pageSize));
			if (ontologyFeaturesState.page > maxPage) {
				ontologyFeaturesState.page = maxPage;
				const retryRes = await listFeatures({
					search: ontologyFeaturesState.search,
					status: ontologyFeaturesState.statusFilter,
					feature_type: ontologyFeaturesState.typeFilter,
					include_abandoned: ontologyFeaturesState.includeAbandoned,
					limit: pageSize,
					offset: (ontologyFeaturesState.page - 1) * pageSize
				});
				features = retryRes.items ?? [];
				total = retryRes.total ?? features.length;
			}
			if (ontologyFeaturesState.selectedFeatureId) {
				await loadDetail(ontologyFeaturesState.selectedFeatureId);
			}
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			loading = false;
		}
	}

	function applyFiltersAndLoad() {
		ontologyFeaturesState.page = 1;
		loadFeatures();
	}

	function goToPage(nextPage: number) {
		const clamped = Math.max(1, Math.min(totalPages, nextPage));
		if (clamped === ontologyFeaturesState.page) return;
		ontologyFeaturesState.page = clamped;
		loadFeatures();
	}

	function handlePageSizeChange(event: Event) {
		const val = Number((event.currentTarget as HTMLSelectElement).value);
		if (!Number.isFinite(val) || val <= 0) return;
		ontologyFeaturesState.pageSize = val;
		ontologyFeaturesState.page = 1;
		loadFeatures();
	}

	async function loadDetail(featureId: string) {
		ontologyFeaturesState.selectedFeatureId = featureId;
		loadingDetail = true;
		errorMsg = '';
		try {
			const d = await getFeature(featureId);
			detail = d;
			syncEditFields(d);
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			loadingDetail = false;
		}
	}

	async function handleSaveOverview() {
		if (!detail) return;
		saving = true;
		errorMsg = '';
		statusBanner = '';
		try {
			await updateFeature(detail.feature_id, {
				name: editName,
				summary: editSummary,
				description: editDescription,
				status: editStatus,
				status_reason: editStatusReason,
				feature_type: editType,
				feature_subtype: editSubtype,
				priority: editPriority,
				keywords: parseCsv(editKeywords),
				target_apps: parseCsv(editTargetApps),
				source_type: editSourceType,
				source_detail: editSourceDetail,
				source_ref: editSourceRef
			});
			statusBanner = m.oft_saved();
			await loadFeatures();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			saving = false;
		}
	}

	async function handleDeleteCurrent() {
		if (!detail) return;
		if (!confirm(m.oft_confirm_delete_feature({ id: detail.feature_id }))) return;
		errorMsg = '';
		try {
			await deleteFeature(detail.feature_id);
			detail = null;
			ontologyFeaturesState.selectedFeatureId = null;
			await loadFeatures();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleAddDoc() {
		if (!detail || !newDocRef.trim()) return;
		errorMsg = '';
		try {
			await addFeatureDocument(detail.feature_id, {
				doc_kind: newDocKind,
				doc_ref: newDocRef.trim(),
				doc_role: newDocRole
			});
			newDocRef = '';
			await loadDetail(detail.feature_id);
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleRemoveDoc(linkId: number) {
		if (!detail) return;
		try {
			await deleteFeatureDocument(detail.feature_id, linkId);
			await loadDetail(detail.feature_id);
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleAddModule() {
		if (!detail || !newModId.trim()) return;
		errorMsg = '';
		try {
			await addFeatureModule(detail.feature_id, {
				module_id: newModId.trim(),
				relation_role: newModRole
			});
			newModId = '';
			await loadDetail(detail.feature_id);
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleRemoveModule(linkId: number) {
		if (!detail) return;
		try {
			await deleteFeatureModule(detail.feature_id, linkId);
			await loadDetail(detail.feature_id);
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleAddLink() {
		if (!detail || !newLinkUrl.trim()) return;
		errorMsg = '';
		const nextLinks: FeatureReferenceLink[] = [
			...(detail.links ?? []),
			{ url: newLinkUrl.trim(), title: newLinkTitle.trim(), link_type: newLinkType }
		];
		try {
			await updateFeature(detail.feature_id, { links: nextLinks });
			newLinkUrl = '';
			newLinkTitle = '';
			await loadDetail(detail.feature_id);
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleRemoveLink(urlToRemove: string) {
		if (!detail) return;
		const nextLinks = (detail.links ?? []).filter((l) => l.url !== urlToRemove);
		try {
			await updateFeature(detail.feature_id, { links: nextLinks });
			await loadDetail(detail.feature_id);
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleAddRelation() {
		if (!detail || !newRelTarget.trim()) return;
		errorMsg = '';
		try {
			await addFeatureRelation(detail.feature_id, {
				target_feature_id: newRelTarget.trim(),
				relation_type: newRelType
			});
			newRelTarget = '';
			await loadDetail(detail.feature_id);
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleRemoveRelation(relId: number) {
		if (!detail) return;
		try {
			await deleteFeatureRelation(detail.feature_id, relId);
			await loadDetail(detail.feature_id);
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	function openCreateDialog(ev: MouseEvent) {
		createAnchor = (ev.currentTarget as HTMLElement).getBoundingClientRect();
		createOpen = true;
		requestAnimationFrame(() => createDialogEl?.show());
	}

	function closeCreateDialog() {
		createDialogEl?.close();
		createOpen = false;
	}

	async function handleCreateFeature() {
		if (!createName.trim()) return;
		creating = true;
		errorMsg = '';
		try {
			const created = await createFeature({
				name: createName.trim(),
				summary: createSummary.trim(),
				feature_type: createType,
				status: createStatus,
				keywords: parseCsv(createKeywords),
				source_type: createSourceType,
				source_detail: createSourceDetail.trim()
			});
			createName = '';
			createSummary = '';
			createKeywords = '';
			createSourceDetail = '';
			closeCreateDialog();
			ontologyFeaturesState.selectedFeatureId = created.feature_id;
			await loadFeatures();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			creating = false;
		}
	}

	function openVocabDialog(ev: MouseEvent) {
		vocabAnchor = (ev.currentTarget as HTMLElement).getBoundingClientRect();
		vocabOpen = true;
		requestAnimationFrame(() => vocabDialogEl?.show());
	}

	function closeVocabDialog() {
		vocabDialogEl?.close();
		vocabOpen = false;
	}

	async function handleAddStatus() {
		if (!vStatusCode.trim() || !vStatusLabel.trim()) return;
		errorMsg = '';
		try {
			await createFeatureStatus({
				code: vStatusCode.trim(),
				label: vStatusLabel.trim(),
				phase_group: vStatusPhase,
				color: vStatusColor
			});
			vStatusCode = '';
			vStatusLabel = '';
			await loadVocabularies();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleDeleteStatus(code: string) {
		errorMsg = '';
		try {
			await deleteFeatureStatus(code);
			await loadVocabularies();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleAddType() {
		if (!vTypeCode.trim() || !vTypeLabel.trim()) return;
		errorMsg = '';
		try {
			await createFeatureType({ code: vTypeCode.trim(), label: vTypeLabel.trim() });
			vTypeCode = '';
			vTypeLabel = '';
			await loadVocabularies();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleDeleteType(code: string) {
		errorMsg = '';
		try {
			await deleteFeatureType(code);
			await loadVocabularies();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleAddSubtype() {
		if (!vSubTypeParent || !vSubCode.trim() || !vSubLabel.trim()) return;
		errorMsg = '';
		try {
			await createFeatureSubtype(vSubTypeParent, {
				code: vSubCode.trim(),
				label: vSubLabel.trim()
			});
			vSubCode = '';
			vSubLabel = '';
			await loadVocabularies();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleDeleteSubtype(typeCode: string, subcode: string) {
		errorMsg = '';
		try {
			await deleteFeatureSubtype(typeCode, subcode);
			await loadVocabularies();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	onMount(async () => {
		await loadVocabularies();
		await loadFeatures();
	});

	const surfaceCls = $derived(
		darkMode
			? 'bg-slate-900 text-slate-100 border-slate-700'
			: 'bg-white text-slate-900 border-slate-200'
	);
	const mutedCls = $derived(darkMode ? 'text-slate-400' : 'text-slate-500');
	const inputCls = $derived(
		darkMode
			? 'bg-slate-800 border-slate-700 text-slate-100 rounded px-2.5 py-1.5 text-sm border focus:outline-none focus:ring-1 focus:ring-blue-500'
			: 'bg-white border-slate-300 text-slate-900 rounded px-2.5 py-1.5 text-sm border focus:outline-none focus:ring-1 focus:ring-blue-500'
	);

	// Split-pane slider between catalog and detail drawer
	const MIN_DETAIL_WIDTH = 300;
	const MIN_CATALOG_WIDTH = 200;
	let splitContainerEl = $state<HTMLDivElement | null>(null);
	let resizingDetail = $state(false);

	function maxDetailWidth(): number {
		if (!splitContainerEl) return 2000;
		return Math.max(MIN_DETAIL_WIDTH, splitContainerEl.clientWidth - MIN_CATALOG_WIDTH);
	}

	function clampDetailWidth(width: number): number {
		return Math.round(Math.max(MIN_DETAIL_WIDTH, Math.min(maxDetailWidth(), width)));
	}

	function startDetailResize(ev: PointerEvent) {
		ev.preventDefault();
		const target = ev.currentTarget as HTMLElement;
		target.setPointerCapture?.(ev.pointerId);
		const startX = ev.clientX;
		const startWidth = ontologyFeaturesState.detailWidth;
		resizingDetail = true;
		document.body.style.cursor = 'col-resize';

		function onPointerMove(moveEv: PointerEvent) {
			const delta = startX - moveEv.clientX;
			ontologyFeaturesState.detailWidth = clampDetailWidth(startWidth + delta);
		}

		function onPointerUp() {
			resizingDetail = false;
			document.body.style.cursor = '';
			window.removeEventListener('pointermove', onPointerMove);
			window.removeEventListener('pointerup', onPointerUp);
			window.removeEventListener('pointercancel', onPointerUp);
		}

		window.addEventListener('pointermove', onPointerMove);
		window.addEventListener('pointerup', onPointerUp);
		window.addEventListener('pointercancel', onPointerUp);
	}

	function onDetailResizerKeydown(ev: KeyboardEvent) {
		const step = ev.shiftKey ? 40 : 16;
		if (ev.key === 'ArrowLeft') {
			ev.preventDefault();
			ontologyFeaturesState.detailWidth = clampDetailWidth(
				ontologyFeaturesState.detailWidth + step
			);
		} else if (ev.key === 'ArrowRight') {
			ev.preventDefault();
			ontologyFeaturesState.detailWidth = clampDetailWidth(
				ontologyFeaturesState.detailWidth - step
			);
		} else if (ev.key === 'Home') {
			ev.preventDefault();
			ontologyFeaturesState.detailWidth = maxDetailWidth();
		} else if (ev.key === 'End') {
			ev.preventDefault();
			ontologyFeaturesState.detailWidth = MIN_DETAIL_WIDTH;
		}
	}
</script>

<div
	class="flex h-full w-full flex-col overflow-hidden select-text {darkMode
		? 'bg-slate-950 text-slate-100'
		: 'bg-slate-50 text-slate-900'}"
>
	<!-- Header -->
	<div class="flex flex-wrap items-center justify-between gap-3 border-b px-4 py-3 {surfaceCls}">
		<div>
			<h1 class="text-lg font-semibold">{m.oft_title()}</h1>
			<p class="text-xs {mutedCls}">{m.oft_subtitle()} · {m.oft_count_label({ count: total })}</p>
		</div>
		<div class="flex items-center gap-2">
			<button
				type="button"
				class="rounded bg-blue-600 px-3 py-1.5 text-sm text-white hover:bg-blue-700"
				onclick={openCreateDialog}
			>
				+ {m.oft_new_feature()}
			</button>
			<button
				type="button"
				class="rounded border px-3 py-1.5 text-sm {darkMode
					? 'border-slate-700 hover:bg-slate-800'
					: 'border-slate-300 hover:bg-slate-100'}"
				onclick={openVocabDialog}
			>
				{m.oft_manage_vocab()}
			</button>
			<button
				type="button"
				class="rounded border px-3 py-1.5 text-sm {darkMode
					? 'border-slate-700 hover:bg-slate-800'
					: 'border-slate-300 hover:bg-slate-100'}"
				onclick={() => loadFeatures()}
			>
				{m.oft_refresh()}
			</button>
		</div>
	</div>

	<!-- Filters -->
	<div class="flex flex-wrap items-center gap-2 border-b px-4 py-2 {surfaceCls}">
		<input
			type="search"
			class="{inputCls} w-64"
			placeholder={m.oft_search_placeholder()}
			bind:value={ontologyFeaturesState.search}
			onkeydown={(e) => e.key === 'Enter' && applyFiltersAndLoad()}
		/>
		<select
			class={inputCls}
			bind:value={ontologyFeaturesState.statusFilter}
			onchange={() => applyFiltersAndLoad()}
		>
			<option value="">{m.oft_all_statuses()}</option>
			{#each statuses as st}
				<option value={st.code}>{st.label}</option>
			{/each}
		</select>
		<select
			class={inputCls}
			bind:value={ontologyFeaturesState.typeFilter}
			onchange={() => applyFiltersAndLoad()}
		>
			<option value="">{m.oft_all_types()}</option>
			{#each types as ty}
				<option value={ty.code}>{ty.label}</option>
			{/each}
		</select>
		<label class="flex cursor-pointer items-center gap-1.5 text-xs">
			<input
				type="checkbox"
				bind:checked={ontologyFeaturesState.includeAbandoned}
				onchange={() => applyFiltersAndLoad()}
			/>
			<span>{m.oft_include_abandoned()}</span>
		</label>
		<div class="ml-auto flex items-center gap-1">
			<button
				type="button"
				class="rounded border px-2.5 py-1 text-xs {ontologyFeaturesState.viewMode === 'table'
					? 'border-blue-600 bg-blue-600 text-white'
					: darkMode
						? 'border-slate-700'
						: 'border-slate-300'}"
				onclick={() => (ontologyFeaturesState.viewMode = 'table')}
			>
				{m.oft_view_table()}
			</button>
			<button
				type="button"
				class="rounded border px-2.5 py-1 text-xs {ontologyFeaturesState.viewMode === 'board'
					? 'border-blue-600 bg-blue-600 text-white'
					: darkMode
						? 'border-slate-700'
						: 'border-slate-300'}"
				onclick={() => (ontologyFeaturesState.viewMode = 'board')}
			>
				{m.oft_view_board()}
			</button>
		</div>
	</div>

	{#if errorMsg}
		<div
			class="border-b border-red-500/30 bg-red-600/15 px-4 py-2 text-xs text-red-600 dark:text-red-400"
		>
			{errorMsg}
		</div>
	{/if}

	<!-- Main Split Content -->
	<div bind:this={splitContainerEl} class="flex min-h-0 flex-1 overflow-hidden">
		<!-- Left: Catalog (Table or Board) + Paging -->
		<div class="flex min-w-50 flex-1 flex-col overflow-hidden">
			<div class="min-h-0 flex-1 overflow-auto p-3">
			{#if loading}
				<p class="text-sm {mutedCls} p-4">{m.oft_loading()}</p>
			{:else if features.length === 0}
				<p class="text-sm {mutedCls} p-4">{m.oft_empty()}</p>
			{:else if ontologyFeaturesState.viewMode === 'table'}
				<table class="w-full border-collapse text-sm">
					<thead>
						<tr
							class="border-b text-left text-xs {mutedCls} {darkMode
								? 'border-slate-800'
								: 'border-slate-200'}"
						>
							<th class="px-2 py-2">{m.oft_col_id()}</th>
							<th class="px-2 py-2">{m.oft_col_name()}</th>
							<th class="px-2 py-2">{m.oft_col_type()}</th>
							<th class="px-2 py-2">{m.oft_col_status()}</th>
							<th class="px-2 py-2">{m.oft_col_links()}</th>
							<th class="px-2 py-2 whitespace-nowrap">{m.oft_col_updated()}</th>
						</tr>
					</thead>
					<tbody>
						{#each features as feat}
							<tr
								class="cursor-pointer border-b transition-colors {darkMode
									? 'border-slate-800 hover:bg-slate-800/60'
									: 'border-slate-200 hover:bg-slate-100'} {ontologyFeaturesState.selectedFeatureId ===
								feat.feature_id
									? darkMode
										? 'bg-blue-950/50'
										: 'bg-blue-50'
									: ''}"
								onclick={() => loadDetail(feat.feature_id)}
							>
								<td class="px-2 py-2 font-mono text-xs whitespace-nowrap">{feat.feature_id}</td>
								<td class="px-2 py-2">
									<div class="font-medium">{feat.name}</div>
									{#if feat.summary}
										<div class="text-xs {mutedCls} line-clamp-1">{feat.summary}</div>
									{/if}
								</td>
								<td class="px-2 py-2 text-xs whitespace-nowrap">{typeLabel(feat.feature_type)}</td>
								<td class="px-2 py-2 whitespace-nowrap">
									<span
										class="inline-block rounded-full px-2 py-0.5 text-xs font-medium text-white"
										style="background-color: {statusColor(feat.status)}"
									>
										{statusLabel(feat.status)}
									</span>
								</td>
								<td class="px-2 py-2 text-xs {mutedCls} whitespace-nowrap">
									{feat.document_count ?? 0} / {feat.module_count ?? 0}
								</td>
								<td class="px-2 py-2 text-xs {mutedCls} whitespace-nowrap">
									{formatFeatureTime(feat.updated_at)}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			{:else}
				<!-- Board View grouped by status -->
				<div class="flex h-full gap-3 overflow-x-auto pb-2">
					{#each statuses as st}
						{@const colItems = features.filter((f) => f.status === st.code)}
						<div class="flex w-64 shrink-0 flex-col gap-2 rounded-lg border p-2 {surfaceCls}">
							<div class="flex items-center justify-between px-1">
								<span class="flex items-center gap-1.5 text-xs font-semibold">
									<span
										class="h-2.5 w-2.5 rounded-full"
										style="background-color: {st.color || '#64748b'}"
									></span>
									{st.label}
								</span>
								<span class="text-xs {mutedCls}">{colItems.length}</span>
							</div>
							<div class="flex flex-col gap-2 overflow-y-auto">
								{#each colItems as feat}
									<button
										type="button"
										class="rounded border p-2 text-left transition-colors {darkMode
											? 'border-slate-700 hover:bg-slate-800'
											: 'border-slate-200 hover:bg-slate-50'} {ontologyFeaturesState.selectedFeatureId ===
										feat.feature_id
											? 'ring-2 ring-blue-500'
											: ''}"
										onclick={() => loadDetail(feat.feature_id)}
									>
										<div class="font-mono text-[11px] {mutedCls}">{feat.feature_id}</div>
										<div class="mt-0.5 text-sm font-medium">{feat.name}</div>
										{#if feat.summary}
											<div class="text-xs {mutedCls} mt-0.5 line-clamp-2">{feat.summary}</div>
										{/if}
									</button>
								{/each}
							</div>
						</div>
					{/each}
				</div>
			{/if}
			</div>

			<!-- Paging Control -->
			<div
				class="flex flex-wrap items-center justify-between gap-2 border-t px-3 py-2 text-xs {surfaceCls}"
			>
				<div class="flex items-center gap-2">
					<label class="inline-flex items-center gap-1.5 {mutedCls}">
						<span>{m.oft_page_size()}</span>
						<select
							value={ontologyFeaturesState.pageSize}
							aria-label={m.oft_page_size()}
							class="{inputCls} px-1.5 py-0.5 text-xs"
							onchange={handlePageSizeChange}
						>
							{#each PAGE_SIZES as sz}
								<option value={sz}>{sz}</option>
							{/each}
						</select>
					</label>
					<span class={mutedCls}>
						{m.oft_page_summary({
							start: String(pageStart),
							end: String(pageEnd),
							total: String(total)
						})}
					</span>
				</div>
				<div class="flex items-center gap-1">
					<button
						type="button"
						class="rounded border px-2 py-0.5 text-xs disabled:opacity-40 {darkMode
							? 'border-slate-700 hover:bg-slate-800'
							: 'border-slate-300 hover:bg-slate-100'}"
						disabled={loading || ontologyFeaturesState.page <= 1}
						onclick={() => goToPage(1)}
					>
						{m.oft_page_first()}
					</button>
					<button
						type="button"
						class="rounded border px-2 py-0.5 text-xs disabled:opacity-40 {darkMode
							? 'border-slate-700 hover:bg-slate-800'
							: 'border-slate-300 hover:bg-slate-100'}"
						disabled={loading || ontologyFeaturesState.page <= 1}
						onclick={() => goToPage(ontologyFeaturesState.page - 1)}
					>
						{m.oft_page_prev()}
					</button>
					<span class="px-1.5 text-[11px] {mutedCls}">
						{m.oft_page_of({
							page: String(ontologyFeaturesState.page),
							totalPages: String(totalPages)
						})}
					</span>
					<button
						type="button"
						class="rounded border px-2 py-0.5 text-xs disabled:opacity-40 {darkMode
							? 'border-slate-700 hover:bg-slate-800'
							: 'border-slate-300 hover:bg-slate-100'}"
						disabled={loading || ontologyFeaturesState.page >= totalPages}
						onclick={() => goToPage(ontologyFeaturesState.page + 1)}
					>
						{m.oft_page_next()}
					</button>
					<button
						type="button"
						class="rounded border px-2 py-0.5 text-xs disabled:opacity-40 {darkMode
							? 'border-slate-700 hover:bg-slate-800'
							: 'border-slate-300 hover:bg-slate-100'}"
						disabled={loading || ontologyFeaturesState.page >= totalPages}
						onclick={() => goToPage(totalPages)}
					>
						{m.oft_page_last()}
					</button>
				</div>
			</div>
		</div>

		<!-- Resize Slider -->
		<!-- A focusable separator is an interactive window splitter (WAI-ARIA), which Svelte's a11y lint doesn't recognise. -->
		<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
		<div
			role="separator"
			aria-orientation="vertical"
			aria-label={m.oft_resize_detail_panel()}
			aria-valuemin={MIN_DETAIL_WIDTH}
			aria-valuemax={maxDetailWidth()}
			aria-valuenow={ontologyFeaturesState.detailWidth}
			tabindex="0"
			title={m.oft_resize_detail_panel()}
			class="group flex w-2.5 shrink-0 cursor-col-resize items-center justify-center border-l transition-colors select-none {darkMode
				? 'border-slate-700 bg-slate-900/60 hover:bg-blue-500/15'
				: 'border-slate-200 bg-slate-100/70 hover:bg-blue-500/10'} {resizingDetail
				? 'bg-blue-500/20'
				: ''}"
			onpointerdown={startDetailResize}
			onkeydown={onDetailResizerKeydown}
		>
			<div
				class="h-10 w-1 rounded-full transition-colors {resizingDetail
					? 'bg-blue-500'
					: darkMode
						? 'bg-slate-600 group-hover:bg-blue-400'
						: 'bg-slate-300 group-hover:bg-blue-500'}"
			></div>
		</div>

		<!-- Right: Feature Detail Drawer -->
		<div
			class="flex min-h-0 shrink-0 flex-col overflow-hidden {surfaceCls}"
			style="width: {ontologyFeaturesState.detailWidth}px;"
		>
			{#if !detail && !loadingDetail}
				<div class="p-6 text-sm {mutedCls}">{m.oft_select_prompt()}</div>
			{:else if loadingDetail && !detail}
				<div class="p-6 text-sm {mutedCls}">{m.oft_loading()}</div>
			{:else if detail}
				<div
					class="flex items-center justify-between gap-2 border-b p-3 {darkMode
						? 'border-slate-800'
						: 'border-slate-200'}"
				>
					<div class="min-w-0">
						<span
							class="rounded bg-blue-600/15 px-2 py-0.5 font-mono text-xs text-blue-600 dark:text-blue-400"
							>{detail.feature_id}</span
						>
						<h2 class="mt-1 truncate text-base font-semibold">{detail.name}</h2>
					</div>
					<button
						type="button"
						class="rounded px-2 py-1 text-xs text-red-600 hover:bg-red-600/10"
						onclick={handleDeleteCurrent}
					>
						{m.oft_delete()}
					</button>
				</div>

				<!-- Detail Tabs -->
				<div
					class="flex flex-wrap gap-1 border-b px-3 py-2 text-xs {darkMode
						? 'border-slate-800'
						: 'border-slate-200'}"
				>
					{#each [['overview', m.oft_tab_overview()], ['documents', `${m.oft_tab_documents()} (${detail.documents.length})`], ['modules', `${m.oft_tab_modules()} (${detail.modules.length})`], ['links', `${m.oft_tab_links()} (${detail.links.length})`], ['relations', `${m.oft_tab_relations()} (${detail.relations.length})`], ['history', m.oft_tab_history()]] as [tabKey, tabLabel]}
						<button
							type="button"
							class="rounded px-2 py-1 {ontologyFeaturesState.activeTab === tabKey
								? 'bg-blue-600 text-white'
								: darkMode
									? 'hover:bg-slate-800'
									: 'hover:bg-slate-100'}"
							onclick={() =>
								(ontologyFeaturesState.activeTab =
									tabKey as typeof ontologyFeaturesState.activeTab)}
						>
							{tabLabel}
						</button>
					{/each}
				</div>

				<!-- Tab Body -->
				<div class="flex-1 space-y-3 overflow-y-auto p-3 text-sm">
					{#if ontologyFeaturesState.activeTab === 'overview'}
						<div class="space-y-2.5">
							<label class="block">
								<span class="text-xs {mutedCls}">{m.oft_field_name()}</span>
								<input class="{inputCls} mt-0.5 w-full" bind:value={editName} />
							</label>
							<label class="block">
								<span class="text-xs {mutedCls}">{m.oft_field_summary()}</span>
								<input class="{inputCls} mt-0.5 w-full" bind:value={editSummary} />
							</label>
							<div class="grid grid-cols-2 gap-2">
								<label class="block">
									<span class="text-xs {mutedCls}">{m.oft_field_status()}</span>
									<select class="{inputCls} mt-0.5 w-full" bind:value={editStatus}>
										{#each statuses as st}
											<option value={st.code}>{st.label}</option>
										{/each}
									</select>
								</label>
								<label class="block">
									<span class="text-xs {mutedCls}">{m.oft_field_priority()}</span>
									<select class="{inputCls} mt-0.5 w-full" bind:value={editPriority}>
										<option value="">{m.oft_none()}</option>
										<option value="p0">P0</option>
										<option value="p1">P1</option>
										<option value="p2">P2</option>
										<option value="p3">P3</option>
									</select>
								</label>
							</div>
							<div class="grid grid-cols-2 gap-2">
								<label class="block">
									<span class="text-xs {mutedCls}">{m.oft_field_type()}</span>
									<select class="{inputCls} mt-0.5 w-full" bind:value={editType}>
										{#each types as ty}
											<option value={ty.code}>{ty.label}</option>
										{/each}
									</select>
								</label>
								<label class="block">
									<span class="text-xs {mutedCls}">{m.oft_field_subtype()}</span>
									<select class="{inputCls} mt-0.5 w-full" bind:value={editSubtype}>
										<option value="">{m.oft_none()}</option>
										{#each editSubtypes as sub}
											<option value={sub.code}>{sub.label}</option>
										{/each}
									</select>
								</label>
							</div>
							<label class="block">
								<span class="text-xs {mutedCls}">{m.oft_field_status_reason()}</span>
								<input class="{inputCls} mt-0.5 w-full" bind:value={editStatusReason} />
							</label>
							<label class="block">
								<span class="text-xs {mutedCls}">{m.oft_field_description()}</span>
								<textarea rows="4" class="{inputCls} mt-0.5 w-full" bind:value={editDescription}
								></textarea>
							</label>
							<label class="block">
								<span class="text-xs {mutedCls}">{m.oft_field_keywords()}</span>
								<input class="{inputCls} mt-0.5 w-full" bind:value={editKeywords} />
							</label>
							<label class="block">
								<span class="text-xs {mutedCls}">{m.oft_field_target_apps()}</span>
								<input class="{inputCls} mt-0.5 w-full" bind:value={editTargetApps} />
							</label>
							<div class="grid grid-cols-2 gap-2">
								<label class="block">
									<span class="text-xs {mutedCls}">{m.oft_field_source_type()}</span>
									<select class="{inputCls} mt-0.5 w-full" bind:value={editSourceType}>
										{#each sourceTypeOptions as opt}
											<option value={opt.value}>{opt.label}</option>
										{/each}
									</select>
								</label>
								<label class="block">
									<span class="text-xs {mutedCls}">{m.oft_field_source_ref()}</span>
									<input class="{inputCls} mt-0.5 w-full" bind:value={editSourceRef} />
								</label>
							</div>
							<label class="block">
								<span class="text-xs {mutedCls}">{m.oft_field_source_detail()}</span>
								<input class="{inputCls} mt-0.5 w-full" bind:value={editSourceDetail} />
							</label>
							<div class="text-xs {mutedCls} flex flex-wrap gap-3 pt-1">
								<span
									>{m.oft_field_creator()}: {detail.creator_name || detail.creator_id || '—'}</span
								>
								<span>{m.oft_field_owner()}: {detail.owner_name || detail.owner_id || '—'}</span>
							</div>
							<div class="flex items-center gap-2 pt-2">
								<button
									type="button"
									class="rounded bg-blue-600 px-3 py-1.5 text-sm text-white hover:bg-blue-700 disabled:opacity-50"
									disabled={saving}
									onclick={handleSaveOverview}
								>
									{saving ? m.oft_saving() : m.oft_save()}
								</button>
								{#if statusBanner}
									<span class="text-xs text-emerald-600 dark:text-emerald-400">{statusBanner}</span>
								{/if}
							</div>
						</div>
					{:else if ontologyFeaturesState.activeTab === 'documents'}
						<div class="space-y-2">
							<div class="grid grid-cols-3 gap-1.5">
								<select class={inputCls} bind:value={newDocKind}>
									<option value="agent_doc">{m.oft_dk_agent_doc()}</option>
									<option value="dev_plan">{m.oft_dk_dev_plan()}</option>
									<option value="openspec">{m.oft_dk_openspec()}</option>
									<option value="repo_doc">{m.oft_dk_repo_doc()}</option>
									<option value="kb_input">{m.oft_dk_kb_input()}</option>
								</select>
								<select class={inputCls} bind:value={newDocRole}>
									<option value="rqmt">{m.oft_dr_rqmt()}</option>
									<option value="design">{m.oft_dr_design()}</option>
									<option value="devdoc">{m.oft_dr_devdoc()}</option>
									<option value="review">{m.oft_dr_review()}</option>
									<option value="bug">{m.oft_dr_bug()}</option>
									<option value="plan">{m.oft_dr_plan()}</option>
									<option value="reference">{m.oft_dr_reference()}</option>
								</select>
								<button
									type="button"
									class="rounded bg-blue-600 px-2 py-1 text-xs text-white"
									onclick={handleAddDoc}>{m.oft_add()}</button
								>
							</div>
							<input
								class="{inputCls} w-full"
								placeholder={m.oft_doc_ref_placeholder()}
								bind:value={newDocRef}
							/>
							{#if detail.documents.length === 0}
								<p class="text-xs {mutedCls}">{m.oft_doc_empty()}</p>
							{:else}
								{#each detail.documents as doc}
									<div
										class="flex items-start justify-between gap-2 rounded border p-2 {darkMode
											? 'border-slate-800'
											: 'border-slate-200'}"
									>
										<div class="min-w-0">
											<div class="font-mono text-xs">
												{doc.doc_ref}
												<span class={mutedCls}>({doc.doc_kind} · {doc.doc_role})</span>
											</div>
											{#if doc.doc_title}
												<div class="mt-0.5 text-xs font-medium">{doc.doc_title}</div>
											{/if}
										</div>
										<button
											type="button"
											class="text-xs text-red-500 hover:underline"
											onclick={() => handleRemoveDoc(doc.id)}>{m.oft_remove()}</button
										>
									</div>
								{/each}
							{/if}
						</div>
					{:else if ontologyFeaturesState.activeTab === 'modules'}
						<div class="space-y-2">
							<div class="flex gap-1.5">
								<input
									class="{inputCls} flex-1"
									placeholder={m.oft_mod_id_placeholder()}
									bind:value={newModId}
								/>
								<select class={inputCls} bind:value={newModRole}>
									<option value="implements">{m.oft_mr_implements()}</option>
									<option value="uses">{m.oft_mr_uses()}</option>
									<option value="extends">{m.oft_mr_extends()}</option>
									<option value="candidate">{m.oft_mr_candidate()}</option>
								</select>
								<button
									type="button"
									class="rounded bg-blue-600 px-2.5 py-1 text-xs text-white"
									onclick={handleAddModule}>{m.oft_add()}</button
								>
							</div>
							{#if detail.modules.length === 0}
								<p class="text-xs {mutedCls}">{m.oft_mod_empty()}</p>
							{:else}
								{#each detail.modules as mod}
									<div
										class="flex items-start justify-between gap-2 rounded border p-2 {darkMode
											? 'border-slate-800'
											: 'border-slate-200'}"
									>
										<div class="min-w-0">
											<div class="font-mono text-xs">
												{mod.module_id} <span class={mutedCls}>({mod.relation_role})</span>
											</div>
											{#if mod.module_name}
												<div class="mt-0.5 text-xs font-medium">{mod.module_name}</div>
											{/if}
										</div>
										<button
											type="button"
											class="text-xs text-red-500 hover:underline"
											onclick={() => handleRemoveModule(mod.id)}>{m.oft_remove()}</button
										>
									</div>
								{/each}
							{/if}
						</div>
					{:else if ontologyFeaturesState.activeTab === 'links'}
						<div class="space-y-2">
							<input
								class="{inputCls} w-full"
								placeholder={m.oft_link_url_placeholder()}
								bind:value={newLinkUrl}
							/>
							<div class="flex gap-1.5">
								<input
									class="{inputCls} flex-1"
									placeholder={m.oft_link_title()}
									bind:value={newLinkTitle}
								/>
								<select class={inputCls} bind:value={newLinkType}>
									<option value="reference">{m.oft_lt_reference()}</option>
									<option value="competitor">{m.oft_lt_competitor()}</option>
									<option value="design">{m.oft_lt_design()}</option>
									<option value="spec">{m.oft_lt_spec()}</option>
									<option value="issue">{m.oft_lt_issue()}</option>
									<option value="pr">{m.oft_lt_pr()}</option>
									<option value="demo">{m.oft_lt_demo()}</option>
									<option value="other">{m.oft_lt_other()}</option>
								</select>
								<button
									type="button"
									class="rounded bg-blue-600 px-2.5 py-1 text-xs text-white"
									onclick={handleAddLink}>{m.oft_add()}</button
								>
							</div>
							{#if detail.links.length === 0}
								<p class="text-xs {mutedCls}">{m.oft_link_empty()}</p>
							{:else}
								{#each detail.links as lk}
									<div
										class="flex items-start justify-between gap-2 rounded border p-2 {darkMode
											? 'border-slate-800'
											: 'border-slate-200'}"
									>
										<div class="min-w-0">
											<a
												href={lk.url}
												target="_blank"
												rel="noopener noreferrer"
												class="text-xs break-all text-blue-600 hover:underline dark:text-blue-400"
											>
												{lk.title || lk.url}
											</a>
											<div class="text-[11px] {mutedCls}">{lk.link_type || 'reference'}</div>
										</div>
										<button
											type="button"
											class="text-xs text-red-500 hover:underline"
											onclick={() => handleRemoveLink(lk.url)}>{m.oft_remove()}</button
										>
									</div>
								{/each}
							{/if}
						</div>
					{:else if ontologyFeaturesState.activeTab === 'relations'}
						<div class="space-y-2">
							<div class="flex gap-1.5">
								<input
									class="{inputCls} flex-1"
									placeholder={m.oft_rel_target_placeholder()}
									bind:value={newRelTarget}
								/>
								<select class={inputCls} bind:value={newRelType}>
									<option value="depends_on">{m.oft_rt_depends_on()}</option>
									<option value="extends">{m.oft_rt_extends()}</option>
									<option value="supersedes">{m.oft_rt_supersedes()}</option>
									<option value="conflicts_with">{m.oft_rt_conflicts_with()}</option>
									<option value="related_to">{m.oft_rt_related_to()}</option>
								</select>
								<button
									type="button"
									class="rounded bg-blue-600 px-2.5 py-1 text-xs text-white"
									onclick={handleAddRelation}>{m.oft_add()}</button
								>
							</div>
							{#if detail.relations.length === 0}
								<p class="text-xs {mutedCls}">{m.oft_rel_empty()}</p>
							{:else}
								{#each detail.relations as rel}
									<div
										class="flex items-start justify-between gap-2 rounded border p-2 {darkMode
											? 'border-slate-800'
											: 'border-slate-200'}"
									>
										<div class="min-w-0">
											<div class="text-xs">
												<span class="font-mono">{rel.relation_type}</span> →
												<button
													type="button"
													class="font-mono text-blue-600 hover:underline dark:text-blue-400"
													onclick={() => rel.peer_feature_id && loadDetail(rel.peer_feature_id)}
												>
													{rel.peer_feature_id}
												</button>
											</div>
											{#if rel.peer_feature_name}
												<div class="text-xs {mutedCls}">{rel.peer_feature_name}</div>
											{/if}
										</div>
										<button
											type="button"
											class="text-xs text-red-500 hover:underline"
											onclick={() => handleRemoveRelation(rel.id)}>{m.oft_remove()}</button
										>
									</div>
								{/each}
							{/if}
						</div>
					{:else if ontologyFeaturesState.activeTab === 'history'}
						{#if detail.history.length === 0}
							<p class="text-xs {mutedCls}">{m.oft_history_empty()}</p>
						{:else}
							<div class="space-y-2">
								{#each detail.history as h}
									<div
										class="rounded border p-2 text-xs {darkMode
											? 'border-slate-800'
											: 'border-slate-200'}"
									>
										<div class="flex justify-between">
											<span class="font-medium">{h.event_type}</span>
											<span class={mutedCls}>{new Date(h.created_at).toLocaleString()}</span>
										</div>
										<div class={mutedCls}>{h.actor_name || h.actor_id || h.actor_source}</div>
										{#if h.reason}
											<div class="mt-0.5">{h.reason}</div>
										{/if}
									</div>
								{/each}
							</div>
						{/if}
					{/if}
				</div>
			{/if}
		</div>
	</div>
</div>

<!-- Movable & Resizable Create Feature Dialog -->
{#if createOpen}
	<dialog
		bind:this={createDialogEl}
		class="z-50 min-h-65 w-110 min-w-85 resize overflow-auto rounded-lg border p-0 shadow-xl select-text {surfaceCls}"
		onclose={() => (createOpen = false)}
	>
		<header
			use:movableDialog={createAnchor}
			class="flex cursor-move items-center justify-between border-b px-4 py-2.5 select-none {darkMode
				? 'border-slate-700 bg-slate-800'
				: 'border-slate-200 bg-slate-100'}"
		>
			<span class="text-sm font-semibold">{m.oft_new_feature()}</span>
			<button
				type="button"
				class="rounded px-2 py-0.5 text-xs hover:bg-black/10"
				onclick={closeCreateDialog}>{m.oft_close()}</button
			>
		</header>
		<div class="space-y-2.5 p-4 text-sm">
			<label class="block">
				<span class="text-xs {mutedCls}">{m.oft_field_name()}</span>
				<input class="{inputCls} mt-0.5 w-full" bind:value={createName} />
			</label>
			<label class="block">
				<span class="text-xs {mutedCls}">{m.oft_field_summary()}</span>
				<input class="{inputCls} mt-0.5 w-full" bind:value={createSummary} />
			</label>
			<div class="grid grid-cols-2 gap-2">
				<label class="block">
					<span class="text-xs {mutedCls}">{m.oft_field_type()}</span>
					<select class="{inputCls} mt-0.5 w-full" bind:value={createType}>
						{#each types as ty}
							<option value={ty.code}>{ty.label}</option>
						{/each}
					</select>
				</label>
				<label class="block">
					<span class="text-xs {mutedCls}">{m.oft_field_status()}</span>
					<select class="{inputCls} mt-0.5 w-full" bind:value={createStatus}>
						{#each statuses as st}
							<option value={st.code}>{st.label}</option>
						{/each}
					</select>
				</label>
			</div>
			<label class="block">
				<span class="text-xs {mutedCls}">{m.oft_field_keywords()}</span>
				<input class="{inputCls} mt-0.5 w-full" bind:value={createKeywords} />
			</label>
			<label class="block">
				<span class="text-xs {mutedCls}">{m.oft_field_source_type()}</span>
				<select class="{inputCls} mt-0.5 w-full" bind:value={createSourceType}>
					{#each sourceTypeOptions as opt}
						<option value={opt.value}>{opt.label}</option>
					{/each}
				</select>
			</label>
			<label class="block">
				<span class="text-xs {mutedCls}">{m.oft_field_source_detail()}</span>
				<input class="{inputCls} mt-0.5 w-full" bind:value={createSourceDetail} />
			</label>
			<div class="flex justify-end gap-2 pt-2">
				<button
					type="button"
					class="rounded border px-3 py-1.5 text-xs {darkMode
						? 'border-slate-700'
						: 'border-slate-300'}"
					onclick={closeCreateDialog}>{m.oft_cancel()}</button
				>
				<button
					type="button"
					class="rounded bg-blue-600 px-3 py-1.5 text-xs text-white hover:bg-blue-700 disabled:opacity-50"
					disabled={creating || !createName.trim()}
					onclick={handleCreateFeature}
				>
					{creating ? m.oft_creating() : m.oft_create()}
				</button>
			</div>
		</div>
	</dialog>
{/if}

<!-- Movable & Resizable Manage Statuses & Types Dialog -->
{#if vocabOpen}
	<dialog
		bind:this={vocabDialogEl}
		class="z-50 min-h-75 w-130 min-w-90 resize overflow-auto rounded-lg border p-0 shadow-xl select-text {surfaceCls}"
		onclose={() => (vocabOpen = false)}
	>
		<header
			use:movableDialog={vocabAnchor}
			class="flex cursor-move items-center justify-between border-b px-4 py-2.5 select-none {darkMode
				? 'border-slate-700 bg-slate-800'
				: 'border-slate-200 bg-slate-100'}"
		>
			<span class="text-sm font-semibold">{m.oft_vocab_title()}</span>
			<button
				type="button"
				class="rounded px-2 py-0.5 text-xs hover:bg-black/10"
				onclick={closeVocabDialog}>{m.oft_close()}</button
			>
		</header>
		<div class="space-y-3 p-4 text-sm">
			<div class="flex gap-2 text-xs">
				<button
					type="button"
					class="rounded px-2.5 py-1 {vocabTab === 'statuses'
						? 'bg-blue-600 text-white'
						: darkMode
							? 'bg-slate-800'
							: 'bg-slate-100'}"
					onclick={() => (vocabTab = 'statuses')}
				>
					{m.oft_vocab_statuses()}
				</button>
				<button
					type="button"
					class="rounded px-2.5 py-1 {vocabTab === 'types'
						? 'bg-blue-600 text-white'
						: darkMode
							? 'bg-slate-800'
							: 'bg-slate-100'}"
					onclick={() => (vocabTab = 'types')}
				>
					{m.oft_vocab_types()}
				</button>
			</div>

			{#if !canManageVocab}
				<p class="text-xs {mutedCls}">{m.oft_vocab_readonly()}</p>
			{/if}

			{#if vocabTab === 'statuses'}
				{#if canManageVocab}
					<div class="grid grid-cols-4 gap-1.5">
						<input class={inputCls} placeholder={m.oft_vocab_code()} bind:value={vStatusCode} />
						<input class={inputCls} placeholder={m.oft_vocab_label()} bind:value={vStatusLabel} />
						<select class={inputCls} bind:value={vStatusPhase}>
							<option value="ideation">{m.oft_pg_ideation()}</option>
							<option value="planning">{m.oft_pg_planning()}</option>
							<option value="delivery">{m.oft_pg_delivery()}</option>
							<option value="live">{m.oft_pg_live()}</option>
							<option value="closed">{m.oft_pg_closed()}</option>
						</select>
						<button
							type="button"
							class="rounded bg-blue-600 px-2 py-1 text-xs text-white"
							onclick={handleAddStatus}>{m.oft_vocab_add_status()}</button
						>
					</div>
				{/if}
				<div class="max-h-60 space-y-1 overflow-y-auto">
					{#each statuses as st}
						<div
							class="flex items-center justify-between rounded border px-2 py-1 text-xs {darkMode
								? 'border-slate-800'
								: 'border-slate-200'}"
						>
							<div class="flex items-center gap-2">
								<span
									class="h-2.5 w-2.5 rounded-full"
									style="background-color: {st.color || '#64748b'}"
								></span>
								<span class="font-mono">{st.code}</span>
								<span class="font-medium">{st.label}</span>
								<span class={mutedCls}>({st.phase_group})</span>
							</div>
							{#if st.is_system}
								<span class={mutedCls}>{m.oft_vocab_system()}</span>
							{:else if canManageVocab}
								<button
									type="button"
									class="text-red-500 hover:underline"
									onclick={() => handleDeleteStatus(st.code)}>{m.oft_delete()}</button
								>
							{/if}
						</div>
					{/each}
				</div>
			{:else}
				{#if canManageVocab}
					<div class="grid grid-cols-3 gap-1.5">
						<input class={inputCls} placeholder={m.oft_vocab_code()} bind:value={vTypeCode} />
						<input class={inputCls} placeholder={m.oft_vocab_label()} bind:value={vTypeLabel} />
						<button
							type="button"
							class="rounded bg-blue-600 px-2 py-1 text-xs text-white"
							onclick={handleAddType}>{m.oft_vocab_add_type()}</button
						>
					</div>
					<div class="grid grid-cols-4 gap-1.5 pt-1">
						<select class={inputCls} bind:value={vSubTypeParent}>
							{#each types as ty}
								<option value={ty.code}>{ty.label}</option>
							{/each}
						</select>
						<input class={inputCls} placeholder={m.oft_vocab_code()} bind:value={vSubCode} />
						<input class={inputCls} placeholder={m.oft_vocab_label()} bind:value={vSubLabel} />
						<button
							type="button"
							class="rounded bg-blue-600 px-2 py-1 text-xs text-white"
							onclick={handleAddSubtype}>{m.oft_vocab_add_subtype()}</button
						>
					</div>
				{/if}
				<div class="max-h-60 space-y-1.5 overflow-y-auto">
					{#each types as ty}
						<div
							class="rounded border p-2 text-xs {darkMode
								? 'border-slate-800'
								: 'border-slate-200'}"
						>
							<div class="flex items-center justify-between">
								<div>
									<span class="font-mono">{ty.code}</span> ·
									<span class="font-medium">{ty.label}</span>
								</div>
								{#if ty.is_system}
									<span class={mutedCls}>{m.oft_vocab_system()}</span>
								{:else if canManageVocab}
									<button
										type="button"
										class="text-red-500 hover:underline"
										onclick={() => handleDeleteType(ty.code)}>{m.oft_delete()}</button
									>
								{/if}
							</div>
							{#if ty.subtypes.length > 0}
								<div class="mt-1 space-y-0.5 pl-3">
									{#each ty.subtypes as sub}
										<div class="flex items-center justify-between {mutedCls}">
											<span>↳ {sub.code} · {sub.label}</span>
											{#if canManageVocab}
												<button
													type="button"
													class="text-red-500 hover:underline"
													onclick={() => handleDeleteSubtype(ty.code, sub.code)}
													>{m.oft_delete()}</button
												>
											{/if}
										</div>
									{/each}
								</div>
							{/if}
						</div>
					{/each}
				</div>
			{/if}
		</div>
	</dialog>
{/if}
