<script lang="ts">
	import type { Snippet } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu/index.js';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import { modeText } from '$lib/components/shared-ui/harness-mode-text';
	import {
		clampSlashIndex,
		resolveSlashKeydown
	} from '$lib/components/shared-ui/slash-command-completion';
	import { GEMINI_AGENT } from '$lib/services/chatterService';
	import type { HarnessPermissionMode } from '$lib/services/harnessFrontendService';
	import BotIcon from '@lucide/svelte/icons/bot';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import MicIcon from '@lucide/svelte/icons/mic';
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import SendHorizontalIcon from '@lucide/svelte/icons/send-horizontal';
	import ChevronDownIcon from '@lucide/svelte/icons/chevron-down';
	import SquareIcon from '@lucide/svelte/icons/square';
	import XIcon from '@lucide/svelte/icons/x';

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

	export interface ChatComposerTheme {
		cardBg: string;
		surface2: string;
		borderColor: string;
		textPrimary: string;
		textSecondary: string;
		accent: string;
		accentTint: string;
	}

	const DEFAULT_THEME: ChatComposerTheme = {
		cardBg: '#ffffff',
		surface2: '#f8fafc',
		borderColor: '#e2e8f0',
		textPrimary: '#0f172a',
		textSecondary: '#475569',
		accent: '#6366f1',
		accentTint: 'rgba(99,102,241,0.1)'
	};

	interface Props {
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
		commandNotice?: string | null;
		/** Stretch textarea to fill the parent flex column (used by resizable floating composers). */
		fillHeight?: boolean;
		/** Portal slash/skill popups to document.body so they render above floating desktop windows. */
		portalPopups?: boolean;
		/** Optional anchor element used when portalPopups is true (defaults to this component's root). */
		popupAnchorEl?: HTMLElement;
		/** Optional dropdown content z-index class (e.g. 'z-60' on SemOS Desktop). */
		dropdownContentClass?: string;
		theme?: ChatComposerTheme;
		onSelectAgent: (agent: string) => void;
		onSelectModel: (model: string) => void;
		onSelectMode: (mode: HarnessPermissionMode) => void;
		onSelectResult: (result: string) => void;
		onSelectAttachment?: (item: string) => void;
		onNewSession: () => void;
		onSend: () => void;
		onStop: () => void;
		onDismissNotice?: () => void;
		onInsertSlashCommand: (command: string) => void;
		onUpdateSkillPicker: (el: HTMLTextAreaElement) => void;
		onSkillQueryChange: (query: string) => void;
		onSkillKeydown: (event: KeyboardEvent) => void;
		onInsertSkill: (skill: string) => void;
		onTextareaDragOver?: (event: DragEvent) => void;
		onTextareaDrop?: (event: DragEvent) => void;
		beforeTextarea?: Snippet;
		extraToolbar?: Snippet;
	}

	let {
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
		commandNotice = null,
		fillHeight = false,
		portalPopups = false,
		popupAnchorEl,
		dropdownContentClass = '',
		theme = DEFAULT_THEME,
		onSelectAgent,
		onSelectModel,
		onSelectMode,
		onSelectResult,
		onSelectAttachment,
		onNewSession,
		onSend,
		onStop,
		onDismissNotice,
		onInsertSlashCommand,
		onUpdateSkillPicker,
		onSkillQueryChange,
		onSkillKeydown,
		onInsertSkill,
		onTextareaDragOver,
		onTextareaDrop,
		beforeTextarea,
		extraToolbar
	}: Props = $props();

	let rootEl = $state<HTMLDivElement>();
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

	export function updatePopupPos() {
		const anchor = popupAnchorEl ?? rootEl;
		if (!anchor || typeof window === 'undefined') return;
		const rect = anchor.getBoundingClientRect();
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

	$effect(() => {
		if (!portalPopups) return;
		const open = visibleSlashMatches.length > 0 || skillQuery !== null;
		if (!open) return;
		updatePopupPos();
		window.addEventListener('resize', updatePopupPos);
		return () => window.removeEventListener('resize', updatePopupPos);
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
			if (!running && !sendDisabled) onSend();
		}
	}

	export function focusAt(pos: number) {
		requestAnimationFrame(() => {
			textareaEl?.focus();
			textareaEl?.setSelectionRange(pos, pos);
		});
	}

	export function getTextarea(): HTMLTextAreaElement | undefined {
		return textareaEl;
	}
</script>

<div bind:this={rootEl} class={fillHeight ? 'relative flex min-h-0 flex-1 flex-col' : 'relative'}>
	{#if commandNotice}
		<div
			class="mb-1.5 flex shrink-0 items-center gap-2 rounded-lg border border-amber-200 bg-amber-50 px-2.5 py-1 text-xs text-amber-900"
			role="status"
			data-command-notice
		>
			<span class="min-w-0 flex-1 truncate">{commandNotice}</span>
			{#if onDismissNotice}
				<button
					type="button"
					class="cursor-pointer rounded p-0.5 text-amber-700 hover:bg-amber-100"
					title={m.chatter_01_close()}
					aria-label={m.chatter_01_close()}
					onclick={onDismissNotice}
				>
					<XIcon class="h-3 w-3" />
				</button>
			{/if}
		</div>
	{/if}

	{@render beforeTextarea?.()}

	<!-- Skill picker popup -->
	{#if skillQuery !== null}
		{#if portalPopups}
			<div
				use:portalToBody
				data-no-capture
				style="left: {popupPos.left}px; bottom: {popupPos.bottom}px; background:{theme.cardBg}; border:1px solid {theme.borderColor};"
				class="fixed z-9999 max-h-64 w-80 overflow-y-auto rounded-xl p-1.5 shadow-xl"
			>
				<input
					type="search"
					value={skillQuery}
					placeholder={m.chatter_skill_search()}
					aria-label={m.chatter_skill_search()}
					class="mb-1 w-full rounded-md border px-2 py-1.5 text-xs outline-none"
					style="color:{theme.textPrimary}; background:{theme.cardBg}; border-color:{theme.borderColor};"
					oninput={(event) => onSkillQueryChange(event.currentTarget.value)}
					onkeydown={onSkillKeydown}
				/>
				{#if skillStatus === 'loading'}
					<div class="px-2 py-1.5 text-xs" style="color:{theme.textSecondary};">{m.chatter_skill_loading()}</div>
				{:else if skillStatus === 'error'}
					<div class="px-2 py-1.5 text-xs text-red-600">{m.chatter_skill_error()}</div>
				{:else if skillMatches.length === 0}
					<div class="px-2 py-1.5 text-xs" style="color:{theme.textSecondary};">{m.chatter_skill_empty()}</div>
				{:else}
					{#each skillMatches as skill, index (skill)}
						<button
							type="button"
							class="block w-full cursor-pointer rounded-md px-2 py-1.5 text-left text-xs"
							style="color:{theme.textPrimary}; background:{index === skillIndex ? 'rgba(99,102,241,0.15)' : 'transparent'};"
							onclick={() => onInsertSkill(skill)}
						>
							${skill}
						</button>
					{/each}
				{/if}
			</div>
		{:else}
			<div
				class="absolute bottom-21.5 left-4 z-20 max-h-64 w-80 overflow-y-auto rounded-xl p-1"
				style="background:{theme.cardBg}; border:1px solid {theme.borderColor}; box-shadow:0 10px 24px rgba(0,0,0,0.2);"
			>
				<input
					type="search"
					value={skillQuery}
					placeholder={m.chatter_skill_search()}
					aria-label={m.chatter_skill_search()}
					class="mb-1 w-full rounded-md border px-2 py-1.5 text-xs outline-none"
					style="color:{theme.textPrimary}; background:{theme.cardBg}; border-color:{theme.borderColor};"
					oninput={(event) => onSkillQueryChange(event.currentTarget.value)}
					onkeydown={onSkillKeydown}
				/>
				{#if skillStatus === 'loading'}
					<div class="px-2 py-1.5 text-xs" style="color:{theme.textSecondary};">{m.chatter_skill_loading()}</div>
				{:else if skillStatus === 'error'}
					<div class="px-2 py-1.5 text-xs text-red-600">{m.chatter_skill_error()}</div>
				{:else if skillMatches.length === 0}
					<div class="px-2 py-1.5 text-xs" style="color:{theme.textSecondary};">{m.chatter_skill_empty()}</div>
				{:else}
					{#each skillMatches as skill, index (skill)}
						<button
							type="button"
							class="block w-full cursor-pointer rounded-md px-2 py-1.5 text-left text-xs"
							style="color:{theme.textPrimary}; background:{index === skillIndex ? 'rgba(99,102,241,0.15)' : 'transparent'};"
							onclick={() => onInsertSkill(skill)}
						>
							${skill}
						</button>
					{/each}
				{/if}
			</div>
		{/if}
	{/if}

	<!-- Slash command popup -->
	{#if visibleSlashMatches.length > 0}
		{#if portalPopups}
			<div
				use:portalToBody
				data-no-capture
				role="listbox"
				style="left: {popupPos.left}px; bottom: {popupPos.bottom}px; background:{theme.cardBg}; border:1px solid {theme.borderColor};"
				class="fixed z-9999 max-h-64 w-80 overflow-y-auto rounded-xl p-1.5 shadow-xl"
			>
				{#each visibleSlashMatches as command, index (command)}
					<button
						type="button"
						role="option"
						aria-selected={index === activeSlashIndex}
						class="block w-full cursor-pointer rounded-md px-2 py-1.5 text-left text-xs"
						style="color:{index === activeSlashIndex ? theme.textPrimary : theme.textSecondary}; background:{index === activeSlashIndex ? 'rgba(99,102,241,0.15)' : 'transparent'};"
						onmouseenter={() => (slashIndex = index)}
						onclick={() => onInsertSlashCommand(command)}
					>
						{command}
					</button>
				{/each}
			</div>
		{:else}
			<div
				role="listbox"
				class="absolute bottom-21.5 left-4 z-50 max-h-64 w-80 overflow-y-auto rounded-xl p-1"
				style="background:{theme.cardBg}; border:1px solid {theme.borderColor}; box-shadow:0 10px 24px rgba(0,0,0,0.2);"
			>
				{#each visibleSlashMatches as command, index (command)}
					<button
						type="button"
						role="option"
						aria-selected={index === activeSlashIndex}
						class="block w-full cursor-pointer rounded-md px-2 py-1.5 text-left text-xs"
						style="color:{index === activeSlashIndex ? theme.textPrimary : theme.textSecondary}; background:{index === activeSlashIndex ? 'rgba(99,102,241,0.15)' : 'transparent'};"
						onmouseenter={() => (slashIndex = index)}
						onclick={() => onInsertSlashCommand(command)}
					>
						{command}
					</button>
				{/each}
			</div>
		{/if}
	{/if}

	<!-- Message textarea -->
	<textarea
		bind:this={textareaEl}
		bind:value={draft}
		rows={fillHeight ? undefined : 3}
		ondragover={onTextareaDragOver}
		ondrop={onTextareaDrop}
		oninput={() => textareaEl && onUpdateSkillPicker(textareaEl)}
		onclick={() => textareaEl && onUpdateSkillPicker(textareaEl)}
		onkeydown={handleTextareaKeydown}
		placeholder={m.chatter_01_ask_anything_use_for_commands()}
		class={fillHeight
			? 'min-h-0 w-full flex-1 resize-none rounded-xl px-3 py-2 text-sm outline-none'
			: 'w-full resize-none rounded-xl px-3 py-2 text-sm outline-none'}
		style="background:{theme.cardBg}; color:{theme.textPrimary}; border:1px solid {theme.borderColor};"
	></textarea>

	<!-- Bottom toolbar -->
	<div class="mt-2 flex shrink-0 flex-wrap items-center gap-1.5">
		<!-- Agent selector -->
		<DropdownMenu.Root>
			<DropdownMenu.Trigger
				class="cursor-pointer rounded-lg px-2.5 py-1.5 text-xs font-semibold"
				style="background:{theme.accentTint}; color:{theme.accent}; border:1px solid {theme.borderColor};"
				title={m.chatter_01_select_ai_assistant()}
			>
				<BotIcon class="mr-1 inline h-3.5 w-3.5" />
				{selectedAgent}
				<ChevronDownIcon class="ml-1 inline h-3.5 w-3.5" />
			</DropdownMenu.Trigger>
			<DropdownMenu.Content class={dropdownContentClass}>
				{#each agents as agent (agent)}
					<DropdownMenu.Item onclick={() => onSelectAgent(agent)}>{agent}</DropdownMenu.Item>
				{/each}
			</DropdownMenu.Content>
		</DropdownMenu.Root>

		<!-- Model selector -->
		<select
			value={selectedModel}
			onchange={(event) => onSelectModel(event.currentTarget.value)}
			class="rounded-lg px-2.5 py-1.5 text-xs outline-none"
			style="background:{theme.cardBg}; color:{theme.textPrimary}; border:1px solid {theme.borderColor};"
			title={m.chatter_01_select_model()}
		>
			{#if modelsStatus === 'loading'}
				<option value={selectedModel} disabled>{m.chatter_01_models_loading()}</option>
			{:else if modelsStatus === 'error' && selectedAgent !== GEMINI_AGENT}
				<option value={selectedModel} disabled>{m.chatter_01_models_unavailable()}</option>
			{:else if selectedAgent === GEMINI_AGENT && (modelsStatus === 'error' || !modelChoices.length)}
				<option value="" disabled>{m.chatter_01_gemini_unavailable()}</option>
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
				class="rounded-lg px-2.5 py-1.5 text-xs outline-none"
				style="background:{theme.cardBg}; color:{theme.textPrimary}; border:1px solid {theme.borderColor};"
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
				class="cursor-pointer rounded-lg px-2.5 py-1.5 text-xs font-semibold"
				style="background:{theme.cardBg}; color:{theme.textPrimary}; border:1px solid {theme.borderColor};"
				title={m.chatter_01_add_attatchments()}
			>
				<PlusIcon class="mr-1 inline h-3.5 w-3.5" />
				{m.chatter_01_attach()}
			</DropdownMenu.Trigger>
			<DropdownMenu.Content class={dropdownContentClass}>
				{#each attachments as item, idx (`${item}-${idx}`)}
					{#if item === '---'}
						<DropdownMenu.Separator />
					{:else}
						<DropdownMenu.Item onclick={onSelectAttachment ? () => onSelectAttachment(item) : undefined}>{item}</DropdownMenu.Item>
					{/if}
				{/each}
			</DropdownMenu.Content>
		</DropdownMenu.Root>

		<!-- Output format selector -->
		<select
			value={selectedResult}
			onchange={(event) => onSelectResult(event.currentTarget.value)}
			class="rounded-lg px-2.5 py-1.5 text-xs outline-none"
			style="background:{theme.cardBg}; color:{theme.textPrimary}; border:1px solid {theme.borderColor};"
			title={m.chatter_01_output_format()}
		>
			{#each resultOptions as resultOption (resultOption)}
				<option value={resultOption}>{resultOption}</option>
			{/each}
		</select>

		<!-- Prompt picker button -->
		<button
			type="button"
			class="cursor-pointer rounded-lg px-2.5 py-1.5 text-xs font-semibold"
			style="background:{theme.cardBg}; color:{theme.textPrimary}; border:1px solid {theme.borderColor};"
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
			class="cursor-pointer rounded-lg px-2.5 py-1.5 text-xs font-semibold"
			style="background:{theme.cardBg}; color:{theme.textPrimary}; border:1px solid {theme.borderColor};"
			title={m.chatter_01_voice()}
		>
			<MicIcon class="mr-1 inline h-3.5 w-3.5" />
			{m.chatter_01_dictate()}
		</button>

		<!-- Text editor button -->
		<button
			type="button"
			class="cursor-pointer rounded-lg px-2.5 py-1.5 text-xs font-semibold"
			style="background:{theme.cardBg}; color:{theme.textPrimary}; border:1px solid {theme.borderColor};"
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
			class="cursor-pointer rounded-lg px-2.5 py-1.5 text-xs font-semibold"
			style="background:{theme.accent}; color:white; border:1px solid {theme.accent};"
			onclick={onNewSession}
		>
			{m.chatter_01_new_session()}
		</button>

		{@render extraToolbar?.()}

		<!-- Send / Stop button -->
		<div class="ml-auto">
			{#if running}
				<button
					type="button"
					class="cursor-pointer rounded-lg px-3 py-1.5 text-xs font-semibold"
					style="background:{theme.cardBg}; color:{theme.textPrimary}; border:1px solid {theme.borderColor};"
					onclick={onStop}
				>
					<SquareIcon class="mr-1 inline h-3.5 w-3.5" />
					{m.chatter_01_stop()}
				</button>
			{:else}
				<button
					type="button"
					class="cursor-pointer rounded-lg px-3 py-1.5 text-xs font-semibold disabled:cursor-not-allowed disabled:opacity-50"
					style="background:{theme.accent}; color:white; border:1px solid {theme.accent};"
					disabled={sendDisabled}
					onclick={onSend}
				>
					<SendHorizontalIcon class="mr-1 inline h-3.5 w-3.5" />
					{m.chatter_01_send()}
				</button>
			{/if}
		</div>
	</div>
</div>

<!-- Movable Prompt Picker Dialog -->
{#if promptDialogOpen}
	<dialog
		bind:this={promptDialogEl}
		aria-labelledby={promptTitleId}
		onclose={() => (promptDialogOpen = false)}
		class="fixed z-50 m-0 min-h-60 w-120 max-w-[92vw] min-w-[320px] resize overflow-auto rounded-2xl p-0 shadow-2xl"
		style="background:{theme.cardBg}; color:{theme.textPrimary}; border:1px solid {theme.borderColor};"
	>
		<header
			use:movableDialog={promptDialogAnchor}
			class="flex cursor-move touch-none items-center justify-between border-b px-4 py-2.5 select-none"
			style="border-color:{theme.borderColor};"
		>
			<h2 id={promptTitleId} class="text-sm font-semibold" style="color:{theme.textPrimary};">
				{m.chatter_01_prompt_selection()}
			</h2>
			<button
				type="button"
				onclick={() => (promptDialogOpen = false)}
				aria-label={m.chatter_01_close()}
				class="cursor-pointer rounded-full p-1"
				style="color:{theme.textSecondary};"
			>
				<XIcon class="h-4 w-4" />
			</button>
		</header>
		<div class="p-4">
			<input
				type="text"
				placeholder={m.chatter_01_search_prompts()}
				bind:value={promptSearch}
				class="mb-3 w-full rounded-lg px-3 py-2 text-sm outline-none"
				style="background:{theme.surface2}; color:{theme.textPrimary}; border:1px solid {theme.borderColor};"
			/>
			<div class="max-h-72 space-y-2 overflow-y-auto pr-1">
				{#each filteredPrompts as prompt (prompt.id)}
					<button
						type="button"
						class="w-full cursor-pointer rounded-lg px-3 py-2 text-left"
						style="background:{theme.surface2}; border:1px solid {theme.borderColor};"
						onclick={() => {
							draft = prompt.content;
							promptDialogOpen = false;
							focusAt(draft.length);
						}}
					>
						<div class="text-sm font-semibold" style="color:{theme.textPrimary};">{prompt.title}</div>
						<div class="text-xs" style="color:{theme.textSecondary};">{prompt.content}</div>
					</button>
				{/each}
			</div>
			<div class="mt-3 flex justify-end">
				<button
					type="button"
					class="cursor-pointer rounded-lg px-3 py-1.5 text-xs font-semibold"
					style="background:{theme.surface2}; color:{theme.textSecondary}; border:1px solid {theme.borderColor};"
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
		class="fixed z-50 m-0 min-h-70 w-140 max-w-[94vw] min-w-85 resize overflow-auto rounded-2xl p-0 shadow-2xl"
		style="background:{theme.cardBg}; color:{theme.textPrimary}; border:1px solid {theme.borderColor};"
	>
		<header
			use:movableDialog={textEditorAnchor}
			class="flex cursor-move touch-none items-center justify-between border-b px-4 py-2.5 select-none"
			style="border-color:{theme.borderColor};"
		>
			<h2 id={textEditorTitleId} class="text-sm font-semibold" style="color:{theme.textPrimary};">
				{m.chatter_01_text_editor()}
			</h2>
			<button
				type="button"
				onclick={() => (textEditorOpen = false)}
				aria-label={m.chatter_01_close()}
				class="cursor-pointer rounded-full p-1"
				style="color:{theme.textSecondary};"
			>
				<XIcon class="h-4 w-4" />
			</button>
		</header>
		<div class="p-4">
			<textarea
				bind:value={textEditorValue}
				rows={12}
				class="w-full rounded-lg p-3 text-sm outline-none"
				style="background:{theme.surface2}; color:{theme.textPrimary}; border:1px solid {theme.borderColor};"
			></textarea>
			<div class="mt-3 flex justify-end gap-2">
				<button
					type="button"
					class="cursor-pointer rounded-lg px-3 py-1.5 text-xs font-semibold"
					style="background:{theme.surface2}; color:{theme.textSecondary}; border:1px solid {theme.borderColor};"
					onclick={() => (textEditorOpen = false)}
				>
					{m.chatter_01_cancel()}
				</button>
				<button
					type="button"
					class="cursor-pointer rounded-lg px-3 py-1.5 text-xs font-semibold"
					style="background:{theme.accent}; color:white; border:1px solid {theme.accent};"
					onclick={() => {
						draft = textEditorValue;
						textEditorOpen = false;
						focusAt(draft.length);
					}}
				>
					{m.chatter_01_apply()}
				</button>
			</div>
		</div>
	</dialog>
{/if}
