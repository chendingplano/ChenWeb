<script module lang="ts">
	export type PageTabColors = {
		cardBg: string;
		surface2: string;
		borderColor: string;
		accent: string;
		accentTint: string;
		textPrimary: string;
		textSecondary: string;
		textMuted: string;
	};

	export type PageChange = { address?: string; showIds?: boolean; reloadHint?: boolean };

	/** What the Chat page can ask of a mounted page tab. */
	export type PageTabApi = { reload: () => void; pageContext: (text: string) => string };
</script>

<script lang="ts">
	// A chat tab that shows a live ChenWeb page (same-site frame) beside the
	// tab's harness conversation. The Chat page owns the session; this component
	// owns the frame, the page bar, Show IDs and the conversation strip.
	import { m } from '$lib/paraglide/messages.js';
	import { onMount, untrack } from 'svelte';
	import ArrowLeftIcon from '@lucide/svelte/icons/arrow-left';
	import ArrowRightIcon from '@lucide/svelte/icons/arrow-right';
	import RotateCwIcon from '@lucide/svelte/icons/rotate-cw';
	import TagsIcon from '@lucide/svelte/icons/tags';
	import ListPlusIcon from '@lucide/svelte/icons/list-plus';
	import PanelRightIcon from '@lucide/svelte/icons/panel-right';
	import HarnessDialog from '$lib/components/shared-ui/harness-dialog.svelte';
	import type { HarnessItem } from '$lib/components/shared-ui/harness-conversation';
	import type { HarnessDecision } from '$lib/services/harnessFrontendService';
	import IdOverlay from './IdOverlay.svelte';
	import { buildPageContext } from './component-ids';
	import { collectOccurrences, frameAddress, viewChildOf } from './page-dom';

	let {
		startAddress,
		title,
		items,
		running = false,
		active,
		colors,
		showIds,
		reloadHint,
		onDecide,
		onInsert,
		onAssignIds,
		onPageChange,
		onRegister
	}: {
		/** Where the frame starts; later navigation does not change it. */
		startAddress: string;
		title: string;
		items: HarnessItem[];
		running?: boolean;
		active: boolean;
		colors: PageTabColors;
		showIds: boolean;
		reloadHint: boolean;
		onDecide: (requestId: string, decision: HarnessDecision) => void;
		onInsert: (text: string) => void;
		onAssignIds?: (request: string) => void;
		onPageChange: (change: PageChange) => void;
		/** Receives the tab's functions on mount, and null when it is removed. */
		onRegister: (api: PageTabApi | null) => void;
	} = $props();

	// Prompts stay in the project's prompts directory; operators can select a version.
	const assignmentPrompts = import.meta.glob<string>(
		'../../../../prompts/prompt-assign-component-ids-v*.md',
		{ query: '?raw', import: 'default', eager: true }
	);
	const assignmentPrompt = assignmentPrompts[
		`../../../../prompts/${import.meta.env.VITE_ASSIGN_COMPONENT_IDS_PROMPT || 'prompt-assign-component-ids-v1.md'}`
	];
	let pageLoaded = $state(false);

	function assignIds() {
		if (!active || running || !pageLoaded || !assignmentPrompt || !onAssignIds) return;
		syncAddress();
		stripOpen = true;
		onPageChange({ showIds: true });
		onAssignIds(assignmentPrompt.trim());
	}

	// The frame keeps its first address: changing src would reload it.
	const src = untrack(() => startAddress);
	let frame = $state<HTMLIFrameElement>();
	let address = $state(untrack(() => startAddress));
	let body = $state<HTMLDivElement>();
	let stripOpen = $state(true);
	let stripWidth = $state(360);
	let dragging = $state(false);
	const STRIP_MIN = 260;

	// SvelteKit moves between pages with history.pushState, which fires no
	// event, so the address is also checked once a second.
	onMount(() => {
		const timer = setInterval(syncAddress, 1000);
		onRegister({ reload, pageContext });
		return () => {
			clearInterval(timer);
			onRegister(null);
		};
	});

	// Back and Forward use the tab's own list of addresses: the dashboard menu
	// replaces history entries instead of adding them, and the frame shares the
	// browser tab's history, so history.back() could leave the Chat page itself.
	let visited = $state<string[]>([untrack(() => startAddress)]);
	let visitedAt = $state(0);

	function syncAddress() {
		const current = frameAddress(frame);
		if (!current || current === address) return;
		address = current;
		if (visited[visitedAt] !== current) {
			visited = [...visited.slice(0, visitedAt + 1), current];
			visitedAt = visited.length - 1;
		}
		onPageChange({ address: current });
	}

	/** Reloads the page where the user has navigated to. */
	function reload() {
		if (reloadHint) onPageChange({ reloadHint: false });
		try {
			frame?.contentWindow?.location.reload();
		} catch {
			// The frame has not loaded yet.
		}
	}

	/** The page context for a message: the page, and each ID the text mentions. */
	function pageContext(text: string): string {
		syncAddress();
		let doc: Document | null | undefined;
		try {
			doc = frame?.contentDocument;
		} catch {
			doc = null;
		}
		const { view, child } = viewChildOf(address);
		return buildPageContext({ address, view, child, text, occurrences: doc ? collectOccurrences(doc) : [] });
	}

	/** Opens the previous (-1) or next (+1) address of this tab, without adding a history entry. */
	function go(step: -1 | 1) {
		const target = visited[visitedAt + step];
		if (target === undefined) return;
		visitedAt += step;
		try {
			frame?.contentWindow?.location.replace(target);
		} catch {
			// The frame has not loaded yet.
		}
	}

	function startResize(event: PointerEvent) {
		const handle = event.currentTarget as HTMLElement;
		handle.setPointerCapture(event.pointerId);
		dragging = true;
	}

	function resize(event: PointerEvent) {
		if (!dragging || !body) return;
		const box = body.getBoundingClientRect();
		const max = Math.max(STRIP_MIN, box.width / 2);
		stripWidth = Math.round(Math.min(max, Math.max(STRIP_MIN, box.right - event.clientX)));
	}

	function endResize(event: PointerEvent) {
		(event.currentTarget as HTMLElement).releasePointerCapture(event.pointerId);
		dragging = false;
	}

	const buttonStyle = $derived(
		`background:${colors.cardBg}; color:${colors.textPrimary}; border:1px solid ${colors.borderColor};`
	);
