<script lang="ts">
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu/index.js';
	import HarnessDialog from '$lib/components/shared-ui/harness-dialog.svelte';
	import type { ChatterDialogItem } from '$lib/services/chatterService';
	import type { HarnessDecision, HarnessSession } from '$lib/services/harnessFrontendService';
	import type { HarnessItem } from '$lib/components/shared-ui/harness-conversation';
	import MessageSquareIcon from '@lucide/svelte/icons/message-square';
	import HistoryIcon from '@lucide/svelte/icons/history';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import XIcon from '@lucide/svelte/icons/x';

	interface WindowRect {
		x: number;
		y: number;
		w: number;
		h: number;
	}

	interface SessionSummary {
		id: string;
		title: string;
	}

	interface Props {
		open: boolean;
		zIndex?: number;
		onFocus?: () => void;
		initialRect?: WindowRect;
		onRectChange?: (rect: WindowRect) => void;
		sessionTitle: string;
		agentLabel: string;
		isHarness: boolean;
		harnessItems: HarnessItem[];
		dialogs: ChatterDialogItem[];
		running: boolean;
		sessions: SessionSummary[];
		activeSessionId: string;
		harnessSessionList: HarnessSession[];
		onSelectSession: (id: string) => void;
		onLoadHarnessSessions: () => void;
		onOpenHarnessSession: (entry: HarnessSession) => void;
		onNewSession: () => void;
		onDecide: (requestId: string, decision: HarnessDecision) => void;
		/** Reload offers after turns that edited files (openspec send-page-and-page-actions). */
		onReloadPage?: () => void;
		onClose: () => void;
	}

	let {
		open,
		zIndex,
		onFocus,
		initialRect,
		onRectChange,
		sessionTitle,
		agentLabel,
		isHarness,
		harnessItems,
		dialogs,
		running,
		sessions,
		activeSessionId,
		harnessSessionList,
		onSelectSession,
		onLoadHarnessSessions,
		onOpenHarnessSession,
		onNewSession,
		onDecide,
		onReloadPage,
		onClose
	}: Props = $props();

	const RECT_STORAGE_KEY = 'semos_desktop_chat_window_rect';
	const MIN_W = 300;
	const MIN_H = 220;
	const TOP_BAR_H = 32;

	let rect = $state<WindowRect>({ x: 860, y: 44, w: 380, h: 520 });
	let ready = $state(false);
	let userModifiedRect = false;

	$effect(() => {
		if (
			!userModifiedRect &&
			initialRect &&
			typeof initialRect.x === 'number' &&
			typeof initialRect.y === 'number' &&
			typeof initialRect.w === 'number' &&
			typeof initialRect.h === 'number'
		) {
			rect = clampRect(initialRect);
			ready = true;
		}
	});

	const harnessColors = {
		cardBg: '#FFFFFF',
		surface2: '#F1F5F9',
		borderColor: '#E2E8F0',
		accent: '#6366F1',
		accentTint: 'rgba(99,102,241,0.10)',
		textPrimary: '#0F172A',
		textSecondary: '#475569',
		textMuted: '#94A3B8'
	};

	function clampRect(r: WindowRect): WindowRect {
		const vw = typeof window !== 'undefined' ? window.innerWidth : 1280;
		const vh = typeof window !== 'undefined' ? window.innerHeight : 800;
		const maxW = Math.max(MIN_W, vw - 24);
		const maxH = Math.max(MIN_H, vh - TOP_BAR_H - 16);
		const w = Math.round(Math.max(MIN_W, Math.min(r.w, maxW)));
		const h = Math.round(Math.max(MIN_H, Math.min(r.h, maxH)));
		const x = Math.round(Math.max(8, Math.min(r.x, vw - w - 8)));
		const y = Math.round(Math.max(TOP_BAR_H, Math.min(r.y, vh - h - 8)));
		return { x, y, w, h };
	}

	function defaultRect(): WindowRect {
		const vw = typeof window !== 'undefined' ? window.innerWidth : 1280;
		const vh = typeof window !== 'undefined' ? window.innerHeight : 800;
		const w = Math.min(390, Math.max(MIN_W, vw - 32));
		const h = Math.min(560, Math.max(MIN_H, vh - 230));
		return clampRect({ x: vw - w - 20, y: 44, w, h });
	}

	function saveRect(r: WindowRect) {
		userModifiedRect = true;
		onRectChange?.(r);
		try {
			localStorage.setItem(RECT_STORAGE_KEY, JSON.stringify(r));
		} catch {
			// Ignore unavailable storage.
		}
	}

	onMount(() => {
		if (!userModifiedRect) {
			let initial = defaultRect();
			if (
				initialRect &&
				typeof initialRect.x === 'number' &&
				typeof initialRect.y === 'number' &&
				typeof initialRect.w === 'number' &&
				typeof initialRect.h === 'number'
			) {
				initial = clampRect(initialRect);
			} else {
				try {
					const saved = JSON.parse(localStorage.getItem(RECT_STORAGE_KEY) ?? 'null');
					if (
						saved &&
						typeof saved.x === 'number' &&
						typeof saved.y === 'number' &&
						typeof saved.w === 'number' &&
						typeof saved.h === 'number'
					) {
						initial = clampRect(saved);
					}
				} catch {
					// Ignore invalid storage.
				}
			}
			rect = initial;
			ready = true;
		}

		const onResize = () => {
			rect = clampRect(rect);
		};
		window.addEventListener('resize', onResize);
		return () => window.removeEventListener('resize', onResize);
	});

	function startMove(e: PointerEvent) {
		if (e.button !== 0) return;
		if ((e.target as HTMLElement).closest('button, a, input, select, [role="menuitem"]')) return;
		const start = { ...rect };
		const sx = e.clientX;
		const sy = e.clientY;
		const move = (ev: PointerEvent) => {
			rect = clampRect({
				...start,
				x: start.x + (ev.clientX - sx),
				y: start.y + (ev.clientY - sy)
			});
		};
		const up = () => {
			window.removeEventListener('pointermove', move);
			window.removeEventListener('pointerup', up);
			window.removeEventListener('pointercancel', up);
			saveRect(rect);
		};
		window.addEventListener('pointermove', move);
		window.addEventListener('pointerup', up);
		window.addEventListener('pointercancel', up);
		e.preventDefault();
	}

	function startResize(e: PointerEvent, edge: string) {
		if (e.button !== 0) return;
		onFocus?.();
		const start = { ...rect };
		const sx = e.clientX;
		const sy = e.clientY;
		const move = (ev: PointerEvent) => {
			const dx = ev.clientX - sx;
			const dy = ev.clientY - sy;
			let { x, y, w, h } = start;
			if (edge.includes('e')) w = start.w + dx;
			if (edge.includes('s')) h = start.h + dy;
			if (edge.includes('w')) {
				const nextW = Math.max(MIN_W, start.w - dx);
				x = start.x + (start.w - nextW);
				w = nextW;
			}
			if (edge.includes('n')) {
				const nextH = Math.max(MIN_H, start.h - dy);
				y = start.y + (start.h - nextH);
				h = nextH;
			}
			rect = clampRect({ x, y, w, h });
		};
		const up = () => {
			window.removeEventListener('pointermove', move);
			window.removeEventListener('pointerup', up);
			window.removeEventListener('pointercancel', up);
			saveRect(rect);
		};
		window.addEventListener('pointermove', move);
		window.addEventListener('pointerup', up);
		window.addEventListener('pointercancel', up);
		e.preventDefault();
		e.stopPropagation();
	}

	const resizeEdges: Record<string, string> = {
		n: 'inset-x-2 top-0 h-1.5 cursor-ns-resize',
		s: 'inset-x-2 bottom-0 h-1.5 cursor-ns-resize',
		e: 'inset-y-2 right-0 w-1.5 cursor-ew-resize',
		w: 'inset-y-2 left-0 w-1.5 cursor-ew-resize',
		ne: 'right-0 top-0 h-3 w-3 cursor-nesw-resize',
		nw: 'left-0 top-0 h-3 w-3 cursor-nwse-resize',
		se: 'bottom-0 right-0 h-3 w-3 cursor-nwse-resize',
		sw: 'bottom-0 left-0 h-3 w-3 cursor-nesw-resize'
	};

	function stickToBottom(node: HTMLElement) {
		let stuck = true;
		const toEnd = () => {
			node.scrollTop = node.scrollHeight;
		};
		const onScroll = () => {
			stuck = node.scrollHeight - node.scrollTop - node.clientHeight < 40;
		};
		const observer = new MutationObserver(() => {
			if (stuck) toEnd();
		});
		observer.observe(node, { childList: true, subtree: true, characterData: true });
		node.addEventListener('scroll', onScroll);
		requestAnimationFrame(toEnd);
		return {
			destroy() {
				observer.disconnect();
				node.removeEventListener('scroll', onScroll);
			}
		};
	}
