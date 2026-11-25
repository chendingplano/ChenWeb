<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import type { Snippet } from 'svelte';
	import { onMount, tick } from 'svelte';
	import { SvelteMap } from 'svelte/reactivity';
	import { placePdfOverlay } from './pdf-overlay-placement';
	import { tableHighlightScrollDelta } from './pdf-highlight-scroll';
	import { resolveTableReferences, tableLinesWithoutFallback, type TableReference, type TableGeometry } from './pdf-table-geometry';

	type PdfWorker = { destroy: () => void };
	type PdfJsLib = {
		getDocument: (
			src:
				| string
				| {
						url: string;
						withCredentials?: boolean;
						cMapUrl?: string;
						cMapPacked?: boolean;
						worker?: PdfWorker;
				  }
		) => { promise: Promise<unknown> };
		GlobalWorkerOptions?: { workerSrc: string };
		PDFWorker: new (params?: { name?: string }) => PdfWorker;
	};

	export type PdfPageViewport = {
		width: number;
		height: number;
	};

	type PdfPageProxy = {
		rotate?: number;
		getViewport: (params: { scale: number; rotation?: number }) => PdfPageViewport;
		render: (params: {
			canvasContext: CanvasRenderingContext2D;
			viewport: PdfPageViewport;
		}) => { promise: Promise<void>; cancel?: () => void };
	};

	type PdfDocumentProxy = {
		numPages: number;
		getPage: (n: number) => Promise<PdfPageProxy>;
		destroy?: () => void | Promise<void>;
	};

	let {
		inputId,
		fileUrl,
		page = $bindable(1),
		scrollProgress = $bindable<number | null>(null),
		pagePosition = $bindable<number | null>(null),
		zoom = $bindable(0.5),
		numPages = $bindable(0),
		highlightVersion = 0,
		highlightPages,
		alignOverflowingHighlights = false,
		repaintVersion = 0,
		renderHighlights,
		tableReferences = [],
		floatingOverlay,
		floatingOverlays,
		floatingOverlayPages = [],
		showAllFloatingOverlays = false,
		loadingLabel = m.shared_pdf_viewer_rendering_page(),
		respectPageRotation = true,
		onselect,
		ondragmove,
		pageBarTool,
		sidebarContent,
		sidebarResizer
	}: {
		inputId: number | null;
		fileUrl: string;
		page?: number;
		scrollProgress?: number | null;
		pagePosition?: number | null;
		zoom?: number;
		numPages?: number;
		highlightVersion?: number | string;
		highlightPages?: number[];
		alignOverflowingHighlights?: boolean;
		repaintVersion?: number | string;
		renderHighlights?: (pageNo: number, viewport: PdfPageViewport, overlay: HTMLDivElement, resolvedTableLines: ReadonlySet<number>) => void;
		tableReferences?: TableReference[];
		floatingOverlay?: Snippet;
		floatingOverlays?: Snippet<[number]>;
		floatingOverlayPages?: number[];
		showAllFloatingOverlays?: boolean;
		loadingLabel?: string;
		respectPageRotation?: boolean;
		onselect?: (
			ranges: Array<{
				pageNumber: number;
				viewportY1: number;
				viewportY2: number;
				viewport: PdfPageViewport;
			}>
		) => void;
		ondragmove?: (
			ranges: Array<{
				pageNumber: number;
				viewportY1: number;
				viewportY2: number;
				viewport: PdfPageViewport;
			}>
		) => void;
		pageBarTool?: Snippet;
		sidebarContent?: Snippet;
		sidebarResizer?: Snippet;
	} = $props();

	const viewerId = `pdfv-${Math.random().toString(36).slice(2)}`;

	let tableGeometry = $state<TableGeometry | null>(null);
	let tableHighlights = $derived(resolveTableReferences(tableReferences, tableGeometry, respectPageRotation));
	let tableGeometryDocumentId: number | null = null;
	let tableGeometryRequestedInputId: number | null = null;
	// Explicit notes never fall back to a whole-table source-line highlight.
	let resolvedTableLines = $derived(tableLinesWithoutFallback(tableReferences, tableHighlights));
	let tablePaintSeq = 0;
	let tableNavigationPending = false;

	$effect(() => {
		const id = inputId;
		const hasReferences = tableReferences.length > 0;
		if (tableGeometryDocumentId !== id) {
			tableGeometry = null;
			tableGeometryDocumentId = id;
			tableGeometryRequestedInputId = null;
		}
		if (!id || !hasReferences || tableGeometryRequestedInputId === id) return;
		tableGeometryRequestedInputId = id;
		fetch(`/api/v1/kb/inputs/${id}/table-geometry`, {
			credentials: 'same-origin', cache: 'no-store'
		}).then(async response => {
			if (!response.ok) throw new Error(`table geometry HTTP ${response.status}`);
			const geometry = await response.json() as TableGeometry;
			if (inputId === id && tableGeometryDocumentId === id) tableGeometry = geometry;
		}).catch(error => {
			console.warn('PDF table geometry unavailable', error);
		});
	});

	$effect(() => {
		// Selection changes repaint overlays on just the previously and newly highlighted pages.
		highlightVersion;
		const requestedHighlightPages = highlightPages ?? [];
		const renderedPageCount = pdfRenderedPages.length;
		const highlights = tableHighlights;
		const seq = ++tablePaintSeq;
		tableNavigationPending = highlights.length > 0;
		void tick().then(() => {
			if (seq !== tablePaintSeq) return;
			const availablePageCount = loadedPageCount() || renderedPageCount;
			const requestedPage = requestedHighlightPages.find(pageNo => pageNo <= availablePageCount);
			const first = highlights.find(box => box.page <= loadedPageCount());
			const targetPage = requestedPage ?? first?.page ?? clampPage(page);
			if (requestedPage != null) {
				page = requestedPage;
				tableNavigationPending = false;
			} else if (first) {
				page = first.page;
				tableNavigationPending = false;
			}
			paintChangedHighlightPages();
			if (!scrollToFirstHighlight(targetPage, 'auto')) scrollToPage(targetPage, 'auto');
		});
	});


	let pdfLib: PdfJsLib | null = null;
	let pdfWorker: PdfWorker | null = null;
	let pdfDoc: PdfDocumentProxy | null = null;
	let pdfLoadedInputId = 0;
	let pdfRenderSeq = 0;
	let pdfLoadSeq = 0;
	let pdfLoading = $state(false);
	let pdfError = $state('');
	let pdfRenderedPages = $state<number[]>([]);
	let pdfLastRenderWidth = 0;
	let pdfResizeRaf = 0;
	let pdfStageEl = $state<HTMLDivElement | null>(null);
	let pdfCanvasHostEl = $state<HTMLDivElement | null>(null);
	let pdfSidebarClusterEl = $state<HTMLDivElement | null>(null);
	let pdfSidebarWidth = $state(0);
	let pdfViewportByPage = new SvelteMap<number, PdfPageViewport>();
	let pdfActiveRenders = new SvelteMap<number, { cancel?: () => void }>();
	let showFloatingOverlayStack = $derived(showAllFloatingOverlays && !!floatingOverlays);
	let floatingOverlayPage = $state<number | null>(null);
	let floatingOverlayLeft = $state(8);
	let floatingOverlayTop = $state(8);
	let floatingOverlayMaxHeight = $state(0);
	let floatingOverlayMaxWidth = $state(0);
	let floatingOverlayContent = $state<HTMLDivElement | null>(null);
	let floatingOverlayManuallyMoved = $state(false);
	let floatingOverlayDrag = $state<{
		pointerId: number;
		offsetX: number;
		offsetY: number;
	} | null>(null);

	$effect(() => {
		highlightVersion;
		floatingOverlayManuallyMoved = false;
	});

	// ---------- Drag-select state ----------
	let dragSelecting = $state(false);
	let dragSelStartClientY = 0;
	let dragSelPage = 0;
	let indViewportTop = $state(0);
	let indHeight = $state(0);
	let indViewportLeft = $state(0);
	let indWidth = $state(0);

	// ---------- Drag-select auto-scroll ----------
	const DRAG_SCROLL_ZONE = 60; // px from edge that triggers auto-scroll
	const DRAG_SCROLL_MAX_SPD = 14; // max px scrolled per animation frame
	let dragScrollRaf = 0;
	let dragScrollSpeed = 0;

	function stopDragScroll() {
		if (dragScrollRaf) {
			cancelAnimationFrame(dragScrollRaf);
			dragScrollRaf = 0;
		}
		dragScrollSpeed = 0;
	}

	function startDragScroll() {
		if (dragScrollRaf) return;
		function step() {
			if (!dragSelecting || !pdfCanvasHostEl || dragScrollSpeed === 0) {
				dragScrollRaf = 0;
				return;
			}
			pdfCanvasHostEl.scrollBy(0, dragScrollSpeed);
			dragScrollRaf = requestAnimationFrame(step);
		}
		dragScrollRaf = requestAnimationFrame(step);
	}

	// ---------- Drag-select handlers ----------
	function onDragPointerDown(e: PointerEvent) {
		if (!onselect || e.button !== 0) return;
		const host = pdfCanvasHostEl;
		if (!host) return;

		const pageEl = (e.target as HTMLElement).closest('[data-page]');
		if (!pageEl) return;
		const pageNo = parseInt(pageEl.getAttribute('data-page') ?? '0', 10);
		if (!pageNo) return;

		e.preventDefault();
		host.setPointerCapture(e.pointerId);

		const hostRect = host.getBoundingClientRect();
		dragSelStartClientY = e.clientY;
		dragSelPage = pageNo;
		indViewportTop = e.clientY;
		indHeight = 0;
		indViewportLeft = hostRect.left + 18;
		indWidth = hostRect.width - 36;
		dragSelecting = true;
	}

	function getPageRanges(clientY1: number, clientY2: number) {
		const ranges: Array<{
			pageNumber: number;
			viewportY1: number;
			viewportY2: number;
			viewport: PdfPageViewport;
		}> = [];
		for (const [pageNo, viewport] of pdfViewportByPage.entries()) {
			const canvasEl = document.getElementById(
				`${viewerId}-canvas-${pageNo}`
			) as HTMLCanvasElement | null;
			if (!canvasEl) continue;
			const rect = canvasEl.getBoundingClientRect();
			if (clientY2 < rect.top || clientY1 > rect.bottom) continue;
			const rawY1 = Math.max(clientY1, rect.top) - rect.top;
			const rawY2 = Math.min(clientY2, rect.bottom) - rect.top;
			const viewportY1 = Math.max(0, Math.min(rawY1, viewport.height));
			const viewportY2 = Math.max(0, Math.min(rawY2, viewport.height));
			ranges.push({ pageNumber: pageNo, viewportY1, viewportY2, viewport });
		}
		return ranges.sort((a, b) => a.pageNumber - b.pageNumber);
	}

	function onDragPointerMove(e: PointerEvent) {
		if (!dragSelecting) return;
		indViewportTop = Math.min(dragSelStartClientY, e.clientY);
		indHeight = Math.abs(e.clientY - dragSelStartClientY);

		// Auto-scroll when pointer is near the top or bottom edge of the scroll container
		if (pdfCanvasHostEl) {
			const rect = pdfCanvasHostEl.getBoundingClientRect();
			const distBottom = rect.bottom - e.clientY;
			const distTop = e.clientY - rect.top;
			if (distBottom < DRAG_SCROLL_ZONE && distBottom >= 0) {
				dragScrollSpeed = Math.round(DRAG_SCROLL_MAX_SPD * (1 - distBottom / DRAG_SCROLL_ZONE));
				startDragScroll();
			} else if (distTop < DRAG_SCROLL_ZONE && distTop >= 0) {
				dragScrollSpeed = -Math.round(DRAG_SCROLL_MAX_SPD * (1 - distTop / DRAG_SCROLL_ZONE));
				startDragScroll();
			} else {
				stopDragScroll();
			}
		}

		if (ondragmove) {
			const clientY1 = Math.min(dragSelStartClientY, e.clientY);
			const clientY2 = Math.max(dragSelStartClientY, e.clientY);
			const ranges = getPageRanges(clientY1, clientY2);
			if (ranges.length > 0) {
				ondragmove(ranges);
				for (const r of ranges) paintOverlayForPage(r.pageNumber);
			}
		}
	}

	function onDragPointerUp(e: PointerEvent) {
		if (!dragSelecting) return;
		dragSelecting = false;
		stopDragScroll();
		if (!onselect) return;

		const clientY1 = Math.min(dragSelStartClientY, e.clientY);
		const clientY2 = Math.max(dragSelStartClientY, e.clientY);
		if (clientY2 - clientY1 < 5) return;

		const ranges = getPageRanges(clientY1, clientY2);
		if (ranges.length > 0) onselect(ranges);
		paintHighlights();
	}

	function loadedPageCount(): number {
		return pdfDoc && pdfLoadedInputId === inputId ? Math.max(1, pdfDoc.numPages || 1) : 0;
	}

	function clampPage(nextPage: number): number {
		// Prefer the loaded document's own count: parents reset the bound numPages
		// on re-retrieve of the same record, which does not reload the document.
		const max = Math.max(1, loadedPageCount() || numPages || 1);
		if (!Number.isFinite(nextPage)) return 1;
		return Math.max(1, Math.min(Math.trunc(nextPage), max));
	}

	function goToPage(nextPage: number, behavior: ScrollBehavior = 'smooth') {
		page = clampPage(nextPage);
		scrollToPage(page, behavior);
	}

	// Optional normalized scroll binding for side-by-side document comparisons.
	$effect(() => {
		const progress = scrollProgress;
		const host = pdfCanvasHostEl;
		if (progress == null || !host || !Number.isFinite(progress)) return;
		const top = Math.max(0, Math.min(1, progress)) * Math.max(0, host.scrollHeight - host.clientHeight);
		if (Math.abs(host.scrollTop - top) > 1) host.scrollTop = top;
	});
	let expectedPageScroll: number | null = null;
	$effect(() => {
		const position = pagePosition;
		void pdfRenderedPages.length;
		const host = pdfCanvasHostEl;
		if (position == null || !host || !Number.isFinite(position)) return;
		const number = Math.floor(position);
		const el = document.getElementById(`${viewerId}-page-${number}`);
		if (!el) return;
		const top = el.getBoundingClientRect().top - host.getBoundingClientRect().top + host.scrollTop + (position - number) * el.offsetHeight;
		const target = Math.max(0, Math.min(top, host.scrollHeight - host.clientHeight));
		if (Math.abs(host.scrollTop - target) > 2) {
			expectedPageScroll = target;
			host.scrollTop = target;
		}
	});
	function handleDocumentScroll() {
		updateFloatingOverlayAnchor();
		const host = pdfCanvasHostEl;
		if (pagePosition != null && host && expectedPageScroll != null && Math.abs(host.scrollTop - expectedPageScroll) < 2) {
			expectedPageScroll = null;
			return;
		}
		expectedPageScroll = null;
		if (pagePosition != null && host) {
			const elements = Array.from(host.querySelectorAll<HTMLElement>('.pdf-page'));
			const hostTop = host.getBoundingClientRect().top;
			let current = elements[0];
			for (const el of elements) if (el.getBoundingClientRect().top <= hostTop + 5) current = el;
			if (current) {
				const number = Number(current.dataset.page);
				const fraction = Math.max(0, Math.min(0.999, (hostTop - current.getBoundingClientRect().top) / current.offsetHeight));
				pagePosition = number + fraction;
			}
		}
		if (scrollProgress != null && host && host.scrollHeight > host.clientHeight) {
			scrollProgress = host.scrollTop / (host.scrollHeight - host.clientHeight);
		}
	}

	function scrollToPage(pageNo: number, behavior: ScrollBehavior = 'smooth') {
		const pageEl = document.getElementById(`${viewerId}-page-${pageNo}`);
		const host = pdfCanvasHostEl;
		if (!pageEl || !host) return;
		const relativeTop =
			pageEl.getBoundingClientRect().top - host.getBoundingClientRect().top + host.scrollTop;
		host.scrollTo({ top: Math.max(0, relativeTop), behavior });
	}

	function zoomIn() {
		zoom = Math.min(3, Number((zoom + 0.1).toFixed(2)));
	}

	function zoomOut() {
		zoom = Math.max(0.1, Number((zoom - 0.1).toFixed(2)));
	}

	function zoomLabel(): string {
		return `${Math.round(zoom * 100)}%`;
	}

	function openPdfInNewTab() {
		window.open(fileUrl, '_blank', 'noopener');
	}

	async function ensurePdfLib() {
		if (pdfLib) return;
		const mod = (await import('pdfjs-dist')) as unknown as PdfJsLib;
		pdfLib = mod;
		if (pdfLib.GlobalWorkerOptions) {
			pdfLib.GlobalWorkerOptions.workerSrc = new URL(
				'pdfjs-dist/build/pdf.worker.mjs',
				import.meta.url
			).toString();
		}
		pdfWorker = new pdfLib.PDFWorker({ name: 'shared-pdf-viewer-worker' });
	}

	async function ensurePdfDoc() {
		if (!inputId || !fileUrl) return;
		if (pdfDoc && pdfLoadedInputId === inputId) return;
		const requestedId = inputId;
		const requestedUrl = fileUrl;
		const seq = ++pdfLoadSeq;

		for (const task of pdfActiveRenders.values()) task.cancel?.();
		pdfActiveRenders.clear();
		// Drop the old document without destroy() — calling destroy() terminates the
		// shared PDFWorker and kills any in-flight load for the incoming document.
		pdfDoc = null;
		pdfLoadedInputId = 0;
		pdfError = '';
		pdfViewportByPage.clear();

		await ensurePdfLib();
		if (!pdfLib || !pdfWorker) return;

		const task = pdfLib.getDocument({
			url: requestedUrl,
			withCredentials: true,
			cMapUrl: '/pdfjs-cmaps/',
			cMapPacked: true,
			worker: pdfWorker
		});
		const loaded = (await task.promise) as PdfDocumentProxy;
		if (seq !== pdfLoadSeq || requestedId !== inputId) return;
		pdfDoc = loaded;
		pdfLoadedInputId = requestedId;
		numPages = Math.max(1, pdfDoc.numPages || 1);
		pdfRenderedPages = Array.from({ length: numPages }, (_, i) => i + 1);
		page = clampPage(page);
	}

	function paintHighlights(pageNumbers: Iterable<number> = pdfRenderedPages) {
		for (const pageNo of new Set(pageNumbers)) {
			paintOverlayForPage(pageNo);
		}
		updateFloatingOverlayAnchor();
	}

	function paintChangedHighlightPages() {
		if (highlightPages === undefined) {
			paintHighlights();
			return;
		}
		const changedPages = new Set(highlightPages);
		for (const box of tableHighlights) changedPages.add(box.page);
		for (const pageNo of pdfRenderedPages) {
			const overlay = document.getElementById(`${viewerId}-overlay-${pageNo}`);
			if (overlay?.querySelector('.pdf-highlight')) changedPages.add(pageNo);
		}
		paintHighlights(changedPages);
	}

	function paintOverlayForPage(pageNo: number) {
		const overlay = document.getElementById(
			`${viewerId}-overlay-${pageNo}`
		) as HTMLDivElement | null;
		const viewport = pdfViewportByPage.get(pageNo);
		if (!overlay || !viewport) return;
		overlay.innerHTML = '';
		renderHighlights?.(pageNo, viewport, overlay, resolvedTableLines);
		for (const box of tableHighlights) {
			if (box.page !== pageNo) continue;
			const [x1, y1, x2, y2] = box.coords;
			const mark = document.createElement('div');
			mark.className = 'pdf-highlight pdf-table-highlight';
			mark.dataset.sourceTable = `${box.line}#${box.target}`;
			mark.style.cssText = `position:absolute;left:${x1 * viewport.width / 1000}px;top:${y1 * viewport.height / 1000}px;width:${(x2 - x1) * viewport.width / 1000}px;height:${(y2 - y1) * viewport.height / 1000}px;background:rgba(129,140,248,.22);border:1px solid rgba(129,140,248,.8);box-sizing:border-box;pointer-events:none;`;
			overlay.appendChild(mark);
		}
	}

	function updateFloatingOverlayAnchor() {
		if (!floatingOverlay) {
			floatingOverlayPage = null;
			return;
		}
		if (showFloatingOverlayStack || floatingOverlayManuallyMoved) return;
		const host = pdfCanvasHostEl;
		if (!host) return;
		const hostRect = host.getBoundingClientRect();
		const hostLeft = hostRect.left + host.clientLeft;
		const hostTop = hostRect.top + host.clientTop;
		const previousPage = floatingOverlayPage;
		for (const pageNo of pdfRenderedPages) {
			const overlay = document.getElementById(`${viewerId}-overlay-${pageNo}`);
			const marks = overlay?.querySelectorAll<HTMLElement>('.pdf-highlight');
			const canvas = overlay?.parentElement?.querySelector('canvas');
			if (!marks?.length || !canvas) continue;
			const pageRect = canvas.getBoundingClientRect();
			const pane = {
				left: Math.max(0, hostLeft - pageRect.left) + 8,
				top: Math.max(0, hostTop - pageRect.top) + 8,
				right: Math.min(pageRect.width, hostLeft + host.clientWidth - pageRect.left) - 8,
				bottom: Math.min(pageRect.height, hostTop + host.clientHeight - pageRect.top) - 8
			};
			floatingOverlayPage = pageNo;
			floatingOverlayMaxWidth = Math.max(0, pane.right - pane.left);
			const content = pageNo === previousPage ? floatingOverlayContent : null;
			const highlights = Array.from(marks, (mark) => {
				const rect = mark.getBoundingClientRect();
				return {
					left: rect.left - pageRect.left,
					top: rect.top - pageRect.top,
					right: rect.right - pageRect.left,
					bottom: rect.bottom - pageRect.top
				};
			});
			const card = content?.parentElement;
			const placement = content && card && placePdfOverlay(
				pane, highlights, card.getBoundingClientRect().width, content.getBoundingClientRect().height
			);
			floatingOverlayMaxHeight = placement ? placement.maxHeight : 0;
			if (placement) {
				floatingOverlayLeft = placement.left;
				floatingOverlayTop = placement.top;
			}
			return;
		}
		floatingOverlayPage = null;
		floatingOverlayMaxHeight = 0;
	}

	function startFloatingOverlayDrag(event: PointerEvent) {
		if (event.button !== 0) return;
		event.stopPropagation();
		const card = event.currentTarget as HTMLDivElement;
		const pageShell = card.closest('.pdf-canvas-shell') as HTMLElement | null;
		if (!pageShell) return;
		const shellRect = pageShell.getBoundingClientRect();
		floatingOverlayDrag = {
			pointerId: event.pointerId,
			offsetX: event.clientX - shellRect.left - floatingOverlayLeft,
			offsetY: event.clientY - shellRect.top - floatingOverlayTop
		};
		floatingOverlayManuallyMoved = true;
		card.setPointerCapture(event.pointerId);
		event.preventDefault();
	}

	function moveFloatingOverlay(event: PointerEvent) {
		if (!floatingOverlayDrag || event.pointerId !== floatingOverlayDrag.pointerId) return;
		const card = event.currentTarget as HTMLDivElement;
		const pageShell = card.closest('.pdf-canvas-shell') as HTMLElement | null;
		if (!pageShell) return;
		const shellRect = pageShell.getBoundingClientRect();
		floatingOverlayLeft = event.clientX - shellRect.left - floatingOverlayDrag.offsetX;
		floatingOverlayTop = event.clientY - shellRect.top - floatingOverlayDrag.offsetY;
	}

	function stopFloatingOverlayDrag(event: PointerEvent) {
		if (!floatingOverlayDrag || event.pointerId !== floatingOverlayDrag.pointerId) return;
		floatingOverlayDrag = null;
	}

	function scrollToFirstHighlight(pageNo: number, behavior: ScrollBehavior = 'auto') {
		const overlay = document.getElementById(
			`${viewerId}-overlay-${pageNo}`
		) as HTMLDivElement | null;
		const highlights = overlay?.querySelectorAll<HTMLElement>('.pdf-highlight');
		const firstHighlight = highlights?.[0];
		const host = pdfCanvasHostEl;
		if (!firstHighlight || !host) return false;

		const hostRect = host.getBoundingClientRect();
		const highlightRect = firstHighlight.getBoundingClientRect();

		if (highlights.length > 1 && host.clientHeight > 0) {
			const tableMarks = Array.from(highlights).filter((mark) => mark.classList.contains('pdf-table-highlight'));
			if (tableMarks.length > 0) {
				const paneTop = hostRect.top + host.clientTop;
				const bounds = (mark: HTMLElement) => {
					const rect = mark.getBoundingClientRect();
					return { top: rect.top - paneTop, bottom: rect.bottom - paneTop };
				};
				const delta = tableHighlightScrollDelta(
					Array.from(highlights, bounds), tableMarks.map(bounds), host.clientHeight
				);
				if (delta !== 0) host.scrollTo({ top: host.scrollTop + delta, behavior });
				return true;
			}
		}

		if (alignOverflowingHighlights) {
			const allHighlights = host.querySelectorAll<HTMLElement>('.pdf-highlight');
			const extendsOutside = Array.from(allHighlights).some((highlight) => {
				const rect = highlight.getBoundingClientRect();
				return rect.top < hostRect.top || rect.bottom > hostRect.bottom;
			});
			if (extendsOutside) {
				host.scrollTo({ top: Math.max(0, highlightRect.top - hostRect.top + host.scrollTop - 30), behavior });
			}
			return true;
		}

		const highlightTop = highlightRect.top - hostRect.top;
		if (highlightTop >= host.clientHeight / 3 && highlightTop <= host.clientHeight * 2 / 3) {
			return true;
		}

		const relativeTop = highlightTop + host.scrollTop;
		const targetScrollTop = relativeTop - host.clientHeight / 3;
		host.scrollTo({ top: Math.max(0, targetScrollTop), behavior });
		return true;
	}

	async function renderPdfPages() {
		if (!pdfDoc || !pdfStageEl || pdfRenderedPages.length === 0) return;
		const stageWidth = Math.floor((pdfCanvasHostEl ?? pdfStageEl).clientWidth);
		if (stageWidth <= 0) return;

		const host = pdfCanvasHostEl;
		const selectionAtRenderStart = tablePaintSeq;
		const preserveTableScroll = tableReferences.length > 0 && pdfViewportByPage.size > 0 && !tableNavigationPending;
		const scrollFraction = host && host.scrollHeight > 0 ? host.scrollTop / host.scrollHeight : 0;
		const seq = ++pdfRenderSeq;
		pdfLastRenderWidth = stageWidth;
		pdfLoading = true;
		pdfError = '';

		try {
			const firstPage = await pdfDoc.getPage(1);
			const firstRotation = respectPageRotation ? (firstPage.rotate ?? 0) : 0;
			const baseViewport = firstPage.getViewport({ scale: 1, rotation: firstRotation });
			const availableWidth = Math.max(stageWidth - 40, 320);
			const baseScale = availableWidth / baseViewport.width;
			const targetScale = Math.max(0.1, baseScale * zoom);

			for (const pageNo of pdfRenderedPages) {
				if (seq !== pdfRenderSeq) return;
				const canvas = document.getElementById(
					`${viewerId}-canvas-${pageNo}`
				) as HTMLCanvasElement | null;
				const overlay = document.getElementById(
					`${viewerId}-overlay-${pageNo}`
				) as HTMLDivElement | null;
				if (!canvas || !overlay) continue;

				const pageProxy = await pdfDoc.getPage(pageNo);
				const rotation = respectPageRotation ? (pageProxy.rotate ?? 0) : 0;
				const viewport = pageProxy.getViewport({ scale: targetScale, rotation });

				const ctx = canvas.getContext('2d');
				if (!ctx) continue;

				canvas.width = Math.floor(viewport.width);
				canvas.height = Math.floor(viewport.height);
				canvas.style.width = `${viewport.width}px`;
				canvas.style.height = `${viewport.height}px`;
				overlay.style.width = `${viewport.width}px`;
				overlay.style.height = `${viewport.height}px`;
				pdfViewportByPage.set(pageNo, viewport);

				const prev = pdfActiveRenders.get(pageNo);
				prev?.cancel?.();

				ctx.setTransform(1, 0, 0, 1, 0, 0);
				ctx.clearRect(0, 0, viewport.width, viewport.height);
				const renderTask = pageProxy.render({ canvasContext: ctx, viewport });
				pdfActiveRenders.set(pageNo, renderTask);
				try {
					await renderTask.promise;
				} finally {
					if (pdfActiveRenders.get(pageNo) === renderTask) pdfActiveRenders.delete(pageNo);
				}
			}

			if (seq !== pdfRenderSeq) return;
			await tick();
			if (seq !== pdfRenderSeq) return;
			paintHighlights();
			const navigatingTable = tableNavigationPending && tableHighlights[0]?.page <= numPages;
			if (navigatingTable) {
				page = tableHighlights[0].page;
				tableNavigationPending = false;
			}
			if (preserveTableScroll && selectionAtRenderStart === tablePaintSeq && !navigatingTable && host) {
				host.scrollTop = scrollFraction * host.scrollHeight;
			} else if (!scrollToFirstHighlight(clampPage(page), 'auto')) {
				scrollToPage(clampPage(page), 'auto');
			}
		} catch (err) {
			if ((err as { name?: string })?.name === 'RenderingCancelledException') return;
			pdfError = err instanceof Error ? err.message : m.shared_pdf_viewer_failed_to_render_pdf();
		} finally {
			if (seq === pdfRenderSeq) pdfLoading = false;
		}
	}

	$effect(() => {
		if (!inputId || !fileUrl || !pdfStageEl) return;
		const currentZoom = zoom;
		// NOTE: do NOT read pdfRenderedPages.length here — it would re-fire this
		// effect when the array is updated inside ensurePdfDoc() while inputId
		// is still the previous record, causing the "Worker was destroyed" loop.
		// renderPdfPages() is already called sequentially below, so no dependency needed.
		let cancelled = false;
		(async () => {
			try {
				await ensurePdfDoc();
				if (cancelled || currentZoom !== zoom) return;
				await tick();
				if (cancelled || currentZoom !== zoom) return;
				await renderPdfPages();
			} catch (err) {
				if ((err as { name?: string })?.name !== 'RenderingCancelledException') {
					pdfError =
						err instanceof Error ? err.message : m.shared_pdf_viewer_failed_to_render_pdf();
				}
			}
		})();
		return () => {
			cancelled = true;
		};
	});

	$effect(() => {
		// Restore the bound page count if a parent clears it while the same document
		// stays loaded (e.g. metric-mgmt-view re-retrieving the current record).
		const current = numPages;
		const loaded = loadedPageCount();
		if (loaded > 0 && current !== loaded) numPages = loaded;
	});

	$effect(() => {
		// Always read `page` synchronously so the effect tracks it as a dependency.
		// pdfDoc is a plain let (not $state), so reading it here would not be tracked;
		// guard it inside the async callback instead.
		const currentPage = page;
		void tick().then(() => {
			if (!pdfDoc || !pdfCanvasHostEl) return;
			if (!scrollToFirstHighlight(clampPage(currentPage), 'auto')) {
				scrollToPage(clampPage(currentPage), 'auto');
			}
		});
	});

	let pdfRepaintSeq = 0;
	$effect(() => {
		const version = repaintVersion;
		const seq = ++pdfRepaintSeq;
		void tick().then(() => {
			if (seq !== pdfRepaintSeq || repaintVersion !== version || pdfViewportByPage.size === 0)
				return;
			paintHighlights();
		});
	});

	$effect(() => {
		showFloatingOverlayStack;
		floatingOverlay;
		void tick().then(updateFloatingOverlayAnchor);
	});

	$effect(() => {
		if (!floatingOverlayContent) return;
		// Measure the content independently of the card's scrollable height.
		const ro = new ResizeObserver(updateFloatingOverlayAnchor);
		ro.observe(floatingOverlayContent);
		return () => ro.disconnect();
	});

	$effect(() => {
		if (!pdfCanvasHostEl) return;
		const ro = new ResizeObserver(() => {
			updateFloatingOverlayAnchor();
			const w = Math.floor(pdfCanvasHostEl?.clientWidth ?? 0);
			if (w <= 0 || w === pdfLastRenderWidth) return;
			if (pdfResizeRaf) cancelAnimationFrame(pdfResizeRaf);
			pdfResizeRaf = requestAnimationFrame(() => {
				void renderPdfPages();
			});
		});
		ro.observe(pdfCanvasHostEl);
		return () => {
			ro.disconnect();
			if (pdfResizeRaf) cancelAnimationFrame(pdfResizeRaf);
			pdfResizeRaf = 0;
		};
	});

	$effect(() => {
		if (!pdfSidebarClusterEl) return;
		const updateSidebarWidth = () => {
			pdfSidebarWidth = Math.ceil(pdfSidebarClusterEl?.getBoundingClientRect().width ?? 0);
		};
		updateSidebarWidth();
		const ro = new ResizeObserver(() => updateSidebarWidth());
		ro.observe(pdfSidebarClusterEl);
		return () => {
			ro.disconnect();
		};
	});

	onMount(() => {
		return () => {
			for (const task of pdfActiveRenders.values()) task.cancel?.();
			pdfActiveRenders.clear();
			if (pdfDoc?.destroy) void pdfDoc.destroy();
			pdfWorker?.destroy();
		};
	});
