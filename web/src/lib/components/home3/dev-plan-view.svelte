<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { onDestroy, onMount, tick } from 'svelte';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import SearchIcon from '@lucide/svelte/icons/search';
	import PencilIcon from '@lucide/svelte/icons/pencil';
	import Trash2Icon from '@lucide/svelte/icons/trash-2';
	import ExternalLinkIcon from '@lucide/svelte/icons/external-link';
	import MessageSquareIcon from '@lucide/svelte/icons/message-square';
	import ClockIcon from '@lucide/svelte/icons/clock';
	import UserIcon from '@lucide/svelte/icons/user';
	import TagIcon from '@lucide/svelte/icons/tag';
	import LayersIcon from '@lucide/svelte/icons/layers';
	import XIcon from '@lucide/svelte/icons/x';
	import CheckIcon from '@lucide/svelte/icons/check';
	import LoaderIcon from '@lucide/svelte/icons/loader';
	import AlertCircleIcon from '@lucide/svelte/icons/alert-circle';
	import SendIcon from '@lucide/svelte/icons/send';
	import ArrowRightIcon from '@lucide/svelte/icons/arrow-right';
	import HistoryIcon from '@lucide/svelte/icons/history';
	import PanelLeftCloseIcon from '@lucide/svelte/icons/panel-left-close';
	import PanelLeftOpenIcon from '@lucide/svelte/icons/panel-left-open';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import ResearchVersionsDialog from './research-versions-dialog.svelte';

	let { darkMode = true }: { darkMode: boolean } = $props();

	interface DevPlan {
		id: number;
		name: string;
		title: string;
		subtitle: string;
		plan_type: string;
		category: string;
		description: string;
		priority: string;
		source: string;
		status: string;
		semos_url: string;
		creator: string;
		creator_name: string;
		has_autosave?: boolean;
		created_at: string;
		updated_at: string;
	}

	interface FieldChange {
		from: string;
		to: string;
	}

	interface DevPlanActivity {
		id: number;
		dev_plan_id: number;
		activity_type: string;
		actor: string;
		actor_name: string;
		content: string;
		changes: Record<string, FieldChange>;
		created_at: string;
	}

	type PanelMode = 'view' | 'create' | 'edit';

	const STATE_KEY = 'research-dev-plans-view-v1';
	const CUSTOM_SENTINEL = '__custom__';
	const BUILTIN_TYPES = ['module', 'feature', 'app'] as const;
	const BUILTIN_STATUSES = [
		'thoughts',
		'proposed',
		'review',
		'design',
		'implementation',
		'production',
		'rejected',
		'on-hold'
	] as const;
	const BUILTIN_PRIORITIES = ['low', 'medium', 'high', 'critical'] as const;

	// Design tokens — mirrors home3 palette
	let pageBg = $derived(darkMode ? '#171B26' : '#F2F4F7');
	let cardBg = $derived(darkMode ? '#1F2333' : '#FFFFFF');
	let surface2 = $derived(darkMode ? '#252A3A' : '#ECEEF2');
	let borderColor = $derived(darkMode ? '#2D3348' : '#E4E6EB');
	let accent = $derived(darkMode ? '#818CF8' : '#6366F1');
	let accentTint = $derived(darkMode ? 'rgba(129,140,248,0.14)' : 'rgba(99,102,241,0.09)');
	let textPrimary = $derived(darkMode ? '#E2E8F0' : '#111827');
	let textSecondary = $derived(darkMode ? '#94A3B8' : '#6B7280');
	let textMuted = $derived(darkMode ? '#64748B' : '#9CA3AF');
	let inputBg = $derived(darkMode ? '#161B28' : '#F9FAFB');
	let danger = $derived(darkMode ? '#F87171' : '#DC2626');
	let dangerTint = $derived(darkMode ? 'rgba(248,113,113,0.12)' : 'rgba(220,38,38,0.06)');

	// List & filter state
	let plans = $state<DevPlan[]>([]);
	let loading = $state(false);
	let loadError = $state('');
	let searchQuery = $state('');
	let filterType = $state('');
	let filterStatus = $state('');
	let selectedId = $state<number | null>(null);
	let listCollapsed = $state(false);

	// Custom options added during session
	let customTypes = $state<string[]>([]);
	let customStatuses = $state<string[]>([]);

	// Mode & form state
	let mode = $state<PanelMode>('view');
	let editingId = $state<number | null>(null);
	let formName = $state('');
	let formTitle = $state('');
	let formSubtitle = $state('');
	let formType = $state('feature');
	let formCategory = $state('');
	let formDescription = $state('');
	let formPriority = $state('medium');
	let formSource = $state('');
	let formStatus = $state('thoughts');
	let formSemosURL = $state('');
	let formCreator = $state('');
	let addingCustomType = $state(false);
	let newCustomType = $state('');
	let addingCustomStatus = $state(false);
	let newCustomStatus = $state('');
	let saving = $state(false);
	let saveError = $state('');

	// Auto-save & versions state
	const AUTOSAVE_DELAY_MS = 3000;
	let savedPlanSnapshot = $state('');
	let autosaveBaseline = $state('');
	let createAutosaveBaseline = '';
	let autosaveDirtySince: number | null = null;
	let autosaveTimer: ReturnType<typeof setTimeout> | undefined;
	let autosaving = $state(false);
	let hasActiveAutosave = $state(false);
	let autosaveRestored = $state(false);
	let autosaveUpdatedAt = $state<string | null>(null);
	let autosaveError = $state('');
	let versionsOpen = $state<{ planId: number; title: string; anchor?: DOMRect } | null>(null);

	function snapshotFromPlan(plan: {
		name?: string;
		title?: string;
		subtitle?: string;
		plan_type?: string;
		category?: string;
		description?: string;
		priority?: string;
		source?: string;
		status?: string;
		semos_url?: string;
		creator?: string;
	}): string {
		return JSON.stringify({
			name: plan.name ?? '',
			title: plan.title ?? '',
			subtitle: plan.subtitle ?? '',
			plan_type: plan.plan_type || 'feature',
			category: plan.category ?? '',
			description: plan.description ?? '',
			priority: plan.priority || 'medium',
			source: plan.source ?? '',
			status: plan.status || 'thoughts',
			semos_url: plan.semos_url ?? '',
			creator: plan.creator ?? ''
		});
	}

	function currentPlanSnapshot(): string {
		return JSON.stringify({
			name: formName,
			title: formTitle,
			subtitle: formSubtitle,
			plan_type: formType,
			category: formCategory,
			description: formDescription,
			priority: formPriority,
			source: formSource,
			status: formStatus,
			semos_url: formSemosURL,
			creator: formCreator
		});
	}

	let isDirty = $derived.by(() => {
		if (mode === 'edit') {
			const snap = currentPlanSnapshot();
			return (
				hasActiveAutosave ||
				(savedPlanSnapshot !== '' && snap !== savedPlanSnapshot) ||
				(autosaveBaseline !== '' && snap !== autosaveBaseline)
			);
		}
		if (mode === 'create') {
			return (
				formName.trim() !== '' ||
				formTitle.trim() !== '' ||
				formSubtitle.trim() !== '' ||
				formCategory.trim() !== '' ||
				formDescription.trim() !== '' ||
				formSource.trim() !== '' ||
				formSemosURL.trim() !== '' ||
				formCreator.trim() !== ''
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

	function applyPlanToForm(plan: {
		name: string;
		title: string;
		subtitle: string;
		plan_type: string;
		category: string;
		description: string;
		priority: string;
		source: string;
		status: string;
		semos_url: string;
		creator: string;
	}) {
		formName = plan.name;
		formTitle = plan.title;
		formSubtitle = plan.subtitle;
		formType = plan.plan_type || 'feature';
		formCategory = plan.category;
		formDescription = plan.description;
		formPriority = plan.priority || 'medium';
		formSource = plan.source;
		formStatus = plan.status || 'thoughts';
		formSemosURL = plan.semos_url;
		formCreator = plan.creator;
	}

	async function runAutosave() {
		autosaveTimer = undefined;
		if (mode !== 'edit' || editingId === null) {
			autosaveDirtySince = null;
			return;
		}
		const targetId = editingId;
		const snap = currentPlanSnapshot();
		if (snap === autosaveBaseline) {
			autosaveDirtySince = null;
			return;
		}
		autosaving = true;
		autosaveError = '';
		try {
			const res = await fetch(`/api/v1/research/dev-plans/${targetId}/autosave`, {
				method: 'PUT',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({
					name: formName,
					title: formTitle,
					subtitle: formSubtitle,
					plan_type: formType.trim() || 'feature',
					category: formCategory,
					description: formDescription,
					priority: formPriority.trim() || 'medium',
					source: formSource,
					status: formStatus.trim() || 'thoughts',
					semos_url: formSemosURL,
					creator: formCreator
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
			plans = plans.map((p) => (p.id === targetId ? { ...p, has_autosave: true } : p));
			if (mode === 'edit' && editingId === targetId && currentPlanSnapshot() !== autosaveBaseline) {
				autosaveDirtySince = Date.now();
				autosaveTimer = setTimeout(() => void runAutosave(), AUTOSAVE_DELAY_MS);
			}
		} catch (e: any) {
			autosaveDirtySince = null;
			autosaveError = `${e?.message ?? m.research_autosave_failed()} (MID-20261211-16)`;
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
			await fetch(`/api/v1/research/dev-plans/${targetId}/autosave`, {
				method: 'DELETE',
				credentials: 'same-origin'
			});
			hasActiveAutosave = false;
			autosaveRestored = false;
			autosaveUpdatedAt = null;
			plans = plans.map((p) => (p.id === targetId ? { ...p, has_autosave: false } : p));
			const orig = plans.find((p) => p.id === targetId);
			if (orig) {
				applyPlanToForm(orig);
				const cleanSnap = currentPlanSnapshot();
				savedPlanSnapshot = cleanSnap;
				autosaveBaseline = cleanSnap;
			}
		} catch (e: any) {
			autosaveError = `${e?.message ?? m.research_autosave_discard_failed()} (MID-20261211-43)`;
		}
	}

	function formatTimeShort(iso: string | null): string {
		if (!iso) return '';
		const d = new Date(iso);
		if (Number.isNaN(d.getTime())) return '';
		return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' });
	}

	onDestroy(() => {
		clearAutosaveTimer();
	});

	// Activities & comments state
	let activities = $state<DevPlanActivity[]>([]);
	let activitiesLoading = $state(false);
	let activitiesError = $state('');
	let commentText = $state('');
	let postingComment = $state(false);
	let commentError = $state('');
	let quickStatusBusy = $state(false);

	// Delete confirmation dialog state (MovableDialog)
	let deleteDialog = $state<HTMLDialogElement>();
	let deleteAnchor = $state<DOMRect>();
	let deleteTarget = $state<DevPlan | null>(null);
	let deleting = $state(false);
	let deleteError = $state('');
	const deleteTitleId = $props.id();

	// Scroll containers
	let listEl = $state<HTMLDivElement>();
	let viewerEl = $state<HTMLElement>();
	let mounted = $state(false);

	let selectedPlan = $derived(plans.find((p) => p.id === selectedId) ?? null);

	let allTypes = $derived.by(() => {
		const seen = new Set<string>(BUILTIN_TYPES);
		const out: string[] = [...BUILTIN_TYPES];
		for (const p of plans) {
			const v = p.plan_type?.trim();
			if (v && !seen.has(v)) {
				seen.add(v);
				out.push(v);
			}
		}
		for (const v of customTypes) {
			const trimmed = v.trim();
			if (trimmed && !seen.has(trimmed)) {
				seen.add(trimmed);
				out.push(trimmed);
			}
		}
		if (formType.trim() && !seen.has(formType.trim())) {
			out.push(formType.trim());
		}
		return out;
	});

	let allStatuses = $derived.by(() => {
		const seen = new Set<string>(BUILTIN_STATUSES);
		const out: string[] = [...BUILTIN_STATUSES];
		for (const p of plans) {
			const v = p.status?.trim();
			if (v && !seen.has(v)) {
				seen.add(v);
				out.push(v);
			}
		}
		for (const v of customStatuses) {
			const trimmed = v.trim();
			if (trimmed && !seen.has(trimmed)) {
				seen.add(trimmed);
				out.push(trimmed);
			}
		}
		if (formStatus.trim() && !seen.has(formStatus.trim())) {
			out.push(formStatus.trim());
		}
		return out;
	});

	let allPriorities = $derived.by(() => {
		const seen = new Set<string>(BUILTIN_PRIORITIES);
		const out: string[] = [...BUILTIN_PRIORITIES];
		if (formPriority.trim() && !seen.has(formPriority.trim())) {
			out.push(formPriority.trim());
		}
		return out;
	});

	let filteredPlans = $derived.by(() => {
		const q = searchQuery.trim().toLowerCase();
		return plans.filter((p) => {
			if (filterType && p.plan_type !== filterType) return false;
			if (filterStatus && p.status !== filterStatus) return false;
			if (!q) return true;
			return (
				p.name.toLowerCase().includes(q) ||
				p.title.toLowerCase().includes(q) ||
				p.subtitle.toLowerCase().includes(q) ||
				p.category.toLowerCase().includes(q) ||
				p.description.toLowerCase().includes(q) ||
				p.source.toLowerCase().includes(q) ||
				p.creator.toLowerCase().includes(q) ||
				(p.creator_name ?? '').toLowerCase().includes(q)
			);
		});
	});

	function typeLabel(val: string): string {
		switch (val) {
			case 'module':
				return m.dev_plan_type_module();
			case 'feature':
				return m.dev_plan_type_feature();
			case 'app':
				return m.dev_plan_type_app();
			default:
				return val;
		}
	}

	function statusLabel(val: string): string {
		switch (val) {
			case 'thoughts':
				return m.dev_plan_status_thoughts();
			case 'proposed':
				return m.dev_plan_status_proposed();
			case 'review':
				return m.dev_plan_status_review();
			case 'design':
				return m.dev_plan_status_design();
			case 'implementation':
				return m.dev_plan_status_implementation();
			case 'production':
				return m.dev_plan_status_production();
			case 'rejected':
				return m.dev_plan_status_rejected();
			case 'on-hold':
				return m.dev_plan_status_on_hold();
			default:
				return val;
		}
	}

	function priorityLabel(val: string): string {
		switch (val) {
			case 'low':
				return m.dev_plan_priority_low();
			case 'medium':
				return m.dev_plan_priority_medium();
			case 'high':
				return m.dev_plan_priority_high();
			case 'critical':
				return m.dev_plan_priority_critical();
			default:
				return val;
		}
	}

	function fieldLabel(field: string): string {
		switch (field) {
			case 'name':
				return m.dev_plan_field_name();
			case 'title':
				return m.dev_plan_field_title();
			case 'subtitle':
				return m.dev_plan_field_subtitle();
			case 'plan_type':
				return m.dev_plan_field_type();
			case 'category':
				return m.dev_plan_field_category();
			case 'description':
				return m.dev_plan_field_description();
			case 'priority':
				return m.dev_plan_field_priority();
			case 'source':
				return m.dev_plan_field_source();
			case 'status':
				return m.dev_plan_field_status();
			case 'semos_url':
				return m.dev_plan_field_semos_url();
			case 'creator':
				return m.dev_plan_field_creator();
			default:
				return field;
		}
	}

	function statusColor(status: string): { bg: string; fg: string } {
		switch (status) {
			case 'thoughts':
				return darkMode
					? { bg: 'rgba(148,163,184,0.16)', fg: '#CBD5E1' }
					: { bg: 'rgba(100,116,139,0.12)', fg: '#475569' };
			case 'proposed':
				return darkMode
					? { bg: 'rgba(96,165,250,0.18)', fg: '#93C5FD' }
					: { bg: 'rgba(59,130,246,0.12)', fg: '#1D4ED8' };
			case 'review':
				return darkMode
					? { bg: 'rgba(251,191,36,0.18)', fg: '#FCD34D' }
					: { bg: 'rgba(217,119,6,0.12)', fg: '#B45309' };
			case 'design':
				return darkMode
					? { bg: 'rgba(192,132,252,0.18)', fg: '#D8B4FE' }
					: { bg: 'rgba(147,51,234,0.12)', fg: '#7E22CE' };
			case 'implementation':
				return darkMode
					? { bg: 'rgba(56,189,248,0.18)', fg: '#7DD3FC' }
					: { bg: 'rgba(2,132,199,0.12)', fg: '#0369A1' };
			case 'production':
				return darkMode
					? { bg: 'rgba(52,211,153,0.18)', fg: '#6EE7B7' }
					: { bg: 'rgba(5,150,105,0.12)', fg: '#047857' };
			case 'rejected':
				return darkMode
					? { bg: 'rgba(248,113,113,0.18)', fg: '#FCA5A5' }
					: { bg: 'rgba(220,38,38,0.12)', fg: '#B91C1C' };
			case 'on-hold':
				return darkMode
					? { bg: 'rgba(251,146,60,0.18)', fg: '#FDBA74' }
					: { bg: 'rgba(234,88,12,0.12)', fg: '#C2410C' };
			default:
				return { bg: accentTint, fg: accent };
		}
	}

	function priorityColor(priority: string): { bg: string; fg: string } {
		switch (priority) {
			case 'critical':
				return darkMode
					? { bg: 'rgba(248,113,113,0.2)', fg: '#FCA5A5' }
					: { bg: 'rgba(220,38,38,0.12)', fg: '#B91C1C' };
			case 'high':
				return darkMode
					? { bg: 'rgba(251,146,60,0.2)', fg: '#FDBA74' }
					: { bg: 'rgba(234,88,12,0.12)', fg: '#C2410C' };
			case 'low':
				return darkMode
					? { bg: 'rgba(148,163,184,0.15)', fg: '#94A3B8' }
					: { bg: 'rgba(107,114,128,0.1)', fg: '#6B7280' };
			default:
				return darkMode
					? { bg: 'rgba(129,140,248,0.16)', fg: '#A5B4FC' }
					: { bg: 'rgba(99,102,241,0.1)', fg: '#4F46E5' };
		}
	}

	function safeSemosHref(raw: string): string | null {
		const trimmed = raw.trim();
		if (!trimmed) return null;
		if (trimmed.startsWith('/')) return trimmed;
		try {
			const u = new URL(trimmed);
			if (u.protocol === 'http:' || u.protocol === 'https:') {
				return u.toString();
			}
		} catch {
			return null;
		}
		return null;
	}

	function formatDate(iso: string): string {
		if (!iso) return '';
		try {
			return new Date(iso).toLocaleString();
		} catch {
			return iso;
		}
	}

	function persistState() {
		if (!mounted || typeof sessionStorage === 'undefined') return;
		try {
			sessionStorage.setItem(
				STATE_KEY,
				JSON.stringify({
					searchQuery,
					filterType,
					filterStatus,
					selectedId,
					listCollapsed,
					mode,
					editingId,
					formName,
					formTitle,
					formSubtitle,
					formType,
					formCategory,
					formDescription,
					formPriority,
					formSource,
					formStatus,
					formSemosURL,
					formCreator,
					customTypes,
					customStatuses,
					commentText,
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
			if (typeof saved.filterType === 'string') filterType = saved.filterType;
			if (typeof saved.filterStatus === 'string') filterStatus = saved.filterStatus;
			if (typeof saved.selectedId === 'number') selectedId = saved.selectedId;
			if (typeof saved.listCollapsed === 'boolean') listCollapsed = saved.listCollapsed;
			if (saved.mode === 'view' || saved.mode === 'create' || saved.mode === 'edit') {
				mode = saved.mode;
			}
			if (typeof saved.editingId === 'number') editingId = saved.editingId;
			if (typeof saved.formName === 'string') formName = saved.formName;
			if (typeof saved.formTitle === 'string') formTitle = saved.formTitle;
			if (typeof saved.formSubtitle === 'string') formSubtitle = saved.formSubtitle;
			if (typeof saved.formType === 'string') formType = saved.formType;
			if (typeof saved.formCategory === 'string') formCategory = saved.formCategory;
			if (typeof saved.formDescription === 'string') formDescription = saved.formDescription;
			if (typeof saved.formPriority === 'string') formPriority = saved.formPriority;
			if (typeof saved.formSource === 'string') formSource = saved.formSource;
			if (typeof saved.formStatus === 'string') formStatus = saved.formStatus;
			if (typeof saved.formSemosURL === 'string') formSemosURL = saved.formSemosURL;
			if (typeof saved.formCreator === 'string') formCreator = saved.formCreator;
			if (Array.isArray(saved.customTypes)) customTypes = saved.customTypes;
			if (Array.isArray(saved.customStatuses)) customStatuses = saved.customStatuses;
			if (typeof saved.commentText === 'string') commentText = saved.commentText;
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
		filterType;
		filterStatus;
		selectedId;
		listCollapsed;
		mode;
		editingId;
		formName;
		formTitle;
		formSubtitle;
		formType;
		formCategory;
		formDescription;
		formPriority;
		formSource;
		formStatus;
		formSemosURL;
		formCreator;
		customTypes;
		customStatuses;
		commentText;
		if (mounted && mode === 'create') {
			const snap = currentPlanSnapshot();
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
			const snap = currentPlanSnapshot();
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

	$effect(() => {
		const id = selectedId;
		if (mounted && mode === 'view' && id !== null) {
			void loadActivities(id);
		}
	});

	async function parseErrorMessage(res: Response): Promise<string> {
		let errMsg = m.dev_plan_server_error({ status: res.status });
		try {
			const body = await res.json();
			if (body?.error) errMsg = body.error;
		} catch {
			// Use fallback message.
		}
		return errMsg;
	}

	async function loadPlans() {
		loading = true;
		loadError = '';
		try {
			const res = await fetch('/api/v1/research/dev-plans', { credentials: 'same-origin' });
			if (!res.ok) {
				throw new Error(await parseErrorMessage(res));
			}
			plans = await res.json();
			if (selectedId !== null && !plans.some((p) => p.id === selectedId) && mode === 'view') {
				selectedId = plans[0]?.id ?? null;
			} else if (selectedId === null && plans.length > 0 && mode === 'view') {
				selectedId = plans[0].id;
			}
		} catch (e: unknown) {
			const msg = e instanceof Error ? e.message : m.dev_plan_load_failed();
			loadError = msg.includes('(MID-') ? msg : `${msg} (MID-20261211-27)`;
		} finally {
			loading = false;
		}
	}

	async function loadActivities(planId: number) {
		activitiesLoading = true;
		activitiesError = '';
		try {
			const res = await fetch(`/api/v1/research/dev-plans/${planId}/activities`, {
				credentials: 'same-origin'
			});
			if (!res.ok) {
				throw new Error(await parseErrorMessage(res));
			}
			if (selectedId === planId) {
				activities = await res.json();
			}
		} catch (e: unknown) {
			const msg = e instanceof Error ? e.message : m.dev_plan_activities_load_failed();
			activitiesError = msg.includes('(MID-') ? msg : `${msg} (MID-20261211-48)`;
		} finally {
			activitiesLoading = false;
		}
	}

	function startCreate() {
		clearAutosaveTimer();
		savedPlanSnapshot = '';
		autosaveBaseline = '';
		createAutosaveBaseline = '';
		hasActiveAutosave = false;
		autosaveRestored = false;
		autosaveUpdatedAt = null;
		autosaveError = '';
		mode = 'create';
		editingId = null;
		formName = '';
		formTitle = '';
		formSubtitle = '';
		formType = 'feature';
		formCategory = '';
		formDescription = '';
		formPriority = 'medium';
		formSource = '';
		formStatus = 'thoughts';
		formSemosURL = '';
		formCreator = '';
		addingCustomType = false;
		newCustomType = '';
		addingCustomStatus = false;
		newCustomStatus = '';
		saveError = '';
	}

	async function startEdit(plan: DevPlan) {
		clearAutosaveTimer();
		savedPlanSnapshot = '';
		autosaveBaseline = '';
		createAutosaveBaseline = '';
		hasActiveAutosave = false;
		autosaveRestored = false;
		autosaveUpdatedAt = null;
		autosaveError = '';
		mode = 'edit';
		editingId = plan.id;
		applyPlanToForm(plan);
		savedPlanSnapshot = currentPlanSnapshot();
		addingCustomType = false;
		newCustomType = '';
		addingCustomStatus = false;
		newCustomStatus = '';
		saveError = '';
		try {
			const res = await fetch(`/api/v1/research/dev-plans/${plan.id}/autosave`, {
				credentials: 'same-origin'
			});
			if (res.ok && res.status === 200) {
				const draft = await res.json();
				if (mode === 'edit' && editingId === plan.id && draft) {
					applyPlanToForm({
						name: draft.name ?? plan.name,
						title: draft.title ?? plan.title,
						subtitle: draft.subtitle ?? '',
						plan_type: draft.plan_type || plan.plan_type || 'feature',
						category: draft.category ?? '',
						description: draft.description ?? '',
						priority: draft.priority || plan.priority || 'medium',
						source: draft.source ?? '',
						status: draft.status || plan.status || 'thoughts',
						semos_url: draft.semos_url ?? '',
						creator: draft.creator ?? plan.creator
					});
					hasActiveAutosave = true;
					autosaveRestored = true;
					autosaveUpdatedAt = draft.updated_at ?? null;
				}
			}
		} catch {
			// Fall back to saved record.
		}
		if (mode === 'edit' && editingId === plan.id) {
			autosaveBaseline = currentPlanSnapshot();
		}
	}

	function cancelForm() {
		clearAutosaveTimer();
		savedPlanSnapshot = '';
		autosaveBaseline = '';
		createAutosaveBaseline = '';
		hasActiveAutosave = false;
		autosaveRestored = false;
		autosaveUpdatedAt = null;
		mode = 'view';
		editingId = null;
		saveError = '';
		autosaveError = '';
		addingCustomType = false;
		addingCustomStatus = false;
	}

	function onTypeSelectChange(event: Event) {
		const value = (event.currentTarget as HTMLSelectElement).value;
		if (value === CUSTOM_SENTINEL) {
			addingCustomType = true;
			newCustomType = '';
		} else {
			formType = value;
			addingCustomType = false;
		}
	}

	function commitCustomType() {
		const trimmed = newCustomType.trim();
		if (!trimmed) return;
		if (!customTypes.includes(trimmed)) {
			customTypes = [...customTypes, trimmed];
		}
		formType = trimmed;
		newCustomType = '';
		addingCustomType = false;
	}

	function onStatusSelectChange(event: Event) {
		const value = (event.currentTarget as HTMLSelectElement).value;
		if (value === CUSTOM_SENTINEL) {
			addingCustomStatus = true;
			newCustomStatus = '';
		} else {
			formStatus = value;
			addingCustomStatus = false;
		}
	}

	function commitCustomStatus() {
		const trimmed = newCustomStatus.trim();
		if (!trimmed) return;
		if (!customStatuses.includes(trimmed)) {
			customStatuses = [...customStatuses, trimmed];
		}
		formStatus = trimmed;
		newCustomStatus = '';
		addingCustomStatus = false;
	}

	async function submitForm(event: SubmitEvent) {
		event.preventDefault();
		if (!formName.trim()) {
			saveError = `${m.dev_plan_required_name()} (MID-20261211-51)`;
			return;
		}
		if (!formTitle.trim()) {
			saveError = `${m.dev_plan_required_title()} (MID-20261211-55)`;
			return;
		}

		saving = true;
		saveError = '';
		clearAutosaveTimer();
		const payload = {
			name: formName.trim(),
			title: formTitle.trim(),
			subtitle: formSubtitle.trim(),
			plan_type: formType.trim() || 'feature',
			category: formCategory.trim(),
			description: formDescription,
			priority: formPriority.trim() || 'medium',
			source: formSource.trim(),
			status: formStatus.trim() || 'thoughts',
			semos_url: formSemosURL.trim(),
			creator: formCreator.trim()
		};

		try {
			const isEdit = mode === 'edit' && editingId !== null;
			const url = isEdit
				? `/api/v1/research/dev-plans/${editingId}`
				: '/api/v1/research/dev-plans';
			const res = await fetch(url, {
				method: isEdit ? 'PUT' : 'POST',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(payload)
			});
			if (!res.ok) {
				throw new Error(await parseErrorMessage(res));
			}
			const saved: DevPlan = await res.json();
			if (isEdit) {
				plans = [{ ...saved, has_autosave: false }, ...plans.filter((p) => p.id !== saved.id)];
			} else {
				plans = [{ ...saved, has_autosave: false }, ...plans];
			}
			hasActiveAutosave = false;
			autosaveRestored = false;
			autosaveUpdatedAt = null;
			savedPlanSnapshot = '';
			autosaveBaseline = '';
			createAutosaveBaseline = '';
			selectedId = saved.id;
			mode = 'view';
			editingId = null;
			await loadActivities(saved.id);
		} catch (e: unknown) {
			const msg = e instanceof Error ? e.message : m.dev_plan_save_failed();
			saveError = msg.includes('(MID-') ? msg : `${msg} (MID-20261211-01)`;
		} finally {
			saving = false;
		}
	}

	async function quickChangeStatus(plan: DevPlan, nextStatus: string) {
		if (!nextStatus || nextStatus === plan.status) return;
		quickStatusBusy = true;
		try {
			const res = await fetch(`/api/v1/research/dev-plans/${plan.id}`, {
				method: 'PUT',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({
					name: plan.name,
					title: plan.title,
					subtitle: plan.subtitle,
					plan_type: plan.plan_type,
					category: plan.category,
					description: plan.description,
					priority: plan.priority,
					source: plan.source,
					status: nextStatus,
					semos_url: plan.semos_url,
					creator: plan.creator
				})
			});
			if (!res.ok) {
				throw new Error(await parseErrorMessage(res));
			}
			const updated: DevPlan = await res.json();
			plans = [updated, ...plans.filter((p) => p.id !== updated.id)];
			await loadActivities(updated.id);
		} catch (e: unknown) {
			const msg = e instanceof Error ? e.message : m.dev_plan_save_failed();
			activitiesError = msg.includes('(MID-') ? msg : `${msg} (MID-20261211-37)`;
		} finally {
			quickStatusBusy = false;
		}
	}

	async function submitComment(event: SubmitEvent) {
		event.preventDefault();
		if (!selectedPlan || !commentText.trim()) return;
		postingComment = true;
		commentError = '';
		try {
			const res = await fetch(`/api/v1/research/dev-plans/${selectedPlan.id}/comments`, {
				method: 'POST',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ content: commentText.trim() })
			});
			if (!res.ok) {
				throw new Error(await parseErrorMessage(res));
			}
			const created: DevPlanActivity = await res.json();
			activities = [created, ...activities];
			commentText = '';
		} catch (e: unknown) {
			const msg = e instanceof Error ? e.message : m.dev_plan_comment_failed();
			commentError = msg.includes('(MID-') ? msg : `${msg} (MID-20261211-63)`;
		} finally {
			postingComment = false;
		}
	}

	async function removeComment(activityId: number) {
		if (!selectedPlan) return;
		commentError = '';
		try {
			const res = await fetch(
				`/api/v1/research/dev-plans/${selectedPlan.id}/activities/${activityId}`,
				{
					method: 'DELETE',
					credentials: 'same-origin'
				}
			);
			if (!res.ok) {
				throw new Error(await parseErrorMessage(res));
			}
			activities = activities.filter((a) => a.id !== activityId);
		} catch (e: unknown) {
			const msg = e instanceof Error ? e.message : m.dev_plan_comment_delete_failed();
			commentError = msg.includes('(MID-') ? msg : `${msg} (MID-20261211-86)`;
		}
	}

	function openDeleteDialog(plan: DevPlan, event: MouseEvent) {
		deleteTarget = plan;
		deleteError = '';
		deleteAnchor = (event.currentTarget as HTMLElement).getBoundingClientRect();
	}

	function closeDeleteDialog() {
		if (deleteDialog?.open) deleteDialog.close();
		deleteAnchor = undefined;
		deleteTarget = null;
		deleteError = '';
	}

	async function confirmDelete() {
		if (!deleteTarget) return;
		deleting = true;
		deleteError = '';
		const id = deleteTarget.id;
		try {
			const res = await fetch(`/api/v1/research/dev-plans/${id}`, {
				method: 'DELETE',
				credentials: 'same-origin'
			});
			if (!res.ok) {
				throw new Error(await parseErrorMessage(res));
			}
			plans = plans.filter((p) => p.id !== id);
			if (selectedId === id) {
				selectedId = plans[0]?.id ?? null;
				activities = [];
			}
			if (editingId === id) {
				mode = 'view';
				editingId = null;
			}
			closeDeleteDialog();
		} catch (e: unknown) {
			const msg = e instanceof Error ? e.message : m.dev_plan_delete_failed();
			deleteError = msg.includes('(MID-') ? msg : `${msg} (MID-20261211-28)`;
		} finally {
			deleting = false;
		}
	}

	onMount(async () => {
		const scroll = restoreState();
		if (mode === 'create') {
			createAutosaveBaseline = currentPlanSnapshot();
		}
		mounted = true;
		await loadPlans();
		if (mode === 'edit' && editingId !== null) {
			const targetId = editingId;
			const orig = plans.find((p) => p.id === targetId);
			if (orig) {
				savedPlanSnapshot = snapshotFromPlan(orig);
			}
			let serverBaseline = savedPlanSnapshot;
			try {
				const res = await fetch(`/api/v1/research/dev-plans/${targetId}/autosave`, {
					credentials: 'same-origin'
				});
				if (res.ok && res.status === 200) {
					const draft = await res.json();
					if (mode === 'edit' && editingId === targetId && draft) {
						hasActiveAutosave = true;
						autosaveUpdatedAt = draft.updated_at ?? autosaveUpdatedAt;
						serverBaseline = snapshotFromPlan({
							name: draft.name ?? orig?.name,
							title: draft.title ?? orig?.title,
							subtitle: draft.subtitle ?? '',
							plan_type: draft.plan_type || orig?.plan_type || 'feature',
							category: draft.category ?? '',
							description: draft.description ?? '',
							priority: draft.priority || orig?.priority || 'medium',
							source: draft.source ?? '',
							status: draft.status || orig?.status || 'thoughts',
							semos_url: draft.semos_url ?? '',
							creator: draft.creator ?? orig?.creator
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
				autosaveBaseline = serverBaseline || currentPlanSnapshot();
			}
		}
		await tick();
		if (listEl && scroll.listScrollTop) listEl.scrollTop = scroll.listScrollTop;
		if (viewerEl && scroll.viewerScrollTop) viewerEl.scrollTop = scroll.viewerScrollTop;
		if (mode === 'view' && selectedId !== null) {
			await loadActivities(selectedId);
		}
	});
</script>

<div
	class="flex h-full w-full flex-col overflow-hidden select-text"
	style="background:{pageBg}; color:{textPrimary};"
>
	<!-- Top header -->
	<div
		class="flex shrink-0 items-center justify-between border-b px-5 py-3"
		style="background:{cardBg}; border-color:{borderColor};"
	>
		<div class="flex items-center gap-3">
			<button
				type="button"
				onclick={() => (listCollapsed = !listCollapsed)}
				aria-label={listCollapsed ? m.dev_plan_show_list() : m.dev_plan_hide_list()}
				title={listCollapsed ? m.dev_plan_show_list() : m.dev_plan_hide_list()}
				aria-expanded={!listCollapsed}
				class="inline-flex h-8 w-8 items-center justify-center rounded-lg border transition-colors hover:opacity-85"
				style="background:{surface2}; border-color:{borderColor}; color:{textSecondary};"
			>
				{#if listCollapsed}
					<PanelLeftOpenIcon class="h-4 w-4" />
				{:else}
					<PanelLeftCloseIcon class="h-4 w-4" />
				{/if}
			</button>
			<div>
				<h1 class="text-base font-semibold" style="color:{textPrimary};">
					{m.dev_plan_title()}
				</h1>
				<p class="text-xs" style="color:{textSecondary};">
					{m.dev_plan_subtitle_header()}
				</p>
			</div>
		</div>
		<button
			type="button"
			onclick={startCreate}
			class="inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium text-white transition-opacity hover:opacity-90"
			style="background:{accent};"
		>
			<PlusIcon class="h-3.5 w-3.5" />
			{m.dev_plan_new_plan()}
		</button>
	</div>

	<!-- Split body -->
	<div class="flex min-h-0 flex-1 overflow-hidden">
		<!-- Left list panel -->
		{#if !listCollapsed}
		<aside
			class="flex w-80 shrink-0 flex-col border-r"
			style="background:{cardBg}; border-color:{borderColor};"
		>
			<div class="flex flex-col gap-2 border-b p-3" style="border-color:{borderColor};">
				<div class="relative">
					<SearchIcon
						class="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2"
						style="color:{textMuted};"
					/>
					<input
						type="text"
						bind:value={searchQuery}
						placeholder={m.dev_plan_search_placeholder()}
						class="w-full rounded-lg border py-1.5 pr-3 pl-8 text-xs focus:outline-none"
						style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
					/>
				</div>
				<div class="grid grid-cols-2 gap-1.5">
					<select
						bind:value={filterType}
						aria-label={m.dev_plan_field_type()}
						class="rounded-lg border px-2 py-1 text-xs focus:outline-none"
						style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
					>
						<option value="">{m.dev_plan_filter_all_types()}</option>
						{#each allTypes as t}
							<option value={t}>{typeLabel(t)}</option>
						{/each}
					</select>
					<select
						bind:value={filterStatus}
						aria-label={m.dev_plan_field_status()}
						class="rounded-lg border px-2 py-1 text-xs focus:outline-none"
						style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
					>
						<option value="">{m.dev_plan_filter_all_statuses()}</option>
						{#each allStatuses as s}
							<option value={s}>{statusLabel(s)}</option>
						{/each}
					</select>
				</div>
				<div class="text-[11px]" style="color:{textMuted};">
					{m.dev_plan_count({ count: filteredPlans.length })}
				</div>
			</div>

			<div
				bind:this={listEl}
				onscroll={persistState}
				class="flex-1 overflow-y-auto p-2"
			>
				{#if loading && plans.length === 0}
					<div class="flex items-center justify-center gap-2 py-10 text-xs" style="color:{textMuted};">
						<LoaderIcon class="h-4 w-4 animate-spin" />
						<span>{m.dev_plan_loading()}</span>
					</div>
				{:else if loadError}
					<div
						class="m-2 flex flex-col gap-2 rounded-lg border p-3 text-xs"
						style="background:{dangerTint}; border-color:{danger}; color:{danger};"
					>
						<div class="flex items-start gap-1.5">
							<AlertCircleIcon class="mt-0.5 h-3.5 w-3.5 shrink-0" />
							<span>{loadError}</span>
						</div>
						<button
							type="button"
							onclick={loadPlans}
							class="self-start rounded px-2 py-1 text-xs font-medium text-white"
							style="background:{danger};"
						>
							{m.dev_plan_retry()}
						</button>
					</div>
				{:else if filteredPlans.length === 0}
					<div class="px-3 py-10 text-center">
						<p class="text-xs font-medium" style="color:{textSecondary};">
							{plans.length === 0 ? m.dev_plan_empty_title() : m.dev_plan_empty_filtered()}
						</p>
						{#if plans.length === 0}
							<p class="mt-1 text-[11px]" style="color:{textMuted};">
								{m.dev_plan_empty_hint()}
							</p>
						{/if}
					</div>
				{:else}
					<div class="flex flex-col gap-1.5">
						{#each filteredPlans as plan (plan.id)}
							{@const isSelected = selectedId === plan.id && mode === 'view'}
							{@const stStyle = statusColor(plan.status)}
							{@const prStyle = priorityColor(plan.priority)}
							<button
								type="button"
								onclick={() => {
									selectedId = plan.id;
									mode = 'view';
								}}
								class="flex w-full flex-col gap-1 rounded-lg border p-2.5 text-left transition-colors"
								style="background:{isSelected ? accentTint : 'transparent'}; border-color:{isSelected ? accent : borderColor};"
							>
								<div class="flex items-start justify-between gap-2">
									<span class="flex min-w-0 items-center gap-1.5 text-xs font-semibold" style="color:{textPrimary};">
										<span class="line-clamp-1">{plan.title}</span>
										{#if plan.has_autosave}
											<span
												class="inline-flex shrink-0 items-center rounded px-1 py-0.5 text-[10px] font-medium"
												style="background:{accentTint}; color:{accent};"
												title={m.research_autosave_badge_hint()}
											>
												{m.research_autosave_badge()}
											</span>
										{/if}
									</span>
									{#if safeSemosHref(plan.semos_url)}
										<ExternalLinkIcon class="mt-0.5 h-3 w-3 shrink-0" style="color:{accent};" />
									{/if}
								</div>
								{#if plan.subtitle}
									<p class="line-clamp-1 text-[11px]" style="color:{textSecondary};">
										{plan.subtitle}
									</p>
								{/if}
								<div class="mt-0.5 flex flex-wrap items-center gap-1">
									<span
										class="rounded px-1.5 py-0.5 font-mono text-[10px]"
										style="background:{surface2}; color:{textSecondary};"
									>
										{plan.name}
									</span>
									<span
										class="rounded px-1.5 py-0.5 text-[10px] font-medium"
										style="background:{stStyle.bg}; color:{stStyle.fg};"
									>
										{statusLabel(plan.status)}
									</span>
									<span
										class="rounded px-1.5 py-0.5 text-[10px]"
										style="background:{surface2}; color:{textSecondary};"
									>
										{typeLabel(plan.plan_type)}
									</span>
									<span
										class="rounded px-1.5 py-0.5 text-[10px]"
										style="background:{prStyle.bg}; color:{prStyle.fg};"
									>
										{priorityLabel(plan.priority)}
									</span>
								</div>
							</button>
						{/each}
					</div>
				{/if}
			</div>
		</aside>
		{/if}

		<!-- Right detail / form panel -->
		<section
			bind:this={viewerEl}
			onscroll={persistState}
			class="min-w-0 flex-1 overflow-y-auto p-6"
		>
			{#if mode === 'create' || mode === 'edit'}
				<form
					onsubmit={submitForm}
					class="mx-auto flex max-w-3xl flex-col gap-4 rounded-xl border p-5"
					style="background:{cardBg}; border-color:{borderColor};"
				>
					<div class="flex items-center justify-between border-b pb-3" style="border-color:{borderColor};">
						<h2 class="text-sm font-semibold" style="color:{textPrimary};">
							{mode === 'create' ? m.dev_plan_create_title() : m.dev_plan_edit_title()}
						</h2>
						<button
							type="button"
							onclick={cancelForm}
							aria-label={m.dev_plan_cancel()}
							class="rounded p-1"
							style="color:{textMuted};"
						>
							<XIcon class="h-4 w-4" />
						</button>
					</div>

					{#if (mode === 'edit' || mode === 'create') && (isDirty || hasActiveAutosave || autosaving || autosaveError)}
						<div
							class="flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-1.5 text-xs"
							style="background:{autosaveError ? dangerTint : accentTint}; border-color:{autosaveError ? danger : accent}; color:{autosaveError ? danger : textPrimary};"
						>
							<span class="flex flex-wrap items-center gap-2">
								{#if autosaveError}
									<span>{autosaveError}</span>
									{#if autosaveUpdatedAt}
										<span style="color:{textSecondary};">
											{m.research_autosave_last_saved({ time: formatTimeShort(autosaveUpdatedAt) })}
										</span>
									{/if}
								{:else if autosaving}
									{autosaveUpdatedAt
										? m.research_autosave_saving_with_last({ time: formatTimeShort(autosaveUpdatedAt) })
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
							class="flex items-start gap-2 rounded-lg border p-3 text-xs"
							style="background:{dangerTint}; border-color:{danger}; color:{danger};"
						>
							<AlertCircleIcon class="mt-0.5 h-4 w-4 shrink-0" />
							<span>{saveError}</span>
						</div>
					{/if}

					<div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
						<label class="flex flex-col gap-1 text-xs">
							<span class="font-medium" style="color:{textSecondary};">
								{m.dev_plan_field_name()} *
							</span>
							<input
								type="text"
								bind:value={formName}
								placeholder={m.dev_plan_field_name_placeholder()}
								class="rounded-lg border px-3 py-1.5 font-mono text-xs focus:outline-none"
								style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
							/>
						</label>

						<label class="flex flex-col gap-1 text-xs">
							<span class="font-medium" style="color:{textSecondary};">
								{m.dev_plan_field_title()} *
							</span>
							<input
								type="text"
								bind:value={formTitle}
								placeholder={m.dev_plan_field_title_placeholder()}
								class="rounded-lg border px-3 py-1.5 text-xs focus:outline-none"
								style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
							/>
						</label>
					</div>

					<label class="flex flex-col gap-1 text-xs">
						<span class="font-medium" style="color:{textSecondary};">
							{m.dev_plan_field_subtitle()}
						</span>
						<input
							type="text"
							bind:value={formSubtitle}
							placeholder={m.dev_plan_field_subtitle_placeholder()}
							class="rounded-lg border px-3 py-1.5 text-xs focus:outline-none"
							style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
						/>
					</label>

					<div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
						<!-- Type selector with custom option -->
						<div class="flex flex-col gap-1 text-xs">
							<span class="font-medium" style="color:{textSecondary};">
								{m.dev_plan_field_type()}
							</span>
							<select
								value={addingCustomType ? CUSTOM_SENTINEL : formType}
								onchange={onTypeSelectChange}
								aria-label={m.dev_plan_field_type()}
								class="rounded-lg border px-2.5 py-1.5 text-xs focus:outline-none"
								style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
							>
								{#each allTypes as t}
									<option value={t}>{typeLabel(t)}</option>
								{/each}
								<option value={CUSTOM_SENTINEL}>{m.dev_plan_add_custom()}</option>
							</select>
							{#if addingCustomType}
								<div class="mt-1 flex gap-1">
									<input
										type="text"
										bind:value={newCustomType}
										placeholder={m.dev_plan_custom_type_placeholder()}
										onkeydown={(e) => {
											if (e.key === 'Enter') {
												e.preventDefault();
												commitCustomType();
											}
										}}
										class="min-w-0 flex-1 rounded border px-2 py-1 text-xs focus:outline-none"
										style="background:{inputBg}; border-color:{accent}; color:{textPrimary};"
									/>
									<button
										type="button"
										onclick={commitCustomType}
										class="rounded px-2 py-1 text-xs font-medium text-white"
										style="background:{accent};"
									>
										{m.dev_plan_add_option()}
									</button>
								</div>
							{/if}
						</div>

						<!-- Status selector with custom option -->
						<div class="flex flex-col gap-1 text-xs">
							<span class="font-medium" style="color:{textSecondary};">
								{m.dev_plan_field_status()}
							</span>
							<select
								value={addingCustomStatus ? CUSTOM_SENTINEL : formStatus}
								onchange={onStatusSelectChange}
								aria-label={m.dev_plan_field_status()}
								class="rounded-lg border px-2.5 py-1.5 text-xs focus:outline-none"
								style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
							>
								{#each allStatuses as s}
									<option value={s}>{statusLabel(s)}</option>
								{/each}
								<option value={CUSTOM_SENTINEL}>{m.dev_plan_add_custom()}</option>
							</select>
							{#if addingCustomStatus}
								<div class="mt-1 flex gap-1">
									<input
										type="text"
										bind:value={newCustomStatus}
										placeholder={m.dev_plan_custom_status_placeholder()}
										onkeydown={(e) => {
											if (e.key === 'Enter') {
												e.preventDefault();
												commitCustomStatus();
											}
										}}
										class="min-w-0 flex-1 rounded border px-2 py-1 text-xs focus:outline-none"
										style="background:{inputBg}; border-color:{accent}; color:{textPrimary};"
									/>
									<button
										type="button"
										onclick={commitCustomStatus}
										class="rounded px-2 py-1 text-xs font-medium text-white"
										style="background:{accent};"
									>
										{m.dev_plan_add_option()}
									</button>
								</div>
							{/if}
						</div>

						<!-- Priority -->
						<label class="flex flex-col gap-1 text-xs">
							<span class="font-medium" style="color:{textSecondary};">
								{m.dev_plan_field_priority()}
							</span>
							<select
								bind:value={formPriority}
								class="rounded-lg border px-2.5 py-1.5 text-xs focus:outline-none"
								style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
							>
								{#each allPriorities as pr}
									<option value={pr}>{priorityLabel(pr)}</option>
								{/each}
							</select>
						</label>
					</div>

					<div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
						<label class="flex flex-col gap-1 text-xs">
							<span class="font-medium" style="color:{textSecondary};">
								{m.dev_plan_field_category()}
							</span>
							<input
								type="text"
								bind:value={formCategory}
								placeholder={m.dev_plan_field_category_placeholder()}
								class="rounded-lg border px-3 py-1.5 text-xs focus:outline-none"
								style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
							/>
						</label>

						<label class="flex flex-col gap-1 text-xs">
							<span class="font-medium" style="color:{textSecondary};">
								{m.dev_plan_field_source()}
							</span>
							<input
								type="text"
								bind:value={formSource}
								placeholder={m.dev_plan_field_source_placeholder()}
								class="rounded-lg border px-3 py-1.5 text-xs focus:outline-none"
								style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
							/>
						</label>
					</div>

					<div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
						<label class="flex flex-col gap-1 text-xs">
							<span class="font-medium" style="color:{textSecondary};">
								{m.dev_plan_field_semos_url()}
							</span>
							<input
								type="text"
								bind:value={formSemosURL}
								placeholder={m.dev_plan_field_semos_url_placeholder()}
								class="rounded-lg border px-3 py-1.5 font-mono text-xs focus:outline-none"
								style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
							/>
						</label>

						<label class="flex flex-col gap-1 text-xs">
							<span class="font-medium" style="color:{textSecondary};">
								{m.dev_plan_field_creator()}
							</span>
							<input
								type="text"
								bind:value={formCreator}
								placeholder={m.dev_plan_field_creator_placeholder()}
								class="rounded-lg border px-3 py-1.5 text-xs focus:outline-none"
								style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
							/>
						</label>
					</div>

					<label class="flex flex-col gap-1 text-xs">
						<span class="font-medium" style="color:{textSecondary};">
							{m.dev_plan_field_description()}
						</span>
						<textarea
							bind:value={formDescription}
							rows={7}
							placeholder={m.dev_plan_field_description_placeholder()}
							class="rounded-lg border px-3 py-2 text-xs leading-relaxed focus:outline-none"
							style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
						></textarea>
					</label>

					<div class="flex justify-end gap-2 border-t pt-3" style="border-color:{borderColor};">
						<button
							type="button"
							onclick={cancelForm}
							disabled={saving}
							class="rounded-lg border px-3 py-1.5 text-xs font-medium"
							style="border-color:{borderColor}; background:{surface2}; color:{textSecondary};"
						>
							{m.dev_plan_cancel()}
						</button>
						<button
							type="submit"
							disabled={saving}
							class="inline-flex items-center gap-1.5 rounded-lg px-4 py-1.5 text-xs font-medium text-white disabled:opacity-50"
							style="background:{accent};"
						>
							{#if saving}
								<LoaderIcon class="h-3.5 w-3.5 animate-spin" />
								{m.dev_plan_saving()}
							{:else}
								<CheckIcon class="h-3.5 w-3.5" />
								{m.dev_plan_save()}
							{/if}
						</button>
					</div>
				</form>
			{:else if selectedPlan}
				{@const plan = selectedPlan}
				{@const stStyle = statusColor(plan.status)}
				{@const prStyle = priorityColor(plan.priority)}
				{@const semosHref = safeSemosHref(plan.semos_url)}
				<div class="mx-auto flex max-w-4xl flex-col gap-5">
					<!-- Detail card -->
					<div
						class="flex flex-col gap-4 rounded-xl border p-5"
						style="background:{cardBg}; border-color:{borderColor};"
					>
						<div class="flex flex-wrap items-start justify-between gap-3">
							<div class="min-w-0 flex-1">
								<div class="flex flex-wrap items-center gap-2">
									<span
										class="rounded px-2 py-0.5 font-mono text-xs"
										style="background:{surface2}; color:{textSecondary};"
									>
										{plan.name}
									</span>
									<span
										class="rounded px-2 py-0.5 text-xs font-medium"
										style="background:{stStyle.bg}; color:{stStyle.fg};"
									>
										{statusLabel(plan.status)}
									</span>
									<span
										class="rounded px-2 py-0.5 text-xs"
										style="background:{surface2}; color:{textSecondary};"
									>
										{typeLabel(plan.plan_type)}
									</span>
									<span
										class="rounded px-2 py-0.5 text-xs font-medium"
										style="background:{prStyle.bg}; color:{prStyle.fg};"
									>
										{priorityLabel(plan.priority)}
									</span>
								</div>
								<h2 class="mt-2 text-lg font-bold" style="color:{textPrimary};">
									{plan.title}
								</h2>
								{#if plan.subtitle}
									<p class="mt-0.5 text-sm" style="color:{textSecondary};">
										{plan.subtitle}
									</p>
								{/if}
							</div>

							<div class="flex shrink-0 items-center gap-2">
								<select
									value={plan.status}
									disabled={quickStatusBusy}
									aria-label={m.dev_plan_field_status()}
									onchange={(e) => quickChangeStatus(plan, (e.currentTarget as HTMLSelectElement).value)}
									class="rounded-lg border px-2.5 py-1.5 text-xs font-medium focus:outline-none"
									style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
								>
									{#each allStatuses as s}
										<option value={s}>{statusLabel(s)}</option>
									{/each}
								</select>
								<button
									type="button"
									onclick={(e) => {
										versionsOpen = {
											planId: plan.id,
											title: plan.title,
											anchor: (e.currentTarget as HTMLElement).getBoundingClientRect()
										};
									}}
									class="inline-flex items-center gap-1 rounded-lg border px-2.5 py-1.5 text-xs font-medium"
									style="border-color:{borderColor}; background:{surface2}; color:{textSecondary};"
								>
									<HistoryIcon class="h-3.5 w-3.5" />
									{m.fexp_versions()}
								</button>
								<button
									type="button"
									onclick={() => startEdit(plan)}
									class="inline-flex items-center gap-1 rounded-lg border px-2.5 py-1.5 text-xs font-medium"
									style="border-color:{borderColor}; background:{surface2}; color:{textPrimary};"
								>
									<PencilIcon class="h-3.5 w-3.5" />
									{m.dev_plan_edit()}
								</button>
								<button
									type="button"
									onclick={(e) => openDeleteDialog(plan, e)}
									class="inline-flex items-center gap-1 rounded-lg border px-2.5 py-1.5 text-xs font-medium"
									style="border-color:{danger}; background:{dangerTint}; color:{danger};"
								>
									<Trash2Icon class="h-3.5 w-3.5" />
									{m.dev_plan_delete()}
								</button>
							</div>
						</div>

						<!-- Metadata grid -->
						<div
							class="grid grid-cols-2 gap-3 rounded-lg border p-3 text-xs sm:grid-cols-3"
							style="background:{inputBg}; border-color:{borderColor};"
						>
							<div>
								<div class="text-[11px]" style="color:{textMuted};">{m.dev_plan_field_category()}</div>
								<div class="mt-0.5 font-medium" style="color:{textPrimary};">
									{plan.category || '—'}
								</div>
							</div>
							<div>
								<div class="text-[11px]" style="color:{textMuted};">{m.dev_plan_field_source()}</div>
								<div class="mt-0.5 font-medium" style="color:{textPrimary};">
									{plan.source || '—'}
								</div>
							</div>
							<div>
								<div class="text-[11px]" style="color:{textMuted};">{m.dev_plan_field_creator()}</div>
								<div class="mt-0.5 flex items-center gap-1 font-medium" style="color:{textPrimary};">
									<UserIcon class="h-3 w-3 shrink-0" style="color:{textMuted};" />
									<span>{plan.creator_name || plan.creator}</span>
								</div>
							</div>
							<div>
								<div class="text-[11px]" style="color:{textMuted};">{m.dev_plan_created()}</div>
								<div class="mt-0.5" style="color:{textSecondary};">
									{formatDate(plan.created_at)}
								</div>
							</div>
							<div>
								<div class="text-[11px]" style="color:{textMuted};">{m.dev_plan_updated()}</div>
								<div class="mt-0.5" style="color:{textSecondary};">
									{formatDate(plan.updated_at)}
								</div>
							</div>
							<div>
								<div class="text-[11px]" style="color:{textMuted};">{m.dev_plan_field_semos_url()}</div>
								<div class="mt-0.5">
									{#if semosHref}
										<a
											href={semosHref}
											target="_blank"
											rel="noopener noreferrer"
											class="inline-flex items-center gap-1 font-medium underline"
											style="color:{accent};"
										>
											<ExternalLinkIcon class="h-3 w-3 shrink-0" />
											<span>{m.dev_plan_open_semos()}</span>
										</a>
									{:else}
										<span style="color:{textMuted};">—</span>
									{/if}
								</div>
							</div>
						</div>

						<!-- Description -->
						<div>
							<div
								class="mb-1.5 text-[11px] font-semibold tracking-wide uppercase"
								style="color:{textMuted};"
							>
								{m.dev_plan_field_description()}
							</div>
							{#if plan.description.trim()}
								<div
									class="rounded-lg border p-3.5 text-xs leading-relaxed whitespace-pre-wrap"
									style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
								>
									{plan.description}
								</div>
							{:else}
								<p class="text-xs italic" style="color:{textMuted};">
									{m.dev_plan_no_description()}
								</p>
							{/if}
						</div>
					</div>

					<!-- Comments & Activity card -->
					<div
						class="flex flex-col gap-4 rounded-xl border p-5"
						style="background:{cardBg}; border-color:{borderColor};"
					>
						<div class="flex items-center gap-2">
							<MessageSquareIcon class="h-4 w-4" style="color:{accent};" />
							<h3 class="text-sm font-semibold" style="color:{textPrimary};">
								{m.dev_plan_activities_title()}
							</h3>
						</div>

						<!-- Comment composer -->
						<form onsubmit={submitComment} class="flex flex-col gap-2">
							<textarea
								bind:value={commentText}
								rows={3}
								placeholder={m.dev_plan_comment_placeholder()}
								class="w-full rounded-lg border px-3 py-2 text-xs leading-relaxed focus:outline-none"
								style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
							></textarea>
							{#if commentError}
								<p class="text-xs" style="color:{danger};">{commentError}</p>
							{/if}
							<div class="flex justify-end">
								<button
									type="submit"
									disabled={postingComment || !commentText.trim()}
									class="inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium text-white disabled:opacity-50"
									style="background:{accent};"
								>
									{#if postingComment}
										<LoaderIcon class="h-3.5 w-3.5 animate-spin" />
										{m.dev_plan_posting_comment()}
									{:else}
										<SendIcon class="h-3.5 w-3.5" />
										{m.dev_plan_post_comment()}
									{/if}
								</button>
							</div>
						</form>

						{#if activitiesError}
							<p class="text-xs" style="color:{danger};">{activitiesError}</p>
						{/if}

						{#if activitiesLoading && activities.length === 0}
							<div class="flex items-center gap-2 py-4 text-xs" style="color:{textMuted};">
								<LoaderIcon class="h-3.5 w-3.5 animate-spin" />
								<span>{m.dev_plan_loading()}</span>
							</div>
						{:else if activities.length === 0}
							<p class="py-4 text-center text-xs" style="color:{textMuted};">
								{m.dev_plan_no_activities()}
							</p>
						{:else}
							<div class="flex flex-col gap-2.5">
								{#each activities as act (act.id)}
									<div
										class="rounded-lg border p-3 text-xs"
										style="background:{act.activity_type === 'comment' ? inputBg : 'transparent'}; border-color:{borderColor};"
									>
										<div class="flex items-center justify-between gap-2">
											<div class="flex flex-wrap items-center gap-1.5">
												{#if act.activity_type === 'comment'}
													<MessageSquareIcon class="h-3.5 w-3.5" style="color:{accent};" />
												{:else if act.activity_type === 'status_changed'}
													<TagIcon class="h-3.5 w-3.5" style="color:{accent};" />
												{:else}
													<LayersIcon class="h-3.5 w-3.5" style="color:{textMuted};" />
												{/if}
												<span class="font-semibold" style="color:{textPrimary};">
													{act.actor_name || act.actor}
												</span>
												<span style="color:{textSecondary};">
													{#if act.activity_type === 'created'}
														{m.dev_plan_activity_created()}
													{:else if act.activity_type === 'status_changed'}
														{m.dev_plan_activity_status_changed()}
													{:else if act.activity_type === 'updated'}
														{m.dev_plan_activity_updated()}
													{:else}
														{m.dev_plan_activity_commented()}
													{/if}
												</span>
											</div>
											<div class="flex items-center gap-2">
												<span class="inline-flex items-center gap-1 text-[11px]" style="color:{textMuted};">
													<ClockIcon class="h-3 w-3" />
													{formatDate(act.created_at)}
												</span>
												{#if act.activity_type === 'comment'}
													<button
														type="button"
														onclick={() => removeComment(act.id)}
														aria-label={m.dev_plan_delete_comment()}
														title={m.dev_plan_delete_comment()}
														class="rounded p-0.5 hover:opacity-80"
														style="color:{textMuted};"
													>
														<Trash2Icon class="h-3.5 w-3.5" />
													</button>
												{/if}
											</div>
										</div>

										{#if act.activity_type === 'comment' && act.content}
											<p
												class="mt-2 leading-relaxed whitespace-pre-wrap"
												style="color:{textPrimary};"
											>
												{act.content}
											</p>
										{/if}

										{#if act.changes && Object.keys(act.changes).length > 0}
											<div class="mt-2 flex flex-col gap-1">
												{#each Object.entries(act.changes) as [field, diff]}
													<div class="flex flex-wrap items-center gap-1.5 text-[11px]">
														<span
															class="rounded px-1.5 py-0.5 font-medium"
															style="background:{surface2}; color:{textSecondary};"
														>
															{fieldLabel(field)}
														</span>
														<span style="color:{textMuted};">
															{field === 'status'
																? statusLabel(diff.from)
																: field === 'plan_type'
																	? typeLabel(diff.from)
																	: diff.from || '—'}
														</span>
														<ArrowRightIcon class="h-3 w-3" style="color:{textMuted};" />
														<span class="font-medium" style="color:{textPrimary};">
															{field === 'status'
																? statusLabel(diff.to)
																: field === 'plan_type'
																	? typeLabel(diff.to)
																	: diff.to || '—'}
														</span>
													</div>
												{/each}
											</div>
										{/if}
									</div>
								{/each}
							</div>
						{/if}
					</div>
				</div>
			{:else}
				<div class="flex h-full flex-col items-center justify-center gap-3 text-center">
					<p class="max-w-sm text-xs" style="color:{textSecondary};">
						{m.dev_plan_select_prompt()}
					</p>
					<button
						type="button"
						onclick={startCreate}
						class="inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium text-white"
						style="background:{accent};"
					>
						<PlusIcon class="h-3.5 w-3.5" />
						{m.dev_plan_new_plan()}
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
				{m.dev_plan_delete_confirm_title()}
			</h2>
			<button
				type="button"
				onclick={closeDeleteDialog}
				aria-label={m.dev_plan_cancel()}
				class="rounded p-1"
				style="color:{textMuted};"
			>
				<XIcon class="h-4 w-4" />
			</button>
		</header>
		<div class="flex flex-col gap-3 p-4">
			<p class="text-xs leading-relaxed" style="color:{textSecondary};">
				{m.dev_plan_delete_confirm_body({ title: deleteTarget.title })}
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
					{m.dev_plan_cancel()}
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
					{m.dev_plan_delete()}
				</button>
			</div>
		</div>
	</dialog>
{/if}

{#if versionsOpen}
	<ResearchVersionsDialog
		apiBase={`/api/v1/research/dev-plans/${versionsOpen.planId}/versions`}
		docTitle={versionsOpen.title}
		anchor={versionsOpen.anchor}
		{darkMode}
		onclose={() => (versionsOpen = null)}
		onrestored={(payload) => {
			const restored: DevPlan | undefined = payload?.plan;
			if (restored) {
				plans = plans.map((p) => (p.id === restored.id ? { ...restored, has_autosave: false } : p));
				if (mode === 'edit' && editingId === restored.id) {
					clearAutosaveTimer();
					applyPlanToForm(restored);
					hasActiveAutosave = false;
					autosaveRestored = false;
					autosaveUpdatedAt = null;
					const restoredSnap = currentPlanSnapshot();
					savedPlanSnapshot = restoredSnap;
					autosaveBaseline = restoredSnap;
				}
				void loadActivities(restored.id);
			}
		}}
	/>
{/if}
