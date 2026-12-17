<script lang="ts">
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import ChatComposer, {
		type ModelChoice,
		type PromptItem
	} from '$lib/components/shared-ui/ChatComposer.svelte';
	import type { HarnessPermissionMode } from '$lib/services/harnessFrontendService';
	import XIcon from '@lucide/svelte/icons/x';
	import MessageSquareIcon from '@lucide/svelte/icons/message-square';

	export type { ModelChoice, PromptItem };

	interface Props {
		alwaysShowDock: boolean;
		initialSize?: { width: number; height: number };
		onSizeChange?: (size: { width: number; height: number }) => void;
		draft: string;
		agents: string[];
		selectedAgent: string;
		modelChoices: ModelChoice[];
		selectedModel: string;
		modelsStatus: 'ready' | 'loading' | 'error';
		modeChoices: HarnessPermissionMode[];
		selectedMode: HarnessPermissionMode;
		attachments: string[];
		resultOptions: string[];
		selectedResult: string;
		prompts: PromptItem[];
		slashMatches: string[];
		skillQuery: string | null;
		skillStatus: 'idle' | 'loading' | 'ready' | 'error';
		skillMatches: string[];
		skillIndex: number;
		running: boolean;
		sendDisabled?: boolean;
		historyOpen: boolean;
		commandNotice: string | null;
		onSelectAgent: (agent: string) => void;
		onSelectModel: (model: string) => void;
		onSelectMode: (mode: HarnessPermissionMode) => void;
		onSelectResult: (result: string) => void;
		onNewSession: () => void;
		onSend: () => void;
		onStop: () => void;
		onToggleHistory: () => void;
		onDismissNotice: () => void;
		onInsertSlashCommand: (command: string) => void;
		onUpdateSkillPicker: (el: HTMLTextAreaElement) => void;
		onSkillQueryChange: (query: string) => void;
		onSkillKeydown: (event: KeyboardEvent) => void;
		onInsertSkill: (skill: string) => void;
		/** The page /send-page attached to the next message (openspec send-page-and-page-actions). */
		attachedPage?: { label: string } | null;
		onRemoveAttachedPage?: () => void;
		/** An offer shown above the input, such as continuing the last conversation in a new tab. */
		offer?: { text: string; accept: string; onAccept: () => void; onDismiss: () => void } | null;
	}

	let {
		alwaysShowDock,
		initialSize,
		onSizeChange,
		draft = $bindable(''),
		agents,
		selectedAgent,
		modelChoices,
		selectedModel,
		modelsStatus,
		modeChoices,
		selectedMode,
		attachments,
		resultOptions,
		selectedResult,
		prompts,
		slashMatches,
		skillQuery,
		skillStatus,
		skillMatches,
		skillIndex,
		running,
		sendDisabled = false,
		historyOpen,
		commandNotice,
		onSelectAgent,
		onSelectModel,
		onSelectMode,
		onSelectResult,
		onNewSession,
		onSend,
		onStop,
		onToggleHistory,
		onDismissNotice,
		onInsertSlashCommand,
		onUpdateSkillPicker,
		onSkillQueryChange,
		onSkillKeydown,
		onInsertSkill,
		attachedPage = null,
		onRemoveAttachedPage,
		offer = null
	}: Props = $props();

	const SIZE_STORAGE_KEY = 'semos_desktop_composer_size';
	const MIN_W = 420;
	const MIN_H = 112;

	let width = $state(780);
	let height = $state(136);
	let userModifiedSize = false;
	let shellEl = $state<HTMLDivElement>();
	let innerComposer = $state<ChatComposer>();

	$effect(() => {
		if (
			!userModifiedSize &&
			initialSize &&
			typeof initialSize.width === 'number' &&
			typeof initialSize.height === 'number'
		) {
			const clamped = clampSize(initialSize.width, initialSize.height);
			width = clamped.width;
			height = clamped.height;
		}
	});

	function clampSize(w: number, h: number): { width: number; height: number } {
		const vw = typeof window !== 'undefined' ? window.innerWidth : 1280;
		const vh = typeof window !== 'undefined' ? window.innerHeight : 800;
		const maxW = Math.max(320, vw - 32);
		const minW = Math.min(MIN_W, maxW);
		const maxH = Math.max(MIN_H, Math.min(480, vh - 140));
		return {
			width: Math.round(Math.max(minW, Math.min(w, maxW))),
			height: Math.round(Math.max(MIN_H, Math.min(h, maxH)))
		};
	}

	function saveSize(w: number, h: number) {
		userModifiedSize = true;
		onSizeChange?.({ width: w, height: h });
		try {
			localStorage.setItem(SIZE_STORAGE_KEY, JSON.stringify({ width: w, height: h }));
		} catch {
			// Ignore unavailable storage.
		}
	}

	onMount(() => {
		if (!userModifiedSize) {
			let next = clampSize(Math.min(820, window.innerWidth - 48), 136);
			if (
				initialSize &&
				typeof initialSize.width === 'number' &&
				typeof initialSize.height === 'number'
			) {
				next = clampSize(initialSize.width, initialSize.height);
			} else {
				try {
					const saved = JSON.parse(localStorage.getItem(SIZE_STORAGE_KEY) ?? 'null');
					if (saved && typeof saved.width === 'number' && typeof saved.height === 'number') {
						next = clampSize(saved.width, saved.height);
					}
				} catch {
					// Ignore invalid storage.
				}
			}
			width = next.width;
			height = next.height;
		}

		const onResize = () => {
			const clamped = clampSize(width, height);
			width = clamped.width;
			height = clamped.height;
		};
		window.addEventListener('resize', onResize);
		return () => window.removeEventListener('resize', onResize);
	});

	function startEdgeResize(e: PointerEvent, edge: string) {
		if (e.button !== 0) return;
		const startW = width;
		const startH = height;
		const sx = e.clientX;
		const sy = e.clientY;
		const move = (ev: PointerEvent) => {
			const dx = ev.clientX - sx;
			const dy = ev.clientY - sy;
			let nextW = startW;
			let nextH = startH;
			// Composer is horizontally centered, so 2*dx keeps the dragged edge under the cursor.
			if (edge.includes('e')) nextW = startW + 2 * dx;
			if (edge.includes('w')) nextW = startW - 2 * dx;
			if (edge.includes('n')) nextH = startH - dy;
			if (edge.includes('s')) nextH = startH + dy;
			const clamped = clampSize(nextW, nextH);
			width = clamped.width;
			height = clamped.height;
		};
		const up = () => {
			window.removeEventListener('pointermove', move);
			window.removeEventListener('pointerup', up);
			window.removeEventListener('pointercancel', up);
			saveSize(width, height);
		};
		window.addEventListener('pointermove', move);
		window.addEventListener('pointerup', up);
		window.addEventListener('pointercancel', up);
		e.preventDefault();
		e.stopPropagation();
	}

	const resizeEdges: Record<string, string> = {
		n: 'inset-x-3 top-0 h-2 cursor-ns-resize',
		s: 'inset-x-3 bottom-0 h-2 cursor-ns-resize',
		e: 'inset-y-3 right-0 w-2 cursor-ew-resize',
		w: 'inset-y-3 left-0 w-2 cursor-ew-resize',
		ne: 'right-0 top-0 h-3.5 w-3.5 cursor-nesw-resize',
		nw: 'left-0 top-0 h-3.5 w-3.5 cursor-nwse-resize',
		se: 'bottom-0 right-0 h-3.5 w-3.5 cursor-nwse-resize',
		sw: 'bottom-0 left-0 h-3.5 w-3.5 cursor-nesw-resize'
	};

	export function focusAt(pos: number) {
		innerComposer?.focusAt(pos);
	}

	// The offer and the attached page add rows above the message box, so they do not shrink it.
	const extraRows = $derived((offer ? 34 : 0) + (attachedPage ? 28 : 0));

	$effect(() => {
		void width;
		void height;
		void extraRows;
		void alwaysShowDock;
		innerComposer?.updatePopupPos();
	});
