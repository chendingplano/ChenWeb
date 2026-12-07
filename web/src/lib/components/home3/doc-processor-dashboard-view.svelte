<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { onMount, tick } from 'svelte';
	import ActivityIcon from '@lucide/svelte/icons/activity';
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import CircleCheckIcon from '@lucide/svelte/icons/circle-check';
	import XCircleIcon from '@lucide/svelte/icons/x-circle';
	import ClockIcon from '@lucide/svelte/icons/clock';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import SearchIcon from '@lucide/svelte/icons/search';
	import PlayIcon from '@lucide/svelte/icons/play';
	import SquareIcon from '@lucide/svelte/icons/square';
	import AlertCircleIcon from '@lucide/svelte/icons/alert-circle';
	import CheckSquareIcon from '@lucide/svelte/icons/check-square';
	import ChevronRightIcon from '@lucide/svelte/icons/chevron-right';
	import ChevronDownIcon from '@lucide/svelte/icons/chevron-down';
	import PauseIcon from '@lucide/svelte/icons/pause';
	import {
		getKbInput,
		listDocProcLogs,
		listKbInputs,
		getKbFrontendConfig,
		stopKbInput,
		type KbInputRecord,
		type ParseState
	} from '$lib/services/kbService';
	import RemoteDocumentConfirmation from './remote-document-confirmation.svelte';
	import RunAllDialog from './run-all-dialog.svelte';
	import { createDefaultRecordBrowserFilters } from './topic-tree-record-browser.js';
	import KbInputSearchDialog from '$lib/components/home3/kb-input-search-dialog.svelte';
	import SystemMonitorView from './system-monitor-view.svelte';
	import {
		MANDATORY_DISPLAY_STAGES,
		MANDATORY_PROCESSOR_IDS,
		buildManualLaunchPayload,
		buildStageDefs,
		computeStages,
		createLaunchedRun,
		manualUnfinishedPreStage,
		activeProcessorStages,
		reconcileLaunchedRun,
		recordConfiguredProcessors,
		failedProcessorIdsFromStatus,
		defaultRestartProcessorSelection,
		isActiveRecord,
		isMappingTriageFailure,
		retainUnchangedData,
		visibleStages,
		processorSelectionForPackage,
		type LaunchedRun,
		type ProcessorPackages,
		type StageInfo,
		type StageStatus,
		type StatusEntry
	} from './doc-processor-dashboard-state';

	let { darkMode = true }: { darkMode: boolean } = $props();
	let dashboardRoot: HTMLElement;

	// Design tokens
	let cardBg = $derived(darkMode ? '#1F2333' : '#FFFFFF');
	let surface2 = $derived(darkMode ? '#252A3A' : '#ECEEF2');
	let surface3 = $derived(darkMode ? '#1A1E2C' : '#F8F9FB');
	let borderColor = $derived(darkMode ? '#2D3348' : '#E4E6EB');
	let accent = $derived(darkMode ? '#818CF8' : '#6366F1');
	let accentTint = $derived(darkMode ? 'rgba(129,140,248,0.15)' : 'rgba(99,102,241,0.10)');
	let textPrimary = $derived(darkMode ? '#E2E8F0' : '#111827');
	let textSecondary = $derived(darkMode ? '#94A3B8' : '#6B7280');
	let textMuted = $derived(darkMode ? '#64748B' : '#9CA3AF');
	let colorSuccess = $derived(darkMode ? '#34D399' : '#10B981');
	let colorSuccessTint = $derived(darkMode ? 'rgba(52,211,153,0.12)' : 'rgba(16,185,129,0.10)');
	let colorError = $derived(darkMode ? '#F87171' : '#EF4444');
	let colorErrorTint = $derived(darkMode ? 'rgba(248,113,113,0.12)' : 'rgba(239,68,68,0.10)');
	// Same amber convention as semantic-diagnostics-labels.ts's 'warn' severity
	// (task 5.5) -- routine vocabulary-triage backlog, not a genuine failure.
	let colorWarning = $derived(darkMode ? '#FBBF24' : '#F59E0B');
	let colorWarningTint = $derived(darkMode ? 'rgba(251,191,36,0.12)' : 'rgba(245,158,11,0.10)');

	// Resolve names at the presentation boundary so language switches preserve selections.
	let processorLabels: Record<string, string> = $derived({
		staged: m.doc_processor_dashboard_name_staged(),
		parsing: m.doc_processor_dashboard_name_parsing(),
		converting: m.doc_processor_dashboard_name_converting(),
		blocking: m.doc_processor_dashboard_name_blocking(),
		static_analyzer: m.doc_processor_dashboard_name_static_analyzer(),
		chunking: m.doc_processor_dashboard_name_chunking(),
		extract_doc_metadata: m.doc_processor_dashboard_name_extract_doc_metadata(),
		generate_scene_blocks: m.doc_processor_dashboard_name_generate_scene_blocks(),
		extract_metrics: m.doc_processor_dashboard_name_extract_metrics(),
		extract_metrics_simple: m.doc_processor_dashboard_name_extract_metrics_simple(),
		extract_references: m.doc_processor_dashboard_name_extract_references(),
		extract_provisions: m.doc_processor_dashboard_name_extract_provisions(),
		extract_semantic_projections: m.doc_processor_dashboard_name_extract_semantic_projections(),
		extract_entity: m.doc_processor_dashboard_name_extract_entity(),
		extract_relation: m.doc_processor_dashboard_name_extract_relation(),
		extract_products: m.doc_processor_dashboard_name_extract_products(),
		generate_topics: m.doc_processor_dashboard_name_generate_topics(),
		extract_inventory_items: m.doc_processor_dashboard_name_extract_inventory_items(),
		extract_metric_definitions: m.doc_processor_dashboard_name_extract_metric_definitions(),
		extract_test_methods: m.doc_processor_dashboard_name_extract_test_methods(),
		extract_product_structure: m.doc_processor_dashboard_name_extract_product_structure(),
		normalize_assertions: m.doc_processor_dashboard_name_normalize_assertions(),
		associate_semantics: m.doc_processor_dashboard_name_associate_semantics(),
		project_semantics: m.doc_processor_dashboard_name_project_semantics(),
		extract_summaries: m.doc_processor_dashboard_name_extract_summaries(),
		parse_file: m.doc_processor_dashboard_parse_file_2(),
		convert_parse_result: m.doc_processor_dashboard_convert_parse_result_2()
	});

	// ── Config ────────────────────────────────────────────────────────────

	// requiredProcessors: the configurable processors enabled in config.local.toml.
	// Populated once on mount from GET /api/v1/kb/config.
	let requiredProcessors = $state<string[]>([]);
	let processorPackages = $state<ProcessorPackages>({});
	let selectedProcessorPackage = $state('Default');

	let selectableProcessorIds = $derived([...MANDATORY_PROCESSOR_IDS, ...requiredProcessors]);

	// Show Phase A processors plus processors present in requiredProcessors (from config).
	// buildStageDefs never gates on a static catalog — any id present here gets a
	// stage def, generic ones included.
	let CONFIGURABLE_PROCESSORS = $derived(
		buildStageDefs(selectableProcessorIds).filter((s) => selectableProcessorIds.includes(s.id))
	);

	// configuredProcessorIds: mandatory + required — the set isActiveRecord checks.
	let configuredProcessorIds = $derived([...MANDATORY_PROCESSOR_IDS, ...requiredProcessors]);
	let activePipelineLimit = $state(10);

	// ── Active pipelines state ─────────────────────────────────────────────

	let activePipelines = $state<KbInputRecord[]>([]);
	let waitingPipelines = $state<KbInputRecord[]>([]);
	let pipelinesLoading = $state(true);
	let pipelinesError = $state('');
	let lastPoll = $state('');
	let tooltipState = $state<{
		recordId: number;
		stageId: string;
		label: string;
		status: StageStatus;
		entry?: StatusEntry;
		progress?: string;
		progressLoading?: boolean;
		x: number;
		y: number;
	} | null>(null);
	let stageProgressCache = $state<Record<string, string | null>>({});

	// ── Sync control state ────────────────────────────────────────────────
	const SYNC_INTERVAL_SECONDS = 5;
	let autoSync = $state(true);
	let syncInterval: ReturnType<typeof setInterval> | null = null;
	let pdfPollInterval: ReturnType<typeof setInterval> | null = null;
	let emptyPollCount = 0;
	let prevActivePipelinesCount = 0;

	// ── PDF Parsing monitor state ──────────────────────────────────────────

	const PDF_ACTIVE_LIMIT = 20;
	let pdfActiveParsing = $state<KbInputRecord[]>([]);
	let pdfParsingError = $state('');
	let pdfStats = $state({ total: 0, success: 0, failed: 0, active: 0, waiting: 0 });

	// Pie chart segments (parsed-success / parsed-failed / active / waiting)
	let pieData = $derived([
		{
			key: 'success',
			label: m.doc_processor_dashboard_parsed_success(),
			value: pdfStats.success,
			color: colorSuccess
		},
		{
			key: 'failed',
			label: m.doc_processor_dashboard_parsed_failed(),
			value: pdfStats.failed,
			color: colorError
		},
		{
			key: 'active',
			label: m.doc_processor_dashboard_active(),
			value: pdfStats.active,
			color: accent
		},
		{
			key: 'waiting',
			label: m.doc_processor_dashboard_waiting(),
			value: pdfStats.waiting,
			color: textMuted
		}
	]);
	let pieTotal = $derived(pieData.reduce((sum, d) => sum + d.value, 0));

	// Donut geometry — circumference of an r=42 circle.
	const DONUT_C = 2 * Math.PI * 42;
	let pieSegments = $derived.by(() => {
		const total = pieTotal;
		let acc = 0;
		return pieData.map((d) => {
			const frac = total > 0 ? d.value / total : 0;
			const seg = { ...d, frac, dash: frac * DONUT_C, offset: -acc * DONUT_C };
			acc += frac;
			return seg;
		});
	});

	// Bar chart series (new records / parsed-success / parsed-failed / wait)
	let barData = $derived([
		{ label: m.doc_processor_dashboard_new_records(), value: pdfStats.total, color: accent },
		{
			label: m.doc_processor_dashboard_parsed_success(),
			value: pdfStats.success,
			color: colorSuccess
		},
		{ label: m.doc_processor_dashboard_parsed_failed(), value: pdfStats.failed, color: colorError },
		{ label: m.doc_processor_dashboard_wait(), value: pdfStats.waiting, color: textMuted }
	]);
	let barMax = $derived(Math.max(1, ...barData.map((b) => b.value)));

	type ParsePhase = {
		name: string;
		progress: number;
		status: 'pending' | 'active' | 'complete';
		elapsed_seconds?: number;
		window?: { index: number; total: number; start_page: number; end_page: number; total_pages: number };
	};
	type ParseEntry = KbInputRecord['status'][number] & { phases?: ParsePhase[]; num_pages?: number };

	// Read a 0–100 percentage from a parsing entry's free-form progress string
	// ("45%", "3/10", …). Returns null when no numeric progress is available.
	// The PDF parser writes operation="parsed" (proc_status: active → success/fail).
	// Match any of the canonical parse operation names so progress is found.
	function findParseEntry(record: KbInputRecord): ParseEntry | undefined {
		const PARSE_OPS = new Set(['parsed', 'parsing', 'parse']);
		return (record.status ?? []).find((e) => PARSE_OPS.has((e.operation ?? '').toLowerCase()));
	}

	function parseProgressPercent(record: KbInputRecord): number | null {
		const entry = findParseEntry(record);
		const raw = entry?.progress?.trim();
		if (!raw) return null;
		const pct = raw.match(/(\d+(?:\.\d+)?)\s*%/);
		if (pct) {
			const value = Math.max(0, Math.min(100, parseFloat(pct[1])));
			// 0% while actively parsing means no real page progress yet —
			// return null so the indeterminate animation plays instead of a flat bar.
			const isActive =
				(entry?.proc_status ?? (entry as Record<string, unknown>)?.['proc-status'] ?? '')
					.toString()
					.toLowerCase() === 'active';
			if (value === 0 && isActive) return null;
			return value;
		}
		const ratio = raw.match(/(\d+)\s*\/\s*(\d+)/);
		if (ratio) {
			const a = parseFloat(ratio[1]);
			const b = parseFloat(ratio[2]);
			if (b > 0) return Math.max(0, Math.min(100, (a / b) * 100));
		}
		return null;
	}

	function parsingProgressText(record: KbInputRecord): string {
		const entry = findParseEntry(record);
		const raw = entry?.progress?.trim() ?? '';
		const isActive =
			(entry?.proc_status ?? (entry as Record<string, unknown>)?.['proc-status'] ?? '')
				.toString()
				.toLowerCase() === 'active';
		if (raw === '0%' && isActive) {
			// Show server-side elapsed time (ms_used advances via heartbeat every 15 s).
			const msUsed = (entry as Record<string, unknown>)?.ms_used;
			if (typeof msUsed === 'number' && msUsed > 0) {
				const secs = Math.floor(msUsed / 1000);
				if (secs < 60) return `${secs}s`;
				const mins = Math.floor(secs / 60);
				const remSecs = secs % 60;
				return remSecs > 0 ? `${mins}m ${remSecs}s` : `${mins}m`;
			}
			return ''; // template falls through to 'parsing…'
		}
		return raw;
	}

	async function pollPdfParsing() {
		if (!dashboardRoot || dashboardRoot.closest('[hidden]')) return;
		const base = {
			docType: 'all',
			parseState: 'all' as ParseState,
			fileName: '',
			startTime: '',
			endTime: '',
			page: 1,
			pageSize: 1
		};
		try {
			const [activeRes, successRes, failedRes, waitingRes, totalRes] = await Promise.all([
				listKbInputs({ ...base, pageSize: PDF_ACTIVE_LIMIT, parseState: 'parsing' }),
				listKbInputs({ ...base, parseState: 'parsed_success' }),
				listKbInputs({ ...base, parseState: 'parsed_failed' }),
				listKbInputs({ ...base, parseState: 'pending' }),
				listKbInputs({ ...base })
			]);
			pdfActiveParsing = retainUnchangedData(
				pdfActiveParsing,
				(activeRes.results ?? []).filter((r) => !r.file_name?.toLowerCase().endsWith('.zip'))
			);
			pdfStats = retainUnchangedData(pdfStats, {
				total: totalRes.total ?? 0,
				success: successRes.total ?? 0,
				failed: failedRes.total ?? 0,
				active: activeRes.total ?? 0,
				waiting: waitingRes.total ?? 0
			});
			pdfParsingError = '';
		} catch (err) {
			pdfParsingError =
				err instanceof Error ? err.message : m.doc_processor_dashboard_failed_to_load_pdf_parsing();
		}
		// If active parses detected while pipeline sync is paused, wake it back up.
		if (pdfStats.active > 0 && !autoSync) {
			startAutoSync();
		}
	}

	// ── Manual launch state ────────────────────────────────────────────────

	let searchDialogOpen = $state(false);
	let selectedRecords = $state<KbInputRecord[]>([]);
	let processors = $state<Record<string, boolean>>(
		Object.fromEntries(MANDATORY_PROCESSOR_IDS.map((p) => [p, true]))
	);
	let parseFileChecked = $state(false);
	let convertChecked = $state(false);
	let showConfirm = $state(false);
	let launching = $state(false);
	let launchError = $state('');
	let launchToast = $state<{ kind: 'success' | 'error'; msg: string } | null>(null);
	let launchedRuns = $state<LaunchedRun[]>([]);
	let pollingLaunchedRuns = $state(false);
	type RunMode = 'unfinished' | 'failed' | 'unfinished_failed' | 'force';
	let runMode = $state<RunMode>('failed');
	// Records the confirm dialog lists: the records picked in the window. The run
	// mode decides only the processors, not which records.
	let confirmRecords = $derived(selectedRecords);
	// Force Run uses the checkboxes the user set. The other modes use each
	// record's own configured processors (see effectiveProcessorIds).
	let configuredSelection = $derived(
		processorSelectionForPackage(selectedProcessorPackage, processorPackages, selectableProcessorIds)
	);
	let activeSelection = $derived(runMode === 'force' ? processors : configuredSelection);
	// The processors the confirmation summary lists. Force Run lists the boxes
	// that are checked. The other modes list the steps that will run on the
	// picked records, so a record that has only one failed step shows only that.
	let summaryStepIds = $derived(
		new Set<string>(
			runMode === 'force'
				? selectableProcessorIds.filter((p) => activeSelection[p])
				: confirmRecords.flatMap((rec) =>
						fullRerun
							? effectiveProcessorIds(rec)
							: stepsToRun(rec, runMode).map((st) => st.id)
					)
		)
	);
	// Parse File or Convert re-runs the record's parse or convert and then every
	// configured processor. The user must confirm that before launching.
	let fullRerun = $derived(parseFileChecked || convertChecked);
	let fullRerunConfirmed = $state(false);
	let runStageIds = $derived(
		new Set<string>([
			...(parseFileChecked ? ['parsing'] : []),
			...(convertChecked ? ['converting'] : []),
			...selectableProcessorIds.filter((p) => activeSelection[p])
		])
	);
	let maxRecords = $state<number>(5);
	let noEligibleDialog = $state<{
		recordCount: number;
		modeLabel: string;
	} | null>(null);

	$effect(() => {
		const len = selectedRecords.length;
		if (len > 0) {
			maxRecords = len;
		} else if (runMode === 'force') {
			runMode = 'failed';
		}
	});

	// ── Stop state ─────────────────────────────────────────────────────────

	let stoppingIds = $state<Set<number>>(new Set());

	async function doStop(record: KbInputRecord) {
		if (stoppingIds.has(record.id)) return;
		stoppingIds = new Set([...stoppingIds, record.id]);
		try {
			await stopKbInput(record.id);
			launchToast = {
				kind: 'success',
				msg: m.doc_processor_dashboard_stop_requested_for_record({ id: record.id })
			};
			setTimeout(() => {
				launchToast = null;
			}, 4000);
		} catch (err) {
			launchToast = {
				kind: 'error',
				msg: err instanceof Error ? err.message : m.doc_processor_dashboard_stop_failed()
			};
			setTimeout(() => {
				launchToast = null;
			}, 4000);
		} finally {
			stoppingIds = new Set([...stoppingIds].filter((id) => id !== record.id));
		}
	}

	// ── Detail dialog state ────────────────────────────────────────────────

	let detailRecord = $state<KbInputRecord | null>(null);
	let detailRawJsonEl = $state<HTMLElement | null>(null);
	let detailHasOverflow = $state(false);

	async function openDetail(record: KbInputRecord) {
		detailRecord = record;
		detailHasOverflow = false;
		await tick();
		if (detailRawJsonEl) {
			detailHasOverflow = detailRawJsonEl.scrollHeight > detailRawJsonEl.clientHeight;
		}
	}

	function closeDetail() {
		detailRecord = null;
	}

	// ── Restart dialog state ───────────────────────────────────────────────

	let restartTarget = $state<KbInputRecord | null>(null);
	let restartProcessors = $state<Record<string, boolean>>(
		Object.fromEntries(MANDATORY_PROCESSOR_IDS.map((p) => [p, true]))
	);
	let restartParseFile = $state(false);
	let restartConvert = $state(false);
	let showRestartDialog = $state(false);
	let remoteConfirmation: ReturnType<typeof RemoteDocumentConfirmation>;
	let documentSearchFilters = $state(createDefaultRecordBrowserFilters());
	let restarting = $state(false);
	let restartError = $state('');

	// ── Failed Pipelines state ─────────────────────────────────────────────

	const FAILED_PAGE_SIZE = 30;
	let failedExpanded = $state(false);
	let failedRecords = $state<KbInputRecord[]>([]);
	let failedLoading = $state(false);
	let failedError = $state('');
	let failedPage = $state(1);
	let failedTotal = $state(0);
	let failedLoaded = $state(false);

	let failedTotalPages = $derived(Math.max(1, Math.ceil(failedTotal / FAILED_PAGE_SIZE)));

	// ── Helpers ────────────────────────────────────────────────────────────

	function stageStatusColor(status: StageStatus): string {
		if (status === 'success') return colorSuccess;
		if (status === 'failed') return colorError;
		if (status === 'in-progress') return accent;
		return textMuted;
	}

	function stageStatusBg(status: StageStatus): string {
		if (status === 'success') return colorSuccessTint;
		if (status === 'failed') return colorErrorTint;
		if (status === 'in-progress') return accentTint;
		return 'transparent';
	}

	function recordTitle(record: KbInputRecord): string {
		return (
			record.title?.trim() ||
			record.name?.trim() ||
			record.file_name?.trim() ||
			m.doc_processor_dashboard_record_2({ id: record.id })
		);
	}

	function formatTime(s?: string): string {
		if (!s) return '—';
		return s.slice(0, 19).replace('T', ' ');
	}

	function lastStatusText(record: KbInputRecord): string {
		const items = record.status ?? [];
		if (!items.length) return processorLabels.staged;
		const last = items[items.length - 1];
		const ps = last.proc_status ?? last['proc-status'] ?? last.status ?? '';
		return `${processorLabels[last.operation ?? ''] ?? last.operation ?? '?'} · ${ps || 'running'}`;
	}

	// ── Sync helpers ─────────────────────────────────────────────────────

	function startAutoSync() {
		if (syncInterval !== null) return;
		autoSync = true;
		emptyPollCount = 0;
		syncInterval = setInterval(pollPipelines, SYNC_INTERVAL_SECONDS * 1000);
	}

	function stopAutoSync() {
		if (syncInterval !== null) {
			clearInterval(syncInterval);
			syncInterval = null;
		}
		autoSync = false;
	}

	function toggleSync() {
		if (autoSync) stopAutoSync();
		else startAutoSync();
	}

	// ── API calls ──────────────────────────────────────────────────────────

	async function pollPipelines() {
		if (!dashboardRoot || dashboardRoot.closest('[hidden]')) return;
		const prevCount = prevActivePipelinesCount;
		try {
			const waiting: KbInputRecord[] = [];
			let page = 1;
			let total = 0;
			do {
				const result = await listKbInputs({
					docType: 'all',
					parseState: 'all',
					fileName: '',
					startTime: '',
					endTime: '',
					page,
					pageSize: 500,
					pipelineFilter: 'peak_waiting'
				});
				const records = result.results ?? [];
				waiting.push(...records);
				total = result.total;
				page++;
				if (records.length === 0) break;
			} while (waiting.length < total);
			const res = await listKbInputs({
				docType: 'all',
				parseState: 'all',
				fileName: '',
				startTime: '',
				endTime: '',
				page: 1,
				pageSize: activePipelineLimit,
				operation: 'doc_processing',
				procStatus: 'running'
			});
			const ids = configuredProcessorIds;
			const newPipelines = (res.results ?? [])
				.filter((r) => !r.file_name?.toLowerCase().endsWith('.zip'))
				.filter((r) => isActiveRecord(r, ids))
				.slice(0, activePipelineLimit);
			const newCount = newPipelines.length;
			activePipelines = retainUnchangedData(activePipelines, newPipelines);
			waitingPipelines = retainUnchangedData(waitingPipelines, waiting);
			prevActivePipelinesCount = newCount;
			lastPoll = new Date().toLocaleTimeString();
			pipelinesError = '';

			// Turn sync back on when pipelines or active parses appear while sync was off
			if (!autoSync && (newCount > 0 || pdfStats.active > 0)) {
				startAutoSync();
			}
			// Track consecutive empty polls; disable sync after 5 with no active tasks.
			// Keep syncing as long as PDF parsing is active or a recent manual launch is still pending.
			const hasRecentPendingLaunch = launchedRuns.some(
				(r) => (r.status === 'queued' || r.status === 'running') && Date.now() - r.launchedAt < 180_000
			);
			if (hasRecentPendingLaunch) {
				await pollLaunchedRuns();
			}
			if (
				newCount === 0 &&
				waitingPipelines.length === 0 &&
				pdfStats.active === 0 &&
				!hasRecentPendingLaunch
			) {
				emptyPollCount++;
				if (emptyPollCount >= 5 && autoSync) stopAutoSync();
			} else {
				emptyPollCount = 0;
			}
		} catch (err) {
			pipelinesError =
				err instanceof Error ? err.message : m.doc_processor_dashboard_failed_to_load_pipelines();
		} finally {
			pipelinesLoading = false;
		}
	}

	async function pollLaunchedRuns(forceAll = false) {
		const targets = launchedRuns.filter(
			(r) => forceAll || r.status === 'queued' || r.status === 'running'
		);
		if (targets.length === 0 || pollingLaunchedRuns) return;
		pollingLaunchedRuns = true;
		try {
			const settled = await Promise.allSettled(targets.map((r) => getKbInput(r.recordId)));
			const byId = new Map<number, KbInputRecord>();
			settled.forEach((res, idx) => {
				if (res.status === 'fulfilled' && res.value?.record) {
					byId.set(targets[idx].recordId, res.value.record);
				}
			});
			if (byId.size > 0) {
				launchedRuns = launchedRuns.map((run) => {
					const fresh = byId.get(run.recordId);
					if (!fresh) return run;
					return reconcileLaunchedRun(run, fresh, configuredProcessorIds);
				});
			}
		} finally {
			pollingLaunchedRuns = false;
		}
	}

	async function publishEvent(subject: string, payload: Record<string, unknown>) {
		const res = await fetch('/api/v1/jetstream/events', {
			method: 'POST',
			credentials: 'same-origin',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({ subject, payload: JSON.stringify(payload) })
		});
		if (!res.ok) {
			const body = await res.json().catch(() => null);
			throw new Error(
				body?.error_msg ??
					body?.message ??
					m.doc_processor_dashboard_request_failed({ status: res.status })
			);
		}
	}

	async function doLaunch(
		record: KbInputRecord,
		procs: Record<string, boolean>,
		reParse: boolean,
		reConvert: boolean,
		allowRemote: boolean,
		scope: RunMode | null,
		startReason: string
	) {
		// Non-Force runs send the record's own configured processors. The server
		// then keeps only the steps whose status matches the run scope.
		const chosen =
			scope === 'failed' || scope === 'unfinished' || scope === 'unfinished_failed'
				? effectiveProcessorIds(record)
				: selectableProcessorIds.filter((p) => procs[p]);
		if (!allowRemote && reParse) {
			await publishEvent('kb.pdf.staged', {
				record_id: String(record.id),
				type: record.type ?? 'pdf',
				status: 'success',
				force: true,
				convert: reConvert,
				operation: chosen,
				start_reason: startReason,
				...(!parseFileChecked && scope && scope !== 'force' ? { run_scope: scope } : {})
			});
			return;
		}
		if (!allowRemote && reConvert) {
			const payload: Record<string, unknown> = {
				record_id: String(record.id),
				type: 'pdf',
				status: 'success',
				force: true,
				start_reason: startReason
			};
			payload.operation = chosen;
			if (!convertChecked && scope && scope !== 'force') payload.run_scope = scope;
			await publishEvent('kb.pdf.parsed', payload);
			return;
		}
		const payload = buildManualLaunchPayload(
			record.id,
			selectedProcessorPackage,
			chosen,
			scope === 'force',
			scope === 'force'
		);
		await publishEvent('kb.pdf.start-doc-processing', {
			...payload,
			start_reason: startReason,
			...(scope ? { run_scope: scope } : {}),
			...(allowRemote ? { allow_remote_doc: true } : {})
		});
	}

	// The processors a non-Force run considers on one record: the record's own
	// configured set, with the mandatory steps always included. Records without a
	// snapshot fall back to the selected package.
	// A record without a snapshot also gets every processor whose status is failed.
	function effectiveProcessorIds(rec: KbInputRecord): string[] {
		const snapshot = recordConfiguredProcessors(rec);
		if (snapshot) return [...new Set([...MANDATORY_PROCESSOR_IDS, ...snapshot])];
		const packageIds = selectableProcessorIds.filter((p) => configuredSelection[p]);
		const failedIds = failedProcessorIdsFromStatus(rec, selectableProcessorIds);
		return [...new Set([...MANDATORY_PROCESSOR_IDS, ...packageIds, ...failedIds])];
	}

	// The stages a run may execute on one record. Force Run uses the checkboxes.
	function stageIdsFor(rec: KbInputRecord): Set<string> {
		if (runMode === 'force') return runStageIds;
		return new Set<string>([
			...(parseFileChecked || (!fullRerun && manualUnfinishedPreStage(rec, runMode) === 'parsing') ? ['parsing'] : []),
			...(convertChecked || (!fullRerun && manualUnfinishedPreStage(rec, runMode) === 'converting') ? ['converting'] : []),
			...effectiveProcessorIds(rec)
		]);
	}

	function filterByRunMode(records: KbInputRecord[], mode: RunMode): KbInputRecord[] {
		if (mode === 'force') {
			const hasProcessor = selectableProcessorIds.some((id) => runStageIds.has(id));
			return records.filter((record) => record.doc_origin !== 'remote' || hasProcessor);
		}
		return records.filter((rec) => stepsToRun(rec, mode).length > 0);
	}

	// The steps a run in this mode executes on one record: the stages it may run
	// whose status matches the mode.
	function stepsToRun(rec: KbInputRecord, mode: RunMode) {
		const selectedStageIds = stageIdsFor(rec);
		const stageProcessorIds = mode === 'force' ? selectableProcessorIds : effectiveProcessorIds(rec);
		return computeStages(rec, stageProcessorIds).filter((s) => {
			if (!selectedStageIds.has(s.id)) return false;
			if (rec.doc_origin === 'remote' && ['parsing', 'converting'].includes(s.id)) return false;
			if (mode === 'unfinished') return s.status === 'pending' || s.status === 'in-progress';
			if (mode === 'failed') return s.status === 'failed';
			return s.status === 'pending' || s.status === 'in-progress' || s.status === 'failed';
		});
	}

	function activeLaunchSteps(rec: KbInputRecord) {
		const ids = fullRerun ? [...stageIdsFor(rec)] : stepsToRun(rec, runMode).map((step) => step.id);
		return activeProcessorStages(rec, ids);
	}
	function activeLabel(rec: KbInputRecord) {
		return `${m.doc_processor_dashboard_active_processors({ processors: activeLaunchSteps(rec).map((step) => processorLabels[step.id] ?? step.id).join(', ') })} (MID-20261129-06)`;
	}
	function activeWarning() {
		return `${m.doc_processor_dashboard_active_warning()} (MID-20261129-09)`;
	}

	// Launch needs at least one picked record, a valid Max, and a processor.
	let canLaunch = $derived(
		someProcessorsSelected() && selectedRecords.length > 0 && maxRecords >= 1 && !isNaN(maxRecords)
	);

	function handleLaunchClick() {
		// Step 1 is the records picked in the window. Step 2, the processors, is
		// decided by the run mode and the selections in the confirmation.
		if (selectedRecords.length === 0) return;
		launchError = '';
		fullRerunConfirmed = false;
		showConfirm = true;
	}

	async function confirmLaunch(event: MouseEvent) {
		if (!confirmRecords.length || launching) return;
		if (fullRerun && !fullRerunConfirmed) return;
		const anchor = (event.currentTarget as HTMLButtonElement).getBoundingClientRect();
		launching = true;
		launchError = '';
		try {
			let eligible = filterByRunMode(confirmRecords, runMode).slice(
				0,
				maxRecords
			);
			if (eligible.length === 0) {
				showConfirm = false;
				const modeLabel =
					runMode === 'unfinished'
						? m.doc_processor_dashboard_mode_unfinished()
						: runMode === 'failed'
							? m.doc_processor_dashboard_mode_failed()
							: m.doc_processor_dashboard_mode_unfinished_or_failed();
				noEligibleDialog = { recordCount: confirmRecords.length, modeLabel };
				return;
			}
			const remoteCount = eligible.filter((record) => record.doc_origin === 'remote').length;
			if (remoteCount > 0) {
				const decision = await remoteConfirmation.ask(anchor, eligible.length, remoteCount);
				if (decision === 'cancel') return;
				if (decision === 'skip') eligible = eligible.filter((record) => record.doc_origin !== 'remote');
			}
			showConfirm = false;
			if (eligible.length === 0) return;
			const now = Date.now();
			const pendingRuns = eligible.map((record) => {
				const stageIds = fullRerun
					? [...stageIdsFor(record)]
					: stepsToRun(record, runMode).map((s) => s.id);
				return createLaunchedRun(
					record.id,
					recordTitle(record),
					record,
					stageIds,
					configuredProcessorIds,
					now
				);
			});
			const results = await Promise.allSettled(
				eligible.map((record) => doLaunch(record, activeSelection, parseFileChecked || (!fullRerun && manualUnfinishedPreStage(record, runMode) === 'parsing'), convertChecked || (!fullRerun && manualUnfinishedPreStage(record, runMode) !== null), record.doc_origin === 'remote', runMode, 'manual_run'))
			);
			const updatedRuns = pendingRuns.map((run, idx) => {
				const res = results[idx];
				if (res.status === 'rejected') {
					const msg =
						res.reason instanceof Error ? res.reason.message : m.doc_processor_dashboard_unknown_error();
					return { ...run, status: 'failed' as const, error: msg };
				}
				return run;
			});
			const launchedIds = new Set(updatedRuns.map((r) => r.recordId));
			launchedRuns = [
				...updatedRuns,
				...launchedRuns.filter((r) => !launchedIds.has(r.recordId))
			].slice(0, 20);
			const failures = results.filter((r) => r.status === 'rejected') as PromiseRejectedResult[];
			if (failures.length === 0) {
				const n = eligible.length;
				if (!autoSync) startAutoSync();
				setTimeout(() => {
					void pollLaunchedRuns();
				}, 1000);
				launchToast = {
					kind: 'success',
					msg: m.doc_processor_dashboard_launched_record({ n, plural: n !== 1 ? 's' : '' })
				};
			} else {
				const firstMsg =
					failures[0].reason instanceof Error
						? failures[0].reason.message
						: m.doc_processor_dashboard_unknown_error();
				launchToast = {
					kind: 'error',
					msg: `${failures.length}/${eligible.length} failed: ${firstMsg}`
				};
			}
			setTimeout(() => {
				launchToast = null;
			}, 4000);
		} catch (err) {
			launchError = err instanceof Error ? err.message : m.doc_processor_dashboard_launch_failed();
		} finally {
			launching = false;
		}
	}

	// ── Run All Unfinished / Run All Failed ────────────────────────────────

	let runAllDialog: ReturnType<typeof RunAllDialog>;
	let runAllBusy = $state<'unfinished' | 'failed' | null>(null);

	// The steps a run-all in this mode executes on one record: its configured
	// processors whose status is unfinished or failed (see the devdoc
	// 2026112802). Parse and Convert are not part of it.
	function runAllSteps(rec: KbInputRecord, mode: 'unfinished' | 'failed') {
		return computeStages(rec, effectiveProcessorIds(rec)).filter((s) => {
			if (!effectiveProcessorIds(rec).includes(s.id)) return false;
			if (rec.doc_origin === 'remote' && ['parsing', 'converting'].includes(s.id)) return false;
			return mode === 'failed'
				? s.status === 'failed'
				: s.status === 'pending' || s.status === 'in-progress';
		});
	}

	// Reads every record of kb.inputs, newest page by page.
	async function loadAllInputs(failedOnly: boolean): Promise<KbInputRecord[]> {
		const pageSize = 500;
		const all: KbInputRecord[] = [];
		let page = 1;
		let total = 0;
		do {
			const res = await listKbInputs({
				docType: 'all',
				parseState: 'all',
				fileName: '',
				startTime: '',
				endTime: '',
				failedProcessorsOnly: failedOnly,
				page,
				pageSize
			});
			const rows = res.results ?? [];
			if (rows.length === 0) break;
			all.push(...rows);
			total = res.total ?? 0;
			page++;
		} while (all.length < total);
		return all;
	}

	async function runAll(mode: 'unfinished' | 'failed', event: MouseEvent) {
		if (runAllBusy || launching) return;
		const anchor = (event.currentTarget as HTMLButtonElement).getBoundingClientRect();
		runAllBusy = mode;
		launchError = '';
		try {
			const candidates = (await loadAllInputs(mode === 'failed')).filter(
				(rec) => runAllSteps(rec, mode).length > 0
			);
			if (candidates.length === 0) {
				const kind =
					mode === 'failed' ? m.run_all_kind_failed() : m.run_all_kind_unfinished();
				launchToast = {
					kind: 'error',
					msg: `${m.run_all_none_found({ kind })} (MID-20261129-33)`
				};
				setTimeout(() => (launchToast = null), 4000);
				return;
			}
			const rows = candidates.map((rec) => ({
				id: rec.id,
				title: recordTitle(rec),
				steps: runAllSteps(rec, mode)
					.map((st) => processorLabels[st.id] ?? st.id)
					.join(', '),
				activeSteps: activeProcessorStages(rec, runAllSteps(rec, mode).map((step) => step.id))
					.map((step) => processorLabels[step.id] ?? step.id).join(', ')
			}));
			const max = await runAllDialog.ask(
				anchor,
				mode === 'failed' ? m.run_all_title_failed() : m.run_all_title_unfinished(),
				rows
			);
			if (max === null) return;
			let eligible = candidates.slice(0, max);
			const remoteCount = eligible.filter((rec) => rec.doc_origin === 'remote').length;
			if (remoteCount > 0) {
				const decision = await remoteConfirmation.ask(anchor, eligible.length, remoteCount);
				if (decision === 'cancel') return;
				if (decision === 'skip') eligible = eligible.filter((rec) => rec.doc_origin !== 'remote');
			}
			if (eligible.length === 0) return;
			const results = await Promise.allSettled(
				eligible.map((rec) =>
					doLaunch(
						rec,
						configuredSelection,
						false,
						false,
						rec.doc_origin === 'remote',
						mode,
						mode === 'failed' ? 'run_all_failed' : 'run_all_unfinished'
					)
				)
			);
			const failures = results.filter((r) => r.status === 'rejected') as PromiseRejectedResult[];
			if (failures.length === 0) {
				const n = eligible.length;
				if (!autoSync) startAutoSync();
				launchToast = {
					kind: 'success',
					msg: m.doc_processor_dashboard_launched_record({ n, plural: n !== 1 ? 's' : '' })
				};
			} else {
				const firstMsg =
					failures[0].reason instanceof Error
						? failures[0].reason.message
						: m.doc_processor_dashboard_unknown_error();
				launchToast = { kind: 'error', msg: `${failures.length}/${eligible.length} failed: ${firstMsg}` };
			}
			setTimeout(() => (launchToast = null), 4000);
		} catch (err) {
			console.error('run-all failed', { mode, loc: 'MID-20261129-82', err });
			launchError = `${err instanceof Error ? err.message : m.run_all_search_failed()} (MID-20261129-82)`;
		} finally {
			runAllBusy = null;
		}
	}

	async function confirmRestart(event: MouseEvent) {
		const target = restartTarget;
		if (!target || restarting) return;
		const anchor = (event.currentTarget as HTMLButtonElement).getBoundingClientRect();
		restarting = true;
		restartError = '';
		try {
			const remote = target.doc_origin === 'remote';
			if (remote && await remoteConfirmation.ask(anchor, 1, 1) !== 'include') return;
			await doLaunch(target, restartProcessors, restartParseFile, restartConvert, remote, null, 'manual_restart');
			showRestartDialog = false;
			restartTarget = null;
			launchToast = { kind: 'success', msg: m.doc_processor_dashboard_restart_triggered() };
			setTimeout(() => {
				launchToast = null;
			}, 4000);
		} catch (err) {
			restartError =
				err instanceof Error ? err.message : m.doc_processor_dashboard_restart_failed();
		} finally {
			restarting = false;
		}
	}

	function openRestart(record: KbInputRecord) {
		restartTarget = record;
		restartProcessors = getDefaultRestartProcessors(record);
		restartParseFile = false;
		restartConvert = false;
		restartError = '';
		showRestartDialog = true;
	}

	function getDefaultRestartProcessors(record: KbInputRecord): Record<string, boolean> {
		return defaultRestartProcessorSelection(record, selectableProcessorIds);
	}

	type FailedStep = { operation: string; isMappingTriage: boolean };

	function getFailedSteps(record: KbInputRecord): FailedStep[] {
		return (record.status ?? [])
			.filter((e) => {
				const ps = (
					(e as StatusEntry).proc_status ??
					(e as StatusEntry)['proc-status'] ??
					e.status ??
					''
				).toLowerCase();
				return ps === 'failed' || ps === 'fail';
			})
			.map((e) => ({
				operation: e.operation ?? '?',
				isMappingTriage: isMappingTriageFailure(e as StatusEntry)
			}));
	}

	// A record whose only failed steps are routine mapping-triage backlog
	// (ADR 2026081801 task 5.8) isn't "broken" -- Restart won't fix it, only
	// approving/correcting the value_range_type mapping will.
	function isMappingTriageOnly(steps: FailedStep[]): boolean {
		return steps.length > 0 && steps.every((s) => s.isMappingTriage);
	}

	async function loadFailedPipelines() {
		failedLoading = true;
		failedError = '';
		try {
			const res = await listKbInputs({
				docType: 'all',
				parseState: 'all',
				fileName: '',
				startTime: '',
				endTime: '',
				page: failedPage,
				pageSize: FAILED_PAGE_SIZE,
				procStatus: 'failed'
			});
			failedRecords = retainUnchangedData(failedRecords, res.results ?? []);
			failedTotal = res.total ?? 0;
			failedLoaded = true;
		} catch (err) {
			failedError =
				err instanceof Error
					? err.message
					: m.doc_processor_dashboard_failed_to_load_failed_pipelines();
		} finally {
			failedLoading = false;
		}
	}

	function toggleFailedExpanded() {
		failedExpanded = !failedExpanded;
		if (failedExpanded && !failedLoaded && !failedLoading) {
			void loadFailedPipelines();
		}
	}

	function failedGoToPage(page: number) {
		if (page < 1 || page > failedTotalPages) return;
		failedPage = page;
		void loadFailedPipelines();
	}

	function allProcessorsSelected(): boolean {
		return selectableProcessorIds.every((p) => processors[p]);
	}

	// Only Force Run reads the Processors checkboxes. The other run modes use the
	// configured package, so an empty checkbox list must not disable Launch for them.
	function someProcessorsSelected(): boolean {
		if (runMode !== 'force') return true;
		return parseFileChecked || convertChecked || selectableProcessorIds.some((p) => processors[p]);
	}

	function toggleAll() {
		const next = !allProcessorsSelected();
		if (!next) {
			// Deselect all: also clear the optional pre-processors.
			parseFileChecked = false;
			convertChecked = false;
		}
		processors = Object.fromEntries(selectableProcessorIds.map((p) => [p, next]));
	}

	function allRestartSelected(): boolean {
		return selectableProcessorIds.every((p) => restartProcessors[p]);
	}

	function selectFailedProcessors() {
		const failedStageIds = new Set<string>();
		for (const rec of selectedRecords) {
			for (const stage of computeStages(rec, selectableProcessorIds)) {
				if (stage.status === 'failed') failedStageIds.add(stage.id);
			}
		}
		if (failedStageIds.size === 0) return;
		// 'parsing' → parseFileChecked; 'converting' → convertChecked (parse takes priority).
		// If parse failed, launching parse_file re-chains the full downstream automatically.
		const hasParseFailed = failedStageIds.has('parsing');
		const hasConvertFailed = failedStageIds.has('converting');
		parseFileChecked = hasParseFailed;
		convertChecked = !hasParseFailed && hasConvertFailed;
		processors = Object.fromEntries(
			selectableProcessorIds.map((p) => [
				p,
				!hasParseFailed && !hasConvertFailed && failedStageIds.has(p)
			])
		);
	}

	function selectIncompletedProcessors() {
		const incompleteStageIds = new Set<string>();
		for (const rec of selectedRecords) {
			for (const stage of computeStages(rec, selectableProcessorIds)) {
				if (stage.status !== 'success') incompleteStageIds.add(stage.id);
			}
		}
		if (incompleteStageIds.size === 0) return;
		const hasParseIncomplete = incompleteStageIds.has('parsing');
		const hasConvertIncomplete = incompleteStageIds.has('converting');
		parseFileChecked = hasParseIncomplete;
		convertChecked = !hasParseIncomplete && hasConvertIncomplete;
		processors = Object.fromEntries(
			selectableProcessorIds.map((p) => [
				p,
				!hasParseIncomplete && !hasConvertIncomplete && incompleteStageIds.has(p)
			])
		);
	}

	function toggleAllRestart() {
		const next = !allRestartSelected();
		restartProcessors = Object.fromEntries(selectableProcessorIds.map((p) => [p, next]));
	}

	function showTooltip(e: MouseEvent, recordId: number, stage: StageInfo) {
		const el = e.currentTarget as HTMLElement;
		const rect = el.getBoundingClientRect();
		const cacheKey = `${recordId}:${stage.id}`;
		const cachedProgress = stageProgressCache[cacheKey];
		tooltipState = {
			recordId,
			stageId: stage.id,
			label: stage.label,
			status: stage.status,
			entry: stage.entry,
			progress: stage.entry?.progress ?? cachedProgress ?? undefined,
			progressLoading:
				stage.status === 'in-progress' && !stage.entry?.progress && cachedProgress === undefined,
			x: rect.left + rect.width / 2,
			y: rect.top
		};
		if (stage.status === 'in-progress' && !stage.entry?.progress && cachedProgress === undefined) {
			void hydrateTooltipProgress(recordId, stage.id);
		}
	}

	function hideTooltip() {
		tooltipState = null;
	}

	async function hydrateTooltipProgress(recordId: number, stageId: string) {
		const cacheKey = `${recordId}:${stageId}`;
		try {
			const res = await listDocProcLogs({
				docProcName: stageId,
				recordId,
				page: 1,
				pageSize: 10,
				orderBy: 'create_time',
				orderDir: 'desc'
			});
			const progress =
				res.results?.find((row) => row.proc_progress?.trim())?.proc_progress?.trim() || null;
			stageProgressCache = { ...stageProgressCache, [cacheKey]: progress };
			if (tooltipState && tooltipState.recordId === recordId && tooltipState.stageId === stageId) {
				tooltipState = {
					...tooltipState,
					progress: progress ?? undefined,
					progressLoading: false
				};
			}
		} catch {
			stageProgressCache = { ...stageProgressCache, [cacheKey]: null };
			if (tooltipState && tooltipState.recordId === recordId && tooltipState.stageId === stageId) {
				tooltipState = {
					...tooltipState,
					progressLoading: false
				};
			}
		}
	}

	function loadProcessorConfig() {
		getKbFrontendConfig()
			.then((cfg) => {
				const req = cfg.required_processors ?? [];
				requiredProcessors = req;
				processorPackages = cfg.processor_packages ?? {};
				const packageNames = Object.keys(processorPackages);
				if (packageNames.length > 0) {
					selectedProcessorPackage =
						packageNames.find((name) => name.toLowerCase() === 'default') ?? packageNames[0];
				}
				activePipelineLimit = Math.max(1, cfg.max_doc_process_pipelines ?? 10);
				processors = processorSelectionForPackage(selectedProcessorPackage, processorPackages, [
					...MANDATORY_PROCESSOR_IDS,
					...req
				]);
			})
			.catch(() => {
				// Keep defaults on failure
			});
	}

	onMount(() => {
		loadProcessorConfig();
		const handleConfigUpdated = () => loadProcessorConfig();
		window.addEventListener('kb-doc-processor-config-updated', handleConfigUpdated);

		pollPipelines();
		syncInterval = setInterval(pollPipelines, SYNC_INTERVAL_SECONDS * 1000);
		// PDF parsing has its own timer, independent of pipeline sync, so the
		// active list keeps refreshing even when sync is paused or stalled.
		pollPdfParsing();
		pdfPollInterval = setInterval(pollPdfParsing, SYNC_INTERVAL_SECONDS * 1000);
		return () => {
			window.removeEventListener('kb-doc-processor-config-updated', handleConfigUpdated);
			if (syncInterval !== null) clearInterval(syncInterval);
			if (pdfPollInterval !== null) clearInterval(pdfPollInterval);
		};
	});
