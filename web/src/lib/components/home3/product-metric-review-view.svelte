<script lang="ts">
	import { onMount, untrack, tick } from 'svelte';
	import { groupStandardMetrics, normalizeStandardOrder, moveStandardCategory, type StandardCategory } from './product-review-standards';
	import { browser } from '$app/environment';
	import { m } from '$lib/paraglide/messages.js';
	import { getLocale } from '$lib/paraglide/runtime';
	import {
		AlertTriangle,
		ChevronDown,
		ChevronRight,
		CircleDot,
		Download,
		FileText,
		FolderTree,
		GripVertical,
		Layers,
		PanelLeftClose,
		PanelLeftOpen,
		Pencil,
		Plus,
		RefreshCw,
		Trash2
	} from '@lucide/svelte';
	import {
		acceptNode,
		addNode,
		deleteNode,
		getProfile,
		getReview,
		getRun,
		getMetricDetail,
		getObjectNames,
		getRunDocuments,
		getRunResults,
		listAspects,
		needsReconcileReview,
		rejectNode,
		resolveProfileNodeGrounding,
		searchGroundingCandidates,
		rerunReview,
		runExportUrl,
		setProfileDrawing,
		updateNode,
		type MetricDetail,
		type Profile,
		type ProfileNode,
		type ResultRow,
		type ReviewRun,
		type ScopedDocument
	} from '$lib/services/productMetricReviewService';
	import {
		composeDrawingPrompt,
		generateProductDrawing,
		ignoreProductDrawing,
		keepProductDrawing,
		pendingProductDrawingContentUrl,
		productDrawingContentUrl,
		type PendingProductDrawing
	} from '$lib/services/productDrawingService';
	import {
		getKbInput,
		getRawLines,
		getKbFrontendConfig,
		listKbMetrics,
		type KbInputRecord,
		type KbMetricRecord,
		type RawLine
	} from '$lib/services/kbService';
	import {
		buildLineNumToPage,
		buildMetricGroupAttrs,
		normalizeMetricSpans,
		type AttrDef
	} from './metric-detail-groups';
	import PdfViewWindow from './pdf-view-window.svelte';
	import MetricInfoCard from './metric-info-card.svelte';
	import ObjectGroundingResolver from '$lib/components/shared-ui/object-grounding-resolver.svelte';
	import type { GroundingItem, GroundingInput } from '$lib/components/shared-ui/object-grounding-types';
	import type { PdfPageViewport } from './shared-pdf-viewer.svelte';

	// `embedded`/`onBack`: rendered inside content-panel.svelte's app shell —
	// hide our own header (the shell already supplies breadcrumb/topbar) and
	// offer a way back to the intake view instead of relying on the browser's
	// Back button, which would leave the shell entirely.
	let {
		darkMode = false,
		embedded = false,
		initialRunId = null,
		onBack
	}: {
		darkMode?: boolean;
		embedded?: boolean;
		initialRunId?: number | null;
		onBack?: () => void;
	} = $props();

	// ── url params ────────────────────────────────────────────────────────────
	function param(name: string): string {
		if (typeof window === 'undefined') return '';
		return new URLSearchParams(window.location.search).get(name) ?? '';
	}
	let runIdInput = $state(untrack(() => (initialRunId ? String(initialRunId) : param('run'))));
	let runId = $state<number | null>(untrack(() => initialRunId ?? (param('run') ? Number(param('run')) : null)));

	// ── loaded state ──────────────────────────────────────────────────────────
	let loading = $state(false);
	let error = $state('');
	let run = $state<ReviewRun | null>(null);
	let profileId = $state<number | null>(null);
	let profileVersion = $state<number | null>(null);
	let currentProfileVersion = $state<number | null>(null);
	let profileName = $state('');
	let profile = $state<Profile | null>(null);
	let nodes = $state<ProfileNode[]>([]);
	const ungroundedItems: GroundingItem[] = $derived(nodes
		.filter((node) => (node.node_kind === 'module' || node.node_kind === 'part') && node.status !== 'rejected'
			&& (!node.grounding || node.grounding === 'ungrounded'))
		.map((node) => ({ id: String(node.id), label: displayNodeLabel(node), name: node.label,
			nameEN: node.label_en, nameZH: node.label, kind: enumLabel(node.node_kind),
			aliases: node.aliases, description: node.rationale,
			details: [
				{ label: m.grounding_parent(), value: nodes.find((parent) => parent.id === node.parent_node_id)?.label ?? '—' },
				{ label: m.grounding_source_refs(), value: JSON.stringify(node.source_refs ?? []) }
			] })));

	async function resolveGrounding(item: GroundingItem, input: GroundingInput) {
		if (!profileId) throw new Error(m.grounding_save_failed());
		try {
			const result = await resolveProfileNodeGrounding(profileId, Number(item.id), input);
			nodes = nodes.map((node) => String(node.id) === item.id
				? { ...node, ...(input.concept_id ? { grounding: 'keyword_concept' as const, concept_id: input.concept_id }
					: input.term_id ? { grounding: 'ontology_term' as const, term_id: input.term_id }
					: { grounding: 'object_node' as const, object_id: result.object_id }) } : node);
			await reloadNodesAndResults();
		} catch (e) {
			const code = (e as { code?: string }).code;
			throw new Error(code === 'duplicate' ? m.grounding_error_duplicate()
				: code === 'stale' || code === 'missing' ? m.grounding_error_stale()
				: code === 'object' ? m.grounding_error_object() : m.grounding_save_failed());
		}
	}

	async function searchGrounding(query: string, item: GroundingItem) {
		if (!profileId) throw new Error(m.grounding_search_failed());
		return searchGroundingCandidates(profileId, query, Number(item.id));
	}

	async function openGrounding() {
		tab = 'ground';
		if (profileId) {
			try { nodes = (await getProfile(profileId)).nodes; }
			catch { error = m.grounding_save_failed(); }
		}
	}
	let aspectNames = $state<Record<string, string>>({});
	$effect(() => {
		const locale = getLocale();
		let active = true;
		void listAspects(locale).then(({ aspects }) => {
			if (active) aspectNames = Object.fromEntries(aspects.map((a) => [a.aspect_key, a.name]));
		}).catch(() => { if (active) aspectNames = {}; });
		return () => { active = false; };
	});

	function displayNodeLabel(node: ProfileNode): string {
		if (node.node_kind === 'aspect' && aspectNames[node.aspect_key]) return aspectNames[node.aspect_key];
		return getLocale() === 'en' ? node.label_en || node.label : node.label;
	}

	function enumLabel(value: string): string {
		const labels: Record<string, () => string> = {
			product: m.pmr_label_product, module: m.product_metric_review_module,
			part: m.product_metric_review_part, aspect: m.product_metric_review_aspect,
			direct: m.product_metric_review_direct, document_scope: m.product_metric_review_document_scope,
			document_first: m.product_metric_review_document_first, metric: m.pmr_label_metric,
			llm_proposed: m.pmr_label_llm, graph_expanded: m.pmr_label_graph, user_added: m.pmr_label_user,
			pending: m.pmr_intake_history_status_pending, running: m.pmr_intake_history_status_running,
			completed: m.pmr_intake_history_status_completed, failed: m.pmr_intake_history_status_failed,
			object_node: m.pmr_label_object_node, keyword_concept: m.pmr_label_keyword_concept,
			ontology_term: m.pmr_label_ontology_term, ungrounded: m.pmr_label_ungrounded,
			ambiguous: m.pmr_label_ambiguous, pending_review: m.pmr_label_pending_review,
			target: m.pmr_label_target, number: m.pmr_label_number, exact: m.pmr_label_exact
		};
		return labels[value]?.() ?? value;
	}
	let results = $state<ResultRow[]>([]);
	let scopedDocs = $state<ScopedDocument[]>([]);

	// ── ui state ──────────────────────────────────────────────────────────────
	let tab = $state<'results' | 'report' | 'ground'>('results');
	let selectedNodeId = $state<number | null>(null);
	let tierFilter = $state<'' | 'direct' | 'part' | 'aspect' | 'document_scope'>('');
	let pathFilter = $state<'' | 'document_first' | 'direct'>('');
	let docFilter = $state<number | null>(null);
	let textFilter = $state('');
	let showDocumentScope = $state(false);
	let collapsed = $state<Record<number, boolean>>({});
	let addingUnder = $state<number | null>(null);
	let newLabel = $state('');
	let newKind = $state<'module' | 'part'>('part');
	let editingNode = $state<number | null>(null);
	let editLabel = $state('');
	let busyNode = $state<number | null>(null);

	// ── resizable layout (results tab) — drag handles between the
	// scope-tree / results / metric-details panes, sizes persisted per
	// browser (spec: product-review-results-layout; pattern mirrors
	// metric-ontology-explorer/panel-shell.svelte's splitter) ─────────────────
	// detailW = whole right-hand pane (PDF + metric details); attrsW = the metric-details
	// panel inside it, to the right of the PDF.
	type ReviewLayout = {
		scopeW: number;
		headerH: number;
		detailW: number;
		attrsW: number;
		scopeCollapsed?: boolean;
	};
	const LAYOUT_KEY = 'pmr-review-layout';
	const LAYOUT_DEFAULTS: ReviewLayout = {
		scopeW: 320,
		headerH: 240,
		detailW: 760,
		attrsW: 320,
		scopeCollapsed: false
	};
	const HEADER_MIN = 160, HEADER_MAX = 600;
	const SCOPE_MIN = 240,
		SCOPE_MAX = 480;
	const SCOPE_RAIL = 40; // width of the scope tree when collapsed (toggle button only)
	const ATTRS_MIN = 240; // metric-details panel minimum width
	const PDF_MIN = 240; // PDF viewer minimum width inside the right-hand pane
	const DETAIL_MIN = ATTRS_MIN + PDF_MIN + 9; // right-hand pane minimum (9 = one SPLITTER)
	const MAIN_MIN = 240; // Entry list minimum width in px; the Entry list fills the remaining space
	const SPLITTER = 9; // width of one v-splitter handle

	function loadLayout(): ReviewLayout {
		if (!browser) return { ...LAYOUT_DEFAULTS };
		try {
			const raw = localStorage.getItem(LAYOUT_KEY);
			if (raw) {
				const p = JSON.parse(raw) as Partial<ReviewLayout>;
				return {
					scopeW: typeof p.scopeW === 'number' ? p.scopeW : LAYOUT_DEFAULTS.scopeW,
					headerH: typeof p.headerH === 'number' && Number.isFinite(p.headerH)
						? Math.max(HEADER_MIN, Math.min(HEADER_MAX, p.headerH)) : LAYOUT_DEFAULTS.headerH,
					detailW:
						typeof p.detailW === 'number' ? Math.max(DETAIL_MIN, p.detailW) : LAYOUT_DEFAULTS.detailW,
					attrsW: typeof p.attrsW === 'number' ? p.attrsW : LAYOUT_DEFAULTS.attrsW,
					scopeCollapsed: p.scopeCollapsed === true
				};
			}
		} catch {
			/* private mode / blocked / malformed — fall through to defaults */
		}
		return { ...LAYOUT_DEFAULTS };
	}

	let layout = $state<ReviewLayout>(loadLayout());
	let layoutEl: HTMLDivElement | null = $state(null);

	// Effective scope-tree width: the dragged width, or the narrow rail when collapsed.
	const scopeWidth = $derived(layout.scopeCollapsed ? SCOPE_RAIL : layout.scopeW);

	function toggleScopeCollapsed() {
		layout.scopeCollapsed = !layout.scopeCollapsed;
		persistLayout();
	}

	function persistLayout() {
		if (!browser) return;
		try {
			localStorage.setItem(LAYOUT_KEY, JSON.stringify(layout));
		} catch {
			/* ignore */
		}
	}

	const clamp = (v: number, lo: number, hi: number) => Math.max(lo, Math.min(hi, v));

	type ResizeKey = 'scopeW' | 'detailW' | 'attrsW' | 'headerH';
	let drag: { key: ResizeKey; startX: number; startY: number; startVal: number } | null = null;

	function startResize(e: PointerEvent, key: ResizeKey) {
		if (e.button !== 0) return;
		e.preventDefault();
		(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
		drag = { key, startX: e.clientX, startY: e.clientY, startVal: layout[key] };
		document.body.style.userSelect = 'none';
	}
	function moveResize(e: PointerEvent) {
		if (!drag) return;
		if (drag.key === 'headerH') {
			layout.headerH = clamp(drag.startVal + e.clientY - drag.startY, HEADER_MIN, HEADER_MAX);
			return;
		}
		if (!layoutEl) return;
		const W = layoutEl.clientWidth;
		if (drag.key === 'scopeW') {
			const rightWidth = tab === 'report' ? layout.attrsW : layout.detailW;
			const maxScope = Math.max(SCOPE_MIN, W - rightWidth - MAIN_MIN - 2 * SPLITTER);
			layout.scopeW = clamp(drag.startVal + (e.clientX - drag.startX), SCOPE_MIN, Math.min(SCOPE_MAX, maxScope));
		} else if (drag.key === 'detailW') {
			const maxDetail = Math.max(DETAIL_MIN, W - scopeWidth - MAIN_MIN - 2 * SPLITTER);
			layout.detailW = clamp(drag.startVal - (e.clientX - drag.startX), DETAIL_MIN, maxDetail);
			// keep the PDF at least PDF_MIN wide when the whole right-hand pane narrows
			layout.attrsW = Math.min(layout.attrsW, layout.detailW - PDF_MIN - SPLITTER);
		} else if (drag.key === 'attrsW') {
			// the splitter sits between the PDF (left) and the details panel (right)
			const maxAttrs = tab === 'report'
				? Math.max(ATTRS_MIN, W - scopeWidth - MAIN_MIN - 2 * SPLITTER)
				: layout.detailW - PDF_MIN - SPLITTER;
			layout.attrsW = clamp(drag.startVal - (e.clientX - drag.startX), ATTRS_MIN, maxAttrs);
		}
	}
	function endResize(e: PointerEvent) {
		if (!drag) return;
		try {
			(e.currentTarget as HTMLElement).releasePointerCapture(e.pointerId);
		} catch {
			/* ignore */
		}
		drag = null;
		document.body.style.userSelect = '';
		persistLayout();
	}

	function resizeHeaderWithKeyboard(e: KeyboardEvent) {
		const heights: Record<string, number> = {
			ArrowUp: layout.headerH - 10, ArrowDown: layout.headerH + 10,
			Home: HEADER_MIN, End: HEADER_MAX
		};
		if (!(e.key in heights)) return;
		e.preventDefault();
		layout.headerH = clamp(heights[e.key], HEADER_MIN, HEADER_MAX);
		persistLayout();
	}

	// ── product drawing (results tab) — generate/keep/ignore reuses the
	// existing System Admin "Generate 3D Product Drawings" flow; a kept
	// drawing is cached on the profile via drawing_id so it isn't regenerated
	// on every visit (spec: product-review-results-layout) ────────────────────
	let drawingId = $state<number | null>(null);
	$effect(() => {
		drawingId = profile?.drawing_id ?? null;
	});
	let drawingPrompt = $state('');
	let drawingPromptTouched = $state(false);
	let imageGenerationModels = $state(['Qwen', 'OpenAI']);
	let drawingModel = $state('Qwen');
	let pendingDrawing = $state<PendingProductDrawing | null>(null);
	let drawingGenerating = $state(false);
	let drawingBusy = $state(false);
	let drawingError = $state('');
	let showDrawingGenerator = $state(false);

	// part-tier scope-tree labels for this product, excluding anything the
	// reviewer has rejected — fed into the backend's exploded-view template
	// so the drawing prompt names this product's actual components instead
	// of a generic/mismatched part list.
	function drawingComponents(): string[] {
		return nodes
			.filter((n) => n.node_kind === 'part' && n.status !== 'rejected')
			.map((n) => n.label)
			.filter(Boolean)
			.slice(0, 15);
	}

	async function refreshDrawingPrompt() {
		if (!profile) return;
		try {
			const { prompt } = await composeDrawingPrompt(profileName || 'product', drawingComponents());
			drawingPrompt = prompt;
		} catch (e) {
			drawingError = e instanceof Error ? e.message : String(e);
		}
	}

	$effect(() => {
		if (profile && !drawingPromptTouched) {
			void refreshDrawingPrompt();
		}
	});

	async function generateDrawing() {
		if (!drawingPrompt.trim()) return;
		drawingGenerating = true;
		drawingError = '';
		try {
			pendingDrawing = await generateProductDrawing({
				name: profileName || 'Product',
				description: profile?.product_description ?? '',
				prompt: drawingPrompt.trim(),
				keywords: (profile?.keywords ?? []).join(', '),
				notes: profile?.notes ?? '',
				model: drawingModel
			});
		} catch (e) {
			drawingError = e instanceof Error ? e.message : String(e);
		} finally {
			drawingGenerating = false;
		}
	}

	async function keepDrawing() {
		if (!pendingDrawing || !profileId) return;
		drawingBusy = true;
		drawingError = '';
		try {
			const kept = await keepProductDrawing(pendingDrawing.token);
			if (kept.id) {
				await setProfileDrawing(profileId, kept.id);
				drawingId = kept.id;
				if (profile) profile.drawing_id = kept.id;
			}
			pendingDrawing = null;
			showDrawingGenerator = false;
		} catch (e) {
			drawingError = e instanceof Error ? e.message : String(e);
		} finally {
			drawingBusy = false;
		}
	}

	async function discardDrawing() {
		if (!pendingDrawing) return;
		drawingBusy = true;
		try {
			await ignoreProductDrawing(pendingDrawing.token);
		} catch {
			/* best-effort — the pending file also expires on its own */
		} finally {
			pendingDrawing = null;
			drawingBusy = false;
		}
	}

	function openRegenerate() {
		pendingDrawing = null;
		drawingError = '';
		drawingPromptTouched = false;
		void refreshDrawingPrompt();
		showDrawingGenerator = true;
	}

	// Full-details dialog — shows the same curated Metric/Metadata/Context/
	// Grounding/Reasoning fields as the Metrics workspace (metric-mgmt-view.svelte)
	// for the selected result's metric, in-place, without leaving this page.
	let showFullDetailsDialog = $state(false);
	let fullDetailsLoading = $state(false);
	let fullDetailsError = $state('');
	let fullDetailsMetric = $state<KbMetricRecord | null>(null);
	let fullDetailsRequestId = 0;

	function openFullDetails(r: ResultRow | null) {
		if (!r) return;
		showFullDetailsDialog = true;
		fullDetailsError = '';
		fullDetailsMetric = null;
		fullDetailsLoading = true;
		const requestId = ++fullDetailsRequestId;
		listKbMetrics(r.input_record_id)
			.then((res) => {
				if (requestId !== fullDetailsRequestId) return; // superseded
				const target = (res.results ?? []).find((metric) => metric.metric_id === r.artifact_id);
				if (!target) {
					fullDetailsError = m.pmr_full_details_not_found();
					return;
				}
				fullDetailsMetric = target;
			})
			.catch((e) => {
				if (requestId !== fullDetailsRequestId) return;
				fullDetailsError = e instanceof Error ? e.message : String(e);
			})
			.finally(() => {
				if (requestId === fullDetailsRequestId) fullDetailsLoading = false;
			});
	}

	// The source document's raw lines are already loaded for the selected
	// result (to jump/highlight the PDF); reuse them for the Grounding section
	// instead of fetching again.
	let fullDetailsRawLines = $derived.by(() =>
		fullDetailsMetric && detailInputId === fullDetailsMetric.input_record_id ? detailRawLines : []
	);
	let fullDetailsGroups = $derived.by(() => {
		const metric = fullDetailsMetric;
		if (!metric) return null;
		const lineNumToPage = buildLineNumToPage(fullDetailsRawLines);
		const lineByKey = new Map<string, RawLine>();
		for (const ln of fullDetailsRawLines) lineByKey.set(`${ln.page_number}:${ln.line_number}`, ln);
		const spans = normalizeMetricSpans(metric, lineNumToPage);
		return buildMetricGroupAttrs(metric, spans, lineByKey);
	});

	function attrRows(attrs: AttrDef[]): FlatRow[] {
		const rows: FlatRow[] = [];
		for (const a of attrs) {
			if (a.kind === 'lines' && a.hasValue) {
				rows.push({ key: a.label, value: null, depth: 0 });
				for (const entry of a.entries) {
					const key = entry.lineType ? `${entry.head} (${entry.lineType})` : entry.head;
					rows.push({ key, value: entry.content || '—', depth: 1 });
				}
			} else {
				rows.push({ key: a.label, value: a.hasValue ? a.value : '—', depth: 0 });
			}
		}
		return rows;
	}

	// ── metric-details panel (results tab, right column) — selecting a result
	// row loads its source document's raw lines once (cached per document, so
	// clicking between rows of the same document doesn't refetch), jumps the
	// PDF to the page containing the matched lines, and highlights them ───────
	let selectedResult = $state<ResultRow | null>(null);
	let detailInputId = $state<number | null>(null);
	let detailInput = $state<KbInputRecord | null>(null);
	let detailRawLines = $state<RawLine[]>([]);
	let detailLoading = $state(false);
	let detailError = $state('');
	let metricDetailId = $state<string | null>(null);
	let metricDetail = $state<MetricDetail | null>(null);
	let detailDocPage = $state(1);
	let detailPdfZoom = $state(0.5);
	let detailPdfNumPages = $state(0);
	let detailHighlightVersion = $state(0);

	// Full kb.metrics row of the selected result, for the Metric Info card floating
	// over the PDF. One listKbMetrics call per document, cached by document id.
	let infoMetric = $state<KbMetricRecord | null>(null);
	const metricsByDoc = new Map<number, Promise<KbMetricRecord[]>>();
	function loadInfoMetric(r: ResultRow) {
		infoMetric = null;
		let p = metricsByDoc.get(r.input_record_id);
		if (!p) {
			p = listKbMetrics(r.input_record_id).then((res) => res.results ?? []);
			p.catch(() => metricsByDoc.delete(r.input_record_id));
			metricsByDoc.set(r.input_record_id, p);
		}
		p.then((list) => {
			if (selectedResult?.artifact_id !== r.artifact_id) return; // superseded
			infoMetric = list.find((x) => x.metric_id === r.artifact_id) ?? null;
		}).catch(() => {});
	}

	// Must not depend on the page: the viewer re-renders every page when fileUrl
	// changes, and Prev/Next within one document should only scroll.
	let detailFileUrl = $derived(
		detailInput ? `/api/v1/kb/inputs/${detailInput.id}/file#zoom=page-width` : ''
	);
	let detailIsPdf = $derived((detailInput?.type ?? '').toLowerCase() === 'pdf');

	// source_line_spans is line-number spans only (e.g. "129", "117:119") —
	// same convention as kb.metrics.source_line_spans (metric-mgmt-view.svelte).
	function normalizeSpanLineNumbers(spans: unknown): number[] {
		if (!Array.isArray(spans)) return [];
		const out: number[] = [];
		for (const item of spans) {
			if (typeof item === 'number' && item > 0) {
				out.push(Math.trunc(item));
			} else if (typeof item === 'string') {
				const s = item.trim();
				const range = s.match(/^(\d+)\s*[:,-]\s*(\d+)$/);
				if (range) {
					const start = parseInt(range[1], 10);
					const end = parseInt(range[2], 10);
					for (let n = start; n <= end && n <= start + 200; n++) out.push(n);
				} else {
					const n = parseInt(s, 10);
					if (n > 0) out.push(n);
				}
			} else if (item && typeof item === 'object') {
				const obj = item as Record<string, unknown>;
				const l = obj.line_number ?? obj.line ?? obj.line_no ?? obj.lineNo;
				const n = typeof l === 'number' ? l : parseInt(String(l ?? ''), 10);
				if (Number.isFinite(n) && n > 0) out.push(n);
			}
		}
		return out;
	}

	function firstSpanPage(spans: unknown, lines: RawLine[]): number | null {
		const lineNums = normalizeSpanLineNumbers(spans);
		if (lineNums.length === 0) return null;
		const byLine = new Map<number, number>();
		for (const ln of lines) if (!byLine.has(ln.line_number)) byLine.set(ln.line_number, ln.page_number);
		for (const n of lineNums) {
			const p = byLine.get(n);
			if (p) return p;
		}
		return null;
	}

	let detailLineNumToPage = $derived.by(() => {
		const map = new Map<number, number>();
		for (const ln of detailRawLines) if (!map.has(ln.line_number)) map.set(ln.line_number, ln.page_number);
		return map;
	});
	let detailRawLineByKey = $derived.by(() => {
		const map = new Map<string, RawLine>();
		for (const ln of detailRawLines) map.set(`${ln.page_number}:${ln.line_number}`, ln);
		return map;
	});
	let detailSelectedLinesByPage = $derived.by(() => {
		const map = new Map<number, RawLine[]>();
		if (!selectedResult) return map;
		for (const lineNo of normalizeSpanLineNumbers(selectedResult.source_line_spans)) {
			const pageNo = detailLineNumToPage.get(lineNo);
			if (!pageNo) continue;
			const ln = detailRawLineByKey.get(`${pageNo}:${lineNo}`);
			if (ln && Array.isArray(ln.coords) && ln.coords.length >= 4) {
				const arr = map.get(pageNo) ?? [];
				arr.push(ln);
				map.set(pageNo, arr);
			}
		}
		return map;
	});

	async function selectResult(r: ResultRow) {
		selectedResult = r;
		detailHighlightVersion += 1;
		loadInfoMetric(r);
		detailError = '';
		if (metricDetailId !== r.artifact_id) {
			metricDetailId = r.artifact_id;
			metricDetail = null;
			getMetricDetail(r.artifact_id)
				.then((res) => {
					if (metricDetailId === r.artifact_id) metricDetail = res.metric;
				})
				.catch(() => {
					if (metricDetailId === r.artifact_id) metricDetail = null;
				});
		}
		if (detailInputId !== r.input_record_id) {
			detailInputId = r.input_record_id;
			detailInput = null;
			detailRawLines = [];
			detailLoading = true;
			const [inputRes, rawRes] = await Promise.all([
				getKbInput(r.input_record_id).catch(() => null),
				getRawLines(r.input_record_id).catch(() => null)
			]);
			if (detailInputId !== r.input_record_id) return; // superseded by a newer selection
			detailInput = inputRes?.record ?? null;
			detailRawLines = rawRes?.lines ?? [];
			if (!detailInput) detailError = m.pmr_detail_load_failed();
			detailLoading = false;
		}
		detailDocPage = firstSpanPage(r.source_line_spans, detailRawLines) ?? 1;
	}

	function renderResultHighlights(pageNo: number, viewport: PdfPageViewport, overlay: HTMLDivElement) {
		const HIGHLIGHT_EXPAND_TOP_PX = 2;
		const HIGHLIGHT_EXPAND_RIGHT_PX = 20;
		const lines = detailSelectedLinesByPage.get(pageNo) ?? [];
		const rects = lines.flatMap((ln) => {
			if (!Array.isArray(ln.coords) || ln.coords.length < 4) return [];
			const vx1 = (ln.coords[0] * viewport.width) / 1000,
				vy1 = (ln.coords[1] * viewport.height) / 1000,
				vx2 = (ln.coords[2] * viewport.width) / 1000,
				vy2 = (ln.coords[3] * viewport.height) / 1000;
			return [
				{
					lineNumber: ln.line_number,
					left: Math.min(vx1, vx2),
					top: Math.max(0, Math.min(vy1, vy2) - HIGHLIGHT_EXPAND_TOP_PX),
					rawBottom: Math.max(vy1, vy2),
					width: Math.abs(vx2 - vx1) + HIGHLIGHT_EXPAND_RIGHT_PX
				}
			];
		});
		for (let i = 0; i < rects.length; i += 1) {
			const rect = rects[i];
			const nextRect = rects[i + 1];
			const isContiguous = nextRect && nextRect.lineNumber === rect.lineNumber + 1;
			const bottom = isContiguous ? nextRect.top : rect.rawBottom;
			const height = Math.max(0, bottom - rect.top);
			if (rect.width < 1 || height < 1) continue;
			const mark = document.createElement('div');
			mark.className = 'pdf-highlight';
			mark.style.left = `${rect.left}px`;
			mark.style.top = `${rect.top}px`;
			mark.style.width = `${rect.width}px`;
			mark.style.height = `${height}px`;
			mark.title = `line ${rect.lineNumber}`;
			overlay.appendChild(mark);
		}
	}

	const staleVersion = $derived(
		profileVersion != null &&
			currentProfileVersion != null &&
			currentProfileVersion !== profileVersion
	);

	async function load() {
		if (!runId) return;
		loading = true;
		error = '';
		try {
			const r = await getRun(runId);
			run = r.run;
			const review = await getReview(r.run.request_id);
			profileId = review.request.profile_id;
			profileVersion = review.request.profile_version;
			const prof = await getProfile(profileId);
			profileName = prof.profile.name;
			currentProfileVersion = prof.profile.version;
			profile = prof.profile;
			nodes = prof.nodes;
			const [res, docs] = await Promise.all([
				getRunResults(runId),
				getRunDocuments(runId)
			]);
			results = res.results;
			scopedDocs = docs.documents;
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		} finally {
			loading = false;
		}
	}

	async function reloadNodesAndResults() {
		if (!profileId || !runId) return;
		try {
			const [prof, res] = await Promise.all([getProfile(profileId), getRunResults(runId)]);
			nodes = prof.nodes;
			currentProfileVersion = prof.profile.version;
			profile = prof.profile;
			results = res.results;
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
	}

	async function loadImageGenerationModels() {
		try {
			const config = await getKbFrontendConfig();
			if (config.image_generation_models.length > 0) {
				imageGenerationModels = config.image_generation_models;
				drawingModel = imageGenerationModels[0];
			}
		} catch {
			// Keep the built-in choices when frontend configuration is unavailable.
		}
	}

	onMount(() => {
		void load();
		void loadImageGenerationModels();
	});

	function openRun() {
		const n = Number(runIdInput);
		if (!Number.isFinite(n) || n <= 0) return;
		runId = n;
		if (typeof window !== 'undefined') {
			const u = new URL(window.location.href);
			u.searchParams.set('run', String(n));
			window.history.replaceState({}, '', u);
		}
		load();
	}

	async function doRerun() {
		if (!run) return;
		busyNode = -1;
		try {
			const out = await rerunReview(run.request_id);
			runId = out.run.id;
			runIdInput = String(out.run.id);
			if (typeof window !== 'undefined') {
				const u = new URL(window.location.href);
				u.searchParams.set('run', String(out.run.id));
				window.history.replaceState({}, '', u);
			}
			await load();
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		} finally {
			busyNode = null;
		}
	}

	// ── scope tree ────────────────────────────────────────────────────────────
	type TreeNode = ProfileNode & { children: TreeNode[] };
	const tree = $derived.by(() => {
		const byId = new Map<number, TreeNode>();
		for (const n of nodes) byId.set(n.id, { ...n, children: [] });
		const roots: TreeNode[] = [];
		for (const n of byId.values()) {
			if (n.parent_node_id != null && byId.has(n.parent_node_id)) {
				byId.get(n.parent_node_id)!.children.push(n);
			} else {
				roots.push(n);
			}
		}
		const kindRank: Record<string, number> = { product: 0, module: 1, part: 2, aspect: 3 };
		const sortRec = (list: TreeNode[]) => {
			list.sort(
				(a, b) => (kindRank[a.node_kind] ?? 9) - (kindRank[b.node_kind] ?? 9) || a.id - b.id
			);
			list.forEach((c) => sortRec(c.children));
		};
		sortRec(roots);
		return roots;
	});

	const coverageByNode = $derived.by(() => {
		const map = new Map<number, { artifacts: number; docs: number }>();
		const rep = run?.report_json as
			| { coverage?: { node_id: number; artifact_count: number; document_count: number }[] }
			| undefined;
		for (const c of rep?.coverage ?? [])
			map.set(c.node_id, { artifacts: c.artifact_count, docs: c.document_count });
		return map;
	});

	const nodeLabel = $derived.by(() => {
		const map = new Map<number, string>();
		for (const n of nodes) map.set(n.id, displayNodeLabel(n));
		return map;
	});

	const nodeObjectId = $derived.by(() => {
		const map = new Map<number, string>();
		for (const n of nodes) map.set(n.id, n.object_id);
		return map;
	});

	// object_id is a kb.object_nodes foreign key, not a display value — resolve
	// it to the object's canonical name whenever the node set changes.
	let objectName = $state<Map<string, string>>(new Map());
	$effect(() => {
		const ids = Array.from(new Set(nodes.map((n) => n.object_id).filter((id) => id)));
		if (ids.length === 0) {
			objectName = new Map();
			return;
		}
		getObjectNames(ids)
			.then((res) => {
				const map = new Map<string, string>();
				for (const o of res.objects) map.set(o.object_id, o.name || o.name_en || o.object_id);
				objectName = map;
			})
			.catch(() => {
				objectName = new Map();
			});
	});

	// ── results view ──────────────────────────────────────────────────────────
	const filtered = $derived.by(() => {
		const t = textFilter.trim().toLowerCase();
		return results.filter((r) => {
			if (selectedNodeId != null && r.node_id !== selectedNodeId) return false;
			if (tierFilter && r.tier !== tierFilter) return false;
			if (pathFilter && !r.paths.includes(pathFilter)) return false;
			if (docFilter != null && r.input_record_id !== docFilter) return false;
			if (
				t &&
				!`${r.primary_label} ${r.inclusion_reason} ${r.artifact_id}`.toLowerCase().includes(t)
			)
				return false;
			return true;
		});
	});

	const standardGroups = $derived(groupStandardMetrics(results.filter(
		(r) => selectedNodeId == null || r.node_id === selectedNodeId
	)));
	let reportWidth = $state(0);
	let reportElement: HTMLDivElement;
	const REPORT_ORDER_KEY = 'pmr-standard-list-order';
	function loadReportOrder() {
		if (!browser) return normalizeStandardOrder(null);
		try {
			// Carry forward the order saved by earlier versions in this tab.
			const saved = localStorage.getItem(REPORT_ORDER_KEY) ?? sessionStorage.getItem(REPORT_ORDER_KEY);
			const order = normalizeStandardOrder(JSON.parse(saved ?? 'null'));
			if (saved !== null) localStorage.setItem(REPORT_ORDER_KEY, JSON.stringify(order));
			return order;
		}
		catch { return normalizeStandardOrder(null); }
	}
	let reportOrder = $state<StandardCategory[]>(loadReportOrder());
	let listDrag = $state<{ category: StandardCategory; pointerId: number; x: number; y: number; active: boolean } | null>(null);
	let listDropTarget = $state<StandardCategory | null>(null);
	let reorderAnnouncement = $state('');
	const orderedStandardGroups = $derived(reportOrder.map(category => standardGroups.find(group => group.category === category)!));
	const reportColumns = $derived(Math.max(1, Math.floor((reportWidth + 5) / 285)));
	const reportRows = $derived.by(() => {
		const rows = [];
		for (let i = 0; i < orderedStandardGroups.length; i += reportColumns) {
			rows.push(orderedStandardGroups.slice(i, i + reportColumns));
		}
		return rows;
	});
	async function reorderStandardList(category: StandardCategory, target: StandardCategory) {
		if (category === target) return;
		reportOrder = moveStandardCategory(reportOrder, category, target);
		try { localStorage.setItem(REPORT_ORDER_KEY, JSON.stringify(reportOrder)); } catch { /* storage unavailable */ }
		reorderAnnouncement = m.pmr_standard_list_moved({ name: standardLabel(category), position: reportOrder.indexOf(category) + 1, total: reportOrder.length });
		await tick();
		reportElement.querySelector<HTMLButtonElement>(`[data-standard-handle="${category}"]`)?.focus({ preventScroll: true });
	}
	function startListDrag(event: PointerEvent, category: StandardCategory) {
		if (event.button !== 0 || listDrag) return;
		(event.currentTarget as HTMLElement).setPointerCapture(event.pointerId);
		listDrag = { category, pointerId: event.pointerId, x: event.clientX, y: event.clientY, active: false };
	}
	function moveListDrag(event: PointerEvent) {
		if (!listDrag || event.pointerId !== listDrag.pointerId) return;
		if (Math.hypot(event.clientX - listDrag.x, event.clientY - listDrag.y) < 5 && !listDrag.active) return;
		listDrag.active = true;
		const column = document.elementFromPoint(event.clientX, event.clientY)?.closest<HTMLElement>('[data-standard-category]');
		listDropTarget = column && reportElement.contains(column) ? column.dataset.standardCategory as StandardCategory : null;
	}
	function cancelListDrag() {
		listDrag = null;
		listDropTarget = null;
	}
	function endListDrag(event: PointerEvent) {
		if (!listDrag || event.pointerId !== listDrag.pointerId) return;
		moveListDrag(event);
		const category = listDrag.category;
		const target = listDrag.active ? listDropTarget : null;
		cancelListDrag();
		if (target) void reorderStandardList(category, target);
	}
	function reorderListWithKeyboard(event: KeyboardEvent, category: StandardCategory) {
		if (event.key === 'Escape') { cancelListDrag(); return; }
		const index = reportOrder.indexOf(category);
		const offset = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -reportColumns, ArrowDown: reportColumns }[event.key];
		if (offset === undefined) return;
		event.preventDefault();
		const target = reportOrder[Math.max(0, Math.min(reportOrder.length - 1, index + offset))];
		void reorderStandardList(category, target);
	}
	const REPORT_ROW_MIN = 180;
	const REPORT_ROW_MAX = 1200;
	const REPORT_HEIGHTS_KEY = 'pmr-standard-row-heights';
	function loadReportHeights(): Record<string, number> {
		if (!browser) return {};
		try {
			const saved = JSON.parse(sessionStorage.getItem(REPORT_HEIGHTS_KEY) ?? '{}');
			return Object.fromEntries(Object.entries(saved).filter((entry): entry is [string, number] =>
				typeof entry[1] === 'number' && Number.isFinite(entry[1]) && entry[1] >= REPORT_ROW_MIN));
		} catch { return {}; }
	}
	let reportHeights = $state<Record<string, number>>(loadReportHeights());
	let reportDrag: { row: number; columns: number; y: number; upper: number; lower: number | null } | null = null;
	function reportRowHeight(row: number) {
		return reportHeights[`${reportColumns}:${row}`] ?? 360;
	}
	function persistReportHeights() {
		try { sessionStorage.setItem(REPORT_HEIGHTS_KEY, JSON.stringify(reportHeights)); } catch { /* storage unavailable */ }
	}
	function resizeReportRows(row: number, upper: number, lower: number | null, delta: number, columns = reportColumns) {
		if (lower === null) {
			reportHeights[`${columns}:${row}`] = Math.max(REPORT_ROW_MIN, Math.min(REPORT_ROW_MAX, upper + delta));
			return;
		}
		const adjustment = Math.max(REPORT_ROW_MIN - upper, Math.min(lower - REPORT_ROW_MIN, delta));
		reportHeights[`${columns}:${row}`] = upper + adjustment;
		reportHeights[`${columns}:${row + 1}`] = lower - adjustment;
	}
	function startReportResize(event: PointerEvent, row: number) {
		if (event.button !== 0) return;
		event.preventDefault();
		(event.currentTarget as HTMLElement).setPointerCapture(event.pointerId);
		reportDrag = { row, columns: reportColumns, y: event.clientY, upper: reportRowHeight(row), lower: row === reportRows.length - 1 ? null : reportRowHeight(row + 1) };
	}
	function moveReportResize(event: PointerEvent) {
		if (!reportDrag || reportDrag.columns !== reportColumns) return;
		resizeReportRows(reportDrag.row, reportDrag.upper, reportDrag.lower, event.clientY - reportDrag.y, reportDrag.columns);
	}
	function endReportResize() {
		reportDrag = null;
		persistReportHeights();
	}
	function resizeReportWithKeyboard(event: KeyboardEvent, row: number) {
		const upper = reportRowHeight(row);
		const lower = row === reportRows.length - 1 ? null : reportRowHeight(row + 1);
		const delta = { ArrowUp: -20, ArrowDown: 20, Home: REPORT_ROW_MIN - upper, End: lower === null ? REPORT_ROW_MAX - upper : lower - REPORT_ROW_MIN }[event.key];
		if (delta === undefined) return;
		event.preventDefault();
		resizeReportRows(row, upper, lower, delta);
		persistReportHeights();
	}

	function standardLabel(category: StandardCategory): string {
		return {
			national: m.pmr_standard_national(), international: m.pmr_standard_international(),
			eu: m.pmr_standard_eu(), us: m.pmr_standard_us(), industry: m.pmr_standard_industry(),
			local: m.pmr_standard_local(), association: m.pmr_standard_association(),
			enterprise: m.pmr_standard_enterprise(), other: m.pmr_standard_other()
		}[category];
	}

	const groups = $derived.by(() => {
		const attributed = new Map<number, ResultRow[]>();
		const scope: ResultRow[] = [];
		for (const r of filtered) {
			if (r.tier === 'document_scope' || r.node_id == null) {
				scope.push(r);
			} else {
				const arr = attributed.get(r.node_id) ?? [];
				arr.push(r);
				attributed.set(r.node_id, arr);
			}
		}
		const ordered = [...attributed.entries()].sort(
			(a, b) => b[1].length - a[1].length || a[0] - b[0]
		);
		return { ordered, scope };
	});

	// Records in the order they are displayed, for Prev / Next.
	const visibleRows = $derived([
		...groups.ordered.flatMap(([, rows]) => rows),
		...(showDocumentScope ? groups.scope : [])
	]);
	const selectedIdx = $derived(
		visibleRows.findIndex((r) => r.artifact_id === selectedResult?.artifact_id)
	);

	function stepResult(dir: 1 | -1) {
		const n = visibleRows.length;
		if (n === 0) return;
		const i = selectedIdx < 0 ? (dir === 1 ? 0 : n - 1) : selectedIdx + dir;
		if (i < 0 || i >= n) return;
		selectResult(visibleRows[i]);
		requestAnimationFrame(() =>
			document
				.querySelector('.rcard.sel')
				?.scrollIntoView({ block: 'nearest' })
		);
	}

	const gaps = $derived.by(() => {
		const rep = run?.report_json as
			| { gaps?: { node_id: number; label: string; kind: string; grounding: string }[] }
			| undefined;
		return rep?.gaps ?? [];
	});

	function selectNode(id: number | null) {
		selectedNodeId = selectedNodeId === id ? null : id;
	}

	async function setStatus(node: ProfileNode, next: 'accepted' | 'rejected') {
		if (!profileId) return;
		busyNode = node.id;
		try {
			if (next === 'accepted') await acceptNode(profileId, node.id);
			else await rejectNode(profileId, node.id);
			await reloadNodesAndResults();
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		} finally {
			busyNode = null;
		}
	}

	async function removeNode(node: ProfileNode) {
		if (!profileId) return;
		busyNode = node.id;
		try {
			await deleteNode(profileId, node.id);
			await reloadNodesAndResults();
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		} finally {
			busyNode = null;
		}
	}

	function startRename(node: ProfileNode) {
		editingNode = editingNode === node.id ? null : node.id;
		editLabel = node.label;
	}

	async function submitRename(node: ProfileNode) {
		if (!profileId || !editLabel.trim() || editLabel.trim() === node.label) {
			editingNode = null;
			return;
		}
		busyNode = node.id;
		try {
			await updateNode(profileId, node.id, { label: editLabel.trim() });
			editingNode = null;
			await reloadNodesAndResults();
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		} finally {
			busyNode = null;
		}
	}

	async function submitNewNode() {
		if (!profileId || addingUnder == null || !newLabel.trim()) return;
		busyNode = addingUnder;
		try {
			await addNode(profileId, {
				parent_node_id: addingUnder,
				node_kind: newKind,
				label: newLabel.trim()
			});
			newLabel = '';
			addingUnder = null;
			await reloadNodesAndResults();
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		} finally {
			busyNode = null;
		}
	}

	// ── document dialog — shows the selected result's kb.inputs record (the
	// same "Record Fields" / "Doc Metadata" layout as the Upload Files view's
	// record viewer) instead of navigating to a page ─────────────────────────
	let showDocumentDialog = $state(false);

	type FlatRow = { key: string; value: string | null; depth: number };

	function tryParseJsonLike(v: unknown): unknown {
		if (typeof v !== 'string') return v;
		const t = v.trim();
		if ((t.startsWith('{') && t.endsWith('}')) || (t.startsWith('[') && t.endsWith(']'))) {
			try {
				return JSON.parse(t);
			} catch {
				/* not JSON */
			}
		}
		return v;
	}

	function flattenForDisplay(obj: unknown, depth = 0): FlatRow[] {
		const rows: FlatRow[] = [];
		if (obj === null || obj === undefined || typeof obj !== 'object') return rows;
		const entries: Array<[string, unknown]> = Array.isArray(obj)
			? (obj as unknown[]).map((v, i) => [`[${i}]`, v] as [string, unknown])
			: Object.entries(obj as Record<string, unknown>);
		for (const [k, v] of entries) {
			const parsed = tryParseJsonLike(v);
			if (parsed !== null && parsed !== undefined && typeof parsed === 'object') {
				const isArr = Array.isArray(parsed);
				const len = isArr ? (parsed as unknown[]).length : Object.keys(parsed as object).length;
				if (len === 0) {
					rows.push({ key: k, value: isArr ? '[]' : '{}', depth });
				} else if (isArr && (parsed as unknown[]).every((item) => item === null || typeof item !== 'object')) {
					rows.push({
						key: k,
						value: (parsed as unknown[]).map((item) => (item === null ? 'null' : String(item))).join(', '),
						depth
					});
				} else {
					rows.push({ key: k, value: null, depth });
					rows.push(...flattenForDisplay(parsed, depth + 1));
				}
			} else {
				rows.push({ key: k, value: v === null || v === undefined ? '—' : String(v).trim() || '—', depth });
			}
		}
		return rows;
	}

	let documentDialogRecordRows = $derived.by((): FlatRow[] => {
		if (!detailInput) return [];
		const filtered: Record<string, unknown> = {};
		for (const [k, v] of Object.entries(detailInput as unknown as Record<string, unknown>)) {
			if (k !== 'status' && k !== 'doc_metadata') filtered[k] = v;
		}
		return flattenForDisplay(filtered);
	});

	let documentDialogDocMeta = $derived.by((): FlatRow[] => {
		if (!detailInput) return [];
		let meta: unknown = detailInput.doc_metadata;
		if (typeof meta === 'string') {
			try {
				meta = JSON.parse(meta);
			} catch {
				return [];
			}
		}
		if (!meta || typeof meta !== 'object' || Array.isArray(meta)) return [];
		return flattenForDisplay(meta);
	});

	function fmtScore(s: number): string {
		return s.toFixed(3);
	}
	// Card text follows the page locale; the English column falls back to the Chinese one.
	function localized(zh: string, en: string): string {
		return (getLocale() === 'zh-cn' ? zh : en || zh) || '';
	}
	function spansText(spans: unknown): string {
		if (Array.isArray(spans))
			return spans.map((s) => (Array.isArray(s) ? s.join('–') : String(s))).join(', ');
		return typeof spans === 'string' ? spans : '';
	}
</script>

<div class="pmr-shell select-text" class:dark={darkMode} class:embedded>
	{#if !embedded}
		<header class="topbar">
			<div class="brand">
				<span class="brand-mark">{m.product_metric_review_pmr()}</span>
				<div>
					<p class="kicker">{m.pmr_kicker()}</p>
					<p class="brand-name">{m.pmr_title()}</p>
				</div>
			</div>
			<div class="crumbs">
				{#if profileName}
					<span>{profileName}</span><span class="slash">/</span>
				{/if}
				{#if run}<strong>{m.pmr_run_n({ n: run.run_number })}</strong>{/if}
				<span class="route-badge">{m.product_metric_review_home3_product_metric_review()}</span>
			</div>
		</header>
	{/if}

	<div class="content" class:wide={!!run}>
		{#if error}
			<div class="note error">{error}</div>
		{/if}

		{#if !runId}
			<div class="empty-hero">
				<Layers size={22} />
				<h1>{m.pmr_open_run_heading()}</h1>
				<p>{m.pmr_open_run_hint()}</p>
				<div class="run-open">
					<input
						type="number"
						min="1"
						placeholder={m.pmr_run_id_placeholder()}
						bind:value={runIdInput}
						onkeydown={(e) => e.key === 'Enter' && openRun()}
					/>
					<button class="primary" onclick={openRun}>{m.pmr_open()}</button>
				</div>
			</div>
		{:else if loading && !run}
			<div class="note">{m.pmr_loading()}</div>
		{:else if run}
			{#if staleVersion}
				<div class="note warn">
					<AlertTriangle size={14} />
					<span
						>{m.pmr_stale_version({
							shown: profileVersion ?? 0,
							current: currentProfileVersion ?? 0
						})}</span
					>
					<button class="linky" onclick={doRerun} disabled={busyNode === -1}>
						<RefreshCw size={12} />{m.pmr_rerun()}
					</button>
				</div>
			{/if}

			<div class="title-row" class:resizable-header={!!profile}
				style={`--header-height:${layout.headerH}px`}>
				<div>
					<div class="review-heading">
						{#if onBack}
							<button class="linky back" onclick={onBack}>← {m.pmr_back()}</button>
						{/if}
						<p class="kicker">{m.pmr_review_of()}</p>
					</div>
					<h1>{profileName || m.pmr_untitled()}</h1>
					<p class="lede">
						{m.pmr_run_summary({
							status: enumLabel(run.status),
							attributed: run.attributed_count,
							scope: run.document_scope_count,
							docs: run.scoped_document_count
						})}
						{#if run.truncated_count > 0}
							· <span class="warn-text">{m.pmr_truncated({ n: run.truncated_count })}</span>
						{/if}
					</p>
				</div>
				{#if profile}
					<div class="header-drawing">
						{#if drawingId != null && !showDrawingGenerator}
							<div class="drawing-kept">
								<img src={productDrawingContentUrl(drawingId)} alt={profileName} />
								<button class="ghost" onclick={openRegenerate} disabled={drawingBusy}>
									<RefreshCw size={13} />{m.pmr_drawing_regenerate()}
								</button>
							</div>
						{:else if pendingDrawing}
							<div class="drawing-pending">
								<img src={pendingProductDrawingContentUrl(pendingDrawing.token)} alt={profileName} />
								<div class="drawing-pending-actions">
									<button class="primary" onclick={keepDrawing} disabled={drawingBusy}
										>{m.pmr_drawing_keep()}</button
									>
									<button class="ghost" onclick={discardDrawing} disabled={drawingBusy}
										>{m.pmr_drawing_discard()}</button
									>
								</div>
								{#if drawingError}
									<p class="drawing-error">{drawingError}</p>
								{/if}
							</div>
						{:else}
							<div class="drawing-generator">
								<div class="pane-head"><span>{m.pmr_drawing_heading()}</span></div>
								<label class="drawing-prompt-label" for="pmr-drawing-prompt"
									>{m.pmr_drawing_prompt_label()}</label
								>
								<textarea
									id="pmr-drawing-prompt"
									rows="2"
									bind:value={drawingPrompt}
									oninput={() => (drawingPromptTouched = true)}
								></textarea>
								<div class="drawing-generator-actions">
									<label class="drawing-model-label" for="pmr-drawing-model"
										>{m.pmr_drawing_model_label()}</label
									>
									<select id="pmr-drawing-model" class="drawing-model-select" bind:value={drawingModel}>
										{#each imageGenerationModels as imageModel}
											<option value={imageModel}>{imageModel}</option>
										{/each}
									</select>
									<button
										class="primary"
										onclick={generateDrawing}
										disabled={drawingGenerating || !drawingPrompt.trim()}
									>
										{drawingGenerating ? m.pmr_drawing_generating() : m.pmr_drawing_generate()}
									</button>
									{#if drawingId != null}
										<button class="linky" onclick={() => (showDrawingGenerator = false)}
											>{m.pmr_cancel()}</button
										>
									{/if}
								</div>
								{#if drawingError}
									<p class="drawing-error">{drawingError}</p>
								{/if}
							</div>
						{/if}
					</div>
				{/if}
				<div class="title-actions">
					<a class="ghost" href={runExportUrl(runId)}><Download size={13} />{m.pmr_export()}</a>
					<button class="ghost" onclick={doRerun} disabled={busyNode === -1}>
						<RefreshCw size={13} />{m.pmr_rerun()}
					</button>
				</div>
			</div>

			{#if profile}
				<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (Focusable separator supports keyboard and pointer resizing.) -->
				<div
					class="h-splitter"
					role="separator"
					tabindex="0"
					aria-label={m.pmr_resize_header()}
					aria-orientation="horizontal"
					aria-valuemin={HEADER_MIN}
					aria-valuemax={HEADER_MAX}
					aria-valuenow={layout.headerH}
					onpointerdown={(e) => startResize(e, 'headerH')}
					onpointermove={moveResize}
					onpointerup={endResize}
					onpointercancel={endResize}
					onlostpointercapture={endResize}
					onkeydown={resizeHeaderWithKeyboard}
				></div>
			{/if}

			<div class="tabs">
				<button class:active={tab === 'results'} onclick={() => (tab = 'results')}>
					<Layers size={13} />{m.pmr_tab_results()} <span>{results.length}</span>
				</button>
				<button class:active={tab === 'report'} onclick={() => (tab = 'report')}>
					<FileText size={13} />{m.pmr_tab_report()} <span>{results.filter(r => r.artifact_type === 'metric').length}</span>
				</button>
				{#if run.status === 'completed'}
					<a
						class="report-pdf"
						href={`/api/v1/kb/product-reviews/runs/${runId}/report.pdf?lang=${getLocale()}`}
						target="_blank"
						rel="noopener noreferrer"
					>
						<FileText size={13} />{m.pmr_view_pdf()}
					</a>
				{/if}
				<button class:active={tab === 'ground'} onclick={openGrounding}>
					<CircleDot size={13} />{m.grounding_title()} <span>{ungroundedItems.length}</span>
				</button>
			</div>

			{#if tab === 'ground'}
				<div class="ground-pane">
					<ObjectGroundingResolver inline items={ungroundedItems} resolve={resolveGrounding} search={searchGrounding}
						{darkMode} afterResolveHint={m.pmr_grounding_report_hint()} onclose={() => (tab = 'results')} />
				</div>
			{:else}
			<div
				class="layout resizable"
				class:report-mode={tab === 'report'}
				bind:this={layoutEl}
			>
				<!-- scope tree -->
				<aside
					class="scope-pane"
					class:collapsed={layout.scopeCollapsed}
					style={`width:${scopeWidth}px`}
				>
					<div class="pane-head">
						{#if layout.scopeCollapsed}
							<button
								class="linky icon-btn"
								onclick={toggleScopeCollapsed}
								title={m.pmr_expand_scope_tree()}
								aria-label={m.pmr_expand_scope_tree()}
								aria-expanded="false"
							>
								<PanelLeftOpen size={14} />
							</button>
						{:else}
							<FolderTree size={13} /><span>{m.pmr_scope_tree()}</span>
							{#if selectedNodeId != null}
								<button class="linky" onclick={() => (selectedNodeId = null)}>{m.pmr_clear()}</button>
							{/if}
								<button
									class="linky icon-btn"
									onclick={toggleScopeCollapsed}
									title={m.pmr_collapse_scope_tree()}
									aria-label={m.pmr_collapse_scope_tree()}
									aria-expanded="true"
								>
									<PanelLeftClose size={14} />
								</button>
						{/if}
					</div>
					{#if !layout.scopeCollapsed}
						<div class="tree">
							{#each tree as root (root.id)}
								{@render treeNode(root, 0)}
							{/each}
						</div>
					{/if}
				</aside>

				{#if !layout.scopeCollapsed}
					<div
						class="v-splitter"
						role="separator"
						aria-orientation="vertical"
						onpointerdown={(e) => startResize(e, 'scopeW')}
						onpointermove={moveResize}
						onpointerup={endResize}
						onpointercancel={endResize}
					></div>
				{/if}

				<!-- main -->
				<section
					class="main-pane"
					style={tab === 'results' ? `min-width:${MAIN_MIN}px` : ''}
				>
					{#if tab === 'results'}
						<div class="filters">
							<select bind:value={tierFilter}>
								<option value="">{m.pmr_all_tiers()}</option>
								<option value="direct">{m.product_metric_review_direct()}</option>
								<option value="part">{m.product_metric_review_part()}</option>
								<option value="aspect">{m.product_metric_review_aspect()}</option>
								<option value="document_scope">{m.product_metric_review_document_scope()}</option>
							</select>
							<select bind:value={pathFilter}>
								<option value="">{m.pmr_all_paths()}</option>
								<option value="direct">{m.product_metric_review_direct()}</option>
								<option value="document_first">{m.product_metric_review_document_first()}</option>
							</select>
						</div>
						<div class="filters">
							<select bind:value={docFilter}>
									<option value={null}>{m.pmr_all_documents()}</option>
									{#each scopedDocs as d (d.input_record_id)}
										<option value={d.input_record_id}
											>#{d.input_record_id}{d.doc_kind ? ` · ${d.doc_kind}` : ''}</option
										>
									{/each}
								</select>
							<input type="search" placeholder={m.pmr_filter_text()} bind:value={textFilter} />
						</div>
						<div class="filters">
							<div class="doc-nav">
									<button type="button" disabled={visibleRows.length === 0 || selectedIdx === 0}
									onclick={() => stepResult(-1)}
										>{m.pmr_prev()}</button
									>
									<button type="button" disabled={visibleRows.length === 0 || selectedIdx === visibleRows.length - 1}
									onclick={() => stepResult(1)}
										>{m.pmr_next()}</button
									>
								</div>
						</div>

						{#if filtered.length === 0}
							<div class="empty-state">
								<p>{m.pmr_no_results()}</p>
								{#if gaps.length > 0}
									<button class="linky" onclick={() => (tab = 'report')}
										>{m.pmr_tab_report()}</button
									>
								{/if}
							</div>
						{:else}
							{#each groups.ordered as [nodeId, rows] (nodeId)}
								<div class="result-group">
									<button
										class="group-head"
										onclick={() => selectNode(nodeId)}
										class:sel={selectedNodeId === nodeId}
									>
										<span class="g-label">{nodeLabel.get(nodeId) ?? `#${nodeId}`}</span>
										<span class="g-count">{rows.length}</span>
									</button>
									<div class="rcard-list">
										{#each rows as r (r.artifact_id)}
											{@render resultCard(r)}
										{/each}
									</div>
								</div>
							{/each}

							{#if groups.scope.length > 0}
								<div class="result-group scope-group">
									<button
										class="group-head"
										onclick={() => (showDocumentScope = !showDocumentScope)}
									>
										{#if showDocumentScope}<ChevronDown size={13} />{:else}<ChevronRight
												size={13}
											/>{/if}
										<span class="g-label">{m.pmr_document_scope()}</span>
										<span class="g-count">{groups.scope.length}</span>
									</button>
									{#if showDocumentScope}
										<div class="rcard-list">
											{#each groups.scope as r (r.artifact_id)}
												{@render resultCard(r)}
											{/each}
										</div>
									{/if}
								</div>
							{/if}
						{/if}
					{:else}
						{@render reportView()}
					{/if}
				</section>

					<div
						class="v-splitter"
						role="separator"
						aria-orientation="vertical"
						onpointerdown={(e) => startResize(e, tab === 'report' ? 'attrsW' : 'detailW')}
						onpointermove={moveResize}
						onpointerup={endResize}
						onpointercancel={endResize}
					></div>

					<!-- metric details -->
					<aside class="detail-pane" style="width:{tab === 'report' ? layout.attrsW : layout.detailW}px">
						{#if tab === 'results'}
						<div class="detail-pdf">
							{#if !selectedResult}
								<!-- nothing to show until a result is selected -->
							{:else if detailLoading}
								<div class="note">{m.pmr_loading()}</div>
							{:else if detailError}
								<div class="note error">{detailError}</div>
							{:else if detailIsPdf && detailInput}
								<PdfViewWindow
									inputId={detailInput.id}
									fileUrl={detailFileUrl}
									bind:page={detailDocPage}
									bind:zoom={detailPdfZoom}
									bind:numPages={detailPdfNumPages}
									highlightVersion={`${selectedResult.artifact_id}:${detailHighlightVersion}`}
									renderHighlights={renderResultHighlights}
									enableSelectionDialog={false}
									showSidebar={false}
									{darkMode}
								>
									{#snippet floatingOverlay()}
										{#if infoMetric}<MetricInfoCard metric={infoMetric} light={!darkMode} />{/if}
									{/snippet}
								</PdfViewWindow>
							{:else}
								<div class="note">{m.pmr_detail_pdf_unavailable()}</div>
							{/if}
						</div>
						<div
							class="v-splitter"
							role="separator"
							aria-orientation="vertical"
							onpointerdown={(e) => startResize(e, 'attrsW')}
							onpointermove={moveResize}
							onpointerup={endResize}
							onpointercancel={endResize}
						></div>
						{/if}
						<div class="detail-attrs" style="width:{layout.attrsW}px">
							<div class="pane-head">
								<FileText size={13} /><span>{m.pmr_detail_heading()}</span>
							</div>
							{#if !selectedResult}
								<div class="detail-empty">
									<p>{m.pmr_detail_empty()}</p>
								</div>
							{:else}
								<p class="kicker">{enumLabel(selectedResult.tier)} · {enumLabel(selectedResult.artifact_type)}</p>
								<h3 class="detail-title">
									{selectedResult.primary_label || selectedResult.artifact_id}
								</h3>
								<dl class="drawer-fields">
									<dt>{m.pmr_field_artifact()}</dt>
									<dd class="mono">{selectedResult.artifact_id}</dd>
									<dt>{m.pmr_field_metric_name()}</dt>
									<dd>{metricDetail?.metric_name || '—'}</dd>
									<dt>{m.pmr_field_subject()}</dt>
									<dd>{metricDetail?.subject || '—'}</dd>
									<dt>{m.pmr_field_object()}</dt>
									<dd>
										{selectedResult.node_id == null
											? m.pmr_none()
											: objectName.get(nodeObjectId.get(selectedResult.node_id) ?? '') || '—'}
									</dd>
									<dt>{m.pmr_field_document()}</dt>
									<dd>
										<button
											type="button"
											class="field-link"
											onclick={() => (showDocumentDialog = true)}
										>
											#{selectedResult.input_record_id}
										</button>
									</dd>
									<dt>{m.pmr_field_matched_name()}</dt>
									<dd>
										{selectedResult.node_id != null
											? (nodeLabel.get(selectedResult.node_id) ?? `#${selectedResult.node_id}`)
											: m.pmr_none()}
									</dd>
									<dt>{m.pmr_field_paths()}</dt>
									<dd>{selectedResult.paths.map(enumLabel).join(' · ') || '—'}</dd>
									<dt>{m.pmr_field_value()}</dt>
									<dd>{metricDetail?.value || '—'}</dd>
									<dt>{m.pmr_field_threshold()}</dt>
									<dd>{metricDetail?.threshold || '—'}</dd>
									<dt>{m.pmr_field_unit()}</dt>
									<dd>{metricDetail?.unit || '—'}</dd>
									<dt>{m.pmr_field_frequency()}</dt>
									<dd>{metricDetail?.frequency || '—'}</dd>
									<dt>{m.pmr_field_class()}</dt>
									<dd>{enumLabel(metricDetail?.class || '—')}</dd>
									<dt>{m.pmr_field_data_type()}</dt>
									<dd>{enumLabel(metricDetail?.data_type || '—')}</dd>
									<dt>{m.pmr_field_range_type()}</dt>
									<dd>{enumLabel(metricDetail?.range_type || '—')}</dd>
									<dt>{m.pmr_field_score()}</dt>
									<dd class="mono">{fmtScore(selectedResult.score)}</dd>
									<dt>{m.pmr_field_line_spans()}</dt>
									<dd class="mono">{spansText(selectedResult.source_line_spans) || '—'}</dd>
									<dt>{m.pmr_field_reason()}</dt>
									<dd>{selectedResult.inclusion_reason}</dd>
								</dl>
								<button
									type="button"
									class="ghost full-details-btn"
									onclick={() => openFullDetails(selectedResult)}
								>
									{m.pmr_full_details_button()}
								</button>
							{/if}
						</div>
					</aside>
			</div>
			{/if}
		{/if}
	</div>

	{#if showDocumentDialog && detailInput}
	<div
		class="doc-dialog-overlay"
		onmousedown={(e) => {
			if (e.target === e.currentTarget) showDocumentDialog = false;
		}}
		onkeydown={(e) => {
			if (e.key === 'Escape') showDocumentDialog = false;
		}}
		role="button"
		tabindex="0"
	>
		<div
			class="doc-dialog"
			onmousedown={(e) => e.stopPropagation()}
			onkeydown={(e) => e.stopPropagation()}
			role="dialog"
			aria-modal="true"
			aria-label={m.pmr_field_document()}
			tabindex="0"
		>
			<div class="doc-dialog-head">
				<h3>{m.product_metric_review_record_id({ id: detailInput.id })}</h3>
				<button type="button" class="ghost" onclick={() => (showDocumentDialog = false)}>
					{m.pmr_close()}
				</button>
			</div>
			<div class="doc-dialog-body">
				<div>
					<div class="doc-dialog-section-title">{m.pmr_record_fields()}</div>
					<div class="doc-dialog-rows">
						{#each documentDialogRecordRows as row}
							<div class="doc-dialog-row" style="padding-left:{row.depth * 16}px">
								<span class="doc-dialog-key">{row.key}</span>
								{#if row.value !== null}
									<span class="doc-dialog-value">{row.value}</span>
								{/if}
							</div>
						{/each}
					</div>
				</div>
				<div>
					<div class="doc-dialog-section-title">
						{m.pmr_doc_metadata({ n: documentDialogDocMeta.filter((r) => r.depth === 0).length })}
					</div>
					{#if documentDialogDocMeta.length === 0}
						<div class="muted">{m.pmr_doc_metadata_empty()}</div>
					{:else}
						<div class="doc-dialog-rows">
							{#each documentDialogDocMeta as row}
								<div class="doc-dialog-row" style="padding-left:{row.depth * 16}px">
									<span class="doc-dialog-key">{row.key}</span>
									{#if row.value !== null}
										<span class="doc-dialog-value">{row.value}</span>
									{/if}
								</div>
							{/each}
						</div>
					{/if}
				</div>
			</div>
		</div>
	</div>
	{/if}

	{#if showFullDetailsDialog}
		<div
			class="doc-dialog-overlay"
			onmousedown={(e) => {
				if (e.target === e.currentTarget) showFullDetailsDialog = false;
			}}
			onkeydown={(e) => {
				if (e.key === 'Escape') showFullDetailsDialog = false;
			}}
			role="button"
			tabindex="0"
		>
			<div
				class="doc-dialog"
				onmousedown={(e) => e.stopPropagation()}
				onkeydown={(e) => e.stopPropagation()}
				role="dialog"
				aria-modal="true"
				aria-label={m.pmr_full_details_button()}
				tabindex="0"
			>
				<div class="doc-dialog-head">
					<h3>{fullDetailsMetric?.metric_name || selectedResult?.artifact_id || ''}</h3>
					<button type="button" class="ghost" onclick={() => (showFullDetailsDialog = false)}>
						{m.pmr_close()}
					</button>
				</div>
				<div class="doc-dialog-body">
					{#if fullDetailsLoading}
						<div class="note">{m.pmr_full_details_loading()}</div>
					{:else if fullDetailsError}
						<div class="note">{fullDetailsError}</div>
					{:else if fullDetailsGroups}
						{@const groups = fullDetailsGroups}
						{#each [{ label: m.pmr_group_metric(), attrs: groups.metric }, { label: m.pmr_group_metadata(), attrs: groups.metadata }, { label: m.pmr_group_context(), attrs: groups.context }, { label: m.pmr_group_grounding(), attrs: groups.grounding }, { label: m.pmr_group_reasoning(), attrs: groups.reasoning }] as group (group.label)}
							{@const filled = group.attrs.filter((a) => a.hasValue).length}
							<div>
								<div class="doc-dialog-section-title">
									{group.label} ({filled}/{group.attrs.length})
								</div>
								<div class="doc-dialog-rows">
									{#each attrRows(group.attrs) as row}
										<div class="doc-dialog-row" style="padding-left:{row.depth * 16}px">
											<span class="doc-dialog-key">{row.key}</span>
											{#if row.value !== null}
												<span class="doc-dialog-value">{row.value}</span>
											{/if}
										</div>
									{/each}
								</div>
							</div>
						{/each}
					{/if}
				</div>
			</div>
		</div>
	{/if}
</div>

{#snippet treeNode(node: TreeNode, depth: number)}
	{@const cov = coverageByNode.get(node.id)}
	<div class="tnode" style="--d:{depth}">
		<div
			class="tnode-row"
			class:sel={selectedNodeId === node.id}
			class:rejected={node.status === 'rejected'}
		>
			{#if node.children.length > 0}
				<button
					class="twist"
					onclick={() => (collapsed = { ...collapsed, [node.id]: !collapsed[node.id] })}
				>
					{#if collapsed[node.id]}<ChevronRight size={12} />{:else}<ChevronDown size={12} />{/if}
				</button>
			{:else}
				<span class="twist-spacer"></span>
			{/if}
			<button class="tnode-label" onclick={() => selectNode(node.id)}>
				<span class="badge k-{node.node_kind}">{enumLabel(node.node_kind)}</span>
				<span class="t-name">{displayNodeLabel(node)}</span>
				{#if needsReconcileReview(node)}
					<span class="flag" title={enumLabel(node.reconcile_status)}><AlertTriangle size={11} /></span>
				{/if}
				<span class="ground g-{node.grounding}" title={enumLabel(node.grounding)}><CircleDot size={10} /></span
				>
				<span class="origin"
					>{enumLabel(node.origin)}</span
				>
				{#if cov}<span class="t-count">{cov.artifacts}</span>{/if}
			</button>
			<div class="tnode-actions">
				{#if node.status !== 'accepted'}
					<button
						class="mini"
						title={m.pmr_accept()}
						disabled={busyNode === node.id}
						onclick={() => setStatus(node, 'accepted')}>✓</button
					>
				{/if}
				{#if node.status !== 'rejected'}
					<button
						class="mini"
						title={m.pmr_reject()}
						disabled={busyNode === node.id}
						onclick={() => setStatus(node, 'rejected')}>✕</button
					>
				{/if}
				<button class="mini" title={m.pmr_edit()} onclick={() => startRename(node)}>
					<Pencil size={11} />
				</button>
				<button
					class="mini"
					title={m.pmr_add_child()}
					onclick={() => (addingUnder = addingUnder === node.id ? null : node.id)}
					><Plus size={11} /></button
				>
				{#if node.node_kind !== 'product'}
					<button
						class="mini"
						title={m.pmr_delete()}
						disabled={busyNode === node.id}
						onclick={() => removeNode(node)}><Trash2 size={11} /></button
					>
				{/if}
			</div>
		</div>
		{#if editingNode === node.id}
			<div class="add-row" style="--d:{depth + 1}">
				<input bind:value={editLabel} onkeydown={(e) => e.key === 'Enter' && submitRename(node)} />
				<button class="mini" onclick={() => submitRename(node)}>{m.pmr_save()}</button>
				<button class="mini" onclick={() => (editingNode = null)}>{m.pmr_cancel()}</button>
			</div>
		{/if}
		{#if addingUnder === node.id}
			<div class="add-row" style="--d:{depth + 1}">
				<select bind:value={newKind}>
					<option value="part">{m.product_metric_review_part()}</option>
					<option value="module">{m.product_metric_review_module()}</option>
				</select>
				<input
					placeholder={m.pmr_new_node_label()}
					bind:value={newLabel}
					onkeydown={(e) => e.key === 'Enter' && submitNewNode()}
				/>
				<button class="mini" onclick={submitNewNode}>{m.pmr_add()}</button>
			</div>
		{/if}
		{#if !collapsed[node.id]}
			{#each node.children as child (child.id)}
				{@render treeNode(child, depth + 1)}
			{/each}
		{/if}
	</div>
{/snippet}

{#snippet kv(label: string, value: string)}
	<span class="rc-kv"><span class="rc-k">{label}</span><span class="rc-v">{value || '—'}</span></span>
{/snippet}

{#snippet resultCard(r: ResultRow)}
	<button
		class="rcard"
		class:sel={selectedResult?.artifact_id === r.artifact_id}
		onclick={() => selectResult(r)}
	>
		<span class="rc-row">
			{@render kv(m.pmr_field_artifact(), r.artifact_id)}
			{@render kv(m.pmr_field_document(), r.doc_no ? `${r.doc_no} · #${r.input_record_id}` : `#${r.input_record_id}`)}
			{@render kv(m.pmr_field_score(), fmtScore(r.score))}
		</span>
		<span class="rc-row">
			{@render kv(
				m.pmr_field_metric_name(),
				localized(r.metric_name, r.metric_name_en) || r.primary_label || r.artifact_id
			)}
		</span>
		<span class="rc-row">
			{@render kv(m.pmr_field_subject(), localized(r.subject, r.subject_en))}
			{@render kv(m.pmr_field_value(), r.value)}
			{@render kv(m.pmr_field_unit(), localized(r.unit, r.unit_en))}
		</span>
	</button>
{/snippet}

{#snippet reportView()}
	<!-- svelte-ignore a11y_no_noninteractive_tabindex (The scrollable report must be keyboard focusable.) -->
	<div class="standards-report" bind:this={reportElement} bind:clientWidth={reportWidth} role="region" aria-label={m.pmr_standards_report()} tabindex="0">
		<span class="sr-only" aria-live="polite">{reorderAnnouncement}</span>
		{#each reportRows as row, rowIndex (`${reportColumns}:${rowIndex}`)}
			<div class="standards-columns" style={`grid-template-columns:repeat(${reportColumns}, minmax(0, 1fr));height:${reportRowHeight(rowIndex)}px`}>
				{#each row as group (group.category)}
					<section class="standard-column" data-standard-category={group.category}
						class:list-dragging={listDrag?.active && listDrag.category === group.category}
						class:list-drop-target={listDrag?.active && listDropTarget === group.category && listDrag.category !== group.category}
						aria-label={standardLabel(group.category)}>
						<h3><button type="button" class="standard-list-handle" data-standard-handle={group.category}
							aria-label={m.pmr_reorder_standard_list({ name: standardLabel(group.category) })}
							title={m.pmr_reorder_standard_list_hint()}
							onpointerdown={(event) => startListDrag(event, group.category)} onpointermove={moveListDrag}
							onpointerup={endListDrag} onpointercancel={cancelListDrag} onlostpointercapture={cancelListDrag}
							onkeydown={(event) => reorderListWithKeyboard(event, group.category)}>
							<GripVertical size={16} aria-hidden="true" />{standardLabel(group.category)}
						</button><span>{group.rows.length}</span></h3>
						<div class="standard-cards">
							{#each group.rows as r (`${r.artifact_type}:${r.artifact_id}`)}
								{@render resultCard(r)}
							{:else}
								<p class="standard-empty">{m.pmr_no_standard_metrics()}</p>
							{/each}
						</div>
					</section>
				{/each}
			</div>
				<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (Focusable separator supports keyboard and pointer resizing.) -->
				<div class="h-splitter report-row-splitter" role="separator" aria-orientation="horizontal"
					aria-label={rowIndex === reportRows.length - 1 ? m.pmr_resize_last_standard_row() : m.pmr_resize_standard_rows({ row: rowIndex + 1 })}
					aria-valuenow={reportRowHeight(rowIndex)} aria-valuemin={REPORT_ROW_MIN}
					aria-valuemax={rowIndex === reportRows.length - 1 ? REPORT_ROW_MAX : reportRowHeight(rowIndex) + reportRowHeight(rowIndex + 1) - REPORT_ROW_MIN}
					tabindex="0"
					onpointerdown={(event) => startReportResize(event, rowIndex)}
					onpointermove={moveReportResize} onpointerup={endReportResize}
					onpointercancel={endReportResize} onlostpointercapture={endReportResize}
					onkeydown={(event) => resizeReportWithKeyboard(event, rowIndex)}></div>
		{/each}
	</div>
{/snippet}

<style>
	@import url('https://fonts.googleapis.com/css2?family=DM+Mono:wght@400;500&family=Manrope:wght@400;500;600;700;800&display=swap');

	.pmr-shell {
		container: pmr-review / inline-size;
		min-width: 0;
		--bg: oklch(0.965 0.014 78);
		--surface: oklch(0.985 0.009 78);
		--text: oklch(0.23 0.025 63);
		--subtle: oklch(0.55 0.025 72);
		--border: oklch(0.88 0.028 75);
		--bronze: oklch(0.61 0.09 69);
		--green: oklch(0.55 0.1 150);
		--blue: oklch(0.56 0.11 245);
		--violet: oklch(0.58 0.11 300);
		--red: oklch(0.57 0.14 27);
		--shadow: 0 12px 30px oklch(0.3 0.02 70 / 0.06);
		min-height: 100vh;
		background: var(--bg);
		color: var(--text);
		font-family:
			'Manrope',
			-apple-system,
			BlinkMacSystemFont,
			'Segoe UI',
			sans-serif;
		transition:
			background 180ms ease,
			color 180ms ease;
	}
	.pmr-shell.embedded {
		min-height: 0;
		height: 100%;
		display: flex;
		flex-direction: column;
		overflow: hidden;
	}
	.embedded .content {
		min-width: 0;
		flex: 1;
		min-height: 0;
		width: 100%;
		display: flex;
		flex-direction: column;
		padding-bottom: 0;
	}
	.embedded .content > :not(.layout) {
		flex-shrink: 0;
	}
	.embedded .layout {
		flex: 1;
		min-height: 0;
		overflow-x: hidden;
		overflow-y: auto;
		overscroll-behavior: contain;
	}
	.pmr-shell.dark {
		--bg: #111827;
		--surface: #182334;
		--text: #f7f5f1;
		--subtle: #c4cfdf;
		--border: #304663;
		--bronze: #ff9b54;
		--green: #47b699;
		--blue: #78a5e5;
		--violet: #9c8de2;
		--red: #ff7d6b;
		--shadow: 0 12px 30px rgba(7, 10, 18, 0.32);
	}
	.pmr-shell :global(*) {
		box-sizing: border-box;
	}
	.pmr-shell button,
	.pmr-shell input,
	.pmr-shell select {
		font: inherit;
		color: inherit;
	}
	.pmr-shell button:focus-visible,
	.pmr-shell a:focus-visible,
	.pmr-shell input:focus-visible,
	.pmr-shell select:focus-visible {
		outline: 2px solid var(--bronze);
		outline-offset: 2px;
	}

	.kicker {
		margin: 0;
		text-transform: uppercase;
		letter-spacing: 0.13em;
		font:
			500 10px 'DM Mono',
			monospace;
		color: var(--bronze);
	}
	.mono {
		font-family: 'DM Mono', monospace;
	}
	.muted {
		color: var(--subtle);
		font-size: 12px;
	}
	.warn-text {
		color: var(--bronze);
	}

	.topbar {
		height: 62px;
		padding: 0 clamp(16px, 3vw, 40px);
		border-bottom: 1px solid var(--border);
		display: flex;
		justify-content: space-between;
		align-items: center;
		background: color-mix(in oklch, var(--surface) 82%, transparent);
	}
	.brand {
		display: flex;
		align-items: center;
		gap: 11px;
	}
	.brand-mark {
		width: 30px;
		height: 30px;
		border: 1px solid var(--bronze);
		color: var(--bronze);
		display: grid;
		place-items: center;
		font:
			500 11px 'DM Mono',
			monospace;
		letter-spacing: -0.06em;
	}
	.brand-name {
		margin: 2px 0 0;
		font-size: 13px;
		font-weight: 700;
	}
	.crumbs {
		display: flex;
		align-items: center;
		gap: 9px;
		color: var(--subtle);
		font-size: 12px;
	}
	.crumbs strong {
		color: var(--text);
	}
	.slash {
		color: var(--bronze);
	}
	.route-badge {
		margin-left: 6px;
		padding: 3px 8px;
		border: 1px solid var(--border);
		border-radius: 99px;
		font:
			500 10px 'DM Mono',
			monospace;
	}

	.content {
		max-width: 1720px;
		margin: 0 auto;
		padding: 26px clamp(16px, 2.4vw, 40px) 40px;
	}
	.content.wide {
		max-width: none;
		padding-top: 0;
		padding-right: 0;
	}

	.note {
		display: flex;
		align-items: center;
		gap: 9px;
		margin: 12px 0;
		padding: 10px 12px;
		border: 1px solid var(--border);
		background: color-mix(in oklch, var(--surface) 60%, var(--bronze) 5%);
		font-size: 12px;
	}
	.note.error {
		color: var(--red);
		border-color: color-mix(in oklch, var(--red) 45%, var(--border));
	}
	.note.warn {
		color: var(--bronze);
		border-color: color-mix(in oklch, var(--bronze) 45%, var(--border));
	}
	.linky {
		border: 0;
		background: transparent;
		color: var(--bronze);
		cursor: pointer;
		font-size: 11px;
		display: inline-flex;
		align-items: center;
		gap: 4px;
		padding: 0 0 0 6px;
	}
	.linky:disabled {
		opacity: 0.5;
		cursor: wait;
	}
	.linky.back {
		padding: 0;
		font-size: 12px;
	}
	.review-heading {
		display: flex;
		align-items: center;
		gap: 12px;
	}

	.empty-hero {
		margin: 60px auto;
		max-width: 460px;
		text-align: center;
		color: var(--subtle);
	}
	.empty-hero h1 {
		margin: 14px 0 6px;
		font-size: 22px;
		letter-spacing: -0.03em;
		color: var(--text);
	}
	.empty-hero p {
		margin: 0 0 18px;
		font-size: 13px;
		line-height: 1.6;
	}
	.run-open {
		display: flex;
		gap: 8px;
		justify-content: center;
	}
	.run-open input {
		width: 150px;
		padding: 9px 11px;
		border: 1px solid var(--border);
		background: var(--surface);
	}

	.title-row {
		display: flex;
		justify-content: space-between;
		gap: 24px;
		align-items: center;
		flex-wrap: wrap;
		margin: 22px 0 18px;
	}
	.title-row h1 {
		margin: 6px 0 8px;
		font-size: clamp(24px, 3vw, 38px);
		letter-spacing: -0.05em;
		line-height: 1.04;
	}
	.lede {
		margin: 0;
		max-width: 640px;
		color: var(--subtle);
		font-size: 13px;
		line-height: 1.6;
	}
	.title-actions {
		display: flex;
		gap: 8px;
		flex-shrink: 0;
	}
	.ghost {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		padding: 9px 12px;
		border: 1px solid var(--border);
		background: transparent;
		color: var(--text);
		font-size: 12px;
		text-decoration: none;
		cursor: pointer;
	}
	.ghost:hover {
		background: var(--surface);
	}
	.ghost:disabled {
		opacity: 0.5;
		cursor: wait;
	}
	.primary {
		padding: 9px 14px;
		border: 1px solid var(--bronze);
		background: var(--bronze);
		color: var(--bg);
		cursor: pointer;
		font-size: 12px;
	}

	.tabs {
		display: flex;
		gap: 2px;
		border-bottom: 1px solid var(--border);
		margin-bottom: 16px;
	}
	.tabs button,
	.tabs .report-pdf {
		text-decoration: none;
		display: inline-flex;
		align-items: center;
		gap: 6px;
		padding: 10px 14px 11px;
		border: 0;
		border-bottom: 2px solid transparent;
		background: transparent;
		color: var(--subtle);
		cursor: pointer;
		font-size: 12px;
	}
	.tabs button:hover,
	.tabs .report-pdf:hover,
	.tabs .report-pdf:focus-visible,
	.tabs button.active {
		color: var(--text);
		border-color: var(--bronze);
	}
	.tabs button span {
		color: var(--bronze);
		font:
			500 10px 'DM Mono',
			monospace;
	}

	.ground-pane {
		height: max(520px, calc(100dvh - 380px));
		overflow: hidden;
		border: 1px solid var(--line, #344b65);
		border-radius: 8px;
	}
	.layout {
		display: grid;
		grid-template-columns: minmax(280px, 340px) minmax(320px, 640px) minmax(360px, 1fr);
		gap: 16px;
		align-items: start;
	}
	.layout.report-mode {
		grid-template-columns: minmax(260px, 300px) 1fr;
	}
	/* Results tab: independently resizable panes (drag handles between them)
	   instead of the fixed grid tracks above — spec: product-review-results-layout. */
	.layout.resizable {
		display: flex;
		align-items: flex-start;
		gap: 0;
	}
	.layout.resizable .scope-pane {
		flex: 0 1 auto;
		min-width: 0;
	}
	.layout.resizable .main-pane {
		flex: 1 0 240px;
		min-width: 0;
	}
	.layout.resizable .detail-pane {
		flex: 0 1 auto;
		min-width: min(489px, 100%);
	}
	.v-splitter {
		flex: 0 0 auto;
		align-self: stretch;
		width: 9px;
		margin: 0 -1px;
		cursor: col-resize;
		background: transparent;
		position: relative;
	}
	.v-splitter::after {
		content: '';
		position: absolute;
		top: 0;
		bottom: 0;
		left: 4px;
		width: 1px;
		background: var(--border);
	}
	.v-splitter:hover::after {
		background: var(--bronze);
	}
	.title-row.resizable-header {
		height: var(--header-height);
		box-sizing: border-box;
		padding: 15px 0;
		margin: 0;
		flex-wrap: nowrap;
	}
	.h-splitter {
		height: 12px;
		position: relative;
		cursor: row-resize;
		touch-action: none;
		user-select: none;
	}
	.h-splitter::after {
		content: '';
		position: absolute;
		inset: 5px 0;
		background: var(--border);
	}
	.h-splitter:hover::after,
	.h-splitter:focus-visible::after {
		background: var(--bronze);
	}
	.header-drawing {
		flex: 1 1 280px;
		height: 100%;
		overflow: auto;
		min-width: 0;
	}
	.drawing-kept,
	.drawing-pending {
		height: 100%;
		display: flex;
		align-items: center;
		justify-content: center;
		gap: 12px;
	}
	.drawing-kept img,
	.drawing-pending img {
		width: calc(var(--header-height) - 30px);
		height: 100%;
		min-width: 0;
		flex-shrink: 1;
		object-fit: contain;
	}
	.drawing-pending-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
	}
	.drawing-generator {
		max-width: 560px;
		margin: 0 auto;
		display: flex;
		flex-direction: column;
	}
	.drawing-prompt-label {
		font-size: 11px;
		color: var(--subtle);
		margin-bottom: 6px;
	}
	.drawing-generator textarea {
		flex: 1;
		min-height: 48px;
		padding: 9px 11px;
		border: 1px solid var(--border);
		background: var(--bg);
		color: inherit;
		font: inherit;
		font-size: 12px;
		resize: vertical;
	}
	.drawing-generator-actions {
		display: flex;
		align-items: center;
		gap: 4px;
		margin-top: 10px;
	}
	.drawing-model-label {
		font-size: 11px;
		color: var(--subtle);
		margin-right: 2px;
	}
	.drawing-model-select {
		border: 1px solid var(--border);
		background: var(--bg);
		color: inherit;
		font: inherit;
		font-size: 12px;
		padding: 6px 8px;
		margin-right: 8px;
	}
	.drawing-error {
		margin: 8px 0 0;
		font-size: 11px;
		color: var(--red, #c0392b);
	}
	.pane-head {
		display: flex;
		align-items: center;
		gap: 7px;
		padding-bottom: 9px;
		border-bottom: 1px solid var(--border);
		margin-bottom: 8px;
		font:
			500 10px 'DM Mono',
			monospace;
		text-transform: uppercase;
		letter-spacing: 0.08em;
		color: var(--bronze);
	}
	.pane-head span {
		margin-right: auto;
	}
	.scope-pane,
	.main-pane {
		border: 1px solid var(--border);
		background: var(--surface);
		box-shadow: var(--shadow);
		padding: 14px;
	}
	.scope-pane {
		position: sticky;
		top: 0;
		max-height: calc(100vh - 40px);
		overflow: auto;
	}
	.scope-pane.collapsed {
		overflow: hidden;
		padding: 10px 8px;
	}
	.scope-pane.collapsed .pane-head {
		justify-content: center;
		margin-bottom: 0;
		padding-bottom: 0;
		border-bottom: 0;
	}
	.icon-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		padding: 2px;
		color: var(--bronze);
	}

	/* metric-details pane */
	.detail-pane {
		position: sticky;
		top: 0;
		display: flex;
		flex-direction: row;
		align-items: stretch;
		max-height: calc(100vh - 40px);
	}
	.detail-attrs {
		border: 1px solid var(--border);
		background: var(--surface);
		box-shadow: var(--shadow);
		padding: 14px;
		flex: 0 1 auto;
		min-width: min(240px, 100%);
		min-height: 0;
		overflow: auto;
	}
	.detail-title {
		margin: 5px 0 0;
		font-size: 15px;
		letter-spacing: -0.02em;
	}
	.detail-empty {
		padding: 18px 0;
		color: var(--subtle);
		font-size: 12px;
		text-align: center;
	}
	.detail-pdf {
		flex: 1 1 0;
		min-width: min(240px, 100%);
		min-height: 320px;
		border: 1px solid var(--border);
		background: var(--surface);
		box-shadow: var(--shadow);
		overflow: hidden;
		display: flex;
	}
	.detail-pdf .note {
		margin: auto;
	}
	:global(.pdf-highlight) {
		position: absolute;
		background: color-mix(in oklch, var(--bronze) 22%, transparent);
		border: 1px solid var(--bronze);
		pointer-events: none;
	}

	/* tree */
	.tnode-row {
		position: relative;
		display: flex;
		align-items: center;
		gap: 2px;
		padding-left: calc(var(--d) * 13px);
		border-radius: 3px;
	}
	.tnode-row.sel {
		background: color-mix(in oklch, var(--bronze) 12%, transparent);
	}
	.tnode-row.rejected {
		opacity: 0.42;
		text-decoration: line-through;
	}
	.twist,
	.mini,
	.icon {
		border: 0;
		background: transparent;
		color: var(--subtle);
		cursor: pointer;
		display: inline-flex;
		align-items: center;
		justify-content: center;
	}
	.twist {
		width: 16px;
		height: 22px;
		flex-shrink: 0;
	}
	.twist-spacer {
		width: 16px;
		flex-shrink: 0;
	}
	.tnode-label {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: 5px;
		border: 0;
		background: transparent;
		cursor: pointer;
		padding: 4px 2px;
		text-align: left;
	}
	.t-name {
		font-size: 12px;
		font-weight: 600;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.badge {
		flex-shrink: 0;
		padding: 1px 5px;
		border: 1px solid currentColor;
		border-radius: 2px;
		font:
			500 8.5px 'DM Mono',
			monospace;
		text-transform: uppercase;
	}
	.k-product {
		color: var(--bronze);
	}
	.k-module {
		color: var(--violet);
	}
	.k-part {
		color: var(--blue);
	}
	.k-aspect {
		color: var(--green);
	}
	.origin {
		flex-shrink: 0;
		color: var(--subtle);
		font:
			500 8.5px 'DM Mono',
			monospace;
	}
	.ground {
		flex-shrink: 0;
		display: inline-flex;
	}
	.g-object_node {
		color: var(--green);
	}
	.g-keyword_concept {
		color: var(--blue);
	}
	.g-ontology_term {
		color: var(--violet);
	}
	.g-ungrounded {
		color: var(--subtle);
		opacity: 0.5;
	}
	.flag {
		flex-shrink: 0;
		color: var(--red);
		display: inline-flex;
	}
	.t-count {
		flex-shrink: 0;
		margin-left: auto;
		padding: 0 5px;
		border: 1px solid var(--border);
		border-radius: 99px;
		font:
			500 9px 'DM Mono',
			monospace;
		color: var(--subtle);
	}
	.tnode-actions {
		position: absolute;
		inset-inline-end: 0;
		background: var(--surface);
		display: flex;
		gap: 1px;
		opacity: 0;
		pointer-events: none;
		transition: opacity 120ms;
	}
	.tnode-row:hover .tnode-actions,
	.tnode-row:focus-within .tnode-actions {
		opacity: 1;
		pointer-events: auto;
	}
	.mini {
		width: 20px;
		height: 20px;
		font-size: 11px;
	}
	.mini:hover {
		color: var(--text);
	}
	.mini:disabled {
		opacity: 0.4;
	}
	.add-row {
		display: flex;
		gap: 5px;
		margin: 4px 0 6px;
		padding-left: calc(var(--d) * 13px + 18px);
	}
	.add-row input {
		flex: 1;
		min-width: 0;
		padding: 5px 7px;
		border: 1px solid var(--border);
		background: var(--bg);
		font-size: 11px;
	}
	.add-row select {
		padding: 5px;
		border: 1px solid var(--border);
		background: var(--bg);
		font-size: 11px;
	}
	.add-row .mini {
		width: auto;
		padding: 0 8px;
		border: 1px solid var(--border);
		font-size: 11px;
	}

	/* filters + results */
	.filters {
		display: flex;
		gap: 8px;
		margin-bottom: 12px;
		flex-wrap: wrap;
	}
	.filters select,
	.filters input {
		padding: 7px 9px;
		border: 1px solid var(--border);
		background: var(--bg);
		font-size: 11px;
	}
	.filters select,
	.filters input {
		flex: 1 1 0;
		min-width: 0;
		box-sizing: border-box;
	}
	.doc-nav {
		display: flex;
		gap: 8px;
		flex: 1 1 100%;
	}
	.doc-nav button {
		flex: 1 1 0;
		min-width: 0;
		padding: 4px 8px;
		border: 1px solid var(--border);
		background: var(--bg);
		font-size: 11px;
		cursor: pointer;
	}
	.doc-nav button:hover:not(:disabled) {
		background: color-mix(in oklch, var(--bronze) 12%, transparent);
	}
	.doc-nav button:disabled {
		opacity: 0.4;
		cursor: default;
	}

	.result-group {
		margin-bottom: 10px;
	}
	.group-head {
		width: 100%;
		display: flex;
		align-items: center;
		gap: 6px;
		padding: 7px 8px;
		border: 0;
		border-left: 2px solid var(--bronze);
		background: color-mix(in oklch, var(--bronze) 6%, transparent);
		cursor: pointer;
		font-size: 11px;
		text-align: left;
	}
	.group-head.sel {
		background: color-mix(in oklch, var(--bronze) 14%, transparent);
	}
	.scope-group .group-head {
		border-left-color: var(--subtle);
		background: color-mix(in oklch, var(--subtle) 8%, transparent);
	}
	.g-label {
		font-weight: 700;
	}
	.g-count {
		margin-left: auto;
		font:
			500 10px 'DM Mono',
			monospace;
		color: var(--subtle);
	}

	.rcard-list {
		display: grid;
		gap: 8px;
		padding: 8px;
	}
	/* Scoped under .pmr-shell so these beat `.pmr-shell button { color: inherit }`. */
	.pmr-shell .rcard {
		width: 100%;
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding: 10px;
		border: 1px solid var(--border);
		border-radius: 6px;
		background: var(--bg);
		color: var(--text);
		cursor: pointer;
		text-align: left;
		font-size: 11px;
	}
	.pmr-shell .rcard:hover {
		border-color: var(--bronze);
	}
	.pmr-shell .rcard.sel {
		background: var(--surface);
		border-color: var(--bronze);
	}
	.pmr-shell.dark .rcard.sel {
		background: color-mix(in oklch, var(--bronze) 24%, var(--surface));
	}
	.rc-row {
		display: flex;
		flex-wrap: wrap;
		gap: 4px 14px;
		min-width: 0;
	}
	.rc-kv {
		display: inline-flex;
		align-items: baseline;
		gap: 5px;
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.rc-k {
		font-size: 10px;
	}
	.rc-v {
		font-weight: 600;
	}
	.pmr-shell .rcard .rc-k {
		color: var(--subtle);
	}
	.empty-state {
		padding: 40px 0;
		text-align: center;
		color: var(--subtle);
		font-size: 12px;
	}

	/* Standard columns use the page palette in both light and dark mode. */
	.layout.report-mode .main-pane {
		flex: 1 1 0;
		min-width: 0;
		padding: 0;
	}
	.layout.resizable.report-mode .detail-pane {
		min-width: min(240px, 100%);
		height: calc(100vh - 200px);
	}
	.layout.report-mode .detail-attrs {
		flex: 1;
	}
	.standards-report {
		background: var(--bg);
		overflow: auto;
		max-height: calc(100vh - 200px);
	}
	.standards-columns {
		display: grid;
		column-gap: 5px;
		min-width: 0;
		align-items: stretch;
	}
	.standard-column {
		background: var(--surface);
		display: flex;
		flex-direction: column;
		min-height: 0;
		min-width: 0;
		border-right: 1px solid var(--border);
	}
	.standard-column h3 {
		position: sticky;
		top: 0;
		z-index: 1;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		margin: 0;
		padding: 16px;
		font-size: 14px;
		background: var(--surface);
		border-bottom: 2px solid var(--bronze);
	}
	.standard-column h3 span {
		color: var(--bronze);
		font-variant-numeric: tabular-nums;
	}
	.standard-list-handle {
		display: flex;
		align-items: center;
		gap: 6px;
		min-width: 0;
		padding: 4px 0;
		border: 0;
		background: transparent;
		color: inherit;
		font: inherit;
		text-align: left;
		cursor: grab;
		touch-action: none;
		user-select: none;
	}
	.standard-list-handle:active { cursor: grabbing; }
	.standard-list-handle:focus-visible { outline: 2px solid var(--bronze); outline-offset: 4px; }
	.standard-column.list-dragging { opacity: 0.5; }
	.standard-column.list-drop-target { outline: 2px solid var(--bronze); outline-offset: -2px; }
	.standard-cards {
		flex: 1;
		min-height: 0;
		overflow: auto;
		display: flex;
		flex-direction: column;
		gap: 12px;
		padding: 14px;
	}
	.standard-cards :global(.rcard) {
		flex-shrink: 0;
	}
	.report-row-splitter {
		height: 30px;
		margin: 0;
	}
	.report-row-splitter::after {
		inset: 14px 0;
	}
	.report-row-splitter::before {
		content: '';
		position: absolute;
		z-index: 1;
		top: 13px;
		left: calc(50% - 20px);
		width: 40px;
		height: 4px;
		border-radius: 2px;
		background: var(--subtle);
	}
	.standard-empty {
		margin: 12px 0;
		color: var(--subtle);
		font-size: 12px;
	}

	/* metric-details attrs (formerly the evidence drawer) */
	.drawer-fields {
		display: grid;
		grid-template-columns: minmax(0, 108px) minmax(0, 1fr);
		gap: 9px 12px;
		margin: 14px 0 0;
		font-size: 12px;
	}
	.drawer-fields dt {
		color: var(--subtle);
		font:
			500 9px 'DM Mono',
			monospace;
		text-transform: uppercase;
		letter-spacing: 0.05em;
		padding-top: 2px;
	}
	.drawer-fields dd {
		min-width: 0;
		overflow-wrap: anywhere;
		margin: 0;
		word-break: break-word;
	}
	.drawer-fields .field-link {
		color: var(--bronze);
		font-family: 'DM Mono', monospace;
		border: 0;
		background: none;
		padding: 0;
		font-size: inherit;
		cursor: pointer;
	}
	.full-details-btn {
		width: 100%;
		justify-content: center;
		margin-top: 14px;
	}

	/* document record dialog */
	.doc-dialog-overlay {
		position: fixed;
		inset: 0;
		z-index: 50;
		display: flex;
		align-items: center;
		justify-content: center;
		padding: 24px;
		background: rgba(15, 23, 42, 0.62);
	}
	.doc-dialog {
		display: flex;
		flex-direction: column;
		width: min(760px, calc(100vw - 48px));
		max-height: calc(100vh - 48px);
		overflow: hidden;
		border-radius: 12px;
		background: var(--surface);
		border: 1px solid var(--border);
		box-shadow: var(--shadow);
	}
	.doc-dialog-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		padding: 12px 16px;
		border-bottom: 1px solid var(--border);
		flex-shrink: 0;
	}
	.doc-dialog-head h3 {
		margin: 0;
		font-size: 14px;
		font-weight: 600;
		color: var(--text);
	}
	.doc-dialog-body {
		padding: 16px;
		overflow-y: auto;
		display: flex;
		flex-direction: column;
		gap: 16px;
	}
	.doc-dialog-section-title {
		font-size: 12px;
		font-weight: 600;
		color: var(--subtle);
		margin-bottom: 6px;
	}
	.doc-dialog-rows {
		border: 1px solid var(--border);
		border-radius: 8px;
		padding: 6px 8px;
	}
	.doc-dialog-row {
		display: flex;
		align-items: baseline;
		gap: 8px;
		min-height: 20px;
		padding: 2px 0;
	}
	.doc-dialog-key {
		width: 160px;
		flex-shrink: 0;
		font-size: 12px;
		color: var(--subtle);
		word-break: break-all;
	}
	.doc-dialog-value {
		font-size: 12px;
		color: var(--text);
		word-break: break-word;
		flex: 1;
		min-width: 0;
	}

	@container pmr-review (min-width: 901px) {
		/* Keep each results pane within the space below the review tabs. */
		.embedded .layout.resizable:not(.report-mode) {
			align-items: stretch;
			overflow: hidden;
		}
		.embedded .layout:not(.report-mode) > .scope-pane,
		.embedded .layout:not(.report-mode) > .main-pane,
		.embedded .layout:not(.report-mode) > .detail-pane {
			min-height: 0;
			max-height: none;
		}
		.embedded .layout:not(.report-mode) > .main-pane {
			overflow: auto;
			overscroll-behavior: contain;
			scrollbar-gutter: stable;
		}
		.embedded .layout.report-mode > .detail-pane {
			height: 100%;
			max-height: 100%;
		}
		.embedded .detail-pdf {
			min-height: 0;
		}
	}

	@container pmr-review (max-width: 900px) {
		.layout,
		.layout.report-mode {
			grid-template-columns: 1fr;
		}
		.layout.resizable {
			flex-direction: column;
		}
		.layout.resizable .scope-pane,
		.layout.resizable .main-pane,
		.layout.resizable .detail-pane {
			width: 100% !important;
			flex: 1 1 auto;
		}
		.scope-pane,
		.detail-pane {
			position: static;
			max-height: 340px;
		}
		.detail-pane {
			flex-direction: column;
		}
		.detail-attrs {
			width: auto !important;
			max-height: none;
		}
		.v-splitter {
			display: none;
		}
		.title-actions,
		.drawing-generator-actions {
			flex-wrap: wrap;
		}
	}
	@media (prefers-reduced-motion: reduce) {
		.pmr-shell :global(*) {
			animation-duration: 0.01ms !important;
			transition-duration: 0.01ms !important;
		}
	}
</style>
