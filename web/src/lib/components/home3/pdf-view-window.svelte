<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { onMount, untrack } from 'svelte';
	import type { Snippet } from 'svelte';
	import SharedPdfViewer from './shared-pdf-viewer.svelte';
	import type { TableReference } from './pdf-table-geometry';
	import type { PdfPageViewport } from './shared-pdf-viewer.svelte';
	import {
		clampPdfSidebarWidth,
		clampPdfViewWindowZoom,
		readPdfViewWindowSettings,
		writePdfViewWindowSettings
	} from './pdf-view-window-settings.js';
	import PdfLineSelectionDialog from './pdf-line-selection-dialog.svelte';
	import { getRawLines, type RawLine } from '$lib/services/kbService';

	let {
		inputId,
		fileUrl,
		page = $bindable(1),
		scrollProgress = $bindable<number | null>(null),
		pagePosition = $bindable<number | null>(null),
		zoom = $bindable(0.5),
		restoreZoom = true,
		numPages = $bindable(0),
		highlightVersion = 0,
		highlightPages,
		alignOverflowingHighlights = false,
		renderHighlights,
		tableReferences = [],
		loadingLabel = m.pdf_view_window_rendering_page(),
		respectPageRotation = true,
		sidebarMinWidth = 140,
		sidebarMaxWidth = 420,
		sidebarDefaultWidth = 270,
		sidebarTitle = m.pdf_view_window_metadata(),
		sidebarSettingsKey = null,
		sidebarWidthSettingLabel = m.pdf_view_window_metadata_panel_width(),
		showSidebar = true,
		zoomSettingLabel = m.pdf_view_window_zoom(),
		darkMode = true,
		showingLines = $bindable(false),
		selectedLines = $bindable([] as number[]),
		enableSelectionDialog = true,
		onselect,
		ondragmove,
		toolbar,
		linesView,
		sidebar,
		floatingOverlay,
		floatingOverlays,
		floatingOverlayPages = [],
		showAllFloatingOverlays = false
	}: {
		inputId: number | null;
		fileUrl: string;
		page?: number;
		scrollProgress?: number | null;
		pagePosition?: number | null;
		zoom?: number;
		restoreZoom?: boolean;
		numPages?: number;
		highlightVersion?: number | string;
		highlightPages?: number[];
		alignOverflowingHighlights?: boolean;
		renderHighlights?: (pageNo: number, viewport: PdfPageViewport, overlay: HTMLDivElement, resolvedTableLines: ReadonlySet<number>) => void;
		tableReferences?: TableReference[];
		loadingLabel?: string;
		respectPageRotation?: boolean;
		sidebarMinWidth?: number;
		sidebarMaxWidth?: number;
		sidebarDefaultWidth?: number;
		sidebarTitle?: string;
		sidebarSettingsKey?: string | null;
		sidebarWidthSettingLabel?: string;
		showSidebar?: boolean;
		zoomSettingLabel?: string;
		darkMode?: boolean;
		showingLines?: boolean;
		selectedLines?: number[];
		enableSelectionDialog?: boolean;
		onselect?: (ranges: Array<{
			pageNumber: number;
			viewportY1: number;
			viewportY2: number;
			viewport: PdfPageViewport;
		}>) => void;
		ondragmove?: (ranges: Array<{
			pageNumber: number;
			viewportY1: number;
			viewportY2: number;
			viewport: PdfPageViewport;
		}>) => void;
		toolbar?: Snippet;
		linesView?: Snippet;
		sidebar?: Snippet;
		floatingOverlay?: Snippet;
		floatingOverlays?: Snippet<[number]>;
		floatingOverlayPages?: number[];
		showAllFloatingOverlays?: boolean;
	} = $props();

	// ---- Built-in selection dialog state (used when enableSelectionDialog=true and no external onselect) ----
	let builtinDialogOpen = $state(false);
	let builtinSelectionDetail = $state<Array<{
		pageNumber: number;
		viewportY1: number;
		viewportY2: number;
		viewport: PdfPageViewport;
	}> | null>(null);
	let builtinRawLines = $state<RawLine[]>([]);
	let builtinRawLinesInputId = $state<number | null>(null);
	let builtinDragPreviewLines = $state<number[]>([]);
	let builtinRepaintVersion = $state(0);

	let useBuiltinDialog = $derived(enableSelectionDialog && !onselect);

	$effect(() => {
		if (!useBuiltinDialog || inputId == null || inputId === builtinRawLinesInputId) return;
		builtinRawLinesInputId = inputId;
		builtinRawLines = [];
		getRawLines(inputId)
			.then((res) => {
				if (inputId === builtinRawLinesInputId) builtinRawLines = res.lines ?? [];
			})
			.catch(() => {});
	});

	function handleBuiltinSelect(ranges: Array<{
		pageNumber: number;
		viewportY1: number;
		viewportY2: number;
		viewport: PdfPageViewport;
	}>) {
		// Keep builtinDragPreviewLines so the selected lines stay highlighted while dialog is open.
		// Cleared by the effect below when the dialog closes.
		builtinSelectionDetail = ranges;
		builtinDialogOpen = true;
	}

	let builtinDialogPrevOpen = false;
	$effect(() => {
		const isOpen = builtinDialogOpen;
		if (!isOpen && builtinDialogPrevOpen) {
			builtinDragPreviewLines = [];
			builtinRepaintVersion++;
		}
		builtinDialogPrevOpen = isOpen;
	});

	function handleBuiltinDragMove(ranges: Array<{
		pageNumber: number;
		viewportY1: number;
		viewportY2: number;
		viewport: PdfPageViewport;
	}>) {
		const previewLines: number[] = [];
		for (const { pageNumber, viewportY1, viewportY2, viewport } of ranges) {
			const pageLines = builtinRawLines.filter((l) => l.page_number === pageNumber);
			for (const line of pageLines) {
				if (!Array.isArray(line.coords) || line.coords.length < 4) continue;
				const [, vy1, , vy2] = mineruToViewport(line.coords, viewport);
				const lineTop = Math.min(vy1, vy2);
				const lineBottom = Math.max(vy1, vy2);
				if (Math.max(lineTop, viewportY1) <= Math.min(lineBottom, viewportY2)) {
					previewLines.push(line.line_number);
				}
			}
		}
		builtinDragPreviewLines = previewLines;
		// SharedPdfViewer calls paintOverlayForPage for each covered page immediately after,
		// so renderBuiltinHighlights will read the updated builtinDragPreviewLines.
	}

	// MinerU bboxes are in a ~1000×1000 pixel image space (top-left origin, y↓).
	// Scale directly to viewport — no Y-flip.
	const MINERU_COORD_SIZE = 1000;

	function mineruToViewport(coords: number[], vp: PdfPageViewport): [number, number, number, number] {
		return [
			coords[0] * vp.width / MINERU_COORD_SIZE,
			coords[1] * vp.height / MINERU_COORD_SIZE,
			coords[2] * vp.width / MINERU_COORD_SIZE,
			coords[3] * vp.height / MINERU_COORD_SIZE,
		];
	}

	const HIGHLIGHT_EXPAND_TOP_PX = 2;
	const HIGHLIGHT_EXPAND_RIGHT_PX = 20;

	function renderBuiltinHighlights(
		pageNo: number,
		viewport: PdfPageViewport,
		overlay: HTMLDivElement,
		resolvedTableLines: ReadonlySet<number>
	) {
		renderHighlights?.(pageNo, viewport, overlay, resolvedTableLines);
		if (builtinDragPreviewLines.length === 0) return;
		for (const ln of builtinRawLines) {
			if (ln.page_number !== pageNo) continue;
			if (!builtinDragPreviewLines.includes(ln.line_number)) continue;
			if (!Array.isArray(ln.coords) || ln.coords.length < 4) continue;
			const [vx1, vy1, vx2, vy2] = mineruToViewport(ln.coords, viewport);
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
			overlay.appendChild(mark);
		}
	}

	function handleBuiltinRawLineUpdate(updated: RawLine) {
		builtinRawLines = builtinRawLines.map((l) =>
			l.page_number === updated.page_number && l.line_number === updated.line_number
				? updated
				: l
		);
	}

	let effectiveOnSelect = $derived(useBuiltinDialog ? handleBuiltinSelect : onselect);
	let effectiveOnDragMove = $derived(useBuiltinDialog ? handleBuiltinDragMove : ondragmove);
	let effectiveRenderHighlights = $derived(useBuiltinDialog ? renderBuiltinHighlights : renderHighlights);
	let effectiveHighlightVersion = $derived(highlightVersion);

	let pillSurface = $derived(darkMode ? 'rgba(15,23,42,0.55)' : 'rgba(255,255,255,0.72)');
	let pillBorder = $derived(darkMode ? 'rgba(148,163,184,0.18)' : 'rgba(100,116,139,0.18)');
	let pillText = $derived(darkMode ? '#94a3b8' : '#64748b');
	let pillHover = $derived(darkMode ? 'rgba(99,102,241,0.14)' : 'rgba(99,102,241,0.10)');

	let panelWidth = $state(untrack(() => sidebarDefaultWidth));
	let resizing = $state(false);
	let settingsOpen = $state(false);
	let storage: Storage | null = null;

	function sidebarWidthOptions() {
		return {
			minWidth: sidebarMinWidth,
			maxWidth: sidebarMaxWidth,
			defaultWidth: sidebarDefaultWidth
		};
	}

	function clamp(w: number): number {
		return clampPdfSidebarWidth(w, sidebarWidthOptions());
	}

	function savePanelWidth(nextWidth: number) {
		panelWidth = clamp(nextWidth);
		if (!sidebarSettingsKey || !storage) return;
		writePdfViewWindowSettings(
			storage,
			sidebarSettingsKey,
			{ sidebarWidth: panelWidth, zoom },
			sidebarWidthOptions()
		);
	}

	function zoomPercentLabel(value: number): string {
		return `${Math.round(value * 100)}%`;
	}

	function saveZoom(nextZoom: number) {
		zoom = clampPdfViewWindowZoom(nextZoom);
		if (!sidebarSettingsKey || !storage) return;
		writePdfViewWindowSettings(
			storage,
			sidebarSettingsKey,
			{ sidebarWidth: panelWidth, zoom },
			sidebarWidthOptions()
		);
	}

	function closeSettings() {
		settingsOpen = false;
	}

	function startResize(event: PointerEvent) {
		event.preventDefault();
		const handle = event.currentTarget as HTMLElement | null;
		const startX = event.clientX;
		const startWidth = clamp(panelWidth);
		resizing = true;
		document.body.style.cursor = 'col-resize';
		document.body.style.userSelect = 'none';
		handle?.setPointerCapture?.(event.pointerId);

		const handleMove = (e: PointerEvent) => {
			savePanelWidth(startWidth + (e.clientX - startX));
		};
		const handleUp = (e: PointerEvent) => {
			resizing = false;
			document.body.style.cursor = '';
			document.body.style.userSelect = '';
			handle?.releasePointerCapture?.(e.pointerId);
			window.removeEventListener('pointermove', handleMove);
			window.removeEventListener('pointerup', handleUp);
			window.removeEventListener('pointercancel', handleUp);
		};

		window.addEventListener('pointermove', handleMove);
		window.addEventListener('pointerup', handleUp, { once: true });
		window.addEventListener('pointercancel', handleUp, { once: true });
	}

	function onResizerKeydown(event: KeyboardEvent) {
		if (event.key === 'ArrowLeft') {
			event.preventDefault();
			savePanelWidth(clamp(panelWidth) - 16);
		} else if (event.key === 'ArrowRight') {
			event.preventDefault();
			savePanelWidth(clamp(panelWidth) + 16);
		} else if (event.key === 'Home') {
			event.preventDefault();
			savePanelWidth(sidebarMinWidth);
		} else if (event.key === 'End') {
			event.preventDefault();
			savePanelWidth(sidebarMaxWidth);
		}
	}

	function onClickAway(e: MouseEvent) {
		if (selectedLines.length === 0) return;
		const target = e.target as HTMLElement;
		if (target.closest('.pvw-tool-btn')) return;
		selectedLines = [];
	}

	onMount(() => {
		storage = window.localStorage;
		const settings = readPdfViewWindowSettings(
			storage,
			sidebarSettingsKey,
			sidebarWidthOptions()
		);
		panelWidth = settings.sidebarWidth;
		if (restoreZoom) zoom = settings.zoom;
		window.addEventListener('click', onClickAway, { capture: true });
		return () => window.removeEventListener('click', onClickAway, { capture: true });
	});

	$effect(() => {
		zoom = clampPdfViewWindowZoom(zoom);
	});
