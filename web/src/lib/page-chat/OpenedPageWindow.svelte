<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import { theme } from '$lib/stores/theme.svelte';
	import { frameAddress } from '$lib/page-tabs/page-dom';
	import { openedPageWindows, type OpenedPageEntry } from './opened-page-windows.svelte';
	import { ExternalLink, Globe, Maximize2, Minimize2, RefreshCw, X } from '@lucide/svelte';

	interface Props {
		entry: OpenedPageEntry;
		zIndex?: number;
		active?: boolean;
		onClose: () => void;
		onFocus?: () => void;
	}

	let { entry, zIndex, active = false, onClose, onFocus }: Props = $props();

	const titleId = $props.id();
	let dialogEl = $state<HTMLDialogElement>();
	let iframeEl = $state<HTMLIFrameElement>();
	let maximized = $state(false);
	let syncTimer: ReturnType<typeof setInterval> | undefined;
	let boundDoc: Document | null = null;

	const dark = $derived(theme.isDark);
	const anchor = $derived(new DOMRect(64 + entry.offset * 28, 48 + entry.offset * 28, 0, 0));

	function handleFramePointerDown() {
		onFocus?.();
	}

	function detachFrameListener() {
		if (boundDoc) {
			boundDoc.removeEventListener('pointerdown', handleFramePointerDown, true);
			boundDoc = null;
		}
	}

	function syncFrameState() {
		if (!iframeEl || !entry.sameOrigin) return;
		try {
			const addr = frameAddress(iframeEl);
			const doc = iframeEl.contentDocument;
			const docTitle = doc?.title?.trim() || '';
			if (addr || docTitle) {
				openedPageWindows.updateMeta(entry.id, {
					currentUrl: addr ?? entry.currentUrl,
					title: docTitle || addr || entry.url
				});
			}
			if (doc && doc !== boundDoc) {
				detachFrameListener();
				boundDoc = doc;
				boundDoc.addEventListener('pointerdown', handleFramePointerDown, true);
			}
		} catch {
			// Cross-origin frame: cannot read location or document.
		}
	}

	function handleFrameLoad() {
		syncFrameState();
	}

	function reloadFrame() {
		if (!iframeEl) return;
		try {
			if (entry.sameOrigin && iframeEl.contentWindow) {
				iframeEl.contentWindow.location.reload();
				return;
			}
		} catch {
			// Fall back to resetting src for cross-origin iframes.
		}
		iframeEl.src = entry.url;
	}

	function openInNewTab() {
		window.open(entry.currentUrl || entry.url, '_blank', 'noopener,noreferrer');
	}

	function handleWindowBlur() {
		if (iframeEl && document.activeElement === iframeEl) {
			onFocus?.();
		}
	}

	$effect(() => {
		openedPageWindows.setIframe(entry.id, iframeEl ?? null);
	});

	onMount(() => {
		if (dialogEl && !dialogEl.open) dialogEl.show();
		window.addEventListener('blur', handleWindowBlur);
		if (entry.sameOrigin) {
			syncTimer = setInterval(syncFrameState, 500);
		}
	});

	onDestroy(() => {
		if (typeof window !== 'undefined') {
			window.removeEventListener('blur', handleWindowBlur);
		}
		clearInterval(syncTimer);
		detachFrameListener();
		openedPageWindows.setIframe(entry.id, null);
	});
</script>

<dialog
	bind:this={dialogEl}
	aria-labelledby={titleId}
	onclose={onClose}
	onpointerdown={() => onFocus?.()}
	data-open-page-window={entry.id}
	style:width={maximized ? 'min(96vw, 1600px)' : 'min(1200px, 90vw)'}
	style:height={maximized ? '88vh' : 'min(800px, 84vh)'}
	style:z-index={zIndex ?? (active ? 47 : 45 + entry.z)}
	class="fixed m-0 flex max-h-[92vh] min-h-90 max-w-[96vw] min-w-115 resize flex-col overflow-hidden rounded-[18px] border p-0 shadow-[0_28px_80px_rgba(0,0,0,0.48)] {dark
		? 'border-white/15 bg-[#171B26] text-slate-100'
		: 'border-black/15 bg-[#F2F4F7] text-slate-900'}"
>
	<!-- macOS-style Desktop App Window Title Bar -->
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<header
		use:movableDialog={anchor}
		ondblclick={() => (maximized = !maximized)}
		class="flex h-10 shrink-0 cursor-move touch-none items-center justify-between gap-2 border-b px-3.5 select-none {dark
			? 'border-white/10 bg-[#1F2333]/95 text-slate-100'
			: 'border-black/10 bg-white/92 text-slate-800'} backdrop-blur-xl"
	>
		<!-- Left: macOS Traffic Lights -->
		<div class="flex shrink-0 items-center gap-2">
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

		<!-- Center: Page Icon, Title & Current URL -->
		<div class="flex min-w-0 flex-1 items-center justify-center gap-2 overflow-hidden">
			<span
				class="flex h-5 w-5 shrink-0 items-center justify-center rounded-md bg-linear-to-br from-indigo-500 to-blue-600 text-white shadow-xs"
			>
				<Globe class="h-3.5 w-3.5" />
			</span>
			<h2 id={titleId} class="truncate text-xs font-semibold tracking-tight">
				{entry.title}
			</h2>
			{#if entry.currentUrl && entry.currentUrl !== entry.title}
				<span
					class="hidden max-w-96 truncate rounded-md px-2 py-0.5 font-mono text-[11px] sm:inline-block {dark
						? 'bg-white/8 text-slate-300'
						: 'bg-slate-900/6 text-slate-600'}"
					title={entry.currentUrl}
				>
					{entry.currentUrl}
				</span>
			{/if}
		</div>

		<!-- Right: Reload, Open in Tab, Maximize & Close buttons -->
		<div class="flex shrink-0 items-center gap-1">
			<button
				type="button"
				onclick={reloadFrame}
				title={m.page_chat_open_page_reload()}
				aria-label={m.page_chat_open_page_reload()}
				class="rounded-md p-1 transition-colors {dark
					? 'text-slate-400 hover:bg-white/10 hover:text-white'
					: 'text-slate-500 hover:bg-black/6 hover:text-slate-900'}"
			>
				<RefreshCw class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				onclick={openInNewTab}
				title={m.page_chat_open_page_open_tab()}
				aria-label={m.page_chat_open_page_open_tab()}
				class="rounded-md p-1 transition-colors {dark
					? 'text-slate-400 hover:bg-white/10 hover:text-white'
					: 'text-slate-500 hover:bg-black/6 hover:text-slate-900'}"
			>
				<ExternalLink class="h-3.5 w-3.5" />
			</button>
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

	<!-- Embedded Page Body -->
	<div class="min-h-0 flex-1 overflow-hidden bg-white select-text">
		<iframe
			bind:this={iframeEl}
			src={entry.url}
			title={entry.title}
			data-open-page-frame={entry.id}
			onload={handleFrameLoad}
			class="h-full w-full border-0 bg-white"
		></iframe>
	</div>
</dialog>
