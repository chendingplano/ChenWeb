<script lang="ts">
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu/index.js';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import { modeText } from '$lib/components/shared-ui/harness-mode-text';
	import {
		clampSlashIndex,
		resolveSlashKeydown
	} from '$lib/components/shared-ui/slash-command-completion';
	import type { HarnessPermissionMode } from '$lib/services/harnessFrontendService';
	import BotIcon from '@lucide/svelte/icons/bot';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import MicIcon from '@lucide/svelte/icons/mic';
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import SendHorizontalIcon from '@lucide/svelte/icons/send-horizontal';
	import ChevronDownIcon from '@lucide/svelte/icons/chevron-down';
	import SquareIcon from '@lucide/svelte/icons/square';
	import XIcon from '@lucide/svelte/icons/x';
	import MessageSquareIcon from '@lucide/svelte/icons/message-square';

	export interface ModelChoice {
		value: string;
		label: string;
		description?: string;
		provider?: string;
	}

	export interface PromptItem {
		id: string;
		title: string;
		content: string;
		updatedAt: string;
	}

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
	let composerEl = $state<HTMLDivElement>();
	let textareaEl = $state<HTMLTextAreaElement>();
	let slashIndex = $state(0);
	let slashDismissed = $state(false);
	let popupPos = $state({ left: 0, bottom: 0 });

	const visibleSlashMatches = $derived(slashDismissed ? [] : slashMatches);
	const activeSlashIndex = $derived(clampSlashIndex(slashIndex, visibleSlashMatches.length));

	function portalToBody(node: HTMLElement) {
		document.body.appendChild(node);
		return {
			destroy() {
				node.remove();
			}
		};
	}

	function updatePopupPos() {
		if (!composerEl || typeof window === 'undefined') return;
		const rect = composerEl.getBoundingClientRect();
		popupPos = {
			left: Math.round(rect.left + 14),
			bottom: Math.round(window.innerHeight - rect.top + 8)
		};
	}

	$effect(() => {
		void draft;
		slashIndex = 0;
		slashDismissed = false;
	});

	const uid = $props.id();

	// Movable Prompt dialog
	let promptDialogOpen = $state(false);
	let promptDialogAnchor = $state<DOMRect | undefined>(undefined);
	let promptDialogEl = $state<HTMLDialogElement>();
	let promptSearch = $state('');
	const promptTitleId = `${uid}-prompt`;

	// Movable Text Editor dialog
	let textEditorOpen = $state(false);
	let textEditorAnchor = $state<DOMRect | undefined>(undefined);
	let textEditorEl = $state<HTMLDialogElement>();
	let textEditorValue = $state('');
	const textEditorTitleId = `${uid}-editor`;

	$effect(() => {
		if (promptDialogOpen) {
			if (promptDialogEl && !promptDialogEl.open) promptDialogEl.show();
		} else if (promptDialogEl?.open) {
			promptDialogEl.close();
		}
	});

	$effect(() => {
		if (textEditorOpen) {
			if (textEditorEl && !textEditorEl.open) textEditorEl.show();
		} else if (textEditorEl?.open) {
			textEditorEl.close();
		}
	});

	const filteredPrompts = $derived(
		[...prompts]
			.sort((a, b) => new Date(b.updatedAt).getTime() - new Date(a.updatedAt).getTime())
			.filter(
				(p) =>
					p.title.toLowerCase().includes(promptSearch.toLowerCase()) ||
					p.content.toLowerCase().includes(promptSearch.toLowerCase())
			)
	);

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

	function handleTextareaKeydown(event: KeyboardEvent) {
		if (skillQuery !== null) {
			onSkillKeydown(event);
			return;
		}
		const slashAction = resolveSlashKeydown(event, visibleSlashMatches, activeSlashIndex);
		if (slashAction) {
			event.preventDefault();
			if (slashAction.type === 'complete') {
				onInsertSlashCommand(slashAction.command);
			} else if (slashAction.type === 'select') {
				slashIndex = slashAction.index;
			} else if (slashAction.type === 'dismiss') {
				slashDismissed = true;
			}
			return;
		}
		if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
			event.preventDefault();
			if (!running) onSend();
		}
	}

	export function focusAt(pos: number) {
		requestAnimationFrame(() => {
			textareaEl?.focus();
			textareaEl?.setSelectionRange(pos, pos);
		});
	}

	// The offer and the attached page add rows above the message box, so they do not shrink it.
	const extraRows = $derived((offer ? 34 : 0) + (attachedPage ? 28 : 0));

	$effect(() => {
		const open = visibleSlashMatches.length > 0 || skillQuery !== null;
		if (!open) return;
		void width;
		void height;
		void extraRows;
		void alwaysShowDock;
		updatePopupPos();
		window.addEventListener('resize', updatePopupPos);
		return () => window.removeEventListener('resize', updatePopupPos);
	});
