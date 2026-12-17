<!--
	One agent doc as the Agent Docs page shows it: title, document ID, type, action,
	status, ID, author, dates, summary, topics, keywords and content. The Agent Docs
	page and the agent doc window (openspec send-page-and-page-actions) both use it;
	each brings its own header buttons (actions).
-->
<script module lang="ts">
	import type { SelectedTopic } from '$lib/components/shared-ui/topic-picker/topic-picker';

	export type AgentDoc = {
		id: number;
		user_name?: string;
		title: string;
		summary: string;
		keywords: string[];
		topics?: SelectedTopic[];
		content: string;
		diary_type: string;
		action: string;
		status?: string;
		document_id: string;
		created_at: string;
		updated_at: string;
	};

	export type AgentDocColors = {
		cardBg: string;
		surface2: string;
		borderColor: string;
		accent: string;
		accentTint: string;
		textPrimary: string;
		textSecondary: string;
		textMuted: string;
	};
</script>

<script lang="ts">
	import type { Snippet } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import TagIcon from '@lucide/svelte/icons/tag';
	import UserIcon from '@lucide/svelte/icons/user';
	import HashIcon from '@lucide/svelte/icons/hash';
	import CalendarIcon from '@lucide/svelte/icons/calendar';
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import FlagIcon from '@lucide/svelte/icons/flag';
	import RichTextEditor from '$lib/components/shared-ui/rich-text-editor/RichTextEditor.svelte';
	import MarkdownViewer from '$lib/components/shared-ui/markdown-viewer/markdown-viewer.svelte';

	let {
		doc,
		colors,
		typeLabel,
		actionLabel,
		statusLabel,
		formatDate,
		isMarkdown,
		markdownSource,
		darkMode,
		contentZoom = 100,
		actions,
		contentEl = $bindable(null),
		onContentClick
	}: {
		doc: AgentDoc;
		colors: AgentDocColors;
		typeLabel: string;
		actionLabel: string;
		statusLabel: string;
		formatDate: (iso: string) => string;
		/** Whether the content is Markdown; otherwise it is rich text (HTML). */
		isMarkdown: boolean;
		/** The Markdown to show, with agent doc references made into links. */
		markdownSource: string;
		darkMode: boolean;
		contentZoom?: number;
		actions?: Snippet;
		contentEl?: HTMLElement | null;
		onContentClick?: (event: MouseEvent) => void;
	} = $props();

	let { cardBg, surface2, borderColor, accent, accentTint, textPrimary, textSecondary, textMuted } = $derived(colors);