</script>

<div
	bind:this={shellEl}
	role="region"
	aria-label={m.semos_desktop_chat_composer_aria()}
	style="width: {width}px; height: {height + extraRows}px;"
	ontransitionend={() => innerComposer?.updatePopupPos()}
	class="fixed left-1/2 z-30 flex -translate-x-1/2 flex-col rounded-2xl border border-white/60 bg-white/94 px-3.5 py-2.5 text-slate-900 shadow-[0_18px_48px_rgba(15,23,42,0.34)] backdrop-blur-2xl transition-[bottom] duration-200 {alwaysShowDock
		? 'bottom-22'
		: 'bottom-5'}"
>
	<!-- Subtle top resize grip indicator -->
	<div
		aria-hidden="true"
		class="pointer-events-none mx-auto mb-1 h-1 w-10 shrink-0 rounded-full bg-slate-300/80"
	></div>

	<ChatComposer
		bind:this={innerComposer}
		bind:draft
		{agents}
		{selectedAgent}
		{modelChoices}
		{selectedModel}
		{modelsStatus}
		{modeChoices}
		{selectedMode}
		{attachments}
		{resultOptions}
		{selectedResult}
		{prompts}
		{slashMatches}
		{skillQuery}
		{skillStatus}
		{skillMatches}
		{skillIndex}
		{running}
		{sendDisabled}
		{commandNotice}
		fillHeight
		portalPopups
		popupAnchorEl={shellEl}
		dropdownContentClass="z-60"
		{onSelectAgent}
		{onSelectModel}
		{onSelectMode}
		{onSelectResult}
		{onNewSession}
		{onSend}
		{onStop}
		{onDismissNotice}
		{onInsertSlashCommand}
		{onUpdateSkillPicker}
		{onSkillQueryChange}
		{onSkillKeydown}
		{onInsertSkill}
	>
		{#snippet beforeTextarea()}
			{#if offer}
				<div
					class="mb-1.5 flex shrink-0 items-center gap-2 rounded-lg border border-indigo-200 bg-indigo-50 px-2.5 py-1 text-xs text-indigo-900"
					role="status"
					data-chat-offer
				>
					<span class="min-w-0 flex-1 truncate">{offer.text}</span>
					<button
						type="button"
						class="cursor-pointer rounded bg-indigo-600 px-2 py-0.5 font-semibold text-white hover:bg-indigo-700"
						onclick={offer.onAccept}
					>
						{offer.accept}
					</button>
					<button
						type="button"
						class="cursor-pointer rounded p-0.5 text-indigo-700 hover:bg-indigo-100"
						title={m.chatter_01_close()}
						aria-label={m.chatter_01_close()}
						onclick={offer.onDismiss}
					>
						<XIcon class="h-3 w-3" />
					</button>
				</div>
			{/if}

			{#if attachedPage}
				<div class="mb-1.5 flex shrink-0" data-attached-page>
					<span
						class="inline-flex max-w-full items-center gap-1.5 rounded-full border border-indigo-200 bg-indigo-50 px-2.5 py-0.5 text-xs text-indigo-900"
					>
						<span class="min-w-0 truncate">{attachedPage.label}</span>
						<button
							type="button"
							class="cursor-pointer rounded-full p-0.5 text-indigo-700 hover:bg-indigo-100"
							title={m.page_chat_remove_page()}
							aria-label={m.page_chat_remove_page()}
							onclick={onRemoveAttachedPage}
						>
							<XIcon class="h-3 w-3" />
						</button>
					</span>
				</div>
			{/if}
		{/snippet}

		{#snippet extraToolbar()}
			<!-- Toggle Chat History Mini-Window -->
			<button
				type="button"
				onclick={onToggleHistory}
				title={m.semos_desktop_chat_history_toggle()}
				aria-label={m.semos_desktop_chat_history_toggle()}
				aria-pressed={historyOpen}
				class="cursor-pointer rounded-lg border px-2 py-1.5 text-xs font-semibold transition-colors {historyOpen
					? 'border-indigo-300 bg-indigo-50 text-indigo-600'
					: 'border-slate-200 bg-white text-slate-700 hover:bg-slate-50'}"
			>
				<MessageSquareIcon class="inline h-3.5 w-3.5" />
			</button>
		{/snippet}
	</ChatComposer>

	<!-- 8 resize edges & corners -->
	{#each Object.entries(resizeEdges) as [edge, classes]}
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<div
			class="absolute touch-none select-none {classes}"
			title={m.semos_desktop_chat_resize_edge()}
			onpointerdown={(e) => startEdgeResize(e, edge)}
		></div>
	{/each}
</div>