</script>

{#if open && ready}
	<section
		aria-label={m.semos_desktop_chat_history_title()}
		onpointerdown={() => onFocus?.()}
		style="left: {rect.x}px; top: {rect.y}px; width: {rect.w}px; height: {rect.h}px; z-index: {zIndex ?? 35};"
		class="fixed flex flex-col overflow-hidden rounded-2xl border border-white/55 bg-white/92 text-slate-900 shadow-[0_20px_50px_rgba(15,23,42,0.32)] backdrop-blur-2xl"
	>
		<!-- Title bar (drag handle) -->
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<header
			onpointerdown={startMove}
			class="select-none flex shrink-0 cursor-move touch-none items-center justify-between gap-2 border-b border-slate-200/80 bg-white/80 px-3 py-2"
		>
			<div class="flex min-w-0 items-center gap-2">
				<MessageSquareIcon class="h-4 w-4 shrink-0 text-indigo-600" />
				<div class="min-w-0">
					<div class="truncate text-xs font-semibold text-slate-800">
						{sessionTitle || m.semos_desktop_chat_history_title()}
					</div>
				</div>
				<span
					class="hidden shrink-0 rounded-md bg-indigo-50 px-1.5 py-0.5 text-[10px] font-medium text-indigo-600 sm:inline-block"
				>
					{agentLabel}
				</span>
			</div>

			<div class="flex shrink-0 items-center gap-1">
				<!-- Sessions dropdown -->
				<DropdownMenu.Root
					onOpenChange={(isOpen) => {
						if (isOpen && isHarness) onLoadHarnessSessions();
					}}
				>
					<DropdownMenu.Trigger
						class="cursor-pointer rounded-lg border border-slate-200 bg-white px-2 py-1 text-[11px] font-medium text-slate-700 hover:bg-slate-50"
						title={m.chatter_01_sessions()}
						aria-label={m.chatter_01_sessions()}
					>
						<HistoryIcon class="h-3.5 w-3.5" />
					</DropdownMenu.Trigger>
					<DropdownMenu.Content class="z-60 max-h-72 overflow-y-auto">
						{#if isHarness}
							{#if harnessSessionList.length === 0}
								<div class="px-2.5 py-2 text-xs text-slate-500">
									{m.semos_desktop_chat_no_sessions()}
								</div>
							{:else}
								{#each harnessSessionList as entry (entry.sessionId)}
									<DropdownMenu.Item onclick={() => onOpenHarnessSession(entry)}>
										<div class="flex max-w-64 flex-col">
											<span class="truncate text-xs font-medium">
												{entry.title || entry.firstPrompt || entry.sessionId}
											</span>
										</div>
									</DropdownMenu.Item>
								{/each}
							{/if}
						{:else if sessions.length === 0}
							<div class="px-2.5 py-2 text-xs text-slate-500">
								{m.semos_desktop_chat_no_sessions()}
							</div>
						{:else}
							{#each sessions as session (session.id)}
								<DropdownMenu.Item onclick={() => onSelectSession(session.id)}>
									<span
										class="truncate text-xs {session.id === activeSessionId
											? 'font-semibold text-indigo-600'
											: ''}"
									>
										{session.title}
									</span>
								</DropdownMenu.Item>
							{/each}
						{/if}
					</DropdownMenu.Content>
				</DropdownMenu.Root>

				<!-- New session -->
				<button
					type="button"
					onclick={onNewSession}
					title={m.chatter_01_new_session()}
					aria-label={m.chatter_01_new_session()}
					class="cursor-pointer rounded-lg border border-slate-200 bg-white p-1 text-slate-600 hover:bg-slate-50 hover:text-indigo-600"
				>
					<PlusIcon class="h-3.5 w-3.5" />
				</button>

				<!-- Close -->
				<button
					type="button"
					onclick={onClose}
					title={m.semos_desktop_dialog_close()}
					aria-label={m.semos_desktop_dialog_close()}
					class="cursor-pointer rounded-lg p-1 text-slate-500 hover:bg-slate-100 hover:text-slate-900"
				>
					<XIcon class="h-3.5 w-3.5" />
				</button>
			</div>
		</header>

		<!-- Conversation body -->
		<div
			use:stickToBottom
			class="select-text min-h-0 flex-1 overflow-y-auto px-3.5 py-3"
			style="scrollbar-width: thin;"
		>
			{#if isHarness && (harnessItems.length > 0 || running)}
				<HarnessDialog
					items={harnessItems}
					{running}
					colors={harnessColors}
					{onDecide}
					{onReloadPage}
				/>
			{:else if !isHarness && dialogs.length > 0}
				<div class="space-y-3">
					{#each dialogs as dialog (dialog.id)}
						<div class={dialog.role === 'user' ? 'flex justify-end' : 'flex justify-start'}>
							<div
								class="max-w-[85%] rounded-xl px-3 py-2 text-sm whitespace-pre-wrap"
								style="background:{dialog.role === 'user'
									? harnessColors.accent
									: harnessColors.cardBg}; color:{dialog.role === 'user'
									? 'white'
									: harnessColors.textPrimary}; border:1px solid {dialog.role === 'user'
									? harnessColors.accent
									: harnessColors.borderColor};"
							>
								{dialog.content}
							</div>
						</div>
					{/each}
				</div>
			{:else}
				<div class="flex h-full items-center justify-center text-center text-xs text-slate-400">
					{m.chatter_01_start_chatting_type_to_use()}
				</div>
			{/if}
		</div>

		<!-- 8 resize edges & corners -->
		{#each Object.entries(resizeEdges) as [edge, classes]}
			<!-- svelte-ignore a11y_no_static_element_interactions -->
			<div
				class="select-none absolute touch-none {classes}"
				title={m.semos_desktop_chat_resize_edge()}
				onpointerdown={(e) => startResize(e, edge)}
			></div>
		{/each}
	</section>
{/if}
