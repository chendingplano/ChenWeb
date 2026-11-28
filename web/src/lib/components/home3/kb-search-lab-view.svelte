<script lang="ts">
	import { onMount, onDestroy, untrack } from 'svelte';
	import { browser } from '$app/environment';
	import ChipPicker from '$lib/components/shared-ui/chip-picker/ChipPicker.svelte';
	import type { ChipOption, ChipValue } from '$lib/components/shared-ui/chip-picker/chip-picker';
	import { listKnowledgeStores, getDefaultKnowledgeStore, type KnowledgeStoreRecord } from '$lib/services/kbService';
	import { m } from '$lib/paraglide/messages.js';
	import { knowledgeStoreState } from '$lib/components/home3/knowledge-store-state.svelte';
	import { kbSearchArtifactOptions } from '$lib/components/home3/kb-search-lab-state';
	import {
		searchKbArtifacts,
		type KbSearchArtifactType,
		type KbSearchResponse
	} from '$lib/services/kbArtifactSearch';

	let { darkMode = true }: { darkMode: boolean } = $props();

	let artifactType = $state<KbSearchArtifactType>('all');
	let query = $state('');
	let inputRecordId = $state('');
	let artifactTypes = $state('');
	let categoryPath = $state('');
	let topicType = $state('');
	let sceneType = $state('');
	let provisionType = $state('');
	let productType = $state('');
	let relationType = $state('');
	let loading = $state(false);
	let error = $state('');
	let payload = $state<KbSearchResponse | null>(null);
	let knowledgeStores = $state<KnowledgeStoreRecord[]>([]);
	let searchStoreIds = $state<ChipValue[]>(
		untrack(() => knowledgeStoreState.activeStoreId != null ? [knowledgeStoreState.activeStoreId] : [])
	);
	let subjectsText = $state('');
	let scopeTouched = false;
	let mounted = false;
	const stateKey = 'kb-search-lab-view-v2';
	let storeOptions = $derived<ChipOption[]>(
		knowledgeStores
			.filter((store) => (store.accessible && store.status === 'active') || searchStoreIds.includes(store.id))
			.map((store) => ({ value: store.id, label: store.name, hint: store.subject ?? undefined }))
	);

	onMount(() => {
		mounted = true;
		let restoreResults = false;
		try {
			// Older snapshots included evidence; only controls may survive an account change.
			sessionStorage.removeItem('kb-search-lab-view-v1');
			const raw = sessionStorage.getItem(stateKey);
			if (raw) {
				const saved = JSON.parse(raw);
				artifactType = saved.artifactType ?? artifactType;
				query = saved.query ?? '';
				inputRecordId = saved.inputRecordId ?? '';
				artifactTypes = saved.artifactTypes ?? '';
				categoryPath = saved.categoryPath ?? '';
				topicType = saved.topicType ?? '';
				sceneType = saved.sceneType ?? '';
				provisionType = saved.provisionType ?? '';
				productType = saved.productType ?? '';
				relationType = saved.relationType ?? '';
				restoreResults = saved.hadResults === true;
				searchStoreIds = saved.searchStoreIds ?? searchStoreIds;
				subjectsText = saved.subjectsText ?? '';
				scopeTouched = true;
			}
		} catch {
			// A missing or invalid saved view starts fresh.
		}
		void listKnowledgeStores().then(async (response) => {
			knowledgeStores = response.results ?? [];
			if (searchStoreIds.length === 0 && !scopeTouched) {
				const defaultStore = await getDefaultKnowledgeStore();
				const store = knowledgeStores.find((item) => item.id === defaultStore.record?.id && item.accessible && item.status === 'active');
				if (!scopeTouched && store) searchStoreIds = [store.id];
			}
			// Re-fetch evidence under the current session instead of restoring cached snippets.
			if (restoreResults) await runSearch();
		}).catch((err) => {
			error = err instanceof Error ? err.message : m.kb_search_lab_search_failed();
		});
	});

	onDestroy(() => {
		if (!browser || !mounted) return;
		try {
			sessionStorage.setItem(stateKey, JSON.stringify({
				artifactType, query, inputRecordId, artifactTypes, categoryPath, topicType, sceneType,
				provisionType, productType, relationType, hadResults: payload !== null, searchStoreIds, subjectsText
			}));
		} catch {
			// The view remains usable when browser storage is unavailable.
		}
	});


	let pageBg = $derived(darkMode ? '#171B26' : '#F2F4F7');
	let cardBg = $derived(darkMode ? '#1F2333' : '#FFFFFF');
	let borderColor = $derived(darkMode ? '#2D3348' : '#E4E6EB');
	let accent = $derived(darkMode ? '#818CF8' : '#6366F1');
	let textPrimary = $derived(darkMode ? '#E2E8F0' : '#111827');
	let textSecondary = $derived(darkMode ? '#94A3B8' : '#6B7280');
	let textMuted = $derived(darkMode ? '#64748B' : '#9CA3AF');
	let surface2 = $derived(darkMode ? '#252A3A' : '#ECEEF2');

	async function runSearch() {
		if (!query.trim()) {
			error = m.kb_search_lab_enter_a_query();
			payload = null;
			return;
		}
		const subjects = subjectsText.split(',').map((subject) => subject.trim()).filter(Boolean);
		if (searchStoreIds.length === 0 && subjects.length === 0) {
			error = m.kb_search_results_no_store_chosen();
			payload = null;
			return;
		}
		loading = true;
		error = '';
		const scope = JSON.stringify([searchStoreIds, subjectsText]);
		try {
			const response = await searchKbArtifacts(artifactType, {
				q: query.trim(),
				inputRecordId,
				artifactTypes,
				categoryPath,
				topicType,
				sceneType,
				provisionType,
				productType,
				relationType,
				knowledgeStoreIds: searchStoreIds.map(Number),
				subjects
			});
			if (scope === JSON.stringify([searchStoreIds, subjectsText])) payload = response;
		} catch (err) {
			if (scope !== JSON.stringify([searchStoreIds, subjectsText])) return;
			error = err instanceof Error ? err.message : m.kb_search_lab_search_failed();
			payload = null;
		} finally {
			loading = false;
		}
	}