</script>

<div class="pdf-viewer">
	<div class="doc-page-bar">
		<div class="page-bar-sidebar-spacer" style={`width:${pdfSidebarWidth}px;`}></div>
		<div class="page-controls-wrap">
			<div class="page-controls">
				<button
					class="page-btn"
					onclick={() => goToPage(page - 1)}
					disabled={page <= 1}
					aria-label={m.shared_pdf_viewer_previous_page()}>‹</button
				>
				<div class="page-bar-label">
					<span class="page-bar-folio">{m.shared_pdf_viewer_page()}</span>
					<input
						type="number"
						min="1"
						max={Math.max(1, numPages)}
						class="page-input"
						bind:value={page}
						onchange={() => goToPage(page)}
					/>
					<span class="page-total">/ {Math.max(1, numPages)}</span>
				</div>
				<button
					class="page-btn"
					onclick={() => goToPage(page + 1)}
					disabled={page >= Math.max(1, numPages)}
					aria-label={m.shared_pdf_viewer_next_page()}>›</button
				>
				<button
					class="page-btn small"
					onclick={zoomOut}
					title={m.shared_pdf_viewer_zoom_out()}
					aria-label={m.shared_pdf_viewer_zoom_out()}>−</button
				>
				<span class="zoom-label">{zoomLabel()}</span>
				<button
					class="page-btn small"
					onclick={zoomIn}
					title={m.shared_pdf_viewer_zoom_in()}
					aria-label={m.shared_pdf_viewer_zoom_in()}>+</button
				>
				<button
					class="page-btn small"
					type="button"
					onclick={openPdfInNewTab}
					title={m.shared_pdf_viewer_open_in_new_tab()}
					aria-label={m.shared_pdf_viewer_open_in_new_tab()}>↗</button
				>
			</div>
		</div>
		{@render pageBarTool?.()}
	</div>

	<div class="pdf-stage" bind:this={pdfStageEl}>
		<div class="pdf-layout">
			<div class="pdf-sidebar-cluster" bind:this={pdfSidebarClusterEl}>
				{@render sidebarContent?.()}
				{@render sidebarResizer?.()}
			</div>
			<!-- svelte-ignore a11y_no_static_element_interactions -->
			<div
				class="pdf-canvas-host"
				bind:this={pdfCanvasHostEl}
				onscroll={handleDocumentScroll}
				onpointerdown={onDragPointerDown}
				onpointermove={onDragPointerMove}
				onpointerup={onDragPointerUp}
				onselectstart={(e) => e.preventDefault()}
			>
				<div class="pdf-pages">
					{#each pdfRenderedPages as pageNo (pageNo)}
						<div class="pdf-page" id={`${viewerId}-page-${pageNo}`} data-page={pageNo}>
							<div class="pdf-page-head">
								<span class="pdf-page-label">{m.shared_pdf_viewer_page()}</span>
								<span class="pdf-page-num">{String(pageNo).padStart(3, '0')}</span>
							</div>
							<div class="pdf-canvas-shell">
								<canvas class="pdf-canvas" id={`${viewerId}-canvas-${pageNo}`}></canvas>
								<div class="pdf-overlay" id={`${viewerId}-overlay-${pageNo}`}></div>
								{#if !showFloatingOverlayStack && floatingOverlay && floatingOverlayPage === pageNo}
									<div
										class="pdf-floating-overlay-anchor"
										style={`left:${floatingOverlayLeft}px; top:${floatingOverlayTop}px; max-width:${floatingOverlayMaxWidth}px;`}
									>
										<!-- svelte-ignore a11y_no_static_element_interactions -->
										<div
											class="pdf-floating-overlay-card"
											class:dragging={floatingOverlayDrag !== null}
											class:unplaced={floatingOverlayMaxHeight === 0}
								style={`box-sizing:border-box;max-height:${floatingOverlayMaxHeight}px;overflow-y:auto;`}
											onpointerdown={startFloatingOverlayDrag}
											onpointermove={moveFloatingOverlay}
											onpointerup={stopFloatingOverlayDrag}
											onpointercancel={stopFloatingOverlayDrag}
										>
											<div bind:this={floatingOverlayContent}>
												{@render floatingOverlay()}
											</div>
										</div>
									</div>
								{/if}
							</div>
							{#if showFloatingOverlayStack && floatingOverlays && floatingOverlayPages.includes(pageNo)}
								<div class="pdf-floating-overlay-stack">
									{@render floatingOverlays(pageNo)}
								</div>
							{/if}
						</div>
					{/each}
				</div>
			</div>
		</div>
		{#if dragSelecting}
			<div
				class="pdf-drag-indicator"
				style="top:{indViewportTop}px;left:{indViewportLeft}px;width:{indWidth}px;height:{indHeight}px;"
			></div>
		{/if}
		{#if pdfLoading}
			<div class="pdf-status"><span class="dot-loop"></span>{loadingLabel}</div>
		{/if}
		{#if pdfError}
			<div class="doc-error" style="padding-top:20px;">
				<div class="doc-error-title">{m.shared_pdf_viewer_cannot_render_this_pdf()}</div>
				<div class="doc-error-msg">
					{pdfError}<br />
					<button class="doc-error-link" type="button" onclick={openPdfInNewTab}
						>{m.shared_pdf_viewer_open_in_a_new_tab()}</button
					>
				</div>
			</div>
		{/if}
	</div>
</div>

<style>
	.pdf-viewer {
		display: flex;
		flex-direction: column;
		height: 100%;
		min-height: 0;
		min-width: 0;
		flex: 1 1 auto;
	}
	.doc-page-bar {
		position: sticky;
		top: 0;
		z-index: 4;
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 10px 14px;
		flex: 0 0 auto;
		border-bottom: 1px solid var(--ink-line-soft);
		background: var(--panel-bg);
	}
	.page-bar-sidebar-spacer {
		flex: 0 0 auto;
	}
	.page-controls-wrap {
		flex: 1;
		display: flex;
		justify-content: center;
		min-width: 0;
	}
	.page-controls {
		display: flex;
		align-items: center;
		gap: 10px;
	}
	.page-btn {
		height: 34px;
		min-width: 34px;
		border: 1px solid var(--ink-line);
		background: var(--panel-bg-alt);
		color: var(--text-primary);
		border-radius: 8px;
		cursor: pointer;
	}
	.page-btn.small {
		min-width: 30px;
		height: 30px;
	}
	.page-btn:disabled {
		opacity: 0.5;
		cursor: default;
	}
	.page-bar-label {
		display: flex;
		align-items: center;
		gap: 8px;
	}
	.page-bar-folio,
	.page-total,
	.zoom-label {
		font-family: var(--font-mono);
		font-size: 12px;
		color: var(--text-secondary);
	}
	.page-input {
		width: 68px;
		height: 34px;
		padding: 0 8px;
		border: 1px solid var(--ink-line);
		background: var(--panel-bg-alt);
		color: var(--text-primary);
		border-radius: 8px;
	}
	.pdf-stage {
		position: relative;
		min-height: 0;
		flex: 1;
		overflow: hidden;
	}
	.pdf-layout {
		display: flex;
		height: 100%;
		min-height: 100%;
		align-items: stretch;
	}
	.pdf-sidebar-cluster {
		display: flex;
		align-items: stretch;
		align-self: stretch;
		flex: 0 0 auto;
		height: 100%;
		min-height: 0;
		max-height: 100%;
	}
	.pdf-canvas-host {
		flex: 1;
		min-width: 0;
		padding: 18px;
		height: 100%;
		overflow: auto;
		touch-action: none;
		user-select: none;
		-webkit-user-select: none;
		-webkit-tap-highlight-color: transparent;
		scrollbar-width: thin;
		scrollbar-color: rgba(148, 163, 184, 0.25) transparent;
	}
	.pdf-canvas-host::-webkit-scrollbar {
		width: 6px;
	}
	.pdf-canvas-host::-webkit-scrollbar-thumb {
		background: rgba(148, 163, 184, 0.25);
		border-radius: 999px;
	}
	.pdf-canvas-host::-webkit-scrollbar-track {
		background: transparent;
	}
	.pdf-pages {
		display: flex;
		flex-direction: column;
		gap: 24px;
		align-items: center;
	}
	.pdf-page {
		position: relative;
	}
	.pdf-page-head {
		display: flex;
		justify-content: center;
		gap: 8px;
		margin-bottom: 10px;
	}
	.pdf-page-label,
	.pdf-page-num {
		font-family: var(--font-mono);
		font-size: 11px;
		color: var(--text-secondary);
		text-transform: uppercase;
		letter-spacing: 0.08em;
	}
	.pdf-canvas-shell {
		position: relative;
	}
	.pdf-canvas {
		display: block;
		background: white;
		box-shadow: 0 18px 40px rgba(0, 0, 0, 0.24);
	}
	.pdf-overlay {
		position: absolute;
		left: 0;
		top: 0;
		pointer-events: none;
	}
	.pdf-floating-overlay-anchor {
		position: absolute;
		width: max-content;
		left: 0;
		top: 0;
		z-index: 3;
		pointer-events: none;
	}
	.pdf-floating-overlay-stack {
		margin: 8px 8px 0 auto;
		display: flex;
		flex-direction: column;
		gap: 8px;
		width: min(320px, calc(100% - 16px));
		max-height: 50vh;
		overflow-y: auto;
		overscroll-behavior: contain;
		pointer-events: auto;
	}
	.pdf-floating-overlay-card {
		pointer-events: auto;
		cursor: grab;
		touch-action: none;
		user-select: none;
		-webkit-user-select: none;
		max-width: min(420px, calc(100vw - 48px));
	}
	.pdf-floating-overlay-card.unplaced {
		visibility: hidden;
	}
	.pdf-floating-overlay-card.dragging {
		cursor: grabbing;
	}
	.pdf-drag-indicator {
		position: fixed;
		z-index: 10;
		pointer-events: none;
		background: transparent;
		border-left: 3px solid rgba(99, 102, 241, 0.5);
		border-right: 3px solid rgba(99, 102, 241, 0.5);
	}
	.pdf-status {
		position: sticky;
		left: 0;
		bottom: 14px;
		margin: 0 auto;
		width: fit-content;
		padding: 8px 12px;
		border-radius: 999px;
		background: rgba(15, 18, 24, 0.86);
		border: 1px solid var(--ink-line);
		color: var(--text-secondary);
		font-family: var(--font-mono);
		font-size: 12px;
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
	.doc-error {
		text-align: center;
		padding: 80px 20px;
		color: var(--text-muted);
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
	.doc-error-link {
		color: var(--brass);
		text-decoration: underline;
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
</style>