</script>

<div
	bind:this={composerEl}
	role="region"
	aria-label={m.semos_desktop_chat_composer_aria()}
	style="width: {width}px; height: {height + extraRows}px;"
	ontransitionend={updatePopupPos}
	class="fixed left-1/2 z-30 flex -translate-x-1/2 flex-col rounded-2xl border border-white/60 bg-white/94 px-3.5 py-2.5 text-slate-900 shadow-[0_18px_48px_rgba(15,23,42,0.34)] backdrop-blur-2xl transition-[bottom] duration-200 {alwaysShowDock
		? 'bottom-22'
		: 'bottom-5'}"
>
	<!-- Subtle top resize grip indicator -->
	<div
		aria-hidden="true"
		class="pointer-events-none mx-auto mb-1 h-1 w-10 shrink-0 rounded-full bg-slate-300/80"
	></div>

	{#if commandNotice}
		<div
			class="mb-1.5 flex shrink-0 items-center gap-2 rounded-lg border border-amber-200 bg-amber-50 px-2.5 py-1 text-xs text-amber-900"
			role="status"
		>
			<span class="min-w-0 flex-1 truncate">{commandNotice}</span>
			<button
				type="button"
				class="cursor-pointer rounded p-0.5 text-amber-700 hover:bg-amber-100"
				title={m.chatter_01_close()}
				aria-label={m.chatter_01_close()}
				onclick={onDismissNotice}
			>
				<XIcon class="h-3 w-3" />
			</button>
		</div>
	{/if}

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

	<!-- Skill picker popup (portaled to body so it stays above desktop windows/dialogs) -->
	{#if skillQuery !== null}
		<div
			use:portalToBody
			data-no-capture
			style="left: {popupPos.left}px; bottom: {popupPos.bottom}px;"
			class="fixed z-9999 max-h-64 w-80 overflow-y-auto rounded-xl border border-slate-200 bg-white p-1.5 shadow-xl"
		>
			<input
				type="search"
				value={skillQuery}
				placeholder={m.chatter_skill_search()}
				aria-label={m.chatter_skill_search()}
				class="mb-1 w-full rounded-md border border-slate-200 bg-white px-2 py-1.5 text-xs text-slate-900 outline-none focus:border-indigo-400"
				oninput={(event) => onSkillQueryChange(event.currentTarget.value)}
				onkeydown={onSkillKeydown}
			/>
			{#if skillStatus === 'loading'}
				<div class="px-2 py-1.5 text-xs text-slate-500">{m.chatter_skill_loading()}</div>
			{:else if skillStatus === 'error'}
				<div class="px-2 py-1.5 text-xs text-red-600">{m.chatter_skill_error()}</div>
			{:else if skillMatches.length === 0}
				<div class="px-2 py-1.5 text-xs text-slate-500">{m.chatter_skill_empty()}</div>
			{:else}
				{#each skillMatches as skill, index (skill)}
					<button
						type="button"
						class="block w-full cursor-pointer rounded-md px-2 py-1.5 text-left text-xs text-slate-800 {index ===
						skillIndex
							? 'bg-indigo-500/15'
							: 'hover:bg-slate-100'}"
						onclick={() => onInsertSkill(skill)}
					>
						${skill}
					</button>
				{/each}
			{/if}
		</div>
	{/if}

	<!-- Slash command popup (portaled to body so it stays above desktop windows/dialogs) -->
	{#if visibleSlashMatches.length > 0}
		<div
			use:portalToBody
			data-no-capture
			role="listbox"
			style="left: {popupPos.left}px; bottom: {popupPos.bottom}px;"
			class="fixed z-9999 max-h-64 w-80 overflow-y-auto rounded-xl border border-slate-200 bg-white p-1.5 shadow-xl"
		>
			{#each visibleSlashMatches as command, index (command)}
				<button
					type="button"
					role="option"
					aria-selected={index === activeSlashIndex}
					class="block w-full cursor-pointer rounded-md px-2 py-1.5 text-left text-xs text-slate-800 {index ===
					activeSlashIndex
						? 'bg-indigo-500/15 font-medium text-indigo-950'
						: 'hover:bg-slate-100'}"
					onmouseenter={() => (slashIndex = index)}
					onclick={() => onInsertSlashCommand(command)}
				>
					{command}
				</button>
			{/each}
		</div>
	{/if}

	<!-- Message textarea -->
	<textarea
		bind:this={textareaEl}
		bind:value={draft}
		oninput={() => textareaEl && onUpdateSkillPicker(textareaEl)}
		onclick={() => textareaEl && onUpdateSkillPicker(textareaEl)}
		onkeydown={handleTextareaKeydown}
		placeholder={m.chatter_01_ask_anything_use_for_commands()}
		class="min-h-0 w-full flex-1 resize-none rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm text-slate-900 outline-none placeholder:text-slate-400 focus:border-indigo-400"
	></textarea>

	<!-- Bottom toolbar -->
	<div class="mt-2 flex shrink-0 flex-wrap items-center gap-1.5">
		<!-- Agent selector -->
		<DropdownMenu.Root>
			<DropdownMenu.Trigger
				class="cursor-pointer rounded-lg border border-slate-200 bg-indigo-500/10 px-2.5 py-1 text-xs font-semibold text-indigo-600 hover:bg-indigo-500/15"
				title={m.chatter_01_select_ai_assistant()}
			>
				<BotIcon class="mr-1 inline h-3.5 w-3.5" />
				{selectedAgent}
				<ChevronDownIcon class="ml-1 inline h-3.5 w-3.5" />
			</DropdownMenu.Trigger>
			<DropdownMenu.Content class="z-60">
				{#each agents as agent (agent)}
					<DropdownMenu.Item onclick={() => onSelectAgent(agent)}>{agent}</DropdownMenu.Item>
				{/each}
			</DropdownMenu.Content>
		</DropdownMenu.Root>

		<!-- Model selector -->
		<select
			value={selectedModel}
			onchange={(event) => onSelectModel(event.currentTarget.value)}
			class="rounded-lg border border-slate-200 bg-white px-2.5 py-1 text-xs text-slate-800 outline-none focus:border-indigo-400"
			title={m.chatter_01_select_model()}
		>
			{#if modelsStatus === 'loading'}
				<option value={selectedModel} disabled>{m.chatter_01_models_loading()}</option>
			{:else if modelsStatus === 'error'}
				<option value={selectedModel} disabled>{m.chatter_01_models_unavailable()}</option>
			{:else}
				{#each modelChoices as choice (choice.value)}
					<option value={choice.value} title={choice.description}>
						{choice.provider ? `${choice.label} · ${choice.provider}` : choice.label}
					</option>
				{/each}
			{/if}
		</select>

		<!-- Harness permission mode selector -->
		{#if modeChoices.length > 0}
			<select
				value={selectedMode}
				onchange={(event) => onSelectMode(event.currentTarget.value as HarnessPermissionMode)}
				class="rounded-lg border border-slate-200 bg-white px-2.5 py-1 text-xs text-slate-800 outline-none focus:border-indigo-400"
				title={m.wpi_chat_mode()}
				aria-label={m.wpi_chat_mode()}
			>
				{#each modeChoices as choice (choice)}
					<option value={choice} title={modeText(choice).description}>
						{modeText(choice).label}
					</option>
				{/each}
			</select>
		{/if}

		<!-- Attach menu -->
		<DropdownMenu.Root>
			<DropdownMenu.Trigger
				class="cursor-pointer rounded-lg border border-slate-200 bg-white px-2.5 py-1 text-xs font-semibold text-slate-800 hover:bg-slate-50"
				title={m.chatter_01_add_attatchments()}
			>
				<PlusIcon class="mr-1 inline h-3.5 w-3.5" />
				{m.chatter_01_attach()}
			</DropdownMenu.Trigger>
			<DropdownMenu.Content class="z-60">
				{#each attachments as item, idx (`${item}-${idx}`)}
					{#if item === '---'}
						<DropdownMenu.Separator />
					{:else}
						<DropdownMenu.Item>{item}</DropdownMenu.Item>
					{/if}
				{/each}
			</DropdownMenu.Content>
		</DropdownMenu.Root>

		<!-- Output format selector -->
		<select
			value={selectedResult}
			onchange={(event) => onSelectResult(event.currentTarget.value)}
			class="rounded-lg border border-slate-200 bg-white px-2.5 py-1 text-xs text-slate-800 outline-none focus:border-indigo-400"
			title={m.chatter_01_output_format()}
		>
			{#each resultOptions as resultOption (resultOption)}
				<option value={resultOption}>{resultOption}</option>
			{/each}
		</select>

		<!-- Prompt picker button -->
		<button
			type="button"
			class="cursor-pointer rounded-lg border border-slate-200 bg-white px-2.5 py-1 text-xs font-semibold text-slate-800 hover:bg-slate-50"
			onclick={(e) => {
				promptDialogAnchor = e.currentTarget.getBoundingClientRect();
				promptDialogOpen = true;
			}}
			title={m.chatter_01_select_prompts()}
		>
			{m.chatter_01_prompt()}
		</button>

		<!-- Dictate button -->
		<button
			type="button"
			class="cursor-pointer rounded-lg border border-slate-200 bg-white px-2.5 py-1 text-xs font-semibold text-slate-800 hover:bg-slate-50"
			title={m.chatter_01_voice()}
		>
			<MicIcon class="mr-1 inline h-3.5 w-3.5" />
			{m.chatter_01_dictate()}
		</button>

		<!-- Text editor button -->
		<button
			type="button"
			class="cursor-pointer rounded-lg border border-slate-200 bg-white px-2.5 py-1 text-xs font-semibold text-slate-800 hover:bg-slate-50"
			onclick={(e) => {
				textEditorAnchor = e.currentTarget.getBoundingClientRect();
				textEditorValue = draft;
				textEditorOpen = true;
			}}
			title={m.chatter_01_use_text_editor()}
		>
			<FileTextIcon class="mr-1 inline h-3.5 w-3.5" />
			{m.chatter_01_text()}
		</button>

		<!-- New Session button -->
		<button
			type="button"
			class="cursor-pointer rounded-lg border border-indigo-500 bg-indigo-500 px-2.5 py-1 text-xs font-semibold text-white hover:bg-indigo-600"
			onclick={onNewSession}
		>
			{m.chatter_01_new_session()}
		</button>

		<!-- Toggle Chat History Mini-Window -->
		<button
			type="button"
			onclick={onToggleHistory}
			title={m.semos_desktop_chat_history_toggle()}
			aria-label={m.semos_desktop_chat_history_toggle()}
			aria-pressed={historyOpen}
			class="cursor-pointer rounded-lg border px-2 py-1 text-xs font-semibold transition-colors {historyOpen
				? 'border-indigo-300 bg-indigo-50 text-indigo-600'
				: 'border-slate-200 bg-white text-slate-700 hover:bg-slate-50'}"
		>
			<MessageSquareIcon class="inline h-3.5 w-3.5" />
		</button>

		<!-- Send / Stop button -->
		<div class="ml-auto">
			{#if running}
				<button
					type="button"
					class="cursor-pointer rounded-lg border border-slate-200 bg-white px-3 py-1 text-xs font-semibold text-slate-800 hover:bg-slate-50"
					onclick={onStop}
				>
					<SquareIcon class="mr-1 inline h-3.5 w-3.5" />
					{m.chatter_01_stop()}
				</button>
			{:else}
				<button
					type="button"
					class="cursor-pointer rounded-lg border border-indigo-500 bg-indigo-500 px-3 py-1 text-xs font-semibold text-white hover:bg-indigo-600"
					onclick={onSend}
				>
					<SendHorizontalIcon class="mr-1 inline h-3.5 w-3.5" />
					{m.chatter_01_send()}
				</button>
			{/if}
		</div>
	</div>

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

<!-- Movable Prompt Picker Dialog -->
{#if promptDialogOpen}
	<dialog
		bind:this={promptDialogEl}
		aria-labelledby={promptTitleId}
		onclose={() => (promptDialogOpen = false)}
		class="fixed z-50 m-0 min-h-60 w-120 max-w-[92vw] min-w-[320px] resize overflow-auto rounded-2xl border border-slate-200 bg-white p-0 text-slate-900 shadow-2xl"
	>
		<header
			use:movableDialog={promptDialogAnchor}
			class="flex cursor-move touch-none items-center justify-between border-b border-slate-200 px-4 py-2.5 select-none"
		>
			<h2 id={promptTitleId} class="text-sm font-semibold text-slate-800">
				{m.chatter_01_prompt_selection()}
			</h2>
			<button
				type="button"
				onclick={() => (promptDialogOpen = false)}
				aria-label={m.chatter_01_close()}
				class="cursor-pointer rounded-full p-1 text-slate-500 hover:bg-slate-100 hover:text-slate-900"
			>
				<XIcon class="h-4 w-4" />
			</button>
		</header>
		<div class="p-4">
			<input
				type="text"
				placeholder={m.chatter_01_search_prompts()}
				bind:value={promptSearch}
				class="mb-3 w-full rounded-lg border border-slate-200 bg-slate-50 px-3 py-2 text-sm text-slate-900 outline-none focus:border-indigo-400"
			/>
			<div class="max-h-72 space-y-2 overflow-y-auto pr-1">
				{#each filteredPrompts as prompt (prompt.id)}
					<button
						type="button"
						class="w-full cursor-pointer rounded-lg border border-slate-200 bg-slate-50 px-3 py-2 text-left hover:bg-indigo-50/60"
						onclick={() => {
							draft = prompt.content;
							promptDialogOpen = false;
						}}
					>
						<div class="text-sm font-semibold text-slate-800">{prompt.title}</div>
						<div class="text-xs text-slate-500">{prompt.content}</div>
					</button>
				{/each}
			</div>
			<div class="mt-3 flex justify-end">
				<button
					type="button"
					class="cursor-pointer rounded-lg border border-slate-200 bg-slate-100 px-3 py-1.5 text-xs font-semibold text-slate-700 hover:bg-slate-200"
					onclick={() => (promptDialogOpen = false)}
				>
					{m.chatter_01_close()}
				</button>
			</div>
		</div>
	</dialog>
{/if}

<!-- Movable Text Editor Dialog -->
{#if textEditorOpen}
	<dialog
		bind:this={textEditorEl}
		aria-labelledby={textEditorTitleId}
		onclose={() => (textEditorOpen = false)}
		class="fixed z-50 m-0 min-h-70 w-140 max-w-[94vw] min-w-85 resize overflow-auto rounded-2xl border border-slate-200 bg-white p-0 text-slate-900 shadow-2xl"
	>
		<header
			use:movableDialog={textEditorAnchor}
			class="flex cursor-move touch-none items-center justify-between border-b border-slate-200 px-4 py-2.5 select-none"
		>
			<h2 id={textEditorTitleId} class="text-sm font-semibold text-slate-800">
				{m.chatter_01_text_editor()}
			</h2>
			<button
				type="button"
				onclick={() => (textEditorOpen = false)}
				aria-label={m.chatter_01_close()}
				class="cursor-pointer rounded-full p-1 text-slate-500 hover:bg-slate-100 hover:text-slate-900"
			>
				<XIcon class="h-4 w-4" />
			</button>
		</header>
		<div class="p-4">
			<textarea
				bind:value={textEditorValue}
				rows={12}
				class="w-full rounded-lg border border-slate-200 bg-slate-50 p-3 text-sm text-slate-900 outline-none focus:border-indigo-400"
			></textarea>
			<div class="mt-3 flex justify-end gap-2">
				<button
					type="button"
					class="cursor-pointer rounded-lg border border-slate-200 bg-slate-100 px-3 py-1.5 text-xs font-semibold text-slate-700 hover:bg-slate-200"
					onclick={() => (textEditorOpen = false)}
				>
					{m.chatter_01_cancel()}
				</button>
				<button
					type="button"
					class="cursor-pointer rounded-lg border border-indigo-500 bg-indigo-500 px-3 py-1.5 text-xs font-semibold text-white hover:bg-indigo-600"
					onclick={() => {
						draft = textEditorValue;
						textEditorOpen = false;
					}}
				>
					{m.chatter_01_apply()}
				</button>
			</div>
		</div>
	</dialog>
{/if}
