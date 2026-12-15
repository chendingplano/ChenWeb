<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { browser } from '$app/environment';
	import { goto, replaceState } from '$app/navigation';
	import { page } from '$app/state';
	import { selectionUrl } from './navigation-state';
	import { onMount, type Snippet } from 'svelte';
	import { theme } from '$lib/stores/theme.svelte';
	import type { SiteConfig } from '$lib/services/siteConfigService';
	import type { KbReferenceDetails } from '$lib/services/kbService';
	import SiteHeader from '../../../routes/semos/components/SiteHeader.svelte';
	import NavRail from '$lib/components/home3/nav-rail.svelte';
	import ContentPanel from '$lib/components/home3/content-panel.svelte';
	import ContextShelf from '$lib/components/home3/context-shelf.svelte';
	import { findingShelf } from './finding-shelf-store.svelte';
	import {
		createRailState,
		handleRailButtonAction,
		handleRailHoverChange as getNextRailHoverState
	} from '$lib/components/home3/rail-state.js';

	type ActiveSelection = {
		itemId: string;
		childId?: string;
		itemTitle: string;
		childTitle?: string;
	};

	// `pageKey` (optional) enables DB-backed NavRail config for this host route
	// (spec 2026072001 §11). /development passes 'development'; /home3 omits it
	// and keeps the full hardcoded menu.
	let { siteConfig, pageKey = undefined }: { siteConfig: SiteConfig; pageKey?: string } = $props();

	// --- Layout dimensions (adjust here to change panel sizes) ---
	const RAIL_WIDTH_COLLAPSED = 56; // collapsed icon-rail width in px
	const RAIL_WIDTH_DEFAULT = 240; // default expanded rail width in px
	const RAIL_WIDTH_MIN = 180; // minimum draggable rail width in px
	const RAIL_WIDTH_MAX = 320; // maximum draggable rail width in px
	const SHELF_WIDTH_DEFAULT = 480; // default context shelf width in px
	const SHELF_WIDTH_MIN = 220; // minimum draggable shelf width in px
	const CONTENT_WIDTH_MIN = 300; // the middle content panel never gets narrower than this when the shelf or rail is dragged wider
	const AUTO_SHRINK_EXPAND_STORAGE_KEY = 'chenweb:home3:auto-shrink-expand';

	// --- Shadows (adjust here to change depth/elevation) ---
	const shadowCard = '0 1px 3px rgba(0,0,0,0.08), 0 1px 2px rgba(0,0,0,0.04)'; // resting card
	const shadowCardDark = '0 1px 3px rgba(0,0,0,0.30)'; // resting card (dark)
	const shadowHover = '0 4px 12px rgba(0,0,0,0.10)'; // card on hover
	const shadowDropdown = '0 8px 24px rgba(0,0,0,0.12)'; // floating panels

	// --- Border radii (adjust here to change roundedness — used in child components) ---
	const radiusCard = '12px'; // cards, panels
	const radiusButton = '8px'; // buttons, inputs, tags
	const radiusChip = '6px'; // small status chips, badges
	void radiusCard;

	// --- Animation durations (adjust here to change transition feel) ---
	const durationHover = '150ms'; // hover colour transitions
	const durationPanel = '200ms'; // panel expand/collapse (rail, shelf)
	const durationAurora = '18s'; // aurora blob drift cycle (slower = calmer)

	// Design tokens exported for reference — used by child components or at callsites
	// (TypeScript may warn on unused; values are intentionally declared here as single source of truth)
	const _tokens = {
		shadowCard,
		shadowCardDark,
		shadowHover,
		shadowDropdown,
		radiusButton,
		radiusChip,
		durationHover,
		durationAurora
	};
	void _tokens;

	// --- App state ---
	let darkMode = $derived(theme.isDark);
	let railWidth = $state(RAIL_WIDTH_DEFAULT); // expanded width, preserved across mode changes
	let autoShrinkExpand = $state(false);
	let railExpanded = $state(false);
	let shelfWidth = $state(SHELF_WIDTH_DEFAULT); // context shelf width
	let shelfOpen = $state(true); // context shelf visibility
	$effect(() => {
		findingShelf.onOpen = () => (shelfOpen = true);
		return () => {
			findingShelf.onOpen = null;
		};
	});
	let metricDetails = $state<Snippet | null>(null);
	let summaryDetails = $state<Snippet | null>(null);
	let imageViewerDetails = $state<Snippet | null>(null);
	let artifactDetails = $state<Snippet | null>(null);
	let referenceDetails = $state<KbReferenceDetails | null>(null);
	let selectedReferences = $state<{
		production: Record<string, unknown> | null;
		gold: Record<string, unknown> | null;
	} | null>(null);
	let selectedMetrics = $state<{
		production: Record<string, unknown> | null;
		gold: Record<string, unknown> | null;
	} | null>(null);
	let activeMenu = $state<ActiveSelection | null>({
		itemId: 'dashboard',
		itemTitle: m.nav_dashboard()
	});
	// Hybrid Search Benchmark → Analyze opens the run page in a new tab with ?analyze=<result id>.
	// Read once from the loaded URL (replaceState does not update page.url); choosing another page
	// leaves the analysis.
	const HYBRID_BENCH_RUN_CHILD = 'sysadmin-hybrid-search-benchmark-run';
	const analyzeParam = Number(page.url.searchParams.get('analyze'));
	let analyzeResultId = $state<number | null>(
		Number.isInteger(analyzeParam) && analyzeParam > 0 ? analyzeParam : null
	);
	$effect(() => {
		if (
			activeMenu?.childId !== 'kb-metrics' &&
			activeMenu?.childId !== 'sysadmin-llm-models' &&
			activeMenu?.childId !== 'sysadmin-llm-metrics-gold' &&
			activeMenu?.childId !== HYBRID_BENCH_RUN_CHILD
		)
			metricDetails = null;
		if (
			activeMenu?.childId !== 'sysadmin-llm-summaries-gold' &&
			activeMenu?.childId !== 'sysadmin-llm-summaries-benchmark'
		)
			summaryDetails = null;
		if (activeMenu?.childId !== 'sysadmin-llm-metrics-benchmark') {
			selectedMetrics = null;
		}
		if (activeMenu?.childId !== 'sysadmin-llm-references-benchmark') selectedReferences = null;
		if (activeMenu?.childId !== 'sysadmin-llm-references-gold') referenceDetails = null;
		if (activeMenu?.childId !== 'apps-images') imageViewerDetails = null;
		if (activeMenu?.childId !== 'ontology-topics') artifactDetails = null;
	});
	// Product Review, Review Metrics and Gold Products (Product Viewer) use the shelf's space for their own panes — hide it while
	// it's the active content, without touching the stored shelfOpen toggle so
	// other pages keep whatever open/closed state the user last left them in.
	let shelfVisible = $derived(
		shelfOpen &&
			activeMenu?.itemId !== 'chat' &&
			activeMenu?.childId !== 'apps-product-review' &&
			activeMenu?.childId !== 'sysadmin-llm-review-metrics' &&
			activeMenu?.childId !== 'sysadmin-llm-products-gold' &&
			activeMenu?.childId !== 'sysadmin-llm-topics-gold' &&
			activeMenu?.childId !== 'sysadmin-llm-compliance-gold'
	);
	let settingsHydrated = $state(false);
	let railExpandedBeforeFocus = false;
	let contentFocusActive = false;

	onMount(() => {
		const persistedValue = browser ? localStorage.getItem(AUTO_SHRINK_EXPAND_STORAGE_KEY) : null;
		let initialRailState = createRailState();

		if (persistedValue === 'true' || persistedValue === 'false') {
			initialRailState = createRailState({ autoShrinkExpand: persistedValue === 'true' });
		} else if (persistedValue) {
			try {
				const parsedValue = JSON.parse(persistedValue);
				initialRailState = createRailState({
					autoShrinkExpand: parsedValue.autoShrinkExpand,
					railExpanded: parsedValue.railExpanded
				});
			} catch {
				initialRailState = createRailState();
			}
		}

		autoShrinkExpand = initialRailState.autoShrinkExpand;
		railExpanded = initialRailState.railExpanded;
		settingsHydrated = true;
	});

	$effect(() => {
		if (!browser || !settingsHydrated) return;
		localStorage.setItem(
			AUTO_SHRINK_EXPAND_STORAGE_KEY,
			JSON.stringify({
				autoShrinkExpand,
				railExpanded
			})
		);
	});

	// --- Drag resize state ---
	let isDraggingRail = false;
	let isDraggingShelf = false;
	let dragStartX = 0;
	let dragStartWidth = 0;
	let dragMaxWidth = 0; // widest the dragged panel may get while the middle content stays >= CONTENT_WIDTH_MIN
	let bodyEl: HTMLDivElement | null = $state(null);

	// The width the dragged panel may grow by: whatever the middle content panel has beyond its minimum.
	function contentSpare(): number {
		const content = bodyEl?.querySelector<HTMLElement>(':scope > main');
		if (!content) return 0;
		return Math.max(0, content.getBoundingClientRect().width - CONTENT_WIDTH_MIN);
	}

	function startRailDrag(e: MouseEvent) {
		isDraggingRail = true;
		dragStartX = e.clientX;
		dragStartWidth = railWidth;
		dragMaxWidth = Math.min(RAIL_WIDTH_MAX, Math.max(railWidth, railWidth + contentSpare()));
		document.addEventListener('mousemove', onMouseMove);
		document.addEventListener('mouseup', onMouseUp);
		e.preventDefault();
	}

	function startShelfDrag(e: MouseEvent) {
		isDraggingShelf = true;
		dragStartX = e.clientX;
		dragStartWidth = shelfWidth;
		dragMaxWidth = Math.max(shelfWidth, shelfWidth + contentSpare());
		document.addEventListener('mousemove', onMouseMove);
		document.addEventListener('mouseup', onMouseUp);
		e.preventDefault();
	}

	function onMouseMove(e: MouseEvent) {
		if (isDraggingRail) {
			const delta = e.clientX - dragStartX;
			railWidth = Math.max(RAIL_WIDTH_MIN, Math.min(dragMaxWidth, dragStartWidth + delta));
		}
		if (isDraggingShelf) {
			// Dragging shelf left edge: leftward drag = wider shelf
			const delta = dragStartX - e.clientX;
			shelfWidth = Math.max(SHELF_WIDTH_MIN, Math.min(dragMaxWidth, dragStartWidth + delta));
		}
	}

	function onMouseUp() {
		isDraggingRail = false;
		isDraggingShelf = false;
		document.removeEventListener('mousemove', onMouseMove);
		document.removeEventListener('mouseup', onMouseUp);
	}

	function handleMenuSelect(selection: ActiveSelection) {
		if (selection.itemId === '__logout__') {
			handleLogout();
			return;
		}
		if (selection.childId !== HYBRID_BENCH_RUN_CHILD) analyzeResultId = null;
		activeMenu = selection;
		// Shallow replaceState leaves page.url at the originally loaded URL. Use
		// the address bar so returning to that view also replaces the previous URL.
		const currentUrl = new URL(window.location.href);
		const url = selectionUrl(currentUrl, selection);
		if (analyzeResultId === null) url.searchParams.delete('analyze');
		// Restoring the existing URL during mount runs before SvelteKit's router is ready.
		if (url.href !== currentUrl.href) replaceState(url, page.state);
	}

	async function handleLogout() {
		try {
			const res = await fetch('/auth/logout', { method: 'DELETE', credentials: 'same-origin' });
			if (res.ok) goto('/login');
		} catch (err) {
			console.error('Logout error:', err);
		}
	}

	function handleRailButton() {
		const nextState = handleRailButtonAction({
			autoShrinkExpand,
			railExpanded
		});

		autoShrinkExpand = nextState.autoShrinkExpand;
		railExpanded = nextState.railExpanded;
	}

	function handleRailHoverChange(hovered: boolean) {
		const nextState = getNextRailHoverState(
			{
				autoShrinkExpand,
				railExpanded
			},
			hovered
		);

		railExpanded = nextState.railExpanded;
	}

	function handleAutoShrinkExpandChange(enabled: boolean) {
		autoShrinkExpand = enabled;
		if (enabled) {
			railExpanded = false;
		} else {
			railExpanded = true;
		}
	}

	function handleContentFocusMode(focused: boolean) {
		if (contentFocusActive === focused) return;
		contentFocusActive = focused;
		if (focused) {
			railExpandedBeforeFocus = railExpanded;
			railExpanded = false;
		} else {
			railExpanded = railExpandedBeforeFocus;
		}
	}

	// Derived colours for the root layout dividers
	let borderColor = $derived(darkMode ? '#2D3348' : '#E4E6EB'); // border / divider lines
	let accent = $derived(darkMode ? '#818CF8' : '#6366F1'); // primary accent (indigo)
	let currentRailOffset = $derived(railExpanded ? railWidth : RAIL_WIDTH_COLLAPSED);

	// Effective rail width for layout (kept for reference; actual width computed inside NavRail)
	const _railCollapsed = RAIL_WIDTH_COLLAPSED;
	void _railCollapsed;
	// let effectiveRailWidth = $derived((railExpanded || railPinned) ? railWidth : RAIL_WIDTH_COLLAPSED);
	// void effectiveRailWidth;
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div
	class="flex flex-col overflow-hidden"
	style="height:100vh; background:{darkMode ? '#171B26' : '#F2F4F7'}; color:{darkMode
		? '#E2E8F0'
		: '#111827'};"
