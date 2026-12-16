<!--
	One agent doc in a window on the page (openspec send-page-and-page-actions):
	the same view as the Agent Docs page, in a non-modal dialog that can be
	moved by its title bar, resized from its corner and closed.
-->
<script module lang="ts">
	type Option = { code: string; label: string };
	type StatusOption = { code: string; labels: Record<string, string> };

	// Type, action and status names, loaded once for every window.
	let options: Promise<{ types: Option[]; actions: Option[]; statuses: StatusOption[] }> | null = null;

	async function list<T>(path: string): Promise<T[]> {
		try {
			const res = await fetch(path, { credentials: 'same-origin' });
			const body = res.ok ? await res.json() : [];
			return Array.isArray(body) ? body : [];
		} catch {
			return [];
		}
	}

	function loadOptions() {
		options ??= Promise.all([
			list<Option>('/api/v1/research/diaries/types'),
			list<Option>('/api/v1/research/diaries/actions'),
			list<StatusOption>('/api/v1/research/diaries/statuses')
		]).then(([types, actions, statuses]) => ({ types, actions, statuses }));
		return options;
	}
</script>

<script lang="ts">
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { getLocale } from '$lib/paraglide/runtime';
	import XIcon from '@lucide/svelte/icons/x';
	import HistoryIcon from '@lucide/svelte/icons/history';
	import PencilIcon from '@lucide/svelte/icons/pencil';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import { theme } from '$lib/stores/theme.svelte';
	import AgentDocDetail, { type AgentDoc } from '$lib/components/home3/AgentDocDetail.svelte';
	import ResearchVersionsDialog from '$lib/components/home3/research-versions-dialog.svelte';
	import { isMarkdownContent } from '$lib/components/home3/research-diary-markdown';
	import { linkifyAgentDocRefs, parseAgentDocHref } from '$lib/components/home3/research-diary-tabs';
	import { agentDocWindows } from './agent-doc-windows.svelte';

	let { doc, z, offset }: { doc: AgentDoc; z: number; offset: number } = $props();

	let dialog = $state<HTMLDialogElement>();
	let width = $state<number | null>(960);
	let versionsAnchor = $state<DOMRect | null>(null);
	let labels = $state<Awaited<ReturnType<typeof loadOptions>> | null>(null);
	const titleId = $props.id();

	// Where the window first appears: a little lower and to the right for each one opened.
	const anchor = $derived(new DOMRect(40 + offset * 32, 64 + offset * 32, 0, 0));

	const dark = $derived(theme.isDark);
	const colors = $derived({
		cardBg: dark ? '#1F2333' : '#FFFFFF',
		surface2: dark ? '#252A3A' : '#ECEEF2',
		borderColor: dark ? '#2D3348' : '#E4E6EB',
		accent: dark ? '#818CF8' : '#6366F1',
		accentTint: dark ? 'rgba(129,140,248,0.12)' : 'rgba(99,102,241,0.08)',
		textPrimary: dark ? '#E2E8F0' : '#111827',
		textSecondary: dark ? '#94A3B8' : '#6B7280',
		textMuted: dark ? '#64748B' : '#9CA3AF'
	});
	const pageBg = $derived(dark ? '#171B26' : '#F2F4F7');

	const isMarkdown = $derived(isMarkdownContent(doc.content));
	const markdownSource = $derived(isMarkdown ? linkifyAgentDocRefs(doc.content) : '');

	const typeLabel = $derived.by(() => {
		const found = labels?.types.find((t) => t.code === doc.diary_type);
		return found ? `${found.label} (${found.code})` : doc.diary_type;
	});
	const actionLabel = $derived(labels?.actions.find((a) => a.code === doc.action)?.label ?? doc.action);
	const statusLabel = $derived.by(() => {
		const found = labels?.statuses.find((s) => s.code === doc.status);
		return found ? found.labels[getLocale()] || found.labels.en || found.code : (doc.status ?? '');
	});

	function formatDate(iso: string): string {
		if (!iso) return '—';
		const d = new Date(iso);
		return Number.isNaN(d.getTime()) ? iso : d.toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' });
	}

	// A link to another agent doc opens it in its own window.
	function onContentClick(event: MouseEvent) {
		const link = (event.target as HTMLElement | null)?.closest('a');
		const docId = link ? parseAgentDocHref(link.getAttribute('href')) : null;
		if (!docId) return;
		event.preventDefault();
		event.stopPropagation();
		void agentDocWindows.open(docId);
	}

	function edit() {
		const address = `/development?view=research&child=research-diary&doc=${encodeURIComponent(doc.document_id)}`;
		window.open(address, '_blank', 'noopener');
	}

	onMount(() => {
		dialog?.show();
		void loadOptions().then((loaded) => (labels = loaded));
	});