</script>

<!-- ══════════════════════════════════════════════════════════════
     Root
══════════════════════════════════════════════════════════════ -->
<div bind:this={dashboardRoot} class="flex flex-col select-text" style="min-height:100%;">
	<!-- ── Toast ─────────────────────────────────────────────── -->
	{#if launchToast}
		<div
			class="fixed top-6 right-6 z-50 flex items-center gap-2 rounded-xl px-4 py-3"
			style="background:{launchToast.kind === 'success' ? colorSuccessTint : colorErrorTint};
			       border:1px solid {launchToast.kind === 'success' ? colorSuccess : colorError}40;
			       color:{launchToast.kind === 'success' ? colorSuccess : colorError};
			       font-size:13px; font-weight:500; box-shadow:0 4px 16px rgba(0,0,0,0.25);"
		>
			{#if launchToast.kind === 'success'}
				<CircleCheckIcon class="h-4 w-4 shrink-0" />
			{:else}
				<XCircleIcon class="h-4 w-4 shrink-0" />
			{/if}
			{launchToast.msg}
		</div>
	{/if}

	<!-- ── Floating tooltip ───────────────────────────────────── -->
	{#if tooltipState}
		<div
			class="pointer-events-none fixed z-50 rounded-lg px-3 py-2"
			style="
				left:{tooltipState.x}px; top:{tooltipState.y - 8}px;
				transform:translate(-50%, -100%);
				background:{cardBg}; border:1px solid {borderColor};
				box-shadow:0 8px 24px rgba(0,0,0,0.30);
				min-width:160px; max-width:280px;
			"
		>
			<div
				style="font-size:11px; font-weight:600; color:{stageStatusColor(
					tooltipState.status
				)}; margin-bottom:4px; text-transform:uppercase; letter-spacing:0.08em;"
			>
				{processorLabels[tooltipState.stageId] ?? tooltipState.label} · {tooltipState.status}
			</div>
			{#if tooltipState.entry}
				{#if tooltipState.progress}
					<div style="font-size:12px; color:{textSecondary};">
						{m.doc_processor_dashboard_progress({ progress: tooltipState.progress })}
					</div>
				{:else if tooltipState.progressLoading}
					<div style="font-size:12px; color:{textMuted};">
						{m.doc_processor_dashboard_loading_progress()}
					</div>
				{/if}
				{#if tooltipState.entry.time || tooltipState.entry.start_time}
					<div style="font-size:11px; color:{textMuted}; font-family:monospace; margin-top:2px;">
						{formatTime(tooltipState.entry.time ?? tooltipState.entry.start_time)}
					</div>
				{/if}
				{#if tooltipState.entry.error}
					<div style="font-size:11px; color:{colorError}; margin-top:4px; word-break:break-word;">
						{tooltipState.entry.error}
					</div>
				{/if}
			{:else}
				<div style="font-size:12px; color:{textMuted};">
					{m.doc_processor_dashboard_not_yet_started()}
				</div>
			{/if}
		</div>
	{/if}

	<!-- ════════════════════════════════════════════════════════
	     Section 1 — Active Pipelines
	══════════════════════════════════════════════════════════ -->
	<section class="p-6">
		<!-- Section header -->
		<div class="mb-4 flex items-start justify-between">
			<div>
				<h2 style="font-size:15px; font-weight:600; color:{textPrimary}; margin:0 0 3px;">
					{m.doc_processor_dashboard_active_pipelines()}
				</h2>
				<p style="font-size:12px; color:{textMuted}; margin:0;">
					{m.doc_processor_dashboard_live_processing_threads()}
				</p>
			</div>
			<div class="flex items-center gap-3">
				{#if lastPoll}
					<span style="font-size:11px; color:{textMuted}; font-family:monospace;"
						>{m.doc_processor_dashboard_updated({ lastPoll })}</span
					>
				{/if}
				<span style="font-size:11px; color:{textMuted};"
					>{autoSync
						? m.doc_processor_dashboard_live_processing_threads_refreshes_every({
								seconds: SYNC_INTERVAL_SECONDS
							})
						: m.doc_processor_dashboard_live_processing_threads_auto_sync()}</span
				>
				<!-- Stop Sync / Start Sync toggle -->
				<button
					onclick={toggleSync}
					class="flex items-center gap-1.5 rounded-lg px-3 py-1.5 transition-none"
					style="background:{autoSync ? surface2 : colorSuccessTint}; border:1px solid {autoSync
						? borderColor
						: colorSuccess + '50'}; color:{autoSync
						? textSecondary
						: colorSuccess}; font-size:12px; font-weight:500; cursor:pointer;"
					onmouseenter={(e) => {
						(e.currentTarget as HTMLElement).style.color = autoSync ? textPrimary : colorSuccess;
						(e.currentTarget as HTMLElement).style.borderColor = autoSync
							? accent + '60'
							: colorSuccess;
					}}
					onmouseleave={(e) => {
						(e.currentTarget as HTMLElement).style.color = autoSync ? textSecondary : colorSuccess;
						(e.currentTarget as HTMLElement).style.borderColor = autoSync
							? borderColor
							: colorSuccess + '50';
					}}
				>
					{#if autoSync}
						<PauseIcon class="h-3 w-3" />
						{m.doc_processor_dashboard_stop_sync()}
					{:else}
						<PlayIcon class="h-3 w-3" />
						{m.doc_processor_dashboard_start_sync()}
					{/if}
				</button>
				<button
					onclick={pollPipelines}
					class="flex items-center gap-1.5 rounded-lg px-3 py-1.5 transition-none"
					style="background:{surface2}; border:1px solid {borderColor}; color:{textSecondary}; font-size:12px; font-weight:500; cursor:pointer;"
					onmouseenter={(e) => {
						(e.currentTarget as HTMLElement).style.color = textPrimary;
						(e.currentTarget as HTMLElement).style.borderColor = accent + '60';
					}}
					onmouseleave={(e) => {
						(e.currentTarget as HTMLElement).style.color = textSecondary;
						(e.currentTarget as HTMLElement).style.borderColor = borderColor;
					}}
				>
					<RefreshCwIcon class="h-3 w-3" />
					{m.doc_processor_dashboard_refresh()}
				</button>
			</div>
		</div>

		<!-- Loading skeleton -->
		{#if pipelinesLoading}
			<div class="space-y-3">
				{#each Array(3) as _, i}
					<div
						class="rounded-xl"
						style="height:90px; background:{surface2}; border:1px solid {borderColor}; opacity:{1 -
							i * 0.25};"
					></div>
				{/each}
			</div>

			<!-- Error -->
		{:else if pipelinesError}
			<div
				class="flex items-center gap-3 rounded-xl p-4"
				style="background:{colorErrorTint}; border:1px solid {colorError}30; color:{colorError}; font-size:13px;"
			>
				<AlertCircleIcon class="h-4 w-4 shrink-0" />
				{pipelinesError}
			</div>

			<!-- Empty state -->
		{:else if activePipelines.length === 0}
			<div
				class="flex flex-col items-center rounded-xl py-14"
				style="background:{surface2}; border:1px solid {borderColor};"
			>
				<ActivityIcon class="mb-3 h-10 w-10" style="color:{textMuted}; opacity:0.4;" />
				<p style="font-size:14px; font-weight:500; color:{textSecondary}; margin:0 0 6px;">
					{m.doc_processor_dashboard_no_active_pipelines()}
				</p>
				<p
					style="font-size:12px; color:{textMuted}; margin:0; max-width:320px; text-align:center; line-height:1.5;"
				>
					{m.doc_processor_dashboard_processing_threads_appear_here_while()}
				</p>
			</div>

			<!-- Pipeline cards -->
		{:else}
			<div class="space-y-3">
				{#each activePipelines as record (record.id)}
					{@const stages = visibleStages(
						computeStages(record, selectableProcessorIds),
						requiredProcessors
					)}
					<div
						class="rounded-xl p-4"
						style="background:{cardBg}; border:1px solid {borderColor}; box-shadow:0 1px 3px rgba(0,0,0,0.20);"
					>
						<!-- Card header -->
						<div class="mb-4 flex items-center justify-between">
							<div class="flex min-w-0 items-center gap-2">
								<span
									style="font-family:monospace; font-size:10px; font-weight:600; color:{accent};
									       background:{accentTint}; border:1px solid {accent}30; border-radius:6px; padding:1px 6px; flex-shrink:0;"
									>#{record.id}</span
								>
								<span
									class="truncate"
									style="font-size:13px; font-weight:600; color:{textPrimary}; max-width:340px;"
									title={recordTitle(record)}>{recordTitle(record)}</span
								>
								<span
									style="font-size:10px; padding:1px 7px; border-radius:999px;
									       background:{accentTint}; color:{accent}; font-family:monospace; flex-shrink:0;"
									>{record.type}</span
								>
							</div>
							<div class="flex shrink-0 items-center gap-2">
								<span style="font-size:11px; color:{textMuted}; font-family:monospace;"
									>{formatTime(record.modify_time)}</span
								>
								<!-- Detail button -->
								<button
									onclick={() => openDetail(record)}
									title={m.doc_processor_dashboard_view_status_details()}
									class="flex items-center gap-1 rounded-lg px-2.5 py-1.5"
									style="background:{surface2}; border:1px solid {borderColor}; color:{textMuted}; font-size:12px; cursor:pointer;"
									onmouseenter={(e) => {
										(e.currentTarget as HTMLElement).style.background = accentTint;
										(e.currentTarget as HTMLElement).style.color = accent;
									}}
									onmouseleave={(e) => {
										(e.currentTarget as HTMLElement).style.background = surface2;
										(e.currentTarget as HTMLElement).style.color = textMuted;
									}}
								>
									<FileTextIcon class="h-3 w-3" />
									{m.doc_processor_dashboard_detail()}
								</button>
								<!-- Stop button -->
								<button
									onclick={() => doStop(record)}
									disabled={stoppingIds.has(record.id)}
									title={m.doc_processor_dashboard_request_pipeline_stop()}
									class="flex items-center gap-1 rounded-lg px-2.5 py-1.5"
									style="background:{surface2}; border:1px solid {borderColor}; color:{textMuted}; font-size:12px; cursor:{stoppingIds.has(
										record.id
									)
										? 'not-allowed'
										: 'pointer'}; opacity:{stoppingIds.has(record.id) ? 0.5 : 1};"
									onmouseenter={(e) => {
										if (!stoppingIds.has(record.id))
											(e.currentTarget as HTMLElement).style.background = colorErrorTint;
									}}
									onmouseleave={(e) => {
										(e.currentTarget as HTMLElement).style.background = surface2;
									}}
								>
									<SquareIcon class="h-3 w-3" />
									{stoppingIds.has(record.id)
										? m.doc_processor_dashboard_stopping()
										: m.doc_processor_dashboard_stop()}
								</button>
								<!-- Restart button -->
								<button
									onclick={() => openRestart(record)}
									class="flex items-center gap-1 rounded-lg px-2.5 py-1.5"
									style="background:{accentTint}; border:1px solid {accent}30; color:{accent}; font-size:12px; font-weight:500; cursor:pointer;"
									onmouseenter={(e) => {
										(e.currentTarget as HTMLElement).style.background = accent + '25';
									}}
									onmouseleave={(e) => {
										(e.currentTarget as HTMLElement).style.background = accentTint;
									}}
								>
									<PlayIcon class="h-3 w-3" />
									{m.doc_processor_dashboard_restart()}
								</button>
							</div>
						</div>

						<!-- Pipeline visualization — single horizontal chain -->
						<div class="flex items-center gap-0 overflow-x-auto" style="padding-bottom:4px;">
							{#each stages as stage, i}
								<!-- svelte-ignore a11y_no_static_element_interactions -->
								<div
									class="relative flex shrink-0 flex-col items-center"
									style="min-width:68px;"
									onmouseenter={(e) => showTooltip(e, record.id, stage)}
									onmouseleave={hideTooltip}
								>
									<div
										class="flex items-center justify-center rounded-full"
										style="
											width:28px; height:28px;
											background:{stageStatusBg(stage.status)};
											border:2px solid {stageStatusColor(stage.status)}{stage.status === 'pending' ? '40' : ''};
											{stage.status === 'in-progress' ? 'animation:pulse-ring 1.5s ease-in-out infinite;' : ''}
										"
									>
										{#if stage.status === 'success'}
											<CircleCheckIcon class="h-3.5 w-3.5" style="color:{colorSuccess};" />
										{:else if stage.status === 'failed'}
											<XCircleIcon class="h-3.5 w-3.5" style="color:{colorError};" />
										{:else if stage.status === 'in-progress'}
											<div
												class="rounded-full"
												style="width:8px; height:8px; background:{accent}; animation:pulse 1s ease-in-out infinite;"
											></div>
										{:else}
											<ClockIcon class="h-3 w-3" style="color:{textMuted}; opacity:0.5;" />
										{/if}
									</div>
									<div
										style="font-size:9px; color:{stageStatusColor(stage.status)}{stage.status ===
										'pending'
											? '80'
											: ''}; margin-top:4px; text-align:center; white-space:nowrap; max-width:68px; overflow:hidden; text-overflow:ellipsis;"
									>
										{processorLabels[stage.id] ?? stage.label}
									</div>
								</div>
								{#if i < stages.length - 1}
									<div
										style="flex:0 0 16px; height:2px; background:{borderColor}; margin-bottom:13px; flex-shrink:0;"
									></div>
								{/if}
							{/each}
						</div>

						<!-- Status line -->
						<div
							class="mt-3"
							style="font-size:11px; color:{textMuted}; font-family:monospace; border-top:1px solid {borderColor}; padding-top:8px;"
						>
							{m.doc_processor_dashboard_last({ record: lastStatusText(record) })}
						</div>
					</div>
				{/each}
			</div>
		{/if}
		{#if !pipelinesLoading && !pipelinesError && waitingPipelines.length > 0}
			<div class="mt-6 w-full md:w-1/2">
				<h3 style="font-size:15px; font-weight:600; color:{textPrimary}; margin:0 0 4px;">
					{m.doc_processor_dashboard_waiting_pipelines()} ({waitingPipelines.length})
				</h3>
				<p style="font-size:12px; color:{textMuted}; margin:0 0 12px;">
					{m.doc_processor_dashboard_peak_wait_description()}
				</p>
				<div class="space-y-2">
					{#each waitingPipelines as record (record.id)}
						<div
							class="flex items-center justify-between gap-3 rounded-xl p-4"
							style="background:{cardBg}; border:1px solid {borderColor};"
						>
							<div class="flex min-w-0 items-center gap-2">
								<ClockIcon class="h-4 w-4 shrink-0" style="color:{colorWarning};" />
								<span style="color:{accent}; font-size:12px;">#{record.id}</span>
								<span
									class="truncate"
									style="color:{textPrimary}; font-size:13px;"
									title={recordTitle(record)}>{recordTitle(record)}</span
								>
							</div>
							<div class="flex shrink-0 gap-2">
								<button
									onclick={() => openDetail(record)}
									class="rounded-lg px-2.5 py-1.5"
									style="background:{surface2}; border:1px solid {borderColor}; color:{textSecondary}; font-size:12px;"
									>{m.doc_processor_dashboard_detail()}</button
								>
								<button
									onclick={() => doStop(record)}
									disabled={stoppingIds.has(record.id)}
									class="rounded-lg px-2.5 py-1.5"
									style="background:{surface2}; border:1px solid {borderColor}; color:{textSecondary}; font-size:12px;"
									>{stoppingIds.has(record.id)
										? m.doc_processor_dashboard_stopping()
										: m.doc_processor_dashboard_stop()}</button
								>
							</div>
						</div>
					{/each}
				</div>
			</div>
		{/if}
		{#if activePipelines.length > 0}
			<div class="mt-4">
				<SystemMonitorView {darkMode} sourceId="doc-processor" />
			</div>
		{/if}
	</section>

	<!-- ── Section divider ────────────────────────────────────── -->
	<div style="height:1px; background:{borderColor}; margin:0 24px;"></div>

	<!-- ════════════════════════════════════════════════════════
	     Section 1b — PDF Parsing Status
	══════════════════════════════════════════════════════════ -->
	<section class="p-6">
		<!-- Section header -->
		<div class="mb-4 flex items-start justify-between">
			<div>
				<h2 style="font-size:15px; font-weight:600; color:{textPrimary}; margin:0 0 3px;">
					{m.doc_processor_dashboard_pdf_parsing()}
				</h2>
				<p style="font-size:12px; color:{textMuted}; margin:0;">
					{m.doc_processor_dashboard_live_pdf_parse_status_throughput()}
				</p>
			</div>
			<button
				onclick={pollPdfParsing}
				class="flex items-center gap-1.5 rounded-lg px-3 py-1.5 transition-none"
				style="background:{surface2}; border:1px solid {borderColor}; color:{textSecondary}; font-size:12px; font-weight:500; cursor:pointer;"
				onmouseenter={(e) => {
					(e.currentTarget as HTMLElement).style.color = textPrimary;
					(e.currentTarget as HTMLElement).style.borderColor = accent + '60';
				}}
				onmouseleave={(e) => {
					(e.currentTarget as HTMLElement).style.color = textSecondary;
					(e.currentTarget as HTMLElement).style.borderColor = borderColor;
				}}
			>
				<RefreshCwIcon class="h-3 w-3" />
				{m.doc_processor_dashboard_refresh()}
			</button>
		</div>

		{#if pdfParsingError}
			<div
				class="mb-4 flex items-center gap-3 rounded-xl p-4"
				style="background:{colorErrorTint}; border:1px solid {colorError}30; color:{colorError}; font-size:13px;"
			>
				<AlertCircleIcon class="h-4 w-4 shrink-0" />
				{pdfParsingError}
			</div>
		{/if}

		<!-- Charts -->
		<div class="mb-5 rounded-xl p-4" style="background:{cardBg}; border:1px solid {borderColor};">
			<div
				style="font-size:11px; font-weight:600; color:{textMuted}; text-transform:uppercase; letter-spacing:0.08em; margin-bottom:12px;"
			>
				{m.doc_processor_dashboard_parse_state_distribution()}
			</div>
			<div class="flex flex-wrap items-center gap-8">
				<!-- Pie / donut chart -->
				<div class="flex items-center gap-5">
					<div class="relative shrink-0" style="width:120px; height:120px;">
						<svg viewBox="0 0 120 120" style="width:120px; height:120px; transform:rotate(-90deg);">
							<circle cx="60" cy="60" r="42" fill="none" stroke={surface2} stroke-width="18" />
							{#if pieTotal > 0}
								{#each pieSegments as seg (seg.key)}
									<circle
										cx="60"
										cy="60"
										r="42"
										fill="none"
										stroke={seg.color}
										stroke-width="18"
										stroke-dasharray="{seg.dash} {DONUT_C - seg.dash}"
										stroke-dashoffset={seg.offset}
									/>
								{/each}
							{/if}
						</svg>
						<div class="absolute inset-0 flex flex-col items-center justify-center">
							<span style="font-size:20px; font-weight:700; color:{textPrimary}; line-height:1;"
								>{pieTotal}</span
							>
							<span
								style="font-size:10px; color:{textMuted}; text-transform:uppercase; letter-spacing:0.06em;"
								>{m.doc_processor_dashboard_total()}</span
							>
						</div>
					</div>
					<div class="w-48 space-y-1.5">
						{#each pieData as d (d.key)}
							<div class="flex items-center justify-between gap-2">
								<div class="flex min-w-0 items-center gap-2">
									<span
										style="width:9px; height:9px; border-radius:2px; background:{d.color}; flex-shrink:0;"
									></span>
									<span style="font-size:12px; color:{textSecondary};" class="truncate"
										>{d.label}</span
									>
								</div>
								<div class="flex shrink-0 items-center gap-2">
									<span
										style="font-size:12px; font-weight:600; color:{textPrimary}; font-variant-numeric:tabular-nums;"
										>{d.value}</span
									>
									<span
										style="font-size:11px; color:{textMuted}; font-variant-numeric:tabular-nums; min-width:34px; text-align:right;"
									>
										{pieTotal > 0 ? Math.round((d.value / pieTotal) * 100) : 0}%
									</span>
								</div>
							</div>
						{/each}
					</div>
				</div>

				<!-- Throughput bars -->
				<div class="flex items-end gap-5" style="height:120px;">
					{#each barData as b (b.label)}
						<div class="flex h-full w-20 flex-col items-center justify-end gap-1.5">
							<span
								style="font-size:12px; font-weight:600; color:{textPrimary}; font-variant-numeric:tabular-nums;"
								>{b.value}</span
							>
							<div
								class="w-full rounded-t-md"
								style="height:{Math.max(
									2,
									(b.value / barMax) * 84
								)}px; max-width:48px; background:{b.color}; transition:height 0.3s ease;"
							></div>
							<span
								style="font-size:10px; color:{textMuted}; text-align:center; line-height:1.2; height:24px;"
								>{b.label}</span
							>
						</div>
					{/each}
				</div>
			</div>
		</div>

		<!-- Active PDF parsing list -->
		{#if pdfActiveParsing.length > 0}
			<div class="w-full">
				<div
					class="mb-2"
					style="font-size:11px; font-weight:600; color:{textMuted}; text-transform:uppercase; letter-spacing:0.08em;"
				>
					{m.doc_processor_dashboard_active_pdf_parsing()}
					<span style="color:{accent}; margin-left:4px;">({pdfStats.active})</span>
				</div>

				<div class="space-y-2">
					{#each pdfActiveParsing as record (record.id)}
						{@const pct = parseProgressPercent(record)}
						{@const progressText = parsingProgressText(record)}
						{@const parseEntry = findParseEntry(record)}
						<!-- Parses started before the parser listed only started phases stored pending placeholders. -->
						{@const phases = parseEntry?.phases?.filter((phase) => phase.status !== 'pending')}
						<div
							class="rounded-xl p-3.5"
							style="background:{cardBg}; border:1px solid {borderColor}; box-shadow:0 1px 3px rgba(0,0,0,0.20);"
						>
							<div class="flex flex-wrap items-center justify-between gap-3">
								<div class="flex min-w-0 items-center gap-2">
									<span
										style="font-family:monospace; font-size:10px; font-weight:600; color:{accent};
									       background:{accentTint}; border:1px solid {accent}30; border-radius:6px; padding:1px 6px; flex-shrink:0;"
										>#{record.id}</span
									>
									<span
										class="truncate"
										style="font-size:13px; font-weight:500; color:{textPrimary}; max-width:360px;"
										title={record.file_name ?? recordTitle(record)}
										>{record.file_name?.trim() || recordTitle(record)}</span
									>
									{#if parseEntry?.num_pages && parseEntry.num_pages > 0}
										<span style="color:{textSecondary}; font-size:11px; white-space:nowrap;"
											>{parseEntry.num_pages} {parseEntry.num_pages === 1 ? 'page' : 'pages'}</span
										>
									{/if}
								</div>
								<div class="flex shrink-0 items-center gap-2">
									<!-- Detail -->
									<button
										onclick={() => openDetail(record)}
										title={m.doc_processor_dashboard_view_status_details()}
										class="flex items-center gap-1 rounded-lg px-2.5 py-1.5"
										style="background:{surface2}; border:1px solid {borderColor}; color:{textMuted}; font-size:12px; cursor:pointer;"
										onmouseenter={(e) => {
											(e.currentTarget as HTMLElement).style.background = accentTint;
											(e.currentTarget as HTMLElement).style.color = accent;
										}}
										onmouseleave={(e) => {
											(e.currentTarget as HTMLElement).style.background = surface2;
											(e.currentTarget as HTMLElement).style.color = textMuted;
										}}
									>
										<FileTextIcon class="h-3 w-3" />
										{m.doc_processor_dashboard_detail()}
									</button>
									<!-- Restart -->
									<button
										onclick={() => openRestart(record)}
										title={m.doc_processor_dashboard_restart_parsing()}
										class="flex items-center gap-1 rounded-lg px-2.5 py-1.5"
										style="background:{accentTint}; border:1px solid {accent}30; color:{accent}; font-size:12px; font-weight:500; cursor:pointer;"
										onmouseenter={(e) => {
											(e.currentTarget as HTMLElement).style.background = accent + '25';
										}}
										onmouseleave={(e) => {
											(e.currentTarget as HTMLElement).style.background = accentTint;
										}}
									>
										<PlayIcon class="h-3 w-3" />
										{m.doc_processor_dashboard_restart()}
									</button>
									<!-- Abort -->
									<button
										onclick={() => doStop(record)}
										disabled={stoppingIds.has(record.id)}
										title={m.doc_processor_dashboard_abort_parsing()}
										class="flex items-center gap-1 rounded-lg px-2.5 py-1.5"
										style="background:{surface2}; border:1px solid {borderColor}; color:{textMuted}; font-size:12px; cursor:{stoppingIds.has(
											record.id
										)
											? 'not-allowed'
											: 'pointer'}; opacity:{stoppingIds.has(record.id) ? 0.5 : 1};"
										onmouseenter={(e) => {
											if (!stoppingIds.has(record.id)) {
												(e.currentTarget as HTMLElement).style.background = colorErrorTint;
												(e.currentTarget as HTMLElement).style.color = colorError;
											}
										}}
										onmouseleave={(e) => {
											(e.currentTarget as HTMLElement).style.background = surface2;
											(e.currentTarget as HTMLElement).style.color = textMuted;
										}}
									>
										<XCircleIcon class="h-3 w-3" />
										{stoppingIds.has(record.id)
											? m.doc_processor_dashboard_aborting()
											: m.doc_processor_dashboard_abort()}
									</button>
								</div>
							</div>

							{#if phases?.length}
								<div class="pdf-phase-grid mt-3">
									{#each phases as phase, index}
										{@const phaseColor =
											phase.status === 'complete'
												? colorSuccess
												: phase.status === 'active'
													? accent
													: textMuted}
										{#if phase.window && (index === 0 || phases[index - 1].window?.index !== phase.window.index)}
											<div style="grid-column:1 / -1; color:{textMuted}; font-size:12px; font-weight:600;">
												{m.doc_processor_dashboard_pdf_window({ index: phase.window.index, total: phase.window.total, start: phase.window.start_page, end: phase.window.end_page, pages: phase.window.total_pages })}
											</div>
										{/if}
										<div
											class="pdf-phase"
											style="background:{surface2}; border:1px solid {phase.status === 'active'
												? accent
												: borderColor};"
											aria-label={`${phase.name}: ${phase.progress}%${phase.status === 'complete' && phase.elapsed_seconds !== undefined ? m.doc_processor_dashboard_seconds({ elapsed_seconds: phase.elapsed_seconds.toFixed(2) }) : ''}`}
										>
											<div class="flex items-center justify-between gap-2">
												<span
													class="truncate"
													style="color:{phaseColor}; font-size:11px; font-weight:600;"
													title={phase.name}>{index + 1}. {phase.name}</span
												>
												<span
													style="color:{phaseColor}; font-size:11px; font-family:monospace; flex-shrink:0;"
													>{phase.progress}%</span
												>
											</div>
											<div
												class="mt-2 overflow-hidden rounded-full"
												style="height:5px; background:{borderColor};"
												role="progressbar"
												aria-label={phase.name}
												aria-valuenow={phase.progress}
												aria-valuemin="0"
												aria-valuemax="100"
											>
												<div
													class="h-full rounded-full"
													style="width:{phase.progress}%; background:{phaseColor}; transition:width 0.3s ease;"
												></div>
											</div>
											<div class="mt-1" style="color:{textMuted}; font-size:10px; min-height:14px;">
												{phase.status === 'complete' && phase.elapsed_seconds !== undefined
													? `${phase.elapsed_seconds.toFixed(2)} s`
													: phase.status === 'active'
														? m.doc_processor_dashboard_in_progress()
														: m.doc_processor_dashboard_waiting()}
											</div>
										</div>
									{/each}
								</div>
							{:else}
								<!-- Progress bar for parser backends without phase reporting -->
								<div class="mt-3 flex items-center gap-3">
									<div
										class="relative flex-1 overflow-hidden rounded-full"
										style="height:7px; background:{surface2};"
									>
										{#if pct !== null}
											<div
												class="h-full rounded-full"
												style="width:{pct}%; background:{accent}; transition:width 0.3s ease;"
											></div>
										{:else}
											<!-- Indeterminate stripe while parsing with no numeric progress -->
											<div
												class="absolute inset-y-0 rounded-full"
												style="width:35%; background:{accent}; animation:pdf-parse-indeterminate 1.4s ease-in-out infinite;"
											></div>
										{/if}
									</div>
									<span
										style="font-size:11px; color:{textSecondary}; font-family:monospace; min-width:48px; text-align:right;"
									>
										{pct !== null
											? `${Math.round(pct)}%`
											: progressText || m.doc_processor_dashboard_parsing()}
									</span>
								</div>
							{/if}
						</div>
					{/each}
				</div>
			</div>
			<div class="mt-4">
				<SystemMonitorView {darkMode} sourceId="pdf-parser" />
			</div>
		{/if}
	</section>

	<!-- ── Section divider ────────────────────────────────────── -->
	<div style="height:1px; background:{borderColor}; margin:0 24px;"></div>

	<!-- Search dialog -->
	<KbInputSearchDialog
		bind:open={searchDialogOpen}
		{darkMode}
		initialFilters={documentSearchFilters}
		onSelect={(records, filters) => {
			documentSearchFilters = filters;
			selectedRecords = records;
		}}
	/>

	<!-- ════════════════════════════════════════════════════════
	     Section 2 — Manual Launch
	══════════════════════════════════════════════════════════ -->
	<section class="p-6">
		<div class="mb-4 flex items-start justify-between gap-4">
			<div class="shrink-0">
				<h2 style="font-size:15px; font-weight:600; color:{textPrimary}; margin:0 0 3px;">
					{m.doc_processor_dashboard_manual_launch()}
				</h2>
				<p style="font-size:12px; color:{textMuted}; margin:0;">
					{m.doc_processor_dashboard_select_run_mode_and_click()}
				</p>
			</div>
			<div class="flex flex-col items-end gap-2">
				<!-- Run mode radio group + max records -->
				<div class="flex flex-wrap items-center gap-x-3 gap-y-1.5">
					{#each [{ value: 'unfinished', label: m.doc_processor_dashboard_run_unfinished_only() }, { value: 'failed', label: m.doc_processor_dashboard_run_failed_only() }, { value: 'unfinished_failed', label: m.doc_processor_dashboard_run_unfinished_failed() }, { value: 'force', label: m.doc_processor_dashboard_force_run() }] as const as opt (opt.value)}
						{@const isForceDisabled = opt.value === 'force' && selectedRecords.length === 0}
						<label
							class="flex items-center gap-1.5"
							style="cursor:{isForceDisabled
								? 'not-allowed'
								: 'pointer'}; font-size:12px; color:{runMode === opt.value
								? accent
								: textSecondary}; user-select:none; opacity:{isForceDisabled ? 0.4 : 1};"
						>
							<input
								type="radio"
								name="runMode"
								value={opt.value}
								checked={runMode === opt.value}
								disabled={isForceDisabled}
								onchange={() => {
									runMode = opt.value;
								}}
								style="accent-color:{accent}; cursor:{isForceDisabled ? 'not-allowed' : 'pointer'};"
							/>
							{opt.label}
						</label>
					{/each}
					<div class="flex items-center gap-1.5" style="margin-left:8px;">
						<span style="font-size:12px; color:{textSecondary}; white-space:nowrap;"
							>{m.doc_processor_dashboard_max()}</span
						>
						<input
							type="number"
							min="1"
							bind:value={maxRecords}
							readonly={selectedRecords.length > 0}
							class="rounded-md px-2 py-1"
							style="width:52px; font-size:12px; background:{surface2}; border:1px solid {borderColor}; color:{textPrimary}; text-align:center;{selectedRecords.length >
							0
								? ' opacity:0.7; cursor:default;'
								: ''}"
						/>
					</div>
				</div>
				<!-- Action buttons -->
				<div class="flex items-center gap-2">
					{#each [{ mode: 'unfinished', label: m.run_all_unfinished() }, { mode: 'failed', label: m.run_all_failed() }] as const as btn (btn.mode)}
						<button
							onclick={(e) => runAll(btn.mode, e)}
							disabled={runAllBusy !== null || launching}
							class="flex items-center gap-1.5 rounded-lg px-4 py-2"
							style="background:{surface2}; border:1px solid {borderColor}; color:{textSecondary}; font-size:13px; font-weight:600; cursor:{runAllBusy !== null || launching
								? 'not-allowed'
								: 'pointer'}; opacity:{runAllBusy !== null || launching ? '0.5' : '1'}; flex-shrink:0;"
						>
							<PlayIcon class="h-4 w-4" />
							{runAllBusy === btn.mode ? m.run_all_searching() : btn.label}
						</button>
					{/each}
					<button
						onclick={handleLaunchClick}
						disabled={!canLaunch}
						class="flex items-center gap-2 rounded-lg px-4 py-2"
						style="background:{accent}; color:white; font-size:13px; font-weight:600; border:none; cursor:{canLaunch
							? 'pointer'
							: 'not-allowed'}; opacity:{canLaunch ? '1' : '0.5'}; flex-shrink:0;"
						onmouseenter={(e) => {
							if (canLaunch) (e.currentTarget as HTMLElement).style.opacity = '0.88';
						}}
						onmouseleave={(e) => {
							(e.currentTarget as HTMLElement).style.opacity = canLaunch ? '1' : '0.5';
						}}
					>
						<PlayIcon class="h-4 w-4" />
						{m.doc_processor_dashboard_launch()}
					</button>
					<button
						onclick={() => {
							searchDialogOpen = true;
						}}
						class="flex items-center gap-1.5 rounded-lg px-4 py-2"
						style="background:{surface2}; border:1px solid {borderColor}; color:{textSecondary}; font-size:13px; font-weight:600; cursor:pointer; flex-shrink:0;"
						onmouseenter={(e) => {
							(e.currentTarget as HTMLElement).style.color = textPrimary;
							(e.currentTarget as HTMLElement).style.borderColor = accent + '60';
						}}
						onmouseleave={(e) => {
							(e.currentTarget as HTMLElement).style.color = textSecondary;
							(e.currentTarget as HTMLElement).style.borderColor = borderColor;
						}}
					>
						<SearchIcon class="h-4 w-4" />
						{m.doc_processor_dashboard_search()}
					</button>
				</div>
				{#if launchError}
					<div style="font-size:12px; color:{colorError}; text-align:right;">{launchError}</div>
				{/if}
			</div>
		</div>

		<!-- Launch request status -->
		{#if launchedRuns.length > 0}
			<div
				class="mb-4 rounded-xl p-3 select-text"
				style="background:{surface2}; border:1px solid {borderColor};"
			>
				<div class="mb-2 flex items-center justify-between gap-2">
					<span
						style="font-size:10px; font-weight:600; color:{textMuted}; text-transform:uppercase; letter-spacing:0.08em;"
					>
						{m.doc_processor_dashboard_launch_status_title()}
					</span>
					<div class="flex items-center gap-3">
						<button
							onclick={() => void pollLaunchedRuns(true)}
							disabled={pollingLaunchedRuns}
							style="font-size:11px; color:{textMuted}; background:none; border:none; cursor:pointer; padding:0; opacity:{pollingLaunchedRuns ? 0.5 : 1};"
						>
							{m.doc_processor_dashboard_launch_status_refresh()}
						</button>
						<button
							onclick={() => {
								launchedRuns = [];
							}}
							style="font-size:11px; color:{textMuted}; background:none; border:none; cursor:pointer; padding:0;"
						>
							{m.doc_processor_dashboard_launch_status_clear()}
						</button>
					</div>
				</div>
				<div class="flex flex-col gap-2">
					{#each launchedRuns as run (run.recordId)}
						{@const statusColor =
							run.status === 'success'
								? colorSuccess
								: run.status === 'failed'
									? colorError
									: run.status === 'running'
										? accent
										: colorWarning}
						{@const statusBg =
							run.status === 'success'
								? colorSuccessTint
								: run.status === 'failed'
									? colorErrorTint
									: run.status === 'running'
										? accentTint
										: colorWarningTint}
						{@const statusLabel =
							run.status === 'success'
								? m.doc_processor_dashboard_launch_status_succeeded()
								: run.status === 'failed'
									? m.doc_processor_dashboard_launch_status_failed()
									: run.status === 'running'
										? m.doc_processor_dashboard_launch_status_running()
										: m.doc_processor_dashboard_launch_status_queued()}
						<div
							class="rounded-lg px-3 py-2"
							style="background:{cardBg}; border:1px solid {run.status === 'failed' ? colorError + '55' : borderColor};"
						>
							<div class="flex flex-wrap items-center justify-between gap-2">
								<div class="flex min-w-0 items-center gap-2">
									<span style="font-family:monospace; color:{accent}; font-size:11px;">#{run.recordId}</span>
									<span class="truncate" style="font-size:12px; font-weight:500; color:{textPrimary};" title={run.title}>
										{run.title}
									</span>
								</div>
								<div class="flex flex-wrap items-center gap-1.5">
									{#each run.stages as st (st.id)}
										<span
											class="rounded px-1.5 py-0.5"
											style="font-size:10px; background:{stageStatusBg(st.status)}; color:{stageStatusColor(st.status)}; border:1px solid {borderColor};"
											title={st.error || ''}
										>
											{processorLabels[st.id] ?? st.label}{st.progress ? ` (${st.progress})` : ''}
										</span>
									{/each}
									<span
										class="inline-flex items-center gap-1 rounded-full px-2 py-0.5"
										style="font-size:11px; font-weight:600; background:{statusBg}; color:{statusColor};"
									>
										{#if run.status === 'success'}
											<CircleCheckIcon class="h-3 w-3" />
										{:else if run.status === 'failed'}
											<XCircleIcon class="h-3 w-3" />
										{:else if run.status === 'running'}
											<RefreshCwIcon class="h-3 w-3 animate-spin" />
										{:else}
											<ClockIcon class="h-3 w-3" />
										{/if}
										{statusLabel}
									</span>
								</div>
							</div>
							{#if run.status === 'failed' && run.error}
								<div
									class="mt-2 rounded px-2.5 py-1.5 select-text"
									style="background:{colorErrorTint}; color:{colorError}; font-size:11px; font-family:monospace; white-space:pre-wrap; word-break:break-word;"
								>
									{run.error}
								</div>
							{/if}
						</div>
					{/each}
				</div>
			</div>
		{/if}

		<!-- Selected records chip list -->
		{#if selectedRecords.length > 0}
			<div
				class="mb-4 rounded-xl p-3"
				style="background:{surface2}; border:1px solid {borderColor};"
			>
				<div class="mb-2 flex items-center justify-between">
					<span
						style="font-size:10px; font-weight:600; color:{textMuted}; text-transform:uppercase; letter-spacing:0.08em;"
					>
						{m.doc_processor_dashboard_record_selected({
							selectedRecordsCount: selectedRecords.length,
							plural: selectedRecords.length !== 1 ? 's' : ''
						})}
					</span>
					<button
						onclick={() => {
							selectedRecords = [];
						}}
						style="font-size:11px; color:{textMuted}; background:none; border:none; cursor:pointer; padding:0;"
						onmouseenter={(e) => {
							(e.currentTarget as HTMLElement).style.color = colorError;
						}}
						onmouseleave={(e) => {
							(e.currentTarget as HTMLElement).style.color = textMuted;
						}}>{m.doc_processor_dashboard_clear_all()}</button
					>
				</div>
				<div class="flex flex-wrap gap-1.5">
					{#each selectedRecords as rec (rec.id)}
						<span
							class="flex items-center gap-1.5 rounded-lg px-2.5 py-1"
							style="background:{cardBg}; border:1px solid {borderColor}; font-size:12px; color:{textPrimary};"
						>
							<span style="font-family:monospace; color:{accent}; font-size:11px;">#{rec.id}</span>
							<span class="max-w-32 truncate" title={recordTitle(rec)}>{recordTitle(rec)}</span>
							{#if rec.doc_origin === 'remote'}
								<span class="rounded border px-1 text-xs" style="border-color:{borderColor};">{m.doc_origin_remote()}</span>
							{/if}
							<button
								onclick={() => {
									selectedRecords = selectedRecords.filter((r) => r.id !== rec.id);
								}}
								style="background:none; border:none; cursor:pointer; color:{textMuted}; padding:0; line-height:1; font-size:14px; margin-left:2px;"
								onmouseenter={(e) => {
									(e.currentTarget as HTMLElement).style.color = colorError;
								}}
								onmouseleave={(e) => {
									(e.currentTarget as HTMLElement).style.color = textMuted;
								}}
								title={m.doc_processor_dashboard_remove()}>×</button
							>
						</span>
					{/each}
				</div>
			</div>
		{/if}

		<!-- Processor selection + launch (shown once records are selected) -->
		{#if selectedRecords.length > 0}
			<div class="rounded-xl p-4" style="background:{cardBg}; border:1px solid {borderColor};">
				<div class="mb-3 flex items-center justify-between gap-4">
					<div
						style="font-size:12px; color:{textMuted}; text-transform:uppercase; letter-spacing:0.08em; font-weight:600;"
					>
						{m.doc_processor_dashboard_processors_to_run()}
					</div>
					{#if Object.keys(processorPackages).length > 0}
						<label class="flex items-center gap-2" style="font-size:12px; color:{textSecondary};">
							<span style="white-space:nowrap;"
								>{m.doc_processor_dashboard_select_processors()}</span
							>
							<select
								bind:value={selectedProcessorPackage}
								onchange={() => {
									processors = processorSelectionForPackage(
										selectedProcessorPackage,
										processorPackages,
										selectableProcessorIds
									);
								}}
								class="rounded-lg px-3 py-2"
								style="background:{surface2}; border:1px solid {borderColor}; color:{textPrimary}; font-size:12px; min-width:140px;"
							>
								{#each Object.keys(processorPackages) as packageName}
									<option value={packageName}>{packageName}</option>
								{/each}
							</select>
						</label>
					{/if}
				</div>

				<div class="mb-4 space-y-1.5">
					<!-- Optional pre-processor: Parse File -->
					<label
						class="flex cursor-pointer items-center gap-2.5 rounded-lg px-3 py-2"
						style="background:{parseFileChecked
							? accentTint
							: surface2}; border:1px solid {parseFileChecked ? accent + '40' : borderColor};"
						onmouseenter={(e) => {
							if (!parseFileChecked) (e.currentTarget as HTMLElement).style.background = surface3;
						}}
						onmouseleave={(e) => {
							(e.currentTarget as HTMLElement).style.background = parseFileChecked
								? accentTint
								: surface2;
						}}
					>
						<input type="checkbox" bind:checked={parseFileChecked} class="sr-only" />
						{#if parseFileChecked}
							<CheckSquareIcon class="h-4 w-4 shrink-0" style="color:{accent};" />
						{:else}
							<SquareIcon class="h-4 w-4 shrink-0" style="color:{textMuted};" />
						{/if}
						<span
							style="font-size:13px; color:{parseFileChecked
								? textPrimary
								: textSecondary}; font-family:monospace;"
							>{m.doc_processor_dashboard_parse_file_2()}</span
						>
						<span style="font-size:12px; color:{textMuted}; margin-left:6px;"
							>{m.doc_processor_dashboard_parse_file()}</span
						>
					</label>

					<!-- Optional pre-processor: Convert Parse Result -->
					<label
						class="flex cursor-pointer items-center gap-2.5 rounded-lg px-3 py-2"
						style="background:{convertChecked
							? accentTint
							: surface2}; border:1px solid {convertChecked ? accent + '40' : borderColor};"
						onmouseenter={(e) => {
							if (!convertChecked) (e.currentTarget as HTMLElement).style.background = surface3;
						}}
						onmouseleave={(e) => {
							(e.currentTarget as HTMLElement).style.background = convertChecked
								? accentTint
								: surface2;
						}}
					>
						<input type="checkbox" bind:checked={convertChecked} class="sr-only" />
						{#if convertChecked}
							<CheckSquareIcon class="h-4 w-4 shrink-0" style="color:{accent};" />
						{:else}
							<SquareIcon class="h-4 w-4 shrink-0" style="color:{textMuted};" />
						{/if}
						<span
							style="font-size:13px; color:{convertChecked
								? textPrimary
								: textSecondary}; font-family:monospace;"
							>{m.doc_processor_dashboard_convert_parse_result_2()}</span
						>
						<span style="font-size:12px; color:{textMuted}; margin-left:6px;"
							>{m.doc_processor_dashboard_convert_parse_result()}</span
						>
					</label>

					<!-- Mandatory (always-on) processors -->
					{#each MANDATORY_DISPLAY_STAGES as proc}
						<label
							class="flex cursor-not-allowed items-center gap-2.5 rounded-lg px-3 py-2"
							style="background:{surface2}; border:1px solid {borderColor}; opacity:0.6;"
						>
							<CheckSquareIcon class="h-4 w-4 shrink-0" style="color:{colorSuccess};" />
							<span style="font-size:13px; color:{textSecondary}; font-family:monospace;"
								>{processorLabels[proc.id] ?? proc.label}</span
							>
							<span style="font-size:12px; color:{textMuted}; margin-left:6px;">{proc.id}</span>
							<span
								style="font-size:10px; color:{textMuted}; margin-left:auto; font-family:monospace;"
								>{m.doc_processor_dashboard_mandatory()}</span
							>
						</label>
					{/each}

					<!-- Configurable processors -->
					{#each CONFIGURABLE_PROCESSORS as proc}
						<label
							class="flex cursor-pointer items-center gap-2.5 rounded-lg px-3 py-2"
							style="background:{processors[proc.id]
								? accentTint
								: surface2}; border:1px solid {processors[proc.id] ? accent + '40' : borderColor};"
							onmouseenter={(e) => {
								if (!processors[proc.id])
									(e.currentTarget as HTMLElement).style.background = surface3;
							}}
							onmouseleave={(e) => {
								(e.currentTarget as HTMLElement).style.background = processors[proc.id]
									? accentTint
									: surface2;
							}}
						>
							<input type="checkbox" bind:checked={processors[proc.id]} class="sr-only" />
							{#if processors[proc.id]}
								<CheckSquareIcon class="h-4 w-4 shrink-0" style="color:{accent};" />
							{:else}
								<SquareIcon class="h-4 w-4 shrink-0" style="color:{textMuted};" />
							{/if}
							<span
								style="font-size:13px; color:{processors[proc.id]
									? textPrimary
									: textSecondary}; font-family:monospace;">{processorLabels[proc.id] ?? proc.label}</span
							>
							<span style="font-size:12px; color:{textMuted}; margin-left:6px;">{proc.id}</span>
						</label>
					{/each}
				</div>

				<!-- Toggle all + action buttons -->
				<div class="flex items-center gap-2">
					<button
						onclick={toggleAll}
						class="rounded-lg px-3 py-1.5"
						style="background:{surface2}; border:1px solid {borderColor}; color:{textSecondary}; font-size:12px; cursor:pointer;"
						onmouseenter={(e) => {
							(e.currentTarget as HTMLElement).style.color = textPrimary;
						}}
						onmouseleave={(e) => {
							(e.currentTarget as HTMLElement).style.color = textSecondary;
						}}
					>
						{allProcessorsSelected()
							? m.doc_processor_dashboard_deselect_all()
							: m.doc_processor_dashboard_select_all()}
					</button>
					<button
						onclick={selectFailedProcessors}
						class="rounded-lg px-3 py-1.5"
						style="background:{colorErrorTint}; border:1px solid {colorError}30; color:{colorError}; font-size:12px; cursor:pointer;"
						onmouseenter={(e) => {
							(e.currentTarget as HTMLElement).style.borderColor = colorError + '60';
						}}
						onmouseleave={(e) => {
							(e.currentTarget as HTMLElement).style.borderColor = colorError + '30';
						}}
					>
						{m.doc_processor_dashboard_select_failed()}
					</button>
					<button
						onclick={selectIncompletedProcessors}
						class="rounded-lg px-3 py-1.5"
						style="background:{accentTint}; border:1px solid {accent}30; color:{accent}; font-size:12px; cursor:pointer;"
						onmouseenter={(e) => {
							(e.currentTarget as HTMLElement).style.borderColor = accent + '60';
						}}
						onmouseleave={(e) => {
							(e.currentTarget as HTMLElement).style.borderColor = accent + '30';
						}}
					>
						{m.doc_processor_dashboard_select_incompleted()}
					</button>
				</div>
			</div>
		{/if}
	</section>

	<!-- ── Section divider ────────────────────────────────────── -->
	<div style="height:1px; background:{borderColor}; margin:0 24px;"></div>

	<!-- ════════════════════════════════════════════════════════
	     Section 3 — Failed Pipelines
	══════════════════════════════════════════════════════════ -->
	<section class="p-6">
		<!-- Collapsible header -->
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<div
			class="flex cursor-pointer items-center justify-between"
			onclick={toggleFailedExpanded}
			onkeydown={(e) => {
				if (e.key === 'Enter' || e.key === ' ') {
					e.preventDefault();
					toggleFailedExpanded();
				}
			}}
			role="button"
			tabindex="0"
			style="user-select:none;"
		>
			<div class="flex items-center gap-2">
				{#if failedExpanded}
					<ChevronDownIcon class="h-4 w-4 shrink-0" style="color:{textMuted};" />
				{:else}
					<ChevronRightIcon class="h-4 w-4 shrink-0" style="color:{textMuted};" />
				{/if}
				<div>
					<h2 style="font-size:15px; font-weight:600; color:{textPrimary}; margin:0 0 2px;">
						{m.doc_processor_dashboard_failed_pipelines()}
						{#if failedLoaded}
							<span style="font-size:12px; font-weight:400; color:{colorError}; margin-left:6px;"
								>({failedTotal})</span
							>
						{/if}
					</h2>
					<p style="font-size:12px; color:{textMuted}; margin:0;">
						{m.doc_processor_dashboard_records_with_at_least_one()}
					</p>
				</div>
			</div>
			{#if failedExpanded}
				<!-- svelte-ignore a11y_no_static_element_interactions -->
				<button
					onclick={(e) => {
						e.stopPropagation();
						failedPage = 1;
						void loadFailedPipelines();
					}}
					class="flex items-center gap-1.5 rounded-lg px-3 py-1.5"
					style="background:{surface2}; border:1px solid {borderColor}; color:{textSecondary}; font-size:12px; font-weight:500; cursor:pointer;"
					onmouseenter={(e) => {
						(e.currentTarget as HTMLElement).style.color = textPrimary;
						(e.currentTarget as HTMLElement).style.borderColor = accent + '60';
					}}
					onmouseleave={(e) => {
						(e.currentTarget as HTMLElement).style.color = textSecondary;
						(e.currentTarget as HTMLElement).style.borderColor = borderColor;
					}}
				>
					<RefreshCwIcon class="h-3 w-3" />
					{m.doc_processor_dashboard_refresh()}
				</button>
			{/if}
		</div>

		{#if failedExpanded}
			<div class="mt-4">
				<!-- Loading -->
				{#if failedLoading && !failedLoaded}
					<div class="space-y-2">
						{#each Array(4) as _, i}
							<div
								class="rounded-lg"
								style="height:44px; background:{surface2}; border:1px solid {borderColor}; opacity:{1 -
									i * 0.2};"
							></div>
						{/each}
					</div>

					<!-- Error -->
				{:else if failedError}
					<div
						class="flex items-center gap-3 rounded-xl p-4"
						style="background:{colorErrorTint}; border:1px solid {colorError}30; color:{colorError}; font-size:13px;"
					>
						<AlertCircleIcon class="h-4 w-4 shrink-0" />
						{failedError}
					</div>

					<!-- Empty -->
				{:else if failedRecords.length === 0}
					<div
						class="flex flex-col items-center rounded-xl py-10"
						style="background:{surface2}; border:1px solid {borderColor};"
					>
						<CircleCheckIcon class="mb-3 h-8 w-8" style="color:{colorSuccess}; opacity:0.5;" />
						<p style="font-size:14px; font-weight:500; color:{textSecondary}; margin:0 0 4px;">
							{m.doc_processor_dashboard_no_failed_pipelines()}
						</p>
						<p style="font-size:12px; color:{textMuted}; margin:0;">
							{m.doc_processor_dashboard_all_processed_records_completed_without()}
						</p>
					</div>

					<!-- Table -->
				{:else}
					<div class="overflow-hidden rounded-xl" style="border:1px solid {borderColor};">
						<table style="width:100%; border-collapse:collapse; font-size:13px;">
							<thead>
								<tr style="background:{surface2}; border-bottom:1px solid {borderColor};">
									{#each ['ID', m.doc_processor_dashboard_title(), m.doc_processor_dashboard_failed_steps(), m.doc_processor_dashboard_created(), ''] as col}
										<th
											class="px-3 py-2 text-left"
											style="font-size:10px; font-weight:600; color:{textMuted}; text-transform:uppercase; letter-spacing:0.08em; white-space:nowrap;"
											>{col}</th
										>
									{/each}
								</tr>
							</thead>
							<tbody>
								{#each failedRecords as rec (rec.id)}
									{@const failedSteps = getFailedSteps(rec)}
									{@const triageOnly = isMappingTriageOnly(failedSteps)}
									<tr style="border-bottom:1px solid {borderColor}; background:transparent;">
										<td
											class="px-3 py-2.5"
											style="font-family:monospace; color:{accent}; font-size:12px; white-space:nowrap;"
											>{rec.id}</td
										>
										<td class="max-w-xs px-3 py-2.5" style="color:{textPrimary};">
											<span class="block truncate" title={recordTitle(rec)}>{recordTitle(rec)}</span
											>
										</td>
										<td class="px-3 py-2.5">
											<div class="flex flex-wrap gap-1">
												{#each failedSteps as step}
													<span
														title={step.isMappingTriage
															? m.doc_processor_dashboard_routine_vocabulary_triage_backlog_not()
															: undefined}
														style="font-family:monospace; font-size:10px; padding:1px 6px; border-radius:999px; white-space:nowrap;
														       {step.isMappingTriage
															? `background:${colorWarningTint}; color:${colorWarning}; border:1px solid ${colorWarning}30;`
															: `background:${colorErrorTint}; color:${colorError}; border:1px solid ${colorError}30;`}"
														>{step.operation}{step.isMappingTriage
															? m.doc_processor_dashboard_mapping_triage()
															: ''}</span
													>
												{/each}
											</div>
										</td>
										<td
											class="px-3 py-2.5"
											style="color:{textMuted}; font-family:monospace; font-size:11px; white-space:nowrap;"
											>{formatTime(rec.create_time)}</td
										>
										<td class="px-3 py-2.5 text-right">
											{#if triageOnly}
												<span
													style="font-size:11px; color:{textMuted}; white-space:nowrap;"
													title={m.doc_processor_dashboard_restart_will_reproduce_this_identically()}
													>{m.doc_processor_dashboard_needs_mapping_triage_not_restart()}</span
												>
											{:else}
												<button
													onclick={() => openRestart(rec)}
													class="flex items-center gap-1 rounded-lg px-2.5 py-1.5"
													style="background:{accentTint}; border:1px solid {accent}30; color:{accent}; font-size:11px; font-weight:500; cursor:pointer; white-space:nowrap;"
													onmouseenter={(e) => {
														(e.currentTarget as HTMLElement).style.background = accent + '25';
													}}
													onmouseleave={(e) => {
														(e.currentTarget as HTMLElement).style.background = accentTint;
													}}
												>
													<PlayIcon class="h-3 w-3" />
													{m.doc_processor_dashboard_restart()}
												</button>
											{/if}
										</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>

					<!-- Pagination -->
					{#if failedTotalPages > 1}
						<div class="mt-3 flex items-center justify-between">
							<span style="font-size:12px; color:{textMuted};">
								{m.doc_processor_dashboard_of({
									value: (failedPage - 1) * FAILED_PAGE_SIZE + 1,
									value2: Math.min(failedPage * FAILED_PAGE_SIZE, failedTotal),
									failedTotal
								})}
							</span>
							<div class="flex items-center gap-1.5">
								<button
									onclick={() => failedGoToPage(failedPage - 1)}
									disabled={failedPage <= 1}
									class="rounded-lg px-3 py-1.5"
									style="background:{surface2}; border:1px solid {borderColor}; color:{failedPage <=
									1
										? textMuted
										: textSecondary}; font-size:12px; cursor:{failedPage <= 1
										? 'not-allowed'
										: 'pointer'}; opacity:{failedPage <= 1 ? '0.45' : '1'};"
									onmouseenter={(e) => {
										if (failedPage > 1) (e.currentTarget as HTMLElement).style.color = textPrimary;
									}}
									onmouseleave={(e) => {
										(e.currentTarget as HTMLElement).style.color =
											failedPage <= 1 ? textMuted : textSecondary;
									}}>{m.doc_processor_dashboard_prev()}</button
								>
								<span
									style="font-size:12px; color:{textSecondary}; font-family:monospace; padding:0 6px;"
								>
									{failedPage} / {failedTotalPages}
								</span>
								<button
									onclick={() => failedGoToPage(failedPage + 1)}
									disabled={failedPage >= failedTotalPages}
									class="rounded-lg px-3 py-1.5"
									style="background:{surface2}; border:1px solid {borderColor}; color:{failedPage >=
									failedTotalPages
										? textMuted
										: textSecondary}; font-size:12px; cursor:{failedPage >= failedTotalPages
										? 'not-allowed'
										: 'pointer'}; opacity:{failedPage >= failedTotalPages ? '0.45' : '1'};"
									onmouseenter={(e) => {
										if (failedPage < failedTotalPages)
											(e.currentTarget as HTMLElement).style.color = textPrimary;
									}}
									onmouseleave={(e) => {
										(e.currentTarget as HTMLElement).style.color =
											failedPage >= failedTotalPages ? textMuted : textSecondary;
									}}>{m.doc_processor_dashboard_next()}</button
								>
							</div>
						</div>
					{/if}
				{/if}
			</div>
		{/if}
	</section>
</div>

<!-- ════════════════════════════════════════════════════════════
     Confirm Launch Dialog
══════════════════════════════════════════════════════════════ -->
{#if showConfirm && confirmRecords.length > 0}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div
		class="fixed inset-0 z-40 flex items-center justify-center"
		style="background:rgba(0,0,0,0.6); backdrop-filter:blur(4px);"
		onmousedown={(e) => {
			if (e.target === e.currentTarget) {
				showConfirm = false;
				launchError = '';
			}
		}}
	>
		<div
			class="mx-4 w-full max-w-md rounded-2xl p-6"
			style="background:{cardBg}; border:1px solid {borderColor}; box-shadow:0 24px 64px rgba(0,0,0,0.4);"
		>
			<h3 style="font-size:16px; font-weight:600; color:{textPrimary}; margin:0 0 8px;">
				{m.doc_processor_dashboard_confirm_launch()}
			</h3>
			<p style="font-size:13px; color:{textSecondary}; margin:0 0 12px; line-height:1.5;">
				{m.doc_processor_dashboard_launch_processing_for_record({
					selectedRecordsCount: confirmRecords.length,
					plural: confirmRecords.length !== 1 ? 's' : ''
				})}
			</p>
			<div class="mb-4 flex flex-col gap-1.5">
				{#each confirmRecords as rec (rec.id)}
					<div class="flex flex-wrap items-center gap-1.5">
						<span
							style="font-family:monospace; font-size:11px; padding:2px 8px; border-radius:999px;
							       background:{accentTint}; color:{accent}; border:1px solid {accent}30;"
							title={recordTitle(rec)}>#{rec.id}</span
						>
						{#if runMode !== 'force'}
							<span style="font-size:12px; color:{textSecondary};">
								{fullRerun
									? [
											...(parseFileChecked ? [m.doc_processor_dashboard_parse_file_2()] : []),
											...(convertChecked ? [m.doc_processor_dashboard_convert_parse_result_2()] : []),
											...(runMode === 'force' ? selectableProcessorIds.filter((p) => activeSelection[p]) : effectiveProcessorIds(rec))
												.map((p) => processorLabels[p] ?? p)
										].join(', ')
									: stepsToRun(rec, runMode)
											.map((st) => processorLabels[st.id] ?? st.id)
											.join(', ')}
							</span>
						{/if}
						{#if activeLaunchSteps(rec).length > 0}
							<span style="font-size:12px; color:{colorError};">{activeLabel(rec)}</span>
						{/if}
					</div>
				{/each}
			</div>
			{#if confirmRecords.slice(0, maxRecords).some((rec) => activeLaunchSteps(rec).length > 0)}
				<p style="font-size:12px; color:{colorError}; margin:0 0 12px;">{activeWarning()}</p>
			{/if}
			{#if runMode !== 'force'}
				<p style="font-size:11px; color:{textMuted}; margin:0 0 12px;">
					{m.doc_processor_dashboard_steps_to_run_note()}
				</p>
			{:else}
				<p style="font-size:11px; color:{textMuted}; margin:0 0 12px;">
					{m.doc_processor_dashboard_force_clear_notice()}
				</p>
			{/if}

			<!-- Processors summary -->
			<div
				class="mb-4 rounded-lg px-3 py-2.5"
				style="background:{surface2}; border:1px solid {borderColor}; font-size:12px; color:{textSecondary};"
			>
				<div
					style="font-size:10px; color:{textMuted}; text-transform:uppercase; letter-spacing:0.08em; font-weight:600; margin-bottom:6px;"
				>
					{m.doc_processor_dashboard_processors()}
				</div>
				<div class="flex flex-wrap gap-1.5">
					{#if parseFileChecked}
						<span
							style="font-family:monospace; background:{accentTint}; border:1px solid {accent}30; padding:1px 8px; border-radius:999px; font-size:11px; color:{accent};"
							>{m.doc_processor_dashboard_parse_file_2()}</span
						>
					{/if}
					{#if convertChecked}
						<span
							style="font-family:monospace; background:{accentTint}; border:1px solid {accent}30; padding:1px 8px; border-radius:999px; font-size:11px; color:{accent};"
							>{m.doc_processor_dashboard_convert_parse_result_2()}</span
						>
					{/if}
					{#each MANDATORY_DISPLAY_STAGES.filter((stage) => summaryStepIds.has(stage.id)) as stage}
						<span
							style="font-family:monospace; background:{surface3}; border:1px solid {borderColor}; padding:1px 8px; border-radius:999px; font-size:11px; color:{colorSuccess};"
							>{processorLabels[stage.id] ?? stage.label}</span
						>
					{/each}
					{#each selectableProcessorIds.filter((p) => summaryStepIds.has(p)) as p}
						<span
							style="font-family:monospace; background:{accentTint}; border:1px solid {accent}30; padding:1px 8px; border-radius:999px; font-size:11px; color:{accent};"
							>{processorLabels[p] ?? p}</span
						>
					{/each}
				</div>
				{#if parseFileChecked}
					<div style="margin-top:6px; font-size:11px; color:{textMuted};">
						{m.doc_processor_dashboard_triggers_parse_convert_all_doc()}
					</div>
				{:else if convertChecked}
					<div style="margin-top:6px; font-size:11px; color:{textMuted};">
						{m.doc_processor_dashboard_triggers_convert_all_doc_processors()}
					</div>
				{/if}
			</div>

			{#if fullRerun}
				<div
					class="mb-4 rounded-lg px-3 py-2.5"
					style="background:{surface2}; border:1px solid {colorError}60; font-size:12px; color:{textSecondary};"
				>
					<p style="margin:0 0 8px; line-height:1.5;">{m.doc_processor_dashboard_full_rerun_warning()}</p>
					<label class="flex items-center gap-2" style="cursor:pointer; color:{textPrimary};">
						<input type="checkbox" bind:checked={fullRerunConfirmed} style="accent-color:{accent};" />
						{m.doc_processor_dashboard_full_rerun_confirm()}
					</label>
				</div>
			{/if}

			{#if launchError}
				<div style="font-size:12px; color:{colorError}; margin-bottom:12px;">{launchError}</div>
			{/if}

			<div class="flex justify-end gap-2">
				<button
					onclick={() => {
						showConfirm = false;
						launchError = '';
					}}
					class="rounded-lg px-4 py-2"
					style="background:{surface2}; border:1px solid {borderColor}; color:{textSecondary}; font-size:13px; cursor:pointer;"
					onmouseenter={(e) => {
						(e.currentTarget as HTMLElement).style.color = textPrimary;
					}}
					onmouseleave={(e) => {
						(e.currentTarget as HTMLElement).style.color = textSecondary;
					}}>{m.doc_processor_dashboard_cancel()}</button
				>
				<button
					onclick={confirmLaunch}
					disabled={launching || (fullRerun && !fullRerunConfirmed)}
					class="flex items-center gap-2 rounded-lg px-4 py-2"
					style="background:{accent}; color:white; font-size:13px; font-weight:600; border:none; cursor:{launching ||
					(fullRerun && !fullRerunConfirmed)
						? 'not-allowed'
						: 'pointer'}; opacity:{launching || (fullRerun && !fullRerunConfirmed) ? '0.5' : '1'};"
					onmouseenter={(e) => {
						if (!launching) (e.currentTarget as HTMLElement).style.opacity = '0.88';
					}}
					onmouseleave={(e) => {
						(e.currentTarget as HTMLElement).style.opacity = launching || (fullRerun && !fullRerunConfirmed) ? '0.5' : '1';
					}}
				>
					<PlayIcon class="h-4 w-4" />
					{launching
						? m.doc_processor_dashboard_launching()
						: m.doc_processor_dashboard_confirm_launch_2()}
				</button>
			</div>
		</div>
	</div>
{/if}

<!-- ════════════════════════════════════════════════════════════
     No Eligible Records Dialog
══════════════════════════════════════════════════════════════ -->
{#if noEligibleDialog}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div
		class="fixed inset-0 z-40 flex items-center justify-center"
		style="background:rgba(0,0,0,0.6); backdrop-filter:blur(4px);"
		onmousedown={(e) => {
			if (e.target === e.currentTarget) noEligibleDialog = null;
		}}
	>
		<div
			class="mx-4 w-full max-w-sm rounded-2xl p-6"
			style="background:{cardBg}; border:1px solid {borderColor}; box-shadow:0 24px 64px rgba(0,0,0,0.4);"
		>
			<div class="mb-3 flex items-center gap-2">
				<XCircleIcon class="h-5 w-5 shrink-0" style="color:{colorError};" />
				<h3 style="font-size:16px; font-weight:600; color:{textPrimary}; margin:0;">
					{m.doc_processor_dashboard_nothing_to_launch()}
				</h3>
			</div>
			<p style="font-size:13px; color:{textSecondary}; margin:0 0 20px; line-height:1.6;">
				{m.doc_processor_dashboard_no_2({
						value:
							noEligibleDialog.recordCount === 1
								? m.doc_processor_dashboard_the_selected_record_has()
								: m.doc_processor_dashboard_all_selected_records_have({
										recordCount: noEligibleDialog.recordCount
									})
					})} <strong style="color:{textPrimary};">{noEligibleDialog.modeLabel}</strong>
					{m.doc_processor_dashboard_processors_switch_to()}
					<em>{m.doc_processor_dashboard_force_run()}</em>
					{m.doc_processor_dashboard_to_re_run_regardless_of()}
			</p>
			<div class="flex justify-end">
				<button
					onclick={() => {
						noEligibleDialog = null;
					}}
					class="rounded-lg px-5 py-2"
					style="background:{accent}; color:white; font-size:13px; font-weight:600; border:none; cursor:pointer;"
					onmouseenter={(e) => {
						(e.currentTarget as HTMLElement).style.opacity = '0.88';
					}}
					onmouseleave={(e) => {
						(e.currentTarget as HTMLElement).style.opacity = '1';
					}}>{m.doc_processor_dashboard_ok()}</button
				>
			</div>
		</div>
	</div>
{/if}

<!-- ════════════════════════════════════════════════════════════
     Restart Dialog
══════════════════════════════════════════════════════════════ -->
<RemoteDocumentConfirmation bind:this={remoteConfirmation} {darkMode} />
<RunAllDialog bind:this={runAllDialog} {darkMode} />

{#if showRestartDialog && restartTarget}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div
		class="fixed inset-0 z-40 flex items-center justify-center"
		style="background:rgba(0,0,0,0.6); backdrop-filter:blur(4px);"
		onmousedown={(e) => {
			if (e.target === e.currentTarget) {
				showRestartDialog = false;
				restartError = '';
			}
		}}
	>
		<div
			class="mx-4 w-full max-w-md rounded-2xl p-6"
			style="background:{cardBg}; border:1px solid {borderColor}; box-shadow:0 24px 64px rgba(0,0,0,0.4);"
		>
			<h3 style="font-size:16px; font-weight:600; color:{textPrimary}; margin:0 0 4px;">
				{m.doc_processor_dashboard_restart_pipeline()}
			</h3>
			<p style="font-size:13px; color:{textSecondary}; margin:0 0 16px;">
				{m.doc_processor_dashboard_record()}
				<span style="color:{accent}; font-family:monospace; font-weight:600;"
					>#{restartTarget.id}</span
				>
				{m.doc_processor_dashboard_select_processors_to_re_run()}
			</p>

			<div class="mb-4 space-y-1.5">
				<!-- Optional pre-processor: Parse File -->
				{#if restartTarget.doc_origin === 'remote'}
					<p style="font-size:13px; color:{textSecondary};">{m.doc_origin_imported_line_file()}</p>
				{/if}
				<label
					class="flex cursor-pointer items-center gap-2.5 rounded-lg px-3 py-2"
					style="background:{restartParseFile
						? accentTint
						: surface2}; border:1px solid {restartParseFile ? accent + '40' : borderColor};"
					onmouseenter={(e) => {
						if (!restartParseFile) (e.currentTarget as HTMLElement).style.background = surface3;
					}}
					onmouseleave={(e) => {
						(e.currentTarget as HTMLElement).style.background = restartParseFile
							? accentTint
							: surface2;
					}}
				>
					<input type="checkbox" bind:checked={restartParseFile} disabled={restartTarget.doc_origin === 'remote'} class="sr-only" />
					{#if restartParseFile}
						<CheckSquareIcon class="h-4 w-4 shrink-0" style="color:{accent};" />
					{:else}
						<SquareIcon class="h-4 w-4 shrink-0" style="color:{textMuted};" />
					{/if}
					<span
						style="font-size:13px; color:{restartParseFile
							? textPrimary
							: textSecondary}; font-family:monospace;"
						>{m.doc_processor_dashboard_parse_file_2()}</span
					>
					<span style="font-size:12px; color:{textMuted}; margin-left:6px;"
						>{m.doc_processor_dashboard_parse_file()}</span
					>
				</label>

				<!-- Optional pre-processor: Convert Parse Result -->
				<label
					class="flex cursor-pointer items-center gap-2.5 rounded-lg px-3 py-2"
					style="background:{restartConvert
						? accentTint
						: surface2}; border:1px solid {restartConvert ? accent + '40' : borderColor};"
					onmouseenter={(e) => {
						if (!restartConvert) (e.currentTarget as HTMLElement).style.background = surface3;
					}}
					onmouseleave={(e) => {
						(e.currentTarget as HTMLElement).style.background = restartConvert
							? accentTint
							: surface2;
					}}
				>
					<input type="checkbox" bind:checked={restartConvert} disabled={restartTarget.doc_origin === 'remote'} class="sr-only" />
					{#if restartConvert}
						<CheckSquareIcon class="h-4 w-4 shrink-0" style="color:{accent};" />
					{:else}
						<SquareIcon class="h-4 w-4 shrink-0" style="color:{textMuted};" />
					{/if}
					<span
						style="font-size:13px; color:{restartConvert
							? textPrimary
							: textSecondary}; font-family:monospace;"
						>{m.doc_processor_dashboard_convert_parse_result_2()}</span
					>
					<span style="font-size:12px; color:{textMuted}; margin-left:6px;"
						>{m.doc_processor_dashboard_convert_parse_result()}</span
					>
				</label>

				<!-- Mandatory (always-on) processors -->
				{#each MANDATORY_DISPLAY_STAGES as proc}
					<label
						class="flex cursor-not-allowed items-center gap-2.5 rounded-lg px-3 py-2"
						style="background:{surface2}; border:1px solid {borderColor}; opacity:0.6;"
					>
						<CheckSquareIcon class="h-4 w-4 shrink-0" style="color:{colorSuccess};" />
						<span style="font-size:13px; color:{textSecondary}; font-family:monospace;"
							>{processorLabels[proc.id] ?? proc.label}</span
						>
						<span style="font-size:12px; color:{textMuted}; margin-left:6px;">{proc.id}</span>
						<span
							style="font-size:10px; color:{textMuted}; margin-left:auto; font-family:monospace;"
							>{m.doc_processor_dashboard_mandatory()}</span
						>
					</label>
				{/each}

				<!-- Configurable processors -->
				{#each CONFIGURABLE_PROCESSORS as proc}
					<label
						class="flex cursor-pointer items-center gap-2.5 rounded-lg px-3 py-2"
						style="background:{restartProcessors[proc.id]
							? accentTint
							: surface2}; border:1px solid {restartProcessors[proc.id]
							? accent + '40'
							: borderColor};"
						onmouseenter={(e) => {
							if (!restartProcessors[proc.id])
								(e.currentTarget as HTMLElement).style.background = surface3;
						}}
						onmouseleave={(e) => {
							(e.currentTarget as HTMLElement).style.background = restartProcessors[proc.id]
								? accentTint
								: surface2;
						}}
					>
						<input type="checkbox" bind:checked={restartProcessors[proc.id]} class="sr-only" />
						{#if restartProcessors[proc.id]}
							<CheckSquareIcon class="h-4 w-4 shrink-0" style="color:{accent};" />
						{:else}
							<SquareIcon class="h-4 w-4 shrink-0" style="color:{textMuted};" />
						{/if}
						<span
							style="font-size:13px; color:{restartProcessors[proc.id]
								? textPrimary
								: textSecondary}; font-family:monospace;">{processorLabels[proc.id] ?? proc.label}</span
						>
						<span style="font-size:12px; color:{textMuted}; margin-left:6px;">{proc.id}</span>
					</label>
				{/each}
			</div>

			<div class="mb-4 flex">
				<button
					onclick={toggleAllRestart}
					class="rounded-lg px-3 py-1.5"
					style="background:{surface2}; border:1px solid {borderColor}; color:{textSecondary}; font-size:12px; cursor:pointer;"
					onmouseenter={(e) => {
						(e.currentTarget as HTMLElement).style.color = textPrimary;
					}}
					onmouseleave={(e) => {
						(e.currentTarget as HTMLElement).style.color = textSecondary;
					}}
					>{allRestartSelected()
						? m.doc_processor_dashboard_deselect_all()
						: m.doc_processor_dashboard_select_all()}</button
				>
			</div>

			{#if restartError}
				<div style="font-size:12px; color:{colorError}; margin-bottom:12px;">{restartError}</div>
			{/if}

			<div class="flex justify-end gap-2">
				<button
					onclick={() => {
						showRestartDialog = false;
						restartError = '';
					}}
					class="rounded-lg px-4 py-2"
					style="background:{surface2}; border:1px solid {borderColor}; color:{textSecondary}; font-size:13px; cursor:pointer;"
					onmouseenter={(e) => {
						(e.currentTarget as HTMLElement).style.color = textPrimary;
					}}
					onmouseleave={(e) => {
						(e.currentTarget as HTMLElement).style.color = textSecondary;
					}}>{m.doc_processor_dashboard_cancel()}</button
				>
				<button
					onclick={confirmRestart}
					disabled={restarting ||
						!(
							restartParseFile ||
							restartConvert ||
							selectableProcessorIds.some((p) => restartProcessors[p])
						)}
					class="flex items-center gap-2 rounded-lg px-4 py-2"
					style="background:{accent}; color:white; font-size:13px; font-weight:600; border:none;
					       cursor:{restarting ? 'not-allowed' : 'pointer'};
					       opacity:{restarting ||
					!(
						restartParseFile ||
						restartConvert ||
						selectableProcessorIds.some((p) => restartProcessors[p])
					)
						? '0.6'
						: '1'};"
					onmouseenter={(e) => {
						if (!restarting) (e.currentTarget as HTMLElement).style.opacity = '0.88';
					}}
					onmouseleave={(e) => {
						(e.currentTarget as HTMLElement).style.opacity = restarting ? '0.6' : '1';
					}}
				>
					<RefreshCwIcon class="h-4 w-4" />
					{restarting
						? m.doc_processor_dashboard_restarting()
						: m.doc_processor_dashboard_restart()}
				</button>
			</div>
		</div>
	</div>
{/if}

<!-- ════════════════════════════════════════════════════════════
     Detail Dialog
══════════════════════════════════════════════════════════════ -->
{#if detailRecord}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div
		class="fixed inset-0 z-50 flex items-center justify-center"
		style="background:rgba(0,0,0,0.65); backdrop-filter:blur(6px);"
		onmousedown={(e) => {
			if (e.target === e.currentTarget) closeDetail();
		}}
	>
		<div
			class="mx-4 w-full max-w-4xl overflow-hidden rounded-2xl"
			style="background:{cardBg}; border:1px solid {borderColor}; box-shadow:0 24px 64px rgba(0,0,0,0.45); max-height:90vh; display:flex; flex-direction:column;"
			onclick={(e) => e.stopPropagation()}
			onkeydown={(e) => e.stopPropagation()}
			role="dialog"
			aria-modal="true"
			tabindex="0"
		>
			<!-- Header -->
			<div
				class="flex shrink-0 items-center justify-between px-5 py-3.5"
				style="border-bottom:1px solid {borderColor};"
			>
				<div class="flex items-center gap-2">
					<span
						style="font-family:monospace; font-size:11px; font-weight:600; color:{accent}; background:{accentTint}; border:1px solid {accent}30; border-radius:6px; padding:1px 7px;"
						>#{detailRecord.id}</span
					>
					<h3 style="font-size:14px; font-weight:600; color:{textPrimary}; margin:0;">
						{m.doc_processor_dashboard_status({ detailRecord: recordTitle(detailRecord) })}
					</h3>
				</div>
				<button
					onclick={closeDetail}
					style="height:30px; padding:0 14px; border:1px solid {borderColor}; border-radius:8px; background:{surface2}; color:{textSecondary}; font-size:12px; cursor:pointer;"
					onmouseenter={(e) => {
						(e.currentTarget as HTMLElement).style.color = textPrimary;
					}}
					onmouseleave={(e) => {
						(e.currentTarget as HTMLElement).style.color = textSecondary;
					}}>{m.doc_processor_dashboard_close()}</button
				>
			</div>

			<!-- Body -->
			<div
				class="grid flex-1 gap-4 overflow-auto p-5"
				style="grid-template-columns: minmax(0,1fr) minmax(0,1fr); align-items:start;"
			>
				<!-- Readable -->
				<div class="rounded-xl p-3" style="border:1px solid {borderColor}; background:{surface2};">
					<div
						style="font-size:11px; font-weight:600; color:{textMuted}; text-transform:uppercase; letter-spacing:0.1em; margin-bottom:10px;"
					>
						{m.doc_processor_dashboard_readable()}
					</div>
					{#if !detailRecord.status?.length}
						<div style="font-size:12px; color:{textMuted};">
							{m.doc_processor_dashboard_no_status_entries()}
						</div>
					{:else}
						<div class="space-y-2">
							{#each detailRecord.status as item, idx}
								{@const ps = (
									item.proc_status ??
									item['proc-status'] ??
									item.status ??
									''
								).toLowerCase()}
								<div
									class="rounded-lg p-2.5"
									style="border:1px solid {borderColor}; background:{cardBg};"
								>
									<div
										style="font-size:11px; font-weight:600; color:{textSecondary}; margin-bottom:7px; text-transform:uppercase; letter-spacing:0.08em;"
									>
										{m.doc_processor_dashboard_entry({ value: idx + 1 })}
									</div>
									<div class="grid gap-x-3 gap-y-1" style="grid-template-columns: 110px 1fr;">
										<span style="font-size:11px; color:{textMuted};"
											>{m.doc_processor_dashboard_operation()}</span
										>
										<span style="font-size:12px; color:{textPrimary}; font-family:monospace;"
											>{item.operation ?? '—'}</span
										>
										<span style="font-size:11px; color:{textMuted};"
											>{m.doc_processor_dashboard_proc_status()}</span
										>
										<span
											style="font-size:12px; font-family:monospace; font-weight:600;
											color:{ps === 'success'
												? colorSuccess
												: ps === 'failed' || ps === 'fail'
													? colorError
													: textPrimary};"
										>
											{item.proc_status ?? item['proc-status'] ?? '—'}
										</span>
										<span style="font-size:11px; color:{textMuted};"
											>{m.doc_processor_dashboard_start_time()}</span
										>
										<span style="font-size:12px; color:{textPrimary}; font-family:monospace;"
											>{item.start_time ?? '—'}</span
										>
										{#if item.doc_processor_name}
											<span style="font-size:11px; color:{textMuted};"
												>{m.doc_processor_dashboard_processor()}</span
											>
											<span style="font-size:12px; color:{textPrimary}; font-family:monospace;"
												>{item.doc_processor_name}</span
											>
										{/if}
										{#if item.error}
											<span style="font-size:11px; color:{textMuted};"
												>{m.doc_processor_dashboard_error()}</span
											>
											<span style="font-size:12px; color:{colorError}; word-break:break-word;"
												>{item.error}</span
											>
										{/if}
									</div>
								</div>
							{/each}
						</div>
					{/if}
				</div>

				<!-- Raw JSON -->
				<div
					class="flex flex-col rounded-xl p-3"
					style="border:1px solid {borderColor}; background:{surface2}; min-height:0;"
				>
					<div
						style="font-size:11px; font-weight:600; color:{textMuted}; text-transform:uppercase; letter-spacing:0.1em; margin-bottom:10px;"
					>
						{m.doc_processor_dashboard_raw_json()}
					</div>
					<pre
						bind:this={detailRawJsonEl}
						style="margin:0; white-space:pre-wrap; word-break:break-word; font-size:12px; color:{textPrimary}; overflow-y:{detailHasOverflow
							? 'auto'
							: 'visible'}; max-height:420px;">{JSON.stringify(
							detailRecord.status ?? [],
							null,
							2
						)}</pre>
				</div>
			</div>
		</div>
	</div>
{/if}

<style>
	.pdf-phase-grid {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: 8px;
	}
	.pdf-phase {
		min-width: 0;
		border-radius: 8px;
		padding: 8px 10px;
	}
	@media (max-width: 900px) {
		.pdf-phase-grid {
			grid-template-columns: repeat(2, minmax(0, 1fr));
		}
	}
	@media (max-width: 600px) {
		.pdf-phase-grid {
			grid-template-columns: minmax(0, 1fr);
		}
	}
	@keyframes pulse {
		0%,
		100% {
			opacity: 1;
			transform: scale(1);
		}
		50% {
			opacity: 0.5;
			transform: scale(0.85);
		}
	}
	@keyframes pulse-ring {
		0%,
		100% {
			box-shadow: 0 0 0 0 rgba(129, 140, 248, 0.4);
		}
		50% {
			box-shadow: 0 0 0 4px rgba(129, 140, 248, 0);
		}
	}
	@keyframes pdf-parse-indeterminate {
		0% {
			left: -35%;
		}
		100% {
			left: 100%;
		}
	}
</style>