</script>

<section class="p-6" style="background:{pageBg}; color:{textPrimary}; min-height:100%;">
	<div
		class="rounded-2xl p-6"
		style="background:{cardBg}; border:1px solid {borderColor};"
	>
		<div class="mb-5">
			<h1 class="text-xl font-semibold">{m.kb_search_lab_kb_search_lab()}</h1>
			<p class="mt-2 text-sm" style="color:{textSecondary};">
				{m.kb_search_lab_quick_operator_harness_for_artifact()}
			</p>
		</div>

		<div class="mb-4 flex flex-wrap items-center gap-3">
			<span class="text-sm">{m.kb_search_results_in_stores_label()}</span>
			<ChipPicker
				options={storeOptions}
				value={searchStoreIds}
				onChange={(next) => { scopeTouched = true; searchStoreIds = next; payload = null; }}
				addLabel={m.kb_search_results_add_store()}
				emptyLabel={m.kb_search_results_no_store_chosen()}
				{darkMode}
			/>
			<input
				bind:value={subjectsText}
				oninput={() => { scopeTouched = true; payload = null; }}
				class="rounded-xl px-3 py-2 text-sm"
				aria-label={m.kb_search_results_subjects_placeholder()}
				placeholder={m.kb_search_results_subjects_placeholder()}
				style="background:{surface2}; border:1px solid {borderColor};"
			/>
		</div>

		<div class="grid gap-4 md:grid-cols-[220px_1fr_180px_auto]">
			<label class="flex flex-col gap-2 text-sm">
				<span style="color:{textSecondary};">{m.kb_search_lab_artifact()}</span>
				<select bind:value={artifactType} class="rounded-xl px-3 py-2" style="background:{surface2}; border:1px solid {borderColor};">
					{#each kbSearchArtifactOptions as option}
						<option value={option.value}>{option.label}</option>
					{/each}
				</select>
			</label>

			<label class="flex flex-col gap-2 text-sm">
				<span style="color:{textSecondary};">{m.kb_search_lab_query()}</span>
				<input
					bind:value={query}
					class="rounded-xl px-3 py-2"
					style="background:{surface2}; border:1px solid {borderColor};"
					placeholder={m.kb_search_lab_energy_intensity_safety_protection_battery()}
					onkeydown={(event) => event.key === 'Enter' && runSearch()}
				/>
			</label>

			<label class="flex flex-col gap-2 text-sm">
				<span style="color:{textSecondary};">{m.kb_search_lab_record_id()}</span>
				<input
					bind:value={inputRecordId}
					class="rounded-xl px-3 py-2"
					style="background:{surface2}; border:1px solid {borderColor};"
					placeholder={m.kb_search_lab_optional()}
					onkeydown={(event) => event.key === 'Enter' && runSearch()}
				/>
			</label>

			<div class="flex items-end">
				<button
					type="button"
					class="rounded-xl px-4 py-2 text-sm font-medium"
					style="background:{accent}; color:white;"
					onclick={runSearch}
					disabled={loading}
				>
					{loading ? m.kb_search_lab_searching() : m.kb_search_lab_search()}
				</button>
			</div>
		</div>

		<div class="mt-4 grid gap-4 md:grid-cols-3">
			<label class="flex flex-col gap-2 text-sm">
				<span style="color:{textSecondary};">{m.kb_search_lab_category_path()}</span>
				<input bind:value={categoryPath} class="rounded-xl px-3 py-2" style="background:{surface2}; border:1px solid {borderColor};" placeholder={m.kb_search_lab_optional()} />
			</label>

			{#if artifactType === 'all'}
				<label class="flex flex-col gap-2 text-sm">
					<span style="color:{textSecondary};">{m.kb_search_lab_artifact_types()}</span>
					<input bind:value={artifactTypes} class="rounded-xl px-3 py-2" style="background:{surface2}; border:1px solid {borderColor};" placeholder={m.kb_search_lab_summary_provision()} />
				</label>
			{/if}

			{#if artifactType === 'topics'}
				<label class="flex flex-col gap-2 text-sm">
					<span style="color:{textSecondary};">{m.kb_search_lab_topic_type()}</span>
					<input bind:value={topicType} class="rounded-xl px-3 py-2" style="background:{surface2}; border:1px solid {borderColor};" placeholder={m.kb_search_lab_requirement()} />
				</label>
			{/if}

			{#if artifactType === 'scene-blocks'}
				<label class="flex flex-col gap-2 text-sm">
					<span style="color:{textSecondary};">{m.kb_search_lab_scene_type()}</span>
					<input bind:value={sceneType} class="rounded-xl px-3 py-2" style="background:{surface2}; border:1px solid {borderColor};" placeholder={m.kb_search_lab_operation()} />
				</label>
			{/if}

			{#if artifactType === 'provisions'}
				<label class="flex flex-col gap-2 text-sm">
					<span style="color:{textSecondary};">{m.kb_search_lab_provision_type()}</span>
					<input bind:value={provisionType} class="rounded-xl px-3 py-2" style="background:{surface2}; border:1px solid {borderColor};" placeholder={m.kb_search_lab_mandatory()} />
				</label>
			{/if}

			{#if artifactType === 'all'}
				<label class="flex flex-col gap-2 text-sm">
					<span style="color:{textSecondary};">{m.kb_search_lab_product_type()}</span>
					<input bind:value={productType} class="rounded-xl px-3 py-2" style="background:{surface2}; border:1px solid {borderColor};" placeholder={m.kb_search_lab_equipment()} />
				</label>
			{/if}

			{#if artifactType === 'all' || artifactType === 'relations'}
				<label class="flex flex-col gap-2 text-sm">
					<span style="color:{textSecondary};">{m.kb_search_lab_relation_type()}</span>
					<input bind:value={relationType} class="rounded-xl px-3 py-2" style="background:{surface2}; border:1px solid {borderColor};" placeholder={m.kb_search_lab_maintenance_requirement()} />
				</label>
			{/if}
		</div>

		{#if error}
			<div class="mt-4 rounded-xl px-4 py-3 text-sm" style="background:rgba(239,68,68,0.12); color:#ef4444;">
				{error}
			</div>
		{/if}

		{#if payload}
			<div class="mt-6 flex items-center justify-between text-sm" style="color:{textSecondary};">
				<div>{m.kb_search_lab_artifact_type()} <span style="color:{textPrimary};">{payload.artifact_type ?? artifactType}</span></div>
				<div>{m.kb_search_lab_total()} <span style="color:{textPrimary};">{payload.total ?? payload.results?.length ?? 0}</span></div>
			</div>

			<div class="mt-4 space-y-3">
				{#each payload.results ?? [] as result, index}
					<article class="rounded-2xl p-4" style="background:{surface2}; border:1px solid {borderColor};">
						<div class="flex items-start justify-between gap-4">
							<div>
								<div class="text-sm font-semibold">
									{result.primary_label ?? result.metric_name ?? result.topicText ?? result.summaryText ?? m.kb_search_lab_result({ value: index + 1 })}
								</div>
								<div class="mt-1 text-xs" style="color:{textMuted};">
									{result.artifact_type ?? payload.artifact_type ?? artifactType}
									· {result.artifact_id ?? result.id ?? 'n/a'}
									{#if result.secondary_label}
										· {result.secondary_label}
									{/if}
									{#if result.input_record_id ?? result.inputId}
										{m.kb_search_lab_record({ input_record_id: result.input_record_id ?? result.inputId ?? '' })}
									{/if}
								</div>
							</div>
							<div class="text-xs" style="color:{textSecondary};">
								{m.kb_search_lab_score({ value: typeof result.score === 'number' ? result.score.toFixed(4) : 'n/a' })}
							</div>
						</div>
						{#if result.knowledge_store_ids?.length}
							<div class="mt-2 text-xs" style="color:{textMuted};">
								{m.kb_search_results_result_stores({ stores: result.knowledge_store_ids.map((id) => knowledgeStores.find((store) => store.id === id)?.name ?? String(id)).join(', ') })}
							</div>
						{/if}
						{#if result.snippet}
							<p class="mt-3 text-sm leading-6" style="color:{textSecondary};">{result.snippet}</p>
						{/if}
						{#if result.source_title ?? result.source_filename}
							<div class="mt-3 text-xs" style="color:{textMuted};">
								{m.kb_search_lab_source({ source_title: result.source_title ?? result.source_filename ?? '' })}
							</div>
						{/if}
					</article>
				{/each}

				{#if !payload.results || payload.results.length === 0}
					<div class="rounded-2xl p-6 text-sm" style="background:{surface2}; border:1px dashed {borderColor}; color:{textMuted};">
						{m.kb_search_lab_no_results()}
					</div>
				{/if}
			</div>
		{/if}
	</div>
</section>