</script>

<dialog
	bind:this={dialog}
	aria-labelledby={titleId}
	class="fixed m-0 flex min-h-64 min-w-[360px] resize flex-col overflow-hidden rounded-2xl border p-0 shadow-2xl"
	style:z-index={40 + z}
	style:width={width === null ? 'calc(100vw - 16px)' : `${width}px`}
	style:height="70vh"
	style:max-width="calc(100vw - 16px)"
	style:background={pageBg}
	style:border-color={colors.borderColor}
	style:color={colors.textPrimary}
	onpointerdown={() => agentDocWindows.front(doc.id)}
	onclose={() => agentDocWindows.close(doc.id)}
	data-agent-doc-window={doc.document_id}
>
	<header
		use:movableDialog={anchor}
		class="flex cursor-move touch-none items-center gap-2 border-b px-3 py-2"
		style="border-color:{colors.borderColor}; background:{colors.cardBg};"
		title={m.agent_doc_window_drag()}
	>
		<span id={titleId} class="min-w-0 flex-1 truncate text-sm font-semibold">{doc.title}</span>
		<button
			type="button"
			class="cursor-pointer rounded p-1 hover:opacity-80"
			style="color:{colors.textSecondary};"
			aria-label={m.agent_doc_window_close()}
			title={m.agent_doc_window_close()}
			onclick={() => dialog?.close()}
		>
			<XIcon class="h-4 w-4" />
		</button>
	</header>
	<div class="min-h-0 flex-1 overflow-auto p-4 select-text">
		<AgentDocDetail
			{doc}
			{colors}
			{typeLabel}
			{actionLabel}
			{statusLabel}
			{formatDate}
			{isMarkdown}
			{markdownSource}
			darkMode={dark}
			{onContentClick}
		>
			{#snippet actions()}
				<div
					class="inline-flex items-center gap-1 rounded-lg border px-1.5 py-1 text-[11px]"
					style="background:{colors.cardBg}; border-color:{colors.borderColor}; color:{colors.textSecondary};"
					title={m.research_diary_page_width()}
				>
					<span class="px-1" style="color:{colors.textMuted};">{m.research_diary_page_width()}:</span>
					{#each [{ label: '768', val: 768 }, { label: '960', val: 960 }, { label: '1280', val: 1280 }, { label: m.research_diary_width_full(), val: null }] as preset (preset.label)}
						<button
							type="button"
							onclick={() => (width = preset.val)}
							class="cursor-pointer rounded px-1.5 py-0.5"
							style="background:{width === preset.val ? colors.accentTint : 'transparent'}; color:{width === preset.val ? colors.accent : colors.textSecondary}; font-weight:{width === preset.val ? '600' : '400'};"
						>
							{preset.label}
						</button>
					{/each}
				</div>
				<button
					type="button"
					onclick={(e) => (versionsAnchor = (e.currentTarget as HTMLElement).getBoundingClientRect())}
					class="inline-flex cursor-pointer items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium"
					style="border-color:{colors.borderColor}; background:{colors.cardBg}; color:{colors.textSecondary};"
				>
					<HistoryIcon class="h-3.5 w-3.5" />
					{m.fexp_versions()}
				</button>
				<button
					type="button"
					onclick={edit}
					class="inline-flex cursor-pointer items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium"
					style="background:{colors.cardBg}; border-color:{colors.borderColor}; color:{colors.textPrimary};"
					title={m.agent_doc_window_edit_hint()}
				>
					<PencilIcon class="h-3.5 w-3.5" />
					{m.research_diary_edit()}
				</button>
			{/snippet}
		</AgentDocDetail>
	</div>
</dialog>

{#if versionsAnchor}
	<ResearchVersionsDialog
		apiBase={`/api/v1/research/diaries/${doc.id}/versions`}
		docTitle={doc.title}
		anchor={versionsAnchor}
		darkMode={dark}
		onclose={() => (versionsAnchor = null)}
		onrestored={(payload) => {
			if (payload?.diary) agentDocWindows.replace(payload.diary);
		}}
	/>
{/if}
