<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { movableDialog, type DialogRect } from '$lib/components/shared-ui/movable-dialog';
	import { theme } from '$lib/stores/theme.svelte';
	import ResearchDiaryView from '$lib/components/home3/research-diary-view.svelte';
	import { Maximize2, Minimize2, NotebookText, X } from '@lucide/svelte';

	interface Props {
		open: boolean;
		active?: boolean;
		zIndex?: number;
		anchor?: DOMRect;
		initialRect?: DialogRect;
		onRectChange?: (rect: DialogRect) => void;
		maximized?: boolean;
		onClose: () => void;
		onFocus?: () => void;
	}

	let {
		open,
		active = false,
		zIndex,
		anchor,
		initialRect,
		onRectChange,
		maximized = $bindable(false),
		onClose,
		onFocus
	}: Props = $props();

	const titleId = $props.id();
	let dialogEl = $state<HTMLDialogElement>();

	const dark = $derived(theme.isDark);

	$effect(() => {
		if (open) {
			if (dialogEl && !dialogEl.open) dialogEl.show();
		} else if (dialogEl?.open) {
			dialogEl.close();
		}
	});
</script>

{#if open}
	<dialog
		bind:this={dialogEl}
		aria-labelledby={titleId}
		onclose={onClose}
		onpointerdown={() => onFocus?.()}
		style:width={maximized ? 'min(95vw, 1520px)' : 'min(1080px, 88vw)'}
		style:height={maximized ? '88vh' : 'min(760px, 82vh)'}
		style:z-index={zIndex ?? (active ? 46 : 45)}
		class="fixed m-0 flex max-h-[92vh] min-h-90 max-w-[96vw] min-w-115 resize flex-col overflow-hidden rounded-[18px] border p-0 shadow-[0_28px_80px_rgba(0,0,0,0.48)] {dark
			? 'border-white/15 bg-[#171B26] text-slate-100'
			: 'border-black/15 bg-[#F2F4F7] text-slate-900'}"
	>
		<!-- macOS-style Desktop App Window Title Bar -->
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<header
			use:movableDialog={{ anchor, initialRect, onRectChange }}
			ondblclick={() => (maximized = !maximized)}
			class="flex h-10 shrink-0 cursor-move touch-none items-center justify-between border-b px-3.5 select-none {dark
				? 'border-white/10 bg-[#1F2333]/95 text-slate-100'
				: 'border-black/10 bg-white/92 text-slate-800'} backdrop-blur-xl"
		>
			<!-- Left: macOS Traffic Lights -->
			<div class="flex items-center gap-2">
				<button
					type="button"
					onclick={onClose}
					title={m.semos_desktop_dialog_close()}
					aria-label={m.semos_desktop_dialog_close()}
					class="group flex h-3.5 w-3.5 items-center justify-center rounded-full border border-[#e0443e] bg-[#ff5f56] text-[#4d0000] transition-opacity hover:opacity-90"
				>
					<X class="h-2.5 w-2.5 opacity-0 transition-opacity group-hover:opacity-100" />
				</button>
				<button
					type="button"
					onclick={onClose}
					title={m.semos_desktop_window_minimize()}
					aria-label={m.semos_desktop_window_minimize()}
					class="h-3.5 w-3.5 rounded-full border border-[#dea123] bg-[#ffbd2e] transition-opacity hover:opacity-90"
				></button>
				<button
					type="button"
					onclick={() => (maximized = !maximized)}
					title={maximized ? m.semos_desktop_window_restore() : m.semos_desktop_window_maximize()}
					aria-label={maximized
						? m.semos_desktop_window_restore()
						: m.semos_desktop_window_maximize()}
					class="group flex h-3.5 w-3.5 items-center justify-center rounded-full border border-[#1aab29] bg-[#27c93f] text-[#004d00] transition-opacity hover:opacity-90"
				>
					{#if maximized}
						<Minimize2 class="h-2 w-2 opacity-0 transition-opacity group-hover:opacity-100" />
					{:else}
						<Maximize2 class="h-2 w-2 opacity-0 transition-opacity group-hover:opacity-100" />
					{/if}
				</button>
			</div>

			<!-- Center: App Icon + Title -->
			<div class="flex min-w-0 items-center gap-2">
				<span
					class="flex h-5 w-5 shrink-0 items-center justify-center rounded-md bg-linear-to-br from-amber-400 to-orange-600 text-white shadow-xs"
				>
					<NotebookText class="h-3.5 w-3.5" />
				</span>
				<h2 id={titleId} class="truncate text-xs font-semibold tracking-tight">
					{m.semos_desktop_agent_docs_window_title()}
				</h2>
			</div>

			<!-- Right: Close button -->
			<div class="flex items-center gap-1">
				<button
					type="button"
					onclick={() => (maximized = !maximized)}
					title={maximized ? m.semos_desktop_window_restore() : m.semos_desktop_window_maximize()}
					aria-label={maximized
						? m.semos_desktop_window_restore()
						: m.semos_desktop_window_maximize()}
					class="rounded-md p-1 transition-colors {dark
						? 'text-slate-400 hover:bg-white/10 hover:text-white'
						: 'text-slate-500 hover:bg-black/6 hover:text-slate-900'}"
				>
					{#if maximized}
						<Minimize2 class="h-3.5 w-3.5" />
					{:else}
						<Maximize2 class="h-3.5 w-3.5" />
					{/if}
				</button>
				<button
					type="button"
					onclick={onClose}
					title={m.semos_desktop_dialog_close()}
					aria-label={m.semos_desktop_dialog_close()}
					class="rounded-md p-1 transition-colors {dark
						? 'text-slate-400 hover:bg-white/10 hover:text-white'
						: 'text-slate-500 hover:bg-black/6 hover:text-slate-900'}"
				>
					<X class="h-3.5 w-3.5" />
				</button>
			</div>
		</header>

		<!-- App Body: Agent Docs (starts with list collapsed to highlight the document view) -->
		<div class="min-h-0 flex-1 overflow-hidden select-text">
			<ResearchDiaryView darkMode={dark} initialListCollapsed={true} />
		</div>
	</dialog>
{/if}
