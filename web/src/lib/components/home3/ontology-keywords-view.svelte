<script module lang="ts">
	type TabKey = 'queue' | 'all' | 'auto-links';

	// Persists filters, active tab, pagination, lookup query, and selected keyword across menu navigation.
	const persistedState = {
		activeTab: 'queue' as TabKey,
		search: '',
		statusFilter: 'active',
		sourceFilter: '',
		sortBy: 'usage',
		page: 1,
		pageSize: 50,
		selectedTermId: '',
		lookupQuery: '',
		lookupLang: 'en',
		addAliasOptIn: true
	};
</script>

<script lang="ts">
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { getLocale } from '$lib/paraglide/runtime';
	import { defaultLabelLang, labelLangOptions, loadLabelLangs } from './ontology-label-langs';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import {
		listCanonicalKeywords,
		getCanonicalKeyword,
		resolveCanonicalKeyword,
		pickCanonicalKeywordCandidate,
		createCanonicalKeyword,
		updateCanonicalKeyword,
		approveCanonicalKeyword,
		mergeCanonicalKeyword,
		rejectCanonicalKeyword,
		listKeywordSemanticAutoLinks,
		overrideKeywordSemanticAutoLink,
		type CanonicalKeyword,
		type ResolveKeywordResult,
		type KeywordSemanticAutoLinkItem,
		type KeywordLabelInput
	} from '$lib/services/ontologyKeywordsService';
	import SearchIcon from '@lucide/svelte/icons/search';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import CheckCircle2Icon from '@lucide/svelte/icons/check-circle-2';
	import GitMergeIcon from '@lucide/svelte/icons/git-merge';
	import BanIcon from '@lucide/svelte/icons/ban';
	import SaveIcon from '@lucide/svelte/icons/save';
	import SparklesIcon from '@lucide/svelte/icons/sparkles';
	import Trash2Icon from '@lucide/svelte/icons/trash-2';
	import XIcon from '@lucide/svelte/icons/x';

	let { darkMode = true }: { darkMode: boolean } = $props();

	let pageBg = $derived(darkMode ? '#141824' : '#F4F6FA');
	let cardBg = $derived(darkMode ? '#1C2131' : '#FFFFFF');
	let surface2 = $derived(darkMode ? '#23293D' : '#EEF1F6');
	let borderColor = $derived(darkMode ? '#2E364F' : '#DCE1EB');
	let accent = $derived(darkMode ? '#818CF8' : '#4F46E5');
	let textPrimary = $derived(darkMode ? '#E5E9F2' : '#111827');
	let textSecondary = $derived(darkMode ? '#9BA6BF' : '#525E75');
	let inputBg = $derived(darkMode ? '#131824' : '#F9FAFB');

	const PAGE_SIZES = [20, 50, 100, 200, 500, 1000] as const;

	// Navigation-preserved state
	let activeTab = $state<TabKey>(persistedState.activeTab);
	let search = $state(persistedState.search);
	let statusFilter = $state(persistedState.statusFilter);
	let sourceFilter = $state(persistedState.sourceFilter);
	let sortBy = $state(persistedState.sortBy);
	let page = $state(persistedState.page);
	let pageSize = $state(persistedState.pageSize);
	let selectedTermId = $state(persistedState.selectedTermId);
	let lookupQuery = $state(persistedState.lookupQuery);
	let lookupLang = $state(persistedState.lookupLang);
	let addAliasOptIn = $state(persistedState.addAliasOptIn);

	$effect(() => {
		persistedState.activeTab = activeTab;
		persistedState.search = search;
		persistedState.statusFilter = statusFilter;
		persistedState.sourceFilter = sourceFilter;
		persistedState.sortBy = sortBy;
		persistedState.page = page;
		persistedState.pageSize = pageSize;
		persistedState.selectedTermId = selectedTermId;
		persistedState.lookupQuery = lookupQuery;
		persistedState.lookupLang = lookupLang;
		persistedState.addAliasOptIn = addAliasOptIn;
	});

	let selectedRowBg = $derived(darkMode ? 'rgba(129,140,248,0.18)' : 'rgba(79,70,229,0.10)');

	let keywords = $state<CanonicalKeyword[]>([]);
	let total = $state(0);
	let totalPages = $derived(Math.max(1, Math.ceil(total / pageSize)));
	let pageStart = $derived(total === 0 ? 0 : (page - 1) * pageSize + 1);
	let pageEnd = $derived(Math.min(total, (page - 1) * pageSize + keywords.length));
	let isCurator = $state(false);
	let tenantId = $state('');
	let loading = $state(false);
	let errorMsg = $state('');
	let statusBanner = $state('');

	let selectedKeyword = $state<CanonicalKeyword | null>(null);
	let editLabels = $state<KeywordLabelInput[]>([]);
	let editDefinition = $state('');
	let editScopeNote = $state('');
	let saving = $state(false);

	// Interactive resolution panel state
	let resolving = $state(false);
	let resolveResult = $state<ResolveKeywordResult | null>(null);

	// Semantic auto-links tab state
	let autoLinks = $state<KeywordSemanticAutoLinkItem[]>([]);
	let autoLinksTotal = $state(0);
	let autoLinksLoading = $state(false);

	// Movable dialogs (Merge / Reject)
	const dialogUid = $props.id();
	const mergeTitleId = `${dialogUid}-merge`;
	let mergeDialog = $state<HTMLDialogElement>();
	let mergeAnchor = $state<DOMRect>();
	let mergeTargetId = $state('');
	let mergeReason = $state('');

	const rejectTitleId = `${dialogUid}-reject`;
	let rejectDialog = $state<HTMLDialogElement>();
	let rejectAnchor = $state<DOMRect>();
	let rejectTargetStatus = $state<'rejected' | 'deprecated'>('rejected');
	let rejectUnlink = $state(false);
	let rejectRemapId = $state('');
	let rejectReason = $state('');

	$effect(() => {
		if (mergeDialog && mergeAnchor && !mergeDialog.open) {
			mergeDialog.showModal();
		}
	});
	$effect(() => {
		if (rejectDialog && rejectAnchor && !rejectDialog.open) {
			rejectDialog.showModal();
		}
	});

	function uiLang(): string {
		return getLocale() === 'zh-cn' ? 'zh' : 'en';
	}

	function statusLabel(st: string): string {
		switch (st) {
			case 'proposed':
				return m.okw_status_proposed();
			case 'approved':
				return m.okw_badge_approved();
			case 'merged':
				return m.okw_badge_merged();
			case 'rejected':
				return m.okw_badge_rejected();
			case 'deprecated':
				return m.okw_status_deprecated();
			default:
				return st;
		}
	}

	function statusBadgeStyle(st: string): string {
		switch (st) {
			case 'approved':
				return 'background: rgba(16,185,129,0.16); color: #10B981;';
			case 'proposed':
				return 'background: rgba(245,158,11,0.16); color: #F59E0B;';
			case 'merged':
				return 'background: rgba(99,102,241,0.16); color: #818CF8;';
			default:
				return 'background: rgba(239,68,68,0.16); color: #EF4444;';
		}
	}

	async function loadKeywords(resetPage = false) {
		if (resetPage) {
			page = 1;
		}
		loading = true;
		errorMsg = '';
		try {
			const effectiveStatus = activeTab === 'queue' ? 'proposed' : statusFilter;
			const res = await listCanonicalKeywords({
				status: effectiveStatus === 'all' ? '' : effectiveStatus,
				source: sourceFilter,
				search: search.trim(),
				sort_by: sortBy,
				lang: uiLang(),
				limit: pageSize,
				offset: (page - 1) * pageSize
			});
			keywords = res.results ?? [];
			total = res.total ?? keywords.length;
			const maxPage = Math.max(1, Math.ceil(total / pageSize));
			if (page > maxPage) {
				page = maxPage;
			}
			isCurator = Boolean(res.is_curator);
			tenantId = res.tenant_id ?? '';
			if (selectedTermId) {
				await loadKeywordDetail(selectedTermId);
			}
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			loading = false;
		}
	}

	function goToPage(nextPage: number) {
		const clamped = Math.max(1, Math.min(totalPages, nextPage));
		if (clamped === page) return;
		page = clamped;
		void loadKeywords();
	}

	function handlePageSizeChange(e: Event) {
		const val = Number((e.currentTarget as HTMLSelectElement).value);
		if (!Number.isFinite(val) || val <= 0) return;
		pageSize = val;
		page = 1;
		void loadKeywords();
	}

	async function loadKeywordDetail(termId: string) {
		selectedTermId = termId;
		try {
			const res = await getCanonicalKeyword(termId, uiLang());
			selectedKeyword = res.keyword;
			isCurator = Boolean(res.is_curator);
			editDefinition = res.keyword.definition ?? '';
			editScopeNote = res.keyword.scope_note ?? '';
			editLabels = (res.keyword.labels ?? []).map((l) => ({
				label: l.label,
				lang: l.lang,
				label_role: l.label_role
			}));
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function loadAutoLinks() {
		autoLinksLoading = true;
		errorMsg = '';
		try {
			const res = await listKeywordSemanticAutoLinks({ lang: uiLang(), limit: 100 });
			autoLinks = res.results ?? [];
			autoLinksTotal = res.total ?? autoLinks.length;
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			autoLinksLoading = false;
		}
	}

	async function handleResolve() {
		if (!lookupQuery.trim()) return;
		resolving = true;
		errorMsg = '';
		statusBanner = '';
		try {
			resolveResult = await resolveCanonicalKeyword({
				query: lookupQuery.trim(),
				lang: lookupLang.trim() || uiLang(),
				top_k: 8
			});
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			resolving = false;
		}
	}

	async function handlePickCandidate(termId: string) {
		errorMsg = '';
		statusBanner = '';
		try {
			const res = await pickCanonicalKeywordCandidate({
				term_id: termId,
				entered_text: lookupQuery.trim(),
				lang: lookupLang.trim() || uiLang(),
				add_alias: addAliasOptIn
			});
			statusBanner = res.alias_added
				? m.okw_status_picked_alias({ label: res.keyword.display_label || res.keyword.term_id })
				: m.okw_status_picked({ label: res.keyword.display_label || res.keyword.term_id });
			resolveResult = null;
			await loadKeywordDetail(res.keyword.term_id);
			await loadKeywords();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleCreateKeyword(directApprove: boolean) {
		if (!lookupQuery.trim()) return;
		errorMsg = '';
		statusBanner = '';
		try {
			const res = await createCanonicalKeyword({
				label: lookupQuery.trim(),
				lang: lookupLang.trim() || uiLang(),
				direct_approve: directApprove,
				candidate_matches: resolveResult?.candidates ?? []
			});
			statusBanner = res.created
				? m.okw_status_created({ label: res.keyword.display_label || res.keyword.term_id })
				: m.okw_status_reused({ label: res.keyword.display_label || res.keyword.term_id });
			resolveResult = null;
			lookupQuery = '';
			await loadKeywordDetail(res.keyword.term_id);
			await loadKeywords();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	// Label languages from config [languages], for the label "Lang" pulldown.
	let labelLangs = $state<string[]>([]);

	function addLabelRow() {
		editLabels = [
			...editLabels,
			{ label: '', lang: defaultLabelLang(labelLangs), label_role: 'altLabel' }
		];
	}

	function removeLabelRow(idx: number) {
		editLabels = editLabels.filter((_, i) => i !== idx);
	}

	async function handleSaveEdits() {
		if (!selectedKeyword) return;
		saving = true;
		errorMsg = '';
		statusBanner = '';
		try {
			const updated = await updateCanonicalKeyword(selectedKeyword.term_id, {
				labels: editLabels.filter((l) => l.label.trim() !== ''),
				definition: editDefinition,
				scope_note: editScopeNote
			});
			selectedKeyword = updated;
			statusBanner = m.okw_status_saved();
			await loadKeywords();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			saving = false;
		}
	}

	async function handleApprove() {
		if (!selectedKeyword) return;
		saving = true;
		errorMsg = '';
		statusBanner = '';
		try {
			const updated = await approveCanonicalKeyword(selectedKeyword.term_id, {
				labels: editLabels.filter((l) => l.label.trim() !== ''),
				definition: editDefinition,
				scope_note: editScopeNote
			});
			selectedKeyword = updated;
			statusBanner = m.okw_status_approved();
			await loadKeywords();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			saving = false;
		}
	}

	function openMergeDialog(ev: MouseEvent, prefillTarget = '') {
		mergeTargetId = prefillTarget;
		mergeReason = '';
		mergeAnchor = (ev.currentTarget as HTMLElement).getBoundingClientRect();
	}

	async function confirmMerge() {
		if (!selectedKeyword || !mergeTargetId.trim()) return;
		saving = true;
		errorMsg = '';
		statusBanner = '';
		try {
			const target = await mergeCanonicalKeyword(selectedKeyword.term_id, {
				target_term_id: mergeTargetId.trim(),
				reason: mergeReason.trim()
			});
			mergeDialog?.close();
			mergeAnchor = undefined;
			statusBanner = m.okw_status_merged({ target: target.display_label || target.term_id });
			await loadKeywordDetail(target.term_id);
			await loadKeywords();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			saving = false;
		}
	}

	function openRejectDialog(ev: MouseEvent) {
		rejectTargetStatus = selectedKeyword?.status === 'approved' ? 'deprecated' : 'rejected';
		rejectUnlink = false;
		rejectRemapId = '';
		rejectReason = '';
		rejectAnchor = (ev.currentTarget as HTMLElement).getBoundingClientRect();
	}

	async function confirmReject() {
		if (!selectedKeyword) return;
		saving = true;
		errorMsg = '';
		statusBanner = '';
		try {
			const updated = await rejectCanonicalKeyword(selectedKeyword.term_id, {
				target_status: rejectTargetStatus,
				unlink_assignments: rejectUnlink,
				remap_to_term_id: rejectRemapId.trim() || undefined,
				reason: rejectReason.trim()
			});
			rejectDialog?.close();
			rejectAnchor = undefined;
			selectedKeyword = updated;
			statusBanner = m.okw_status_rejected({ status: statusLabel(updated.status) });
			await loadKeywords();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			saving = false;
		}
	}

	async function handleOverrideAutoLink(
		id: number,
		action: 'confirm' | 'unlink',
		addAlias = false
	) {
		errorMsg = '';
		statusBanner = '';
		try {
			await overrideKeywordSemanticAutoLink(id, {
				action,
				add_alias_on_target: addAlias,
				lang: uiLang()
			});
			statusBanner = m.okw_status_link_updated();
			await loadAutoLinks();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	function switchTab(tab: TabKey) {
		activeTab = tab;
		if (tab === 'auto-links') {
			void loadAutoLinks();
		} else {
			void loadKeywords(true);
		}
	}

	onMount(() => {
		void loadLabelLangs().then((langs) => (labelLangs = langs));
		if (activeTab === 'auto-links') {
			void loadAutoLinks();
		} else {
			void loadKeywords();
		}
	});
</script>

<div
	class="flex h-full flex-col gap-3 overflow-auto p-4 select-text"
	style="background: {pageBg}; color: {textPrimary};"
>
	<!-- Header -->
	<div class="flex flex-wrap items-center justify-between gap-2">
		<div>
			<div class="flex items-center gap-2">
				<h1 class="text-lg font-semibold">{m.okw_title()}</h1>
				{#if tenantId}
					<span
						class="rounded px-2 py-0.5 text-xs font-medium"
						style="background: {surface2}; color: {textSecondary};"
					>
						{m.okw_tenant_badge({ tenant: tenantId })}
					</span>
				{/if}
			</div>
			<p class="text-xs" style="color: {textSecondary};">{m.okw_subtitle()}</p>
		</div>

		<div class="flex items-center gap-2">
			<button
				type="button"
				class="inline-flex items-center gap-1.5 rounded-md border px-3 py-1.5 text-xs font-medium"
				style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
				onclick={() => (activeTab === 'auto-links' ? loadAutoLinks() : loadKeywords())}
			>
				<RefreshCwIcon class="h-3.5 w-3.5" />
				{m.okw_btn_refresh()}
			</button>
		</div>
	</div>

	{#if errorMsg}
		<div
			class="rounded-md border px-3 py-2 text-xs"
			style="background: rgba(239,68,68,0.12); border-color: rgba(239,68,68,0.4); color: #F87171;"
		>
			{errorMsg}
		</div>
	{/if}
	{#if statusBanner}
		<div
			class="rounded-md border px-3 py-2 text-xs"
			style="background: rgba(16,185,129,0.12); border-color: rgba(16,185,129,0.4); color: #10B981;"
		>
			{statusBanner}
		</div>
	{/if}

	<!-- Interactive Lookup / Propose Bar -->
	<div class="rounded-lg border p-3" style="background: {cardBg}; border-color: {borderColor};">
		<div class="mb-2 text-xs font-semibold" style="color: {textSecondary};">
			{m.okw_lookup_title()}
		</div>
		<div class="flex flex-wrap items-center gap-2">
			<input
				type="text"
				bind:value={lookupQuery}
				placeholder={m.okw_lookup_placeholder()}
				class="min-w-64 flex-1 rounded-md border px-3 py-1.5 text-sm outline-none"
				style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
				onkeydown={(e) => e.key === 'Enter' && handleResolve()}
			/>
			<select
				bind:value={lookupLang}
				aria-label={m.okw_lookup_lang_label()}
				class="w-44 rounded-md border px-2.5 py-1.5 text-sm outline-none"
				style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
			>
				{#each labelLangOptions(labelLangs, lookupLang) as opt (opt.code)}
					<option value={opt.code}>{opt.text}</option>
				{/each}
			</select>
			<button
				type="button"
				class="inline-flex items-center gap-1.5 rounded-md px-3.5 py-1.5 text-xs font-medium text-white"
				style="background: {accent};"
				disabled={resolving || !lookupQuery.trim()}
				onclick={handleResolve}
			>
				<SearchIcon class="h-3.5 w-3.5" />
				{resolving ? m.okw_btn_resolving() : m.okw_btn_resolve()}
			</button>
		</div>

		{#if resolveResult}
			<div
				class="mt-3 flex flex-col gap-2 rounded-md border p-3"
				style="background: {surface2}; border-color: {borderColor};"
			>
				<div class="flex flex-wrap items-center justify-between gap-2 text-xs">
					<span class="font-medium">
						{#if resolveResult.resolution === 'exact_unique'}
							{m.okw_exact_unique_notice()}
						{:else if resolveResult.resolution === 'exact_homonyms'}
							{m.okw_exact_homonyms_notice()}
						{:else if resolveResult.resolution === 'candidates'}
							{m.okw_candidates_notice()}
						{:else}
							{m.okw_no_match_notice()}
						{/if}
					</span>
					<button
						type="button"
						class="rounded p-1"
						aria-label={m.okw_dialog_cancel()}
						onclick={() => (resolveResult = null)}
					>
						<XIcon class="h-3.5 w-3.5" />
					</button>
				</div>

				{#if resolveResult.resolution === 'candidates'}
					<label class="inline-flex items-center gap-2 text-xs" style="color: {textSecondary};">
						<input type="checkbox" bind:checked={addAliasOptIn} />
						<span>{m.okw_opt_in_alias()}</span>
					</label>
				{/if}

				{#each resolveResult.exact_matches ?? resolveResult.candidates ?? [] as cand}
					<div
						class="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2"
						style="background: {cardBg}; border-color: {borderColor};"
					>
						<div class="min-w-0 flex-1">
							<div class="flex flex-wrap items-center gap-2">
								<span class="text-sm font-medium">{cand.pref_label || cand.term_id}</span>
								<span
									class="rounded px-1.5 py-0.5 text-[11px] font-medium"
									style={statusBadgeStyle(cand.status)}
								>
									{statusLabel(cand.status)}
								</span>
								<span class="text-[11px]" style="color: {textSecondary};">
									{m.okw_score_badge({ score: Math.round(cand.score * 100) + '%' })}
								</span>
							</div>
							{#if cand.matched_label && cand.matched_label !== cand.pref_label}
								<div class="text-xs" style="color: {textSecondary};">
									{m.okw_matched_via({ role: cand.matched_label_role, label: cand.matched_label })}
								</div>
							{/if}
							{#if cand.definition}
								<div class="text-xs" style="color: {textSecondary};">{cand.definition}</div>
							{/if}
						</div>
						<button
							type="button"
							class="rounded-md border px-2.5 py-1 text-xs font-medium"
							style="border-color: {accent}; color: {accent};"
							onclick={() => handlePickCandidate(cand.term_id)}
						>
							{m.okw_btn_use_candidate()}
						</button>
					</div>
				{/each}

				{#if resolveResult.resolution !== 'exact_unique'}
					<div class="flex flex-wrap items-center gap-2 pt-1">
						<button
							type="button"
							class="inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium text-white"
							style="background: {accent};"
							onclick={() => handleCreateKeyword(false)}
						>
							<PlusIcon class="h-3.5 w-3.5" />
							{m.okw_btn_create_proposed()}
						</button>
						{#if isCurator}
							<button
								type="button"
								class="inline-flex items-center gap-1.5 rounded-md border px-3 py-1.5 text-xs font-medium"
								style="border-color: #10B981; color: #10B981;"
								onclick={() => handleCreateKeyword(true)}
							>
								<CheckCircle2Icon class="h-3.5 w-3.5" />
								{m.okw_btn_create_approved()}
							</button>
						{/if}
					</div>
				{/if}
			</div>
		{/if}
	</div>

	<!-- Tabs -->
	<div class="flex items-center gap-2 border-b pb-2" style="border-color: {borderColor};">
		<button
			type="button"
			class="rounded-md px-3 py-1.5 text-xs font-medium"
			style={activeTab === 'queue'
				? `background: ${accent}; color: #FFFFFF;`
				: `background: ${cardBg}; color: ${textSecondary};`}
			onclick={() => switchTab('queue')}
		>
			{m.okw_tab_queue()}
		</button>
		<button
			type="button"
			class="rounded-md px-3 py-1.5 text-xs font-medium"
			style={activeTab === 'all'
				? `background: ${accent}; color: #FFFFFF;`
				: `background: ${cardBg}; color: ${textSecondary};`}
			onclick={() => switchTab('all')}
		>
			{m.okw_tab_all()}
		</button>
		<button
			type="button"
			class="inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium"
			style={activeTab === 'auto-links'
				? `background: ${accent}; color: #FFFFFF;`
				: `background: ${cardBg}; color: ${textSecondary};`}
			onclick={() => switchTab('auto-links')}
		>
			<SparklesIcon class="h-3.5 w-3.5" />
			{m.okw_tab_auto_links()}
		</button>
	</div>

	{#if activeTab === 'auto-links'}
		<!-- Semantic Auto-Links Audit Table -->
		<div class="rounded-lg border p-3" style="background: {cardBg}; border-color: {borderColor};">
			{#if autoLinksLoading}
				<div class="py-8 text-center text-xs" style="color: {textSecondary};">
					{m.okw_btn_resolving()}
				</div>
			{:else if autoLinks.length === 0}
				<div class="py-8 text-center text-xs" style="color: {textSecondary};">
					{m.okw_auto_links_empty()}
				</div>
			{:else}
				<div class="overflow-x-auto">
					<table class="w-full text-left text-xs">
						<thead>
							<tr class="border-b" style="border-color: {borderColor}; color: {textSecondary};">
								<th class="px-2 py-2">{m.okw_auto_link_surface()}</th>
								<th class="px-2 py-2">{m.okw_auto_link_canonical()}</th>
								<th class="px-2 py-2">{m.okw_auto_link_score()}</th>
								<th class="px-2 py-2">{m.okw_auto_link_actions()}</th>
							</tr>
						</thead>
						<tbody>
							{#each autoLinks as item}
								<tr class="border-b" style="border-color: {borderColor};">
									<td class="px-2 py-2 font-medium"
										>{item.extracted_surface_text || item.topic_desc}</td
									>
									<td class="px-2 py-2">
										<div class="flex items-center gap-1.5">
											<span>{item.canonical_label || item.canonical_topic_id}</span>
											{#if item.reviewed_at}
												<span
													class="rounded px-1.5 py-0.5 text-[10px]"
													style="background: rgba(16,185,129,0.16); color: #10B981;"
												>
													{m.okw_reviewed_badge()}
												</span>
											{:else}
												<span
													class="rounded px-1.5 py-0.5 text-[10px]"
													style="background: rgba(245,158,11,0.16); color: #F59E0B;"
												>
													{m.okw_unreviewed_badge()}
												</span>
											{/if}
										</div>
									</td>
									<td class="px-2 py-2">{Math.round(item.match_score * 100)}%</td>
									<td class="px-2 py-2">
										{#if isCurator}
											<div class="flex flex-wrap items-center gap-1.5">
												<button
													type="button"
													class="rounded border px-2 py-1 text-[11px]"
													style="border-color: #10B981; color: #10B981;"
													onclick={() => handleOverrideAutoLink(item.id, 'confirm', false)}
												>
													{m.okw_btn_confirm_link()}
												</button>
												<button
													type="button"
													class="rounded border px-2 py-1 text-[11px]"
													style="border-color: {accent}; color: {accent};"
													onclick={() => handleOverrideAutoLink(item.id, 'confirm', true)}
												>
													{m.okw_btn_confirm_and_alias()}
												</button>
												<button
													type="button"
													class="rounded border px-2 py-1 text-[11px]"
													style="border-color: #EF4444; color: #EF4444;"
													onclick={() => handleOverrideAutoLink(item.id, 'unlink', false)}
												>
													{m.okw_btn_unlink()}
												</button>
											</div>
										{/if}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			{/if}
		</div>
	{:else}
		<!-- Filters -->
		<div class="flex flex-wrap items-center gap-2">
			<input
				type="text"
				bind:value={search}
				placeholder={m.okw_filter_search()}
				class="min-w-48 flex-1 rounded-md border px-3 py-1.5 text-xs outline-none"
				style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
				onkeydown={(e) => e.key === 'Enter' && loadKeywords(true)}
			/>
			{#if activeTab === 'all'}
				<select
					bind:value={statusFilter}
					aria-label={m.okw_filter_status()}
					class="rounded-md border px-2.5 py-1.5 text-xs"
					style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
					onchange={() => loadKeywords(true)}
				>
					<option value="active">{m.okw_status_active()}</option>
					<option value="all">{m.okw_status_all()}</option>
					<option value="proposed">{m.okw_status_proposed()}</option>
					<option value="approved">{m.okw_badge_approved()}</option>
					<option value="merged">{m.okw_badge_merged()}</option>
					<option value="rejected">{m.okw_badge_rejected()}</option>
					<option value="deprecated">{m.okw_status_deprecated()}</option>
				</select>
			{/if}
			<select
				bind:value={sourceFilter}
				aria-label={m.okw_filter_source()}
				class="rounded-md border px-2.5 py-1.5 text-xs"
				style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
				onchange={() => loadKeywords(true)}
			>
				<option value="">{m.okw_source_all()}</option>
				<option value="manual">{m.okw_source_manual()}</option>
				<option value="llm">{m.okw_source_llm()}</option>
				<option value="import">{m.okw_source_import()}</option>
			</select>
			<select
				bind:value={sortBy}
				aria-label={m.okw_filter_sort()}
				class="rounded-md border px-2.5 py-1.5 text-xs"
				style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
				onchange={() => loadKeywords(true)}
			>
				<option value="usage">{m.okw_sort_usage()}</option>
				<option value="candidates">{m.okw_sort_candidates()}</option>
				<option value="created_at">{m.okw_sort_created()}</option>
				<option value="updated_at">{m.okw_sort_updated()}</option>
			</select>
		</div>

		<!-- Split Pane: Topic List + Detail/Curation -->
		<div class="grid min-h-0 flex-1 grid-cols-1 gap-3 lg:grid-cols-12">
			<!-- Left list + paging -->
			<div
				class="flex min-h-0 flex-col rounded-lg border lg:col-span-5"
				style="background: {cardBg}; border-color: {borderColor};"
			>
				<div class="flex min-h-0 flex-1 flex-col gap-1.5 overflow-auto p-2">
					{#if loading}
						<div class="py-8 text-center text-xs" style="color: {textSecondary};">
							{m.okw_btn_resolving()}
						</div>
					{:else if keywords.length === 0}
						<div class="py-8 text-center text-xs" style="color: {textSecondary};">
							{m.okw_empty_list()}
						</div>
					{:else}
						{#each keywords as t}
							{@const isSelected = selectedTermId === t.term_id}
							<button
								type="button"
								aria-current={isSelected ? 'true' : undefined}
								class="w-full rounded-md border p-2.5 text-left transition"
								style={isSelected
									? `background: ${selectedRowBg}; border-color: ${accent}; box-shadow: inset 3px 0 0 ${accent};`
									: `background: transparent; border-color: ${borderColor};`}
								onclick={() => loadKeywordDetail(t.term_id)}
							>
								<div class="flex items-center justify-between gap-2">
									<span
										class="truncate text-sm {isSelected ? 'font-semibold' : 'font-medium'}"
										style={isSelected ? `color: ${accent};` : ''}
									>
										{t.display_label || t.term_id}
									</span>
									<span
										class="shrink-0 rounded px-1.5 py-0.5 text-[11px] font-medium"
										style={statusBadgeStyle(t.status)}
									>
										{statusLabel(t.status)}
									</span>
								</div>
								<div
									class="mt-1 flex flex-wrap items-center gap-2 text-[11px]"
									style="color: {textSecondary};"
								>
									<span>{t.term_id}</span>
									<span>·</span>
									<span>{m.okw_usage_count({ count: String(t.usage_count) })}</span>
									{#if (t.candidate_matches?.length ?? 0) > 0}
										<span>·</span>
										<span style="color: #F59E0B;">
											{m.okw_candidates_count({ count: String(t.candidate_matches?.length ?? 0) })}
										</span>
									{/if}
								</div>
							</button>
						{/each}
					{/if}
				</div>

				<!-- Paging Control -->
				<div
					class="flex flex-wrap items-center justify-between gap-2 border-t px-2.5 py-2 text-xs"
					style="border-color: {borderColor}; background: {surface2};"
				>
					<div class="flex items-center gap-2">
						<label class="inline-flex items-center gap-1.5" style="color: {textSecondary};">
							<span>{m.okw_page_size()}</span>
							<select
								value={pageSize}
								aria-label={m.okw_page_size()}
								class="rounded border px-1.5 py-0.5 text-xs"
								style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
								onchange={handlePageSizeChange}
							>
								{#each PAGE_SIZES as sz}
									<option value={sz}>{sz}</option>
								{/each}
							</select>
						</label>
						<span style="color: {textSecondary};">
							{m.okw_page_summary({
								start: String(pageStart),
								end: String(pageEnd),
								total: String(total)
							})}
						</span>
					</div>
					<div class="flex items-center gap-1">
						<button
							type="button"
							class="rounded border px-2 py-0.5 text-xs disabled:opacity-40"
							style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
							disabled={loading || page <= 1}
							onclick={() => goToPage(1)}
						>
							{m.okw_page_first()}
						</button>
						<button
							type="button"
							class="rounded border px-2 py-0.5 text-xs disabled:opacity-40"
							style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
							disabled={loading || page <= 1}
							onclick={() => goToPage(page - 1)}
						>
							{m.okw_page_prev()}
						</button>
						<span class="px-1.5 text-[11px]" style="color: {textSecondary};">
							{m.okw_page_of({ page: String(page), totalPages: String(totalPages) })}
						</span>
						<button
							type="button"
							class="rounded border px-2 py-0.5 text-xs disabled:opacity-40"
							style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
							disabled={loading || page >= totalPages}
							onclick={() => goToPage(page + 1)}
						>
							{m.okw_page_next()}
						</button>
						<button
							type="button"
							class="rounded border px-2 py-0.5 text-xs disabled:opacity-40"
							style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
							disabled={loading || page >= totalPages}
							onclick={() => goToPage(totalPages)}
						>
							{m.okw_page_last()}
						</button>
					</div>
				</div>
			</div>

			<!-- Right detail & curation panel -->
			<div
				class="flex flex-col gap-3 overflow-auto rounded-lg border p-4 lg:col-span-7"
				style="background: {cardBg}; border-color: {borderColor};"
			>
				{#if !selectedKeyword}
					<div class="py-12 text-center text-xs" style="color: {textSecondary};">
						{m.okw_select_prompt()}
					</div>
				{:else}
					<div class="flex flex-wrap items-start justify-between gap-2">
						<div>
							<div class="flex items-center gap-2">
								<h2 class="text-base font-semibold">
									{selectedKeyword.display_label || selectedKeyword.term_id}
								</h2>
								<span
									class="rounded px-2 py-0.5 text-xs font-medium"
									style={statusBadgeStyle(selectedKeyword.status)}
								>
									{statusLabel(selectedKeyword.status)}
								</span>
							</div>
							<div class="mt-0.5 text-xs" style="color: {textSecondary};">
								{m.okw_field_term_id()}: <code>{selectedKeyword.term_id}</code> · {m.okw_usage_count(
									{ count: String(selectedKeyword.usage_count) }
								)}
							</div>
						</div>

						{#if isCurator && (selectedKeyword.status === 'proposed' || selectedKeyword.status === 'approved')}
							<div class="flex flex-wrap items-center gap-1.5">
								<button
									type="button"
									class="inline-flex items-center gap-1 rounded-md border px-2.5 py-1.5 text-xs font-medium"
									style="border-color: {borderColor}; color: {textPrimary};"
									disabled={saving}
									onclick={handleSaveEdits}
								>
									<SaveIcon class="h-3.5 w-3.5" />
									{m.okw_btn_save()}
								</button>
								{#if selectedKeyword.status === 'proposed'}
									<button
										type="button"
										class="inline-flex items-center gap-1 rounded-md px-2.5 py-1.5 text-xs font-medium text-white"
										style="background: #10B981;"
										disabled={saving}
										onclick={handleApprove}
									>
										<CheckCircle2Icon class="h-3.5 w-3.5" />
										{m.okw_btn_approve()}
									</button>
								{/if}
								<button
									type="button"
									class="inline-flex items-center gap-1 rounded-md border px-2.5 py-1.5 text-xs font-medium"
									style="border-color: {accent}; color: {accent};"
									disabled={saving}
									onclick={(e) => openMergeDialog(e)}
								>
									<GitMergeIcon class="h-3.5 w-3.5" />
									{m.okw_btn_merge()}
								</button>
								<button
									type="button"
									class="inline-flex items-center gap-1 rounded-md border px-2.5 py-1.5 text-xs font-medium"
									style="border-color: #EF4444; color: #EF4444;"
									disabled={saving}
									onclick={(e) => openRejectDialog(e)}
								>
									<BanIcon class="h-3.5 w-3.5" />
									{m.okw_btn_reject()}
								</button>
							</div>
						{/if}
					</div>

					{#if selectedKeyword.status === 'proposed'}
						<div
							class="rounded-md border px-3 py-2 text-xs"
							style="background: rgba(245,158,11,0.10); border-color: rgba(245,158,11,0.35); color: #F59E0B;"
						>
							{m.okw_proposed_banner()}
						</div>
					{:else if selectedKeyword.status === 'merged' && selectedKeyword.redirect_target_id}
						<div
							class="rounded-md border px-3 py-2 text-xs"
							style="background: rgba(99,102,241,0.10); border-color: rgba(99,102,241,0.35); color: {accent};"
						>
							{m.okw_merged_banner({ target: selectedKeyword.redirect_target_id })}
						</div>
					{/if}

					<!-- Multi-lingual labels editor -->
					<div class="flex flex-col gap-2">
						<div class="flex items-center justify-between">
							<span class="text-xs font-semibold" style="color: {textSecondary};"
								>{m.okw_labels_heading()}</span
							>
							{#if selectedKeyword.status !== 'merged'}
								<button
									type="button"
									class="inline-flex items-center gap-1 rounded border px-2 py-1 text-[11px]"
									style="border-color: {borderColor}; color: {textPrimary};"
									onclick={addLabelRow}
								>
									<PlusIcon class="h-3 w-3" />
									{m.okw_btn_add_label()}
								</button>
							{/if}
						</div>

						{#each editLabels as lbl, idx}
							<div class="flex flex-wrap items-center gap-2">
								<select
									bind:value={lbl.label_role}
									class="rounded border px-2 py-1 text-xs"
									style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
								>
									<option value="prefLabel">{m.okw_role_pref()}</option>
									<option value="altLabel">{m.okw_role_alt()}</option>
									<option value="hiddenLabel">{m.okw_role_hidden()}</option>
								</select>
								<select
									bind:value={lbl.lang}
									aria-label={m.okw_label_lang_ph()}
									class="w-44 rounded border px-2 py-1 text-xs"
									style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
								>
									{#each labelLangOptions(labelLangs, lbl.lang) as opt (opt.code)}
										<option value={opt.code}>{opt.text}</option>
									{/each}
								</select>
								<input
									type="text"
									bind:value={lbl.label}
									placeholder={m.okw_label_text_ph()}
									class="min-w-40 flex-1 rounded border px-2.5 py-1 text-xs"
									style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
								/>
								<button
									type="button"
									class="rounded p-1"
									style="color: #EF4444;"
									aria-label={m.okw_btn_remove_label()}
									onclick={() => removeLabelRow(idx)}
								>
									<Trash2Icon class="h-3.5 w-3.5" />
								</button>
							</div>
						{/each}
					</div>

					<!-- Definition & Scope Note -->
					<div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
						<label class="flex flex-col gap-1 text-xs">
							<span style="color: {textSecondary};">{m.okw_field_definition()}</span>
							<textarea
								rows="2"
								bind:value={editDefinition}
								placeholder={m.okw_field_definition_ph()}
								class="rounded-md border p-2 text-xs outline-none"
								style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
							></textarea>
						</label>
						<label class="flex flex-col gap-1 text-xs">
							<span style="color: {textSecondary};">{m.okw_field_scope_note()}</span>
							<textarea
								rows="2"
								bind:value={editScopeNote}
								placeholder={m.okw_field_scope_note_ph()}
								class="rounded-md border p-2 text-xs outline-none"
								style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
							></textarea>
						</label>
					</div>

					<!-- Candidate duplicate hints -->
					{#if (selectedKeyword.candidate_matches?.length ?? 0) > 0}
						<div class="flex flex-col gap-1.5">
							<span class="text-xs font-semibold" style="color: {textSecondary};"
								>{m.okw_hints_heading()}</span
							>
							{#each selectedKeyword.candidate_matches ?? [] as hint}
								<div
									class="flex items-center justify-between gap-2 rounded border px-2.5 py-1.5 text-xs"
									style="background: {surface2}; border-color: {borderColor};"
								>
									<div>
										<span class="font-medium">{hint.pref_label || hint.term_id}</span>
										<span class="ml-1.5" style="color: {textSecondary};">({hint.term_id})</span>
									</div>
									{#if isCurator && selectedKeyword.status !== 'merged'}
										<button
											type="button"
											class="rounded border px-2 py-0.5 text-[11px]"
											style="border-color: {accent}; color: {accent};"
											onclick={(e) => openMergeDialog(e, hint.term_id)}
										>
											{m.okw_btn_merge_into()}
										</button>
									{/if}
								</div>
							{/each}
						</div>
					{/if}

					<!-- Revision History -->
					<div class="flex flex-col gap-1.5 border-t pt-3" style="border-color: {borderColor};">
						<span class="text-xs font-semibold" style="color: {textSecondary};"
							>{m.okw_revisions_heading()}</span
						>
						{#if (selectedKeyword.revisions?.length ?? 0) === 0}
							<div class="text-xs" style="color: {textSecondary};">{m.okw_no_revisions()}</div>
						{:else}
							<div class="flex flex-col gap-1">
								{#each selectedKeyword.revisions ?? [] as rev}
									<div
										class="flex flex-wrap items-center justify-between gap-2 rounded px-2 py-1 text-xs"
										style="background: {surface2};"
									>
										<div>
											<span class="font-medium">{rev.action}</span>
											{#if rev.actor}
												<span style="color: {textSecondary};"> · {rev.actor}</span>
											{/if}
											{#if rev.reason}
												<span style="color: {textSecondary};"> — {rev.reason}</span>
											{/if}
										</div>
										<span class="text-[11px]" style="color: {textSecondary};">
											{new Date(rev.created_at).toLocaleString()}
										</span>
									</div>
								{/each}
							</div>
						{/if}
					</div>
				{/if}
			</div>
		</div>
	{/if}
</div>

<!-- Movable Merge Dialog -->
{#if mergeAnchor}
	<dialog
		bind:this={mergeDialog}
		aria-labelledby={mergeTitleId}
		onclose={() => (mergeAnchor = undefined)}
		class="fixed m-0 max-w-[90vw] min-w-85 resize overflow-auto rounded-lg border p-0 shadow-xl select-text"
		style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
	>
		<header
			use:movableDialog={mergeAnchor}
			class="flex cursor-move items-center justify-between border-b px-4 py-2.5"
			style="touch-action: none; border-color: {borderColor}; background: {surface2};"
		>
			<h3 id={mergeTitleId} class="text-sm font-semibold">{m.okw_dialog_merge_title()}</h3>
			<button type="button" aria-label={m.okw_dialog_cancel()} onclick={() => mergeDialog?.close()}>
				<XIcon class="h-4 w-4" />
			</button>
		</header>
		<div class="flex flex-col gap-3 p-4 text-xs">
			<p style="color: {textSecondary};">{m.okw_dialog_merge_desc()}</p>
			<label class="flex flex-col gap-1">
				<span>{m.okw_dialog_target_label()}</span>
				<input
					type="text"
					bind:value={mergeTargetId}
					placeholder={m.okw_dialog_target_ph()}
					class="rounded border px-2.5 py-1.5"
					style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span>{m.okw_dialog_reason_label()}</span>
				<input
					type="text"
					bind:value={mergeReason}
					placeholder={m.okw_dialog_reason_ph()}
					class="rounded border px-2.5 py-1.5"
					style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
				/>
			</label>
			<div class="flex justify-end gap-2 pt-1">
				<button
					type="button"
					class="rounded border px-3 py-1.5"
					style="border-color: {borderColor};"
					onclick={() => mergeDialog?.close()}
				>
					{m.okw_dialog_cancel()}
				</button>
				<button
					type="button"
					class="rounded px-3 py-1.5 font-medium text-white"
					style="background: {accent};"
					disabled={saving || !mergeTargetId.trim()}
					onclick={confirmMerge}
				>
					{m.okw_dialog_confirm_merge()}
				</button>
			</div>
		</div>
	</dialog>
{/if}

<!-- Movable Reject / Deprecate Dialog -->
{#if rejectAnchor}
	<dialog
		bind:this={rejectDialog}
		aria-labelledby={rejectTitleId}
		onclose={() => (rejectAnchor = undefined)}
		class="fixed m-0 max-w-[90vw] min-w-85 resize overflow-auto rounded-lg border p-0 shadow-xl select-text"
		style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
	>
		<header
			use:movableDialog={rejectAnchor}
			class="flex cursor-move items-center justify-between border-b px-4 py-2.5"
			style="touch-action: none; border-color: {borderColor}; background: {surface2};"
		>
			<h3 id={rejectTitleId} class="text-sm font-semibold">{m.okw_dialog_reject_title()}</h3>
			<button
				type="button"
				aria-label={m.okw_dialog_cancel()}
				onclick={() => rejectDialog?.close()}
			>
				<XIcon class="h-4 w-4" />
			</button>
		</header>
		<div class="flex flex-col gap-3 p-4 text-xs">
			<label class="flex flex-col gap-1">
				<span>{m.okw_dialog_reject_status()}</span>
				<select
					bind:value={rejectTargetStatus}
					class="rounded border px-2.5 py-1.5"
					style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
				>
					<option value="rejected">{m.okw_badge_rejected()}</option>
					<option value="deprecated">{m.okw_status_deprecated()}</option>
				</select>
			</label>
			<label class="inline-flex items-center gap-2">
				<input type="checkbox" bind:checked={rejectUnlink} />
				<span>{m.okw_dialog_unlink_label()}</span>
			</label>
			<label class="flex flex-col gap-1">
				<span>{m.okw_dialog_remap_label()}</span>
				<input
					type="text"
					bind:value={rejectRemapId}
					placeholder={m.okw_dialog_target_ph()}
					class="rounded border px-2.5 py-1.5"
					style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span>{m.okw_dialog_reason_label()}</span>
				<input
					type="text"
					bind:value={rejectReason}
					placeholder={m.okw_dialog_reason_ph()}
					class="rounded border px-2.5 py-1.5"
					style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
				/>
			</label>
			<div class="flex justify-end gap-2 pt-1">
				<button
					type="button"
					class="rounded border px-3 py-1.5"
					style="border-color: {borderColor};"
					onclick={() => rejectDialog?.close()}
				>
					{m.okw_dialog_cancel()}
				</button>
				<button
					type="button"
					class="rounded px-3 py-1.5 font-medium text-white"
					style="background: #EF4444;"
					disabled={saving}
					onclick={confirmReject}
				>
					{m.okw_dialog_confirm_reject()}
				</button>
			</div>
		</div>
	</dialog>
{/if}
