<script module lang="ts">
	type TabKey = 'queue' | 'all' | 'auto-links';
	type DetailTabKey = 'details' | 'relations';

	// Persists filters, active tab, lookup query, and selected topic across menu navigation.
	const persistedState = {
		activeTab: 'queue' as TabKey,
		reviewFilter: 'semantic',
		reviewOffset: 0,
		tenant: '',
		reviewSearch: '',
		targets: {} as Record<number, string>,
		detailTab: 'details' as DetailTabKey,
		search: '',
		statusFilter: 'active',
		sourceFilter: '',
		sortBy: 'usage',
		selectedTermId: '',
		lookupQuery: '',
		lookupLang: 'en',
		addAliasOptIn: true,
		artifactTypeFilter: '',
		includeNarrower: false,
		relationFamilyFilter: '',
		blendedRelations: true,
		leftColPct: 25,
		rightColPct: 33
	};
</script>

<script lang="ts">
	import { onDestroy, onMount, type Snippet } from 'svelte';
	import NameValueVisualizer from '$lib/components/shared-ui/name-value/name-value-visualizer.svelte';
	import MarkdownViewer from '$lib/components/shared-ui/markdown-viewer/markdown-viewer.svelte';
	import RichTextEditor from '$lib/components/shared-ui/rich-text-editor/RichTextEditor.svelte';
	import { isMarkdownContent } from '$lib/components/home3/research-diary-markdown';
	import { listKnowledgeStores } from '$lib/services/kbService';
	import { m } from '$lib/paraglide/messages.js';
	import { getLocale } from '$lib/paraglide/runtime';
	import { defaultLabelLang, labelLangOptions, loadLabelLangs } from './ontology-label-langs';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import {
		listCanonicalTopics,
		selectTopicTenant,
		getCanonicalTopic,
		resolveCanonicalTopic,
		pickCanonicalTopicCandidate,
		createCanonicalTopic,
		updateCanonicalTopic,
		approveCanonicalTopic,
		mergeCanonicalTopic,
		getTopicArtifactDetail,
		type TopicArtifactDetail,
		rejectCanonicalTopic,
		listSemanticAutoLinks,
		overrideSemanticAutoLink,
		listTopicArtifacts,
		updateTopicArtifactLink,
		listTopicRelations,
		createTopicRelation,
		updateTopicRelation,
		deleteTopicRelation,
		recomputeTopicRelations,
		recordTopicInteractionEvent,
		type CanonicalTopic,
		type LabelInput,
		type ResolveTopicResult,
		type SemanticAutoLinkItem,
		type TopicArtifactLink,
		type TopicArtifactFacet,
		type TopicRelationItem
	} from '$lib/services/ontologyTopicsService';
	import SearchIcon from '@lucide/svelte/icons/search';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import CheckCircle2Icon from '@lucide/svelte/icons/check-circle-2';
	import GitMergeIcon from '@lucide/svelte/icons/git-merge';
	import BanIcon from '@lucide/svelte/icons/ban';
	import SaveIcon from '@lucide/svelte/icons/save';
	import SparklesIcon from '@lucide/svelte/icons/sparkles';
	import Trash2Icon from '@lucide/svelte/icons/trash-2';
	import PencilIcon from '@lucide/svelte/icons/pencil';
	import XIcon from '@lucide/svelte/icons/x';

	let {
		darkMode = true,
		onArtifactDetailsChange
	}: {
		darkMode: boolean;
		// Shows the clicked artifact in the dashboard's right panel (null clears it).
		onArtifactDetailsChange?: (details: Snippet | null) => void;
	} = $props();

	let pageBg = $derived(darkMode ? '#141824' : '#F4F6FA');
	let cardBg = $derived(darkMode ? '#1C2131' : '#FFFFFF');
	let surface2 = $derived(darkMode ? '#23293D' : '#EEF1F6');
	let borderColor = $derived(darkMode ? '#2E364F' : '#DCE1EB');
	let accent = $derived(darkMode ? '#818CF8' : '#4F46E5');
	let textPrimary = $derived(darkMode ? '#E5E9F2' : '#111827');
	let textSecondary = $derived(darkMode ? '#9BA6BF' : '#525E75');
	let inputBg = $derived(darkMode ? '#131824' : '#F9FAFB');

	// Navigation-preserved state
	let activeTab = $state<TabKey>(persistedState.activeTab);
	let detailTab = $state<DetailTabKey>(
		persistedState.detailTab === 'relations' ? 'relations' : 'details'
	);
	let search = $state(persistedState.search);
	let statusFilter = $state(persistedState.statusFilter);
	let sourceFilter = $state(persistedState.sourceFilter);
	let sortBy = $state(persistedState.sortBy);
	let selectedTermId = $state(persistedState.selectedTermId);
	let lookupQuery = $state(persistedState.lookupQuery);
	let lookupLang = $state(persistedState.lookupLang);
	let addAliasOptIn = $state(persistedState.addAliasOptIn);
	let artifactTypeFilter = $state(persistedState.artifactTypeFilter);
	let includeNarrower = $state(persistedState.includeNarrower);
	let relationFamilyFilter = $state(persistedState.relationFamilyFilter);
	let blendedRelations = $state(persistedState.blendedRelations);
	let leftColPct = $state(persistedState.leftColPct);
	let rightColPct = $state(persistedState.rightColPct);
	let splitPaneEl = $state<HTMLDivElement | null>(null);
	let activeResizer = $state<'left' | 'right' | null>(null);

	$effect(() => {
		persistedState.activeTab = activeTab;
		persistedState.reviewSearch = reviewSearch;
		persistedState.targets = targetById;
		persistedState.reviewFilter = reviewFilter;
		persistedState.reviewOffset = reviewOffset;
		persistedState.tenant = tenantId;
		persistedState.detailTab = detailTab;
		persistedState.search = search;
		persistedState.statusFilter = statusFilter;
		persistedState.sourceFilter = sourceFilter;
		persistedState.sortBy = sortBy;
		persistedState.selectedTermId = selectedTermId;
		persistedState.lookupQuery = lookupQuery;
		persistedState.lookupLang = lookupLang;
		persistedState.addAliasOptIn = addAliasOptIn;
		persistedState.leftColPct = leftColPct;
		persistedState.rightColPct = rightColPct;
		persistedState.artifactTypeFilter = artifactTypeFilter;
		persistedState.includeNarrower = includeNarrower;
		persistedState.relationFamilyFilter = relationFamilyFilter;
		persistedState.blendedRelations = blendedRelations;
	});

	let topics = $state<CanonicalTopic[]>([]);
	let total = $state(0);
	let isCurator = $state(false);
	let tenantId = $state(persistedState.tenant);
	let tenants = $state<string[]>([]);
	let reviewFilter = $state(persistedState.reviewFilter);
	let reviewOffset = $state(persistedState.reviewOffset);
	let targetById = $state<Record<number, string>>(persistedState.targets);
	let reviewSearch = $state(persistedState.reviewSearch);
	let choices = $state<CanonicalTopic[]>([]);
	let reviewRequest = 0;
	let loading = $state(false);
	let errorMsg = $state('');
	let statusBanner = $state('');

	let selectedTopic = $state<CanonicalTopic | null>(null);
	let editLabels = $state<LabelInput[]>([]);
	let editDefinition = $state('');
	let editScopeNote = $state('');
	let saving = $state(false);
	let editingTitle = $state(false);

	// Artifact shown in the right panel.
	let selectedArtifactKey = $state('');
	let artifactDetail = $state<TopicArtifactDetail | null>(null);
	let artifactLoading = $state(false);
	let artifactError = $state('');

	const artifactFieldLabels: Record<string, () => string> = {
		diary_type: m.otop_art_f_diary_type,
		status: m.otop_art_f_status,
		summary: m.otop_art_f_summary,
		updated_at: m.otop_art_f_updated_at,
		doc_no: m.otop_art_f_doc_no,
		type: m.otop_art_f_type,
		source: m.otop_art_f_source,
		file_name: m.otop_art_f_file_name,
		publish_date: m.otop_art_f_publish_date,
		summary_level: m.otop_art_f_summary_level,
		language: m.otop_art_f_language,
		summary_text: m.otop_art_f_summary_text,
		summary_text_en: m.otop_art_f_summary_text_en,
		canonical_name: m.otop_art_f_canonical_name,
		manufacturer: m.otop_art_f_manufacturer,
		brand: m.otop_art_f_brand,
		model_number: m.otop_art_f_model_number,
		part_number: m.otop_art_f_part_number,
		evidence_quote: m.otop_art_f_evidence_quote,
		confidence: m.otop_art_f_confidence,
		descriptive_name_en: m.otop_art_f_descriptive_name_en,
		semantic_projection: m.otop_art_f_semantic_projection,
		semantic_projection_en: m.otop_art_f_semantic_projection_en,
		secondary_label: m.otop_art_f_secondary_label,
		source_title: m.otop_art_f_source_title,
		snippet_basis: m.otop_art_f_snippet_basis
	};

	// The agent doc body is shown by a document viewer below the fields.
	const artifactBody = $derived(
		artifactDetail?.artifact_type === 'agent_doc'
			? (artifactDetail.fields.find((f) => f.name === 'content')?.value ?? '')
			: ''
	);
	const artifactFields = $derived(
		artifactDetail
			? [
					{
						key: 'type',
						label: m.otop_art_f_artifact_type(),
						values: [{ text: artifactDetail.artifact_type, mono: true }]
					},
					{
						key: 'id',
						label: m.otop_art_f_artifact_id(),
						values: [{ text: artifactDetail.artifact_id, mono: true }]
					},
					{
						key: 'record',
						label: m.otop_art_f_record(),
						values: [artifactDetail.input_record_id ? String(artifactDetail.input_record_id) : null]
					},
					...artifactDetail.fields
						.filter((f) => !(artifactDetail?.artifact_type === 'agent_doc' && f.name === 'content'))
						.map((f) => ({
							key: f.name,
							label: artifactFieldLabels[f.name]?.() ?? f.name,
							values: [f.value]
						}))
				]
			: []
	);

	async function openArtifact(art: TopicArtifactLink) {
		const key = `${art.artifact_type}:${art.artifact_id}`;
		selectedArtifactKey = key;
		artifactDetail = null;
		artifactError = '';
		artifactLoading = true;
		try {
			const detail = await getTopicArtifactDetail(art.artifact_type, art.artifact_id);
			if (selectedArtifactKey === key) artifactDetail = detail;
		} catch (e) {
			if (selectedArtifactKey === key) artifactError = e instanceof Error ? e.message : String(e);
		} finally {
			if (selectedArtifactKey === key) artifactLoading = false;
		}
	}

	$effect(() => {
		onArtifactDetailsChange?.(selectedArtifactKey ? (artifactPanel as unknown as Snippet) : null);
	});
	onDestroy(() => onArtifactDetailsChange?.(null));
	let titleDraft = $state('');

	// Duplicate-hint merges are staged here and carried out by Save Changes.
	// this_to_current: the hint topic merges into the selected topic.
	// current_to_this: the selected topic merges into the hint topic.
	type PendingMerge = { term_id: string; direction: 'this_to_current' | 'current_to_this' };
	let pendingMerges = $state<PendingMerge[]>([]);
	let savedFields = $state('');
	const fieldsDirty = $derived(
		JSON.stringify([editLabels, editDefinition, editScopeNote]) !== savedFields
	);
	const hasUnsavedChanges = $derived(fieldsDirty || pendingMerges.length > 0);

	let unsavedDialog = $state<HTMLDialogElement>();
	let unsavedNextTermId = $state<string | null>(null);

	// Interactive resolution panel state
	let resolving = $state(false);
	let resolveResult = $state<ResolveTopicResult | null>(null);

	// Semantic auto-links tab state
	let autoLinks = $state<SemanticAutoLinkItem[]>([]);
	let autoLinksTotal = $state(0);
	let autoLinksLoading = $state(false);

	// Topic Artifacts Collection & Related Topics state (20261211-03-rqmt)
	let topicArtifacts = $state<TopicArtifactLink[]>([]);
	let topicArtifactFacets = $state<TopicArtifactFacet[]>([]);
	let topicArtifactsTotal = $state(0);
	let topicArtifactsLoading = $state(false);

	let topicRelations = $state<TopicRelationItem[]>([]);
	let topicRelationsLoading = $state(false);
	let recomputingRelations = $state(false);

	// Movable dialogs (Merge / Reject / Add Relation)
	const dialogUid = $props.id();
	const relTitleId = `${dialogUid}-add-relation`;
	let relDialog = $state<HTMLDialogElement>();
	let relAnchor = $state<DOMRect>();
	let relTargetId = $state('');
	let relKind = $state('related');
	let relContextKey = $state('');

	$effect(() => {
		if (relDialog && relAnchor && !relDialog.open) {
			relDialog.showModal();
		}
	});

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

	const suppressTitleId = `${dialogUid}-suppress-artifact`;
	let suppressDialog = $state<HTMLDialogElement>();
	let suppressAnchor = $state<DOMRect>();
	let suppressTargetArtifact = $state<TopicArtifactLink | null>(null);
	let suppressSaving = $state(false);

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
	$effect(() => {
		if (suppressDialog && suppressAnchor && !suppressDialog.open) {
			suppressDialog.showModal();
		}
	});

	function uiLang(): string {
		return getLocale() === 'zh-cn' ? 'zh' : 'en';
	}

	function statusLabel(st: string): string {
		switch (st) {
			case 'proposed':
				return m.otop_status_proposed();
			case 'approved':
				return m.otop_status_label_approved();
			case 'merged':
				return m.otop_status_label_merged();
			case 'rejected':
				return m.otop_status_label_rejected();
			case 'deprecated':
				return m.otop_status_deprecated();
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

	async function loadTopics() {
		const owner = tenantId;
		loading = true;
		errorMsg = '';
		try {
			const effectiveStatus = activeTab === 'queue' ? 'proposed' : statusFilter;
			const res = await listCanonicalTopics({
				status: effectiveStatus === 'all' ? '' : effectiveStatus,
				source: sourceFilter,
				search: search.trim(),
				sort_by: sortBy,
				lang: uiLang(),
				limit: 100
			});
			if (owner !== tenantId) return;
			topics = res.results ?? [];
			total = res.total ?? topics.length;
			isCurator = Boolean(res.is_curator);
			tenantId = res.tenant_id ?? '';
			if (selectedTermId) {
				await loadTopicDetail(selectedTermId);
			}
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			loading = false;
		}
	}

	async function loadTopicDetail(termId: string) {
		selectedTermId = termId;
		editingTitle = false;
		pendingMerges = [];
		if (termId !== selectedTopic?.term_id) selectedArtifactKey = '';
		try {
			const res = await getCanonicalTopic(termId, uiLang());
			selectedTopic = res.topic;
			isCurator = Boolean(res.is_curator);
			editDefinition = res.topic.definition ?? '';
			editScopeNote = res.topic.scope_note ?? '';
			editLabels = (res.topic.labels ?? []).map((l) => ({
				label: l.label,
				lang: l.lang,
				label_role: l.label_role
			}));
			savedFields = JSON.stringify([editLabels, editDefinition, editScopeNote]);
			void recordTopicInteractionEvent({
				canonical_topic_id: res.topic.term_id,
				event_type: 'view',
				dwell_ms: 1500
			});
			void loadTopicArtifacts(res.topic.term_id);
			if (detailTab === 'relations') {
				void loadTopicRelations(res.topic.term_id);
			}
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function loadTopicArtifacts(termId: string) {
		topicArtifactsLoading = true;
		try {
			const res = await listTopicArtifacts(termId, {
				artifact_type: artifactTypeFilter || undefined,
				include_narrower: includeNarrower,
				lang: uiLang(),
				limit: 100
			});
			topicArtifacts = res.results ?? [];
			topicArtifactFacets = res.facets ?? [];
			topicArtifactsTotal = res.total ?? topicArtifacts.length;
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			topicArtifactsLoading = false;
		}
	}

	async function handleUpdateArtifactLink(linkId: number, action: 'confirm' | 'suppress') {
		if (!selectedTopic) return;
		errorMsg = '';
		statusBanner = '';
		try {
			await updateTopicArtifactLink(
				linkId,
				action === 'confirm' ? { confirm: true, status: 'active' } : { status: 'suppressed' }
			);
			statusBanner = m.otop_artifacts_status_updated();
			await loadTopicArtifacts(selectedTopic.term_id);
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	function openSuppressArtifactDialog(art: TopicArtifactLink, ev: MouseEvent) {
		suppressTargetArtifact = art;
		suppressAnchor = (ev.currentTarget as HTMLElement).getBoundingClientRect();
	}

	async function confirmSuppressArtifact() {
		if (!suppressTargetArtifact) return;
		suppressSaving = true;
		try {
			await handleUpdateArtifactLink(suppressTargetArtifact.id, 'suppress');
			suppressDialog?.close();
			suppressAnchor = undefined;
			suppressTargetArtifact = null;
		} finally {
			suppressSaving = false;
		}
	}

	async function loadTopicRelations(termId: string) {
		topicRelationsLoading = true;
		try {
			const res = await listTopicRelations(termId, {
				family: relationFamilyFilter || undefined,
				blended: blendedRelations,
				lang: uiLang(),
				limit: 100
			});
			topicRelations = res.results ?? [];
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			topicRelationsLoading = false;
		}
	}

	function openAddRelationDialog(ev: MouseEvent) {
		relTargetId = '';
		relKind = 'related';
		relContextKey = '';
		relAnchor = (ev.currentTarget as HTMLElement).getBoundingClientRect();
	}

	async function confirmAddRelation() {
		if (!selectedTopic || !relTargetId.trim()) return;
		saving = true;
		errorMsg = '';
		statusBanner = '';
		try {
			await createTopicRelation(selectedTopic.term_id, {
				object_term_id: relTargetId.trim(),
				relation_kind: relKind,
				context_key: relContextKey.trim() || undefined
			});
			relDialog?.close();
			relAnchor = undefined;
			statusBanner = m.otop_rel_status_created();
			await loadTopicRelations(selectedTopic.term_id);
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			saving = false;
		}
	}

	async function handleUpdateRelation(relId: number, action: 'confirm' | 'suppress') {
		if (!selectedTopic) return;
		errorMsg = '';
		statusBanner = '';
		try {
			await updateTopicRelation(
				relId,
				action === 'confirm' ? { confirm: true, status: 'active' } : { status: 'suppressed' }
			);
			statusBanner = m.otop_rel_status_updated();
			await loadTopicRelations(selectedTopic.term_id);
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleDeleteRelation(relId: number) {
		if (!selectedTopic) return;
		errorMsg = '';
		statusBanner = '';
		try {
			await deleteTopicRelation(relId);
			statusBanner = m.otop_rel_status_deleted();
			await loadTopicRelations(selectedTopic.term_id);
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleRecomputeRelations() {
		if (!selectedTopic) return;
		recomputingRelations = true;
		errorMsg = '';
		statusBanner = '';
		try {
			const rep = await recomputeTopicRelations({ include_behavioral: true });
			statusBanner = m.otop_rel_status_recomputed({
				kw: String(rep.shared_keyword_edges),
				sem: String(rep.semantic_edges),
				co: String(rep.co_occurrence_edges)
			});
			await loadTopicRelations(selectedTopic.term_id);
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			recomputingRelations = false;
		}
	}

	const MIN_LEFT_COL_PCT = 15;
	const MIN_MID_COL_PCT = 22;
	const MIN_RIGHT_COL_PCT = 18;

	function clampLeftColPct(pct: number): number {
		const maxLeft = 100 - rightColPct - MIN_MID_COL_PCT;
		return Math.min(Math.max(pct, MIN_LEFT_COL_PCT), Math.max(MIN_LEFT_COL_PCT, maxLeft));
	}

	function clampRightColPct(pct: number): number {
		const maxRight = 100 - leftColPct - MIN_MID_COL_PCT;
		return Math.min(Math.max(pct, MIN_RIGHT_COL_PCT), Math.max(MIN_RIGHT_COL_PCT, maxRight));
	}

	function startColumnResize(side: 'left' | 'right', event: PointerEvent) {
		if (!splitPaneEl || event.button !== 0) return;
		event.preventDefault();
		const containerWidth = splitPaneEl.getBoundingClientRect().width;
		if (containerWidth <= 0) return;
		const startX = event.clientX;
		const startLeft = leftColPct;
		const startRight = rightColPct;
		activeResizer = side;
		const prevCursor = document.body.style.cursor;
		document.body.style.cursor = 'col-resize';

		function onPointerMove(moveEvent: PointerEvent) {
			const deltaPct = ((moveEvent.clientX - startX) / containerWidth) * 100;
			if (side === 'left') {
				leftColPct = clampLeftColPct(startLeft + deltaPct);
			} else {
				rightColPct = clampRightColPct(startRight - deltaPct);
			}
		}

		function onPointerUp() {
			activeResizer = null;
			document.body.style.cursor = prevCursor;
			window.removeEventListener('pointermove', onPointerMove);
			window.removeEventListener('pointerup', onPointerUp);
			window.removeEventListener('pointercancel', onPointerUp);
		}

		window.addEventListener('pointermove', onPointerMove);
		window.addEventListener('pointerup', onPointerUp);
		window.addEventListener('pointercancel', onPointerUp);
	}

	function onResizerKeydown(side: 'left' | 'right', event: KeyboardEvent) {
		const step = event.shiftKey ? 5 : 2;
		if (event.key === 'ArrowLeft') {
			event.preventDefault();
			if (side === 'left') leftColPct = clampLeftColPct(leftColPct - step);
			else rightColPct = clampRightColPct(rightColPct + step);
		} else if (event.key === 'ArrowRight') {
			event.preventDefault();
			if (side === 'left') leftColPct = clampLeftColPct(leftColPct + step);
			else rightColPct = clampRightColPct(rightColPct - step);
		}
	}

	function switchDetailTab(tab: DetailTabKey) {
		detailTab = tab;
		if (!selectedTopic) return;
		if (tab === 'relations') {
			void loadTopicRelations(selectedTopic.term_id);
		}
	}

	async function loadAutoLinks() {
		const request = ++reviewRequest;
		autoLinksLoading = true;
		errorMsg = '';
		try {
			const res = await listSemanticAutoLinks({
				lang: uiLang(),
				limit: 50,
				filter: reviewFilter,
				offset: reviewOffset
			});
			if (request !== reviewRequest) return;
			if (!res.results?.length && reviewOffset > 0) {
				reviewOffset = Math.max(0, reviewOffset - 50);
				return void loadAutoLinks();
			}
			const active = await listCanonicalTopics({
				status: 'active',
				search: reviewSearch.trim(),
				limit: 100,
				lang: uiLang()
			});
			if (request !== reviewRequest) return;
			choices = active.results ?? [];
			isCurator = Boolean(active.is_curator);
			autoLinks = res.results ?? [];
			autoLinksTotal = res.total ?? autoLinks.length;
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			if (request === reviewRequest) autoLinksLoading = false;
		}
	}

	async function handleResolve() {
		if (!lookupQuery.trim()) return;
		resolving = true;
		errorMsg = '';
		statusBanner = '';
		try {
			resolveResult = await resolveCanonicalTopic({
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
			const res = await pickCanonicalTopicCandidate({
				term_id: termId,
				entered_text: lookupQuery.trim(),
				lang: lookupLang.trim() || uiLang(),
				add_alias: addAliasOptIn
			});
			statusBanner = res.alias_added
				? m.otop_status_picked_alias({ label: res.topic.display_label || res.topic.term_id })
				: m.otop_status_picked({ label: res.topic.display_label || res.topic.term_id });
			resolveResult = null;
			await loadTopicDetail(res.topic.term_id);
			await loadTopics();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		}
	}

	async function handleCreateTopic(directApprove: boolean) {
		if (!lookupQuery.trim()) return;
		errorMsg = '';
		statusBanner = '';
		try {
			const res = await createCanonicalTopic({
				label: lookupQuery.trim(),
				lang: lookupLang.trim() || uiLang(),
				direct_approve: directApprove,
				candidate_matches: resolveResult?.candidates ?? []
			});
			statusBanner = res.created
				? m.otop_status_created({ label: res.topic.display_label || res.topic.term_id })
				: m.otop_status_reused({ label: res.topic.display_label || res.topic.term_id });
			resolveResult = null;
			lookupQuery = '';
			await loadTopicDetail(res.topic.term_id);
			await loadTopics();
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

	function startTitleEdit() {
		if (!selectedTopic) return;
		titleDraft = selectedTopic.display_label || '';
		editingTitle = true;
	}

	// Writes the edited title into the prefLabel of the displayed language and
	// saves through the same path as the Save Changes button.
	async function commitTitleEdit() {
		if (!editingTitle || !selectedTopic) return;
		editingTitle = false;
		const text = titleDraft.trim();
		if (text === '' || text === selectedTopic.display_label) return;
		const lang = selectedTopic.display_lang || defaultLabelLang(labelLangs);
		const idx = editLabels.findIndex(
			(l) => l.label_role === 'prefLabel' && l.lang.toLowerCase() === lang.toLowerCase()
		);
		if (idx >= 0) {
			editLabels[idx].label = text;
		} else {
			editLabels = [...editLabels, { label: text, lang, label_role: 'prefLabel' }];
		}
		saving = true;
		errorMsg = '';
		statusBanner = '';
		try {
			await saveFieldEdits();
			statusBanner = m.otop_status_saved();
			await loadTopics();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			saving = false;
		}
	}

	// Opens another topic, asking first when this one has unsaved changes.
	function selectTopic(termId: string) {
		if (selectedTopic && termId !== selectedTopic.term_id && hasUnsavedChanges) {
			unsavedNextTermId = termId;
			return;
		}
		void loadTopicDetail(termId);
	}

	$effect(() => {
		if (unsavedDialog && unsavedNextTermId && !unsavedDialog.open) {
			unsavedDialog.showModal();
		}
	});

	async function resolveUnsaved(choice: 'save' | 'discard' | 'cancel') {
		const next = unsavedNextTermId;
		unsavedDialog?.close();
		unsavedNextTermId = null;
		if (!next || choice === 'cancel') return;
		if (choice === 'save') {
			const ok = await handleSaveEdits();
			if (!ok) return;
		}
		await loadTopicDetail(next);
	}

	function stageMerge(termId: string, direction: PendingMerge['direction']) {
		pendingMerges = [...pendingMerges, { term_id: termId, direction }];
	}

	function undoMerge(termId: string) {
		pendingMerges = pendingMerges.filter((p) => p.term_id !== termId);
	}

	async function saveFieldEdits() {
		if (!selectedTopic) return;
		const updated = await updateCanonicalTopic(selectedTopic.term_id, {
			labels: editLabels.filter((l) => l.label.trim() !== ''),
			definition: editDefinition,
			scope_note: editScopeNote
		});
		selectedTopic = updated;
		savedFields = JSON.stringify([editLabels, editDefinition, editScopeNote]);
	}

	// Carries out staged merges: other topics into the current one first, then
	// the current one into its target. Each finished merge leaves the pending
	// list, so a failure part-way can be retried without repeating work.
	async function applyPendingMerges() {
		if (!selectedTopic || pendingMerges.length === 0) return;
		const currentId = selectedTopic.term_id;
		let openId = currentId;
		let mergedIn = 0;
		let targetLabel = '';
		for (const p of pendingMerges.filter((x) => x.direction === 'this_to_current')) {
			const target = await mergeCanonicalTopic(p.term_id, { target_term_id: currentId });
			targetLabel = target.display_label || target.term_id;
			mergedIn++;
			undoMerge(p.term_id);
		}
		const outward = pendingMerges.find((x) => x.direction === 'current_to_this');
		if (outward) {
			const target = await mergeCanonicalTopic(currentId, { target_term_id: outward.term_id });
			openId = target.term_id;
			pendingMerges = [];
			statusBanner = m.otop_status_merged({ target: target.display_label || target.term_id });
		} else if (mergedIn > 0) {
			statusBanner = m.otop_status_merged_count({ count: String(mergedIn), target: targetLabel });
		}
		await loadTopicDetail(openId);
	}

	async function handleSaveEdits(): Promise<boolean> {
		if (!selectedTopic) return false;
		saving = true;
		errorMsg = '';
		statusBanner = '';
		try {
			if (fieldsDirty || pendingMerges.length === 0) {
				await saveFieldEdits();
				statusBanner = m.otop_status_saved();
			}
			await applyPendingMerges();
			await loadTopics();
			return true;
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
			await loadTopics();
			return false;
		} finally {
			saving = false;
		}
	}

	async function handleApprove() {
		if (!selectedTopic) return;
		saving = true;
		errorMsg = '';
		statusBanner = '';
		try {
			const updated = await approveCanonicalTopic(selectedTopic.term_id, {
				labels: editLabels.filter((l) => l.label.trim() !== ''),
				definition: editDefinition,
				scope_note: editScopeNote
			});
			selectedTopic = updated;
			savedFields = JSON.stringify([editLabels, editDefinition, editScopeNote]);
			statusBanner = m.otop_status_approved();
			await applyPendingMerges();
			await loadTopics();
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
		if (!selectedTopic || !mergeTargetId.trim()) return;
		saving = true;
		errorMsg = '';
		statusBanner = '';
		try {
			const target = await mergeCanonicalTopic(selectedTopic.term_id, {
				target_term_id: mergeTargetId.trim(),
				reason: mergeReason.trim()
			});
			mergeDialog?.close();
			mergeAnchor = undefined;
			statusBanner = m.otop_status_merged({ target: target.display_label || target.term_id });
			await loadTopicDetail(target.term_id);
			await loadTopics();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			saving = false;
		}
	}

	function openRejectDialog(ev: MouseEvent) {
		rejectTargetStatus = selectedTopic?.status === 'approved' ? 'deprecated' : 'rejected';
		rejectUnlink = false;
		rejectRemapId = '';
		rejectReason = '';
		rejectAnchor = (ev.currentTarget as HTMLElement).getBoundingClientRect();
	}

	async function confirmReject() {
		if (!selectedTopic) return;
		saving = true;
		errorMsg = '';
		statusBanner = '';
		try {
			const updated = await rejectCanonicalTopic(selectedTopic.term_id, {
				target_status: rejectTargetStatus,
				unlink_assignments: rejectUnlink,
				remap_to_term_id: rejectRemapId.trim() || undefined,
				reason: rejectReason.trim()
			});
			rejectDialog?.close();
			rejectAnchor = undefined;
			selectedTopic = updated;
			statusBanner = m.otop_status_rejected({ status: statusLabel(updated.status) });
			await loadTopics();
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : String(e);
		} finally {
			saving = false;
		}
	}

	async function handleOverrideAutoLink(
		id: number,
		action: 'confirm' | 'unlink' | 'remap',
		addAlias = false,
		target?: string
	) {
		errorMsg = '';
		statusBanner = '';
		try {
			const owner = tenantId;
			await overrideSemanticAutoLink(id, {
				action,
				new_canonical_topic_id: target,
				add_alias_on_target: addAlias,
				lang: uiLang()
			});
			if (owner !== tenantId) return;
			delete targetById[id];
			statusBanner = m.otop_status_link_updated();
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
			void loadTopics();
		}
	}

	function changeTenant(id: string) {
		reviewRequest++;
		reviewSearch = '';
		lookupQuery = '';
		statusBanner = '';
		topicArtifacts = [];
		topicArtifactFacets = [];
		topicArtifactsTotal = 0;
		selectTopicTenant(id);
		tenantId = id;
		selectedTermId = '';
		selectedTopic = null;
		resolveResult = null;
		topics = [];
		autoLinks = [];
		choices = [];
		targetById = {};
		reviewOffset = 0;
		isCurator = false;
		if (activeTab === 'auto-links') void loadAutoLinks();
		else void loadTopics();
	}
	onMount(() => {
		void loadLabelLangs().then((langs) => (labelLangs = langs));
		selectTopicTenant(tenantId);
		void listKnowledgeStores()
			.then(({ results }) => {
				tenants = [...new Set(['demo', ...results.map((s) => s.tenant_id ?? '').filter(Boolean)])];
			})
			.catch((e) => {
				errorMsg = String(e);
			});
		if (activeTab === 'auto-links') {
			void loadAutoLinks();
		} else {
			void loadTopics();
		}
	});
</script>

{#snippet artifactPanel()}
	<div class="flex flex-col gap-3 text-xs select-text" style="color: {textPrimary};">
		<h2 class="text-sm font-semibold wrap-break-word">
			{artifactDetail?.title || selectedArtifactKey.replace(':', ' ')}
		</h2>
		{#if artifactLoading}
			<div style="color: {textSecondary};">{m.otop_artifact_loading()}</div>
		{:else if artifactError}
			<div style="color: #EF4444;">{artifactError}</div>
		{:else if artifactDetail}
			<NameValueVisualizer
				fields={artifactFields}
				labelWidth="9rem"
				ariaLabel={m.otop_artifact_details()}
			/>
			{#if artifactBody.trim()}
				<div class="border-t pt-3" style="border-color: {borderColor};">
					{#if isMarkdownContent(artifactBody)}
						<MarkdownViewer source={artifactBody} gfm math allowImages allowHtmlTables />
					{:else}
						<RichTextEditor value={artifactBody} editable={false} {darkMode} />
					{/if}
				</div>
			{/if}
		{/if}
	</div>
{/snippet}

<div
	class="@container flex h-full flex-col gap-3 overflow-auto p-4 select-text"
	style="background: {pageBg}; color: {textPrimary};"
>
	<!-- Header -->
	<div class="flex flex-wrap items-center justify-between gap-2">
		<div>
			<div class="flex items-center gap-2">
				<h1 class="text-lg font-semibold">{m.otop_title()}</h1>
				{#if tenants.length}
					<select
						class="rounded border p-1 text-xs"
						style="background:{inputBg}"
						value={tenantId}
						onchange={(e) => changeTenant(e.currentTarget.value)}
					>
						{#each tenants as org}<option value={org}>{m.otop_tenant_badge({ tenant: org })}</option
							>{/each}
					</select>
				{/if}
			</div>
			<p class="text-xs" style="color: {textSecondary};">{m.otop_subtitle()}</p>
		</div>

		<div class="flex items-center gap-2">
			<button
				type="button"
				class="inline-flex items-center gap-1.5 rounded-md border px-3 py-1.5 text-xs font-medium"
				style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
				onclick={() => (activeTab === 'auto-links' ? loadAutoLinks() : loadTopics())}
			>
				<RefreshCwIcon class="h-3.5 w-3.5" />
				{m.otop_btn_refresh()}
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
			{m.otop_lookup_title()}
		</div>
		<div class="flex flex-wrap items-center gap-2">
			<input
				type="text"
				bind:value={lookupQuery}
				placeholder={m.otop_lookup_placeholder()}
				class="min-w-48 flex-1 rounded-md border px-3 py-1.5 text-sm outline-none"
				style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
				onkeydown={(e) => e.key === 'Enter' && handleResolve()}
			/>
			<select
				bind:value={lookupLang}
				aria-label={m.otop_lookup_lang_label()}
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
				{resolving ? m.otop_btn_resolving() : m.otop_btn_resolve()}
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
							{m.otop_exact_unique_notice()}
						{:else if resolveResult.resolution === 'exact_homonyms'}
							{m.otop_exact_homonyms_notice()}
						{:else if resolveResult.resolution === 'candidates'}
							{m.otop_candidates_notice()}
						{:else}
							{m.otop_no_match_notice()}
						{/if}
					</span>
					<button
						type="button"
						class="rounded p-1"
						aria-label={m.otop_dialog_cancel()}
						onclick={() => (resolveResult = null)}
					>
						<XIcon class="h-3.5 w-3.5" />
					</button>
				</div>

				{#if resolveResult.resolution === 'candidates'}
					<label class="inline-flex items-center gap-2 text-xs" style="color: {textSecondary};">
						<input type="checkbox" bind:checked={addAliasOptIn} />
						<span>{m.otop_opt_in_alias()}</span>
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
									{m.otop_score_badge({ score: Math.round(cand.score * 100) + '%' })}
								</span>
							</div>
							{#if cand.matched_label && cand.matched_label !== cand.pref_label}
								<div class="text-xs" style="color: {textSecondary};">
									{m.otop_matched_via({ role: cand.matched_label_role, label: cand.matched_label })}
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
							{m.otop_btn_use_candidate()}
						</button>
					</div>
				{/each}

				{#if resolveResult.resolution !== 'exact_unique'}
					<div class="flex flex-wrap items-center gap-2 pt-1">
						<button
							type="button"
							class="inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium text-white"
							style="background: {accent};"
							onclick={() => handleCreateTopic(false)}
						>
							<PlusIcon class="h-3.5 w-3.5" />
							{m.otop_btn_create_proposed()}
						</button>
						{#if isCurator}
							<button
								type="button"
								class="inline-flex items-center gap-1.5 rounded-md border px-3 py-1.5 text-xs font-medium"
								style="border-color: #10B981; color: #10B981;"
								onclick={() => handleCreateTopic(true)}
							>
								<CheckCircle2Icon class="h-3.5 w-3.5" />
								{m.otop_btn_create_approved()}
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
			{m.otop_tab_queue()}
		</button>
		<button
			type="button"
			class="rounded-md px-3 py-1.5 text-xs font-medium"
			style={activeTab === 'all'
				? `background: ${accent}; color: #FFFFFF;`
				: `background: ${cardBg}; color: ${textSecondary};`}
			onclick={() => switchTab('all')}
		>
			{m.otop_tab_all()}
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
			{m.otop_reviews()}
		</button>
	</div>

	{#if activeTab === 'auto-links'}
		<!-- Semantic Auto-Links Audit Table -->
		<div class="rounded-lg border p-3" style="background: {cardBg}; border-color: {borderColor};">
			<div class="mb-3 flex items-center gap-2 text-xs">
				<select
					class="rounded border p-1"
					style="background:{inputBg}"
					bind:value={reviewFilter}
					onchange={(e) => {
						reviewFilter = e.currentTarget.value;
						reviewOffset = 0;
						void loadAutoLinks();
					}}
				>
					<option value="semantic">{m.otop_tab_auto_links()}</option>
					<option value="ambiguous">{m.otop_decide()}</option>
					<option value="needs_label">{m.otop_legacy()}</option>
				</select>
				{#if isCurator}
					<input
						type="search"
						class="rounded border p-1"
						style="background:{inputBg}"
						bind:value={reviewSearch}
						placeholder={m.otop_search_targets()}
						onkeydown={(e) => {
							if (e.key === 'Enter') void loadAutoLinks();
						}}
					/>
					<button onclick={() => void loadAutoLinks()}>{m.otop_find_target()}</button>
				{/if}
				<button
					disabled={reviewOffset === 0}
					onclick={() => {
						reviewOffset -= 50;
						void loadAutoLinks();
					}}>{m.otop_prev_page()}</button
				>
				{Math.min(reviewOffset + 1, autoLinksTotal)}–{reviewOffset + autoLinks.length} / {autoLinksTotal}
				<button
					disabled={reviewOffset + 50 >= autoLinksTotal}
					onclick={() => {
						reviewOffset += 50;
						void loadAutoLinks();
					}}>{m.otop_next_page()}</button
				>
			</div>
			{#if autoLinksLoading}
				<div class="py-8 text-center text-xs" style="color: {textSecondary};">
					{m.otop_btn_resolving()}
				</div>
			{:else if autoLinks.length === 0}
				<div class="py-8 text-center text-xs" style="color: {textSecondary};">
					{m.otop_auto_links_empty()}
				</div>
			{:else}
				<div class="overflow-x-auto">
					<table class="w-full text-left text-xs">
						<thead>
							<tr class="border-b" style="border-color: {borderColor}; color: {textSecondary};">
								<th class="px-2 py-2">{m.otop_auto_link_surface()}</th>
								<th class="px-2 py-2">{m.otop_auto_link_canonical()}</th>
								<th class="px-2 py-2">{m.otop_auto_link_score()}</th>
								<th class="px-2 py-2">{m.otop_auto_link_actions()}</th>
							</tr>
						</thead>
						<tbody>
							{#each autoLinks as item}
								<tr class="border-b" style="border-color: {borderColor};">
									<td class="px-2 py-2 font-medium"
										>{item.extracted_surface_text}
										<p class="font-normal">{item.topic_desc}</p>
										<small>{item.input_record_id} · {item.lines?.join(', ')}</small>
										{#each item.candidates ?? [] as candidate}
											<div class="mt-2">
												{#if candidate.match_type === 'previous_review'}{m.otop_previous_review()}{/if}
												{candidate.pref_label || candidate.matched_label}
												{candidate.definition}
												{candidate.scope_note}
												{#if isCurator && candidate.term_id}
													<button
														class="underline"
														onclick={() =>
															handleOverrideAutoLink(item.id, 'remap', false, candidate.term_id)}
														>{m.otop_btn_use_candidate()}</button
													>
												{/if}
											</div>
										{/each}
									</td>
									<td class="px-2 py-2">
										<div class="flex items-center gap-1.5">
											<span>{item.canonical_label || item.canonical_topic_id}</span>
											{#if item.reviewed_at}
												<span
													class="rounded px-1.5 py-0.5 text-[10px]"
													style="background: rgba(16,185,129,0.16); color: #10B981;"
												>
													{m.otop_reviewed_badge()}
												</span>
											{:else}
												<span
													class="rounded px-1.5 py-0.5 text-[10px]"
													style="background: rgba(245,158,11,0.16); color: #F59E0B;"
												>
													{m.otop_unreviewed_badge()}
												</span>
											{/if}
										</div>
									</td>
									<td class="px-2 py-2"
										>{item.canonical_topic_id ? Math.round(item.match_score * 100) + '%' : '—'}</td
									>
									<td class="px-2 py-2">
										{#if isCurator}
											<div class="flex flex-wrap items-center gap-1.5">
												<select
													class="max-w-52 rounded border p-1"
													style="background:{inputBg}"
													bind:value={targetById[item.id]}
												>
													<option value="">{m.otop_choose()}</option>
													{#each choices as choice}
														<option value={choice.term_id}
															>{choice.display_label || choice.term_id}</option
														>
													{/each}
												</select>
												<button
													disabled={!targetById[item.id]}
													onclick={() =>
														handleOverrideAutoLink(item.id, 'remap', false, targetById[item.id])}
													>{m.otop_btn_use_candidate()}</button
												>
												{#if item.canonical_topic_id}
													<button
														type="button"
														class="rounded border px-2 py-1 text-[11px]"
														style="border-color: #10B981; color: #10B981;"
														onclick={() => handleOverrideAutoLink(item.id, 'confirm', false)}
													>
														{m.otop_btn_confirm_link()}
													</button>
													<button
														type="button"
														class="rounded border px-2 py-1 text-[11px]"
														style="border-color: {accent}; color: {accent};"
														onclick={() => handleOverrideAutoLink(item.id, 'confirm', true)}
													>
														{m.otop_btn_confirm_and_alias()}
													</button>
												{/if}
												<button
													type="button"
													class="rounded border px-2 py-1 text-[11px]"
													style="border-color: #EF4444; color: #EF4444;"
													onclick={() => handleOverrideAutoLink(item.id, 'unlink', false)}
												>
													{m.otop_btn_unlink()}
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
				placeholder={m.otop_filter_search()}
				class="min-w-48 flex-1 rounded-md border px-3 py-1.5 text-xs outline-none"
				style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
				onkeydown={(e) => e.key === 'Enter' && loadTopics()}
			/>
			{#if activeTab === 'all'}
				<select
					bind:value={statusFilter}
					aria-label={m.otop_filter_status()}
					class="rounded-md border px-2.5 py-1.5 text-xs"
					style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
					onchange={() => loadTopics()}
				>
					<option value="active">{m.otop_status_active()}</option>
					<option value="all">{m.otop_status_all()}</option>
					<option value="proposed">{m.otop_status_proposed()}</option>
					<option value="approved">{m.otop_status_label_approved()}</option>
					<option value="merged">{m.otop_status_label_merged()}</option>
					<option value="rejected">{m.otop_status_label_rejected()}</option>
					<option value="deprecated">{m.otop_status_deprecated()}</option>
				</select>
			{/if}
			<select
				bind:value={sourceFilter}
				aria-label={m.otop_filter_source()}
				class="rounded-md border px-2.5 py-1.5 text-xs"
				style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
				onchange={() => loadTopics()}
			>
				<option value="">{m.otop_source_all()}</option>
				<option value="manual">{m.otop_source_manual()}</option>
				<option value="llm">{m.otop_source_llm()}</option>
				<option value="import">{m.otop_source_import()}</option>
			</select>
			<select
				bind:value={sortBy}
				aria-label={m.otop_filter_sort()}
				class="rounded-md border px-2.5 py-1.5 text-xs"
				style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
				onchange={() => loadTopics()}
			>
				<option value="usage">{m.otop_sort_usage()}</option>
				<option value="candidates">{m.otop_sort_candidates()}</option>
				<option value="created_at">{m.otop_sort_created()}</option>
				<option value="updated_at">{m.otop_sort_updated()}</option>
			</select>
		</div>

		<!-- Split Pane: Topic List + Detail/Curation + Connected Artifacts -->
		<div
			bind:this={splitPaneEl}
			class="flex min-h-0 flex-1 flex-col gap-3 @3xl:flex-row @3xl:gap-0"
			style="--col-left: {leftColPct}%; --col-right: {rightColPct}%;"
		>
			<!-- Left list -->
			<div
				class="flex min-w-0 flex-col gap-1.5 overflow-auto rounded-lg border p-2 @3xl:w-(--col-left) @3xl:shrink-0"
				style="background: {cardBg}; border-color: {borderColor};"
			>
				{#if loading}
					<div class="py-8 text-center text-xs" style="color: {textSecondary};">
						{m.otop_btn_resolving()}
					</div>
				{:else if topics.length === 0}
					<div class="py-8 text-center text-xs" style="color: {textSecondary};">
						{m.otop_empty_list()}
					</div>
				{:else}
					{#each topics as t}
						<button
							type="button"
							class="w-full rounded-md border p-2.5 text-left transition"
							style="background: {selectedTopic?.term_id === t.term_id
								? surface2
								: 'transparent'}; border-color: {selectedTopic?.term_id === t.term_id
								? accent
								: borderColor};"
							onclick={() => selectTopic(t.term_id)}
						>
							<div class="flex items-center justify-between gap-2">
								<span class="truncate text-sm font-medium">{t.display_label || t.term_id}</span>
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
								<span>{m.otop_usage_count({ count: String(t.usage_count) })}</span>
								{#if (t.candidate_matches?.length ?? 0) > 0}
									<span>·</span>
									<span style="color: #F59E0B;">
										{m.otop_candidates_count({ count: String(t.candidate_matches?.length ?? 0) })}
									</span>
								{/if}
							</div>
						</button>
					{/each}
				{/if}
			</div>

			<!-- Splitter: Left <-> Middle -->
			<!-- A focusable separator is an interactive window splitter (WAI-ARIA), which Svelte's a11y lint doesn't recognise. -->
			<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
			<div
				role="separator"
				aria-orientation="vertical"
				aria-label={m.otop_resize_topics_panel()}
				aria-valuemin={MIN_LEFT_COL_PCT}
				aria-valuemax={Math.max(MIN_LEFT_COL_PCT, Math.round(100 - rightColPct - MIN_MID_COL_PCT))}
				aria-valuenow={Math.round(leftColPct)}
				tabindex="0"
				title={m.otop_resize_topics_panel()}
				class="group hidden w-3 shrink-0 cursor-col-resize items-center justify-center select-none @3xl:flex"
				onpointerdown={(e) => startColumnResize('left', e)}
				onkeydown={(e) => onResizerKeydown('left', e)}
			>
				<div
					class="h-10 w-1 rounded-full transition-colors"
					style="background: {activeResizer === 'left' ? accent : borderColor};"
				></div>
			</div>

			<!-- Middle detail & curation panel -->
			<div
				class="flex min-w-0 flex-col gap-3 overflow-auto rounded-lg border p-4 @3xl:flex-1"
				style="background: {cardBg}; border-color: {borderColor};"
			>
				{#if !selectedTopic}
					<div class="py-12 text-center text-xs" style="color: {textSecondary};">
						{m.otop_select_prompt()}
					</div>
				{:else}
					<div class="flex flex-wrap items-start justify-between gap-2">
						<div>
							<div class="flex items-center gap-2">
								{#if editingTitle}
									<!-- svelte-ignore a11y_autofocus -->
									<input
										type="text"
										bind:value={titleDraft}
										aria-label={m.otop_title_edit()}
										autofocus
										class="rounded border px-2 py-0.5 text-base font-semibold"
										style="background: {inputBg}; border-color: {accent}; color: {textPrimary};"
										onkeydown={(e) => {
											if (e.key === 'Enter') void commitTitleEdit();
											else if (e.key === 'Escape') editingTitle = false;
										}}
										onblur={() => void commitTitleEdit()}
									/>
								{:else if isCurator && (selectedTopic.status === 'proposed' || selectedTopic.status === 'approved')}
									<button
										type="button"
										class="group inline-flex items-center gap-1.5 text-left"
										title={m.otop_title_edit()}
										disabled={saving}
										onclick={startTitleEdit}
									>
										<h2 class="text-base font-semibold">
											{selectedTopic.display_label || selectedTopic.term_id}
										</h2>
										<PencilIcon
											class="h-3.5 w-3.5 opacity-50 group-hover:opacity-100"
											style="color: {textSecondary};"
										/>
									</button>
								{:else}
									<h2 class="text-base font-semibold">
										{selectedTopic.display_label || selectedTopic.term_id}
									</h2>
								{/if}
								<span
									class="rounded px-2 py-0.5 text-xs font-medium"
									style={statusBadgeStyle(selectedTopic.status)}
								>
									{statusLabel(selectedTopic.status)}
								</span>
							</div>
							<div class="mt-0.5 text-xs" style="color: {textSecondary};">
								{m.otop_field_term_id()}: <code>{selectedTopic.term_id}</code> · {m.otop_usage_count(
									{ count: String(selectedTopic.usage_count) }
								)}
							</div>
						</div>

						{#if isCurator && (selectedTopic.status === 'proposed' || selectedTopic.status === 'approved')}
							<div class="flex flex-wrap items-center gap-1.5">
								<button
									type="button"
									class="inline-flex items-center gap-1 rounded-md border px-2.5 py-1.5 text-xs font-medium"
									style="border-color: {borderColor}; color: {textPrimary};"
									disabled={saving}
									onclick={handleSaveEdits}
								>
									<SaveIcon class="h-3.5 w-3.5" />
									{m.otop_btn_save()}
								</button>
								{#if selectedTopic.status === 'proposed'}
									<button
										type="button"
										class="inline-flex items-center gap-1 rounded-md px-2.5 py-1.5 text-xs font-medium text-white"
										style="background: #10B981;"
										disabled={saving}
										onclick={handleApprove}
									>
										<CheckCircle2Icon class="h-3.5 w-3.5" />
										{m.otop_btn_approve()}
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
									{m.otop_btn_merge()}
								</button>
								<button
									type="button"
									class="inline-flex items-center gap-1 rounded-md border px-2.5 py-1.5 text-xs font-medium"
									style="border-color: #EF4444; color: #EF4444;"
									disabled={saving}
									onclick={(e) => openRejectDialog(e)}
								>
									<BanIcon class="h-3.5 w-3.5" />
									{m.otop_btn_reject()}
								</button>
							</div>
						{/if}
					</div>

					{#if selectedTopic.status === 'proposed'}
						<div
							class="rounded-md border px-3 py-2 text-xs"
							style="background: rgba(245,158,11,0.10); border-color: rgba(245,158,11,0.35); color: #F59E0B;"
						>
							{m.otop_proposed_banner()}
						</div>
					{:else if selectedTopic.status === 'merged' && selectedTopic.redirect_target_id}
						<div
							class="rounded-md border px-3 py-2 text-xs"
							style="background: rgba(99,102,241,0.10); border-color: rgba(99,102,241,0.35); color: {accent};"
						>
							{m.otop_merged_banner({ target: selectedTopic.redirect_target_id })}
						</div>
					{/if}

					<!-- Detail Sub-Tabs: Details | Related Topics -->
					<div
						class="flex flex-wrap items-center gap-1.5 border-b pb-2"
						style="border-color: {borderColor};"
					>
						<button
							type="button"
							class="rounded-md px-2.5 py-1 text-xs font-medium"
							style={detailTab === 'details'
								? `background: ${accent}; color: #FFFFFF;`
								: `background: ${surface2}; color: ${textSecondary};`}
							onclick={() => switchDetailTab('details')}
						>
							{m.otop_detail_tab_details()}
						</button>
						<button
							type="button"
							class="rounded-md px-2.5 py-1 text-xs font-medium"
							style={detailTab === 'relations'
								? `background: ${accent}; color: #FFFFFF;`
								: `background: ${surface2}; color: ${textSecondary};`}
							onclick={() => switchDetailTab('relations')}
						>
							{m.otop_detail_tab_relations()}
						</button>
					</div>

					{#if detailTab === 'relations'}
						<!-- Related Topics Tab -->
						<div class="flex flex-col gap-2.5">
							<div class="flex flex-wrap items-center justify-between gap-2">
								<div class="flex flex-wrap items-center gap-2">
									<select
										bind:value={relationFamilyFilter}
										aria-label={m.otop_rel_family_all()}
										class="rounded-md border px-2.5 py-1 text-xs"
										style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
										onchange={() => selectedTopic && loadTopicRelations(selectedTopic.term_id)}
									>
										<option value="">{m.otop_rel_family_all()}</option>
										<option value="taxonomic">{m.otop_rel_family_taxonomic()}</option>
										<option value="logical">{m.otop_rel_family_logical()}</option>
										<option value="workflow">{m.otop_rel_family_workflow()}</option>
										<option value="lexical">{m.otop_rel_family_lexical()}</option>
										<option value="semantic">{m.otop_rel_family_semantic()}</option>
										<option value="co_occurrence">{m.otop_rel_family_co_occurrence()}</option>
										<option value="behavioral">{m.otop_rel_family_behavioral()}</option>
									</select>
									<label
										class="inline-flex items-center gap-1.5 text-xs"
										style="color: {textSecondary};"
									>
										<input
											type="checkbox"
											bind:checked={blendedRelations}
											onchange={() => selectedTopic && loadTopicRelations(selectedTopic.term_id)}
										/>
										<span>{m.otop_rel_blended_toggle()}</span>
									</label>
								</div>
								{#if isCurator}
									<div class="flex items-center gap-1.5">
										<button
											type="button"
											class="inline-flex items-center gap-1 rounded-md border px-2.5 py-1 text-xs font-medium"
											style="border-color: {borderColor}; color: {textPrimary};"
											disabled={recomputingRelations}
											onclick={handleRecomputeRelations}
										>
											<SparklesIcon class="h-3.5 w-3.5" />
											{m.otop_rel_btn_recompute()}
										</button>
										<button
											type="button"
											class="inline-flex items-center gap-1 rounded-md px-2.5 py-1 text-xs font-medium text-white"
											style="background: {accent};"
											onclick={openAddRelationDialog}
										>
											<PlusIcon class="h-3.5 w-3.5" />
											{m.otop_rel_btn_add()}
										</button>
									</div>
								{/if}
							</div>

							{#if topicRelationsLoading}
								<div class="py-6 text-center text-xs" style="color: {textSecondary};">
									{m.otop_btn_resolving()}
								</div>
							{:else if topicRelations.length === 0}
								<div class="py-6 text-center text-xs" style="color: {textSecondary};">
									{m.otop_rel_empty()}
								</div>
							{:else}
								<div class="flex flex-col gap-1.5">
									{#each topicRelations as rel}
										<div
											class="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-xs"
											style="background: {surface2}; border-color: {borderColor};"
										>
											<div class="min-w-0 flex-1">
												<div class="flex flex-wrap items-center gap-1.5">
													<button
														type="button"
														class="font-semibold underline-offset-2 hover:underline"
														style="color: {accent};"
														onclick={() => selectTopic(rel.related_term_id)}
													>
														{rel.related_label || rel.related_term_id}
													</button>
													<span
														class="rounded px-1.5 py-0.5 text-[10px] font-medium"
														style="background: {cardBg}; color: {textPrimary};"
													>
														{rel.relation_kind}
													</span>
													<span class="text-[11px]" style="color: {textSecondary};">
														{Math.round(rel.weight * 100)}%
													</span>
													{#if rel.explainability_tag}
														<span class="text-[11px]" style="color: {textSecondary};">
															· {rel.explainability_tag}
														</span>
													{/if}
												</div>
											</div>
											{#if isCurator}
												<div class="flex items-center gap-1.5">
													{#if rel.source !== 'manual'}
														<button
															type="button"
															class="rounded border px-2 py-0.5 text-[11px]"
															style="border-color: #10B981; color: #10B981;"
															onclick={() => handleUpdateRelation(rel.id, 'confirm')}
														>
															{m.otop_rel_btn_confirm()}
														</button>
													{/if}
													<button
														type="button"
														class="rounded border px-2 py-0.5 text-[11px]"
														style="border-color: #F59E0B; color: #F59E0B;"
														onclick={() => handleUpdateRelation(rel.id, 'suppress')}
													>
														{m.otop_rel_btn_suppress()}
													</button>
													<button
														type="button"
														class="rounded border px-2 py-0.5 text-[11px]"
														style="border-color: #EF4444; color: #EF4444;"
														onclick={() => handleDeleteRelation(rel.id)}
													>
														{m.otop_rel_btn_delete()}
													</button>
												</div>
											{/if}
										</div>
									{/each}
								</div>
							{/if}
						</div>
					{:else}
						<!-- Multi-lingual labels editor -->
						<div class="flex flex-col gap-2">
							<div class="flex items-center justify-between">
								<span class="text-xs font-semibold" style="color: {textSecondary};"
									>{m.otop_labels_heading()}</span
								>
								{#if selectedTopic.status !== 'merged'}
									<button
										type="button"
										class="inline-flex items-center gap-1 rounded border px-2 py-1 text-[11px]"
										style="border-color: {borderColor}; color: {textPrimary};"
										onclick={addLabelRow}
									>
										<PlusIcon class="h-3 w-3" />
										{m.otop_btn_add_label()}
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
										<option value="prefLabel">{m.otop_role_pref()}</option>
										<option value="altLabel">{m.otop_role_alt()}</option>
										<option value="hiddenLabel">{m.otop_role_hidden()}</option>
									</select>
									<select
										bind:value={lbl.lang}
										aria-label={m.otop_label_lang_ph()}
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
										placeholder={m.otop_label_text_ph()}
										class="min-w-40 flex-1 rounded border px-2.5 py-1 text-xs"
										style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
									/>
									<button
										type="button"
										class="rounded p-1"
										style="color: #EF4444;"
										aria-label={m.otop_btn_remove_label()}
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
								<span style="color: {textSecondary};">{m.otop_field_definition()}</span>
								<textarea
									rows="2"
									bind:value={editDefinition}
									placeholder={m.otop_field_definition_ph()}
									class="rounded-md border p-2 text-xs outline-none"
									style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
								></textarea>
							</label>
							<label class="flex flex-col gap-1 text-xs">
								<span style="color: {textSecondary};">{m.otop_field_scope_note()}</span>
								<textarea
									rows="2"
									bind:value={editScopeNote}
									placeholder={m.otop_field_scope_note_ph()}
									class="rounded-md border p-2 text-xs outline-none"
									style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
								></textarea>
							</label>
						</div>

						<!-- Candidate duplicate hints -->
						{#if (selectedTopic.candidate_matches?.length ?? 0) > 0}
							<div class="flex flex-col gap-1.5">
								<span class="text-xs font-semibold" style="color: {textSecondary};"
									>{m.otop_hints_heading()}</span
								>
								{#each selectedTopic.candidate_matches ?? [] as hint}
									{@const pending = pendingMerges.find((p) => p.term_id === hint.term_id)}
									{@const blocked =
										saving ||
										!!pending ||
										pendingMerges.some((p) => p.direction === 'current_to_this')}
									<div
										class="flex flex-wrap items-center justify-between gap-2 rounded border px-2.5 py-1.5 text-xs"
										style="background: {surface2}; border-color: {pending ? accent : borderColor};"
									>
										<div>
											<span class="font-medium">{hint.pref_label || hint.term_id}</span>
											<span class="ml-1.5" style="color: {textSecondary};">({hint.term_id})</span>
											{#if pending}
												<span class="ml-1.5 italic" style="color: {accent};"
													>{m.otop_merge_pending()}</span
												>
											{/if}
										</div>
										{#if isCurator && selectedTopic.status !== 'merged'}
											<div class="flex items-center gap-1.5">
												<button
													type="button"
													class="rounded border px-2 py-0.5 text-[11px] disabled:opacity-40"
													style="border-color: {accent}; color: {accent};"
													disabled={blocked}
													onclick={() => stageMerge(hint.term_id, 'this_to_current')}
												>
													{m.otop_btn_merge_this_to_current()}
												</button>
												<button
													type="button"
													class="rounded border px-2 py-0.5 text-[11px] disabled:opacity-40"
													style="border-color: {accent}; color: {accent};"
													disabled={blocked}
													onclick={() => stageMerge(hint.term_id, 'current_to_this')}
												>
													{m.otop_btn_merge_current_to_this()}
												</button>
												<button
													type="button"
													class="rounded border px-2 py-0.5 text-[11px] disabled:opacity-40"
													style="border-color: {borderColor}; color: {textPrimary};"
													disabled={saving || !pending}
													onclick={() => undoMerge(hint.term_id)}
												>
													{m.otop_btn_undo_merge()}
												</button>
											</div>
										{/if}
									</div>
								{/each}
							</div>
						{/if}

						<!-- Revision History -->
						<div class="flex flex-col gap-1.5 border-t pt-3" style="border-color: {borderColor};">
							<span class="text-xs font-semibold" style="color: {textSecondary};"
								>{m.otop_revisions_heading()}</span
							>
							{#if (selectedTopic.revisions?.length ?? 0) === 0}
								<div class="text-xs" style="color: {textSecondary};">{m.otop_no_revisions()}</div>
							{:else}
								<div class="flex flex-col gap-1">
									{#each selectedTopic.revisions ?? [] as rev}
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
				{/if}
			</div>

			<!-- Splitter: Middle <-> Right -->
			<!-- A focusable separator is an interactive window splitter (WAI-ARIA), which Svelte's a11y lint doesn't recognise. -->
			<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
			<div
				role="separator"
				aria-orientation="vertical"
				aria-label={m.otop_resize_artifacts_panel()}
				aria-valuemin={MIN_RIGHT_COL_PCT}
				aria-valuemax={Math.max(MIN_RIGHT_COL_PCT, Math.round(100 - leftColPct - MIN_MID_COL_PCT))}
				aria-valuenow={Math.round(rightColPct)}
				tabindex="0"
				title={m.otop_resize_artifacts_panel()}
				class="group hidden w-3 shrink-0 cursor-col-resize items-center justify-center select-none @3xl:flex"
				onpointerdown={(e) => startColumnResize('right', e)}
				onkeydown={(e) => onResizerKeydown('right', e)}
			>
				<div
					class="h-10 w-1 rounded-full transition-colors"
					style="background: {activeResizer === 'right' ? accent : borderColor};"
				></div>
			</div>

			<!-- Right connected artifacts panel -->
			<div
				class="flex min-w-0 flex-col gap-3 overflow-auto rounded-lg border p-4 @3xl:w-(--col-right) @3xl:shrink-0"
				style="background: {cardBg}; border-color: {borderColor};"
			>
				<div
					class="flex items-center justify-between gap-2 border-b pb-2"
					style="border-color: {borderColor};"
				>
					<h3 class="text-sm font-semibold">{m.otop_detail_tab_artifacts()}</h3>
					{#if selectedTopic}
						<span class="text-xs" style="color: {textSecondary};">
							{topicArtifactsTotal}
						</span>
					{/if}
				</div>

				{#if !selectedTopic}
					<div class="py-12 text-center text-xs" style="color: {textSecondary};">
						{m.otop_select_prompt()}
					</div>
				{:else}
					<div class="flex flex-col gap-2.5">
						<div class="flex flex-wrap items-center justify-between gap-2">
							<div class="flex flex-wrap items-center gap-1.5">
								<button
									type="button"
									class="rounded-full border px-2.5 py-0.5 text-[11px] font-medium"
									style={artifactTypeFilter === ''
										? `background: ${accent}; border-color: ${accent}; color: #FFFFFF;`
										: `border-color: ${borderColor}; color: ${textSecondary};`}
									onclick={() => {
										artifactTypeFilter = '';
										if (selectedTopic) void loadTopicArtifacts(selectedTopic.term_id);
									}}
								>
									{m.otop_artifacts_all({ count: String(topicArtifactsTotal) })}
								</button>
								{#each topicArtifactFacets as facet}
									<button
										type="button"
										class="rounded-full border px-2.5 py-0.5 text-[11px] font-medium"
										style={artifactTypeFilter === facet.artifact_type
											? `background: ${accent}; border-color: ${accent}; color: #FFFFFF;`
											: `border-color: ${borderColor}; color: ${textSecondary};`}
										onclick={() => {
											artifactTypeFilter = facet.artifact_type;
											if (selectedTopic) void loadTopicArtifacts(selectedTopic.term_id);
										}}
									>
										{facet.artifact_type} ({facet.count})
									</button>
								{/each}
							</div>
							<label
								class="inline-flex items-center gap-1.5 text-xs"
								style="color: {textSecondary};"
							>
								<input
									type="checkbox"
									bind:checked={includeNarrower}
									onchange={() => selectedTopic && loadTopicArtifacts(selectedTopic.term_id)}
								/>
								<span>{m.otop_artifacts_include_narrower()}</span>
							</label>
						</div>

						{#if topicArtifactsLoading}
							<div class="py-6 text-center text-xs" style="color: {textSecondary};">
								{m.otop_btn_resolving()}
							</div>
						{:else if topicArtifacts.length === 0}
							<div class="py-6 text-center text-xs" style="color: {textSecondary};">
								{m.otop_artifacts_empty()}
							</div>
						{:else}
							<div class="flex flex-col gap-1.5">
								{#each topicArtifacts as art}
									<div
										class="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-xs"
										style="background: {surface2}; border-color: {selectedArtifactKey ===
										`${art.artifact_type}:${art.artifact_id}`
											? accent
											: borderColor};"
									>
										<button
											type="button"
											class="min-w-0 flex-1 cursor-pointer text-left"
											title={m.otop_artifact_open()}
											onclick={() => openArtifact(art)}
										>
											<div class="flex flex-wrap items-center gap-1.5">
												<span
													class="rounded px-1.5 py-0.5 text-[10px] font-semibold"
													style="background: rgba(99,102,241,0.16); color: {accent};"
												>
													{art.artifact_type}
												</span>
												<code class="text-xs font-medium">{art.artifact_id}</code>
												<span
													class="rounded px-1.5 py-0.5 text-[10px]"
													style="background: {cardBg}; color: {textSecondary};"
												>
													{art.role}
												</span>
												<span class="text-[11px]" style="color: {textSecondary};">
													{Math.round(art.relevance_score * 100)}% · {art.assignment_method}
												</span>
												{#if art.input_record_id}
													<span class="text-[11px]" style="color: {textSecondary};">
														· {m.otop_artifacts_record_badge({ id: String(art.input_record_id) })}
													</span>
												{/if}
											</div>
										</button>
										{#if isCurator}
											<div class="flex items-center gap-1.5">
												{#if art.assignment_method !== 'manual'}
													<button
														type="button"
														class="rounded border px-2 py-0.5 text-[11px]"
														style="border-color: #10B981; color: #10B981;"
														onclick={() => handleUpdateArtifactLink(art.id, 'confirm')}
													>
														{m.otop_artifacts_btn_confirm()}
													</button>
												{/if}
												<button
													type="button"
													class="rounded border px-2 py-0.5 text-[11px]"
													style="border-color: #EF4444; color: #EF4444;"
													onclick={(e) => openSuppressArtifactDialog(art, e)}
												>
													{m.otop_artifacts_btn_suppress()}
												</button>
											</div>
										{/if}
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

<!-- Movable Add Topic Relation Dialog -->
{#if relAnchor}
	<dialog
		bind:this={relDialog}
		aria-labelledby={relTitleId}
		onclose={() => (relAnchor = undefined)}
		class="fixed m-0 max-w-[90vw] min-w-85 resize overflow-auto rounded-lg border p-0 shadow-xl select-text"
		style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
	>
		<header
			use:movableDialog={relAnchor}
			class="flex cursor-move items-center justify-between border-b px-4 py-2.5"
			style="touch-action: none; border-color: {borderColor}; background: {surface2};"
		>
			<h3 id={relTitleId} class="text-sm font-semibold">{m.otop_dialog_rel_title()}</h3>
			<button type="button" aria-label={m.otop_dialog_cancel()} onclick={() => relDialog?.close()}>
				<XIcon class="h-4 w-4" />
			</button>
		</header>
		<div class="flex flex-col gap-3 p-4 text-xs">
			<label class="flex flex-col gap-1">
				<span>{m.otop_dialog_rel_kind_label()}</span>
				<select
					bind:value={relKind}
					class="rounded border px-2.5 py-1.5"
					style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
				>
					<option value="related">{m.otop_rel_kind_related()}</option>
					<option value="broader">{m.otop_rel_kind_broader()}</option>
					<option value="narrower">{m.otop_rel_kind_narrower()}</option>
					<option value="next_step">{m.otop_rel_kind_next_step()}</option>
					<option value="previous_step">{m.otop_rel_kind_previous_step()}</option>
					<option value="alternative_to">{m.otop_rel_kind_alternative_to()}</option>
					<option value="fallback_for">{m.otop_rel_kind_fallback_for()}</option>
					<option value="prerequisite_of">{m.otop_rel_kind_prerequisite_of()}</option>
					<option value="depends_on">{m.otop_rel_kind_depends_on()}</option>
					<option value="causes">{m.otop_rel_kind_causes()}</option>
					<option value="part_of">{m.otop_rel_kind_part_of()}</option>
					<option value="governs">{m.otop_rel_kind_governs()}</option>
					<option value="supersedes">{m.otop_rel_kind_supersedes()}</option>
					<option value="contradicts">{m.otop_rel_kind_contradicts()}</option>
				</select>
			</label>
			<label class="flex flex-col gap-1">
				<span>{m.otop_dialog_rel_target_label()}</span>
				<input
					type="text"
					bind:value={relTargetId}
					placeholder={m.otop_dialog_rel_target_ph()}
					class="rounded border px-2.5 py-1.5"
					style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span>{m.otop_dialog_rel_context_label()}</span>
				<input
					type="text"
					bind:value={relContextKey}
					placeholder={m.otop_dialog_rel_context_ph()}
					class="rounded border px-2.5 py-1.5"
					style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
				/>
			</label>
			<div class="flex justify-end gap-2 pt-1">
				<button
					type="button"
					class="rounded border px-3 py-1.5"
					style="border-color: {borderColor};"
					onclick={() => relDialog?.close()}
				>
					{m.otop_dialog_cancel()}
				</button>
				<button
					type="button"
					class="rounded px-3 py-1.5 font-medium text-white"
					style="background: {accent};"
					disabled={saving || !relTargetId.trim()}
					onclick={confirmAddRelation}
				>
					{m.otop_dialog_rel_confirm()}
				</button>
			</div>
		</div>
	</dialog>
{/if}

<!-- Unsaved changes prompt -->
{#if unsavedNextTermId}
	<dialog
		bind:this={unsavedDialog}
		aria-labelledby="{dialogUid}-unsaved"
		onclose={() => (unsavedNextTermId = null)}
		class="m-auto max-w-[90vw] min-w-85 rounded-lg border p-0 shadow-xl"
		style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
	>
		<header
			class="border-b px-4 py-2.5"
			style="border-color: {borderColor}; background: {surface2};"
		>
			<h3 id="{dialogUid}-unsaved" class="text-sm font-semibold">{m.otop_unsaved_title()}</h3>
		</header>
		<div class="flex flex-col gap-3 p-4 text-xs">
			<p style="color: {textSecondary};">{m.otop_unsaved_body()}</p>
			<div class="flex justify-end gap-2 pt-1">
				<button
					type="button"
					class="rounded border px-3 py-1.5"
					style="border-color: {borderColor};"
					onclick={() => resolveUnsaved('cancel')}
				>
					{m.otop_dialog_cancel()}
				</button>
				<button
					type="button"
					class="rounded border px-3 py-1.5"
					style="border-color: #EF4444; color: #EF4444;"
					onclick={() => resolveUnsaved('discard')}
				>
					{m.otop_unsaved_discard()}
				</button>
				<button
					type="button"
					class="rounded px-3 py-1.5 font-medium text-white"
					style="background: {accent};"
					onclick={() => resolveUnsaved('save')}
				>
					{m.otop_unsaved_save()}
				</button>
			</div>
		</div>
	</dialog>
{/if}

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
			<h3 id={mergeTitleId} class="text-sm font-semibold">{m.otop_dialog_merge_title()}</h3>
			<button
				type="button"
				aria-label={m.otop_dialog_cancel()}
				onclick={() => mergeDialog?.close()}
			>
				<XIcon class="h-4 w-4" />
			</button>
		</header>
		<div class="flex flex-col gap-3 p-4 text-xs">
			<p style="color: {textSecondary};">{m.otop_dialog_merge_desc()}</p>
			<label class="flex flex-col gap-1">
				<span>{m.otop_dialog_target_label()}</span>
				<input
					type="text"
					bind:value={mergeTargetId}
					placeholder={m.otop_dialog_target_ph()}
					class="rounded border px-2.5 py-1.5"
					style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span>{m.otop_dialog_reason_label()}</span>
				<input
					type="text"
					bind:value={mergeReason}
					placeholder={m.otop_dialog_reason_ph()}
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
					{m.otop_dialog_cancel()}
				</button>
				<button
					type="button"
					class="rounded px-3 py-1.5 font-medium text-white"
					style="background: {accent};"
					disabled={saving || !mergeTargetId.trim()}
					onclick={confirmMerge}
				>
					{m.otop_dialog_confirm_merge()}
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
			<h3 id={rejectTitleId} class="text-sm font-semibold">{m.otop_dialog_reject_title()}</h3>
			<button
				type="button"
				aria-label={m.otop_dialog_cancel()}
				onclick={() => rejectDialog?.close()}
			>
				<XIcon class="h-4 w-4" />
			</button>
		</header>
		<div class="flex flex-col gap-3 p-4 text-xs">
			<label class="flex flex-col gap-1">
				<span>{m.otop_dialog_reject_status()}</span>
				<select
					bind:value={rejectTargetStatus}
					class="rounded border px-2.5 py-1.5"
					style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
				>
					<option value="rejected">{m.otop_status_label_rejected()}</option>
					<option value="deprecated">{m.otop_status_deprecated()}</option>
				</select>
			</label>
			<label class="inline-flex items-center gap-2">
				<input type="checkbox" bind:checked={rejectUnlink} />
				<span>{m.otop_dialog_unlink_label()}</span>
			</label>
			<label class="flex flex-col gap-1">
				<span>{m.otop_dialog_remap_label()}</span>
				<input
					type="text"
					bind:value={rejectRemapId}
					placeholder={m.otop_dialog_target_ph()}
					class="rounded border px-2.5 py-1.5"
					style="background: {inputBg}; border-color: {borderColor}; color: {textPrimary};"
				/>
			</label>
			<label class="flex flex-col gap-1">
				<span>{m.otop_dialog_reason_label()}</span>
				<input
					type="text"
					bind:value={rejectReason}
					placeholder={m.otop_dialog_reason_ph()}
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
					{m.otop_dialog_cancel()}
				</button>
				<button
					type="button"
					class="rounded px-3 py-1.5 font-medium text-white"
					style="background: #EF4444;"
					disabled={saving}
					onclick={confirmReject}
				>
					{m.otop_dialog_confirm_reject()}
				</button>
			</div>
		</div>
	</dialog>
{/if}

<!-- Movable Suppress Artifact Confirmation Dialog -->
{#if suppressAnchor && suppressTargetArtifact}
	<dialog
		bind:this={suppressDialog}
		aria-labelledby={suppressTitleId}
		onclose={() => {
			suppressAnchor = undefined;
			suppressTargetArtifact = null;
		}}
		class="fixed m-0 max-w-[90vw] min-w-80 resize overflow-auto rounded-lg border p-0 shadow-xl select-text"
		style="background: {cardBg}; border-color: {borderColor}; color: {textPrimary};"
	>
		<header
			use:movableDialog={suppressAnchor}
			class="flex cursor-move items-center justify-between border-b px-4 py-2.5"
			style="touch-action: none; border-color: {borderColor}; background: {surface2};"
		>
			<h3 id={suppressTitleId} class="text-sm font-semibold">
				{m.otop_dialog_suppress_artifact_title()}
			</h3>
			<button
				type="button"
				aria-label={m.otop_dialog_cancel()}
				onclick={() => suppressDialog?.close()}
			>
				<XIcon class="h-4 w-4" />
			</button>
		</header>
		<div class="flex flex-col gap-3 p-4 text-xs">
			<p style="color: {textSecondary};">
				{m.otop_dialog_suppress_artifact_body({
					type: suppressTargetArtifact.artifact_type,
					id: suppressTargetArtifact.artifact_id
				})}
			</p>
			<div class="flex justify-end gap-2 pt-1">
				<button
					type="button"
					class="rounded border px-3 py-1.5"
					style="border-color: {borderColor};"
					disabled={suppressSaving}
					onclick={() => suppressDialog?.close()}
				>
					{m.otop_dialog_cancel()}
				</button>
				<button
					type="button"
					class="rounded px-3 py-1.5 font-medium text-white"
					style="background: #EF4444;"
					disabled={suppressSaving}
					onclick={confirmSuppressArtifact}
				>
					{m.otop_dialog_suppress_artifact_confirm()}
				</button>
			</div>
		</div>
	</dialog>
{/if}