</script>

<div class="flex h-full min-h-0 w-full" bind:this={body} data-page-tab>
	<div class="flex min-w-0 flex-1 flex-col">
		<div class="flex items-center gap-1.5 border-b px-3 py-1.5" style="border-color:{colors.borderColor};">
			<button
				type="button"
				class="cursor-pointer rounded-md p-1.5 disabled:cursor-default disabled:opacity-40"
				style={buttonStyle}
				title={m.page_tab_back()}
				aria-label={m.page_tab_back()}
				disabled={visitedAt === 0}
				onclick={() => go(-1)}
			>
				<ArrowLeftIcon class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				class="cursor-pointer rounded-md p-1.5 disabled:cursor-default disabled:opacity-40"
				style={buttonStyle}
				title={m.page_tab_forward()}
				aria-label={m.page_tab_forward()}
				disabled={visitedAt >= visited.length - 1}
				onclick={() => go(1)}
			>
				<ArrowRightIcon class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				class="cursor-pointer rounded-md p-1.5"
				style={reloadHint
					? `background:${colors.accent}; color:white; border:1px solid ${colors.accent};`
					: buttonStyle}
				title={reloadHint ? m.page_tab_reload_suggested() : m.page_tab_reload()}
				aria-label={m.page_tab_reload()}
				data-reload-hint={reloadHint ? 'true' : undefined}
				onclick={reload}
			>
				<RotateCwIcon class="h-3.5 w-3.5" />
			</button>
			<span
				class="min-w-0 flex-1 truncate px-1 font-mono text-xs select-text"
				style="color:{colors.textSecondary};"
				title={address}
				aria-label={m.page_tab_address()}
				data-page-address
			>
				{address}
			</span>
			<button
				type="button"
				class="flex cursor-pointer items-center gap-1 rounded-md px-2 py-1 text-xs font-semibold disabled:cursor-default disabled:opacity-40"
				style={buttonStyle}
				disabled={!active || running || !pageLoaded || !assignmentPrompt || !onAssignIds}
				title={assignmentPrompt ? m.page_tab_assign_ids_help() : m.page_tab_assign_ids_missing_prompt()}
				onclick={assignIds}
			>
				<ListPlusIcon class="h-3.5 w-3.5" />
				{m.page_tab_assign_ids()}
			</button>
			<button
				type="button"
				class="flex cursor-pointer items-center gap-1 rounded-md px-2 py-1 text-xs font-semibold"
				style={showIds
					? `background:${colors.accentTint}; color:${colors.accent}; border:1px solid ${colors.accent};`
					: buttonStyle}
				aria-pressed={showIds}
				onclick={() => onPageChange({ showIds: !showIds })}
			>
				<TagsIcon class="h-3.5 w-3.5" />
				{showIds ? m.page_tab_hide_ids() : m.page_tab_show_ids()}
			</button>
			<button
				type="button"
				class="cursor-pointer rounded-md p-1.5"
				style={stripOpen ? `background:${colors.accentTint}; color:${colors.accent}; border:1px solid ${colors.borderColor};` : buttonStyle}
				title={m.page_tab_toggle_conversation()}
				aria-label={m.page_tab_toggle_conversation()}
				aria-pressed={stripOpen}
				onclick={() => (stripOpen = !stripOpen)}
			>
				<PanelRightIcon class="h-3.5 w-3.5" />
			</button>
		</div>
		<div class="relative min-h-0 flex-1">
			<iframe
				bind:this={frame}
				{src}
				{title}
				class="h-full w-full border-0"
				style:pointer-events={dragging ? 'none' : null}
				onload={() => { pageLoaded = true; syncAddress(); }}
			></iframe>
			<IdOverlay {frame} active={active && showIds} accent={colors.accent} {onInsert} />
		</div>
	</div>

	{#if stripOpen}
		<div
			role="separator"
			aria-orientation="vertical"
			aria-label={m.page_tab_resize_conversation()}
			class="group flex w-1 shrink-0 cursor-col-resize touch-none items-center justify-center select-none"
			style="background:{colors.borderColor};"
			onpointerdown={startResize}
			onpointermove={resize}
			onpointerup={endResize}
			onpointercancel={endResize}
		>
			<div class="h-8 w-0.5 opacity-60 group-hover:opacity-100" style="background:{colors.accent};"></div>
		</div>
		<div
			class="flex shrink-0 flex-col overflow-hidden"
			style="width:{stripWidth}px; background:{colors.cardBg};"
			data-conversation-strip
		>
			<div class="border-b px-3 py-2 text-xs font-semibold" style="border-color:{colors.borderColor}; color:{colors.textSecondary};">
				{m.page_tab_conversation()}
			</div>
			<div class="min-h-0 flex-1 overflow-y-auto p-3" style="scrollbar-width:thin;">
				{#if items.length || running}
					<HarnessDialog {items} {running} {colors} {onDecide} />
				{:else}
					<div class="text-xs" style="color:{colors.textMuted};">{m.page_tab_conversation_empty()}</div>
				{/if}
			</div>
		</div>
	{/if}
</div>