>
	<SiteHeader config={siteConfig} />

	<!-- Main body: rail + content + shelf -->
	<div bind:this={bodyEl} class="flex flex-1 overflow-hidden select-none">
		<!-- Nav Rail -->
		<NavRail
			{darkMode}
			{activeMenu}
			{autoShrinkExpand}
			{pageKey}
			expanded={railExpanded}
			width={railWidth}
			onSelect={handleMenuSelect}
			onRelabel={(selection) => {
				activeMenu = selection;
			}}
			onToggleRail={handleRailButton}
			onWidthDragStart={startRailDrag}
			onHoverChange={handleRailHoverChange}
		/>

		<!-- Rail resize divider (only in manual expanded mode) -->
		{#if railExpanded && !autoShrinkExpand}
			<div
				class="group flex shrink-0 cursor-col-resize items-center justify-center"
				style="width:4px; background:{borderColor}; transition:background {durationPanel};"
				onmousedown={startRailDrag}
				onmouseenter={(e) => {
					(e.currentTarget as HTMLElement).style.background = accent + '50';
				}}
				onmouseleave={(e) => {
					(e.currentTarget as HTMLElement).style.background = borderColor;
				}}
				title={m.dashboard_drag_to_resize_rail()}
			>
				<div
					class="flex flex-col gap-1 opacity-0 transition-opacity duration-150 group-hover:opacity-100"
				>
					{#each Array(4) as _}
						<div class="h-1 w-1 rounded-full" style="background:{accent};"></div>
					{/each}
				</div>
			</div>
		{/if}

		<!-- Content Panel (scrollable) -->
		<ContentPanel
			{darkMode}
			{activeMenu}
			{shelfOpen}
			{autoShrinkExpand}
			{siteConfig}
			{analyzeResultId}
			onReferenceDetailsChange={(details) => {
				referenceDetails = details;
				if (details) shelfOpen = true;
			}}
			onSelectMetrics={(metrics) => (selectedMetrics = metrics)}
			onSelectReferences={(references) => (selectedReferences = references)}
			onMetricDetailsChange={(details) => {
				metricDetails = details;
				if (details) shelfOpen = true;
			}}
			onSummaryDetailsChange={(details) => {
				summaryDetails = details;
				if (details) shelfOpen = true;
			}}
			onImageViewerDetailsChange={(details) => {
				imageViewerDetails = details;
				if (details) shelfOpen = true;
			}}
			onArtifactDetailsChange={(details) => {
				artifactDetails = details;
				if (details) shelfOpen = true;
			}}
			railOffset={currentRailOffset}
			onToggleShelf={() => {
				shelfOpen = !shelfOpen;
			}}
			onAutoShrinkExpandChange={handleAutoShrinkExpandChange}
			onFocusModeChange={handleContentFocusMode}
			onOpenChat={() => handleMenuSelect({ itemId: 'chat', itemTitle: m.nav_chat() })}
		/>

		<!-- Shelf resize divider (only when open) -->
		{#if shelfVisible}
			<div
				class="group flex shrink-0 cursor-col-resize items-center justify-center"
				style="width:4px; background:{borderColor}; transition:background {durationPanel};"
				onmousedown={startShelfDrag}
				onmouseenter={(e) => {
					(e.currentTarget as HTMLElement).style.background = accent + '50';
				}}
				onmouseleave={(e) => {
					(e.currentTarget as HTMLElement).style.background = borderColor;
				}}
				title={m.dashboard_drag_to_resize_shelf()}
			>
				<div
					class="flex flex-col gap-1 opacity-0 transition-opacity duration-150 group-hover:opacity-100"
				>
					{#each Array(4) as _}
						<div class="h-1 w-1 rounded-full" style="background:{accent};"></div>
					{/each}
				</div>
			</div>
		{/if}

		<!-- Context Shelf -->
		{#if shelfVisible}
			<ContextShelf
				{darkMode}
				{activeMenu}
				{selectedMetrics}
				{selectedReferences}
				{metricDetails}
				{summaryDetails}
				{imageViewerDetails}
				{artifactDetails}
				{referenceDetails}
				width={shelfWidth}
				open={shelfOpen}
				onDragStart={startShelfDrag}
				onClose={() => {
					shelfOpen = false;
				}}
			/>
		{/if}
	</div>
</div>
