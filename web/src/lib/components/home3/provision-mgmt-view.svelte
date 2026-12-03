<script lang="ts">
	import { provisionTableReferences } from './provision-table-references';
	import { m as i18n } from '$lib/paraglide/messages.js';
	import { tick, untrack, type Snippet } from 'svelte';
	import { browser } from '$app/environment';
	import {
		listKbProvisions,
		getKbInput,
		getRawLines,
		extractKbProvisions,
		saveExtractedKbProvisions,
		updateRawLine,
		type KbInputRecord,
		type KbProvisionRecord,
		type KbDroppedProvision,
		type KbMetricSource,
		type ExtractedKbProvision,
		type GoldRun,
		type RawLine
	} from '$lib/services/kbService';
	import KbInputRecordBrowser from '$lib/components/home3/kb-input-record-browser.svelte';
	import { GoldRunFilter, goldRunBadges } from '$lib/components/home3/gold-run-filter.svelte';
	import GoldRunFilters from '$lib/components/home3/gold-run-filters.svelte';
	import { kbInputRecordKey } from '$lib/components/home3/metric-benchmark-record';
	import PdfViewWindow from '$lib/components/home3/pdf-view-window.svelte';
	import type { PdfPageViewport } from '$lib/components/home3/shared-pdf-viewer.svelte';
	import SquarePenIcon from '@lucide/svelte/icons/square-pen';
	import Trash2Icon from '@lucide/svelte/icons/trash-2';
	import ListPlusIcon from '@lucide/svelte/icons/list-plus';
	import ListIcon from '@lucide/svelte/icons/list';
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import ArrowLeftIcon from '@lucide/svelte/icons/arrow-left';
	import ChevronLeftIcon from '@lucide/svelte/icons/chevron-left';
	import ChevronRightIcon from '@lucide/svelte/icons/chevron-right';
	import PanelLeftCloseIcon from '@lucide/svelte/icons/panel-left-close';
	import PanelLeftOpenIcon from '@lucide/svelte/icons/panel-left-open';
	import ActivityIcon from '@lucide/svelte/icons/activity';
	import TagIcon from '@lucide/svelte/icons/tag';
	import MapPinIcon from '@lucide/svelte/icons/map-pin';
	import TypeIcon from '@lucide/svelte/icons/type';
	import BookOpenIcon from '@lucide/svelte/icons/book-open';
	import HashIcon from '@lucide/svelte/icons/hash';
	import CalendarIcon from '@lucide/svelte/icons/calendar';
	import BoxIcon from '@lucide/svelte/icons/box';

	// 'testbed' is Gold Provisions: read-only gold provisions (testbed.provisions) written by the
	// extract-provisions-benchmark skill, one record-list entry per run, plus each run's dropped
	// candidates. Extract, save and line editing are production-only.
	let {
		darkMode = true,
		onFocusModeChange,
		onProvisionDetailsChange,
		onProvisionDetailsClose,
		source = 'kb',
		embedded = false,
		record = null,
		onSelectProvision
	}: {
		darkMode: boolean;
		onFocusModeChange?: (focused: boolean) => void;
		onProvisionDetailsChange?: (details: Snippet | null) => void;
		onProvisionDetailsClose?: () => void;
		source?: KbMetricSource;
		embedded?: boolean;
		record?: KbInputRecord | null;
		onSelectProvision?: (id: number | null) => void;
	} = $props();
	const gold = new GoldRunFilter('provisions', { allowAllVersions: true });
	$effect(() => {
		if (source === 'testbed') void gold.load();
	});
	let provisionView = $state<'gold' | 'dropped'>('gold');
	let goldRows = $state<KbProvisionRecord[]>([]);
	let droppedRows = $state<KbProvisionRecord[]>([]);
	let selectedRecordKey = $state<string | null>(null);

	// ---------- Aesthetic tokens: "archival reading room" ----------
	let pageBg = $derived(darkMode ? '#0E1116' : '#F5F1E8');
	let docFrameBg = $derived(darkMode ? '#0A0D14' : '#E4DED0');
	let tableHeadBg = $derived(darkMode ? '#181D27' : '#EBE4D3');
	let dialogSectionBg = $derived(darkMode ? '#171C26' : '#F7F2E6');
	let dialogInputBg = $derived(darkMode ? '#1A202B' : '#FFFFFF');
	let dialogInputLine = $derived(darkMode ? 'rgba(255,255,255,0.08)' : 'rgba(26,20,16,0.12)');
	let panelBg = $derived(darkMode ? '#161A22' : '#FBF8F0');
	let panelBgAlt = $derived(darkMode ? '#1C212C' : '#F0EADB');
	let filterControlBg = $derived(darkMode ? '#303A4B' : '#FFFFFF');
	let inkLine = $derived(darkMode ? '#2A3140' : '#D7CFB8');
	let inkLineSoft = $derived(darkMode ? '#1F2530' : '#E5DEC8');
	let textPrimary = $derived(darkMode ? '#EDE7D3' : '#1A1410');
	let textSecondary = $derived(darkMode ? '#B5AE94' : '#5C5345');
	let textMuted = $derived(darkMode ? '#7C7560' : '#8F8472');
	let brass = $derived(darkMode ? '#D4A24C' : '#B8801E');
	let brassFaint = $derived(darkMode ? 'rgba(212,162,76,0.12)' : 'rgba(184,128,30,0.10)');
	let crimson = $derived(darkMode ? '#C8553D' : '#A23E26');
	let crimsonFaint = $derived(darkMode ? 'rgba(200,85,61,0.18)' : 'rgba(162,62,38,0.12)');
	let teal = $derived(darkMode ? '#5DAFA8' : '#2D7B73');

	const fontSerif = "'Cormorant Garamond', 'Playfair Display', Georgia, serif";
	const fontMono = "'JetBrains Mono', 'IBM Plex Mono', monospace";
	const fontSans = "'Inter Tight', system-ui, sans-serif";
	// ---------- State ----------
	let recordBrowserFolded = $state(false);
	let inputRecordsFolded = $state(false);
	let keywordFilter = $state('');
	let confidenceFilter = $state('');
	let provisionNameFilter = $state('');
	let provisionIdFilter = $state('');
	let descriptionFilter = $state('');
	let provisionOrder = $state('source');
	let metricNameDropdownValue = $state<number | ''>('');
	let currentInput = $state<KbInputRecord | null>(null);
	let metrics = $state<KbProvisionRecord[]>([]);
	let selectedMetricId = $state<number | null>(null);
	let metricsList: HTMLDivElement | undefined = $state();
	let highlightSelectionVersion = $state(0);
	let loading = $state(false);
	let errorMsg = $state('');

	let rawLines = $state<RawLine[]>([]);
	let rawLoading = $state(false);
	let rawError = $state('');
	// Document viewer state
	let showLines = $state(false);
	let editLineMode = $state(false);
	let deleteLineMode = $state(false);
	let addLineOpen = $state(false);
	let addMetricOpen = $state(false);
	let addMetricEditKey = $state<string | null>(null);
	let addMetricEditContent = $state('');
	let addMetricBusyAction = $state<'line' | 'extract' | 'save' | 'provision' | null>(null);
	let extractedMetricsPreview = $state<ExtractedKbProvision[]>([]);
	let pdfSelectedLines = $state<number[]>([]);
	let pdfDragPreviewLines = $state<number[]>([]);
	// Dedicated buffer for the Add Metric dialog, set during drag-select and
	// cleared only when the dialog closes. Not affected by the click-away handler
	// that clears pdfSelectedLines on outside clicks.
	let addMetricBufferLines = $state<number[]>([]);
	let editingLineKey = $state<string | null>(null);
	let editingLineContent = $state('');
	let newLineContent = $state('');
	let newLineType = $state('text');
	let docPage = $state<number>(1);
	let addMetricBusy = $derived(addMetricBusyAction !== null);

	let fileUrl = $derived.by(() => {
		if (!currentInput) return '';
		return `/api/v1/kb/inputs/${currentInput.id}/file#page=${docPage}&zoom=page-width`;
	});

	let isPdf = $derived((currentInput?.type ?? '').toLowerCase() === 'pdf');
	let isText = $derived(
		['text', 'markdown', 'json', 'xml', 'typst', 'html'].includes(
			(currentInput?.type ?? '').toLowerCase()
		)
	);

	let pdfNumPages = $state(0);
	let pdfZoom = $state(0.5);
	let canvasW = $state(0);
	let canvasH = $state(0);
	let hoveredCanvasAttr = $state<string | null>(null);
	let activeGroupKey = $state<string | null>(null);

	// ---------- Focus-mode chart/PDF split (chart 2/3, PDF 1/3, draggable) ----------
	const FOCUS_PDF_MIN = 280;
	const FOCUS_PDF_MAX = 1460;
	const FOCUS_PDF_DEFAULT = 480;
	const FOCUS_PDF_WIDTH_KEY = 'metrics:focus-pdf-width';
	let focusPdfWidth = $state(FOCUS_PDF_DEFAULT);
	let focusResizing = $state(false);

	function clampFocusPdfWidth(value: number) {
		if (!Number.isFinite(value)) return FOCUS_PDF_DEFAULT;
		// Cap the PDF panel at 75% of the viewport so the Info Panel always has
		// at least 25% of the window width.
		const maxPdf = browser ? Math.round(window.innerWidth * 0.75) : FOCUS_PDF_MAX;
		return Math.max(FOCUS_PDF_MIN, Math.min(maxPdf, Math.round(value)));
	}

	function persistFocusPdfWidth(next: number) {
		focusPdfWidth = clampFocusPdfWidth(next);
		if (browser) localStorage.setItem(FOCUS_PDF_WIDTH_KEY, String(focusPdfWidth));
	}

	$effect(() => {
		if (!browser) return;
		const saved = Number(localStorage.getItem(FOCUS_PDF_WIDTH_KEY));
		if (Number.isFinite(saved) && saved > 0) {
			focusPdfWidth = clampFocusPdfWidth(saved);
			return;
		}
		// First-load default: PDF at ~1/3 of viewport so the chart gets ~2/3.
		focusPdfWidth = clampFocusPdfWidth(Math.round(window.innerWidth / 3));
	});

	function startFocusResize(event: PointerEvent) {
		event.preventDefault();
		const startX = event.clientX;
		const startWidth = focusPdfWidth;
		focusResizing = true;
		document.body.style.cursor = 'col-resize';
		document.body.style.userSelect = 'none';
		const move = (e: PointerEvent) => persistFocusPdfWidth(startWidth - (e.clientX - startX));
		const up = () => {
			focusResizing = false;
			document.body.style.cursor = '';
			document.body.style.userSelect = '';
			window.removeEventListener('pointermove', move);
			window.removeEventListener('pointerup', up);
			window.removeEventListener('pointercancel', up);
		};
		window.addEventListener('pointermove', move);
		window.addEventListener('pointerup', up, { once: true });
		window.addEventListener('pointercancel', up, { once: true });
	}

	function onFocusResizerKeydown(event: KeyboardEvent) {
		if (event.key === 'ArrowLeft') {
			event.preventDefault();
			persistFocusPdfWidth(focusPdfWidth + 24);
		} else if (event.key === 'ArrowRight') {
			event.preventDefault();
			persistFocusPdfWidth(focusPdfWidth - 24);
		}
	}
	// ---------- Group info panel width (draggable) ----------
	const GIP_WIDTH_KEY = 'metrics:info-panel-width';
	const GIP_WIDTH_MIN = 220;
	const GIP_WIDTH_MAX = 620;
	let gipWidth = $state<number | null>(null);
	let gipResizing = $state(false);

	$effect(() => {
		if (!browser) return;
		const saved = Number(localStorage.getItem(GIP_WIDTH_KEY));
		if (Number.isFinite(saved) && saved >= GIP_WIDTH_MIN && saved <= GIP_WIDTH_MAX) {
			gipWidth = saved;
		}
	});

	function startGipResize(event: PointerEvent) {
		event.preventDefault();
		const startX = event.clientX;
		const startWidth = gipWidth ?? 340;
		gipResizing = true;
		document.body.style.cursor = 'col-resize';
		document.body.style.userSelect = 'none';
		const move = (e: PointerEvent) => {
			const next = Math.max(
				GIP_WIDTH_MIN,
				Math.min(GIP_WIDTH_MAX, Math.round(startWidth + (e.clientX - startX)))
			);
			gipWidth = next;
			if (browser) localStorage.setItem(GIP_WIDTH_KEY, String(next));
		};
		const up = () => {
			gipResizing = false;
			document.body.style.cursor = '';
			document.body.style.userSelect = '';
			window.removeEventListener('pointermove', move);
			window.removeEventListener('pointerup', up);
			window.removeEventListener('pointercancel', up);
		};
		window.addEventListener('pointermove', move);
		window.addEventListener('pointerup', up, { once: true });
		window.addEventListener('pointercancel', up, { once: true });
	}

	function onGipResizerKeydown(event: KeyboardEvent) {
		if (event.key === 'ArrowLeft') {
			event.preventDefault();
			const next = Math.max(GIP_WIDTH_MIN, Math.min(GIP_WIDTH_MAX, (gipWidth ?? 340) - 16));
			gipWidth = next;
			if (browser) localStorage.setItem(GIP_WIDTH_KEY, String(next));
		} else if (event.key === 'ArrowRight') {
			event.preventDefault();
			const next = Math.max(GIP_WIDTH_MIN, Math.min(GIP_WIDTH_MAX, (gipWidth ?? 340) + 16));
			gipWidth = next;
			if (browser) localStorage.setItem(GIP_WIDTH_KEY, String(next));
		}
	}

	// ---------- Provisions list width (draggable) ----------
	const PROV_LIST_WIDTH_KEY = 'metrics:provisions-list-width';
	const PROV_LIST_WIDTH_MIN = 260;
	const PROV_LIST_WIDTH_MAX = 640;
	const PROV_LIST_WIDTH_DEFAULT = 360;
	let provListWidth = $state(PROV_LIST_WIDTH_DEFAULT);
	let provListResizing = $state(false);

	function clampProvListWidth(value: number) {
		return Math.max(PROV_LIST_WIDTH_MIN, Math.min(PROV_LIST_WIDTH_MAX, Math.round(value)));
	}

	$effect(() => {
		if (!browser) return;
		const saved = Number(localStorage.getItem(PROV_LIST_WIDTH_KEY));
		if (Number.isFinite(saved) && saved >= PROV_LIST_WIDTH_MIN && saved <= PROV_LIST_WIDTH_MAX) {
			provListWidth = saved;
		}
	});

	function startProvListResize(event: PointerEvent) {
		event.preventDefault();
		const startX = event.clientX;
		const startWidth = provListWidth;
		provListResizing = true;
		document.body.style.cursor = 'col-resize';
		document.body.style.userSelect = 'none';
		const move = (e: PointerEvent) => {
			const next = clampProvListWidth(startWidth + (e.clientX - startX));
			provListWidth = next;
			if (browser) localStorage.setItem(PROV_LIST_WIDTH_KEY, String(next));
		};
		const up = () => {
			provListResizing = false;
			document.body.style.cursor = '';
			document.body.style.userSelect = '';
			window.removeEventListener('pointermove', move);
			window.removeEventListener('pointerup', up);
			window.removeEventListener('pointercancel', up);
		};
		window.addEventListener('pointermove', move);
		window.addEventListener('pointerup', up, { once: true });
		window.addEventListener('pointercancel', up, { once: true });
	}

	function onProvListResizerKeydown(event: KeyboardEvent) {
		if (event.key === 'ArrowLeft') {
			event.preventDefault();
			provListWidth = clampProvListWidth(provListWidth - 16);
			if (browser) localStorage.setItem(PROV_LIST_WIDTH_KEY, String(provListWidth));
		} else if (event.key === 'ArrowRight') {
			event.preventDefault();
			provListWidth = clampProvListWidth(provListWidth + 16);
			if (browser) localStorage.setItem(PROV_LIST_WIDTH_KEY, String(provListWidth));
		}
	}

	type NormalizedSpan = { page_number: number; line_number: number };

	function toPositiveInt(v: unknown): number | null {
		const n = typeof v === 'string' ? Number(v.trim()) : Number(v);
		if (!Number.isFinite(n)) return null;
		const i = Math.trunc(n);
		return i > 0 ? i : null;
	}

	// Maps line_number → page_number, built from the loaded raw lines.
	let lineNumToPage = $derived.by(() => {
		const map = new Map<number, number>();
		for (const ln of rawLines) {
			if (!map.has(ln.line_number)) map.set(ln.line_number, ln.page_number);
		}
		return map;
	});

	// Provision source_line_spans are now canonical line-only spans such as "90"
	// or "90-93". Legacy "page:line" strings and {page_number, line_number}
	// objects are still accepted while older rows are being read back.
	function normalizeMetricSpans(m: KbProvisionRecord | undefined): NormalizedSpan[] {
		const raw = (m as { source_line_spans?: unknown })?.source_line_spans;
		if (!Array.isArray(raw)) return [];
		const out: NormalizedSpan[] = [];
		const pushLine = (lineNo: number, pageNo?: number | null) => {
			const page = pageNo && pageNo > 0 ? pageNo : lineNumToPage.get(lineNo);
			if (page) out.push({ page_number: page, line_number: lineNo });
		};
		const pushRange = (start: number, end: number, pageNo?: number | null) => {
			for (let lineNo = start; lineNo <= end && lineNo <= start + 200; lineNo += 1) {
				pushLine(lineNo, pageNo);
			}
		};
		for (const item of raw) {
			if (typeof item === 'string') {
				const s = item.trim().replace(/^\[|\]$/g, '');
				const pageLine = s.match(/^(\d+)\s*:\s*(\d+)$/);
				if (pageLine) {
					pushLine(parseInt(pageLine[2], 10), parseInt(pageLine[1], 10));
					continue;
				}
				const range = s.match(/^(\d+)\s*-\s*(\d+)$/);
				if (range) {
					pushRange(parseInt(range[1], 10), parseInt(range[2], 10));
				} else {
					const n = parseInt(s, 10);
					if (n > 0) pushLine(n);
				}
			} else if (typeof item === 'number' && item > 0) {
				pushLine(Math.trunc(item));
			} else if (item && typeof item === 'object') {
				const obj = item as Record<string, unknown>;
				const l = toPositiveInt(obj.line_number ?? obj.line ?? obj.line_no ?? obj.lineNo);
				const p = toPositiveInt(obj.page_number ?? obj.page ?? obj.page_no ?? obj.pageNo);
				if (l) pushLine(l, p);
			}
		}
		return out;
	}

	let highlightKeys = $derived.by(() => {
		const s = new Set<string>();
		if (selectedMetricId == null) return s;
		const m = metrics.find((x) => x.id === selectedMetricId);
		for (const span of normalizeMetricSpans(m)) {
			s.add(`${span.page_number}:${span.line_number}`);
		}
		return s;
	});

	let rawLineByKey = $derived.by(() => {
		const map = new Map<string, RawLine>();
		for (const ln of rawLines) {
			map.set(`${ln.page_number}:${ln.line_number}`, ln);
		}
		return map;
	});

	let selectedLinesByPage = $derived.by(() => {
		const map = new Map<number, RawLine[]>();
		if (selectedMetricId == null) return map;
		const metric = metrics.find((x) => x.id === selectedMetricId);
		const spans = normalizeMetricSpans(metric);
		if (spans.length === 0) return map;
		for (const span of spans) {
			const ln = rawLineByKey.get(`${span.page_number}:${span.line_number}`);
			if (ln && Array.isArray(ln.coords) && ln.coords.length >= 4) {
				const arr = map.get(span.page_number) ?? [];
				arr.push(ln);
				map.set(span.page_number, arr);
			}
		}
		return map;
	});

	let selectedMetric = $derived.by(() => {
		if (selectedMetricId == null) return null;
		return metrics.find((x) => x.id === selectedMetricId) ?? null;
	});
	let selectedTableReferences = $derived(provisionTableReferences(
		selectedMetric?.location_type,
		selectedMetric?.provision,
		selectedMetric?.source_table_rows ?? [],
		rawLines.filter((line) => normalizeMetricSpans(selectedMetric ?? undefined).some((span) => span.line_number === line.line_number))
	));

	// ---------- Keyword filter + provision name nav ----------
	let allKeywords = $derived.by(() => {
		const set = new Set<string>();
		for (const m of metrics) {
			for (const kw of m.provision_keywords ?? []) set.add(kw);
			for (const kw of m.provision_keywords_en ?? []) set.add(kw);
		}
		return [...set].sort((a, b) => a.localeCompare(b));
	});

	// Flattens kb.provisions.category_paths (which may be an array of path
	// strings, an array of {category_path:[{name}]} payloads, or an array of
	// [{name}] chains) into a list of "a/b/c" path strings for display.
	function provisionCategoryStrings(raw: unknown): string[] {
		if (!Array.isArray(raw)) return [];
		const out: string[] = [];
		const namesOf = (segs: unknown): string => {
			if (!Array.isArray(segs)) return '';
			return segs
				.map((s) =>
					typeof s === 'string'
						? s
						: s && typeof s === 'object'
							? String((s as Record<string, unknown>).name ?? '')
							: ''
				)
				.map((s) => s.trim())
				.filter((s) => s !== '')
				.join('/');
		};
		for (const item of raw) {
			if (typeof item === 'string') {
				const v = item.trim();
				if (v) out.push(v);
			} else if (Array.isArray(item)) {
				const path = namesOf(item);
				if (path) out.push(path);
			} else if (item && typeof item === 'object') {
				const obj = item as Record<string, unknown>;
				const path = namesOf(obj.category_path) || String(obj.path ?? obj.name ?? '').trim();
				if (path) out.push(path);
			}
		}
		return out;
	}

	type AttrKind = 'text' | 'chips' | 'lines';
	type LineEntry = { head: string; content: string; lineType: string };
	type AttrDef = {
		key: string;
		label: string;
		icon: any;
		kind: AttrKind;
		value: string; // formatted value for `text` kind, joined for chips/lines summary
		items: string[]; // for `chips` and `lines` kinds (joined head + content for lines)
		entries: LineEntry[]; // structured per-line entries for `lines` kind
		count: number; // 1 for scalars with a value, items.length for lists, 0 if empty
		hasValue: boolean;
	};
	type SatelliteNode = AttrDef & {
		x: number;
		y: number;
		wire: { x1: number; y1: number; x2: number; y2: number };
	};
	type GroupNode = {
		key: string;
		label: string;
		icon: any;
		count: number; // total number of attributes in the group
		filledCount: number; // number of attributes with a value
		hasValue: boolean;
		x: number;
		y: number;
		wire: { x1: number; y1: number; x2: number; y2: number };
		satellites: SatelliteNode[];
		attrs: AttrDef[];
	};
	type MetricsCanvas = {
		W: number;
		H: number;
		Rc: number;
		Rgn: number;
		Rsn: number;
		cx: number;
		cy: number;
		metricLabel: string;
		metricSubLabel: string;
		groups: GroupNode[];
	};

	function buildMetricGroupAttrs(
		m: KbProvisionRecord,
		spans: NormalizedSpan[],
		lineByKey: Map<string, RawLine>
	): {
		metadata: AttrDef[];
		statement: AttrDef[];
		context: AttrDef[];
		objects: AttrDef[];
		provenance: AttrDef[];
		grounding: AttrDef[];
	} {
		const fmt = (v: unknown): string => (v == null || v === '' ? '' : String(v));
		const has = (v: unknown): boolean => v != null && v !== '';
		const textAttr = (
			key: string,
			label: string,
			icon: any,
			value: string,
			hasValue: boolean
		): AttrDef => ({
			key,
			label,
			icon,
			kind: 'text',
			value,
			items: [],
			entries: [],
			count: hasValue ? 1 : 0,
			hasValue
		});
		const chipsAttr = (
			key: string,
			label: string,
			icon: any,
			items: string[],
			value: string
		): AttrDef => ({
			key,
			label,
			icon,
			kind: 'chips',
			value,
			items,
			entries: [],
			count: items.length,
			hasValue: items.length > 0
		});
		const linesAttr = (key: string, label: string, icon: any, entries: LineEntry[]): AttrDef => {
			const items = entries.map((e) => (e.content ? `${e.head}: ${e.content}` : e.head));
			return {
				key,
				label,
				icon,
				kind: 'lines',
				value: items.join('\n'),
				items,
				entries,
				count: entries.length,
				hasValue: entries.length > 0
			};
		};

		const kwItems = (m.provision_keywords ?? []).filter(
			(v) => typeof v === 'string' && v.trim() !== ''
		);
		const categoryItems = provisionCategoryStrings(m.category_paths);

		const metadata: AttrDef[] = [
			textAttr('provision_id', 'ID', HashIcon, String(m.id), true),
			textAttr('name', i18n.provision_mgmt_name(), TypeIcon, fmt(m.prov_name), has(m.prov_name)),
			textAttr('type', i18n.provision_mgmt_type_2(), ListIcon, fmt(m.provision_type), has(m.provision_type)),
			...(source === 'testbed'
				? [textAttr('kind', i18n.provision_mgmt_kind(), ListIcon, fmt(m.provision_kind), has(m.provision_kind))]
				: []),
			textAttr(
				'confidence',
				i18n.provision_mgmt_confidence(),
				ActivityIcon,
				confidencePct(m.confidence),
				m.confidence != null
			),
			textAttr(
				'explicit',
				i18n.provision_mgmt_explicit(),
				CalendarIcon,
				m.is_explicit == null ? '' : m.is_explicit ? 'true' : 'false',
				m.is_explicit != null
			),
			textAttr(
				'need_verify',
				i18n.provision_mgmt_verify(),
				ActivityIcon,
				m.need_verify == null ? '' : m.need_verify ? 'true' : 'false',
				m.need_verify != null
			)
		];

		const statement: AttrDef[] = [
			textAttr('provision', i18n.provision_mgmt_provision(), FileTextIcon, fmt(m.provision), has(m.provision)),
			textAttr('subject', i18n.provision_mgmt_subject(), TypeIcon, fmt(m.provision_subject), has(m.provision_subject)),
			textAttr('desc', i18n.provision_mgmt_desc(), BookOpenIcon, fmt(m.prov_desc), has(m.prov_desc))
		];

		const context: AttrDef[] = [
			textAttr('context', i18n.provision_mgmt_context(), BookOpenIcon, fmt(m.prov_context), has(m.prov_context)),
			chipsAttr('keywords', i18n.provision_mgmt_keywords(), TagIcon, kwItems, kwItems.join(', ')),
			chipsAttr('categories', i18n.provision_mgmt_categories(), MapPinIcon, categoryItems, categoryItems.join(', '))
		];

		// kb.artifact_objects rows extracted for this provision (joined on
		// prov_id = artifact_id), paired with their reconciled
		// kb.object_nodes canonical name where one exists yet.
		const objectLinks = m.objects ?? [];
		const artifactObjectItems = objectLinks
			.map((o) => o.artifact_object)
			.filter((v) => typeof v === 'string' && v.trim() !== '');
		const objectNodeItems = objectLinks
			.map((o) => o.object_node)
			.filter((v): v is string => typeof v === 'string' && v.trim() !== '');
		const objects: AttrDef[] = [
			chipsAttr(
				'artifact_object',
				i18n.provision_mgmt_artifact_object(),
				BoxIcon,
				artifactObjectItems,
				artifactObjectItems.join(', ')
			),
			chipsAttr('object_nodes', i18n.provision_mgmt_object_nodes(), BoxIcon, objectNodeItems, objectNodeItems.join(', '))
		];

		const provenance: AttrDef[] = [
			...(source === 'testbed'
				? [textAttr('section', i18n.provision_mgmt_section(), BookOpenIcon, fmt(m.section), has(m.section))]
				: []),
			textAttr('model', i18n.provision_mgmt_model(), HashIcon, fmt(m.model_name), has(m.model_name)),
			textAttr('prompt', i18n.provision_mgmt_prompt(), FileTextIcon, fmt(m.prompt_name), has(m.prompt_name)),
			textAttr('location_type', i18n.provision_mgmt_location(), MapPinIcon, fmt(m.location_type), has(m.location_type))
		];

		const groundingEntries: LineEntry[] = spans.flatMap((span) => {
			const rawLine = lineByKey.get(`${span.page_number}:${span.line_number}`);
			const content = rawLine?.content ?? '';
			const lineType = rawLine?.line_type ?? '';
			const head = `L${span.line_number} · P${span.page_number}`;
			const segs = content.split('\n').filter((s) => s.trim() !== '');
			if (segs.length <= 1) return [{ head, content, lineType }];
			return segs.map((seg, i) => ({
				head: i === 0 ? head : `${head} · ${i + 1}`,
				content: seg,
				lineType: i === 0 ? lineType : ''
			}));
		});
		const grounding: AttrDef[] = [
			linesAttr('source_line_spans', i18n.provision_mgmt_lines_2(), FileTextIcon, groundingEntries)
		];

		return { metadata, statement, context, objects, provenance, grounding };
	}

	let metricsMap = $derived.by((): MetricsCanvas | null => {
		const W = canvasW,
			H = canvasH;
		if (W < 100 || H < 100) return null;
		const m = selectedMetric;
		if (!m) return null;
		const base = Math.min(W, H);
		const cx = W / 2,
			cy = H / 2;

		// Center disc, group node, and attribute-satellite radii (modeled after
		// the Scene Blocks chart in `kb-extraction-view.svelte`).
		const Rc = Math.max(54, Math.min(94, base * 0.115));
		const Rgn = Math.max(42, Math.min(58, base * 0.072));
		const Rsn = 21;

		// Distance from the center to each group node, and from each group node
		// to its attribute satellites — clamped so satellite labels stay inside
		// the canvas.
		const reachY = cy - 12 - Rsn - 34;
		const reachX = cx - 12 - 66;
		const reach = Math.max(120, Math.min(reachY, reachX));
		let Rs = Math.max(90, Math.min(200, base * 0.22));
		let Rg = Math.max(Rc + Rgn + 26, Math.min(330, base * 0.34, reach - Rs));
		if (reach - Rs < Rc + Rgn + 26) {
			Rs = Math.max(56, reach - (Rc + Rgn + 28));
			Rg = Rc + Rgn + 28;
		}

		const spans = normalizeMetricSpans(m);
		const attrsByGroup = buildMetricGroupAttrs(m, spans, rawLineByKey);

		type GroupSpec = {
			key: string;
			label: string;
			icon: any;
			angleDeg: number;
			attrs: AttrDef[];
		};

		// 6 groups evenly spaced around the metric center (every 60°), starting
		// at the top so the layout reads like the Scene Blocks chart.
		const groupSpecs: GroupSpec[] = [
			{
				key: 'g_metadata',
				label: i18n.provision_mgmt_metadata(),
				icon: BookOpenIcon,
				angleDeg: -90,
				attrs: attrsByGroup.metadata
			},
			{
				key: 'g_statement',
				label: i18n.provision_mgmt_statement(),
				icon: FileTextIcon,
				angleDeg: -30,
				attrs: attrsByGroup.statement
			},
			{
				key: 'g_context',
				label: i18n.provision_mgmt_context(),
				icon: TagIcon,
				angleDeg: 30,
				attrs: attrsByGroup.context
			},
			{
				key: 'g_objects',
				label: i18n.provision_mgmt_objects(),
				icon: BoxIcon,
				angleDeg: 90,
				attrs: attrsByGroup.objects
			},
			{
				key: 'g_grounding',
				label: i18n.provision_mgmt_grounding(),
				icon: MapPinIcon,
				angleDeg: 150,
				attrs: attrsByGroup.grounding
			},
			{
				key: 'g_provenance',
				label: i18n.provision_mgmt_provenance(),
				icon: HashIcon,
				angleDeg: 210,
				attrs: attrsByGroup.provenance
			}
		];

		const groups: GroupNode[] = groupSpecs.map((spec) => {
			const ang = (spec.angleDeg * Math.PI) / 180;
			const ux = Math.cos(ang),
				uy = Math.sin(ang);
			const gx = cx + ux * Rg;
			const gy = cy + uy * Rg;
			const baseAng = Math.atan2(uy, ux);
			const k = spec.attrs.length;
			const span = k > 1 ? Math.min(Math.PI * 0.62, (k - 1) * 0.44) : 0;
			const satellites: SatelliteNode[] = spec.attrs.map((def, i) => {
				const sAng = baseAng + (k > 1 ? (i - (k - 1) / 2) * (span / (k - 1)) : 0);
				const sx = gx + Math.cos(sAng) * Rs;
				const sy = gy + Math.sin(sAng) * Rs;
				return {
					...def,
					x: sx,
					y: sy,
					wire: shortenLine(gx, gy, sx, sy, Rgn + 3, Rsn + 3)
				};
			});
			const filled = spec.attrs.filter((a) => a.hasValue).length;
			return {
				key: spec.key,
				label: spec.label,
				icon: spec.icon,
				count: spec.attrs.length,
				filledCount: filled,
				hasValue: filled > 0,
				x: gx,
				y: gy,
				wire: shortenLine(cx, cy, gx, gy, Rc + 5, Rgn + 3),
				satellites,
				attrs: spec.attrs
			};
		});

		return {
			W,
			H,
			Rc,
			Rgn,
			Rsn,
			cx,
			cy,
			metricLabel: m.prov_name?.trim() || m.provision_subject?.trim() || i18n.provision_mgmt_provision_2({ id: m.id }),
			metricSubLabel: m.prov_name_en?.trim() || m.provision_subject_en?.trim() || '',
			groups
		};
	});

	let hoveredSatelliteInfo = $derived.by(() => {
		if (!hoveredCanvasAttr || !metricsMap) return null;
		for (const g of metricsMap.groups) {
			const s = g.satellites.find((sn) => sn.key === hoveredCanvasAttr);
			if (s) return { group: g, sat: s };
		}
		return null;
	});

	const ALL_METRIC_KEY = '__all_metric__';
	let activeGroup = $derived.by(() => {
		if (!activeGroupKey || activeGroupKey === ALL_METRIC_KEY || !metricsMap) return null;
		return metricsMap.groups.find((g) => g.key === activeGroupKey) ?? null;
	});
	let showAllMetricAttrs = $derived(activeGroupKey === ALL_METRIC_KEY && metricsMap != null);
	let totalAttrCount = $derived.by(() => {
		if (!metricsMap) return { filled: 0, total: 0 };
		let filled = 0,
			total = 0;
		for (const g of metricsMap.groups) {
			filled += g.filledCount;
			total += g.count;
		}
		return { filled, total };
	});

	// prov_id is "<record_id>_PRV_<seqno>" (text); extract the trailing seqno
	// so the list sorts numerically instead of lexicographically (2, 18, 19...).
	function provIdSeqno(provId: string): number {
		const m = /(\d+)$/.exec(provId ?? '');
		return m ? parseInt(m[1], 10) : 0;
	}

	let filteredMetrics = $derived.by(() => {
		let result = metrics;
		const name = provisionNameFilter.trim().toLowerCase();
		if (name) result = result.filter((m) =>
			[m.prov_name, m.prov_name_en, m.provision_subject, m.provision_subject_en]
				.some((value) => value?.toLowerCase().includes(name)));
		const id = provisionIdFilter.trim().toLowerCase();
		if (id) result = result.filter((m) => m.prov_id.toLowerCase().includes(id));
		const description = descriptionFilter.trim().toLowerCase();
		if (description) result = result.filter((m) =>
			[m.prov_desc, m.prov_desc_en, m.provision, m.provision_en, m.prov_context, m.prov_context_en]
				.some((value) => value?.toLowerCase().includes(description)));
		const kw = keywordFilter.trim().toLowerCase();
		if (kw) {
			result = result.filter(
				(m) =>
					(m.provision_keywords ?? []).some((k) => k.toLowerCase().includes(kw)) ||
					(m.provision_keywords_en ?? []).some((k) => k.toLowerCase().includes(kw)) ||
					[m.prov_name, m.prov_name_en, m.provision_subject, m.provision_subject_en]
						.some((value) => value?.toLowerCase().includes(kw))
			);
		}
		const cf = confidenceFilter.trim();
		if (cf) {
			if (cf.startsWith('<')) {
				const th = parseFloat(cf.slice(1).trim());
				if (Number.isFinite(th)) {
					result = result.filter((m) => (m.confidence ?? 0) < th);
				}
			} else {
				const th = parseFloat(cf);
				if (Number.isFinite(th)) {
					result = result.filter((m) => (m.confidence ?? 0) >= th);
				}
			}
		}
		const byText = (a: string, b: string) => a.localeCompare(b, undefined, { numeric: true });
		return [...result].sort((a, b) => {
			switch (provisionOrder) {
				case 'id_asc': return byText(a.prov_id, b.prov_id);
				case 'id_desc': return byText(b.prov_id, a.prov_id);
				case 'name_asc': return byText(metricNameOf(a), metricNameOf(b));
				case 'name_desc': return byText(metricNameOf(b), metricNameOf(a));
				default: return provIdSeqno(a.prov_id) - provIdSeqno(b.prov_id);
			}
		});
	});

	let selectedMetricInFilteredIndex = $derived(
		filteredMetrics.findIndex((m) => m.id === selectedMetricId)
	);
	let prevMetric = $derived(
		selectedMetricInFilteredIndex > 0 ? filteredMetrics[selectedMetricInFilteredIndex - 1] : null
	);
	let nextMetric = $derived(
		selectedMetricInFilteredIndex >= 0 && selectedMetricInFilteredIndex < filteredMetrics.length - 1
			? filteredMetrics[selectedMetricInFilteredIndex + 1]
			: null
	);

	// Keep selection in sync with filter changes — if the current metric falls
	// out of the filtered list, auto-select the first entry; if the list is
	// empty, clear the selection so the canvas shows the empty state.
	$effect(() => {
		const fm = filteredMetrics;
		if (selectedMetricId == null) return;
		if (fm.length === 0) {
			selectedMetricId = null;
		} else if (!fm.some((m) => m.id === selectedMetricId)) {
			selectedMetricId = fm[0].id;
		}
	});

	$effect(() => {
		if (selectedMetricId == null) onProvisionDetailsChange?.(null);
	});

	// Keep metric name dropdown in sync with selected metric.
	$effect(() => {
		metricNameDropdownValue = selectedMetricId ?? '';
	});

	function renderMetricHighlights(
		pageNo: number,
		viewport: PdfPageViewport,
		overlay: HTMLDivElement,
		resolvedTableLines: ReadonlySet<number>
	) {
		const HIGHLIGHT_EXPAND_TOP_PX = 2;
		const HIGHLIGHT_EXPAND_RIGHT_PX = 20;
		const lines = (selectedLinesByPage.get(pageNo) ?? []).filter(
			(ln) => !resolvedTableLines.has(ln.line_number)
		);
		const rects = lines.flatMap((ln) => {
			if (!Array.isArray(ln.coords) || ln.coords.length < 4) return [];
			const vx1 = ln.coords[0] * viewport.width / 1000, vy1 = ln.coords[1] * viewport.height / 1000, vx2 = ln.coords[2] * viewport.width / 1000, vy2 = ln.coords[3] * viewport.height / 1000;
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
		// Draw drag preview lines during active drag
		if (pdfDragPreviewLines.length > 0) {
			for (const ln of rawLines) {
				if (ln.page_number !== pageNo) continue;
				if (!pdfDragPreviewLines.includes(ln.line_number)) continue;
				if (!Array.isArray(ln.coords) || ln.coords.length < 4) continue;
				const vx1 = ln.coords[0] * viewport.width / 1000, vy1 = ln.coords[1] * viewport.height / 1000, vx2 = ln.coords[2] * viewport.width / 1000, vy2 = ln.coords[3] * viewport.height / 1000;
				const left = Math.min(vx1, vx2);
				const top = Math.max(0, Math.min(vy1, vy2) - HIGHLIGHT_EXPAND_TOP_PX);
				const bottom = Math.max(vy1, vy2);
				const width = Math.abs(vx2 - vx1) + HIGHLIGHT_EXPAND_RIGHT_PX;
				const height = Math.max(0, bottom - top);
				if (width < 1 || height < 1) continue;
				const mark = document.createElement('div');
				mark.className = 'pdf-highlight-preview';
				mark.style.left = `${left}px`;
				mark.style.top = `${top}px`;
				mark.style.width = `${width}px`;
				mark.style.height = `${height}px`;
				mark.title = `line ${ln.line_number}`;
				overlay.appendChild(mark);
			}
		}
	}

	function handleDragSelect(
		ranges: Array<{
			pageNumber: number;
			viewportY1: number;
			viewportY2: number;
			viewport: PdfPageViewport;
		}>
	) {
		pdfDragPreviewLines = [];
		const selected: number[] = [];
		for (const { pageNumber, viewportY1, viewportY2, viewport } of ranges) {
			const pageLines = rawLines.filter((l) => l.page_number === pageNumber);
			for (const line of pageLines) {
				if (!Array.isArray(line.coords) || line.coords.length < 4) continue;
				const vy1 = line.coords[1] * viewport.height / 1000, vy2 = line.coords[3] * viewport.height / 1000;
				const lineTop = Math.min(vy1, vy2);
				const lineBottom = Math.max(vy1, vy2);
				if (Math.max(lineTop, viewportY1) <= Math.min(lineBottom, viewportY2)) {
					selected.push(line.line_number);
				}
			}
		}
		pdfSelectedLines = selected;
		addMetricBufferLines = selected;
		if (selected.length > 0 && source !== 'testbed') {
			resetAddMetricPreview();
			addMetricOpen = true;
		}
	}

	function handleDragMove(
		ranges: Array<{
			pageNumber: number;
			viewportY1: number;
			viewportY2: number;
			viewport: PdfPageViewport;
		}>
	) {
		const selected: number[] = [];
		for (const { pageNumber, viewportY1, viewportY2, viewport } of ranges) {
			const pageLines = rawLines.filter((l) => l.page_number === pageNumber);
			for (const line of pageLines) {
				if (!Array.isArray(line.coords) || line.coords.length < 4) continue;
				const vy1 = line.coords[1] * viewport.height / 1000, vy2 = line.coords[3] * viewport.height / 1000;
				const lineTop = Math.min(vy1, vy2);
				const lineBottom = Math.max(vy1, vy2);
				if (Math.max(lineTop, viewportY1) <= Math.min(lineBottom, viewportY2)) {
					selected.push(line.line_number);
				}
			}
		}
		pdfDragPreviewLines = selected;
	}

	function formatMaybeDate(value?: string): string {
		if (!value) return '—';
		return value.replace('T', ' ').slice(0, 19);
	}

	let pagesGrouped = $derived.by(() => {
		const map = new Map<number, RawLine[]>();
		for (const ln of rawLines) {
			const arr = map.get(ln.page_number) ?? [];
			arr.push(ln);
			map.set(ln.page_number, arr);
		}
		return Array.from(map.entries())
			.sort((a, b) => a[0] - b[0])
			.map(([page, lines]) => ({
				page,
				lines: lines.sort((a, b) => a.line_number - b.line_number)
			}));
	});

	$effect(() => {
		if (!embedded) return;
		const next = record;
		if (next) untrack(() => handleUserRecordSelect(next));
		else untrack(() => clearGoldRecord());
	});
	$effect(() => { onSelectProvision?.(selectedMetricId); });
	let recordLoadVersion = 0;

	function handleUserRecordSelect(record: KbInputRecord) {
		const key = kbInputRecordKey(record);
		if (selectedRecordKey === key) return;
		selectedRecordKey = key;
		currentInput = record;
		// Benchmark entries carry exactly one run; the gold rows are that run's.
		void loadMetricsForRecord(record.id, source === 'testbed' ? record.gold_metric_runs?.[0] : undefined);
	}

	function clearGoldRecord() {
		recordLoadVersion++;
		loading = false; rawLoading = false; rawLines = [];
		selectedRecordKey = null;
		currentInput = null;
		metrics = [];
		goldRows = [];
		droppedRows = [];
		selectedMetricId = null;
	}

	// A dropped candidate shown in the provision list: its ledger entry mapped onto the provision
	// fields the list, attribute map and highlights read. Negative IDs keep it apart from gold rows.
	function droppedAsProvision(d: KbDroppedProvision, inputRecordId: number): KbProvisionRecord {
		return {
			id: -d.id,
			input_record_id: inputRecordId,
			prov_id: d.candidate_id,
			prov_name: `${d.candidate_id} · ${d.drop_reason}`,
			provision_type: d.drop_reason,
			provision_kind: d.decision,
			provision: d.text,
			prov_context: d.reason,
			source_line_spans: d.source_line_spans
		};
	}

	function changeProvisionView(view: 'gold' | 'dropped') {
		provisionView = view;
		selectedMetricId = null;
		metrics = view === 'dropped' ? droppedRows : goldRows;
	}

	function goBack() {
		if (!recordBrowserFolded) return;
		recordBrowserFolded = false;
		selectedMetricId = null;
		onFocusModeChange?.(false);
	}

	function goToPrevMetric() {
		if (prevMetric) void navigateMetric(prevMetric);
	}

	function goToNextMetric() {
		if (nextMetric) void navigateMetric(nextMetric);
	}

	async function navigateMetric(metric: KbProvisionRecord) {
		void selectMetric(metric);
		await tick();
		const card = metricsList?.querySelector<HTMLElement>('.metric-card.selected');
		if (!metricsList || !card) return;
		const viewport = metricsList.getBoundingClientRect();
		const top = viewport.top + metricsList.clientTop;
		const bottom = top + metricsList.clientHeight;
		const bounds = card.getBoundingClientRect();
		if (bounds.top < top || bounds.bottom > bottom) {
			// Scroll only the provisions list, keeping the surrounding page in place.
			metricsList.scrollTo({
				top: metricsList.scrollTop + bounds.top + bounds.height / 2 - (top + bottom) / 2,
				behavior: 'smooth'
			});
		}
	}

	function handleMetricNameDropdown(e: Event) {
		const id = Number((e.target as HTMLSelectElement).value);
		const m = metrics.find((x) => x.id === id);
		if (m) void selectMetric(m);
	}

	function shortenLine(x1: number, y1: number, x2: number, y2: number, d1: number, d2: number) {
		const dx = x2 - x1,
			dy = y2 - y1;
		const len = Math.sqrt(dx * dx + dy * dy);
		if (len < 1) return { x1, y1, x2, y2 };
		const ux = dx / len,
			uy = dy / len;
		return { x1: x1 + ux * d1, y1: y1 + uy * d1, x2: x2 - ux * d2, y2: y2 - uy * d2 };
	}

	async function loadMetricsForRecord(id: number, goldRun?: GoldRun) {
		const version = ++recordLoadVersion;
		keywordFilter = '';
		confidenceFilter = '';
		provisionNameFilter = '';
		provisionIdFilter = '';
		descriptionFilter = '';
		errorMsg = '';
		loading = true;
		metrics = [];
		selectedMetricId = null;
		highlightSelectionVersion = 0;
		rawLines = [];
		rawError = '';
		rawLoading = false;
		// Only clear currentInput if we're loading a different record.
		// Clearing it for the same record opens a race window where the
		// "expand menu → record-browser remount → auto-emit" path sees
		// currentInput=null and re-folds both panels (flash).
		if (currentInput?.id !== id) currentInput = null;
		addMetricOpen = false;
		addMetricBusyAction = null;
		resetAddMetricPreview();
		docPage = 1;
		pdfNumPages = 0;
		try {
			if (source === 'testbed' && !goldRun) throw new Error(i18n.provision_mgmt_failed_to_retrieve_metrics());
			rawLoading = true;
			const [metricRes, inputRes, rawRes] = await Promise.all([
				listKbProvisions(id, goldRun),
				getKbInput(id).catch(() => null),
				getRawLines(id).catch(() => null)
			]);
			if (version !== recordLoadVersion) return;
			goldRows = metricRes.results ?? [];
			droppedRows = (metricRes.dropped ?? []).map((d) => droppedAsProvision(d, id));
			metrics = provisionView === 'dropped' ? droppedRows : goldRows;
			currentInput = inputRes?.record ?? null;
			rawLines = rawRes?.lines ?? [];
			rawError = rawRes ? '' : i18n.provision_mgmt_failed_to_load_raw_lines();
		} catch (err) {
			if (version === recordLoadVersion) errorMsg = err instanceof Error ? err.message : i18n.provision_mgmt_failed_to_retrieve_metrics();
		} finally {
			if (version === recordLoadVersion) { rawLoading = false; loading = false; }
		}
	}

	async function selectMetric(m: KbProvisionRecord) {
		selectedMetricId = m.id;
		onProvisionDetailsChange?.(provisionDetails as unknown as Snippet);
		highlightSelectionVersion += 1;
		const first = normalizeMetricSpans(m)[0];
		if (!first) return;

		// Move display to the selected page without forcing iframe remount/reload.
		docPage = first.page_number > 0 ? first.page_number : 1;

		// If user is on the lines panel, scroll the highlighted line into view.
		if (showLines) {
			await tick();
			const target = document.getElementById(`raw-${first.page_number}-${first.line_number}`);
			if (target) {
				target.scrollIntoView({ behavior: 'smooth', block: 'center' });
			} else {
				document
					.getElementById(`page-${first.page_number}`)
					?.scrollIntoView({ behavior: 'smooth', block: 'start' });
			}
		}
	}

	function onMetricCardClick(event: MouseEvent, m: KbProvisionRecord) {
		// Defensive: avoid implicit form-submit or parent click handlers swallowing this action.
		event.preventDefault();
		event.stopPropagation();
		void selectMetric(m);
	}

	function recordDisplayName(r: KbInputRecord): string {
		return r.title?.trim() || r.name?.trim() || r.file_name?.trim() || i18n.provision_mgmt_input({ id: r.id });
	}

	function recordDisplayDocNo(r: KbInputRecord): string {
		return r.doc_no?.trim() || '—';
	}

	function mapBrowserRecord(record: KbInputRecord) {
		return {
			id: record.id,
			title: recordDisplayName(record),
			subtitle: record.file_name?.trim() || record.name?.trim() || '—',
			meta: [recordDisplayDocNo(record), record.parser_name?.trim() || '—'],
			status: record.type?.trim() || '—',
			description: formatMaybeDate(record.create_time),
			badges: [record.type?.trim() || '—'],
			benchmarkRuns: source === 'testbed' ? goldRunBadges(record) : []
		};
	}

	function metricNameOf(m: KbProvisionRecord): string {
		return m.prov_name?.trim() || m.provision_subject?.trim() || i18n.provision_mgmt_provision_2({ id: m.id });
	}
	function previewMetricNameOf(m: ExtractedKbProvision, index: number): string {
		return m.prov_name?.trim() || m.provision_subject?.trim() || i18n.provision_mgmt_provision_3({ value: index + 1 });
	}
	function confidencePct(c?: number): string {
		if (c == null) return '—';
		return `${Math.round(c * 100)}%`;
	}
	function resetAddMetricPreview() {
		extractedMetricsPreview = [];
	}

	function closeAddMetricDialog() {
		addMetricOpen = false;
		addMetricEditKey = null;
		addMetricEditContent = '';
		addMetricBufferLines = [];
		addMetricBusyAction = null;
		resetAddMetricPreview();
	}

	function removeExtractedMetricPreview(index: number) {
		extractedMetricsPreview = extractedMetricsPreview.filter((_, idx) => idx !== index);
	}

	function spanCount(m: KbProvisionRecord): number {
		const raw = (m as { source_line_spans?: unknown })?.source_line_spans;
		if (!Array.isArray(raw)) return 0;
		// Each provision span entry ("page:line" string or {page,line} object)
		// references a single source line.
		return raw.length;
	}

	// ---------- Add Metric dialog ----------
	// Reads from addMetricBufferLines (set during drag-select) instead of
	// pdfSelectedLines so the buffer survives click-away clearing.
	let addMetricDialogLines = $derived.by(() => {
		const seen = new Set<string>();
		const result: Array<RawLine & { key: string }> = [];
		for (const lineNo of addMetricBufferLines) {
			for (const ln of rawLines) {
				if (ln.line_number !== lineNo) continue;
				const key = `${ln.page_number}:${ln.line_number}`;
				if (seen.has(key)) continue;
				seen.add(key);
				result.push({ ...ln, key });
			}
		}
		return result.sort((a, b) => a.line_number - b.line_number);
	});

	function startEditDialogLine(key: string, content: string) {
		addMetricEditKey = key;
		addMetricEditContent = content;
	}

	function cancelEditDialogLine() {
		addMetricEditKey = null;
		addMetricEditContent = '';
	}

	async function saveEditDialogLine(pageNo: number, lineNo: number) {
		if (!currentInput || !addMetricEditKey) return;
		const confirmed = window.confirm(i18n.provision_mgmt_save_changes_to_the_original());
		if (!confirmed) return;
		addMetricBusyAction = 'line';
		try {
			await updateRawLine({
				input_record_id: currentInput.id,
				page_number: pageNo,
				line_number: lineNo,
				content: addMetricEditContent
			});
			rawLines = rawLines.map((l) =>
				l.page_number === pageNo && l.line_number === lineNo
					? { ...l, content: addMetricEditContent }
					: l
			);
			addMetricEditKey = null;
			addMetricEditContent = '';
			addMetricBufferLines = [];
			resetAddMetricPreview();
		} catch (err) {
			alert(err instanceof Error ? err.message : i18n.provision_mgmt_failed_to_save_line());
		} finally {
			addMetricBusyAction = null;
		}
	}

	function deleteDialogLine(key: string) {
		const removedLines: number[] = [];
		for (const ln of addMetricDialogLines) {
			if (ln.key === key) removedLines.push(ln.line_number);
		}
		if (removedLines.length === 0) return;
		addMetricBufferLines = addMetricBufferLines.filter((ln) => !removedLines.includes(ln));
		resetAddMetricPreview();
	}

	let canAddPrevious = $derived.by(() => {
		if (addMetricBufferLines.length === 0 || rawLines.length === 0) return false;
		const minLine = Math.min(...addMetricBufferLines);
		return rawLines.some((ln) => ln.line_number < minLine);
	});
	let canAddNext = $derived.by(() => {
		if (addMetricBufferLines.length === 0 || rawLines.length === 0) return false;
		const maxLine = Math.max(...addMetricBufferLines);
		return rawLines.some((ln) => ln.line_number > maxLine);
	});

	function addPreviousLine() {
		if (addMetricBufferLines.length === 0) return;
		const minLine = Math.min(...addMetricBufferLines);
		const prev = rawLines
			.filter((ln) => ln.line_number < minLine && !addMetricBufferLines.includes(ln.line_number))
			.sort((a, b) => b.line_number - a.line_number)[0];
		if (prev) {
			addMetricBufferLines = [prev.line_number, ...addMetricBufferLines];
			resetAddMetricPreview();
		}
	}

	function addNextLine() {
		if (addMetricBufferLines.length === 0) return;
		const maxLine = Math.max(...addMetricBufferLines);
		const next = rawLines
			.filter((ln) => ln.line_number > maxLine && !addMetricBufferLines.includes(ln.line_number))
			.sort((a, b) => a.line_number - b.line_number)[0];
		if (next) {
			addMetricBufferLines = [...addMetricBufferLines, next.line_number];
			resetAddMetricPreview();
		}
	}

	async function extractMetric() {
		if (!currentInput || addMetricDialogLines.length === 0) return;
		addMetricBusyAction = 'extract';
		try {
			const seen = new Set<string>();
			const spans = addMetricDialogLines
				.map((l) => ({ page_number: l.page_number, line_number: l.line_number }))
				.filter((s) => {
					const key = `${s.page_number}:${s.line_number}`;
					if (seen.has(key)) return false;
					seen.add(key);
					return true;
				});
			const result = await extractKbProvisions({
				record_id: currentInput.id,
				source_line_spans: spans
			});
			extractedMetricsPreview = result.provisions ?? [];
		} catch (err) {
			alert(err instanceof Error ? err.message : i18n.provision_mgmt_failed_to_extract_provisions());
		} finally {
			addMetricBusyAction = null;
		}
	}

	async function saveExtractedMetricsPreview() {
		if (!currentInput || extractedMetricsPreview.length === 0) return;
		addMetricBusyAction = 'save';
		try {
			await saveExtractedKbProvisions({
				record_id: currentInput.id,
				provisions: extractedMetricsPreview
			});
			const refreshed = await listKbProvisions(currentInput.id);
			metrics = refreshed.results ?? [];
			closeAddMetricDialog();
		} catch (err) {
			alert(err instanceof Error ? err.message : i18n.provision_mgmt_failed_to_save_provisions());
		} finally {
			addMetricBusyAction = null;
		}
	}
</script>

{#snippet provisionDetails()}
	<div class="provision-shelf select-text" style="--page-bg:{pageBg}; --panel-bg:{panelBg}; --panel-bg-alt:{panelBgAlt}; --ink-line:{inkLine}; --ink-line-soft:{inkLineSoft}; --text-primary:{textPrimary}; --text-secondary:{textSecondary}; --text-muted:{textMuted}; --brass:{brass}; --font-serif:{fontSerif}; --font-mono:{fontMono}; --font-sans:{fontSans};">
		{#if selectedMetric}
			{@const attrs = buildMetricGroupAttrs(selectedMetric, normalizeMetricSpans(selectedMetric), rawLineByKey)}
			{@const groups = [
				{ key: 'statement', label: i18n.provision_mgmt_statement(), icon: FileTextIcon, attrs: attrs.statement },
				{ key: 'metadata', label: i18n.provision_mgmt_metadata(), icon: BookOpenIcon, attrs: attrs.metadata },
				{ key: 'context', label: i18n.provision_mgmt_context(), icon: TagIcon, attrs: attrs.context },
				{ key: 'objects', label: i18n.provision_mgmt_objects(), icon: BoxIcon, attrs: attrs.objects },
				{ key: 'provenance', label: i18n.provision_mgmt_provenance(), icon: ActivityIcon, attrs: attrs.provenance },
				{ key: 'grounding', label: i18n.provision_mgmt_grounding(), icon: MapPinIcon, attrs: attrs.grounding }
			].map(g => ({ ...g, count: g.attrs.length, filledCount: g.attrs.filter(a => a.hasValue).length, hasValue: g.attrs.some(a => a.hasValue) }))}
			<div class="canvas-toolbar">
				<button type="button" class="toolbar-back" onclick={onProvisionDetailsClose}><ArrowLeftIcon class="toolbar-icon" /> {i18n.metric_detail_close()}</button>
				<div class="toolbar-nav">
					<button type="button" class="toolbar-nav-btn" disabled={!prevMetric} onclick={goToPrevMetric} aria-label={i18n.provision_mgmt_previous_provision()}><ChevronLeftIcon class="toolbar-icon" /></button>
					<span class="toolbar-nav-pos">{selectedMetricInFilteredIndex >= 0 ? selectedMetricInFilteredIndex + 1 : '—'} / {filteredMetrics.length}</span>
					<button type="button" class="toolbar-nav-btn" disabled={!nextMetric} onclick={goToNextMetric} aria-label={i18n.provision_mgmt_next_provision()}><ChevronRightIcon class="toolbar-icon" /></button>
				</div>
			</div>
			<div class="attr-view">
				<div class="attr-view-header"><div class="attr-view-name">{metricNameOf(selectedMetric)}</div><div class="attr-view-subname">{selectedMetric.prov_id}</div></div>
								{#each groups as g (g.key)}
									{@const GIcon = g.icon}
									<section class="attr-group" class:attr-group-empty={!g.hasValue}>
										<div class="attr-group-head">
											<span class="attr-group-ic"><GIcon class="h-4 w-4" /></span>
											<span class="attr-group-label">{g.label}</span>
											<span class="attr-group-count">{g.filledCount}/{g.count}</span>
										</div>
										<div class="attr-group-body">
											{#each g.attrs as a (a.key)}
												<div
													class="gip-row"
													class:gip-row-col={a.kind !== 'text'}
													class:gip-row-empty={!a.hasValue}
												>
													<span class="gip-label">{a.label}</span>
													{#if !a.hasValue}
														<span class="gip-empty">—</span>
													{:else if a.kind === 'text'}
														<span class="gip-val">{a.value}</span>
													{:else if a.kind === 'chips'}
														<div class="gip-chips">
															{#each a.items as item, i (`${a.key}-${i}`)}<span class="gip-chip"
																	>{item}</span
																>{/each}
														</div>
													{:else}
														<div class="gip-line-cards">
															{#each a.entries as entry, i (`${a.key}-${i}`)}
																<div class="gip-line-card">
																	<div class="gip-line-head">
																		<span class="gip-line-loc">{entry.head}</span>
																		{#if entry.lineType}
																			<span class="gip-line-type">{entry.lineType}</span>
																		{/if}
																	</div>
																	{#if entry.content}
																		<div class="gip-line-body">{entry.content}</div>
																	{/if}
																</div>
															{/each}
														</div>
													{/if}
												</div>
											{/each}
										</div>
									</section>
								{/each}
			</div>
		{/if}
	</div>
{/snippet}

{#snippet provisionInfoCard(provision: KbProvisionRecord)}
	<div class="provision-floating-card" class:light={!darkMode}>
		<div class="provision-floating-kicker">
			<span>#{provision.id}</span>
			{#if provision.confidence != null}
				<span class="provision-floating-confidence">{confidencePct(provision.confidence)}</span>
			{/if}
			{#if provision.prov_id}<span class="provision-floating-id">{provision.prov_id}</span>{/if}
		</div>
		<div class="provision-floating-name">{metricNameOf(provision)}</div>
		{#if provision.prov_desc || provision.provision}
			<div class="provision-floating-desc">{provision.prov_desc || provision.provision}</div>
		{/if}
		<div class="provision-floating-meta">
			{#if provision.provision_type}<span>{provision.provision_type}</span>{/if}
			{#if provision.location_type}<span>{provision.location_type}</span>{/if}
			<span>{i18n.provision_mgmt_span({ count: spanCount(provision), plural: spanCount(provision) === 1 ? '' : 's' })}</span>
		</div>
	</div>
{/snippet}

<svelte:window
	onkeydown={(e) => {
		if (e.key === 'Escape' && recordBrowserFolded) goBack();
	}}
/>

<div
	class="metric-mgmt select-text"
	style="
		--page-bg:{pageBg};
		--filter-control-bg:{filterControlBg};
		--doc-frame-bg:{docFrameBg};
		--table-head-bg:{tableHeadBg};
		--dialog-section-bg:{dialogSectionBg};
		--dialog-input-bg:{dialogInputBg};
		--dialog-input-line:{dialogInputLine};
		--panel-bg:{panelBg};
		--panel-bg-alt:{panelBgAlt};
		--ink-line:{inkLine};
		--ink-line-soft:{inkLineSoft};
		--text-primary:{textPrimary};
		--text-secondary:{textSecondary};
		--text-muted:{textMuted};
		--brass:{brass};
		--brass-faint:{brassFaint};
		--crimson:{crimson};
		--crimson-faint:{crimsonFaint};
		--teal:{teal};
		--font-serif:{fontSerif};
		--font-mono:{fontMono};
		--font-sans:{fontSans};
	"
>
	{#if !embedded}<header class="header">
		<div class="header-left">
			<div class="eyebrow">{i18n.provision_mgmt_knowledge_system_vol_iii()}</div>
			{#if source === 'testbed'}
				<h1 class="display">{i18n.provision_mgmt_gold_title()}</h1>
				<div class="subtitle">{i18n.provision_mgmt_gold_subtitle()}</div>
			{:else}
				<h1 class="display">{i18n.provision_mgmt_provisions()};<span class="amp">&amp;</span>&{i18n.provision_mgmt_provenance()}</h1>
				<div class="subtitle">
					{i18n.provision_mgmt_a_reading_room_for_extracted()}
				</div>
			{/if}
		</div>
		<div class="header-right">
			<span class="meta-label">{i18n.provision_mgmt_record()}</span><span class="meta-val">{currentInput?.id ?? '—'}</span>
			<span class="meta-label">{i18n.provision_mgmt_type()}</span><span class="meta-val">{currentInput?.type ?? '—'}</span>
			<span class="meta-label">{i18n.provision_mgmt_provisions_2()}</span><span class="meta-val"
				>{(source === 'testbed' ? goldRows : metrics).length.toString().padStart(3, '0')}</span
			>
			{#if source === 'testbed'}
				<span class="meta-label">{i18n.provision_mgmt_dropped()}</span><span class="meta-val"
					>{droppedRows.length.toString().padStart(3, '0')}</span
				>
			{/if}
		</div>
	</header>{/if}

	<div
		class="body"
		style={embedded ? `grid-template-columns: ${provListWidth}px minmax(0, 1fr)` : recordBrowserFolded
			? 'grid-template-columns: minmax(0, 1fr)'
			: `grid-template-columns: auto ${provListWidth}px minmax(0, 1fr)`}
	>
		{#if !recordBrowserFolded || embedded}
			{#if !embedded}<div class={inputRecordsFolded ? 'record-browser-rail' : 'record-browser-slot'}>
					<button
						type="button"
						class="record-fold-toggle"
						class:rail-toggle={inputRecordsFolded}
						title={inputRecordsFolded ? i18n.provision_mgmt_expand_records() : i18n.provision_mgmt_fold_records()}
						aria-label={inputRecordsFolded ? i18n.provision_mgmt_expand_records() : i18n.provision_mgmt_fold_records()}
						aria-expanded={!inputRecordsFolded}
						onclick={() => (inputRecordsFolded = !inputRecordsFolded)}
					>
						{#if inputRecordsFolded}<PanelLeftOpenIcon class="toolbar-icon" />{:else}<PanelLeftCloseIcon class="toolbar-icon" />{/if}
					</button>
					{#if inputRecordsFolded}<span>{i18n.provision_mgmt_record()}</span>{/if}
				<div class="record-browser-content" hidden={inputRecordsFolded}>
			<KbInputRecordBrowser
				{darkMode}
				instanceKey={source === 'testbed' ? 'gold-provisions-record-browser' : 'provisions-record-browser'}
				title={i18n.provision_mgmt_kb_inputs()}
				subtitle={i18n.provision_mgmt_search_filter_and_select_input()}
				emptyTitle={i18n.provision_mgmt_no_records_yet()}
				emptySubtitle={i18n.provision_mgmt_use_search_or_retrieve_to()}
				autoSelectFirstRecord={false}
				selectedRecordId={currentInput?.id ?? null}
				{selectedRecordKey}
				listPausedMessage={source === 'testbed' ? gold.pausedMessage : ''}
				listParams={source === 'testbed' ? gold.listParams : undefined}
				mapRecord={mapBrowserRecord}
				onSelect={handleUserRecordSelect}
				onError={(error) => {
					errorMsg = error.message;
				}}
			>
				{#snippet extraControls()}
					{#if source === 'testbed'}<GoldRunFilters filter={gold} onChange={clearGoldRecord} />{/if}
				{/snippet}
			</KbInputRecordBrowser>
				</div>
			</div>

			{/if}
			<aside class="metric-sidebar">
				<div class="left-meta">
					<div class="left-meta-title">{i18n.provision_mgmt_provisions()}</div>
					<div class="left-meta-count">{i18n.provision_mgmt_found({ metricsCount: filteredMetrics.length })}</div>
				</div>
					<details class="provision-filter-disclosure">
						<summary>{i18n.provision_mgmt_filters()}</summary>
						<div class="provision-local-filters">
							<input class="toolbar-kw-input" type="search" placeholder={i18n.provision_mgmt_filter_name()} aria-label={i18n.provision_mgmt_filter_name()} bind:value={provisionNameFilter} />
							<input class="toolbar-kw-input" type="search" placeholder={i18n.provision_mgmt_filter_id()} aria-label={i18n.provision_mgmt_filter_id()} bind:value={provisionIdFilter} />
							<input class="toolbar-kw-input" type="search" list="gold-provision-keywords" placeholder={i18n.provision_mgmt_filter_by_keyword()} aria-label={i18n.provision_mgmt_filter_by_keyword()} bind:value={keywordFilter} />
							<datalist id="gold-provision-keywords">
								{#each allKeywords as kw (kw)}<option value={kw}></option>{/each}
							</datalist>
							<input class="toolbar-kw-input" type="search" placeholder={i18n.provision_mgmt_filter_description()} aria-label={i18n.provision_mgmt_filter_description()} bind:value={descriptionFilter} />
							<input class="toolbar-kw-input" type="search" list="gold-provision-confidence" placeholder={i18n.provision_mgmt_confidence_2()} aria-label={i18n.provision_mgmt_confidence_2()} title={i18n.provision_mgmt_filter_by_confidence_threshold_select()} bind:value={confidenceFilter} />
							<datalist id="gold-provision-confidence">
								<option value="0.90"></option><option value="0.80"></option><option value="0.70"></option><option value="0.60"></option><option value="0.50"></option><option value="<0.50"></option>
							</datalist>
							<select class="toolbar-select" aria-label={i18n.provision_mgmt_order()} bind:value={provisionOrder}>
								<option value="source">{i18n.provision_mgmt_order_source()}</option>
								<option value="id_asc">{i18n.provision_mgmt_order_id_asc()}</option>
								<option value="id_desc">{i18n.provision_mgmt_order_id_desc()}</option>
								<option value="name_asc">{i18n.provision_mgmt_order_name_asc()}</option>
								<option value="name_desc">{i18n.provision_mgmt_order_name_desc()}</option>
							</select>
							{#if source === 'testbed'}
							<select
								class="toolbar-select gold-view-select"
								aria-label={i18n.provision_mgmt_list_view()}
								value={provisionView}
								onchange={(event) => changeProvisionView(event.currentTarget.value as 'gold' | 'dropped')}
							>
								<option value="gold">{i18n.provision_mgmt_list_view_gold()}</option>
								<option value="dropped">{i18n.provision_mgmt_list_view_dropped()}</option>
							</select>
							{/if}
						</div>
					</details>
					<div class="provision-sidebar-nav">
						<button type="button" onclick={goToPrevMetric} disabled={!prevMetric}>{i18n.provision_mgmt_prev()}</button>
						<button type="button" onclick={goToNextMetric} disabled={!nextMetric}>{i18n.provision_mgmt_next()}</button>
					</div>

				<div class="metrics-list" bind:this={metricsList}>
					{#if errorMsg}
						<div class="error">{errorMsg}</div>
					{:else if !loading && metrics.length === 0}
						<div class="empty">
							<div class="empty-glyph">§</div>
							<div class="empty-title">{i18n.provision_mgmt_no_provisions_yet()}</div>
							<div class="empty-sub">
								{i18n.provision_mgmt_select_a_record_from_kb()}
							</div>
						</div>
					{:else if !loading && filteredMetrics.length === 0}
						<div class="empty">
							<div class="empty-glyph">§</div>
							<div class="empty-title">{i18n.provision_mgmt_no_matches()}</div>
							<div class="empty-sub">
								{i18n.provision_mgmt_no_filter_matches()}
							</div>
						</div>
					{:else}
						{#each filteredMetrics as m, idx (m.id)}
							<button
								type="button"
								class="metric-card"
								class:selected={selectedMetricId === m.id}
								onclick={(event) => onMetricCardClick(event, m)}
							>
								<div class="card-rule" aria-hidden="true"></div>
								<div class="card-body">
									<div class="card-row-top">
										<div class="card-index">
											№ {String(idx + 1).padStart(3, '0')}
											<span class="card-prov-id" title={i18n.provision_mgmt_provision_id()}>{i18n.provision_mgmt_id({ prov_id: m.prov_id })}</span>
										</div>
										<div class="card-conf" title={i18n.provision_mgmt_confidence()}>{confidencePct(m.confidence)}</div>
									</div>
									<div class="card-name">{metricNameOf(m)}</div>
									{#if m.prov_desc || m.provision}
										<div class="card-desc">{m.prov_desc || m.provision}</div>
									{/if}
									<div class="card-foot">
										<span class="chip">
											<span class="chip-dot"></span>
											{i18n.provision_mgmt_span({ count: spanCount(m), plural: spanCount(m) === 1 ? '' : 's' })}
										</span>
										{#if m.provision_type}<span class="chip chip-mono">{m.provision_type}</span>{/if}
										{#if m.location_type}<span class="chip chip-quiet">{m.location_type}</span>{/if}
									</div>
								</div>
							</button>
						{/each}
					{/if}
				</div>

				<button
					type="button"
					class="prov-list-resizer"
					class:active={provListResizing}
					aria-label={i18n.provision_mgmt_resize_provisions_list()}
					onpointerdown={startProvListResize}
					onkeydown={onProvListResizerKeydown}
				>
					<span class="prov-list-resizer-grip" aria-hidden="true"></span>
				</button>
			</aside>
		{/if}

		<!-- ============ RIGHT PANEL ============ -->
		<section class="right" class:focus-split={recordBrowserFolded}>
			{#if recordBrowserFolded}
				<div class="metric-canvas-wrap">
					<div class="canvas-toolbar">
						<button type="button" class="toolbar-back" onclick={goBack} title={i18n.provision_mgmt_back_to_record_list()}>
							<ArrowLeftIcon class="toolbar-icon" />
							<span>{i18n.provision_mgmt_back()}</span>
						</button>
						<div class="toolbar-filters">
							<select
								class="toolbar-select"
								value={metricNameDropdownValue}
								onchange={handleMetricNameDropdown}
								title={i18n.provision_mgmt_jump_to_provision_by_name()}
							>
								<option value="">{i18n.provision_mgmt_provision_by_name()}</option>
								{#each metrics as m (m.id)}
									<option value={m.id}>{metricNameOf(m)}</option>
								{/each}
							</select>
							<div class="toolbar-kw-wrap">
								<input
									class="toolbar-kw-input"
									type="text"
									list="metric-keywords-datalist-focus"
									placeholder={i18n.provision_mgmt_filter_by_keyword()}
									bind:value={keywordFilter}
								/>
								<datalist id="metric-keywords-datalist-focus">
									{#each allKeywords as kw (kw)}
										<option value={kw}></option>
									{/each}
								</datalist>
								{#if keywordFilter}
									<button
										type="button"
										class="toolbar-kw-clear"
										onclick={() => (keywordFilter = '')}
										title={i18n.provision_mgmt_clear_keyword_filter()}
										aria-label={i18n.provision_mgmt_clear_keyword_filter()}>×</button
									>
								{/if}
							</div>
							<div class="toolbar-kw-wrap">
								<input
									class="toolbar-kw-input"
									type="text"
									list="confidence-options"
									placeholder={i18n.provision_mgmt_confidence_2()}
									title={i18n.provision_mgmt_filter_by_confidence_threshold_select()}
									bind:value={confidenceFilter}
								/>
								<datalist id="confidence-options">
									<option value="0.90"></option>
									<option value="0.80"></option>
									<option value="0.70"></option>
									<option value="0.60"></option>
									<option value="0.50"></option>
									<option value="<0.50"></option>
								</datalist>
								{#if confidenceFilter}
									<button
										type="button"
										class="toolbar-kw-clear"
										onclick={() => (confidenceFilter = '')}
										title={i18n.provision_mgmt_clear_confidence_filter()}
										aria-label={i18n.provision_mgmt_clear_confidence_filter()}>×</button
									>
								{/if}
							</div>
						</div>
						<div class="toolbar-nav">
							<button
								type="button"
								class="toolbar-nav-btn"
								disabled={!prevMetric}
								onclick={goToPrevMetric}
								title={i18n.provision_mgmt_previous_provision()}><ChevronLeftIcon class="toolbar-icon" /></button
							>
							<span class="toolbar-nav-pos">
								{selectedMetricInFilteredIndex >= 0
									? `${selectedMetricInFilteredIndex + 1} / ${filteredMetrics.length}`
									: `— / ${filteredMetrics.length}`}
							</span>
							<button
								type="button"
								class="toolbar-nav-btn"
								disabled={!nextMetric}
								onclick={goToNextMetric}
								title={i18n.provision_mgmt_next_provision()}><ChevronRightIcon class="toolbar-icon" /></button
							>
						</div>
					</div>
					<div class="metric-canvas" bind:clientWidth={canvasW} bind:clientHeight={canvasH}>
						{#if metricsMap}
							{@const map = metricsMap}
							<div class="attr-view">
								<div class="attr-view-header">
									<div class="attr-view-name">{map.metricLabel}</div>
									{#if map.metricSubLabel}
										<div class="attr-view-subname">{map.metricSubLabel}</div>
									{/if}
								</div>
								{#each map.groups as g (g.key)}
									{@const GIcon = g.icon}
									<section class="attr-group" class:attr-group-empty={!g.hasValue}>
										<div class="attr-group-head">
											<span class="attr-group-ic"><GIcon class="h-4 w-4" /></span>
											<span class="attr-group-label">{g.label}</span>
											<span class="attr-group-count">{g.filledCount}/{g.count}</span>
										</div>
										<div class="attr-group-body">
											{#each g.attrs as a (a.key)}
												<div
													class="gip-row"
													class:gip-row-col={a.kind !== 'text'}
													class:gip-row-empty={!a.hasValue}
												>
													<span class="gip-label">{a.label}</span>
													{#if !a.hasValue}
														<span class="gip-empty">—</span>
													{:else if a.kind === 'text'}
														<span class="gip-val">{a.value}</span>
													{:else if a.kind === 'chips'}
														<div class="gip-chips">
															{#each a.items as item, i (`${a.key}-${i}`)}<span class="gip-chip"
																	>{item}</span
																>{/each}
														</div>
													{:else}
														<div class="gip-line-cards">
															{#each a.entries as entry, i (`${a.key}-${i}`)}
																<div class="gip-line-card">
																	<div class="gip-line-head">
																		<span class="gip-line-loc">{entry.head}</span>
																		{#if entry.lineType}
																			<span class="gip-line-type">{entry.lineType}</span>
																		{/if}
																	</div>
																	{#if entry.content}
																		<div class="gip-line-body">{entry.content}</div>
																	{/if}
																</div>
															{/each}
														</div>
													{/if}
												</div>
											{/each}
										</div>
									</section>
								{/each}
							</div>
						{:else}
							<div class="canvas-empty">
								<div class="canvas-empty-mark">◎</div>
								<div class="canvas-empty-title">{i18n.provision_mgmt_select_a_provision()}</div>
								<div class="canvas-empty-sub">
									{i18n.provision_mgmt_click_a_provision_from_the()}
								</div>
							</div>
						{/if}
					</div>
				</div>
				<button
					type="button"
					class="focus-resize-handle"
					class:active={focusResizing}
					aria-label={i18n.provision_mgmt_resize_the_source_document_panel()}
					onpointerdown={startFocusResize}
					onkeydown={onFocusResizerKeydown}
				>
					<span class="focus-resize-grip" aria-hidden="true"></span>
				</button>
			{/if}
			<div
				class="doc-frame-wrap"
				style:flex-basis={recordBrowserFolded ? `${focusPdfWidth}px` : null}
			>
				{#if !currentInput}
					<div class="doc-empty">
						<div class="doc-empty-mark">⌬</div>
						<div class="doc-empty-title">{i18n.provision_mgmt_awaiting_selection()}</div>
						<div class="doc-empty-sub">
							{i18n.provision_mgmt_once_you_retrieve_a_record()}<br />
							{i18n.provision_mgmt_click_any_provision_on_the()}
						</div>
					</div>
				{:else}
					{#if isPdf}
						<PdfViewWindow
							inputId={currentInput.id}
							{fileUrl}
							bind:page={docPage}
							bind:zoom={pdfZoom}
							bind:numPages={pdfNumPages}
							highlightVersion={`${selectedMetricId ?? 0}:${highlightSelectionVersion}`}
							renderHighlights={renderMetricHighlights}
							tableReferences={selectedTableReferences}
							bind:showingLines={showLines}
							{darkMode}
							onselect={handleDragSelect}
							ondragmove={handleDragMove}
							bind:selectedLines={pdfSelectedLines}
						>
							{#snippet toolbar()}
								{#if source !== 'testbed'}
								<button
									type="button"
									class="pvw-tool-btn"
									class:active={editLineMode}
									disabled={pdfSelectedLines.length === 0}
									onclick={() => {
										editLineMode = !editLineMode;
										if (editLineMode) deleteLineMode = false;
										editingLineKey = null;
									}}
									title={i18n.provision_mgmt_edit_lines()}><SquarePenIcon class="pvw-tb-icon" /></button
								>
								<button
									type="button"
									class="pvw-tool-btn"
									class:active={deleteLineMode}
									disabled={pdfSelectedLines.length === 0}
									onclick={() => {
										deleteLineMode = !deleteLineMode;
										if (deleteLineMode) editLineMode = false;
										editingLineKey = null;
									}}
									title={i18n.provision_mgmt_delete_lines()}><Trash2Icon class="pvw-tb-icon" /></button
								>
								<button
									type="button"
									class="pvw-tool-btn"
									class:active={addLineOpen}
									onclick={() => (addLineOpen = !addLineOpen)}
									title={i18n.provision_mgmt_add_line()}><ListPlusIcon class="pvw-tb-icon" /></button
								>
								<div class="pvw-tool-sep"></div>
								{/if}
								<button
									type="button"
									class="pvw-tool-btn"
									class:active={showLines}
									onclick={() => (showLines = !showLines)}
									title={showLines ? i18n.provision_mgmt_show_pdf_document() : i18n.provision_mgmt_show_lines()}
								>
									{#if showLines}
										<FileTextIcon class="pvw-tb-icon" />
									{:else}
										<ListIcon class="pvw-tb-icon" />
									{/if}
								</button>
							{/snippet}
							{#snippet floatingOverlay()}
								{#if selectedMetric}{@render provisionInfoCard(selectedMetric)}{/if}
							{/snippet}
							{#snippet linesView()}
								<div class="lines-panel">
									{#if rawLoading}
										<div class="doc-status">
											<span class="dot-loop"></span>{i18n.provision_mgmt_reading_raw_line_file()}
										</div>
									{:else if rawError}
										<div class="doc-error">
											<div class="doc-error-title">{i18n.provision_mgmt_cannot_render_document()}</div>
											<div class="doc-error-msg">{rawError}</div>
										</div>
									{:else if pagesGrouped.length === 0}
										<div class="doc-empty">
											<div class="doc-empty-mark">⌬</div>
											<div class="doc-empty-title">{i18n.provision_mgmt_awaiting_selection()}</div>
											<div class="doc-empty-sub">
												{i18n.provision_mgmt_once_you_retrieve_a_record_2()}<br />
												{i18n.provision_mgmt_click_any_provision_on_the_2()}
											</div>
										</div>
									{:else}
										{#if addLineOpen}
											<div class="add-line-form">
												<span class="add-line-title">{i18n.provision_mgmt_insert_line()}</span>
												<select class="add-line-type-select" bind:value={newLineType}>
													<option value="text">{i18n.provision_mgmt_text()}</option>
													<option value="title">{i18n.provision_mgmt_title()}</option>
													<option value="header">{i18n.provision_mgmt_header()}</option>
													<option value="list-item">{i18n.provision_mgmt_list_item()}</option>
													<option value="footer">{i18n.provision_mgmt_footer()}</option>
												</select>
												<input
													class="add-line-input"
													type="text"
													placeholder={i18n.provision_mgmt_line_content()}
													bind:value={newLineContent}
												/>
												<button
													type="button"
													class="add-line-save"
													onclick={() => {
														/* TODO: POST /kb/raw-lines when API is available */
														newLineContent = '';
														addLineOpen = false;
													}}>{i18n.provision_mgmt_add()}</button
												>
												<button
													type="button"
													class="add-line-cancel"
													onclick={() => {
														addLineOpen = false;
														newLineContent = '';
													}}>{i18n.provision_mgmt_cancel()}</button
												>
											</div>
										{/if}
										{#each pagesGrouped as pg (pg.page)}
											<article id={`page-${pg.page}`} class="page">
												<div class="page-edge" aria-hidden="true"></div>
												<header class="page-head">
													<span class="page-folio">{i18n.provision_mgmt_page()}</span>
													<span class="page-num">{String(pg.page).padStart(3, '0')}</span>
													<span class="page-rule"></span>
													<span class="page-count">{i18n.provision_mgmt_lines({ linesCount: pg.lines.length })}</span>
												</header>
												<div class="page-body">
													{#each pg.lines as ln (ln.line_number)}
														{@const k = `${ln.page_number}:${ln.line_number}`}
														{@const hl = highlightKeys.has(k)}
														<div
															id={`raw-${ln.page_number}-${ln.line_number}`}
															class="line"
															class:highlight={hl}
															class:line-heading={ln.line_type?.includes('header') ||
																ln.line_type === 'title'}
															class:line-list={ln.line_type === 'list-item'}
															class:line-footer={ln.line_type === 'footer'}
															class:line-edit-active={editingLineKey === k}
														>
															<span class="line-no">{String(ln.line_number).padStart(4, '0')}</span>
															<span class="line-type">{ln.line_type}</span>
															{#if editLineMode && editingLineKey === k}
																<input
																	class="line-edit-input"
																	type="text"
																	bind:value={editingLineContent}
																	onkeydown={(e) => {
																		if (e.key === 'Enter') {
																			/* TODO: PATCH /kb/raw-lines when API is available */
																			rawLines = rawLines.map((l) =>
																				l.line_number === ln.line_number &&
																				l.page_number === ln.page_number
																					? { ...l, content: editingLineContent }
																					: l
																			);
																			editingLineKey = null;
																		} else if (e.key === 'Escape') {
																			editingLineKey = null;
																		}
																	}}
																/>
																<button
																	type="button"
																	class="line-edit-save"
																	onclick={() => {
																		/* TODO: PATCH /kb/raw-lines when API is available */
																		rawLines = rawLines.map((l) =>
																			l.line_number === ln.line_number &&
																			l.page_number === ln.page_number
																				? { ...l, content: editingLineContent }
																				: l
																		);
																		editingLineKey = null;
																	}}>✓</button
																>
																<button
																	type="button"
																	class="line-edit-cancel"
																	onclick={() => (editingLineKey = null)}>✕</button
																>
															{:else if editLineMode}
																<button
																	type="button"
																	class="line-content line-content-editable"
																	onclick={() => {
																		editingLineKey = k;
																		editingLineContent = ln.content;
																	}}>{ln.content}</button
																>
															{:else}
																<span class="line-content">{ln.content}</span>
															{/if}
															{#if deleteLineMode}
																<button
																	type="button"
																	class="line-delete-btn"
																	title={i18n.provision_mgmt_delete_line({ line_number: ln.line_number })}
																	onclick={() => {
																		/* TODO: DELETE /kb/raw-lines when API is available */
																		rawLines = rawLines.filter(
																			(l) =>
																				!(
																					l.line_number === ln.line_number &&
																					l.page_number === ln.page_number
																				)
																		);
																	}}>×</button
																>
															{/if}
														</div>
													{/each}
												</div>
											</article>
										{/each}
									{/if}
								</div>
							{/snippet}
						</PdfViewWindow>
					{:else}
						<iframe
							class="doc-frame"
							title={currentInput.file_name ?? i18n.provision_mgmt_record_2({ id: currentInput.id })}
							src={fileUrl}
						></iframe>
					{/if}

					{#if isText}
						<div class="doc-foot-hint">
							{i18n.provision_mgmt_this_file_is_rendered_as()} <button class="inline-tab-btn" onclick={() => (showLines = true)}
								>{i18n.provision_mgmt_source_lines()}</button
							> {i18n.provision_mgmt_view()}
						</div>
					{:else if !isPdf}
						<div class="doc-foot-hint">
							{i18n.provision_mgmt_inline_preview_support_varies_by()} <button
								class="inline-tab-btn"
								onclick={() => (showLines = true)}>{i18n.provision_mgmt_source_lines()}</button
							> {i18n.provision_mgmt_view()}
						</div>
					{/if}
				{/if}
			</div>
		</section>
	</div>
</div>

{#if addMetricOpen}
	<div
		class="dialog-overlay"
		aria-hidden="true"
		onclick={closeAddMetricDialog}
		onkeydown={(e) => {
			if (e.key === 'Escape') closeAddMetricDialog();
		}}
	>
		<div
			class="dialog am-dialog"
			role="dialog"
			aria-modal="true"
			aria-label={i18n.provision_mgmt_add_provision()}
			tabindex="0"
			onclick={(e) => e.stopPropagation()}
			onkeydown={(e) => e.stopPropagation()}
		>
			<div class="dialog-head">
				<div>
					<div class="dialog-eyebrow">{i18n.provision_mgmt_kb_provisions()}</div>
					<h2 class="dialog-title">{i18n.provision_mgmt_add_provision_2()}</h2>
					<p class="dialog-subtitle">
						{i18n.provision_mgmt_review_selected_lines_extract_candidate()}
					</p>
				</div>
			</div>

			<div class="dialog-controls am-body">
				{#if addMetricDialogLines.length === 0}
					<div class="dialog-section am-empty-section">
						<div class="empty-glyph">§</div>
						<div class="empty-title">{i18n.provision_mgmt_no_lines_selected()}</div>
						<div class="empty-sub">
							{i18n.provision_mgmt_drag_to_select_lines_on()}
						</div>
					</div>
				{:else}
					<div class="dialog-section">
						<div class="dialog-section-head">
							<span class="dialog-section-title">{i18n.provision_mgmt_selected_lines()}</span>
							<span class="dialog-section-copy"
								>{i18n.provision_mgmt_line_selected({ addMetricDialogLinesCount: addMetricDialogLines.length, plural: addMetricDialogLines.length === 1 ? '' : 's' })}</span
							>
							<button
								type="button"
								class="am-btn am-btn-head-add"
								disabled={!canAddPrevious}
								onclick={addPreviousLine}>{i18n.provision_mgmt_add_2()}</button
							>
						</div>
						<div class="am-table-wrap">
							<table class="am-table">
								<thead>
									<tr>
										<th class="am-col-line">{i18n.provision_mgmt_line()}</th>
										<th class="am-col-page">{i18n.provision_mgmt_page_2()}</th>
										<th class="am-col-type">{i18n.provision_mgmt_type_2()}</th>
										<th class="am-col-content">{i18n.provision_mgmt_content()}</th>
										<th class="am-col-actions"></th>
									</tr>
								</thead>
								<tbody>
									{#each addMetricDialogLines as line (line.key)}
										<tr class="am-row">
											<td class="am-mono">{line.line_number}</td>
											<td class="am-mono">{line.page_number}</td>
											<td><span class="am-type-badge">{line.line_type}</span></td>
											<td class="am-content-cell">
												{#if addMetricEditKey === line.key}
													<input
														class="am-edit-input"
														type="text"
														bind:value={addMetricEditContent}
														onkeydown={(e) => {
															if (e.key === 'Escape') cancelEditDialogLine();
															if (e.key === 'Enter')
																saveEditDialogLine(line.page_number, line.line_number);
														}}
													/>
												{:else}
													<span class="am-content-text">{line.content}</span>
												{/if}
											</td>
											<td class="am-action-cell">
												{#if addMetricEditKey === line.key}
													<button
														type="button"
														class="am-btn am-btn-save"
														disabled={addMetricBusy}
														onclick={() => saveEditDialogLine(line.page_number, line.line_number)}
														>{i18n.provision_mgmt_save()}</button
													>
													<button
														type="button"
														class="am-btn am-btn-cancel-row"
														onclick={cancelEditDialogLine}>{i18n.provision_mgmt_cancel()}</button
													>
												{:else}
													<button
														type="button"
														class="am-btn am-btn-edit"
														onclick={() => startEditDialogLine(line.key, line.content)}>{i18n.provision_mgmt_edit()}</button
													>
													<button
														type="button"
														class="am-btn am-btn-delete"
														onclick={() => deleteDialogLine(line.key)}>{i18n.provision_mgmt_remove()}</button
													>
												{/if}
											</td>
										</tr>
									{/each}
								</tbody>
							</table>
							<div class="am-table-foot">
								<button
									type="button"
									class="am-btn am-btn-foot-add"
									disabled={!canAddNext}
									onclick={addNextLine}>{i18n.provision_mgmt_add_2()}</button
								>
							</div>
						</div>
					</div>

					<div class="dialog-section">
						<div class="dialog-section-head">
							<span class="dialog-section-title">{i18n.provision_mgmt_extracted_provisions()}</span>
							<span class="dialog-section-copy"
								>{i18n.provision_mgmt_provision_ready({ extractedMetricsPreviewCount: extractedMetricsPreview.length, plural: extractedMetricsPreview.length === 1
									? ''
									: 's' })}</span
							>
						</div>
						{#if addMetricBusyAction === 'extract'}
							<div class="am-status-row" aria-live="polite">
								<span class="am-spinner" aria-hidden="true"></span>
								<span>{i18n.provision_mgmt_extracting_provisions_from_the_selected()}</span>
							</div>
						{:else if extractedMetricsPreview.length === 0}
							<div class="metadata-empty">
								{i18n.provision_mgmt_press()} <strong>{i18n.provision_mgmt_extract_provision()}</strong> {i18n.provision_mgmt_to_preview_the_provisions_returned()}
							</div>
						{:else}
							<div class="am-preview-list">
								{#each extractedMetricsPreview as metric, idx (`${previewMetricNameOf(metric, idx)}-${idx}`)}
									<div class="am-preview-card">
										<div class="am-preview-head">
											<div>
												<div class="am-preview-name">{previewMetricNameOf(metric, idx)}</div>
												<div class="am-preview-meta">
													<span>{confidencePct(metric.confidence)}</span>
													{#if metric.provision_type}<span>{metric.provision_type}</span>{/if}
													{#if metric.location_type}<span>{metric.location_type}</span>{/if}
												</div>
											</div>
											<button
												type="button"
												class="am-btn am-btn-delete"
												disabled={addMetricBusy}
												onclick={() => removeExtractedMetricPreview(idx)}>{i18n.provision_mgmt_remove()}</button
											>
										</div>
										{#if metric.prov_desc || metric.provision}
											<div class="am-preview-desc">{metric.prov_desc || metric.provision}</div>
										{/if}
										<div class="am-preview-fields">
											{#if metric.provision_subject}<span class="chip chip-mono"
													>{metric.provision_subject}</span
												>{/if}
											{#if metric.is_explicit != null}<span class="chip chip-quiet"
													>{metric.is_explicit ? 'explicit' : 'implicit'}</span
												>{/if}
										</div>
									</div>
								{/each}
							</div>
						{/if}
					</div>
				{/if}
			</div>

			<div class="dialog-foot">
				<div class="dialog-foot-hint">
					<button
						type="button"
						class="am-btn-foot am-btn-help"
						onclick={() => {
							alert(
								i18n.provision_mgmt_select_pdf_lines_to_extract() +
									i18n.provision_mgmt_drag_on_the_pdf_to() +
									i18n.provision_mgmt_edit_modify_line_content_saves() +
									'• Remove: remove a line from this selection\n' +
									i18n.provision_mgmt_extract_provision_preview_provisions_returned() +
									'• Save: persist the remaining preview provisions to kb.provisions'
							);
						}}>{i18n.provision_mgmt_help()}</button
					>
				</div>
				<div class="dialog-foot-buttons">
					<button
						type="button"
						class="am-btn-foot am-btn-foot-cancel"
						onclick={closeAddMetricDialog}>{i18n.provision_mgmt_close()}</button
					>
					<button
						type="button"
						class="am-btn-foot am-btn-foot-extract dialog-search-btn"
						disabled={addMetricDialogLines.length === 0 || addMetricBusy}
						onclick={extractMetric}
					>
						{#if addMetricBusyAction === 'extract'}
							<span class="am-btn-inline"
								><span class="am-spinner" aria-hidden="true"></span>{i18n.provision_mgmt_extracting()}</span
							>
						{:else}
							{i18n.provision_mgmt_extract_provision()}
						{/if}
					</button>
					<button
						type="button"
						class="am-btn-foot am-btn-foot-save dialog-search-btn"
						disabled={extractedMetricsPreview.length === 0 || addMetricBusy}
						onclick={saveExtractedMetricsPreview}
					>
						{#if addMetricBusyAction === 'save'}
							<span class="am-btn-inline"
								><span class="am-spinner" aria-hidden="true"></span>{i18n.provision_mgmt_saving()}</span
							>
						{:else}
							{i18n.provision_mgmt_save()}
						{/if}
					</button>
				</div>
			</div>
		</div>
	</div>
{/if}

<style>
	@import url('https://fonts.googleapis.com/css2?family=Cormorant+Garamond:ital,wght@0,400;0,500;0,600;1,400&family=JetBrains+Mono:wght@400;500;600&family=Inter+Tight:wght@400;500;600&display=swap');

	.provision-shelf { background: var(--page-bg); color: var(--text-primary); min-height: 100%; }

	.metric-mgmt {
		height: 100%;
		min-height: 100%;
		display: flex;
		flex-direction: column;
		background: var(--page-bg);
		color: var(--text-primary);
		font-family: var(--font-sans);
		overflow: hidden;
	}

	/* ---------- HEADER ---------- */
	.header {
		display: flex;
		justify-content: space-between;
		align-items: flex-end;
		padding: 32px 40px 24px;
		border-bottom: 1px solid var(--ink-line);
		position: relative;
		gap: 24px;
	}
	.header::after {
		content: '';
		position: absolute;
		left: 40px;
		right: 40px;
		bottom: -1px;
		height: 1px;
		background: linear-gradient(
			90deg,
			var(--brass),
			transparent 35%,
			transparent 65%,
			var(--brass)
		);
		opacity: 0.45;
	}
	.eyebrow {
		font-family: var(--font-mono);
		font-size: 11px;
		letter-spacing: 0.18em;
		text-transform: uppercase;
		color: var(--brass);
		margin-bottom: 6px;
	}
	.display {
		font-family: var(--font-serif);
		font-size: 46px;
		line-height: 1;
		font-weight: 500;
		letter-spacing: -0.01em;
		margin: 0 0 8px;
	}
	.display .amp {
		font-style: italic;
		color: var(--brass);
		font-weight: 400;
	}
	.subtitle {
		font-family: var(--font-serif);
		font-style: italic;
		font-size: 15px;
		color: var(--text-secondary);
		max-width: 520px;
	}
	.header-right {
		display: grid;
		grid-template-columns: auto auto;
		gap: 6px 18px;
		align-items: baseline;
		padding: 12px 18px;
		border: 1px solid var(--ink-line);
		background: var(--panel-bg-alt);
	}
	.meta-label {
		font-family: var(--font-mono);
		font-size: 10px;
		letter-spacing: 0.16em;
		color: var(--text-muted);
		text-transform: uppercase;
	}
	.meta-val {
		font-family: var(--font-mono);
		font-size: 13px;
		color: var(--text-primary);
		text-align: right;
		min-width: 60px;
	}

	/* ---------- BODY ---------- */
	.body {
		flex: 1;
		height: 100%;
		display: grid;
		grid-template-columns: auto 360px minmax(0, 1fr);
		min-height: 0;
		min-width: 0;
		overflow: hidden;
	}

	@media (max-width: 1480px) {
		.body {
			grid-template-columns: auto 320px minmax(0, 1fr);
		}
	}

	/* ---------- METRIC SIDEBAR ---------- */
	.record-browser-slot {
		position: relative;
		min-height: 0;
		min-width: 0;
	}
	.record-browser-content { height: 100%; min-height: 0; }
	.record-browser-content[hidden] { display: none; }
	.record-fold-toggle {
		all: unset;
		position: absolute;
		top: 10px;
		right: 12px;
		z-index: 6;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 28px;
		height: 28px;
		border: 1px solid color-mix(in srgb, var(--crimson) 70%, var(--ink-line));
		background: var(--panel-bg-alt);
		color: var(--text-secondary);
		cursor: pointer;
		box-shadow: 0 8px 24px rgba(0, 0, 0, 0.18);
		transition: border-color 120ms, color 120ms, background 120ms;
	}
	.record-fold-toggle:hover,
	.record-fold-toggle:focus-visible {
		border-color: var(--brass);
		color: var(--brass);
		background: var(--panel-bg);
	}
	.record-browser-rail {
		position: relative;
		display: flex;
		align-items: center;
		justify-content: center;
		width: 42px;
		box-sizing: border-box;
		border-right: 1px solid var(--ink-line);
		background: var(--panel-bg);
		color: var(--text-muted);
		min-width: 0;
		overflow: hidden;
	}
	.record-browser-rail span {
		position: absolute;
		bottom: 18px;
		left: 50%;
		transform: translateX(-50%) rotate(-90deg);
		font-family: var(--font-mono);
		font-size: 10px;
		letter-spacing: 0.16em;
		text-transform: uppercase;
		white-space: nowrap;
	}
	.rail-toggle {
		position: static;
		box-shadow: none;
	}
	.provision-filter-disclosure {
		flex-shrink: 0;
		margin: 0 16px 14px;
		border: 1px solid var(--ink-line-soft);
		background: var(--panel-bg-alt);
	}
	.provision-filter-disclosure summary {
		padding: 8px;
		color: var(--text-secondary);
		font-family: var(--font-mono);
		font-size: 11px;
		cursor: pointer;
	}
	.provision-local-filters {
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding: 0 8px 10px;
	}
	.provision-local-filters .toolbar-kw-input,
	.provision-local-filters .toolbar-select,
	.provision-local-filters .gold-view-select {
		box-sizing: border-box;
		background: var(--filter-control-bg);
		width: 100%;
		max-width: none;
		margin-left: 0;
	}
	.provision-sidebar-nav {
		display: flex;
		flex-shrink: 0;
		gap: 8px;
		margin: -6px 16px 14px;
	}
	.provision-sidebar-nav button {
		flex: 1;
		padding: 7px 10px;
		border: 1px solid var(--ink-line-soft);
		background: var(--filter-control-bg);
		color: var(--text-secondary);
		font-family: var(--font-mono);
		font-size: 11px;
		cursor: pointer;
	}
	.provision-sidebar-nav button:disabled { color: var(--text-muted); cursor: not-allowed; }
	.provision-sidebar-nav button:not(:disabled):hover { border-color: var(--brass); color: var(--text-primary); }
	.metric-sidebar {
		position: relative;
		display: flex;
		flex-direction: column;
		border-right: 1px solid var(--ink-line);
		background: var(--panel-bg);
		min-width: 0;
		min-height: 0;
		overflow: visible;
	}
	.prov-list-resizer {
		position: absolute;
		top: 0;
		right: -8px;
		bottom: 0;
		width: 16px;
		padding: 0;
		border: 0;
		background: transparent;
		cursor: col-resize;
		outline: none;
		z-index: 5;
	}
	.prov-list-resizer::before {
		content: '';
		position: absolute;
		top: 0;
		bottom: 0;
		left: 7px;
		width: 1px;
		background: var(--ink-line);
		opacity: 0.8;
	}
	.prov-list-resizer-grip {
		position: absolute;
		top: 50%;
		left: 50%;
		width: 8px;
		height: 52px;
		transform: translate(-50%, -50%);
		border-radius: 999px;
		background:
			radial-gradient(circle, var(--text-muted) 22%, transparent 24%) center 6px / 6px 12px repeat-y,
			var(--panel-bg);
		border: 1px solid var(--ink-line-soft);
		box-shadow: 0 0 0 2px rgba(0, 0, 0, 0.14);
	}
	.prov-list-resizer.active .prov-list-resizer-grip,
	.prov-list-resizer:hover .prov-list-resizer-grip,
	.prov-list-resizer:focus-visible .prov-list-resizer-grip {
		border-color: var(--brass);
	}

	.error {
		font-family: var(--font-mono);
		font-size: 12px;
		color: var(--crimson);
		padding: 8px 10px;
		background: var(--crimson-faint);
		border-left: 3px solid var(--crimson);
	}

	.left-meta {
		padding: 18px 24px 8px;
		display: flex;
		justify-content: space-between;
		align-items: baseline;
	}
	.left-meta-count {
		margin-left: auto;
	}
	.gold-view-select {
		margin-left: 10px;
		padding: 2px 6px;
		border: 1px solid var(--ink-line);
		border-radius: 4px;
		background: var(--panel-bg-alt);
		color: var(--text-primary);
		font-family: var(--font-sans);
		font-size: 12px;
	}
	.left-meta-title {
		font-family: var(--font-serif);
		font-size: 22px;
		font-weight: 500;
		color: var(--text-primary);
	}
	.left-meta-count {
		font-family: var(--font-mono);
		font-size: 11px;
		letter-spacing: 0.1em;
		color: var(--text-muted);
		text-transform: uppercase;
	}
	.metrics-list {
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		padding: 0 16px 24px;
		display: flex;
		flex-direction: column;
		gap: 10px;
		scrollbar-width: thin;
		scrollbar-color: var(--ink-line) transparent;
	}
	.metrics-list::-webkit-scrollbar {
		width: 8px;
	}
	.metrics-list::-webkit-scrollbar-thumb {
		background: var(--ink-line);
	}

	.empty {
		text-align: center;
		padding: 60px 20px;
		color: var(--text-muted);
	}
	.empty-glyph {
		font-family: var(--font-serif);
		font-size: 56px;
		color: var(--brass);
		opacity: 0.4;
		line-height: 1;
		margin-bottom: 12px;
	}
	.empty-title {
		font-family: var(--font-serif);
		font-size: 18px;
		color: var(--text-secondary);
		margin-bottom: 4px;
	}
	.empty-sub {
		font-size: 12px;
		max-width: 240px;
		margin: 0 auto;
		line-height: 1.5;
	}

	.metric-card {
		all: unset;
		cursor: pointer;
		display: flex;
		background: var(--filter-control-bg);
		border: 1px solid var(--ink-line-soft);
		position: relative;
		transition:
			border-color 150ms,
			background 150ms;
	}
	.metric-card:hover {
		border-color: var(--brass);
		background: var(--panel-bg);
	}
	.metric-card.selected {
		border-color: #3b82f6;
		background: #3b82f6;
	}
	.card-rule {
		width: 4px;
		background: var(--ink-line);
		flex-shrink: 0;
		transition: background 150ms;
	}
	.metric-card:hover .card-rule {
		background: var(--brass);
	}
	.metric-card.selected .card-rule {
		background: #1d4ed8;
	}
	.card-body {
		padding: 12px 14px 12px 12px;
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 6px;
	}
	.card-row-top {
		display: flex;
		justify-content: space-between;
		align-items: baseline;
	}
	.card-index {
		font-family: var(--font-mono);
		font-size: 10px;
		letter-spacing: 0.1em;
		color: var(--text-muted);
		text-transform: uppercase;
	}
	.card-prov-id {
		margin-left: 8px;
		padding-left: 8px;
		border-left: 1px solid var(--ink-line);
		color: var(--text-muted);
		opacity: 0.75;
	}
	.card-conf {
		font-family: var(--font-mono);
		font-size: 11px;
		color: var(--teal);
		font-weight: 600;
	}
	.card-name {
		font-family: var(--font-serif);
		font-size: 17px;
		line-height: 1.2;
		font-weight: 500;
		color: var(--text-primary);
	}
	.metric-card.selected .card-name,
	.metric-card.selected .card-index,
	.metric-card.selected .card-prov-id,
	.metric-card.selected .card-conf,
	.metric-card.selected .card-desc,
	.metric-card.selected .card-foot {
		color: #fff;
	}
	.metric-card.selected .card-prov-id {
		opacity: 1;
		border-color: rgba(255, 255, 255, 0.45);
	}
	.metric-card.selected .chip {
		color: #fff;
		border-color: rgba(255, 255, 255, 0.45);
	}
	.card-desc {
		font-size: 12px;
		line-height: 1.45;
		color: var(--text-secondary);
		display: -webkit-box;
		line-clamp: 2;
		-webkit-line-clamp: 2;
		-webkit-box-orient: vertical;
		overflow: hidden;
	}
	.card-foot {
		display: flex;
		gap: 6px;
		flex-wrap: wrap;
		margin-top: 2px;
	}
	.chip {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		font-family: var(--font-mono);
		font-size: 10px;
		text-transform: uppercase;
		letter-spacing: 0.06em;
		padding: 3px 8px;
		background: transparent;
		border: 1px solid var(--ink-line);
		color: var(--text-secondary);
	}
	.chip-dot {
		width: 4px;
		height: 4px;
		background: var(--brass);
		border-radius: 50%;
	}
	.chip-mono {
		color: var(--brass);
		border-color: var(--brass);
	}
	.chip-quiet {
		color: var(--text-muted);
	}

	/* ---------- RIGHT ---------- */
	.right {
		display: flex;
		flex-direction: column;
		height: 100%;
		min-width: 0;
		min-height: 0;
		background: var(--page-bg);
		overflow: hidden;
	}
	.provision-floating-card {
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding: 12px 14px;
		border-radius: 14px;
		border: 1px solid rgba(148, 163, 184, 0.28);
		background:
			linear-gradient(180deg, rgba(20, 27, 39, 0.96), rgba(10, 14, 22, 0.94));
		box-shadow:
			0 18px 40px rgba(2, 6, 23, 0.42),
			inset 0 1px 0 rgba(255, 255, 255, 0.06);
		color: var(--text-primary);
		backdrop-filter: blur(10px);
	}
	.provision-floating-card.light {
		border-color: var(--ink-line);
		background: var(--panel-bg);
		box-shadow: 0 18px 40px rgba(26, 20, 16, 0.2), inset 0 1px 0 rgba(255, 255, 255, 0.8);
		color: var(--text-primary);
	}
	.provision-floating-kicker,
	.provision-floating-meta {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 8px;
		font-family: var(--font-mono);
		font-size: 11px;
		letter-spacing: 0.06em;
		text-transform: uppercase;
		color: var(--text-secondary);
	}
	.provision-floating-kicker span,
	.provision-floating-meta span {
		padding: 3px 7px;
		border-radius: 999px;
		background: rgba(148, 163, 184, 0.12);
		border: 1px solid rgba(148, 163, 184, 0.18);
	}
	.provision-floating-confidence {
		color: var(--teal);
	}
	.provision-floating-name {
		font-family: var(--font-serif);
		font-size: 19px;
		line-height: 1.2;
		color: var(--text-primary);
	}
	.provision-floating-card.light .provision-floating-name { color: var(--text-primary); }
	.provision-floating-desc {
		font-size: 12px;
		line-height: 1.5;
		color: var(--text-secondary);
		max-width: 42ch;
	}
	.provision-floating-id { text-transform: none; }

	/* ---- PDF toolbar buttons (rendered via snippet in PdfViewWindow's pvw-toolbar-pill) ---- */
	.pvw-tool-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 32px;
		height: 32px;
		border-radius: 8px;
		border: none;
		background: transparent;
		color: var(--pvw-tc, #94a3b8);
		cursor: pointer;
		transition:
			background 120ms ease,
			color 120ms ease;
	}
	.pvw-tool-btn:disabled {
		opacity: 0.38;
		cursor: not-allowed;
	}
	.pvw-tool-btn:hover,
	.pvw-tool-btn:focus-visible,
	.pvw-tool-btn.active {
		background: var(--pvw-hvr, rgba(99, 102, 241, 0.14));
		color: #818cf8;
		outline: none;
	}
	.pvw-tool-sep {
		width: 1px;
		height: 18px;
		background: var(--pvw-bdc, rgba(148, 163, 184, 0.18));
		flex-shrink: 0;
		margin: 0 2px;
	}
	:global(.pvw-tb-icon) {
		width: 15px;
		height: 15px;
		flex-shrink: 0;
		pointer-events: none;
	}

	/* ---- Lines panel (shown via linesView snippet) ---- */
	.lines-panel {
		padding: 32px 36px 80px;
	}

	.line-edit-active .line-content {
		display: none;
	}
	.line-edit-input {
		flex: 1;
		min-width: 0;
		height: 22px;
		padding: 0 6px;
		border: 1px solid var(--brass);
		background: var(--panel-bg-alt);
		color: var(--text-primary);
		font-family: var(--font-mono, monospace);
		font-size: 11px;
		outline: none;
	}
	.line-edit-save,
	.line-edit-cancel {
		all: unset;
		cursor: pointer;
		padding: 0 6px;
		font-family: var(--font-mono, monospace);
		font-size: 12px;
		color: var(--text-secondary);
	}
	.line-edit-save:hover {
		color: var(--brass);
	}
	.line-edit-cancel:hover {
		color: var(--crimson, #c8553d);
	}

	.line-content-editable {
		all: unset;
		cursor: text;
		border-bottom: 1px dashed var(--ink-line);
		font-family: inherit;
		font-size: inherit;
		color: inherit;
	}
	.line-content-editable:hover {
		border-bottom-color: var(--brass);
		color: var(--brass);
	}

	.line-delete-btn {
		all: unset;
		cursor: pointer;
		margin-left: auto;
		padding: 0 6px;
		font-size: 14px;
		color: var(--text-muted);
		line-height: 1;
	}
	.line-delete-btn:hover {
		color: var(--crimson, #c8553d);
	}

	.add-line-form {
		display: flex;
		align-items: center;
		gap: 8px;
		padding: 10px 14px;
		background: var(--panel-bg-alt);
		border: 1px solid var(--ink-line);
		margin-bottom: 16px;
	}
	.add-line-title {
		font-family: var(--font-mono, monospace);
		font-size: 10px;
		text-transform: uppercase;
		letter-spacing: 0.08em;
		color: var(--text-muted);
		flex-shrink: 0;
	}
	.add-line-type-select {
		height: 26px;
		padding: 0 6px;
		border: 1px solid var(--ink-line);
		background: var(--panel-bg);
		color: var(--text-primary);
		font-family: var(--font-mono, monospace);
		font-size: 10px;
		text-transform: uppercase;
		cursor: pointer;
	}
	.add-line-input {
		flex: 1;
		min-width: 0;
		height: 26px;
		padding: 0 8px;
		border: 1px solid var(--ink-line);
		background: var(--panel-bg);
		color: var(--text-primary);
		font-family: var(--font-mono, monospace);
		font-size: 11px;
	}
	.add-line-input:focus {
		outline: none;
		border-color: var(--brass);
	}
	.add-line-save,
	.add-line-cancel {
		height: 26px;
		padding: 0 10px;
		border: 1px solid var(--ink-line);
		background: var(--panel-bg-alt);
		color: var(--text-secondary);
		font-family: var(--font-mono, monospace);
		font-size: 10px;
		text-transform: uppercase;
		letter-spacing: 0.07em;
		cursor: pointer;
	}
	.add-line-save:hover {
		border-color: var(--brass);
		color: var(--brass);
	}
	.add-line-cancel:hover {
		border-color: var(--ink-line);
		color: var(--text-primary);
	}

	/* ---- Add Metric dialog ---- */
	.am-dialog {
		min-width: 860px;
		min-height: 540px;
		max-width: 1100px;
		max-height: min(88vh, 900px);
	}
	.am-body {
		flex: 1 1 auto;
		overflow-y: auto;
		min-height: 0;
	}
	.am-empty-section {
		display: flex;
		flex-direction: column;
		align-items: center;
		padding: 48px 24px;
		gap: 8px;
		text-align: center;
	}
	.am-table-wrap {
		overflow-x: auto;
		border-radius: 12px;
		background: #13192280;
		border: 1px solid rgba(255, 255, 255, 0.05);
	}
	.am-table {
		width: 100%;
		border-collapse: collapse;
		font-size: 13px;
	}
	.am-table thead th {
		font-family: var(--font-mono);
		font-size: 10px;
		text-transform: uppercase;
		letter-spacing: 0.12em;
		color: var(--text-muted);
		text-align: left;
		padding: 10px 14px;
		border-bottom: 1px solid rgba(255, 255, 255, 0.07);
		background: var(--table-head-bg);
		white-space: nowrap;
	}
	.am-table tbody tr {
		border-bottom: 1px solid rgba(255, 255, 255, 0.04);
		transition: background 100ms;
	}
	.am-table tbody tr:last-child {
		border-bottom: none;
	}
	.am-table tbody tr:hover {
		background: rgba(255, 255, 255, 0.03);
	}
	.am-table td {
		padding: 10px 14px;
		vertical-align: middle;
		color: var(--text-primary);
	}
	.am-col-line,
	.am-col-page {
		width: 64px;
	}
	.am-col-type {
		width: 130px;
	}
	.am-col-actions {
		width: 180px;
	}
	.am-mono {
		font-family: var(--font-mono);
		font-size: 12px;
		color: var(--text-muted);
	}
	.am-type-badge {
		display: inline-block;
		padding: 2px 8px;
		border-radius: 4px;
		font-family: var(--font-mono);
		font-size: 10px;
		letter-spacing: 0.06em;
		text-transform: lowercase;
		background: rgba(93, 175, 168, 0.12);
		color: var(--teal);
		border: 1px solid rgba(93, 175, 168, 0.2);
		white-space: nowrap;
	}
	.am-content-cell {
		max-width: 480px;
	}
	.am-content-text {
		display: block;
		line-height: 1.45;
		white-space: pre-wrap;
		word-break: break-word;
	}
	.am-action-cell {
		display: flex;
		gap: 6px;
		align-items: center;
		white-space: nowrap;
	}
	.am-edit-input {
		width: 100%;
		min-width: 200px;
		padding: 6px 10px;
		background: var(--dialog-input-bg);
		border: 1px solid rgba(212, 162, 76, 0.35);
		border-radius: 8px;
		color: var(--text-primary);
		font-family: inherit;
		font-size: 13px;
		outline: none;
	}
	.am-edit-input:focus {
		border-color: var(--brass);
		box-shadow: 0 0 0 2px rgba(212, 162, 76, 0.15);
	}
	.am-btn {
		height: 28px;
		padding: 0 10px;
		border-radius: 6px;
		font-family: var(--font-mono);
		font-size: 11px;
		letter-spacing: 0.06em;
		cursor: pointer;
		transition:
			background 120ms,
			border-color 120ms,
			color 120ms;
		white-space: nowrap;
	}
	.am-btn-edit {
		background: rgba(255, 255, 255, 0.06);
		border: 1px solid rgba(255, 255, 255, 0.14);
		color: var(--text-secondary);
	}
	.am-btn-edit:hover {
		background: rgba(255, 255, 255, 0.11);
		border-color: rgba(255, 255, 255, 0.24);
		color: var(--text-primary);
	}
	.am-btn-delete {
		background: rgba(200, 85, 61, 0.12);
		border: 1px solid rgba(200, 85, 61, 0.3);
		color: var(--crimson);
	}
	.am-btn-delete:hover {
		background: rgba(200, 85, 61, 0.22);
		border-color: rgba(200, 85, 61, 0.52);
	}
	.am-btn-save {
		background: rgba(212, 162, 76, 0.15);
		border: 1px solid rgba(212, 162, 76, 0.38);
		color: var(--brass);
	}
	.am-btn-save:hover:not(:disabled) {
		background: rgba(212, 162, 76, 0.26);
		border-color: var(--brass);
	}
	.am-btn-save:disabled {
		opacity: 0.5;
		cursor: not-allowed;
	}
	.am-btn-cancel-row {
		background: rgba(255, 255, 255, 0.04);
		border: 1px solid rgba(255, 255, 255, 0.1);
		color: var(--text-muted);
	}
	.am-btn-cancel-row:hover {
		background: rgba(255, 255, 255, 0.08);
		color: var(--text-secondary);
	}
	.am-btn-foot {
		height: 40px;
		padding: 0 18px;
		border-radius: 10px;
		font-family: var(--font-mono);
		font-size: 12px;
		letter-spacing: 0.08em;
		cursor: pointer;
		transition:
			background 120ms,
			border-color 120ms,
			color 120ms;
	}
	.am-btn-help {
		background: transparent;
		border: 1px solid rgba(255, 255, 255, 0.1);
		color: var(--text-muted);
	}
	.am-btn-help:hover {
		background: rgba(255, 255, 255, 0.05);
		color: var(--text-secondary);
	}
	.am-btn-foot-cancel {
		background: rgba(255, 255, 255, 0.05);
		border: 1px solid rgba(255, 255, 255, 0.14);
		color: var(--text-secondary);
	}
	.am-btn-foot-cancel:hover {
		background: rgba(255, 255, 255, 0.09);
		border-color: rgba(255, 255, 255, 0.22);
		color: var(--text-primary);
	}
	.am-btn-head-add {
		flex-shrink: 0;
		height: 24px;
		padding: 0 10px;
		border-radius: 6px;
		font-family: var(--font-mono);
		font-size: 10px;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		cursor: pointer;
		background: rgba(93, 175, 168, 0.1);
		border: 1px solid rgba(93, 175, 168, 0.28);
		color: var(--teal);
		transition:
			background 120ms,
			border-color 120ms;
		margin-left: auto;
	}
	.am-btn-head-add:hover:not(:disabled) {
		background: rgba(93, 175, 168, 0.2);
		border-color: rgba(93, 175, 168, 0.5);
	}
	.am-btn-head-add:disabled {
		opacity: 0.4;
		cursor: not-allowed;
	}
	.am-table-foot {
		display: flex;
		justify-content: flex-end;
		padding: 8px 10px 6px;
		border-top: 1px solid rgba(255, 255, 255, 0.04);
		background: rgba(0, 0, 0, 0.08);
		border-radius: 0 0 12px 12px;
	}
	.am-btn-foot-add {
		height: 26px;
		padding: 0 12px;
		border-radius: 6px;
		font-family: var(--font-mono);
		font-size: 10px;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		cursor: pointer;
		background: rgba(93, 175, 168, 0.1);
		border: 1px solid rgba(93, 175, 168, 0.28);
		color: var(--teal);
		transition:
			background 120ms,
			border-color 120ms;
	}
	.am-btn-foot-add:hover:not(:disabled) {
		background: rgba(93, 175, 168, 0.2);
		border-color: rgba(93, 175, 168, 0.5);
	}
	.am-btn-foot-add:disabled {
		opacity: 0.4;
		cursor: not-allowed;
	}
	.am-status-row {
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 14px 16px;
		border-radius: 12px;
		background: rgba(212, 162, 76, 0.08);
		border: 1px solid rgba(212, 162, 76, 0.18);
		color: var(--text-secondary);
		font-size: 13px;
	}
	.am-spinner {
		width: 14px;
		height: 14px;
		border-radius: 999px;
		border: 2px solid rgba(212, 162, 76, 0.28);
		border-top-color: var(--brass);
		animation: am-spin 0.8s linear infinite;
		flex: 0 0 auto;
	}
	@keyframes am-spin {
		to {
			transform: rotate(360deg);
		}
	}
	.am-preview-list {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}
	.am-preview-card {
		padding: 14px;
		border-radius: 14px;
		border: 1px solid rgba(212, 162, 76, 0.14);
		background: rgba(11, 16, 24, 0.46);
		display: flex;
		flex-direction: column;
		gap: 10px;
	}
	.am-preview-head {
		display: flex;
		justify-content: space-between;
		align-items: flex-start;
		gap: 12px;
	}
	.am-preview-name {
		font-family: var(--font-serif);
		font-size: 21px;
		line-height: 1.1;
		color: var(--text-primary);
	}
	.am-preview-meta {
		display: flex;
		flex-wrap: wrap;
		gap: 10px;
		margin-top: 6px;
		font-family: var(--font-mono);
		font-size: 11px;
		letter-spacing: 0.06em;
		text-transform: uppercase;
		color: var(--text-muted);
	}
	.am-preview-desc {
		font-size: 13px;
		line-height: 1.5;
		color: var(--text-secondary);
	}
	.am-preview-fields {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
	}
	.am-btn-inline {
		display: inline-flex;
		align-items: center;
		gap: 8px;
	}

	/* Inline document viewer */
	.doc-frame-wrap {
		flex: 1;
		height: 100%;
		min-height: 0;
		display: flex;
		flex-direction: column;
		padding: 12px 20px 16px;
		gap: 12px;
		overflow: hidden;
	}
	.doc-frame {
		flex: 1;
		width: 100%;
		min-width: 0;
		min-height: 0;
		border: 1px solid var(--ink-line);
		background: var(--doc-frame-bg);
	}
	:global(.pdf-highlight) {
		position: absolute;
		background: rgba(200, 85, 61, 0.18);
		border: 1px solid rgba(200, 85, 61, 0.9);
		box-shadow: inset 0 0 0 1px rgba(255, 210, 179, 0.22);
	}
	:global(.pdf-highlight-preview) {
		position: absolute;
		background: rgba(22, 163, 74, 0.16);
		border-left: 4px solid rgba(22, 163, 74, 0.85);
	}
	.doc-foot-hint {
		font-size: 12px;
		line-height: 1.5;
		color: var(--text-secondary);
		padding: 8px 2px 0;
	}
	.inline-tab-btn {
		all: unset;
		cursor: pointer;
		color: var(--brass);
		font-family: var(--font-mono);
		font-size: 11px;
		text-transform: uppercase;
		letter-spacing: 0.06em;
		border-bottom: 1px dotted var(--brass);
	}
	.inline-tab-btn:hover {
		color: var(--text-primary);
		border-bottom-color: var(--text-primary);
	}
	.doc-status,
	.doc-error,
	.doc-empty {
		text-align: center;
		padding: 80px 20px;
		color: var(--text-muted);
	}
	.doc-status {
		font-family: var(--font-mono);
		font-size: 13px;
	}
	.dot-loop {
		display: inline-block;
		width: 8px;
		height: 8px;
		background: var(--brass);
		border-radius: 50%;
		margin-right: 8px;
		vertical-align: middle;
		animation: pulse 1.2s ease-in-out infinite;
	}
	@keyframes pulse {
		0%,
		100% {
			opacity: 0.3;
			transform: scale(0.85);
		}
		50% {
			opacity: 1;
			transform: scale(1.1);
		}
	}
	.doc-error-title {
		font-family: var(--font-serif);
		font-size: 22px;
		color: var(--crimson);
		margin-bottom: 8px;
	}
	.doc-error-msg {
		font-family: var(--font-mono);
		font-size: 12px;
		color: var(--text-secondary);
	}
	.doc-empty-mark {
		font-size: 56px;
		color: var(--brass);
		opacity: 0.35;
		line-height: 1;
		margin-bottom: 16px;
	}
	.doc-empty-title {
		font-family: var(--font-serif);
		font-size: 26px;
		color: var(--text-secondary);
		margin-bottom: 8px;
	}
	.doc-empty-sub {
		font-size: 13px;
		line-height: 1.6;
	}

	/* Page rendering */
	.page {
		max-width: 820px;
		margin: 0 auto 36px;
		background: var(--panel-bg);
		border: 1px solid var(--ink-line);
		position: relative;
	}
	.page-edge {
		position: absolute;
		top: 0;
		bottom: 0;
		left: -6px;
		width: 6px;
		background: linear-gradient(180deg, var(--brass), var(--ink-line));
		opacity: 0.55;
	}
	.page-head {
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 14px 28px;
		border-bottom: 1px solid var(--ink-line-soft);
		background: var(--panel-bg-alt);
	}
	.page-folio {
		font-family: var(--font-mono);
		font-size: 10px;
		letter-spacing: 0.16em;
		text-transform: uppercase;
		color: var(--text-muted);
	}
	.page-num {
		font-family: var(--font-serif);
		font-size: 22px;
		color: var(--brass);
		font-weight: 500;
		line-height: 1;
	}
	.page-rule {
		flex: 1;
		height: 1px;
		background: var(--ink-line);
	}
	.page-count {
		font-family: var(--font-mono);
		font-size: 10px;
		color: var(--text-muted);
		text-transform: uppercase;
		letter-spacing: 0.1em;
	}
	.page-body {
		padding: 20px 28px 28px;
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.line {
		display: grid;
		grid-template-columns: 50px 90px 1fr;
		gap: 14px;
		align-items: baseline;
		padding: 6px 8px;
		border-left: 2px solid transparent;
		transition:
			background 200ms,
			border-color 200ms;
		font-family: var(--font-serif);
		font-size: 15px;
		line-height: 1.55;
		color: var(--text-primary);
	}
	.line:hover {
		background: var(--panel-bg-alt);
	}
	.line-no {
		font-family: var(--font-mono);
		font-size: 10px;
		color: var(--text-muted);
		text-align: right;
		letter-spacing: 0.04em;
	}
	.line-type {
		font-family: var(--font-mono);
		font-size: 9px;
		text-transform: uppercase;
		letter-spacing: 0.1em;
		color: var(--text-muted);
		padding-top: 3px;
	}
	.line-content {
		min-width: 0;
		word-break: break-word;
	}
	.line.line-heading .line-content {
		font-size: 19px;
		font-weight: 600;
		color: var(--text-primary);
	}
	.line.line-list .line-content::before {
		content: '— ';
		color: var(--brass);
	}
	.line.line-footer {
		opacity: 0.55;
		font-style: italic;
	}

	.line.highlight {
		background: var(--crimson-faint);
		border-left-color: var(--crimson);
		box-shadow: inset 0 0 0 1px rgba(200, 85, 61, 0.18);
		animation: hl-flash 700ms ease-out;
	}
	.line.highlight .line-no {
		color: var(--crimson);
		font-weight: 600;
	}
	.line.highlight .line-type {
		color: var(--crimson);
	}
	@keyframes hl-flash {
		0% {
			background: rgba(200, 85, 61, 0.45);
		}
		100% {
			background: var(--crimson-faint);
		}
	}

	/* ---------- Dialog ---------- */
	.dialog-overlay {
		position: fixed;
		inset: 0;
		display: flex;
		align-items: center;
		justify-content: center;
		z-index: 50;
		padding: 24px;
		background: rgba(2, 6, 23, 0.68);
		backdrop-filter: blur(10px);
	}
	.dialog {
		width: 100%;
		max-width: 1210px;
		max-height: min(90vh, 980px);
		display: flex;
		flex-direction: column;
		border-radius: 24px;
		overflow: auto;
		background: var(--panel-bg);
		color: var(--text-primary);
		border: 1px solid rgba(148, 163, 184, 0.16);
		box-shadow:
			0 30px 80px rgba(0, 0, 0, 0.55),
			0 0 0 1px rgba(212, 162, 76, 0.08);
		resize: both;
		min-width: 920px;
		min-height: 720px;
	}
	.dialog-head {
		padding: 24px 28px 16px;
		display: flex;
		justify-content: space-between;
		align-items: flex-start;
		border-bottom: 1px solid var(--ink-line-soft);
		background: linear-gradient(180deg, rgba(212, 162, 76, 0.09), rgba(212, 162, 76, 0));
	}
	.dialog-eyebrow {
		font-family: var(--font-mono);
		font-size: 10px;
		letter-spacing: 0.16em;
		color: var(--brass);
		text-transform: uppercase;
		margin-bottom: 4px;
	}
	.dialog-title {
		font-family: var(--font-serif);
		font-size: 28px;
		font-weight: 500;
		margin: 0;
		color: var(--text-primary);
	}
	.dialog-subtitle {
		margin: 8px 0 0;
		max-width: 640px;
		font-size: 13px;
		line-height: 1.45;
		color: var(--text-secondary);
	}

	.dialog-controls {
		display: flex;
		flex-direction: column;
		gap: 12px;
		padding: 16px 28px 12px;
		background: linear-gradient(180deg, rgba(255, 255, 255, 0.025), rgba(0, 0, 0, 0.03));
		flex: 0 0 auto;
	}
	.dialog-section {
		border: 1px solid rgba(212, 162, 76, 0.16);
		border-radius: 20px;
		padding: 14px;
		background:
			linear-gradient(180deg, rgba(255, 255, 255, 0.04), rgba(255, 255, 255, 0.01)), var(--dialog-section-bg);
	}
	.dialog-section-head {
		display: flex;
		justify-content: space-between;
		gap: 16px;
		margin-bottom: 10px;
		align-items: baseline;
	}
	.dialog-section-title {
		font-family: var(--font-mono);
		font-size: 11px;
		letter-spacing: 0.16em;
		text-transform: uppercase;
		color: var(--brass);
	}
	.dialog-section-copy {
		font-size: 12px;
		color: var(--text-secondary);
	}
	.dialog-search-btn {
		min-width: 140px;
		background: var(--brass) !important;
		color: #1d1508 !important;
		border: 1px solid var(--brass) !important;
		box-shadow: 0 8px 20px rgba(212, 162, 76, 0.22);
		opacity: 1 !important;
	}
	.dialog-search-btn:hover:not(:disabled) {
		background: color-mix(in srgb, var(--brass), #fff 14%) !important;
		color: #1d1508 !important;
	}
	.dialog-search-btn:disabled {
		background: rgba(212, 162, 76, 0.35) !important;
		color: rgba(21, 17, 10, 0.7) !important;
	}
	.am-btn-foot-save {
		background: rgba(93, 175, 168, 0.9) !important;
		border: 1px solid rgba(93, 175, 168, 0.95) !important;
		color: #081311 !important;
		box-shadow: 0 8px 20px rgba(93, 175, 168, 0.18);
	}
	.am-btn-foot-save:hover:not(:disabled) {
		background: #74c4bd !important;
		color: #081311 !important;
	}
	.am-btn-foot-save:disabled {
		background: rgba(93, 175, 168, 0.28) !important;
		color: rgba(8, 19, 17, 0.65) !important;
	}
	.dialog-foot {
		padding: 14px 28px 18px;
		display: flex;
		justify-content: space-between;
		align-items: center;
		flex: 0 0 auto;
		background: var(--dialog-section-bg);
	}
	.dialog-foot-hint {
		font-family: var(--font-mono);
		font-size: 11px;
		color: var(--text-muted);
	}
	.dialog-foot-buttons {
		display: flex;
		gap: 10px;
	}
	.dialog::-webkit-scrollbar {
		width: 12px;
		height: 12px;
	}
	.dialog::-webkit-scrollbar-thumb {
		background: rgba(212, 162, 76, 0.34);
		border-radius: 999px;
		border: 2px solid transparent;
		background-clip: padding-box;
	}
	.dialog::-webkit-scrollbar-track {
		background: rgba(255, 255, 255, 0.03);
	}

	@media (max-width: 820px) {
		.dialog-overlay {
			padding: 12px;
		}
		.dialog {
			max-height: 94vh;
			border-radius: 18px;
			min-width: 0;
			min-height: 0;
			resize: none;
		}
		.dialog-head,
		.dialog-controls,
		.dialog-foot {
			padding-left: 18px;
			padding-right: 18px;
		}
		.dialog-section-head,
		.dialog-foot {
			flex-direction: column;
			align-items: stretch;
		}
		.dialog-foot-buttons {
			justify-content: stretch;
		}
		.dialog-foot-buttons :global(button) {
			flex: 1;
		}
	}

	/* ---- CANVAS (metric attribute map) ---- */
	.right.focus-split {
		flex-direction: row;
	}
	.metric-canvas-wrap {
		flex: 1 1 0;
		min-width: 0;
		min-height: 0;
		display: flex;
		flex-direction: column;
		border-right: 1px solid var(--ink-line);
		overflow: hidden;
	}
	.canvas-toolbar {
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 8px 12px;
		border-bottom: 1px solid var(--ink-line);
		background: var(--panel-bg-alt);
		flex-shrink: 0;
		flex-wrap: wrap;
	}
	.toolbar-back {
		all: unset;
		cursor: pointer;
		display: inline-flex;
		align-items: center;
		gap: 5px;
		padding: 4px 10px 4px 6px;
		border-radius: 6px;
		border: 1px solid var(--ink-line);
		font-family: var(--font-mono);
		font-size: 11px;
		letter-spacing: 0.06em;
		color: var(--text-secondary);
		background: var(--panel-bg);
		transition:
			border-color 120ms,
			color 120ms;
	}
	.toolbar-back:hover {
		border-color: var(--brass);
		color: var(--brass);
	}
	:global(.toolbar-icon) {
		width: 13px;
		height: 13px;
		flex-shrink: 0;
		pointer-events: none;
	}
	.toolbar-filters {
		display: flex;
		align-items: center;
		gap: 8px;
		flex: 1;
		min-width: 0;
	}
	.toolbar-select {
		background: var(--panel-bg);
		border: 1px solid var(--ink-line);
		border-radius: 6px;
		color: var(--text-primary);
		font-family: var(--font-mono);
		font-size: 11px;
		padding: 4px 8px;
		max-width: 280px;
		min-width: 0;
	}
	.toolbar-select:focus {
		outline: none;
		border-color: var(--brass);
	}
	.toolbar-kw-wrap {
		position: relative;
		display: inline-flex;
		align-items: center;
	}
	.toolbar-kw-input {
		background: var(--panel-bg);
		border: 1px solid var(--ink-line);
		border-radius: 6px;
		color: var(--text-primary);
		font-family: var(--font-mono);
		font-size: 11px;
		padding: 4px 22px 4px 8px;
		width: 180px;
	}
	.toolbar-kw-input:focus {
		outline: none;
		border-color: var(--brass);
	}
	.toolbar-kw-clear {
		all: unset;
		position: absolute;
		right: 6px;
		top: 50%;
		transform: translateY(-50%);
		cursor: pointer;
		color: var(--text-muted);
		font-size: 14px;
		line-height: 1;
		padding: 0 4px;
	}
	.toolbar-kw-clear:hover {
		color: var(--brass);
	}
	.toolbar-nav {
		display: flex;
		align-items: center;
		gap: 4px;
		flex-shrink: 0;
	}
	.toolbar-nav-btn {
		all: unset;
		cursor: pointer;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 26px;
		height: 26px;
		border-radius: 6px;
		border: 1px solid var(--ink-line);
		color: var(--text-secondary);
		background: var(--panel-bg);
		transition:
			border-color 120ms,
			color 120ms,
			opacity 120ms;
	}
	.toolbar-nav-btn:disabled {
		opacity: 0.35;
		cursor: not-allowed;
	}
	.toolbar-nav-btn:not(:disabled):hover {
		border-color: var(--brass);
		color: var(--brass);
	}
	.toolbar-nav-pos {
		font-family: var(--font-mono);
		font-size: 11px;
		color: var(--text-muted);
		padding: 0 6px;
		min-width: 56px;
		text-align: center;
	}
	.metric-canvas {
		flex: 1 1 0;
		min-width: 0;
		min-height: 0;
		overflow-y: auto;
		overflow-x: hidden;
		background:
			radial-gradient(ellipse at 30% 50%, rgba(212, 162, 76, 0.06), transparent 55%),
			radial-gradient(ellipse at 70% 50%, rgba(200, 85, 61, 0.05), transparent 55%), var(--page-bg);
		scrollbar-width: thin;
		scrollbar-color: var(--ink-line) transparent;
	}
	.metric-canvas::-webkit-scrollbar {
		width: 8px;
	}
	.metric-canvas::-webkit-scrollbar-thumb {
		background: var(--ink-line);
	}
	.right.focus-split .doc-frame-wrap {
		flex: 0 0 480px;
		overflow: hidden;
	}
	.focus-resize-handle {
		flex: 0 0 14px;
		position: relative;
		padding: 0;
		border: 0;
		background: transparent;
		cursor: col-resize;
		outline: none;
		align-self: stretch;
		touch-action: none;
	}
	.focus-resize-handle::before {
		content: '';
		position: absolute;
		top: 0;
		bottom: 0;
		left: 6px;
		width: 2px;
		background: var(--ink-line);
		opacity: 0.6;
		transition:
			background 140ms,
			opacity 140ms;
	}
	.focus-resize-handle:hover::before,
	.focus-resize-handle.active::before,
	.focus-resize-handle:focus-visible::before {
		background: var(--brass);
		opacity: 1;
	}
	.focus-resize-grip {
		position: absolute;
		top: 50%;
		left: 50%;
		width: 7px;
		height: 48px;
		transform: translate(-50%, -50%);
		border-radius: 999px;
		background:
			radial-gradient(circle, var(--text-muted) 22%, transparent 24%) center 6px / 5px 10px repeat-y,
			var(--panel-bg);
		border: 1px solid var(--ink-line);
		box-shadow: 0 0 0 2px rgba(0, 0, 0, 0.14);
	}
	.focus-resize-handle.active .focus-resize-grip,
	.focus-resize-handle:hover .focus-resize-grip,
	.focus-resize-handle:focus-visible .focus-resize-grip {
		border-color: var(--brass);
	}
	.gip-row {
		display: flex;
		align-items: baseline;
		gap: 10px;
	}
	.gip-row-col {
		flex-direction: column;
		align-items: stretch;
		gap: 5px;
	}
	.gip-row-empty {
		opacity: 0.55;
	}
	.gip-label {
		font-family: var(--font-mono);
		font-size: 9px;
		letter-spacing: 0.12em;
		text-transform: uppercase;
		color: var(--text-muted);
		flex-shrink: 0;
		min-width: 80px;
	}
	.gip-val {
		font-family: var(--font-sans);
		font-size: 12px;
		color: var(--text-primary);
		line-height: 1.45;
		word-break: break-word;
		flex: 1 1 auto;
		min-width: 0;
	}
	.gip-empty {
		font-family: var(--font-mono);
		font-size: 11px;
		color: var(--text-muted);
	}
	.gip-chips {
		display: flex;
		flex-wrap: wrap;
		gap: 4px;
	}
	.gip-chip {
		display: inline-flex;
		align-items: center;
		padding: 2px 8px;
		border-radius: 999px;
		border: 1px solid var(--ink-line);
		background: var(--panel-bg-alt);
		color: var(--text-primary);
		font-size: 11px;
		line-height: 1.4;
		font-family: var(--font-sans);
	}
	.gip-line-cards {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}
	.gip-line-card {
		display: flex;
		flex-direction: column;
		gap: 4px;
		padding: 8px 10px;
		border: 1px solid var(--ink-line);
		border-radius: 6px;
		background: var(--panel-bg-alt);
		box-shadow: inset 0 0 0 1px rgba(0, 0, 0, 0.08);
	}
	.gip-line-head {
		display: flex;
		align-items: center;
		gap: 6px;
		flex-wrap: wrap;
	}
	.gip-line-loc {
		font-family: var(--font-mono);
		font-size: 10px;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--brass);
	}
	.gip-line-type {
		font-family: var(--font-mono);
		font-size: 9px;
		letter-spacing: 0.06em;
		text-transform: uppercase;
		color: var(--text-muted);
		padding: 1px 6px;
		border: 1px solid var(--ink-line);
		border-radius: 999px;
		background: var(--panel-bg);
	}
	.gip-line-body {
		font-family: var(--font-sans);
		font-size: 12px;
		color: var(--text-primary);
		line-height: 1.5;
		word-break: break-word;
	}
	/* ---- Attribute text view ---- */
	.attr-view {
		padding: 16px 20px 40px;
		display: flex;
		flex-direction: column;
	}
	.attr-view-header {
		padding-bottom: 16px;
		border-bottom: 1px solid var(--ink-line);
		margin-bottom: 4px;
	}
	.attr-view-name {
		font-family: var(--font-serif);
		font-size: 22px;
		font-weight: 500;
		line-height: 1.25;
		color: var(--text-primary);
	}
	.attr-view-subname {
		font-family: var(--font-mono);
		font-size: 11px;
		color: var(--text-muted);
		margin-top: 4px;
		letter-spacing: 0.04em;
	}
	.attr-group {
		background: color-mix(in srgb, var(--panel-bg-alt) 95%, white);
		border: 1px solid var(--ink-line-soft);
		border-radius: 10px;
		padding: 12px 14px;
		margin-top: 10px;
	}
	.attr-group-empty {
		opacity: 0.55;
	}
	.attr-group-head {
		display: flex;
		align-items: center;
		gap: 8px;
		margin-bottom: 10px;
	}
	.attr-group-ic {
		display: inline-flex;
		color: var(--brass);
		flex-shrink: 0;
	}
	.attr-group-label {
		font-family: var(--font-serif);
		font-size: 14px;
		font-weight: 600;
		color: var(--brass);
		flex: 1;
		letter-spacing: 0.01em;
	}
	.attr-group-count {
		font-family: var(--font-mono);
		font-size: 10px;
		color: var(--text-muted);
		letter-spacing: 0.06em;
	}
	.attr-group-body {
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding-left: 8px;
	}

	.canvas-empty {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		min-height: 100%;
		padding: 60px 20px;
		color: var(--text-muted);
		gap: 8px;
	}
	.canvas-empty-mark {
		font-family: var(--font-serif);
		font-size: 48px;
		opacity: 0.3;
		color: var(--brass);
		line-height: 1;
	}
	.canvas-empty-title {
		font-family: var(--font-serif);
		font-size: 18px;
		color: var(--text-secondary);
	}
	.canvas-empty-sub {
		font-size: 12px;
		max-width: 220px;
		text-align: center;
		line-height: 1.5;
	}
</style>
