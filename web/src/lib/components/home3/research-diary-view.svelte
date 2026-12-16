<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { onDestroy, onMount, tick } from 'svelte';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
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
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import FlagIcon from '@lucide/svelte/icons/flag';
	import HistoryIcon from '@lucide/svelte/icons/history';
	import PanelLeftCloseIcon from '@lucide/svelte/icons/panel-left-close';
	import PanelLeftOpenIcon from '@lucide/svelte/icons/panel-left-open';
	import ChevronLeftIcon from '@lucide/svelte/icons/chevron-left';
	import ChevronRightIcon from '@lucide/svelte/icons/chevron-right';
	import ChevronDownIcon from '@lucide/svelte/icons/chevron-down';
	import CaseSensitiveIcon from '@lucide/svelte/icons/case-sensitive';
	import WholeWordIcon from '@lucide/svelte/icons/whole-word';
	import RichTextEditor from '$lib/components/shared-ui/rich-text-editor/RichTextEditor.svelte';
	import MarkdownViewer from '$lib/components/shared-ui/markdown-viewer/markdown-viewer.svelte';
	import DatePicker from '$lib/components/shared-ui/date-picker/DatePicker.svelte';
	import TopicPicker from '$lib/components/shared-ui/topic-picker/TopicPicker.svelte';
	import type { SelectedTopic } from '$lib/components/shared-ui/topic-picker/topic-picker';
	import { getLocale } from '$lib/paraglide/runtime';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import ResearchVersionsDialog from './research-versions-dialog.svelte';
	import AgentDocDetail from './AgentDocDetail.svelte';
	import { registerAppControls } from '$lib/page-chat/frontend-controller';
	import {
		extractDocNoHighlightTerms,
		getHighlightSegments,
		isDiaryTimePreset,
		matchesDiaryFilters,
		type DiaryTimePreset,
		type HighlightTerm
	} from './research-diary-filters';
	import {
		MD_SPLITTER_WIDTH,
		MIN_MD_PANEL_WIDTH,
		computeSplitPanelResize,
		computeSyncedScrollTop,
		isMarkdownContent
	} from './research-diary-markdown';
	import {
		AGENT_DOC_LINK_PREFIX,
		closeAgentDocTab,
		isAgentDocId,
		linkifyAgentDocRefs,
		moveAgentDocTab,
		openAgentDocTab,
		parseAgentDocHref,
		reorderAgentDocTab,
		type AgentDocTab
	} from './research-diary-tabs';

	let {
		darkMode = true,
		initialListCollapsed
	}: {
		darkMode: boolean;
		initialListCollapsed?: boolean;
	} = $props();

	interface ResearchDiary {
		id: number;
		user_id: string;
		user_name: string;
		title: string;
		summary: string;
		keywords: string[];
		topics?: SelectedTopic[];
		content: string;
		diary_type: string;
		action: string;
		status?: string;
		document_id: string;
		has_autosave?: boolean;
		created_at: string;
		updated_at: string;
	}

	interface DiaryOption {
		code: string;
		label: string;
		sort_order: number;
	}

	const DEFAULT_DIARY_TYPES: DiaryOption[] = [
		{ code: 'diary', label: 'Diary', sort_order: 1 },
		{ code: 'rqmt', label: 'Requirement', sort_order: 2 },
		{ code: 'design', label: 'Design', sort_order: 3 },
		{ code: 'devdoc', label: 'Development Document', sort_order: 4 },
		{ code: 'user-manual', label: "User's Manual", sort_order: 5 }
	];

	interface DiaryStatusOption {
		code: string;
		labels: Record<string, string>;
		descriptions: Record<string, string>;
		sort_order: number;
	}

	const DEFAULT_DIARY_ACTIONS: DiaryOption[] = [
		{ code: 'none', label: 'none', sort_order: 1 },
		{ code: 'to-read', label: 'to-read', sort_order: 2 },
		{ code: 'put-on-hold', label: 'put-on-hold', sort_order: 3 },
		{ code: 'review-later', label: 'review-later', sort_order: 4 }
	];

	function formatLocalToday(sep = ''): string {
		const now = new Date();
		const y = now.getFullYear();
		const mo = String(now.getMonth() + 1).padStart(2, '0');
		const d = String(now.getDate()).padStart(2, '0');
		return `${y}${sep}${mo}${sep}${d}`;
	}

	function todayYYYYMMDD(): string {
		return formatLocalToday('');
	}

	const maxFilterDate = formatLocalToday('-');

	function parseDocumentId(docId: string): { date: string; seq: string; typeCode: string } | null {
		const match = /^(\d{8})-(\d{2,})-([a-z0-9][a-z0-9_-]*)$/.exec((docId ?? '').trim());
		if (!match) return null;
		return { date: match[1], seq: match[2], typeCode: match[3] };
	}

	function slugifyCode(raw: string): string {
		return raw
			.trim()
			.toLowerCase()
			.replace(/[^a-z0-9_-]+/g, '-')
			.replace(/-+/g, '-')
			.replace(/^-|-$/g, '');
	}

	type PanelMode = 'view' | 'create' | 'edit';

	const STATE_KEY = 'research-diary-view-v1';
	const WIDTH_KEY = 'research-diary-page-width-v1';
	const MD_PANELS_WIDTH_KEY = 'research-diary-md-panels-width-v1';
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
	let searchWholeWord = $state(false);
	let searchCaseSensitive = $state(false);
	let filterTitle = $state('');
	let titleWholeWord = $state(false);
	let titleCaseSensitive = $state(false);
	let filterKeywords = $state('');
	let filterType = $state('');
	let filterTimePreset = $state<DiaryTimePreset>('all');
	let filterDateFrom = $state('');
	let filterDateTo = $state('');
	let filterDocNo = $state('');
	const PAGE_SIZE_OPTIONS = [20, 50, 100, 200, 500, 1000] as const;
	let selectedId = $state<number | null>(null);
	let listCollapsed = $state(false);
	let searchCollapsed = $state(false);
	let pageSize = $state<number>(50);
	let currentPage = $state(1);
	let openTabs = $state<AgentDocTab[]>([]);
	let activeTabDiaryId = $state<number | null>(null);
	let extraDiariesById = $state<Record<number, ResearchDiary>>({});
	let refError = $state('');
	let draggedTabDiaryId = $state<number | null>(null);
	let dragOverTabIndex = $state<number | null>(null);
	let viewContentEl = $state<HTMLElement | null>(null);

	// Viewer / editor mode & form state
	let mode = $state<PanelMode>('view');
	let editingId = $state<number | null>(null);
	let editingOrigDocId = $state('');
	let formTitle = $state('');
	let formSummary = $state('');
	let formKeywords = $state<string[]>([]);
	let kwInput = $state('');
	let formTopics = $state<SelectedTopic[]>([]);
	let topicPickerRef = $state<{ commitPendingInput: () => Promise<boolean> }>();
	let formContent = $state('');
	let isEditingMarkdown = $state(false);
	let formDiaryType = $state('diary');
	let formAction = $state('none');
	let formDocDate = $state(todayYYYYMMDD());
	let formDocSeq = $state('01');
	let loadingNextDocId = $state(false);
	let saving = $state(false);
	let saveError = $state('');

	// Auto-save & versions state
	const AUTOSAVE_DELAY_MS = 3000;
	let savedDiarySnapshot = $state('');
	let autosaveBaseline = $state('');
	let createAutosaveBaseline = '';
	let autosaveDirtySince: number | null = null;
	let autosaveTimer: ReturnType<typeof setTimeout> | undefined;
	let autosaving = $state(false);
	let hasActiveAutosave = $state(false);
	let autosaveRestored = $state(false);
	let autosaveUpdatedAt = $state<string | null>(null);
	let autosaveError = $state('');
	let versionsOpen = $state<{ diaryId: number; title: string; anchor?: DOMRect } | null>(null);

	function snapshotFromDiary(diary: {
		title?: string;
		summary?: string;
		keywords?: string[];
		topics?: SelectedTopic[];
		content?: string;
		diary_type?: string;
		action?: string;
		document_id?: string;
		status?: string;
	}): string {
		return JSON.stringify({
			title: diary.title ?? '',
			summary: diary.summary ?? '',
			keywords: Array.isArray(diary.keywords) ? diary.keywords : [],
			topics: Array.isArray(diary.topics) ? diary.topics : [],
			content: diary.content ?? '',
			diary_type: diary.diary_type || 'diary',
			action: diary.action || 'none',
			status: diary.status || '',
			document_id: diary.document_id ?? ''
		});
	}

	function currentDiarySnapshot(): string {
		return JSON.stringify({
			title: formTitle,
			summary: formSummary,
			keywords: formKeywords,
			topics: formTopics,
			content: formContent,
			diary_type: formDiaryType,
			action: formAction,
			status: formStatus,
			document_id: assembledDocumentId
		});
	}

	let isDirty = $derived.by(() => {
		if (mode === 'edit') {
			const snap = currentDiarySnapshot();
			return (
				hasActiveAutosave ||
				(savedDiarySnapshot !== '' && snap !== savedDiarySnapshot) ||
				(autosaveBaseline !== '' && snap !== autosaveBaseline)
			);
		}
		if (mode === 'create') {
			return (
				formTitle.trim() !== '' ||
				formSummary.trim() !== '' ||
				formKeywords.length > 0 ||
				formTopics.length > 0 ||
				formContent.replace(/<[^>]*>/g, '').trim() !== ''
			);
		}
		return false;
	});

	function clearAutosaveTimer() {
		if (autosaveTimer !== undefined) {
			clearTimeout(autosaveTimer);
			autosaveTimer = undefined;
		}
		autosaveDirtySince = null;
	}

	async function runAutosave() {
		autosaveTimer = undefined;
		if (mode !== 'edit' || editingId === null) {
			autosaveDirtySince = null;
			return;
		}
		const targetId = editingId;
		const snap = currentDiarySnapshot();
		if (snap === autosaveBaseline) {
			autosaveDirtySince = null;
			return;
		}
		autosaving = true;
		autosaveError = '';
		try {
			const res = await fetch(`/api/v1/research/diaries/${targetId}/autosave`, {
				method: 'PUT',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({
					title: formTitle,
					summary: formSummary,
					keywords: formKeywords,
					topics: formTopics,
					content: formContent,
					diary_type: formDiaryType.trim() || 'diary',
					action: formAction.trim() || 'none',
					status: formStatus.trim(),
					document_id: assembledDocumentId
				})
			});
			if (!res.ok) {
				const body = await res.json().catch(() => null);
				throw new Error(body?.error || m.research_autosave_failed());
			}
			const saved = await res.json();
			autosaveBaseline = snap;
			autosaveDirtySince = null;
			hasActiveAutosave = true;
			autosaveRestored = false;
			autosaveUpdatedAt = saved?.updated_at ?? new Date().toISOString();
			diaries = diaries.map((d) => (d.id === targetId ? { ...d, has_autosave: true } : d));
			if (
				mode === 'edit' &&
				editingId === targetId &&
				currentDiarySnapshot() !== autosaveBaseline
			) {
				autosaveDirtySince = Date.now();
				autosaveTimer = setTimeout(() => void runAutosave(), AUTOSAVE_DELAY_MS);
			}
		} catch (e: any) {
			autosaveDirtySince = null;
			autosaveError = `${e?.message ?? m.research_autosave_failed()} (MID-20261211-84)`;
		} finally {
			autosaving = false;
		}
	}

	async function discardAutosave() {
		if (editingId === null) return;
		const targetId = editingId;
		clearAutosaveTimer();
		autosaveError = '';
		try {
			await fetch(`/api/v1/research/diaries/${targetId}/autosave`, {
				method: 'DELETE',
				credentials: 'same-origin'
			});
			hasActiveAutosave = false;
			autosaveRestored = false;
			autosaveUpdatedAt = null;
			diaries = diaries.map((d) => (d.id === targetId ? { ...d, has_autosave: false } : d));
			const orig = diaries.find((d) => d.id === targetId);
			if (orig) {
				applyDiaryToForm(orig);
				const cleanSnap = currentDiarySnapshot();
				savedDiarySnapshot = cleanSnap;
				autosaveBaseline = cleanSnap;
			}
		} catch (e: any) {
			autosaveError = `${e?.message ?? m.research_autosave_discard_failed()} (MID-20261211-11)`;
		}
	}

	function applyDiaryToForm(diary: {
		id: number;
		title: string;
		summary: string;
		keywords: string[];
		topics?: SelectedTopic[];
		content: string;
		diary_type: string;
		action: string;
		status?: string;
		document_id: string;
	}) {
		formTitle = diary.title;
		formSummary = diary.summary ?? '';
		formKeywords = [...(diary.keywords ?? [])];
		kwInput = '';
		formTopics = Array.isArray(diary.topics) ? diary.topics.map((t) => ({ ...t })) : [];
		formContent = diary.content ?? '';
		isEditingMarkdown = isMarkdownContent(formContent);
		formDiaryType = diary.diary_type || 'diary';
		formAction = diary.action || 'none';
		formStatus = diary.status || '';
		const parsed = parseDocumentId(diary.document_id ?? '');
		if (parsed) {
			formDocDate = parsed.date;
			formDocSeq = parsed.seq;
			if (!diary.diary_type) {
				formDiaryType = parsed.typeCode;
			}
		} else {
			formDocDate = todayYYYYMMDD();
			formDocSeq = '01';
			void fetchNextDocSeq(formDocDate, formDiaryType, diary.id);
		}
	}

	function formatTimeShort(iso: string | null): string {
		if (!iso) return '';
		const d = new Date(iso);
		if (Number.isNaN(d.getTime())) return '';
		return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' });
	}

	async function uploadAgentDocImage(file: File): Promise<string | null> {
		try {
			const form = new FormData();
			form.append('file', file);
			const res = await fetch('/api/v1/research/diaries/images', {
				method: 'POST',
				credentials: 'same-origin',
				body: form
			});
			if (!res.ok) {
				const body = await res.json().catch(() => null);
				throw new Error(body?.error || m.research_diary_save_failed());
			}
			const data: { url?: string } = await res.json();
			return data?.url ?? null;
		} catch (e: any) {
			saveError = `${e?.message ?? m.research_diary_save_failed()} (MID-20261211-97)`;
			return null;
		}
	}

	onDestroy(() => {
		clearAutosaveTimer();
	});

	// Dynamic Type & Action pulldown options
	let diaryTypes = $state<DiaryOption[]>([...DEFAULT_DIARY_TYPES]);
	let diaryActions = $state<DiaryOption[]>([...DEFAULT_DIARY_ACTIONS]);
	let addingTypeFrom = $state<'type' | 'docId' | null>(null);
	let newTypeLabel = $state('');
	let newTypeCode = $state('');
	let addingTypeBusy = $state(false);
	let addTypeError = $state('');
	let addingAction = $state(false);
	let newActionLabel = $state('');
	let addingActionBusy = $state(false);
	let addActionError = $state('');
	let formStatus = $state('');
	let diaryStatuses = $state<DiaryStatusOption[]>([]);
	let addingStatus = $state(false);
	let newStatusLabelEn = $state('');
	let newStatusLabelZh = $state('');
	let newStatusDescEn = $state('');
	let newStatusDescZh = $state('');
	let addingStatusBusy = $state(false);
	let addStatusError = $state('');
	let docIdReqCounter = 0;

	let assembledDocumentId = $derived.by(() => {
		const date = formDocDate.trim();
		const seq = formDocSeq.trim();
		const code = formDiaryType.trim();
		if (!date || !seq || !code) return '';
		return `${date}-${seq}-${code}`;
	});

	let availableTypes = $derived.by(() => {
		if (!formDiaryType || diaryTypes.some((t) => t.code === formDiaryType)) {
			return diaryTypes;
		}
		return [...diaryTypes, { code: formDiaryType, label: formDiaryType, sort_order: 999 }];
	});

	let availableActions = $derived.by(() => {
		if (!formAction || diaryActions.some((a) => a.code === formAction)) {
			return diaryActions;
		}
		return [...diaryActions, { code: formAction, label: formAction, sort_order: 999 }];
	});

	function getTypeLabel(code: string): string {
		const found = diaryTypes.find((t) => t.code === code);
		return found ? `${found.label} (${found.code})` : code || 'diary';
	}

	// Status text follows the current language, falling back to English.
	function localized(texts: Record<string, string>, fallback: string): string {
		return texts[getLocale()] || texts['en'] || fallback;
	}

	let availableStatuses = $derived.by(() => {
		if (!formStatus || diaryStatuses.some((s) => s.code === formStatus)) {
			return diaryStatuses;
		}
		return [...diaryStatuses, { code: formStatus, labels: {}, descriptions: {}, sort_order: 999 }];
	});

	function getStatusLabel(code: string): string {
		if (!code) return '';
		const found = diaryStatuses.find((s) => s.code === code);
		return found ? localized(found.labels, code) : code;
	}

	function getStatusDescription(code: string): string {
		const found = diaryStatuses.find((s) => s.code === code);
		return found ? localized(found.descriptions, '') : '';
	}

	function getActionLabel(code: string): string {
		const found = diaryActions.find((a) => a.code === code);
		return found ? found.label : code || 'none';
	}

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
	let mdEditorPanelEl = $state<HTMLDivElement>();
	let mdPreviewPanelEl = $state<HTMLDivElement>();
	let mdEditorRef = $state<{ getScrollElement: () => HTMLDivElement | undefined }>();
	let mdPreviewScrollEl = $state<HTMLDivElement>();
	let mdEditorWidthPx = $state<number | null>(null);
	let mdPreviewWidthPx = $state<number | null>(null);
	let resizingMdPanel = $state<'editor' | 'preview' | null>(null);
	let editorFullScreen = $state(false);

	$effect(() => {
		if (mode !== 'create' && mode !== 'edit' && editorFullScreen) {
			editorFullScreen = false;
		}
	});

	let pageContainerStyle = $derived(
		pageWidthPx === null
			? 'width:100%; max-width:100%;'
			: `width:min(100%, ${pageWidthPx}px); max-width:100%;`
	);

	let mdSplitGridStyle = $derived(
		mdEditorWidthPx !== null && mdPreviewWidthPx !== null
			? `grid-template-columns: minmax(0, ${mdEditorWidthPx}fr) ${MD_SPLITTER_WIDTH}px minmax(0, ${mdPreviewWidthPx}fr);`
			: `grid-template-columns: minmax(0, 1fr) ${MD_SPLITTER_WIDTH}px minmax(0, 1fr);`
	);

	function saveMdPanelWidths(editorWidth: number | null, previewWidth: number | null) {
		mdEditorWidthPx = editorWidth;
		mdPreviewWidthPx = previewWidth;
		if (typeof localStorage !== 'undefined') {
			try {
				if (editorWidth === null || previewWidth === null) {
					localStorage.removeItem(MD_PANELS_WIDTH_KEY);
				} else {
					localStorage.setItem(
						MD_PANELS_WIDTH_KEY,
						JSON.stringify({ editor: editorWidth, preview: previewWidth })
					);
				}
			} catch {
				// Ignore storage errors.
			}
		}
	}

	function saveWidthPref(width: number | null, resetSplitPanels = true) {
		pageWidthPx = width;
		if (resetSplitPanels) {
			saveMdPanelWidths(null, null);
		}
		if (typeof localStorage !== 'undefined') {
			try {
				localStorage.setItem(WIDTH_KEY, width === null ? 'full' : String(width));
			} catch {
				// Ignore storage errors.
			}
		}
	}

	function startMdPanelResize(panel: 'editor' | 'preview', event: PointerEvent) {
		if (!mdEditorPanelEl || !mdPreviewPanelEl || !viewerEl) return;
		event.preventDefault();
		const target = event.currentTarget as HTMLElement;
		target.setPointerCapture(event.pointerId);
		resizingMdPanel = panel;

		const startX = event.clientX;
		const startEditorWidth = mdEditorPanelEl.getBoundingClientRect().width;
		const startPreviewWidth = mdPreviewPanelEl.getBoundingClientRect().width;
		const maxTotalWidth = Math.max(
			MIN_MD_PANEL_WIDTH * 2 + MD_SPLITTER_WIDTH,
			viewerEl.clientWidth - 48
		);

		function onMove(ev: PointerEvent) {
			const next = computeSplitPanelResize({
				panel,
				startEditorWidth,
				startPreviewWidth,
				dx: ev.clientX - startX,
				maxTotalWidth
			});
			mdEditorWidthPx = next.editorWidth;
			mdPreviewWidthPx = next.previewWidth;
			pageWidthPx = next.totalWidth;
		}

		function onUp(ev: PointerEvent) {
			resizingMdPanel = null;
			if (target.hasPointerCapture(ev.pointerId)) {
				target.releasePointerCapture(ev.pointerId);
			}
			window.removeEventListener('pointermove', onMove);
			window.removeEventListener('pointerup', onUp);
			saveMdPanelWidths(mdEditorWidthPx, mdPreviewWidthPx);
			saveWidthPref(pageWidthPx, false);
		}

		window.addEventListener('pointermove', onMove);
		window.addEventListener('pointerup', onUp);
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

	// Bidirectional scroll synchronization between Markdown editor and preview panels
	$effect(() => {
		if (!isEditingMarkdown || (mode !== 'edit' && mode !== 'create')) return;
		const editorScrollEl = mdEditorRef?.getScrollElement();
		const previewScrollEl = mdPreviewScrollEl;
		if (!editorScrollEl || !previewScrollEl) return;

		let ignoreEditorTop: number | null = null;
		let ignorePreviewTop: number | null = null;
		let clearEditorTimer: ReturnType<typeof setTimeout> | undefined;
		let clearPreviewTimer: ReturnType<typeof setTimeout> | undefined;

		function onEditorScroll() {
			if (ignoreEditorTop !== null && Math.abs(editorScrollEl!.scrollTop - ignoreEditorTop) <= 2) {
				ignoreEditorTop = null;
				return;
			}
			const nextTop = computeSyncedScrollTop({
				sourceScrollTop: editorScrollEl!.scrollTop,
				sourceScrollHeight: editorScrollEl!.scrollHeight,
				sourceClientHeight: editorScrollEl!.clientHeight,
				targetScrollHeight: previewScrollEl!.scrollHeight,
				targetClientHeight: previewScrollEl!.clientHeight
			});
			if (Math.abs(previewScrollEl!.scrollTop - nextTop) >= 1) {
				ignorePreviewTop = nextTop;
				clearTimeout(clearPreviewTimer);
				clearPreviewTimer = setTimeout(() => {
					ignorePreviewTop = null;
				}, 100);
				previewScrollEl!.scrollTop = nextTop;
			}
		}

		function onPreviewScroll() {
			if (
				ignorePreviewTop !== null &&
				Math.abs(previewScrollEl!.scrollTop - ignorePreviewTop) <= 2
			) {
				ignorePreviewTop = null;
				return;
			}
			const nextTop = computeSyncedScrollTop({
				sourceScrollTop: previewScrollEl!.scrollTop,
				sourceScrollHeight: previewScrollEl!.scrollHeight,
				sourceClientHeight: previewScrollEl!.clientHeight,
				targetScrollHeight: editorScrollEl!.scrollHeight,
				targetClientHeight: editorScrollEl!.clientHeight
			});
			if (Math.abs(editorScrollEl!.scrollTop - nextTop) >= 1) {
				ignoreEditorTop = nextTop;
				clearTimeout(clearEditorTimer);
				clearEditorTimer = setTimeout(() => {
					ignoreEditorTop = null;
				}, 100);
				editorScrollEl!.scrollTop = nextTop;
			}
		}

		editorScrollEl.addEventListener('scroll', onEditorScroll, { passive: true });
		previewScrollEl.addEventListener('scroll', onPreviewScroll, { passive: true });

		return () => {
			clearTimeout(clearEditorTimer);
			clearTimeout(clearPreviewTimer);
			editorScrollEl.removeEventListener('scroll', onEditorScroll);
			previewScrollEl.removeEventListener('scroll', onPreviewScroll);
		};
	});

	let selectedDiary = $derived(diaries.find((d) => d.id === selectedId) ?? null);
	let activeDiary = $derived.by(() => {
		if (openTabs.length > 1 && activeTabDiaryId !== null) {
			return (
				diaries.find((d) => d.id === activeTabDiaryId) ??
				extraDiariesById[activeTabDiaryId] ??
				selectedDiary
			);
		}
		return selectedDiary;
	});
	let activeIsMarkdown = $derived(isMarkdownContent(activeDiary?.content));
	let activeLinkedMarkdown = $derived(
		activeIsMarkdown ? linkifyAgentDocRefs(activeDiary?.content ?? '') : ''
	);

	// Linkify agent doc IDs inside rendered TipTap HTML when viewing non-markdown docs.
	$effect(() => {
		const el = viewContentEl;
		const content = activeDiary?.content;
		const isMd = activeIsMarkdown;
		if (!el || isMd || !content) return;
		let cancelled = false;
		void tick().then(() => {
			if (cancelled || !el) return;
			const docIdRe = /(?<![/\w-])(\d{8}-\d{2,}-[a-z0-9][a-z0-9_-]{0,63})(?![\w-])/gi;
			const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
			const textNodes: Text[] = [];
			let node = walker.nextNode();
			while (node) {
				const parent = node.parentElement;
				if (
					parent &&
					!parent.closest('a, button, pre, script, style') &&
					docIdRe.test(node.textContent ?? '')
				) {
					textNodes.push(node as Text);
				}
				docIdRe.lastIndex = 0;
				node = walker.nextNode();
			}
			for (const textNode of textNodes) {
				const text = textNode.textContent ?? '';
				docIdRe.lastIndex = 0;
				const frag = document.createDocumentFragment();
				let last = 0;
				let match: RegExpExecArray | null;
				while ((match = docIdRe.exec(text)) !== null) {
					const rawId = match[1];
					const normId = rawId.toLowerCase();
					if (!isAgentDocId(normId)) continue;
					if (match.index > last) {
						frag.appendChild(document.createTextNode(text.slice(last, match.index)));
					}
					const a = document.createElement('a');
					a.href = `${AGENT_DOC_LINK_PREFIX}${normId}`;
					a.textContent = rawId;
					frag.appendChild(a);
					last = match.index + rawId.length;
				}
				if (last > 0) {
					if (last < text.length) {
						frag.appendChild(document.createTextNode(text.slice(last)));
					}
					textNode.replaceWith(frag);
				}
			}
		});
		return () => {
			cancelled = true;
		};
	});

	let filterTypeOptions = $derived.by(() => {
		const seen = new Set(diaryTypes.map((t) => t.code));
		const extras: DiaryOption[] = [];
		for (const d of diaries) {
			const code = d.diary_type?.trim();
			if (code && !seen.has(code)) {
				seen.add(code);
				extras.push({ code, label: code, sort_order: 999 });
			}
		}
		if (filterType && !seen.has(filterType)) {
			extras.push({ code: filterType, label: filterType, sort_order: 999 });
		}
		return extras.length > 0 ? [...diaryTypes, ...extras] : diaryTypes;
	});

	let hasActiveFilters = $derived(
		Boolean(
			searchQuery.trim() ||
				filterTitle.trim() ||
				filterKeywords.trim() ||
				filterType ||
				filterTimePreset !== 'all' ||
				filterDocNo.trim()
		)
	);

	function clearFilters() {
		searchQuery = '';
		searchWholeWord = false;
		searchCaseSensitive = false;
		filterTitle = '';
		titleWholeWord = false;
		titleCaseSensitive = false;
		filterKeywords = '';
		filterType = '';
		filterTimePreset = 'all';
		filterDateFrom = '';
		filterDateTo = '';
		filterDocNo = '';
	}

	let filteredDiaries = $derived.by(() => {
		const criteria = {
			searchQuery,
			searchWholeWord,
			searchCaseSensitive,
			titleQuery: filterTitle,
			titleWholeWord,
			titleCaseSensitive,
			keywordsQuery: filterKeywords,
			docType: filterType,
			timePreset: filterTimePreset,
			dateFrom: filterDateFrom,
			dateTo: filterDateTo,
			docNoPattern: filterDocNo
		};
		return diaries.filter((d) => matchesDiaryFilters(d, criteria, getTypeLabel));
	});

	let searchHighlightTerms = $derived<HighlightTerm[]>(
		searchQuery.trim()
			? [{ query: searchQuery, wholeWord: searchWholeWord, caseSensitive: searchCaseSensitive }]
			: []
	);
	let titleHighlightTerms = $derived<HighlightTerm[]>(
		filterTitle.trim()
			? [
					...searchHighlightTerms,
					{ query: filterTitle, wholeWord: titleWholeWord, caseSensitive: titleCaseSensitive }
				]
			: searchHighlightTerms
	);
	let keywordsHighlightTerms = $derived<HighlightTerm[]>(
		filterKeywords.trim()
			? [...searchHighlightTerms, { query: filterKeywords, wholeWord: false, caseSensitive: false }]
			: searchHighlightTerms
	);
	let docNoHighlightTerms = $derived<HighlightTerm[]>(
		filterDocNo.trim()
			? [...searchHighlightTerms, ...extractDocNoHighlightTerms(filterDocNo)]
			: searchHighlightTerms
	);

	let filterSignature = $derived(
		JSON.stringify([
			searchQuery,
			searchWholeWord,
			searchCaseSensitive,
			filterTitle,
			titleWholeWord,
			titleCaseSensitive,
			filterKeywords,
			filterType,
			filterTimePreset,
			filterDateFrom,
			filterDateTo,
			filterDocNo
		])
	);
	let lastFilterSignature = '';

	let totalPages = $derived(Math.max(1, Math.ceil(filteredDiaries.length / pageSize)));
	let effectivePage = $derived(Math.min(Math.max(1, currentPage), totalPages));
	let pagedDiaries = $derived.by(() => {
		const start = (effectivePage - 1) * pageSize;
		return filteredDiaries.slice(start, start + pageSize);
	});

	function changePageSize(nextSize: number) {
		if (!PAGE_SIZE_OPTIONS.includes(nextSize as (typeof PAGE_SIZE_OPTIONS)[number])) return;
		pageSize = nextSize;
		currentPage = 1;
		listEl?.scrollTo({ top: 0 });
	}

	function goToPage(nextPage: number) {
		const clamped = Math.min(Math.max(1, nextPage), totalPages);
		if (clamped === effectivePage) return;
		currentPage = clamped;
		listEl?.scrollTo({ top: 0 });
	}

	function persistState() {
		if (!mounted || typeof sessionStorage === 'undefined') return;
		try {
			sessionStorage.setItem(
				STATE_KEY,
				JSON.stringify({
					searchQuery,
					searchWholeWord,
					searchCaseSensitive,
					filterTitle,
					titleWholeWord,
					titleCaseSensitive,
					filterKeywords,
					filterType,
					filterTimePreset,
					filterDateFrom,
					filterDateTo,
					filterDocNo,
					selectedId,
					openTabs,
					activeTabDiaryId,
					listCollapsed,
					searchCollapsed,
					pageSize,
					currentPage: effectivePage,
					mode,
					editingId,
					editingOrigDocId,
					formTitle,
					formSummary,
					formKeywords,
					kwInput,
					formTopics,
					formContent,
					isEditingMarkdown,
					formDiaryType,
					formAction,
					formStatus,
					formDocDate,
					formDocSeq,
					hasActiveAutosave,
					autosaveUpdatedAt,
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
			if (typeof saved.searchWholeWord === 'boolean') searchWholeWord = saved.searchWholeWord;
			if (typeof saved.searchCaseSensitive === 'boolean')
				searchCaseSensitive = saved.searchCaseSensitive;
			if (typeof saved.filterTitle === 'string') filterTitle = saved.filterTitle;
			if (typeof saved.titleWholeWord === 'boolean') titleWholeWord = saved.titleWholeWord;
			if (typeof saved.titleCaseSensitive === 'boolean')
				titleCaseSensitive = saved.titleCaseSensitive;
			if (typeof saved.filterKeywords === 'string') filterKeywords = saved.filterKeywords;
			if (typeof saved.filterType === 'string') filterType = saved.filterType;
			if (isDiaryTimePreset(saved.filterTimePreset)) filterTimePreset = saved.filterTimePreset;
			if (typeof saved.filterDateFrom === 'string') filterDateFrom = saved.filterDateFrom;
			if (typeof saved.filterDateTo === 'string') filterDateTo = saved.filterDateTo;
			if (typeof saved.filterDocNo === 'string') filterDocNo = saved.filterDocNo;
			if (typeof saved.selectedId === 'number') selectedId = saved.selectedId;
			if (Array.isArray(saved.openTabs)) {
				const validTabs = saved.openTabs.filter(
					(t: unknown): t is AgentDocTab =>
						Boolean(t) &&
						typeof (t as AgentDocTab).diaryId === 'number' &&
						typeof (t as AgentDocTab).documentId === 'string' &&
						typeof (t as AgentDocTab).title === 'string' &&
						typeof (t as AgentDocTab).isOriginal === 'boolean'
				);
				if (validTabs.length > 1) {
					openTabs = validTabs;
					if (typeof saved.activeTabDiaryId === 'number') {
						activeTabDiaryId = saved.activeTabDiaryId;
					} else {
						activeTabDiaryId = validTabs[0].diaryId;
					}
				}
			}
			if (initialListCollapsed === undefined && typeof saved.listCollapsed === 'boolean') {
				listCollapsed = saved.listCollapsed;
			}
			if (typeof saved.searchCollapsed === 'boolean') searchCollapsed = saved.searchCollapsed;
			if (
				typeof saved.pageSize === 'number' &&
				PAGE_SIZE_OPTIONS.includes(saved.pageSize as (typeof PAGE_SIZE_OPTIONS)[number])
			) {
				pageSize = saved.pageSize;
			}
			if (typeof saved.currentPage === 'number' && saved.currentPage >= 1) {
				currentPage = Math.floor(saved.currentPage);
			}
			lastFilterSignature = filterSignature;
			if (saved.mode === 'view' || saved.mode === 'create' || saved.mode === 'edit') {
				mode = saved.mode;
			}
			if (typeof saved.editingId === 'number') editingId = saved.editingId;
			if (typeof saved.editingOrigDocId === 'string') editingOrigDocId = saved.editingOrigDocId;
			if (typeof saved.formTitle === 'string') formTitle = saved.formTitle;
			if (typeof saved.formSummary === 'string') formSummary = saved.formSummary;
			if (Array.isArray(saved.formKeywords)) formKeywords = saved.formKeywords;
			if (typeof saved.kwInput === 'string') kwInput = saved.kwInput;
			if (Array.isArray(saved.formTopics)) formTopics = saved.formTopics;
			if (typeof saved.formContent === 'string') formContent = saved.formContent;
			if (typeof saved.isEditingMarkdown === 'boolean') {
				isEditingMarkdown = saved.isEditingMarkdown;
			} else {
				isEditingMarkdown = mode === 'edit' && isMarkdownContent(formContent);
			}
			if (typeof saved.formDiaryType === 'string' && saved.formDiaryType)
				formDiaryType = saved.formDiaryType;
			if (typeof saved.formAction === 'string' && saved.formAction) formAction = saved.formAction;
			if (typeof saved.formStatus === 'string') formStatus = saved.formStatus;
			if (typeof saved.formDocDate === 'string' && saved.formDocDate)
				formDocDate = saved.formDocDate;
			if (typeof saved.formDocSeq === 'string' && saved.formDocSeq) formDocSeq = saved.formDocSeq;
			if (typeof saved.hasActiveAutosave === 'boolean') hasActiveAutosave = saved.hasActiveAutosave;
			if (typeof saved.autosaveUpdatedAt === 'string') autosaveUpdatedAt = saved.autosaveUpdatedAt;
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
		searchWholeWord;
		searchCaseSensitive;
		filterTitle;
		titleWholeWord;
		titleCaseSensitive;
		filterKeywords;
		filterType;
		filterTimePreset;
		filterDateFrom;
		filterDateTo;
		filterDocNo;
		selectedId;
		openTabs;
		activeTabDiaryId;
		listCollapsed;
		searchCollapsed;
		pageSize;
		currentPage;
		if (mounted) {
			if (lastFilterSignature !== '' && filterSignature !== lastFilterSignature) {
				currentPage = 1;
			}
			lastFilterSignature = filterSignature;
		}
		mode;
		editingId;
		editingOrigDocId;
		formTitle;
		formSummary;
		formKeywords;
		kwInput;
		formTopics;
		formContent;
		isEditingMarkdown;
		formDiaryType;
		formAction;
		formStatus;
		formDocDate;
		formDocSeq;
		if (mounted && mode === 'create') {
			const snap = currentDiarySnapshot();
			if (isDirty) {
				if (snap !== createAutosaveBaseline) {
					createAutosaveBaseline = snap;
					autosaveUpdatedAt = new Date().toISOString();
				}
			} else if (createAutosaveBaseline !== '' || autosaveUpdatedAt !== null) {
				createAutosaveBaseline = '';
				autosaveUpdatedAt = null;
			}
		}
		persistState();
		if (mounted && mode === 'edit' && editingId !== null && autosaveBaseline !== '') {
			const snap = currentDiarySnapshot();
			if (snap !== autosaveBaseline) {
				if (autosaveDirtySince === null && !autosaving) {
					autosaveDirtySince = Date.now();
					autosaveTimer = setTimeout(() => void runAutosave(), AUTOSAVE_DELAY_MS);
				}
			} else {
				clearAutosaveTimer();
			}
		}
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

	async function refreshDiaries() {
		if (loading) return;
		await Promise.all([loadOptions(), loadDiaries()]);
	}

	async function submitNewStatus() {
		const labelEn = newStatusLabelEn.trim();
		const labelZh = newStatusLabelZh.trim();
		const descEn = newStatusDescEn.trim();
		const descZh = newStatusDescZh.trim();
		if (!labelEn || !labelZh || !descEn || !descZh) return;
		addingStatusBusy = true;
		addStatusError = '';
		try {
			const res = await fetch('/api/v1/research/diaries/statuses', {
				method: 'POST',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({
					labels: { en: labelEn, 'zh-cn': labelZh },
					descriptions: { en: descEn, 'zh-cn': descZh }
				})
			});
			if (!res.ok) {
				const body = await res.json().catch(() => null);
				throw new Error(body?.error || `HTTP ${res.status}`);
			}
			const created: DiaryStatusOption = await res.json();
			diaryStatuses = [...diaryStatuses.filter((s) => s.code !== created.code), created];
			formStatus = created.code;
			addingStatus = false;
			newStatusLabelEn = '';
			newStatusLabelZh = '';
			newStatusDescEn = '';
			newStatusDescZh = '';
		} catch (err) {
			const detail = err instanceof Error ? err.message : '';
			addStatusError = `${detail || m.research_diary_add_status_failed()} (MID-20261212-20)`;
		} finally {
			addingStatusBusy = false;
		}
	}

	async function loadOptions() {
		try {
			const [typesRes, actionsRes] = await Promise.all([
				fetch('/api/v1/research/diaries/types', { credentials: 'same-origin' }),
				fetch('/api/v1/research/diaries/actions', { credentials: 'same-origin' })
			]);
			if (typesRes.ok) {
				const loaded: DiaryOption[] = await typesRes.json();
				if (Array.isArray(loaded) && loaded.length > 0) diaryTypes = loaded;
			}
			if (actionsRes.ok) {
				const loaded: DiaryOption[] = await actionsRes.json();
				if (Array.isArray(loaded) && loaded.length > 0) diaryActions = loaded;
			}
			const statusesRes = await fetch('/api/v1/research/diaries/statuses', {
				credentials: 'same-origin'
			});
			if (statusesRes.ok) {
				const loaded: DiaryStatusOption[] = await statusesRes.json();
				if (Array.isArray(loaded)) diaryStatuses = loaded;
			}
		} catch {
			// Keep defaults if option loading fails.
		}
	}

	async function fetchNextDocSeq(dateStr: string, typeCode: string, excludeId: number | null) {
		if (!/^\d{8}$/.test(dateStr) || !typeCode) return;
		if (mode === 'edit' && editingOrigDocId) {
			const orig = parseDocumentId(editingOrigDocId);
			if (orig && orig.date === dateStr && orig.typeCode === typeCode) {
				formDocSeq = orig.seq;
				return;
			}
		}
		const reqId = ++docIdReqCounter;
		loadingNextDocId = true;
		try {
			const params = new URLSearchParams({ date: dateStr, type_code: typeCode });
			if (excludeId !== null && excludeId > 0) {
				params.set('exclude_id', String(excludeId));
			}
			const res = await fetch(`/api/v1/research/diaries/next-doc-id?${params.toString()}`, {
				credentials: 'same-origin'
			});
			if (!res.ok) return;
			const data: { seq?: string } = await res.json();
			if (reqId === docIdReqCounter && data?.seq) {
				formDocSeq = data.seq;
			}
		} catch {
			// Leave current sequence intact on transient error.
		} finally {
			if (reqId === docIdReqCounter) {
				loadingNextDocId = false;
			}
		}
	}

	function handleTypeChange(nextType: string) {
		formDiaryType = nextType;
		void fetchNextDocSeq(formDocDate, nextType, mode === 'edit' ? editingId : null);
	}

	function handleDocDateInput(nextRaw: string) {
		const digits = nextRaw.replace(/\D/g, '').slice(0, 8);
		formDocDate = digits;
		if (/^\d{8}$/.test(digits)) {
			void fetchNextDocSeq(digits, formDiaryType, mode === 'edit' ? editingId : null);
		}
	}

	async function submitNewType() {
		const label = newTypeLabel.trim();
		const code = slugifyCode(newTypeCode.trim() || label);
		if (!code) return;
		addingTypeBusy = true;
		addTypeError = '';
		try {
			const res = await fetch('/api/v1/research/diaries/types', {
				method: 'POST',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ code, label: label || code })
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
			const created: DiaryOption = await res.json();
			diaryTypes = [...diaryTypes.filter((t) => t.code !== created.code), created];
			addingTypeFrom = null;
			newTypeLabel = '';
			newTypeCode = '';
			handleTypeChange(created.code);
		} catch (err: any) {
			addTypeError = `${err?.message ?? m.research_diary_add_type_failed()} (MID-20261211-75)`;
		} finally {
			addingTypeBusy = false;
		}
	}

	async function submitNewAction() {
		const label = newActionLabel.trim();
		const code = slugifyCode(label);
		if (!code) return;
		addingActionBusy = true;
		addActionError = '';
		try {
			const res = await fetch('/api/v1/research/diaries/actions', {
				method: 'POST',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ code, label: label || code })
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
			const created: DiaryOption = await res.json();
			diaryActions = [...diaryActions.filter((a) => a.code !== created.code), created];
			formAction = created.code;
			addingAction = false;
			newActionLabel = '';
		} catch (err: any) {
			addActionError = `${err?.message ?? m.research_diary_add_action_failed()} (MID-20261211-10)`;
		} finally {
			addingActionBusy = false;
		}
	}

	function summarizeFilteredDocs(): string {
		const matches = filteredDiaries;
		if (matches.length === 0) {
			return '0 matching agent docs found';
		}
		const preview = matches
			.slice(0, 10)
			.map((d) => `${d.document_id || `#${d.id}`} (${d.title || 'Untitled'})`)
			.join(', ');
		const extra = matches.length > 10 ? `, and ${matches.length - 10} more` : '';
		return `${matches.length} matching agent doc${matches.length === 1 ? '' : 's'}: ${preview}${extra}`;
	}

	$effect(() => {
		const unregister = registerAppControls(
			'agent_docs',
			[
				{
					app: 'agent_docs',
					name: 'set_filters',
					description:
						'Expand the Agent Docs list/search pane if collapsed and apply search and filter fields.',
					inputSchema: {
						type: 'object',
						properties: {
							query: { type: 'string' },
							type: { type: 'string' },
							time: { type: 'string', enum: ['all', 'today', '3d', '7d', '14d', 'since', 'before', 'custom'] },
							date_from: { type: 'string' },
							date_to: { type: 'string' },
							title: { type: 'string' },
							keywords: { type: 'string' },
							document_id: { type: 'string' }
						}
					},
					safety: 'read_only',
					execute: async (args) => {
						if (diaries.length === 0 && !loading) {
							await loadDiaries();
						}
						listCollapsed = false;
						searchCollapsed = false;
						if (typeof args.query === 'string') searchQuery = args.query;
						if (typeof args.type === 'string') filterType = args.type === 'all' ? '' : args.type;
						if (typeof args.time === 'string') {
							if (!isDiaryTimePreset(args.time)) {
								return {
									ok: false,
									message: `Invalid time preset "${args.time}"; allowed: all, today, 3d, 7d, 14d, since, before, custom (MID-20261217-20)`
								};
							}
							filterTimePreset = args.time;
						}
						if (typeof args.date_from === 'string') filterDateFrom = args.date_from;
						if (typeof args.date_to === 'string') filterDateTo = args.date_to;
						if (typeof args.title === 'string') filterTitle = args.title;
						if (typeof args.keywords === 'string') filterKeywords = args.keywords;
						if (typeof args.document_id === 'string') filterDocNo = args.document_id;
						currentPage = 1;
						return {
							ok: true,
							message: `Updated Agent Docs filters; ${summarizeFilteredDocs()} (MID-20261217-33)`
						};
					}
				},
				{
					app: 'agent_docs',
					name: 'reset_filters',
					description: 'Clear all Agent Docs search and filter fields.',
					inputSchema: { type: 'object', properties: {} },
					safety: 'read_only',
					execute: async () => {
						if (diaries.length === 0 && !loading) {
							await loadDiaries();
						}
						clearFilters();
						currentPage = 1;
						return {
							ok: true,
							message: `Cleared all Agent Docs filters; ${summarizeFilteredDocs()} (MID-20261217-49)`
						};
					}
				},
				{
					app: 'agent_docs',
					name: 'expand_list',
					description: 'Expand the left Agent Docs search and document list pane.',
					inputSchema: { type: 'object', properties: {} },
					safety: 'read_only',
					execute: () => {
						listCollapsed = false;
						return { ok: true, message: 'Expanded Agent Docs list pane (MID-20261217-61)' };
					}
				},
				{
					app: 'agent_docs',
					name: 'collapse_list',
					description: 'Collapse the left Agent Docs search and document list pane.',
					inputSchema: { type: 'object', properties: {} },
					safety: 'read_only',
					execute: () => {
						listCollapsed = true;
						return { ok: true, message: 'Collapsed Agent Docs list pane (MID-20261217-71)' };
					}
				},
				{
					app: 'agent_docs',
					name: 'select_doc',
					description: 'Select an Agent Doc by its document ID so it displays in the detail view.',
					inputSchema: {
						type: 'object',
						properties: { document_id: { type: 'string' } },
						required: ['document_id']
					},
					safety: 'read_only',
					execute: async (args) => {
						const docId = String(args.document_id ?? '').trim();
						if (!docId) {
							return { ok: false, message: 'select_doc requires a document_id (MID-20261217-86)' };
						}
						if (diaries.length === 0 && !loading) {
							await loadDiaries();
						}
						const match = diaries.find((d) => d.document_id.toLowerCase() === docId.toLowerCase());
						if (!match) {
							return { ok: false, message: `Agent Doc "${docId}" was not found (MID-20261217-93)` };
						}
						selectDiary(match);
						return {
							ok: true,
							message: `Selected Agent Doc ${match.document_id} (${match.title}) (MID-20261217-98)`
						};
					}
				}
			],
			() => ({
				listCollapsed,
				filters: {
					query: searchQuery,
					type: filterType || 'all',
					time: filterTimePreset,
					title: filterTitle,
					keywords: filterKeywords,
					document_id: filterDocNo
				},
				selectedDocumentId: selectedDiary?.document_id ?? null,
				matchingCount: filteredDiaries.length
			})
		);
		return unregister;
	});

	onMount(async () => {
		if (initialListCollapsed !== undefined) {
			listCollapsed = initialListCollapsed;
		}
		if (typeof localStorage !== 'undefined') {
			try {
				const rawW = localStorage.getItem(WIDTH_KEY);
				if (rawW === 'full') pageWidthPx = null;
				else if (rawW) {
					const parsed = Number(rawW);
					if (Number.isFinite(parsed) && parsed >= MIN_PAGE_WIDTH) pageWidthPx = parsed;
				}
				const rawPanels = localStorage.getItem(MD_PANELS_WIDTH_KEY);
				if (rawPanels) {
					const parsed = JSON.parse(rawPanels);
					if (
						typeof parsed?.editor === 'number' &&
						typeof parsed?.preview === 'number' &&
						Number.isFinite(parsed.editor) &&
						Number.isFinite(parsed.preview) &&
						parsed.editor >= MIN_MD_PANEL_WIDTH &&
						parsed.preview >= MIN_MD_PANEL_WIDTH
					) {
						mdEditorWidthPx = parsed.editor;
						mdPreviewWidthPx = parsed.preview;
					}
				}
			} catch {
				// Ignore storage errors.
			}
		}
		const scroll = restoreState();
		if (mode === 'create') {
			createAutosaveBaseline = currentDiarySnapshot();
		}
		mounted = true;
		await Promise.all([loadOptions(), loadDiaries()]);
		if (mode === 'edit' && editingId !== null) {
			const targetId = editingId;
			const orig = diaries.find((d) => d.id === targetId);
			if (orig) {
				savedDiarySnapshot = snapshotFromDiary(orig);
			}
			let serverBaseline = savedDiarySnapshot;
			try {
				const res = await fetch(`/api/v1/research/diaries/${targetId}/autosave`, {
					credentials: 'same-origin'
				});
				if (res.ok && res.status === 200) {
					const draft = await res.json();
					if (mode === 'edit' && editingId === targetId && draft) {
						hasActiveAutosave = true;
						autosaveUpdatedAt = draft.updated_at ?? autosaveUpdatedAt;
						serverBaseline = snapshotFromDiary({
							title: draft.title ?? orig?.title,
							summary: draft.summary ?? '',
							keywords: Array.isArray(draft.keywords) ? draft.keywords : [],
							topics: Array.isArray(draft.topics) ? draft.topics : [],
							content: draft.content ?? '',
							diary_type: draft.diary_type || orig?.diary_type || 'diary',
							action: draft.action || orig?.action || 'none',
							status: draft.status || orig?.status || '',
							document_id: draft.document_id ?? orig?.document_id ?? ''
						});
					}
				} else if (res.status === 204 && mode === 'edit' && editingId === targetId) {
					hasActiveAutosave = false;
					autosaveUpdatedAt = null;
				}
			} catch {
				// Keep restored autosave metadata if lookup fails.
			}
			if (mode === 'edit' && editingId === targetId) {
				autosaveBaseline = serverBaseline || currentDiarySnapshot();
			}
		}
		await tick();
		if (listEl && scroll.listScrollTop) listEl.scrollTop = scroll.listScrollTop;
		if (viewerEl && scroll.viewerScrollTop) viewerEl.scrollTop = scroll.viewerScrollTop;
		// ?doc=<document ID> opens that doc, as the agent doc window's Edit asks
		// (openspec send-page-and-page-actions). Unsaved editing is left alone.
		const wanted = new URL(window.location.href).searchParams.get('doc');
		if (wanted && mode === 'view') {
			const target = await findDiaryByDocumentId(wanted);
			if (target) {
				if (!diaries.some((d) => d.id === target.id)) diaries = [target, ...diaries];
				selectDiary(target);
			} else {
				refError = m.research_diary_ref_not_found({ docId: wanted });
			}
		}
	});

	function selectDiary(diary: ResearchDiary) {
		selectedId = diary.id;
		openTabs = [];
		activeTabDiaryId = null;
		refError = '';
		mode = 'view';
		saveError = '';
	}

	async function findDiaryByDocumentId(docId: string): Promise<ResearchDiary | null> {
		const target = docId.trim().toLowerCase();
		if (!target) return null;
		const local =
			diaries.find((d) => d.document_id?.trim().toLowerCase() === target) ??
			Object.values(extraDiariesById).find((d) => d.document_id?.trim().toLowerCase() === target);
		if (local) return local;

		try {
			const res = await fetch(`/api/v1/research/diaries?q=${encodeURIComponent(docId)}`, {
				credentials: 'same-origin'
			});
			if (!res.ok) return null;
			const list: ResearchDiary[] = await res.json();
			const match = list.find((d) => d.document_id?.trim().toLowerCase() === target) ?? null;
			if (match) {
				extraDiariesById = { ...extraDiariesById, [match.id]: match };
			}
			return match;
		} catch {
			return null;
		}
	}

	async function openAgentDocRef(docId: string) {
		refError = '';
		const target = await findDiaryByDocumentId(docId);
		if (!target) {
			refError = m.research_diary_ref_not_found({ docId });
			return;
		}
		const orig = selectedDiary ?? activeDiary;
		if (!orig) return;

		const res = openAgentDocTab(
			openTabs,
			{
				diaryId: orig.id,
				documentId: orig.document_id || String(orig.id),
				title: orig.title
			},
			{
				diaryId: target.id,
				documentId: target.document_id || String(target.id),
				title: target.title
			}
		);
		openTabs = res.tabs;
		activeTabDiaryId = res.activeDiaryId;
		if (viewerEl) viewerEl.scrollTop = 0;
	}

	function handleViewerContentClick(event: MouseEvent) {
		const anchor = (event.target as HTMLElement | null)?.closest('a');
		if (!anchor) return;
		const docId = parseAgentDocHref(anchor.getAttribute('href'));
		if (!docId) return;
		event.preventDefault();
		event.stopPropagation();
		void openAgentDocRef(docId);
	}

	function selectTab(diaryId: number) {
		refError = '';
		activeTabDiaryId = diaryId;
		if (viewerEl) viewerEl.scrollTop = 0;
	}

	function handleMoveTab(diaryId: number, direction: 'left' | 'right', event: MouseEvent) {
		event.stopPropagation();
		openTabs = moveAgentDocTab(openTabs, diaryId, direction);
	}

	function handleCloseTab(diaryId: number, event: MouseEvent) {
		event.stopPropagation();
		const res = closeAgentDocTab(openTabs, activeTabDiaryId, diaryId);
		openTabs = res.tabs;
		activeTabDiaryId = res.activeDiaryId;
	}

	function handleTabDragStart(diaryId: number, idx: number, event: DragEvent) {
		if (idx === 0) {
			event.preventDefault();
			return;
		}
		draggedTabDiaryId = diaryId;
		if (event.dataTransfer) {
			event.dataTransfer.effectAllowed = 'move';
			event.dataTransfer.setData('text/plain', String(diaryId));
		}
	}

	function handleTabDragOver(idx: number, event: DragEvent) {
		if (draggedTabDiaryId === null || idx === 0) return;
		event.preventDefault();
		if (event.dataTransfer) event.dataTransfer.dropEffect = 'move';
		dragOverTabIndex = idx;
	}

	function handleTabDrop(idx: number, event: DragEvent) {
		event.preventDefault();
		if (draggedTabDiaryId !== null && idx >= 1) {
			openTabs = reorderAgentDocTab(openTabs, draggedTabDiaryId, idx);
		}
		draggedTabDiaryId = null;
		dragOverTabIndex = null;
	}

	function handleTabDragEnd() {
		draggedTabDiaryId = null;
		dragOverTabIndex = null;
	}

	function startCreate() {
		clearAutosaveTimer();
		savedDiarySnapshot = '';
		autosaveBaseline = '';
		createAutosaveBaseline = '';
		hasActiveAutosave = false;
		autosaveRestored = false;
		autosaveUpdatedAt = null;
		autosaveError = '';
		mode = 'create';
		editingId = null;
		editingOrigDocId = '';
		formTitle = '';
		formSummary = '';
		formKeywords = [];
		kwInput = '';
		formTopics = [];
		formContent = '';
		isEditingMarkdown = false;
		formDiaryType = 'diary';
		formAction = 'none';
		formStatus = '';
		formDocDate = todayYYYYMMDD();
		formDocSeq = '01';
		addingTypeFrom = null;
		addingAction = false;
		addTypeError = '';
		addActionError = '';
		saveError = '';
		void fetchNextDocSeq(formDocDate, formDiaryType, null);
	}

	async function startEdit(diary: ResearchDiary) {
		clearAutosaveTimer();
		savedDiarySnapshot = '';
		autosaveBaseline = '';
		createAutosaveBaseline = '';
		hasActiveAutosave = false;
		autosaveRestored = false;
		autosaveUpdatedAt = null;
		autosaveError = '';
		if (openTabs.length === 0) {
			selectedId = diary.id;
		}
		mode = 'edit';
		editingId = diary.id;
		editingOrigDocId = diary.document_id ?? '';
		addingTypeFrom = null;
		addingAction = false;
		addTypeError = '';
		addActionError = '';
		saveError = '';
		applyDiaryToForm(diary);
		savedDiarySnapshot = currentDiarySnapshot();
		try {
			const res = await fetch(`/api/v1/research/diaries/${diary.id}/autosave`, {
				credentials: 'same-origin'
			});
			if (res.ok && res.status === 200) {
				const draft = await res.json();
				if (mode === 'edit' && editingId === diary.id && draft) {
					applyDiaryToForm({
						id: diary.id,
						title: draft.title ?? diary.title,
						summary: draft.summary ?? '',
						keywords: Array.isArray(draft.keywords) ? draft.keywords : [],
						topics: Array.isArray(draft.topics) ? draft.topics : [],
						content: draft.content ?? '',
						diary_type: draft.diary_type || diary.diary_type || 'diary',
						action: draft.action || diary.action || 'none',
						status: draft.status || diary.status || '',
						document_id: draft.document_id ?? diary.document_id ?? ''
					});
					hasActiveAutosave = true;
					autosaveRestored = true;
					autosaveUpdatedAt = draft.updated_at ?? null;
				}
			}
		} catch {
			// Fall back to the saved record if autosave lookup fails.
		}
		if (mode === 'edit' && editingId === diary.id) {
			autosaveBaseline = currentDiarySnapshot();
		}
	}

	function cancelForm() {
		clearAutosaveTimer();
		savedDiarySnapshot = '';
		autosaveBaseline = '';
		createAutosaveBaseline = '';
		hasActiveAutosave = false;
		autosaveRestored = false;
		autosaveUpdatedAt = null;
		mode = 'view';
		editingId = null;
		editingOrigDocId = '';
		isEditingMarkdown = false;
		addingTypeFrom = null;
		addingAction = false;
		saveError = '';
		autosaveError = '';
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
		const docId = assembledDocumentId;
		if (docId && !parseDocumentId(docId)) {
			saveError = `${m.research_diary_doc_id_invalid()} (MID-20261211-32)`;
			return;
		}
		if (kwInput.trim()) {
			addKeyword();
		}
		if (topicPickerRef) {
			const ok = await topicPickerRef.commitPendingInput();
			if (!ok) return;
		}
		saving = true;
		saveError = '';
		clearAutosaveTimer();
		const payload = {
			title: formTitle.trim(),
			summary: formSummary.trim(),
			keywords: formKeywords,
			topics: formTopics,
			content: formContent,
			diary_type: formDiaryType.trim() || 'diary',
			action: formAction.trim() || 'none',
			status: formStatus.trim(),
			document_id: docId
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
				diaries = diaries.map((d) => (d.id === saved.id ? { ...saved, has_autosave: false } : d));
				if (extraDiariesById[saved.id]) {
					extraDiariesById = {
						...extraDiariesById,
						[saved.id]: { ...saved, has_autosave: false }
					};
				}
				openTabs = openTabs.map((t) =>
					t.diaryId === saved.id
						? {
								...t,
								documentId: saved.document_id || String(saved.id),
								title: saved.title
							}
						: t
				);
			} else {
				diaries = [{ ...saved, has_autosave: false }, ...diaries];
				openTabs = [];
				activeTabDiaryId = null;
			}
			hasActiveAutosave = false;
			autosaveRestored = false;
			autosaveUpdatedAt = null;
			savedDiarySnapshot = '';
			autosaveBaseline = '';
			createAutosaveBaseline = '';
			if (openTabs.length > 1 && isEdit) {
				activeTabDiaryId = saved.id;
			} else {
				selectedId = saved.id;
			}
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
			if (extraDiariesById[removedId]) {
				const { [removedId]: _removed, ...rest } = extraDiariesById;
				extraDiariesById = rest;
			}
			if (openTabs.length > 0) {
				if (openTabs[0].diaryId === removedId) {
					openTabs = [];
					activeTabDiaryId = null;
				} else if (openTabs.some((t) => t.diaryId === removedId)) {
					const res = closeAgentDocTab(openTabs, activeTabDiaryId, removedId);
					openTabs = res.tabs;
					activeTabDiaryId = res.activeDiaryId;
				}
			}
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

	let summaryEl = $state<HTMLTextAreaElement>();

	function autoResizeSummary(el: HTMLTextAreaElement | undefined) {
		if (!el) return;
		el.style.height = 'auto';
		const border = el.offsetHeight - el.clientHeight;
		el.style.height = `${el.scrollHeight + border}px`;
	}

	$effect(() => {
		const el = summaryEl;
		formSummary;
		mode;
		pageWidthPx;
		listCollapsed;
		if (!el) return;
		autoResizeSummary(el);
		if (typeof ResizeObserver === 'undefined') return;
		let lastWidth = el.clientWidth;
		const observer = new ResizeObserver(() => {
			if (el.clientWidth !== lastWidth) {
				lastWidth = el.clientWidth;
				autoResizeSummary(el);
			}
		});
		observer.observe(el);
		return () => observer.disconnect();
	});

	function formatDate(iso: string): string {
		if (!iso) return '—';
		const d = new Date(iso);
		if (Number.isNaN(d.getTime())) return iso;
		return d.toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' });
	}
</script>

{#snippet highlightedText(text: string, terms: HighlightTerm[])}
	{#each getHighlightSegments(text, terms) as seg}
		{#if seg.matched}
			<mark class="rounded-[2px]" style="background-color:#ffff00; color:#000000;">{seg.text}</mark>
		{:else}
			{seg.text}
		{/if}
	{/each}
{/snippet}

{#snippet addTypeForm()}
	<div
		class="mt-1 flex flex-col gap-2 rounded-lg border p-2.5"
		style="background:{surface2}; border-color:{borderColor};"
	>
		<div class="flex flex-col gap-1.5 sm:flex-row">
			<input
				type="text"
				bind:value={newTypeLabel}
				onkeydown={(e) => {
					if (e.key === 'Enter') {
						e.preventDefault();
						void submitNewType();
					}
				}}
				placeholder={m.research_diary_new_type_label_placeholder()}
				aria-label={m.research_diary_new_type_label_placeholder()}
				class="min-w-0 flex-1 rounded-md border px-2 py-1 text-xs outline-none"
				style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
			/>
			<input
				type="text"
				bind:value={newTypeCode}
				onkeydown={(e) => {
					if (e.key === 'Enter') {
						e.preventDefault();
						void submitNewType();
					}
				}}
				placeholder={m.research_diary_new_type_code_placeholder()}
				aria-label={m.research_diary_new_type_code_placeholder()}
				class="min-w-0 flex-1 rounded-md border px-2 py-1 font-mono text-xs outline-none"
				style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
			/>
		</div>
		{#if addTypeError}
			<p class="text-[11px]" style="color:{danger};">{addTypeError}</p>
		{/if}
		<div class="flex justify-end gap-1.5">
			<button
				type="button"
				onclick={() => {
					addingTypeFrom = null;
					addTypeError = '';
				}}
				class="rounded-md border px-2.5 py-1 text-[11px] font-medium"
				style="border-color:{borderColor}; color:{textSecondary}; background:{cardBg};"
			>
				{m.research_diary_cancel()}
			</button>
			<button
				type="button"
				onclick={submitNewType}
				disabled={addingTypeBusy || (!newTypeLabel.trim() && !newTypeCode.trim())}
				class="inline-flex items-center gap-1 rounded-md px-2.5 py-1 text-[11px] font-medium text-white disabled:opacity-50"
				style="background:{accent};"
			>
				{#if addingTypeBusy}
					<LoaderIcon class="h-3 w-3 animate-spin" />
				{/if}
				{m.research_diary_add_keyword()}
			</button>
		</div>
	</div>
{/snippet}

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
				<button
					type="button"
					onclick={refreshDiaries}
					disabled={loading}
					aria-label={m.research_diary_refresh()}
					title={m.research_diary_refresh()}
					class="inline-flex h-7 w-7 items-center justify-center rounded-lg border transition-colors hover:opacity-85 disabled:cursor-not-allowed disabled:opacity-50"
					style="background:{surface2}; border-color:{borderColor}; color:{textSecondary};"
				>
					<RefreshCwIcon class="h-3.5 w-3.5 {loading ? 'animate-spin' : ''}" />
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
					<div class="flex shrink-0 items-center gap-1.5">
						<button
							type="button"
							onclick={refreshDiaries}
							disabled={loading}
							aria-label={m.research_diary_refresh()}
							title={m.research_diary_refresh()}
							class="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border transition-colors hover:opacity-85 disabled:cursor-not-allowed disabled:opacity-50"
							style="background:{surface2}; border-color:{borderColor}; color:{textSecondary};"
						>
							<RefreshCwIcon class="h-3.5 w-3.5 {loading ? 'animate-spin' : ''}" />
						</button>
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
				</div>

				<!-- Search & Filters (foldable) -->
				<div class="flex flex-col border-b" style="border-color:{borderColor};">
					<div class="flex items-center justify-between gap-2 px-3 py-2">
						<button
							type="button"
							onclick={() => (searchCollapsed = !searchCollapsed)}
							aria-expanded={!searchCollapsed}
							class="flex min-w-0 flex-1 items-center gap-1.5 text-left text-xs font-medium transition-opacity hover:opacity-80"
							style="color:{textSecondary};"
						>
							{#if searchCollapsed}
								<ChevronRightIcon class="h-3.5 w-3.5 shrink-0" />
							{:else}
								<ChevronDownIcon class="h-3.5 w-3.5 shrink-0" />
							{/if}
							<SearchIcon class="h-3.5 w-3.5 shrink-0" style="color:{textMuted};" />
							<span class="truncate">{m.research_diary_search_filters()}</span>
							{#if searchCollapsed && hasActiveFilters}
								<span
									class="inline-flex shrink-0 items-center rounded px-1.5 py-0.5 text-[10px] font-medium"
									style="background:{accentTint}; color:{accent};"
								>
									{m.research_diary_filters_active()}
								</span>
							{/if}
						</button>
						{#if hasActiveFilters}
							<button
								type="button"
								onclick={clearFilters}
								class="shrink-0 rounded-md border px-2 py-0.5 text-[11px] font-medium transition-opacity hover:opacity-85"
								style="background:{surface2}; border-color:{borderColor}; color:{textSecondary};"
							>
								{m.research_diary_filter_reset()}
							</button>
						{/if}
					</div>
					{#if !searchCollapsed}
						<div class="flex flex-col gap-2 px-3 pb-2.5">
							<div class="flex items-center gap-1.5">
								<div
									class="flex min-w-0 flex-1 items-center gap-2 rounded-lg border px-2.5 py-1.5"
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
									<div class="flex shrink-0 items-center gap-0.5">
										<button
											type="button"
											onclick={() => (searchCaseSensitive = !searchCaseSensitive)}
											aria-pressed={searchCaseSensitive}
											aria-label={m.research_diary_filter_case_sensitive()}
											title={m.research_diary_filter_case_sensitive()}
											class="rounded border p-0.5 transition-colors hover:opacity-85"
											style={searchCaseSensitive
												? `background:${accentTint}; color:${accent}; border-color:${accent};`
												: `background:transparent; color:${textMuted}; border-color:transparent;`}
										>
											<CaseSensitiveIcon class="h-3.5 w-3.5" />
										</button>
										<button
											type="button"
											onclick={() => (searchWholeWord = !searchWholeWord)}
											aria-pressed={searchWholeWord}
											aria-label={m.research_diary_filter_whole_word()}
											title={m.research_diary_filter_whole_word()}
											class="rounded border p-0.5 transition-colors hover:opacity-85"
											style={searchWholeWord
												? `background:${accentTint}; color:${accent}; border-color:${accent};`
												: `background:transparent; color:${textMuted}; border-color:transparent;`}
										>
											<WholeWordIcon class="h-3.5 w-3.5" />
										</button>
									</div>
								</div>
								<button
									type="button"
									onclick={clearFilters}
									disabled={!hasActiveFilters}
									class="shrink-0 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-opacity hover:opacity-85 disabled:cursor-not-allowed disabled:opacity-45"
									style="background:{surface2}; border-color:{borderColor}; color:{textSecondary};"
								>
									{m.research_diary_filter_reset()}
								</button>
							</div>

							<!-- By Document Type & By Time -->
							<div class="grid grid-cols-2 gap-1.5">
								<div class="flex min-w-0 flex-col gap-1">
									<label
										for="research-diary-filter-type"
										class="text-[10px] font-medium"
										style="color:{textMuted};"
									>
										{m.research_diary_filter_by_type()}
									</label>
									<select
										id="research-diary-filter-type"
										bind:value={filterType}
										aria-label={m.research_diary_filter_by_type()}
										class="w-full min-w-0 rounded-md border px-2 py-1 text-xs outline-none"
										style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
									>
										<option value="">{m.research_diary_filter_all_types()}</option>
										{#each filterTypeOptions as opt (opt.code)}
											<option value={opt.code}>{opt.label} ({opt.code})</option>
										{/each}
									</select>
								</div>

								<div class="flex min-w-0 flex-col gap-1">
									<label
										for="research-diary-filter-time"
										class="text-[10px] font-medium"
										style="color:{textMuted};"
									>
										{m.research_diary_filter_by_time()}
									</label>
									<select
										id="research-diary-filter-time"
										bind:value={filterTimePreset}
										aria-label={m.research_diary_filter_by_time()}
										class="w-full min-w-0 rounded-md border px-2 py-1 text-xs outline-none"
										style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
									>
										<option value="all">{m.research_diary_filter_time_all()}</option>
										<option value="today">{m.research_diary_filter_time_today()}</option>
										<option value="3d">{m.research_diary_filter_time_3d()}</option>
										<option value="7d">{m.research_diary_filter_time_7d()}</option>
										<option value="14d">{m.research_diary_filter_time_14d()}</option>
										<option value="since">{m.research_diary_filter_time_since()}</option>
										<option value="before">{m.research_diary_filter_time_before()}</option>
										<option value="custom">{m.research_diary_filter_time_custom()}</option>
									</select>
								</div>
							</div>

							{#if filterTimePreset === 'since'}
								<div class="flex min-w-0 flex-col gap-1">
									<span class="text-[10px] font-medium" style="color:{textMuted};">
										{m.research_diary_filter_date_from()}
									</span>
									<div class="text-xs">
										<DatePicker
											bind:value={filterDateFrom}
											max={maxFilterDate}
											{darkMode}
											width="100%"
											ariaLabel={m.research_diary_filter_date_from()}
											clearLabel={m.research_diary_filter_clear_date()}
										/>
									</div>
								</div>
							{:else if filterTimePreset === 'before'}
								<div class="flex min-w-0 flex-col gap-1">
									<span class="text-[10px] font-medium" style="color:{textMuted};">
										{m.research_diary_filter_date_to()}
									</span>
									<div class="text-xs">
										<DatePicker
											bind:value={filterDateTo}
											max={maxFilterDate}
											{darkMode}
											width="100%"
											ariaLabel={m.research_diary_filter_date_to()}
											clearLabel={m.research_diary_filter_clear_date()}
										/>
									</div>
								</div>
							{:else if filterTimePreset === 'custom'}
								<div class="grid grid-cols-2 gap-1.5">
									<div class="flex min-w-0 flex-col gap-1">
										<span class="text-[10px] font-medium" style="color:{textMuted};">
											{m.research_diary_filter_date_from()}
										</span>
										<div class="text-xs">
											<DatePicker
												bind:value={filterDateFrom}
												max={filterDateTo && filterDateTo < maxFilterDate
													? filterDateTo
													: maxFilterDate}
												{darkMode}
												width="100%"
												ariaLabel={m.research_diary_filter_date_from()}
												clearLabel={m.research_diary_filter_clear_date()}
											/>
										</div>
									</div>
									<div class="flex min-w-0 flex-col gap-1">
										<span class="text-[10px] font-medium" style="color:{textMuted};">
											{m.research_diary_filter_date_to()}
										</span>
										<div class="text-xs">
											<DatePicker
												bind:value={filterDateTo}
												min={filterDateFrom || undefined}
												max={maxFilterDate}
												{darkMode}
												width="100%"
												ariaLabel={m.research_diary_filter_date_to()}
												clearLabel={m.research_diary_filter_clear_date()}
											/>
										</div>
									</div>
								</div>
							{/if}

							<!-- By Title & By Keywords -->
							<div class="grid grid-cols-2 gap-1.5">
								<div class="flex min-w-0 flex-col gap-1">
									<label
										for="research-diary-filter-title"
										class="text-[10px] font-medium"
										style="color:{textMuted};"
									>
										{m.research_diary_filter_by_title()}
									</label>
									<div
										class="flex items-center gap-1.5 rounded-md border px-2 py-1"
										style="background:{inputBg}; border-color:{borderColor};"
									>
										<input
											id="research-diary-filter-title"
											type="text"
											bind:value={filterTitle}
											placeholder={m.research_diary_filter_title_placeholder()}
											aria-label={m.research_diary_filter_by_title()}
											class="w-full min-w-0 bg-transparent text-xs outline-none"
											style="color:{textPrimary};"
										/>
										{#if filterTitle}
											<button
												type="button"
												onclick={() => (filterTitle = '')}
												aria-label={m.research_diary_filter_clear_title()}
												class="rounded p-0.5 transition-colors hover:opacity-80"
												style="color:{textMuted};"
											>
												<XIcon class="h-3 w-3" />
											</button>
										{/if}
										<div class="flex shrink-0 items-center gap-0.5">
											<button
												type="button"
												onclick={() => (titleCaseSensitive = !titleCaseSensitive)}
												aria-pressed={titleCaseSensitive}
												aria-label={m.research_diary_filter_case_sensitive()}
												title={m.research_diary_filter_case_sensitive()}
												class="rounded border p-0.5 transition-colors hover:opacity-85"
												style={titleCaseSensitive
													? `background:${accentTint}; color:${accent}; border-color:${accent};`
													: `background:transparent; color:${textMuted}; border-color:transparent;`}
											>
												<CaseSensitiveIcon class="h-3 w-3" />
											</button>
											<button
												type="button"
												onclick={() => (titleWholeWord = !titleWholeWord)}
												aria-pressed={titleWholeWord}
												aria-label={m.research_diary_filter_whole_word()}
												title={m.research_diary_filter_whole_word()}
												class="rounded border p-0.5 transition-colors hover:opacity-85"
												style={titleWholeWord
													? `background:${accentTint}; color:${accent}; border-color:${accent};`
													: `background:transparent; color:${textMuted}; border-color:transparent;`}
											>
												<WholeWordIcon class="h-3 w-3" />
											</button>
										</div>
									</div>
								</div>

								<div class="flex min-w-0 flex-col gap-1">
									<label
										for="research-diary-filter-keywords"
										class="text-[10px] font-medium"
										style="color:{textMuted};"
									>
										{m.research_diary_filter_by_keywords()}
									</label>
									<div
										class="flex items-center gap-1.5 rounded-md border px-2 py-1"
										style="background:{inputBg}; border-color:{borderColor};"
									>
										<input
											id="research-diary-filter-keywords"
											type="text"
											bind:value={filterKeywords}
											placeholder={m.research_diary_filter_keywords_placeholder()}
											aria-label={m.research_diary_filter_by_keywords()}
											class="w-full min-w-0 bg-transparent text-xs outline-none"
											style="color:{textPrimary};"
										/>
										{#if filterKeywords}
											<button
												type="button"
												onclick={() => (filterKeywords = '')}
												aria-label={m.research_diary_filter_clear_keywords()}
												class="rounded p-0.5 transition-colors hover:opacity-80"
												style="color:{textMuted};"
											>
												<XIcon class="h-3 w-3" />
											</button>
										{/if}
									</div>
								</div>
							</div>

							<!-- By Document No -->
							<div class="flex flex-col gap-1">
								<label
									for="research-diary-filter-doc-no"
									class="text-[10px] font-medium"
									style="color:{textMuted};"
								>
									{m.research_diary_filter_by_doc_no()}
								</label>
								<div
									class="flex items-center gap-1.5 rounded-md border px-2 py-1"
									style="background:{inputBg}; border-color:{borderColor};"
								>
									<FileTextIcon class="h-3 w-3 shrink-0" style="color:{textMuted};" />
									<input
										id="research-diary-filter-doc-no"
										type="text"
										bind:value={filterDocNo}
										placeholder={m.research_diary_filter_doc_no_placeholder()}
										aria-label={m.research_diary_filter_by_doc_no()}
										class="w-full min-w-0 bg-transparent font-mono text-xs outline-none"
										style="color:{textPrimary};"
									/>
									{#if filterDocNo}
										<button
											type="button"
											onclick={() => (filterDocNo = '')}
											aria-label={m.research_diary_filter_clear_doc_no()}
											class="rounded p-0.5 transition-colors hover:opacity-80"
											style="color:{textMuted};"
										>
											<XIcon class="h-3 w-3" />
										</button>
									{/if}
								</div>
							</div>
						</div>
					{/if}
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
							{#each pagedDiaries as diary (diary.id)}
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
										<h2
											class="flex min-w-0 items-center gap-1.5 text-xs font-semibold"
											style="color:{textPrimary};"
										>
											<span class="line-clamp-1">{@render highlightedText(diary.title, titleHighlightTerms)}</span>
											{#if diary.has_autosave}
												<span
													class="inline-flex shrink-0 items-center rounded px-1 py-0.5 text-[10px] font-medium"
													style="background:{accentTint}; color:{accent};"
													title={m.research_autosave_badge_hint()}
												>
													{m.research_autosave_badge()}
												</span>
											{/if}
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
											{@render highlightedText(diary.summary, searchHighlightTerms)}
										</p>
									{/if}

									{#if diary.topics?.length}
										<div class="flex flex-wrap gap-1">
											{#each diary.topics.slice(0, 4) as topic (topic.term_id || topic.label)}
												<span
													class="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px]"
													style="background:{accentTint}; color:{accent};"
												>
													<HashIcon class="h-2.5 w-2.5" />
													<span>{@render highlightedText(topic.label, searchHighlightTerms)}</span>
												</span>
											{/each}
											{#if diary.topics.length > 4}
												<span class="text-[10px]" style="color:{textMuted};">
													+{diary.topics.length - 4}
												</span>
											{/if}
										</div>
									{/if}

									{#if diary.keywords?.length}
										<div class="flex flex-wrap gap-1">
											{#each diary.keywords.slice(0, 4) as kw}
												<span
													class="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px]"
													style="background:{surface3}; color:{textSecondary};"
												>
													<TagIcon class="h-2.5 w-2.5" />
													<span>{@render highlightedText(kw, keywordsHighlightTerms)}</span>
												</span>
											{/each}
											{#if diary.keywords.length > 4}
												<span class="text-[10px]" style="color:{textMuted};">
													+{diary.keywords.length - 4}
												</span>
											{/if}
										</div>
									{/if}

									<div
										class="flex flex-wrap items-center gap-1.5 text-[10px]"
										style="color:{textMuted};"
									>
										{#if diary.document_id}
											<span
												class="inline-flex items-center gap-1 rounded px-1.5 py-0.5 font-mono font-medium"
												style="background:{surface3}; color:{textPrimary};"
											>
												<FileTextIcon class="h-2.5 w-2.5 shrink-0" />
												<span>{@render highlightedText(diary.document_id, docNoHighlightTerms)}</span>
											</span>
										{/if}
										<span
											class="inline-flex items-center gap-1 rounded px-1.5 py-0.5"
											style="background:{accentTint}; color:{accent};"
										>
											<span>{@render highlightedText(getTypeLabel(diary.diary_type), searchHighlightTerms)}</span>
										</span>
										{#if diary.action && diary.action !== 'none'}
											<span
												class="inline-flex items-center gap-1 rounded px-1.5 py-0.5"
												style="background:{surface3}; color:{textSecondary};"
											>
												<FlagIcon class="h-2.5 w-2.5 shrink-0" />
												<span>{@render highlightedText(getActionLabel(diary.action), searchHighlightTerms)}</span>
											</span>
										{/if}
										<span class="inline-flex items-center gap-1">
											<HashIcon class="h-2.5 w-2.5" />
											{m.research_diary_id()}: {diary.id}
										</span>
									</div>
									<div
										class="flex items-center justify-between text-[10px]"
										style="color:{textMuted};"
									>
										<span class="inline-flex items-center gap-1 truncate">
											<UserIcon class="h-2.5 w-2.5 shrink-0" />
											<span class="truncate">{@render highlightedText(diary.user_name || '—', searchHighlightTerms)}</span>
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

				<!-- Paging control -->
				{#if filteredDiaries.length > 0}
					<div
						class="flex items-center justify-between gap-2 border-t px-3 py-2 text-xs"
						style="border-color:{borderColor}; background:{cardBg};"
					>
						<label class="flex items-center gap-1.5" style="color:{textSecondary};">
							<span class="text-[11px]">{m.research_diary_page_size()}</span>
							<select
								value={pageSize}
								onchange={(e) => changePageSize(Number(e.currentTarget.value))}
								aria-label={m.research_diary_page_size()}
								class="rounded border px-1.5 py-0.5 text-xs outline-none"
								style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
							>
								{#each PAGE_SIZE_OPTIONS as size (size)}
									<option value={size}>{size}</option>
								{/each}
							</select>
						</label>
						<div class="flex items-center gap-1.5">
							<button
								type="button"
								onclick={() => goToPage(effectivePage - 1)}
								disabled={effectivePage <= 1}
								aria-label={m.research_diary_prev_page()}
								title={m.research_diary_prev_page()}
								class="inline-flex h-6 w-6 items-center justify-center rounded border transition-opacity hover:opacity-85 disabled:cursor-not-allowed disabled:opacity-40"
								style="background:{surface2}; border-color:{borderColor}; color:{textPrimary};"
							>
								<ChevronLeftIcon class="h-3.5 w-3.5" />
							</button>
							<span class="min-w-13 text-center text-[11px]" style="color:{textSecondary};">
								{m.research_diary_page_of({ page: effectivePage, totalPages })}
							</span>
							<button
								type="button"
								onclick={() => goToPage(effectivePage + 1)}
								disabled={effectivePage >= totalPages}
								aria-label={m.research_diary_next_page()}
								title={m.research_diary_next_page()}
								class="inline-flex h-6 w-6 items-center justify-center rounded border transition-opacity hover:opacity-85 disabled:cursor-not-allowed disabled:opacity-40"
								style="background:{surface2}; border-color:{borderColor}; color:{textPrimary};"
							>
								<ChevronRightIcon class="h-3.5 w-3.5" />
							</button>
						</div>
					</div>
				{/if}
			</section>
		{/if}

		<!-- Right Panel: Diary Viewer / Create-Edit Panel -->
		<section
			aria-label={m.research_diary_viewer_panel()}
			bind:this={viewerEl}
			onscroll={persistState}
			class="min-w-0 flex-1 p-6 {editorFullScreen && (mode === 'create' || mode === 'edit')
				? 'flex flex-col overflow-hidden'
				: 'overflow-y-auto'}"
		>
			{#if mode === 'create' || mode === 'edit'}
				<div
					class="relative mx-auto {editorFullScreen ? 'flex min-h-0 flex-1 flex-col' : ''}"
					style={pageContainerStyle}
					bind:this={pageContainerEl}
				>
					<form
						onsubmit={handleSave}
						class="flex flex-col gap-4 {editorFullScreen ? 'min-h-0 flex-1' : ''}"
					>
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
									<span class="px-1" style="color:{textMuted};"
										>{m.research_diary_page_width()}:</span
									>
									{#each [{ label: '768', val: 768 }, { label: '960', val: 960 }, { label: '1280', val: 1280 }, { label: m.research_diary_width_full(), val: null }] as preset}
										<button
											type="button"
											onclick={() => saveWidthPref(preset.val)}
											class="rounded px-1.5 py-0.5 transition-colors"
											style="background:{pageWidthPx === preset.val
												? accentTint
												: 'transparent'}; color:{pageWidthPx === preset.val
												? accent
												: textSecondary}; font-weight:{pageWidthPx === preset.val ? '600' : '400'};"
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

						{#if !editorFullScreen && (mode === 'edit' || mode === 'create') && (isDirty || hasActiveAutosave || autosaving || autosaveError)}
							<div
								class="flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-1.5 text-xs"
								style="background:{autosaveError
									? dangerTint
									: accentTint}; border-color:{autosaveError
									? danger
									: accent}; color:{autosaveError ? danger : textPrimary};"
							>
								<span class="flex flex-wrap items-center gap-2">
									{#if autosaveError}
										<span>{autosaveError}</span>
										{#if autosaveUpdatedAt}
											<span style="color:{textSecondary};">
												{m.research_autosave_last_saved({
													time: formatTimeShort(autosaveUpdatedAt)
												})}
											</span>
										{/if}
									{:else if autosaving}
										{autosaveUpdatedAt
											? m.research_autosave_saving_with_last({
													time: formatTimeShort(autosaveUpdatedAt)
												})
											: m.research_autosave_saving()}
									{:else if autosaveRestored && autosaveUpdatedAt}
										{m.research_autosave_restored({ time: formatTimeShort(autosaveUpdatedAt) })}
									{:else if autosaveUpdatedAt}
										{m.research_autosave_saved({ time: formatTimeShort(autosaveUpdatedAt) })}
									{:else if isDirty}
										{m.research_autosave_pending()}
									{/if}
								</span>
								{#if mode === 'edit' && hasActiveAutosave}
									<button
										type="button"
										onclick={discardAutosave}
										class="rounded border px-2 py-0.5 text-[11px] font-medium transition-colors"
										style="border-color:{borderColor}; background:{cardBg}; color:{textSecondary};"
									>
										{m.research_autosave_discard()}
									</button>
								{/if}
							</div>
						{/if}

						{#if saveError}
							<div
								class="flex items-center gap-2 rounded-lg border px-3 py-2 text-xs"
								style="background:{dangerTint}; border-color:{danger}; color:{danger};"
							>
								<AlertCircleIcon class="h-4 w-4 shrink-0" />
								<span>{saveError}</span>
							</div>
						{/if}

						{#if !editorFullScreen}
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

							<!-- Type & Action -->
							<div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
								<!-- Type -->
								<div class="flex flex-col gap-1.5">
									<label
										for="research-diary-type"
										class="text-xs font-semibold"
										style="color:{textSecondary};"
									>
										{m.research_diary_field_type()}
									</label>
									<div class="flex items-center gap-1.5">
										<select
											id="research-diary-type"
											value={formDiaryType}
											onchange={(e) =>
												handleTypeChange((e.currentTarget as HTMLSelectElement).value)}
											class="min-w-0 flex-1 rounded-lg border px-2.5 py-2 text-xs outline-none"
											style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
										>
											{#each availableTypes as opt (opt.code)}
												<option value={opt.code}>{opt.label} / {opt.code}</option>
											{/each}
										</select>
										<button
											type="button"
											onclick={() => {
												addingTypeFrom = addingTypeFrom === 'type' ? null : 'type';
												addTypeError = '';
											}}
											title={m.research_diary_add_type()}
											aria-label={m.research_diary_add_type()}
											class="inline-flex h-8 shrink-0 items-center gap-1 rounded-lg border px-2.5 text-xs font-medium transition-colors"
											style="background:{surface2}; border-color:{borderColor}; color:{textPrimary};"
										>
											<PlusIcon class="h-3.5 w-3.5" />
										</button>
									</div>
									{#if addingTypeFrom === 'type'}
										{@render addTypeForm()}
									{/if}
								</div>

								<!-- Action -->
								<div class="flex flex-col gap-1.5">
									<label
										for="research-diary-action"
										class="text-xs font-semibold"
										style="color:{textSecondary};"
									>
										{m.research_diary_field_action()}
									</label>
									<div class="flex items-center gap-1.5">
										<select
											id="research-diary-action"
											bind:value={formAction}
											class="min-w-0 flex-1 rounded-lg border px-2.5 py-2 text-xs outline-none"
											style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
										>
											{#each availableActions as opt (opt.code)}
												<option value={opt.code}>{opt.label}</option>
											{/each}
										</select>
										<button
											type="button"
											onclick={() => {
												addingAction = !addingAction;
												addActionError = '';
											}}
											title={m.research_diary_add_action()}
											aria-label={m.research_diary_add_action()}
											class="inline-flex h-8 shrink-0 items-center gap-1 rounded-lg border px-2.5 text-xs font-medium transition-colors"
											style="background:{surface2}; border-color:{borderColor}; color:{textPrimary};"
										>
											<PlusIcon class="h-3.5 w-3.5" />
										</button>
									</div>
									{#if addingAction}
										<div
											class="mt-1 flex flex-col gap-2 rounded-lg border p-2.5"
											style="background:{surface2}; border-color:{borderColor};"
										>
											<input
												type="text"
												bind:value={newActionLabel}
												placeholder={m.research_diary_new_action_placeholder()}
												aria-label={m.research_diary_new_action_placeholder()}
												onkeydown={(e) => {
													if (e.key === 'Enter') {
														e.preventDefault();
														void submitNewAction();
													}
												}}
												class="rounded-md border px-2 py-1 text-xs outline-none"
												style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
											/>
											{#if addActionError}
												<p class="text-[11px]" style="color:{danger};">{addActionError}</p>
											{/if}
											<div class="flex justify-end gap-1.5">
												<button
													type="button"
													onclick={() => {
														addingAction = false;
														addActionError = '';
													}}
													class="rounded-md border px-2.5 py-1 text-[11px] font-medium"
													style="border-color:{borderColor}; color:{textSecondary}; background:{cardBg};"
												>
													{m.research_diary_cancel()}
												</button>
												<button
													type="button"
													onclick={submitNewAction}
													disabled={addingActionBusy || !newActionLabel.trim()}
													class="inline-flex items-center gap-1 rounded-md px-2.5 py-1 text-[11px] font-medium text-white disabled:opacity-50"
													style="background:{accent};"
												>
													{#if addingActionBusy}
														<LoaderIcon class="h-3 w-3 animate-spin" />
													{/if}
													{m.research_diary_add_keyword()}
												</button>
											</div>
										</div>
									{/if}
								</div>
							</div>

							<!-- Status -->
							<div class="flex flex-col gap-1.5">
								<label
									for="research-diary-status"
									class="text-xs font-semibold"
									style="color:{textSecondary};"
								>
									{m.research_diary_field_status()}
								</label>
								<div class="flex items-center gap-1.5">
									<select
										id="research-diary-status"
										bind:value={formStatus}
										class="min-w-0 flex-1 rounded-lg border px-2.5 py-2 text-xs outline-none"
										style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
									>
										<option value="">{m.research_diary_status_none()}</option>
										{#each availableStatuses as opt (opt.code)}
											<option value={opt.code}>{localized(opt.labels, opt.code)}</option>
										{/each}
									</select>
									<button
										type="button"
										onclick={() => {
											addingStatus = !addingStatus;
											addStatusError = '';
										}}
										title={m.research_diary_add_status()}
										aria-label={m.research_diary_add_status()}
										class="inline-flex h-8 shrink-0 items-center gap-1 rounded-lg border px-2.5 text-xs font-medium transition-colors"
										style="background:{surface2}; border-color:{borderColor}; color:{textPrimary};"
									>
										<PlusIcon class="h-3.5 w-3.5" />
									</button>
								</div>
								{#if formStatus && getStatusDescription(formStatus)}
									<p class="text-[11px]" style="color:{textMuted};">
										{getStatusDescription(formStatus)}
									</p>
								{/if}
								{#if addingStatus}
									<div
										class="mt-1 grid grid-cols-1 gap-2 rounded-lg border p-2.5 sm:grid-cols-2"
										style="background:{surface2}; border-color:{borderColor};"
									>
										<input
											type="text"
											bind:value={newStatusLabelEn}
											placeholder={m.research_diary_new_status_label_en()}
											aria-label={m.research_diary_new_status_label_en()}
											class="rounded-md border px-2 py-1 text-xs outline-none"
											style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
										/>
										<input
											type="text"
											bind:value={newStatusLabelZh}
											placeholder={m.research_diary_new_status_label_zh()}
											aria-label={m.research_diary_new_status_label_zh()}
											class="rounded-md border px-2 py-1 text-xs outline-none"
											style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
										/>
										<textarea
											bind:value={newStatusDescEn}
											rows="2"
											placeholder={m.research_diary_new_status_desc_en()}
											aria-label={m.research_diary_new_status_desc_en()}
											class="rounded-md border px-2 py-1 text-xs outline-none"
											style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
										></textarea>
										<textarea
											bind:value={newStatusDescZh}
											rows="2"
											placeholder={m.research_diary_new_status_desc_zh()}
											aria-label={m.research_diary_new_status_desc_zh()}
											class="rounded-md border px-2 py-1 text-xs outline-none"
											style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
										></textarea>
										{#if addStatusError}
											<p class="text-[11px] sm:col-span-2" style="color:{danger};">
												{addStatusError}
											</p>
										{/if}
										<div class="flex justify-end gap-1.5 sm:col-span-2">
											<button
												type="button"
												onclick={() => {
													addingStatus = false;
													addStatusError = '';
												}}
												class="rounded-md border px-2.5 py-1 text-[11px] font-medium"
												style="border-color:{borderColor}; color:{textSecondary}; background:{cardBg};"
											>
												{m.research_diary_cancel()}
											</button>
											<button
												type="button"
												onclick={submitNewStatus}
												disabled={addingStatusBusy ||
													!newStatusLabelEn.trim() ||
													!newStatusLabelZh.trim() ||
													!newStatusDescEn.trim() ||
													!newStatusDescZh.trim()}
												class="inline-flex items-center gap-1 rounded-md px-2.5 py-1 text-[11px] font-medium text-white disabled:opacity-50"
												style="background:{accent};"
											>
												{#if addingStatusBusy}
													<LoaderIcon class="h-3 w-3 animate-spin" />
												{/if}
												{m.research_diary_status_submit()}
											</button>
										</div>
									</div>
								{/if}
							</div>

							<!-- Document ID -->
							<div class="flex flex-col gap-1.5">
								<div class="flex items-center justify-between gap-2">
									<label
										for="research-diary-doc-id-date"
										class="text-xs font-semibold"
										style="color:{textSecondary};"
									>
										{m.research_diary_field_document_id()}
									</label>
									{#if loadingNextDocId}
										<span
											class="inline-flex items-center gap-1 text-[11px]"
											style="color:{textMuted};"
										>
											<LoaderIcon class="h-3 w-3 animate-spin" />
											{m.research_diary_doc_id_loading()}
										</span>
									{:else if assembledDocumentId}
										<span
											class="rounded px-2 py-0.5 font-mono text-xs font-medium"
											style="background:{accentTint}; color:{accent};"
										>
											{assembledDocumentId}
										</span>
									{/if}
								</div>
								<div class="flex flex-wrap items-center gap-1.5">
									<input
										id="research-diary-doc-id-date"
										type="text"
										inputmode="numeric"
										maxlength={8}
										value={formDocDate}
										oninput={(e) => handleDocDateInput((e.currentTarget as HTMLInputElement).value)}
										aria-label={m.research_diary_doc_id_date_label()}
										title={m.research_diary_doc_id_date_label()}
										class="w-28 rounded-lg border px-2.5 py-2 font-mono text-xs outline-none"
										style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
									/>
									<span class="font-mono text-xs font-semibold" style="color:{textMuted};">-</span>
									<input
										id="research-diary-doc-id-seq"
										type="text"
										inputmode="numeric"
										maxlength={4}
										bind:value={formDocSeq}
										aria-label={m.research_diary_doc_id_seq_label()}
										title={m.research_diary_doc_id_seq_label()}
										class="w-16 rounded-lg border px-2.5 py-2 text-center font-mono text-xs outline-none"
										style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
									/>
									<span class="font-mono text-xs font-semibold" style="color:{textMuted};">-</span>
									<select
										id="research-diary-doc-id-type"
										value={formDiaryType}
										onchange={(e) => handleTypeChange((e.currentTarget as HTMLSelectElement).value)}
										aria-label={m.research_diary_doc_id_type_label()}
										title={m.research_diary_doc_id_type_label()}
										class="min-w-36 rounded-lg border px-2.5 py-2 font-mono text-xs outline-none"
										style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
									>
										{#each availableTypes as opt (opt.code)}
											<option value={opt.code}>{opt.code}</option>
										{/each}
									</select>
									<button
										type="button"
										onclick={() => {
											addingTypeFrom = addingTypeFrom === 'docId' ? null : 'docId';
											addTypeError = '';
										}}
										title={m.research_diary_add_type()}
										aria-label={m.research_diary_add_type()}
										class="inline-flex h-8 shrink-0 items-center gap-1 rounded-lg border px-2.5 text-xs font-medium transition-colors"
										style="background:{surface2}; border-color:{borderColor}; color:{textPrimary};"
									>
										<PlusIcon class="h-3.5 w-3.5" />
									</button>
								</div>
								{#if addingTypeFrom === 'docId'}
									{@render addTypeForm()}
								{/if}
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
									bind:this={summaryEl}
									rows={4}
									bind:value={formSummary}
									oninput={(e) => autoResizeSummary(e.currentTarget)}
									placeholder={m.research_diary_summary_placeholder()}
									class="resize-none overflow-hidden rounded-lg border px-3 py-2 text-xs leading-relaxed outline-none"
									style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
								></textarea>
							</div>

							<!-- Topics -->
							<div class="flex flex-col gap-1.5">
								<label
									for="research-diary-topics"
									class="text-xs font-semibold"
									style="color:{textSecondary};"
								>
									{m.research_diary_field_topics()}
								</label>
								<TopicPicker
									id="research-diary-topics"
									bind:this={topicPickerRef}
									value={formTopics}
									onChange={(next) => (formTopics = next)}
									{darkMode}
								/>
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
						{/if}

						<!-- Content (Rich Text Editor) -->
						<div class="flex flex-col gap-1.5 {editorFullScreen ? 'min-h-0 flex-1' : ''}">
							<div class="flex items-center justify-between gap-2">
								<span class="text-xs font-semibold" style="color:{textSecondary};">
									{m.research_diary_field_content()}
								</span>
								<div class="flex items-center gap-2 text-[11px]" style="color:{textMuted};">
									{#if isDirty}
										<span style="color:{autosaveError ? danger : accent};">
											{#if autosaving && autosaveUpdatedAt}
												{m.research_autosave_saving_with_last({
													time: formatTimeShort(autosaveUpdatedAt)
												})}
											{:else if autosaving}
												{m.research_autosave_saving()}
											{:else if autosaveUpdatedAt}
												{m.research_autosave_last_saved({
													time: formatTimeShort(autosaveUpdatedAt)
												})}
											{:else}
												{m.research_autosave_pending()}
											{/if}
										</span>
										<span aria-hidden="true">·</span>
									{/if}
									<span>
										{pageWidthPx === null ? m.research_diary_width_full() : `${pageWidthPx}px`}
									</span>
								</div>
							</div>
							{#if isEditingMarkdown}
								<div
									class="relative grid {editorFullScreen ? 'min-h-0 flex-1' : ''}"
									style={mdSplitGridStyle}
								>
									<div
										bind:this={mdEditorPanelEl}
										class="flex min-w-0 flex-col gap-1 {editorFullScreen ? 'min-h-0' : ''}"
									>
										<span
											class="text-[11px] font-medium tracking-wide uppercase"
											style="color:{textMuted};"
										>
											{m.research_diary_markdown_editor()}
										</span>
										<RichTextEditor
											bind:this={mdEditorRef}
											value={formContent}
											outputFormat="text"
											{darkMode}
											placeholder={m.research_diary_content_placeholder()}
											minHeight="480px"
											fullScreen={editorFullScreen}
											onFullScreenChange={(v) => (editorFullScreen = v)}
											onChange={(text) => (formContent = text)}
											onUploadImage={uploadAgentDocImage}
										/>
									</div>
									<div
										role="separator"
										aria-orientation="vertical"
										aria-label={m.research_diary_resize_editor_panel()}
										title={m.research_diary_resize_editor_panel()}
										onpointerdown={(e) => startMdPanelResize('editor', e)}
										class="flex cursor-col-resize items-center justify-center opacity-70 transition-opacity select-none hover:opacity-100"
										style={resizingMdPanel === 'editor' ? 'opacity:1;' : ''}
									>
										<div
											class="h-12 w-1 rounded-full transition-colors"
											style="background:{resizingMdPanel === 'editor' ? accent : borderColor};"
										></div>
									</div>
									<div
										bind:this={mdPreviewPanelEl}
										class="relative flex min-w-0 flex-col gap-1 {editorFullScreen ? 'min-h-0' : ''}"
									>
										<span
											class="text-[11px] font-medium tracking-wide uppercase"
											style="color:{textMuted};"
										>
											{m.research_diary_markdown_preview()}
										</span>
										<div
											bind:this={mdPreviewScrollEl}
											class="{editorFullScreen
												? 'min-h-0'
												: 'min-h-120'} flex-1 overflow-y-auto rounded-lg border p-4"
											style="background:{cardBg}; border-color:{borderColor};{editorFullScreen
												? ''
												: ' max-height:680px;'}"
										>
											<MarkdownViewer
												source={formContent}
												gfm
												math
												allowImages
												allowHtmlTables
												emptyText={m.research_diary_no_content()}
											/>
										</div>
										<div
											role="separator"
											aria-orientation="vertical"
											aria-label={m.research_diary_resize_preview_panel()}
											title={m.research_diary_resize_preview_panel()}
											onpointerdown={(e) => startMdPanelResize('preview', e)}
											class="absolute top-0 -right-2.5 bottom-0 flex w-3 cursor-ew-resize items-center justify-center opacity-70 transition-opacity select-none hover:opacity-100"
											style={resizingMdPanel === 'preview' ? 'opacity:1;' : ''}
										>
											<div
												class="h-12 w-1 rounded-full transition-colors"
												style="background:{resizingMdPanel === 'preview' ? accent : borderColor};"
											></div>
										</div>
									</div>
								</div>
							{:else}
								<RichTextEditor
									value={formContent}
									{darkMode}
									placeholder={m.research_diary_content_placeholder()}
									minHeight="360px"
									fullScreen={editorFullScreen}
									onFullScreenChange={(v) => (editorFullScreen = v)}
									onChange={(html) => (formContent = html)}
									onUploadImage={uploadAgentDocImage}
								/>
							{/if}
						</div>
					</form>
					<div
						role="separator"
						aria-orientation="vertical"
						aria-label={m.research_diary_resize_width()}
						title={m.research_diary_resize_width()}
						onpointerdown={startPageResize}
						class="absolute top-0 -right-2.5 bottom-0 flex w-3 cursor-ew-resize items-center justify-center opacity-0 transition-opacity select-none hover:opacity-100"
						style={resizingWidth ? 'opacity:1;' : ''}
					>
						<div class="h-12 w-1 rounded-full" style="background:{accent};"></div>
					</div>
				</div>
			{:else if activeDiary}
				<div class="relative mx-auto" style={pageContainerStyle} bind:this={pageContainerEl}>
					{#if openTabs.length > 1}
						<div
							role="tablist"
							class="mb-4 flex items-center gap-1 overflow-x-auto border-b pb-0"
							style="border-color:{borderColor};"
						>
							{#each openTabs as tab, idx (tab.diaryId)}
								{@const isActive = activeDiary.id === tab.diaryId}
								<div
									role="tab"
									tabindex={isActive ? 0 : -1}
									aria-selected={isActive}
									draggable={!tab.isOriginal}
									ondragstart={(e) => handleTabDragStart(tab.diaryId, idx, e)}
									ondragover={(e) => handleTabDragOver(idx, e)}
									ondrop={(e) => handleTabDrop(idx, e)}
									ondragend={handleTabDragEnd}
									title={`${tab.documentId} — ${tab.title}`}
									class="group flex shrink-0 items-center gap-1 rounded-t-lg border border-b-0 px-2.5 py-1.5 text-xs transition-colors"
									style="background:{isActive
										? cardBg
										: surface2}; border-color:{dragOverTabIndex === idx
										? accent
										: borderColor}; color:{isActive ? textPrimary : textSecondary}; {isActive
										? `box-shadow: inset 0 2px 0 ${accent}; font-weight: 600;`
										: ''}"
								>
									<button
										type="button"
										onclick={() => selectTab(tab.diaryId)}
										class="flex max-w-50 items-center gap-1.5 truncate text-left"
									>
										{#if tab.isOriginal}
											<span
												class="shrink-0 rounded px-1 py-0.5 text-[10px] font-semibold"
												style="background:{accentTint}; color:{accent};"
											>
												{m.research_diary_tab_original_badge()}
											</span>
										{/if}
										<span class="truncate font-mono text-[11px]">{tab.documentId}</span>
									</button>
									{#if !tab.isOriginal}
										<div class="ml-0.5 flex items-center gap-0.5">
											<button
												type="button"
												onclick={(e) => handleMoveTab(tab.diaryId, 'left', e)}
												disabled={idx <= 1}
												title={m.research_diary_tab_move_left()}
												aria-label={m.research_diary_tab_move_left()}
												class="rounded p-0.5 transition-colors hover:opacity-100 disabled:cursor-not-allowed disabled:opacity-25"
												style="color:{textMuted};"
											>
												<ChevronLeftIcon class="h-3 w-3" />
											</button>
											<button
												type="button"
												onclick={(e) => handleMoveTab(tab.diaryId, 'right', e)}
												disabled={idx >= openTabs.length - 1}
												title={m.research_diary_tab_move_right()}
												aria-label={m.research_diary_tab_move_right()}
												class="rounded p-0.5 transition-colors hover:opacity-100 disabled:cursor-not-allowed disabled:opacity-25"
												style="color:{textMuted};"
											>
												<ChevronRightIcon class="h-3 w-3" />
											</button>
											<button
												type="button"
												onclick={(e) => handleCloseTab(tab.diaryId, e)}
												title={m.research_diary_tab_close()}
												aria-label={m.research_diary_tab_close()}
												class="rounded p-0.5 transition-colors hover:opacity-100"
												style="color:{textMuted};"
											>
												<XIcon class="h-3 w-3" />
											</button>
										</div>
									{/if}
								</div>
							{/each}
						</div>
					{/if}
					{#if refError}
						<div
							class="mb-3 flex items-center justify-between gap-2 rounded-lg border px-3 py-2 text-xs"
							style="background:{dangerTint}; border-color:{danger}; color:{danger};"
						>
							<span class="flex items-center gap-1.5">
								<AlertCircleIcon class="h-3.5 w-3.5 shrink-0" />
								{refError}
							</span>
							<button type="button" onclick={() => (refError = '')} class="shrink-0">
								<XIcon class="h-3.5 w-3.5" />
							</button>
						</div>
					{/if}
					<AgentDocDetail
						doc={activeDiary}
						colors={{ cardBg, surface2, borderColor, accent, accentTint, textPrimary, textSecondary, textMuted }}
						typeLabel={getTypeLabel(activeDiary.diary_type)}
						actionLabel={getActionLabel(activeDiary.action)}
						statusLabel={getStatusLabel(activeDiary.status ?? '')}
						{formatDate}
						isMarkdown={activeIsMarkdown}
						markdownSource={activeLinkedMarkdown}
						{darkMode}
						bind:contentEl={viewContentEl}
						onContentClick={handleViewerContentClick}
					>
						{#snippet actions()}
						<div
							class="inline-flex items-center gap-1 rounded-lg border px-1.5 py-1 text-[11px]"
							style="background:{cardBg}; border-color:{borderColor}; color:{textSecondary};"
							title={m.research_diary_page_width()}
						>
							<span class="px-1" style="color:{textMuted};"
								>{m.research_diary_page_width()}:</span
							>
							{#each [{ label: '768', val: 768 }, { label: '960', val: 960 }, { label: '1280', val: 1280 }, { label: m.research_diary_width_full(), val: null }] as preset}
								<button
									type="button"
									onclick={() => saveWidthPref(preset.val)}
									class="rounded px-1.5 py-0.5 transition-colors"
									style="background:{pageWidthPx === preset.val
										? accentTint
										: 'transparent'}; color:{pageWidthPx === preset.val
										? accent
										: textSecondary}; font-weight:{pageWidthPx === preset.val ? '600' : '400'};"
								>
									{preset.label}
								</button>
							{/each}
						</div>
						<button
							type="button"
							onclick={(e) => {
								if (activeDiary) {
									versionsOpen = {
										diaryId: activeDiary.id,
										title: activeDiary.title,
										anchor: (e.currentTarget as HTMLElement).getBoundingClientRect()
									};
								}
							}}
							class="inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors"
							style="border-color:{borderColor}; background:{cardBg}; color:{textSecondary};"
						>
							<HistoryIcon class="h-3.5 w-3.5" />
							{m.fexp_versions()}
						</button>
						<button
							type="button"
							onclick={() => startEdit(activeDiary!)}
							class="inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium"
							style="background:{cardBg}; border-color:{borderColor}; color:{textPrimary};"
						>
							<PencilIcon class="h-3.5 w-3.5" />
							{m.research_diary_edit()}
						</button>
						<button
							type="button"
							onclick={(e) => requestDelete(activeDiary!, e)}
							class="inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium"
							style="background:{dangerTint}; border-color:{danger}; color:{danger};"
						>
							<Trash2Icon class="h-3.5 w-3.5" />
							{m.research_diary_delete()}
						</button>
						{/snippet}
					</AgentDocDetail>
					<div
						role="separator"
						aria-orientation="vertical"
						aria-label={m.research_diary_resize_width()}
						title={m.research_diary_resize_width()}
						onpointerdown={startPageResize}
						class="absolute top-0 -right-2.5 bottom-0 flex w-3 cursor-ew-resize items-center justify-center opacity-0 transition-opacity select-none hover:opacity-100"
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

{#if versionsOpen}
	<ResearchVersionsDialog
		apiBase={`/api/v1/research/diaries/${versionsOpen.diaryId}/versions`}
		docTitle={versionsOpen.title}
		anchor={versionsOpen.anchor}
		{darkMode}
		onclose={() => (versionsOpen = null)}
		onrestored={(payload) => {
			const restored: ResearchDiary | undefined = payload?.diary;
			if (restored) {
				diaries = diaries.map((d) =>
					d.id === restored.id ? { ...restored, has_autosave: false } : d
				);
				if (mode === 'edit' && editingId === restored.id) {
					clearAutosaveTimer();
					applyDiaryToForm(restored);
					hasActiveAutosave = false;
					autosaveRestored = false;
					autosaveUpdatedAt = null;
					const restoredSnap = currentDiarySnapshot();
					savedDiarySnapshot = restoredSnap;
					autosaveBaseline = restoredSnap;
				}
			}
		}}
	/>
{/if}