</script>

{#snippet viewerToolbar()}
	{#if toolbar}
		<div
			class="pvw-toolbar-pill"
			style={`--pvw-surf:${pillSurface}; --pvw-bdc:${pillBorder}; --pvw-tc:${pillText}; --pvw-hvr:${pillHover};`}
		>
			{@render toolbar()}
		</div>
	{/if}
{/snippet}

<div class="pvw-container">
	{#if showingLines && linesView}
		<!-- Keep the view toggle reachable when the PDF viewer is unmounted. -->
		{#if toolbar}
			<div class="pvw-lines-toolbar">
				{@render viewerToolbar()}
			</div>
		{/if}
		<div class="pvw-lines-host">
			{@render linesView()}
		</div>
	{:else}
		<SharedPdfViewer
			{inputId}
			{fileUrl}
			bind:page
			bind:scrollProgress
			bind:pagePosition
			bind:zoom
			bind:numPages
			highlightVersion={effectiveHighlightVersion}
			{highlightPages}
			{alignOverflowingHighlights}
			repaintVersion={useBuiltinDialog ? builtinRepaintVersion : undefined}
			{tableReferences}
			renderHighlights={effectiveRenderHighlights}
			{floatingOverlay}
			{floatingOverlays}
			{floatingOverlayPages}
			{showAllFloatingOverlays}
			{loadingLabel}
			{respectPageRotation}
			onselect={effectiveOnSelect}
			ondragmove={effectiveOnDragMove}
		>
			{#snippet pageBarTool()}
				{@render viewerToolbar()}
			{/snippet}
			{#snippet sidebarContent()}
				{#if sidebar && showSidebar}
					<div class="pvw-shell" style={`width:${clamp(panelWidth)}px;`}>
						<aside class="pvw-sidebar-panel">
							<div class="pvw-sidebar-head">
								<div class="pvw-sidebar-title">{sidebarTitle}</div>
								<button
									type="button"
									class="pvw-settings-btn"
									class:active={settingsOpen}
									aria-expanded={settingsOpen}
									aria-label={m.pdf_view_window_sidebar_settings()}
									onclick={() => {
										settingsOpen = !settingsOpen;
									}}
								>
									{m.pdf_view_window_settings()}
								</button>
							</div>
							<div class="pvw-sidebar-body">
								{@render sidebar()}
							</div>
						</aside>
						<button
							type="button"
							class="pvw-resizer"
							class:active={resizing}
							aria-label={m.pdf_view_window_resize_panel()}
							onpointerdown={startResize}
							onkeydown={onResizerKeydown}
						>
							<span class="pvw-resizer-grip" aria-hidden="true"></span>
						</button>
					</div>
				{/if}
			{/snippet}
		</SharedPdfViewer>
	{/if}
</div>

{#if useBuiltinDialog}
	<PdfLineSelectionDialog
		{inputId}
		bind:open={builtinDialogOpen}
		rawLines={builtinRawLines}
		selectionDetail={builtinSelectionDetail}
		onrawlineupdate={handleBuiltinRawLineUpdate}
	/>
{/if}

{#if settingsOpen}
	<div
		class="pvw-settings-dialog-overlay"
		aria-hidden="true"
		onclick={closeSettings}
		onkeydown={(event) => {
			if (event.key === 'Escape') closeSettings();
		}}
	>
		<div
			class="pvw-settings-dialog"
			role="dialog"
			aria-modal="true"
			aria-label={m.pdf_view_window_pdf_viewer_settings()}
			tabindex="0"
			onclick={(event) => event.stopPropagation()}
			onkeydown={(event) => event.stopPropagation()}
		>
			<div class="pvw-settings-dialog-head">
				<div class="pvw-settings-dialog-title">{m.pdf_view_window_settings()}</div>
				<button type="button" class="pvw-settings-close-btn" onclick={closeSettings}>{m.pdf_view_window_close()}</button>
			</div>
			<div class="pvw-settings-dialog-body">
				<label class="pvw-settings-field">
					<span class="pvw-settings-label">{m.pdf_view_window_px({ sidebarWidthSettingLabel, panelWidth })}</span>
					<input
						class="pvw-settings-range"
						type="range"
						min={sidebarMinWidth}
						max={sidebarMaxWidth}
						step="1"
						value={panelWidth}
						oninput={(event) => {
							savePanelWidth(Number((event.currentTarget as HTMLInputElement).value));
						}}
					/>
				</label>
				<label class="pvw-settings-field">
					<span class="pvw-settings-label">{zoomSettingLabel} ({zoomPercentLabel(zoom)})</span>
					<input
						class="pvw-settings-range"
						type="range"
						min="0.1"
						max="3"
						step="0.05"
						value={zoom}
						oninput={(event) => {
							saveZoom(Number((event.currentTarget as HTMLInputElement).value));
						}}
					/>
				</label>
			</div>
		</div>
	</div>
{/if}

<style>
	:global(.pdf-highlight-preview) {
		position: absolute;
		background: rgba(22, 163, 74, 0.16);
		border: 1px solid rgba(22, 163, 74, 0.55);
		box-shadow: inset 0 0 0 1px rgba(134, 239, 172, 0.15);
	}

	.pvw-container {
		display: flex;
		flex-direction: column;
		flex: 1;
		min-height: 0;
		overflow: hidden;
	}

	.pvw-toolbar-pill {
		display: inline-flex;
		align-items: center;
		gap: 0;
		border-radius: 12px;
		border: 1px solid var(--pvw-bdc);
		background: var(--pvw-surf);
		backdrop-filter: blur(8px);
		padding: 3px;
		position: relative;
		z-index: 10;
	}

	.pvw-lines-toolbar {
		display: flex;
		justify-content: flex-end;
		flex-shrink: 0;
		padding: 10px 12px;
		border-bottom: 1px solid var(--ink-line);
		background: var(--panel-bg);
	}

	.pvw-lines-host {
		flex: 1;
		min-height: 0;
		overflow: auto;
		background: var(--panel-bg);
		scrollbar-width: thin;
		scrollbar-color: var(--ink-line) transparent;
	}

	.pvw-lines-host::-webkit-scrollbar {
		width: 10px;
	}
	.pvw-lines-host::-webkit-scrollbar-thumb {
		background: var(--ink-line);
		border-radius: 999px;
	}
	.pvw-lines-host::-webkit-scrollbar-track {
		background: transparent;
	}

	.pvw-shell {
		position: relative;
		flex: 0 0 auto;
		height: 100%;
		min-height: 0;
		max-height: 100%;
		align-self: stretch;
		padding-right: 16px;
	}

	.pvw-sidebar-panel {
		height: 100%;
		min-height: 0;
		max-height: 100%;
		display: flex;
		flex-direction: column;
		min-width: 0;
		background: var(--panel-bg);
		border: 1px solid var(--ink-line);
		overflow: hidden;
	}

	.pvw-sidebar-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding: 12px;
		border-bottom: 1px solid var(--ink-line-soft);
		background: var(--panel-bg);
		flex-shrink: 0;
	}

	.pvw-sidebar-title {
		font-family: var(--font-serif, serif);
		font-size: 24px;
		line-height: 1;
		color: var(--brass);
	}

	.pvw-settings-btn {
		height: 28px;
		padding: 0 10px;
		border: 1px solid var(--ink-line);
		background: var(--panel-bg-alt);
		color: var(--text-secondary);
		font-family: var(--font-mono, monospace);
		font-size: 10px;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		cursor: pointer;
	}

	.pvw-settings-btn:hover,
	.pvw-settings-btn.active,
	.pvw-settings-btn:focus-visible {
		border-color: var(--brass);
		color: var(--brass);
		outline: none;
	}

	.pvw-settings-field {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.pvw-settings-label {
		font-family: var(--font-mono, monospace);
		font-size: 10px;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--text-muted);
	}

	.pvw-settings-range {
		width: 100%;
		accent-color: var(--brass);
	}

	.pvw-settings-dialog-overlay {
		position: fixed;
		inset: 0;
		z-index: 40;
		display: flex;
		align-items: center;
		justify-content: center;
		padding: 24px;
		background: rgba(9, 12, 17, 0.62);
		backdrop-filter: blur(4px);
	}

	.pvw-settings-dialog {
		width: min(420px, 100%);
		border: 1px solid var(--ink-line);
		background: var(--panel-bg);
		box-shadow: 0 24px 80px rgba(0, 0, 0, 0.38);
	}

	.pvw-settings-dialog-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding: 14px 16px;
		border-bottom: 1px solid var(--ink-line-soft);
	}

	.pvw-settings-dialog-title {
		font-family: var(--font-serif, serif);
		font-size: 22px;
		color: var(--brass);
		line-height: 1;
	}

	.pvw-settings-close-btn {
		height: 30px;
		padding: 0 10px;
		border: 1px solid var(--ink-line);
		background: var(--panel-bg-alt);
		color: var(--text-secondary);
		font-family: var(--font-mono, monospace);
		font-size: 10px;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		cursor: pointer;
	}

	.pvw-settings-close-btn:hover,
	.pvw-settings-close-btn:focus-visible {
		border-color: var(--brass);
		color: var(--brass);
		outline: none;
	}

	.pvw-settings-dialog-body {
		display: flex;
		flex-direction: column;
		gap: 18px;
		padding: 16px;
	}

	.pvw-sidebar-body {
		flex: 1;
		min-height: 0;
		max-height: 100%;
		overflow-y: auto;
		overflow-x: hidden;
		padding: 12px;
		display: flex;
		flex-direction: column;
		gap: 12px;
		scrollbar-width: thin;
		scrollbar-color: var(--ink-line) transparent;
	}

	.pvw-sidebar-body::-webkit-scrollbar {
		width: 10px;
	}

	.pvw-sidebar-body::-webkit-scrollbar-thumb {
		background: var(--ink-line);
		border-radius: 999px;
	}

	.pvw-sidebar-body::-webkit-scrollbar-track {
		background: transparent;
	}

	.pvw-resizer {
		position: absolute;
		top: 0;
		right: 0;
		bottom: 0;
		display: flex;
		align-items: center;
		justify-content: center;
		width: 16px;
		min-height: 120px;
		padding: 0;
		border: 0;
		background: transparent;
		cursor: col-resize;
		user-select: none;
		touch-action: none;
		outline: none;
		z-index: 4;
	}

	.pvw-resizer::before {
		content: '';
		width: 1px;
		height: 100%;
		background: var(--ink-line);
		opacity: 0.8;
		transition: background 150ms ease;
	}

	.pvw-resizer:hover::before,
	.pvw-resizer.active::before,
	.pvw-resizer:focus-visible::before {
		background: var(--brass);
	}

	.pvw-resizer-grip {
		position: absolute;
		width: 8px;
		height: 52px;
		border-radius: 999px;
		background:
			radial-gradient(circle, var(--text-muted) 22%, transparent 24%) center 6px / 6px 12px repeat-y,
			var(--panel-bg);
		border: 1px solid var(--ink-line-soft);
		box-shadow: 0 0 0 2px rgba(0, 0, 0, 0.14);
		transition:
			border-color 150ms ease,
			background-color 150ms ease;
	}

	.pvw-resizer:hover .pvw-resizer-grip,
	.pvw-resizer.active .pvw-resizer-grip,
	.pvw-resizer:focus-visible .pvw-resizer-grip {
		border-color: var(--brass);
		background:
			radial-gradient(circle, var(--brass) 22%, transparent 24%) center 6px / 6px 12px repeat-y,
			var(--panel-bg);
	}

	@media (max-width: 1200px) {
		.pvw-shell {
			position: static;
			height: auto;
			width: auto !important;
			padding-right: 0;
		}
		.pvw-sidebar-panel {
			height: auto;
		}
		.pvw-resizer {
			display: none;
		}
	}
</style>