</script>

	<article class="flex flex-col gap-5">
		<header
			class="flex flex-wrap items-start justify-between gap-4 border-b pb-4"
			style="border-color:{borderColor};"
		>
			<div class="min-w-0 flex-1">
				<h2 class="text-xl font-bold" style="color:{textPrimary};">
					{doc.title}
				</h2>
				<div
					class="mt-2 flex flex-col items-start gap-1 text-xs"
					style="color:{textMuted};"
				>
					{#if doc.document_id}
						<span class="inline-flex items-center gap-1.5">
							<FileTextIcon class="h-3.5 w-3.5" />
							{m.research_diary_field_document_id()}:
							<strong class="font-mono" style="color:{textPrimary};">
								{doc.document_id}
							</strong>
						</span>
					{/if}
					<div class="flex flex-wrap items-center gap-2">
						<span
							class="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium"
							style="background:{accentTint}; color:{accent};"
						>
							{m.research_diary_field_type()}: {typeLabel}
						</span>
						<span
							class="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium"
							style="background:{surface2}; color:{textSecondary};"
						>
							<FlagIcon class="h-3 w-3" />
							{m.research_diary_field_action()}: {actionLabel}
						</span>
						{#if doc.status}
							<span
								class="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium"
								style="background:{accentTint}; color:{accent};"
							>
								{m.research_diary_field_status()}: {statusLabel}
							</span>
						{/if}
					</div>
					<span class="inline-flex items-center gap-1.5">
						<HashIcon class="h-3.5 w-3.5" />
						{m.research_diary_id()}: {doc.id}
					</span>
					<span class="inline-flex items-center gap-1.5">
						<UserIcon class="h-3.5 w-3.5" />
						{m.research_diary_author()}:
						<strong style="color:{textSecondary};">{doc.user_name || '—'}</strong>
					</span>
					<span class="inline-flex items-center gap-1.5">
						<CalendarIcon class="h-3.5 w-3.5" />
						{m.research_diary_created()}: {formatDate(doc.created_at)}
					</span>
					{#if formatDate(doc.updated_at) !== formatDate(doc.created_at)}
						<span class="inline-flex items-center gap-1.5">
							<CalendarIcon class="h-3.5 w-3.5" />
							{m.research_diary_updated()}: {formatDate(doc.updated_at)}
						</span>
					{/if}
				</div>
			</div>
			<div class="flex shrink-0 flex-wrap items-center gap-2">
				{@render actions?.()}
			</div>
		</header>

		{#if doc.summary}
			<div
				class="rounded-lg border p-3.5"
				style="background:{cardBg}; border-color:{borderColor};"
			>
				<div
					class="mb-1 text-[11px] font-semibold tracking-wider uppercase"
					style="color:{textMuted};"
				>
					{m.research_diary_field_summary()}
				</div>
				<p class="text-sm leading-relaxed" style="color:{textSecondary};">
					{doc.summary}
				</p>
			</div>
		{/if}

		{#if doc.topics?.length}
			<div class="flex flex-wrap items-center gap-1.5">
				<span class="mr-1 text-xs font-semibold" style="color:{textMuted};"
					>{m.research_diary_field_topics()}:</span
				>
				{#each doc.topics as topic (topic.term_id || topic.label)}
					<span
						class="inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-xs"
						style="background:{accentTint}; color:{accent};"
						title={topic.term_id || topic.label}
					>
						<HashIcon class="h-3 w-3" />
						{topic.label}
						{#if topic.status === 'proposed'}
							<span class="text-[10px] opacity-75"
								>({m.research_diary_topic_status_proposed()})</span
							>
						{/if}
					</span>
				{/each}
			</div>
		{/if}

		{#if doc.keywords?.length}
			<div class="flex flex-wrap items-center gap-1.5">
				<span class="mr-1 text-xs font-semibold" style="color:{textMuted};"
					>{m.research_diary_field_keywords()}:</span
				>
				{#each doc.keywords as kw}
					<span
						class="inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-xs"
						style="background:{accentTint}; color:{accent};"
					>
						<TagIcon class="h-3 w-3" />
						{kw}
					</span>
				{/each}
			</div>
		{/if}

		<div
			class="rounded-xl border p-5"
			style="background:{cardBg}; border-color:{borderColor};"
		>
			<div
				class="mb-3 text-[11px] font-semibold tracking-wider uppercase"
				style="color:{textMuted};"
			>
				{m.research_diary_field_content()}
			</div>
			{#if doc.content?.trim()}
				<!-- svelte-ignore a11y_click_events_have_key_events -->
				<!-- svelte-ignore a11y_no_static_element_interactions -->
				<div
					bind:this={contentEl}
					onclick={onContentClick}
					class="agent-doc-viewer-content"
					style:zoom={contentZoom / 100}
				>
					{#if isMarkdown}
						<MarkdownViewer
							source={markdownSource}
							gfm
							math
							allowImages
							allowHtmlTables
						/>
					{:else}
						<RichTextEditor value={doc.content} editable={false} {darkMode} />
					{/if}
				</div>
			{:else}
				<p class="text-xs italic" style="color:{textMuted};">
					{m.research_diary_no_content()}
				</p>
			{/if}
		</div>
	</article>

<style>
	.agent-doc-viewer-content :global(a[href^='#agent-doc:']) {
		color: #6366f1;
		text-decoration: underline;
		text-decoration-style: dotted;
		text-underline-offset: 3px;
		cursor: pointer;
		border-radius: 0.25rem;
		padding: 0 0.15rem;
		transition: background-color 120ms ease;
	}
	.agent-doc-viewer-content :global(a[href^='#agent-doc:']:hover) {
		background-color: rgba(99, 102, 241, 0.12);
		text-decoration-style: solid;
	}
</style>
