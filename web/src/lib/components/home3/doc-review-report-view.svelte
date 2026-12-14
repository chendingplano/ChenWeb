<script lang="ts">
	import { m as msg } from '$lib/paraglide/messages.js';
	import { onMount } from 'svelte';
	import { appAuthStore } from '@chendingplano/shared';
	import {
		getReport,
		getRequest,
		updateFinding,
		translateFinding,
		regenerateReport,
		generateCorrectionReport,
		listRunFindings,
		type FindingItem,
		type ReviewPackageInfo
	} from '$lib/services/docReviewService';
	import { readableActivityLabel, verdictCounts } from '$lib/components/home3/compliance-finding-panel.js';
	import { getKbFrontendConfig } from '$lib/services/kbService';
	import DocStructureView from '$lib/components/home3/doc-structure-view.svelte';
	import XIcon from '@lucide/svelte/icons/x';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import EditToolDialog from '$lib/components/home3/edit-tool-dialog.svelte';
	import LlmAutoFixDialog from '$lib/components/home3/llm-auto-fix-dialog.svelte';
	import { findingShelf } from '$lib/components/home3/finding-shelf-store.svelte';
	import FindingDetailsPanel from './finding-details-panel.svelte';

	let {
		reportId,
		darkMode = true,
		embedded = false,
		active = true
	}: {
		reportId: number;
		darkMode?: boolean;
		embedded?: boolean;
		active?: boolean;
	} = $props();

	let dark = $derived(darkMode);

	// Design tokens (mirror doc-review-results-view.svelte for visual parity).
	let pageBg = $derived(dark ? '#15181F' : '#F5F1E8');
	let cardBg = $derived(dark ? '#1F2333' : '#FFFFFF');
	let cardActiveBg = $derived(dark ? '#2B314A' : '#EEF0FF');
	let borderColor = $derived(dark ? '#2D3348' : '#E4E6EB');
	let accent = $derived(dark ? '#818CF8' : '#6366F1');
	let accentTint = $derived(dark ? 'rgba(129,140,248,0.15)' : 'rgba(99,102,241,0.10)');
	let textPrimary = $derived(dark ? '#E2E8F0' : '#111827');
	let textSecondary = $derived(dark ? '#94A3B8' : '#6B7280');
	let textMuted = $derived(dark ? '#64748B' : '#9CA3AF');
	// Scrollbar thumb matched to the Document Structure LINES list (--ink-line).
	let scrollThumb = $derived(dark ? '#2A3140' : '#D7CFB8');

	type ReportFinding = {
		pass: string;
		aspect: string;
		severity: string;
		finding_type?: string;
		title: string;
		description?: string;
		evidence?: string;
		location?: string;
		suggestion?: string;
	};
	type PassGroup = { label: string; findings: ReportFinding[] };
	type ReportSkeleton = {
		meta?: Record<string, any>;
		executive_summary?: { text?: string; top_findings?: string[]; overall_assessment?: string };
		findings_by_pass?: Record<string, PassGroup>;
		pass_order?: string[];
		findings?: ReportFinding[];
	};

	let loading = $state(true);
	let errorMsg = $state('');
	let inputRecordId = $state<number | null>(null);
	let requestId = $state<number | null>(null);
	// The run this report belongs to. Findings must be scoped to this run, not
	// the request's latest run, so an older report never renders another run's
	// findings.
	let reportRunId = $state<number | null>(null);
	let skeleton = $state<ReportSkeleton | null>(null);
	let totals = $state({ total: 0, high: 0, medium: 0, low: 0 });
	let activeKey = $state<string | null>(null);
	let reportTab = $state<'summary' | 'finding'>('summary');

	// DR16: live findings (with ids + review_status) drive the action buttons.
	let findings = $state<FindingItem[]>([]);
	// The finding shown in the Document Structure panel's Finding Details view.
	// Compliance findings arrive as compact entries (enough to count and highlight them all);
	// their list renders summary pages of COMPLIANCE_PAGE loaded from the server
	// (openspec compliance-review-storage).
	const COMPLIANCE_PAGE = 25;
	let complianceRows = $state<FindingItem[]>([]);
	let complianceTotal = $state(0);
	let complianceCursor = $state<string | undefined>(undefined);
	let complianceLoading = $state(false);
	let complianceLoadedFor = $state('');

	// A compliance row selected from a loaded summary page carries its counters.
	let selectedFinding = $derived(
		complianceRows.find((f) => String(f.id) === activeKey) ?? findings.find((f) => String(f.id) === activeKey) ?? null
	);
	let packages = $state<ReviewPackageInfo[]>([]);
	let supportedLanguages = $state<string[]>(['en']);
	let defaultLanguage = $state('en');
	let findingLanguage = $state<Record<number, string>>({});
	let translatingId = $state<number | null>(null);
	let pendingConfirm = $state<{ id: number; language: string } | null>(null);
	// View mode: 'all' (flat, line-ordered), 'packages' (by P1-P6), or 'severity'
	// (by High/Medium/Low).
	let viewMode = $state<'all' | 'packages' | 'severity'>('packages');
	// Package fold state (packages view, expanded by default); reviewer sub-groups
	// are collapsed by default so the report opens showing only reviewer headers.
	let expandedPackages = $state<Record<string, boolean>>({});
	let expandedReviewers = $state<Record<string, boolean>>({});
	// Severity view fold state (collapsed by default, like reviewer sub-groups).
	let expandedSeverities = $state<Record<string, boolean>>({});
	function isPackageExpanded(pass: string): boolean {
		return expandedPackages[pass] !== false;
	}
	function isReviewerExpanded(key: string): boolean {
		return expandedReviewers[key] === true;
	}
	function isSeverityExpanded(sev: string): boolean {
		return expandedSeverities[sev] === true;
	}
	function togglePackage(pass: string) {
		expandedPackages[pass] = !isPackageExpanded(pass);
	}
	function toggleSeverity(sev: string) {
		expandedSeverities[sev] = !isSeverityExpanded(sev);
	}

	function toggleReviewer(pass: string, aspect: string) {
		const key = reviewerKey(pass, aspect);
		expandedReviewers[key] = !isReviewerExpanded(key);
	}
	let busyId = $state<number | null>(null);
	let editFindingId = $state<number | null>(null);
	let autoFixFinding = $state<FindingItem | null>(null);
	let dirty = $state(false);
	let showMode = $state<'active' | 'all'>('all');
	let regenerating = $state(false);
	let correcting = $state(false);
	let toast = $state<{ kind: 'info' | 'warn' | 'error'; text: string } | null>(null);
	let toastTimer: ReturnType<typeof setTimeout> | null = null;

	const fallbackPackages: ReviewPackageInfo[] = [
		{ key: 'P1', label: msg.doc_review_report_language_style() },
		{ key: 'P2', label: msg.doc_review_report_structure_organization() },
		{ key: 'P3', label: msg.doc_review_report_content_quality() },
		{ key: 'P4', label: msg.doc_review_report_consistency() },
		{ key: 'P5', label: msg.doc_review_report_technical_compliance() },
		{ key: 'P6', label: msg.doc_review_report_meta_process() }
	];

	function showToast(kind: 'info' | 'warn' | 'error', text: string, ms = 5000) {
		toast = { kind, text };
		if (toastTimer) clearTimeout(toastTimer);
		toastTimer = setTimeout(() => (toast = null), ms);
	}

	type ReviewerGroup = { aspect: string; items: FindingItem[] };
	type PackageGroup = { pass: string; label: string; count: number; reviewers: ReviewerGroup[] };

	// Prettify a reviewer/aspect key for display, e.g. "tone_voice" -> "Tone Voice".
	function reviewerLabel(aspect: string): string {
		return aspect
			.split(/[_\s]+/)
			.filter(Boolean)
			.map((w) => w.charAt(0).toUpperCase() + w.slice(1))
			.join(' ');
	}

	function reviewerKey(pass: string, aspect: string): string {
		return `${pass}::${aspect}`;
	}

	// Visible findings grouped by pass, then by reviewer/aspect (deleted hidden).
	let livePassGroups = $derived.by(() => {
		const displayPackages = packages.length > 0 ? packages : fallbackPackages;
		const order = displayPackages.map((pkg) => pkg.key);
		const passLabels = new Map(displayPackages.map((pkg) => [pkg.key, pkg.label]));
		// pass -> (aspect -> findings), both preserving first-seen order.
		const byPass = new Map<string, Map<string, FindingItem[]>>();
		for (const f of findings) {
			if (f.review_status === 'deleted') continue;
			if (showMode === 'active' && f.review_status === 'corrected') continue;
			let byAspect = byPass.get(f.pass);
			if (!byAspect) {
				byAspect = new Map();
				byPass.set(f.pass, byAspect);
			}
			const arr = byAspect.get(f.aspect) ?? [];
			arr.push(f);
			byAspect.set(f.aspect, arr);
		}
		const build = (p: string): PackageGroup | null => {
			const byAspect = byPass.get(p);
			if (!byAspect) return null;
			const reviewers: ReviewerGroup[] = [];
			let count = 0;
			for (const [aspect, items] of byAspect) {
				const sorted = [...items].sort((a, b) => {
					const aLine = parseLocationRange(a.location ?? '')[0] ?? Number.MAX_SAFE_INTEGER;
					const bLine = parseLocationRange(b.location ?? '')[0] ?? Number.MAX_SAFE_INTEGER;
					return aLine - bLine;
				});
				reviewers.push({ aspect, items: sorted });
				count += items.length;
			}
			if (count === 0) return null;
			return { pass: p, label: passLabels.get(p) ?? p, count, reviewers };
		};
		const out: PackageGroup[] = [];
		for (const p of order) {
			const g = build(p);
			if (g) out.push(g);
		}
		// Append any unexpected passes.
		for (const p of byPass.keys()) {
			if (!order.includes(p)) {
				const g = build(p);
				if (g) out.push(g);
			}
		}
		return out;
	});
	// Severity-level grouping: severity -> flat list ordered by aspect then id.
	type SeverityGroup = { severity: string; label: string; findings: FindingItem[] };
	let severityGroups = $derived.by(() => {
		const bySev = new Map<string, FindingItem[]>();
		for (const f of findings) {
			if (f.review_status === 'deleted') continue;
			if (showMode === 'active' && f.review_status === 'corrected') continue;
			const arr = bySev.get(f.severity) ?? [];
			arr.push(f);
			bySev.set(f.severity, arr);
		}
		// Sort each severity group by aspect, then by id.
		for (const arr of bySev.values()) {
			arr.sort((a, b) => {
				const aspectCmp = a.aspect.localeCompare(b.aspect);
				return aspectCmp !== 0 ? aspectCmp : a.id - b.id;
			});
		}
		const sevOrder = ['high', 'medium', 'low'];
		const out: SeverityGroup[] = [];
		for (const sev of sevOrder) {
			const arr = bySev.get(sev);
			if (!arr || arr.length === 0) continue;
			out.push({ severity: sev, label: sev.charAt(0).toUpperCase() + sev.slice(1), findings: arr });
		}
		return out;
	});

	// Reference to the embedded Document Structure panel for programmatic focus.
	let structureView = $state<DocStructureView | null>(null);
	// A related artifact's source document, shown in a second viewer beside the
	// reviewed one. `key` remounts that viewer for every jump.
	let referencedDoc = $state<{ recordId: number; lines: number[]; key: string } | null>(null);
	let referenceSeq = 0;
	// PDF zoom of both viewers, kept per user in the browser. The viewers
	// mount only after the login check (zoomReady), so they open at the zoom
	// stored for this user.
	const ZOOM_DEFAULT = 0.7;
	let zoomStorageKey = '';
	let zoomReady = $state(false);
	const storedZoom = { reviewed: ZOOM_DEFAULT, referenced: ZOOM_DEFAULT };
	let reviewedZoom = $state(ZOOM_DEFAULT);
	// Zoom of the referenced viewer: a jump while it is open keeps the current
	// zoom; a fresh open starts at the stored one.
	let referencedZoom = $state(ZOOM_DEFAULT);
	async function loadStoredZoom() {
		await appAuthStore.ready();
		zoomStorageKey = `chenweb:doc-review-report:${appAuthStore.getUser()?.id ?? 'anonymous'}:zoom`;
		try {
			const raw = JSON.parse(localStorage.getItem(zoomStorageKey) ?? 'null');
			const pick = (v: unknown) => (typeof v === 'number' && v > 0 ? v : ZOOM_DEFAULT);
			storedZoom.reviewed = pick(raw?.reviewed);
			storedZoom.referenced = pick(raw?.referenced);
		} catch {
			// Unreadable entry: keep the defaults.
		}
		reviewedZoom = storedZoom.reviewed;
		referencedZoom = storedZoom.referenced;
		zoomReady = true;
	}
	function saveZoom(next: { reviewed?: number; referenced?: number }) {
		Object.assign(storedZoom, next);
		try {
			localStorage.setItem(zoomStorageKey, JSON.stringify(storedZoom));
		} catch {
			// Storage full or disabled: the zoom is simply not remembered.
		}
	}
	void loadStoredZoom();
	function openReferencedDoc(recordId: number, lines: number[]) {
		if (recordId === inputRecordId) {
			referencedDoc = null;
			void structureView?.focusSourceLines(lines);
			return;
		}
		if (referencedDoc == null) referencedZoom = storedZoom.referenced;
		referencedDoc = { recordId, lines, key: `${recordId}:${++referenceSeq}` };
	}

	/**
	 * Mirror of server-side parseLocationRange (report.go:382).
	 *   "162"    -> [162]
	 *   "53-56"  -> [53, 54, 55, 56]
	 *   "53, 87" -> [53, 87]
	 */
	function parseLocationRange(location: string): number[] {
		const loc = (location || '').trim();
		if (!loc) return [];
		const firstInt = (s: string): number => {
			const m = s.match(/\d+/);
			return m ? parseInt(m[0], 10) : 0;
		};
		const dash = loc.indexOf('-');
		if (dash > 0) {
			const after = loc.slice(dash + 1).trim();
			if (after && after[0] >= '0' && after[0] <= '9') {
				const start = firstInt(loc.slice(0, dash));
				const end = firstInt(after);
				if (start > 0 && end >= start && end - start < 200) {
					return Array.from({ length: end - start + 1 }, (_, i) => start + i);
				}
			}
		}
		const out: number[] = [];
		const seen = new Set<number>();
		for (const part of loc.split(/[,;]/)) {
			const n = firstInt(part);
			if (n > 0 && !seen.has(n)) {
				seen.add(n);
				out.push(n);
			}
		}
		return out;
	}

	function sevColor(sev: string): string {
		if (sev === 'high') return '#dc2626';
		if (sev === 'medium') return '#f59e0b';
		return '#10b981';
	}

	// The findings currently highlighted in the PDF: one when a single finding row
	// is clicked, or every finding in a reviewer/aspect folder when its header is
	// clicked. Published to findingShelf.findings; doc-structure-view turns each
	// into a highlight + FINDING box.
	let activeFindings = $state<FindingItem[]>([]);

	// All visible findings sorted by source line number, for the "Show All" flat
	// view. Respects the active/all filter like the grouped views.
	let flatFindings = $derived.by(() => {
		const list = findings.filter(
			(f) =>
				f.review_status !== 'deleted' && !(showMode === 'active' && f.review_status === 'corrected')
		);
		return list.sort((a, b) => {
			const al = parseLocationRange(a.location ?? '')[0] ?? Number.MAX_SAFE_INTEGER;
			const bl = parseLocationRange(b.location ?? '')[0] ?? Number.MAX_SAFE_INTEGER;
			return al - bl || a.id - b.id;
		});
	});

	function sameFindingIds(a: FindingItem[], b: FindingItem[]): boolean {
		if (a.length !== b.length) return false;
		const ids = new Set(a.map((x) => x.id));
		return b.every((x) => ids.has(x.id));
	}

	// The finding within a set that sits highest in the document (smallest line),
	// i.e. the topmost FINDING box — used as the PDF jump target on folder clicks.
	function firstByLine(items: FindingItem[]): FindingItem | undefined {
		let best: FindingItem | undefined;
		let bestLine = Number.MAX_SAFE_INTEGER;
		for (const f of items) {
			const l = parseLocationRange(f.location ?? '')[0] ?? Number.MAX_SAFE_INTEGER;
			if (!best || l < bestLine) {
				best = f;
				bestLine = l;
			}
		}
		return best;
	}
	function jumpToFirst(items: FindingItem[]) {
		const f = firstByLine(items);
		if (f) void structureView?.focusFindingTarget(`finding:${f.id}`);
	}

	// Clicking a single finding row highlights only that finding: one FINDING box
	// in the PDF, and its detail (with all grounding candidates) in the right
	// panel via activeKey → findingShelf.finding. Folder / "Show All" clicks are
	// the ones that highlight several findings at once. Reassign only when the set
	// actually changes so re-resolving doesn't reset the box's drag position.
	function onFocusFinding(f: FindingItem) {
		activeKey = String(f.id);
		reportTab = 'finding';
		findingShelf.onOpen?.();
		const desired = [f];
		if (!sameFindingIds(activeFindings, desired)) activeFindings = desired;
		void structureView?.focusFindingTarget(`finding:${f.id}`);
	}

	// Clicking a reviewer/aspect folder highlights all of its findings at once (and
	// still toggles the list open/closed). No single finding is "selected", so the
	// right-hand detail panel clears.
	// The reviewer folder whose click is still being handled. Highlighting every finding
	// of a large folder blocks the page for a moment, so the spinner is painted first.
	let busyReviewer = $state<string | null>(null);
	const nextFrame = () => new Promise<void>((r) => requestAnimationFrame(() => r()));

	async function onFocusReviewer(pass: string, aspect: string, items: FindingItem[]) {
		const key = reviewerKey(pass, aspect);
		if (busyReviewer === key) return;
		busyReviewer = key;
		try {
			// Two frames: the first commits the spinner, the second runs after it is drawn.
			await nextFrame();
			await nextFrame();
			activeKey = null;
			activeFindings = items;
			toggleReviewer(pass, aspect);
			const f = firstByLine(items);
			if (f) await structureView?.focusFindingTarget(`finding:${f.id}`);
		} finally {
			busyReviewer = null;
		}
	}

	// Clicking a severity folder behaves exactly like a package/reviewer folder.
	function onFocusSeverity(g: SeverityGroup) {
		activeKey = null;
		activeFindings = g.findings;
		toggleSeverity(g.severity);
		jumpToFirst(g.findings);
	}

	// "Show All": a flat, line-ordered view that highlights every visible finding.
	function onShowAll() {
		viewMode = 'all';
		activeKey = null;
		activeFindings = flatFindings;
		jumpToFirst(flatFindings);
	}

	// Publish the selected finding to the page-level context shelf, which renders
	// the Finding details panel while this report is open (see finding-shelf-store).
	$effect(() => {
		if (!active) return;
		findingShelf.active = true;
		return () => {
			findingShelf.active = false;
			findingShelf.reportPanel = null;
			findingShelf.finding = null;
			findingShelf.findings = [];
			findingShelf.requestId = null;
			findingShelf.runId = null;
			findingShelf.onFocusMatchedUnit = null;
			findingShelf.onCloseMatchedUnits = null;
		};
	});
	$effect(() => {
		if (!active) return;
		findingShelf.reportPanel = reportPanel;
		findingShelf.finding = selectedFinding;
		findingShelf.findings = activeFindings;
		findingShelf.requestId = requestId;
		findingShelf.runId = reportRunId;
	});
	// The shelf's related_artifacts / matched_units / candidate jumps open the
	// referenced document in the second viewer; the reviewed one stays in place.
	$effect(() => {
		if (!active) return;
		findingShelf.onFocusMatchedUnit = openReferencedDoc;
		findingShelf.onCloseMatchedUnits = () => (referencedDoc = null);
	});

	async function load() {
		loading = true;
		errorMsg = '';
		try {
			try {
				const config = await getKbFrontendConfig();
				supportedLanguages = config.supported_languages?.length ? config.supported_languages : ['en'];
				defaultLanguage = config.default_language?.[0] ?? 'en';
			} catch {
				supportedLanguages = ['en'];
				defaultLanguage = 'en';
			}
			const report = await getReport(reportId, 'summary');
			inputRecordId = report?.input_record_id ?? report?.report_json?.meta?.document_record_id ?? null;
			requestId = report?.request_id ?? null;
			reportRunId = report?.run_id ?? null;
			skeleton = (report?.report_json ?? null) as ReportSkeleton | null;
			const reportFindings = skeleton?.findings ?? [];
			totals = {
				total: report?.total_findings ?? reportFindings.length,
				high: report?.high_count ?? reportFindings.filter((f) => f.severity === 'high').length,
				medium: report?.medium_count ?? reportFindings.filter((f) => f.severity === 'medium').length,
				low: report?.low_count ?? reportFindings.filter((f) => f.severity === 'low').length
			};

			// Load live findings (with ids + review_status) so the action buttons can
			// target specific finding rows.
			findings = [];
			findingLanguage = {};
			pendingConfirm = null;
			if (requestId != null) {
				try {
					const reqData = await getRequest(requestId, { runId: reportRunId ?? undefined });
					findings = reqData.findings ?? [];
					packages = reqData.packages ?? [];
				} catch (e) {
					showToast('warn', msg.doc_review_report_could_not_load_editable_findings() + (e instanceof Error ? e.message : String(e)));
				}
			}
		} catch (e) {
			errorMsg = e instanceof Error ? e.message : msg.doc_review_report_failed_to_load_report();
		} finally {
			loading = false;
		}
	}

	function setFindingStatus(id: number, status: string) {
		findings = findings.map((f) => (f.id === id ? { ...f, review_status: status } : f));
		complianceRows = complianceRows.map((f) => (f.id === id ? { ...f, review_status: status } : f));
	}

	function complianceExcluded(): string[] {
		return showMode === 'active' ? ['deleted', 'corrected'] : ['deleted'];
	}

	async function loadCompliancePage(reset: boolean) {
		if (reportRunId == null || complianceLoading) return;
		complianceLoading = true;
		try {
			const page = await listRunFindings(reportRunId, {
				aspect: 'compliance',
				limit: COMPLIANCE_PAGE,
				cursor: reset ? undefined : complianceCursor,
				excludeStatus: complianceExcluded()
			});
			complianceRows = reset ? page.items : [...complianceRows, ...page.items];
			complianceTotal = page.total ?? complianceRows.length;
			complianceCursor = page.next_cursor;
			complianceLoadedFor = `${reportRunId}|${showMode}`;
		} catch (e) {
			showToast('warn', msg.doc_review_report_could_not_load_editable_findings() + (e instanceof Error ? e.message : String(e)));
		} finally {
			complianceLoading = false;
		}
	}

	// Load the first page when the Compliance list is open, and again when the run or the
	// active/all filter changes.
	$effect(() => {
		const open = Object.entries(expandedReviewers).some(([key, v]) => v && key.endsWith('::compliance'));
		const want = `${reportRunId}|${showMode}`;
		if (open && want !== complianceLoadedFor) void loadCompliancePage(true);
	});

	function verdictName(v: string): string {
		switch (v) {
			case 'compliant':
				return msg.finding_details_panel_verdict_compliant();
			case 'compatible':
				return msg.finding_details_panel_verdict_compatible();
			case 'not_compliant':
				return msg.finding_details_panel_verdict_not_compliant();
			case 'undetermined':
				return msg.finding_details_panel_verdict_undetermined();
			case 'unqualified':
				return msg.finding_details_panel_verdict_unqualified();
		}
		return v;
	}

	// The loaded compliance rows the active/all filter shows (a deleted row stays hidden).
	let visibleComplianceRows = $derived(
		complianceRows.filter((f) => f.review_status !== 'deleted' && !(showMode === 'active' && f.review_status === 'corrected'))
	);

	function complianceCountsText(f: FindingItem): string {
		const c = f.counts;
		if (!c) return '';
		const verdicts = verdictCounts(c)
			.map((v) => msg.doc_review_report_verdict_count({ count: v.count, verdict: verdictName(v.verdict) }))
			.join(', ');
		return msg.doc_review_report_compliance_counts({ activities: c.activities, relevant: c.relevant, selected: c.selected, judged: c.judged, verdicts: verdicts || '—' });
	}

	function applyTranslatedFinding(id: number, translated: FindingItem, language: string) {
		findings = findings.map((f) =>
			f.id === id
				? { ...f, title: translated.title, description: translated.description, suggestion: translated.suggestion }
				: f
		);
		findingLanguage = { ...findingLanguage, [id]: language };
	}

	async function handleFindingLanguageChange(f: FindingItem, newLanguage: string) {
		const previous = findingLanguage[f.id] ?? defaultLanguage;
		translatingId = f.id;
		try {
			const resp = await translateFinding(f.id, newLanguage, false);
			if (resp.needs_confirmation) {
				pendingConfirm = { id: f.id, language: newLanguage };
				return;
			}
			applyTranslatedFinding(f.id, resp.finding, newLanguage);
		} catch (e) {
			showToast('error', e instanceof Error ? e.message : msg.doc_review_report_translation_failed());
			findingLanguage = { ...findingLanguage, [f.id]: previous };
		} finally {
			translatingId = null;
		}
	}

	async function confirmFindingTranslate(f: FindingItem) {
		if (!pendingConfirm || pendingConfirm.id !== f.id) return;
		const language = pendingConfirm.language;
		translatingId = f.id;
		try {
			const resp = await translateFinding(f.id, language, true);
			applyTranslatedFinding(f.id, resp.finding, language);
		} catch (e) {
			showToast('error', e instanceof Error ? e.message : msg.doc_review_report_translation_failed());
		} finally {
			translatingId = null;
			pendingConfirm = null;
		}
	}

	function cancelFindingTranslate() {
		pendingConfirm = null;
	}

	async function onAccept(f: FindingItem) {
		busyId = f.id;
		try {
			await updateFinding(f.id, 'accepted');
			setFindingStatus(f.id, 'accepted');
			showToast('info', msg.doc_review_report_finding_accepted());
		} catch (e) {
			showToast('error', e instanceof Error ? e.message : msg.doc_review_report_accept_failed());
		} finally {
			busyId = null;
		}
	}

	async function onDelete(f: FindingItem) {
		busyId = f.id;
		try {
			await updateFinding(f.id, 'deleted');
			setFindingStatus(f.id, 'deleted');
			dirty = true;
			showToast('info', msg.doc_review_report_finding_deleted_from_the_report());
		} catch (e) {
			showToast('error', e instanceof Error ? e.message : msg.doc_review_report_delete_failed());
		} finally {
			busyId = null;
		}
	}

	function onAutoFix(f: FindingItem) {
		autoFixFinding = f;
	}

	async function onAutoFixSaved() {
		const f = autoFixFinding;
		autoFixFinding = null;
		if (!f) return;
		try {
			await updateFinding(f.id, 'corrected');
			setFindingStatus(f.id, 'corrected');
			dirty = true;
			showToast('info', msg.doc_review_report_auto_fix_applied_and_hidden());
		} catch (e) {
			showToast('error', e instanceof Error ? e.message : msg.doc_review_report_failed_to_mark_as_corrected());
		}
	}

	function onEditSaved(changed: number) {
		const id = editFindingId;
		editFindingId = null;
		if (id != null && changed > 0) {
			setFindingStatus(id, 'fixed');
			dirty = true;
			showToast('info', msg.doc_review_report_saved_edited_line({ changed, plural: changed === 1 ? '' : 's' }));
		}
	}

	async function onEditSavedAndHide(changed: number) {
		const id = editFindingId;
		editFindingId = null;
		if (id == null) return;
		try {
			await updateFinding(id, 'corrected');
			setFindingStatus(id, 'corrected');
			if (changed > 0) dirty = true;
			showToast('info', changed > 0 ? msg.doc_review_report_saved_and_hidden_lines({ changed, plural: changed === 1 ? '' : 's' }) : msg.doc_review_report_saved_and_hidden());
		} catch (e) {
			showToast('error', e instanceof Error ? e.message : msg.doc_review_report_failed_to_mark_as_corrected());
		}
	}

	async function onRegenerate() {
		regenerating = true;
		try {
			await regenerateReport(reportId);
			dirty = false;
			showToast('info', msg.doc_review_report_report_pdf_regenerated());
			await load();
		} catch (e) {
			showToast('error', e instanceof Error ? e.message : msg.doc_review_report_regenerate_failed(), 8000);
		} finally {
			regenerating = false;
		}
	}

	async function onCorrectionReport() {
		correcting = true;
		try {
			const file = await generateCorrectionReport(reportId);
			showToast('info', file ? msg.doc_review_report_correction_report_generated({ file }) : msg.doc_review_report_correction_report_generated_2());
		} catch (e) {
			showToast('error', e instanceof Error ? e.message : msg.doc_review_report_correction_report_failed(), 8000);
		} finally {
			correcting = false;
		}
	}

	onMount(() => {
		void load();
		// Initial left panel: 45% minus 400px so the PDF gets more room by default.
		if (containerEl) {
			const w = containerEl.getBoundingClientRect().width;
			const px = w * 0.45 - 400;
			leftPct = Math.max(10, Math.min(70, (px / w) * 100));
		}
	});

	// --- Resizable splitter -------------------------------------------------
	let leftPct = $state(45);
	let dragging = $state(false);
	let containerEl = $state<HTMLDivElement | null>(null);

	function startDrag(e: PointerEvent) {
		dragging = true;
		(e.target as HTMLElement).setPointerCapture?.(e.pointerId);
		document.body.style.cursor = 'col-resize';
		document.body.style.userSelect = 'none';
	}
	function onDrag(e: PointerEvent) {
		if (!dragging || !containerEl) return;
		const rect = containerEl.getBoundingClientRect();
		const pct = ((e.clientX - rect.left) / rect.width) * 100;
		// Lower bound is the old 25% floor reduced by 200px, so the left panel can
		// be dragged 200px narrower (giving the PDF panel more room).
		const minPct = Math.max(0, ((0.25 * rect.width - 200) / rect.width) * 100);
		leftPct = Math.min(70, Math.max(minPct, pct));
	}
	function endDrag(e: PointerEvent) {
		if (!dragging) return;
		dragging = false;
		(e.target as HTMLElement).releasePointerCapture?.(e.pointerId);
		document.body.style.cursor = '';
		document.body.style.userSelect = '';
	}
</script>

{#snippet reportPanel()}
	<div
		class="report-shelf select-text"
		style="--card-bg:{cardBg}; --border:{borderColor}; --accent:{accent}; --accent-tint:{accentTint}; --text-primary:{textPrimary}; --text-secondary:{textSecondary}; --text-muted:{textMuted};"
	>
		<div class="report-tabs" role="tablist" aria-label={msg.doc_review_report_document_review_report()}>
			{#each [{ id: 'summary' as const, label: msg.doc_review_report_summary_tab() }, { id: 'finding' as const, label: msg.context_shelf_finding() }] as tab (tab.id)}
				<button
					type="button"
					role="tab"
					id={`report-${reportId}-${tab.id}-tab`}
					aria-controls={`report-${reportId}-${tab.id}-panel`}
					aria-selected={reportTab === tab.id}
					tabindex={reportTab === tab.id ? 0 : -1}
					class:active={reportTab === tab.id}
					onclick={() => (reportTab = tab.id)}
					onkeydown={(event) => {
						if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
						event.preventDefault();
						reportTab = event.key === 'Home' ? 'summary' : event.key === 'End' ? 'finding' : reportTab === 'summary' ? 'finding' : 'summary';
						document.getElementById(`report-${reportId}-${reportTab}-tab`)?.focus();
					}}
				>{tab.label}</button>
			{/each}
		</div>
		<div
			role="tabpanel"
			id={`report-${reportId}-summary-panel`}
			aria-labelledby={`report-${reportId}-summary-tab`}
			hidden={reportTab !== 'summary'}
			tabindex="0"
		>
			{#if loading}
				<p class="body-text">{msg.doc_review_report_loading_report()}</p>
			{:else if errorMsg}
				<p class="state error">{errorMsg}</p>
			{:else if skeleton}
				<p class="meta">
					{msg.doc_review_report_document_id({ document_title: skeleton.meta?.document_title || '—', inputRecordId: inputRecordId ?? '—' })}<br />
					{msg.doc_review_report_generated({ generated_at: skeleton.meta?.generated_at || '—' })}<br />
					{msg.doc_review_report_review_request_id({ requestId: requestId ?? '—' })}<br />
					{msg.doc_review_report_run_id({ reportRunId: reportRunId ?? '—' })}
				</p>

				<div class="summary-cards">
					<div class="summary-card"><div class="count">{totals.total}</div><div class="label">{msg.doc_review_report_total()}</div></div>
					<div class="summary-card"><div class="count" style="color:#dc2626;">{totals.high}</div><div class="label">{msg.doc_review_report_high()}</div></div>
					<div class="summary-card"><div class="count" style="color:#f59e0b;">{totals.medium}</div><div class="label">{msg.doc_review_report_medium()}</div></div>
					<div class="summary-card"><div class="count" style="color:#10b981;">{totals.low}</div><div class="label">{msg.doc_review_report_low()}</div></div>
				</div>

				{#if skeleton.executive_summary}
					<h2>{msg.doc_review_report_executive_summary()}</h2>
					<p class="body-text">{skeleton.executive_summary.text}</p>
					{#if skeleton.executive_summary.overall_assessment}
						<p class="body-text">
							{msg.doc_review_report_assessment()}
							<span class="assessment">{skeleton.executive_summary.overall_assessment}</span>
						</p>
					{/if}
					{#if skeleton.executive_summary.top_findings?.length}
						<h3>{msg.doc_review_report_top_findings()}</h3>
						<ul class="top-findings">
							{#each skeleton.executive_summary.top_findings as t}<li>{t}</li>{/each}
						</ul>
					{/if}
				{/if}

			{/if}
		</div>
		<div
			role="tabpanel"
			id={`report-${reportId}-finding-panel`}
			aria-labelledby={`report-${reportId}-finding-tab`}
			hidden={reportTab !== 'finding'}
			tabindex="0"
		>
			<FindingDetailsPanel
				finding={selectedFinding}
				{requestId}
				runId={reportRunId}
				{dark}
				onFocusMatchedUnit={findingShelf.onFocusMatchedUnit ?? undefined}
				onCloseMatchedUnits={findingShelf.onCloseMatchedUnits ?? undefined}
			/>
		</div>
	</div>
{/snippet}

<svelte:head>
	{#if !embedded}
		<title>{msg.doc_review_report_report({ document_title: skeleton?.meta?.document_title || msg.doc_review_report_document_review() })}</title>
	{/if}
</svelte:head>

<div
	class="report-page select-text"
	bind:this={containerEl}
	style="--page-bg:{pageBg}; --card-bg:{cardBg}; --card-active-bg:{cardActiveBg}; --border:{borderColor}; --accent:{accent}; --accent-tint:{accentTint}; --text-primary:{textPrimary}; --text-secondary:{textSecondary}; --text-muted:{textMuted}; --scroll-thumb:{scrollThumb};"
>
	<!-- LEFT: report -->
	<section class="left-panel" style="width:{leftPct}%;">
		{#if loading}
			<div class="state">{msg.doc_review_report_loading_report()}</div>
		{:else if errorMsg}
			<div class="state error">{errorMsg}</div>
		{:else if skeleton}
			<div class="left-header">
			<div class="title-row">
				<h1 class="report-title">{msg.doc_review_report_document_review_report()}</h1>
			</div>

			<div class="show-mode-bar">
				<button
					type="button"
					class="show-mode-btn toggle-btn"
					class:active={showMode === 'active'}
					onclick={() => (showMode = showMode === 'active' ? 'all' : 'active')}
					title={showMode === 'active'
						? msg.doc_review_report_showing_active_findings_only_click()
						: msg.doc_review_report_showing_all_findings_click_to()}
				>{msg.doc_review_report_show_active()}</button>
				<div class="show-mode-sep"></div>
				<button
					type="button"
					class="show-mode-btn"
					class:active={viewMode === 'all'}
					onclick={onShowAll}
				>{msg.doc_review_report_show_all()}</button>
				<button
					type="button"
					class="show-mode-btn"
					class:active={viewMode === 'packages'}
					onclick={() => (viewMode = 'packages')}
				>{msg.doc_review_report_by_packages()}</button>
				<button
					type="button"
					class="show-mode-btn"
					class:active={viewMode === 'severity'}
					onclick={() => (viewMode = 'severity')}
				>{msg.doc_review_report_by_severity()}</button>
				<div class="show-mode-sep"></div>
				<button
					type="button"
					class="show-mode-btn action-btn"
					disabled={correcting}
					onclick={onCorrectionReport}
				>{correcting ? msg.doc_review_report_generating() : msg.doc_review_report_generate_change_report()}</button>
				<button
					type="button"
					class="show-mode-btn action-btn"
					disabled={regenerating}
					onclick={onRegenerate}
				>{regenerating ? msg.doc_review_report_regenerating() : msg.doc_review_report_re_generate_review_report()}</button>
			</div>
			</div>

			<div class="left-body scroll-list">
			{#snippet findingRow(f: FindingItem)}
				<div
					class="finding"
					class:active={activeKey === String(f.id)}
					class:resolved={f.review_status === 'fixed' ||
						f.review_status === 'accepted' ||
						f.review_status === 'corrected'}
					style="border-left-color:{sevColor(f.severity)};"
				>
					<button
						type="button"
						class="finding-body"
						onclick={() => onFocusFinding(f)}
						title={f.location ? msg.doc_review_report_jump_to_line({ location: f.location }) : ''}
					>
						<div class="finding-head">
							<span class="finding-id">#{f.id}</span>
							<strong>{f.aspect === 'compliance' ? readableActivityLabel(f.title) : f.title}</strong>
							<span class="sev" style="color:{sevColor(f.severity)};">[{f.severity}]</span>
							<span class="badge">{f.aspect}</span>
							{#if f.review_status === 'fixed'}
								<span class="status-chip chip-fixed">{msg.doc_review_report_fixed()}</span>
							{:else if f.review_status === 'accepted'}
								<span class="status-chip accepted">{msg.doc_review_report_accepted()}</span>
							{:else if f.review_status === 'corrected'}
								<span class="status-chip corrected">{msg.doc_review_report_corrected()}</span>
							{/if}
						</div>
						{#if f.description}<p class="finding-desc">{f.description}</p>{/if}
						{#if f.suggestion}<p class="finding-sug"><em>{msg.doc_review_report_suggestion()}</em> {f.suggestion}</p>{/if}
						{#if f.counts}<p class="finding-loc">{complianceCountsText(f)}</p>{/if}
						<p class="finding-loc">{msg.doc_review_report_confidence({ value: Math.round(f.confidence * 100) })}</p>
						{#if f.location}<p class="finding-loc">{msg.doc_review_report_location({ location: f.location })}</p>{/if}
					</button>

					<div class="finding-actions">
						<button class="act" disabled={busyId === f.id} onclick={() => onAutoFix(f)} title={msg.doc_review_report_fix_the_offending_line_s()}>{msg.doc_review_report_llm_auto_fix()}</button>
						<button class="act" disabled={busyId === f.id} onclick={() => (editFindingId = f.id)} title={msg.doc_review_report_open_the_find_replace_editor()}>{msg.doc_review_report_edit_tool()}</button>
						<button class="act danger" disabled={busyId === f.id} onclick={() => onDelete(f)} title={msg.doc_review_report_remove_this_finding_from_the()}>{msg.doc_review_report_delete()}</button>
						{#if pendingConfirm?.id === f.id}
							<span class="finding-loc">{msg.doc_review_report_translate_to({ language: pendingConfirm.language })}</span>
							<button class="act" onclick={() => confirmFindingTranslate(f)}>{msg.doc_review_report_translate()}</button>
							<button class="act" onclick={cancelFindingTranslate}>{msg.doc_review_report_cancel()}</button>
						{:else}
							<label class="language-picker">
								<select
									value={findingLanguage[f.id] ?? defaultLanguage}
									disabled={translatingId === f.id}
									onchange={(e) => handleFindingLanguageChange(f, (e.target as HTMLSelectElement).value)}
								>
									{#each supportedLanguages as lang (lang)}
										<option value={lang}>{lang}</option>
									{/each}
								</select>
							</label>
						{/if}
						<button class="act" disabled={busyId === f.id} onclick={() => onAccept(f)} title={msg.doc_review_report_keep_as_is_take_no()}>{msg.doc_review_report_accept()}</button>
					</div>
				</div>
			{/snippet}

			{#if viewMode === 'all'}
				{#each flatFindings as f (f.id)}
					{@render findingRow(f)}
				{/each}
			{:else if viewMode === 'packages'}
				{#each livePassGroups as group (group.pass)}
					<div class="package">
						<button
							type="button"
							class="package-head"
							aria-expanded={isPackageExpanded(group.pass)}
							onclick={() => togglePackage(group.pass)}
						>
							<span class="chevron" class:open={isPackageExpanded(group.pass)}>▶</span>
							<span class="package-title">{group.label}</span>
							<span class="package-count">{group.count}</span>
						</button>

						{#if isPackageExpanded(group.pass)}
							<div class="package-body">
								{#each group.reviewers as rv (rv.aspect)}
									{@const rkey = reviewerKey(group.pass, rv.aspect)}
									<div class="reviewer">
										<button
											type="button"
											class="reviewer-head"
											aria-expanded={isReviewerExpanded(rkey)}
											aria-busy={busyReviewer === rkey || (rv.aspect === 'compliance' && complianceLoading)}
											onclick={() => onFocusReviewer(group.pass, rv.aspect, rv.items)}
											title={msg.doc_review_report_highlight_all_findings_in_this({ itemsCount: rv.items.length })}
										>
											<span class="chevron sub" class:open={isReviewerExpanded(rkey)}>▶</span>
											<span class="reviewer-title">{reviewerLabel(rv.aspect)}</span>
											{#if busyReviewer === rkey || (rv.aspect === 'compliance' && complianceLoading)}
												<LoaderCircleIcon size={14} class="reviewer-spin" aria-label={msg.doc_review_report_loading_findings()} />
											{/if}
											<span class="reviewer-count">{rv.items.length}</span>
										</button>

										{#if isReviewerExpanded(rkey)}
											<div class="reviewer-body">
												{#if rv.aspect === 'compliance'}
													{#each visibleComplianceRows as f (f.id)}
														{@render findingRow(f)}
													{/each}
													{#if complianceLoading}
														<p class="finding-loc loading-row">
															<LoaderCircleIcon size={13} class="reviewer-spin" />
															{msg.doc_review_report_loading_findings()}
														</p>
													{:else if complianceCursor}
														<button type="button" class="act load-more" onclick={() => loadCompliancePage(false)}>
															{msg.doc_review_report_load_more({ shown: complianceRows.length, total: complianceTotal })}
														</button>
													{/if}
												{:else}
													{#each rv.items as f (f.id)}
														{@render findingRow(f)}
													{/each}
												{/if}
											</div>
										{/if}
									</div>
								{/each}
							</div>
						{/if}
					</div>
				{/each}
			{:else}
				{#each severityGroups as sevGroup (sevGroup.severity)}
					<div class="package">
						<button
							type="button"
							class="package-head"
							aria-expanded={isSeverityExpanded(sevGroup.severity)}
							onclick={() => onFocusSeverity(sevGroup)}
							title={msg.doc_review_report_highlight_all_findings_in_this_2({ findingsCount: sevGroup.findings.length })}
						>
							<span class="chevron" class:open={isSeverityExpanded(sevGroup.severity)}>▶</span>
							<span class="sev-dot" style="color:{sevColor(sevGroup.severity)};">●</span>
							<span class="package-title">{sevGroup.label}</span>
							<span class="package-count">{sevGroup.findings.length}</span>
						</button>

						{#if isSeverityExpanded(sevGroup.severity)}
							<div class="package-body">
								{#each sevGroup.findings as f (f.id)}
									{@render findingRow(f)}
								{/each}
							</div>
						{/if}
					</div>
				{/each}
			{/if}

			{#if ((viewMode === 'packages' && livePassGroups.length === 0) || (viewMode === 'severity' && severityGroups.length === 0) || (viewMode === 'all' && flatFindings.length === 0)) && findings.length > 0}
				<p class="body-text">{msg.doc_review_report_all_findings_have_been_deleted()}</p>
			{/if}
			</div>
		{/if}
	</section>

	<!-- Splitter -->
	<div
		class="splitter"
		role="separator"
		aria-orientation="vertical"
		tabindex="-1"
		onpointerdown={startDrag}
		onpointermove={onDrag}
		onpointerup={endDrag}
		onpointercancel={endDrag}
	></div>

	<!-- RIGHT: Document Structure (line list + PDF) -->
	<section class="right-panel" class:split={referencedDoc != null}>
		{#if inputRecordId != null && zoomReady}
			<div class="viewer-pane" class:reviewed-pane={referencedDoc != null}>
				{#if referencedDoc}
					<div class="referenced-head">
						<span class="referenced-title">{msg.doc_structure_reviewed_document()}</span>
					</div>
				{/if}
				<DocStructureView bind:this={structureView} darkMode={dark} lockedRecordId={inputRecordId} hideSidebar
					initialZoom={reviewedZoom}
					onZoomChange={(z) => saveZoom({ reviewed: z })}
				/>
			</div>
			{#if referencedDoc}
				<div class="viewer-pane referenced-pane">
					<div class="referenced-head">
						<span class="referenced-title">{msg.doc_review_report_referenced_document()}</span>
						<button
							type="button"
							class="referenced-close"
							onclick={() => (referencedDoc = null)}
							title={msg.doc_review_report_close_referenced_document()}
							aria-label={msg.doc_review_report_close_referenced_document()}
						><XIcon style="width:14px; height:14px;" /></button>
					</div>
					{#key referencedDoc.key}
						<DocStructureView
							darkMode={dark}
							lockedRecordId={referencedDoc.recordId}
							focusLines={referencedDoc.lines}
							referenceOnly
							hideSidebar
							initialZoom={referencedZoom}
							onZoomChange={(z) => {
								referencedZoom = z;
								saveZoom({ referenced: z });
							}}
						/>
					{/key}
				</div>
			{/if}
		{:else if !loading && inputRecordId == null}
			<div class="state">{msg.doc_review_report_no_source_document_linked_to()}</div>
		{/if}
	</section>
	{#if !embedded}
		<aside class="standalone-shelf">
			{@render reportPanel()}
		</aside>
	{/if}
</div>

{#if toast}
	<div class="toast {toast.kind}">{toast.text}</div>
{/if}

{#if editFindingId != null}
	<EditToolDialog
		findingId={editFindingId}
		reason={findings.find((f) => f.id === editFindingId)?.description ?? ''}
		suggestion={findings.find((f) => f.id === editFindingId)?.suggestion ?? ''}
		{dark}
		onsaved={onEditSaved}
		onsavedandhide={onEditSavedAndHide}
		oncancel={() => (editFindingId = null)}
	/>
{/if}

{#if autoFixFinding != null}
	<LlmAutoFixDialog
		finding={autoFixFinding}
		{dark}
		onsaved={onAutoFixSaved}
		oncancel={() => (autoFixFinding = null)}
	/>
{/if}

<style>
	.report-shelf {
		color: var(--text-primary);
		overflow-wrap: anywhere;
	}
	.standalone-shelf {
		flex: 0 0 min(360px, 30%);
		min-width: 0;
		padding: 1rem;
		overflow-y: auto;
		border-left: 1px solid var(--border);
		box-sizing: border-box;
	}
	.report-tabs {
		display: flex;
		flex-wrap: wrap;
		gap: 0.25rem;
		border-bottom: 1px solid var(--border);
		margin-bottom: 1rem;
	}
	.report-tabs button {
		padding: 0.5rem 0.65rem;
		background: transparent;
		border: 0;
		border-bottom: 2px solid transparent;
		color: var(--text-secondary);
		font: inherit;
		font-size: 0.82rem;
		cursor: pointer;
	}
	.report-tabs button.active {
		border-bottom-color: var(--accent);
		color: var(--accent);
		font-weight: 600;
	}
	.report-tabs button:focus-visible {
		outline: 2px solid var(--accent);
		outline-offset: -2px;
	}

	.report-page {
		display: flex;
		height: 100%;
		width: 100%;
		overflow: hidden;
		background: var(--page-bg);
		color: var(--text-primary);
		font-family: system-ui, -apple-system, 'Segoe UI', Roboto, sans-serif;
	}
	.left-panel {
		height: 100%;
		overflow: hidden;
		box-sizing: border-box;
		flex: 0 0 auto;
		min-width: 0;
		display: flex;
		flex-direction: column;
	}
	.left-header {
		flex: 0 0 auto;
		padding: 1.5rem 1.75rem 0;
	}
	.left-body {
		flex: 1 1 auto;
		overflow-y: auto;
		overflow-x: hidden;
		padding: 0 1.75rem 1.5rem;
	}
	.right-panel {
		flex: 1 1 0;
		height: 100%;
		min-width: 0;
		overflow: hidden;
		display: flex;
	}
	.viewer-pane {
		flex: 1 1 0;
		min-width: 0;
		height: 100%;
		overflow: hidden;
	}
	.right-panel.split .viewer-pane + .viewer-pane {
		border-left: 2px solid var(--border);
	}
	.referenced-pane,
	.reviewed-pane {
		display: flex;
		flex-direction: column;
	}
	.referenced-pane > :global(:last-child),
	.reviewed-pane > :global(:last-child) {
		flex: 1 1 0;
		min-height: 0;
	}
	.referenced-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		box-sizing: border-box;
		height: 2rem;
		flex: 0 0 auto;
		padding: 0 0.6rem;
		border-bottom: 1px solid var(--border);
		font-size: 0.78rem;
	}
	.referenced-title {
		font-weight: 600;
	}
	.referenced-close {
		background: transparent;
		border: none;
		cursor: pointer;
		font-size: 1rem;
		line-height: 1;
		color: inherit;
	}
	.splitter {
		flex: 0 0 6px;
		cursor: col-resize;
		background: var(--border);
		transition: background 0.15s;
	}
	.splitter:hover {
		background: var(--accent);
	}
	.state {
		padding: 2rem;
		color: var(--text-secondary);
	}
	.state.error {
		color: #dc2626;
	}
	.title-row {
		display: flex;
		align-items: flex-start;
		justify-content: space-between;
		gap: 0.75rem;
		border-bottom: 2px solid var(--accent);
		margin-bottom: 0.5rem;
		padding-bottom: 0.5rem;
	}
	.report-title {
		margin: 0;
		font-size: 1.5rem;
	}
	.title-row .report-title {
		border-bottom: none;
		padding-bottom: 0;
	}
	.language-picker {
		display: inline-flex;
		align-items: center;
		gap: 0.45rem;
		color: var(--text-secondary);
		font-size: 0.82rem;
		white-space: nowrap;
	}
	.language-picker select {
		min-width: 4.5rem;
		border: 1px solid var(--border);
		border-radius: 6px;
		background: var(--card-bg);
		color: var(--text-primary);
		padding: 0.28rem 0.5rem;
		font: inherit;
	}
	.language-picker select:disabled {
		opacity: 0.6;
	}
	.meta {
		color: var(--text-muted);
		font-size: 0.85rem;
		line-height: 1.5;
	}
	h2 {
		margin-top: 1.75rem;
		font-size: 1.1rem;
		color: var(--accent);
	}
	h3 {
		font-size: 0.95rem;
		color: var(--text-secondary);
	}
	.body-text {
		font-size: 0.9rem;
		line-height: 1.55;
		color: var(--text-primary);
	}
	.assessment {
		display: inline-block;
		padding: 0.15rem 0.6rem;
		border-radius: 4px;
		font-weight: 600;
		font-size: 0.8rem;
		background: var(--accent-tint);
		color: var(--accent);
	}
	.top-findings {
		font-size: 0.9rem;
		color: var(--text-primary);
	}
	.summary-cards {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 0.75rem;
		margin: 1rem 0;
	}
	.summary-card {
		flex: 1;
		text-align: center;
		background: var(--card-bg);
		border: 1px solid var(--border);
		border-radius: 8px;
		padding: 0.75rem 0.5rem;
	}
	.summary-card .count {
		font-size: 1.5rem;
		font-weight: 700;
	}
	.summary-card .label {
		font-size: 0.7rem;
		color: var(--text-muted);
		text-transform: uppercase;
		letter-spacing: 0.04em;
	}
	.package {
		margin: 0.6rem 0;
	}
	.package-head {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		width: 100%;
		text-align: left;
		background: var(--card-bg);
		border: 1px solid var(--border);
		border-radius: 8px;
		padding: 0.6rem 0.85rem;
		cursor: pointer;
		color: var(--accent);
		font: inherit;
		font-size: 1.05rem;
		font-weight: 600;
		transition: border-color 0.15s;
	}
	.package-head:hover {
		border-color: var(--accent);
	}
	.chevron {
		flex: 0 0 auto;
		font-size: 0.7rem;
		color: var(--text-secondary);
		transition: transform 0.15s;
	}
	.chevron.open {
		transform: rotate(90deg);
	}
	.package-title {
		flex: 1 1 auto;
		min-width: 0;
	}
	.package-count {
		flex: 0 0 auto;
		font-size: 0.72rem;
		font-weight: 600;
		color: var(--text-secondary);
		background: var(--accent-tint);
		border-radius: 999px;
		padding: 0.1rem 0.55rem;
	}
	.package-body {
		padding: 0.25rem 0 0.25rem 0.75rem;
		padding-right: 0.45rem;
		margin-top: 0.35rem;
	}
	.reviewer {
		margin: 0.4rem 0;
	}
	.reviewer-head {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		width: 100%;
		text-align: left;
		background: var(--card-bg);
		border: 1px solid var(--border);
		border-radius: 7px;
		padding: 0.4rem 0.7rem;
		cursor: pointer;
		color: var(--text-secondary);
		font: inherit;
		font-size: 0.9rem;
		font-weight: 600;
		transition: border-color 0.15s, color 0.15s;
	}
	.reviewer-head:hover {
		border-color: var(--accent);
		color: var(--accent);
	}
	.chevron.sub {
		font-size: 0.62rem;
	}
	.reviewer-title {
		flex: 1 1 auto;
		min-width: 0;
	}
	:global(.reviewer-spin) {
		flex: 0 0 auto;
		color: var(--accent);
		animation: reviewer-spin 0.9s linear infinite;
	}
	@keyframes reviewer-spin {
		to {
			transform: rotate(360deg);
		}
	}
	.loading-row {
		display: flex;
		align-items: center;
		gap: 0.4rem;
	}
	.reviewer-count {
		flex: 0 0 auto;
		font-size: 0.68rem;
		font-weight: 600;
		color: var(--text-muted);
		background: var(--accent-tint);
		border-radius: 999px;
		padding: 0.08rem 0.5rem;
	}
	.reviewer-body {
		padding-left: 0.6rem;
		padding-right: 0.4rem;
		border-left: 2px solid var(--border);
		margin: 0.3rem 0 0.3rem 0.45rem;
	}
	/* Scrollbar matched to the Document Structure LINES list. */
	.scroll-list {
		scrollbar-width: thin;
		scrollbar-color: var(--scroll-thumb) transparent;
	}
	.scroll-list::-webkit-scrollbar {
		width: 6px;
	}
	.scroll-list::-webkit-scrollbar-thumb {
		background: var(--scroll-thumb);
		border-radius: 999px;
	}
	.scroll-list::-webkit-scrollbar-track {
		background: transparent;
	}
	.finding {
		background: var(--card-bg);
		border: 1px solid var(--border);
		border-left: 4px solid var(--border);
		border-radius: 8px;
		margin: 0.6rem 0;
		transition: border-color 0.15s, box-shadow 0.15s, background-color 0.15s;
	}
	.reviewer-body .finding:first-child {
		margin-top: 0;
	}
	.finding:hover {
		border-color: var(--accent);
	}
	.finding.active {
		background: var(--card-active-bg);
		box-shadow: 0 0 0 2px var(--accent);
	}
	.finding.resolved {
		opacity: 0.7;
	}
	.finding-body {
		display: block;
		width: 100%;
		text-align: left;
		background: transparent;
		border: none;
		padding: 0.85rem 1rem 0.5rem;
		cursor: pointer;
		color: inherit;
		font: inherit;
	}
	.finding-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.4rem;
		padding: 0 1rem 0.75rem;
	}
	.act {
		padding: 0.32rem 0.7rem;
		border: 1px solid var(--border);
		border-radius: 6px;
		background: var(--card-bg);
		color: var(--text-primary);
		font: inherit;
		font-size: 0.76rem;
		cursor: pointer;
		transition: background 0.15s, border-color 0.15s, opacity 0.15s;
	}
	.act.load-more {
		margin: 0.4rem 0 0.6rem 0.75rem;
	}
	.act:hover:not(:disabled) {
		border-color: var(--accent);
		color: var(--accent);
	}
	.act.danger:hover:not(:disabled) {
		border-color: #dc2626;
		color: #dc2626;
	}
	.act:disabled {
		opacity: 0.5;
		cursor: not-allowed;
	}
	.status-chip {
		display: inline-block;
		padding: 0.1rem 0.5rem;
		border-radius: 999px;
		font-size: 0.68rem;
		font-weight: 600;
	}
	.status-chip.chip-fixed {
		background: rgba(16, 185, 129, 0.18);
		color: #10b981;
	}
	.status-chip.accepted {
		background: var(--accent-tint);
		color: var(--accent);
	}
	.status-chip.corrected {
		background: rgba(15, 118, 110, 0.18);
		color: #0f766e;
	}
	.show-mode-bar {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 0.4rem;
		margin: 0.75rem 0 0.5rem;
	}
	.show-mode-sep {
		width: 1px;
		height: 1.25rem;
		background: var(--border);
		margin: 0 0.15rem;
		flex: 0 0 auto;
	}
	.show-mode-btn {
		padding: 0.3rem 0.75rem;
		border: 1px solid var(--border);
		border-radius: 6px;
		background: transparent;
		color: var(--text-secondary);
		font: inherit;
		font-size: 0.78rem;
		cursor: pointer;
		transition: background 0.15s, border-color 0.15s, color 0.15s;
		white-space: nowrap;
	}
	.show-mode-btn:hover:not(:disabled) {
		border-color: var(--accent);
		color: var(--accent);
	}
	.show-mode-btn.active {
		background: var(--accent-tint);
		border-color: var(--accent);
		color: var(--accent);
		font-weight: 600;
	}
	.show-mode-btn.action-btn {
		background: var(--accent);
		border-color: var(--accent);
		color: #fff;
		font-weight: 600;
	}
	.show-mode-btn.action-btn:hover:not(:disabled) {
		opacity: 0.88;
		color: #fff;
	}
	.show-mode-btn:disabled {
		opacity: 0.55;
		cursor: not-allowed;
	}
	.toast {
		position: fixed;
		bottom: 1.25rem;
		left: 50%;
		transform: translateX(-50%);
		z-index: 1100;
		padding: 0.6rem 1rem;
		border-radius: 8px;
		font-size: 0.85rem;
		color: #fff;
		box-shadow: 0 8px 28px rgba(0, 0, 0, 0.35);
		max-width: min(640px, 92vw);
	}
	.toast.info {
		background: #4f46e5;
	}
	.toast.warn {
		background: #b45309;
	}
	.toast.error {
		background: #b91c1c;
	}
	.finding-head {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		flex-wrap: wrap;
	}
	.finding-id {
		flex: 0 0 auto;
		font-size: 0.68rem;
		font-family: monospace;
		color: var(--text-muted);
		background: var(--accent-tint);
		border-radius: 4px;
		padding: 0.1rem 0.4rem;
		letter-spacing: 0.02em;
	}
	.finding-head strong {
		font-size: 0.92rem;
		min-width: 0;
		white-space: normal;
		overflow-wrap: anywhere;
	}
	.sev {
		font-weight: 600;
		font-size: 0.8rem;
	}
	.badge {
		display: inline-block;
		padding: 0.1rem 0.5rem;
		border-radius: 999px;
		font-size: 0.7rem;
		background: var(--accent-tint);
		color: var(--text-secondary);
	}
	.finding-desc {
		margin: 0.5rem 0 0;
		font-size: 0.86rem;
		line-height: 1.5;
		color: var(--text-secondary);
	}
	.finding-sug {
		margin: 0.4rem 0 0;
		font-size: 0.84rem;
		color: var(--text-primary);
	}
	.finding-loc {
		margin: 0.4rem 0 0;
		font-size: 0.78rem;
		color: var(--text-muted);
	}
</style>
