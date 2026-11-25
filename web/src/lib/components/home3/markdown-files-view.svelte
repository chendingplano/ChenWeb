<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { tick } from 'svelte';
	import KbInputRecordBrowser from './kb-input-record-browser.svelte';
	import PdfViewWindow from './pdf-view-window.svelte';
	import MarkdownViewer from '$lib/components/shared-ui/markdown-viewer/markdown-viewer.svelte';
	import type { KbInputRecord } from '$lib/services/kbService';

	let { darkMode = true }: { darkMode?: boolean } = $props();
	let selected = $state<KbInputRecord | null>(null);
	let source = $state('');
	let busy = $state(false);
	let error = $state(false);
	let unavailable = $state(false);
	let linked = $state(true);
	let progress = $state<number | null>(0);
	let markdownPane: HTMLDivElement;
	let request: AbortController | undefined;
	let page = $state(1);
	let numPages = $state(0);
	let zoom = $state(0.7);
	let imageBaseUrl = $state('');

	async function selectRecord(record: KbInputRecord) {
		request?.abort();
		const controller = new AbortController();
		request = controller;
		selected = record;
		source = '';
		busy = true;
		error = false;
		unavailable = false;
		page = 1;
		numPages = 0;
		progress = linked ? 0 : null;
		if (markdownPane) markdownPane.scrollTop = 0;
		imageBaseUrl = new URL(
			`/api/v1/kb/inputs/${record.id}/markdown/assets/`,
			window.location.origin
		).href;
		try {
			const response = await fetch(`/api/v1/kb/inputs/${record.id}/markdown`, {
				signal: controller.signal
			});
			if (response.status === 404) {
				unavailable = true;
				return;
			}
			if (!response.ok) throw new Error(String(response.status));
			const text = await response.text();
			if (!controller.signal.aborted) source = text;
		} catch {
			if (!controller.signal.aborted) error = true;
		} finally {
			if (!controller.signal.aborted) busy = false;
		}
	}
	function markdownScrolled() {
		if (!linked || !markdownPane || busy || !source) return;
		const range = markdownPane.scrollHeight - markdownPane.clientHeight;
		// A document that fits in its pane has no scroll position to synchronize.
		if (range > 0) progress = markdownPane.scrollTop / range;
	}
	function toggleLink() {
		if (linked) {
			progress = 0;
			markdownScrolled();
		} else progress = null;
	}
	$effect(() => {
		const value = progress;
		const text = source;
		if (value == null || !text) return;
		void tick().then(() => {
			if (!markdownPane || progress !== value) return;
			const top = value * Math.max(0, markdownPane.scrollHeight - markdownPane.clientHeight);
			if (Math.abs(markdownPane.scrollTop - top) > 1) markdownPane.scrollTop = top;
		});
	});
</script>

<div class="markdown-files select-text" class:dark={darkMode} data-cid="p-1">
	<header>
		<h1>{m.markdown_files_title()}</h1>
		<p>{m.markdown_files_description()}</p>
	</header>
	<div class="workspace" data-cid="p-2">
		<KbInputRecordBrowser
			{darkMode}
			instanceKey="markdown-files-record-browser"
			title={m.doc_structure_kb_inputs()}
			subtitle={m.markdown_files_select()}
			emptyTitle={m.doc_structure_no_records_yet()}
			emptySubtitle={m.doc_structure_use_search_or_retrieve_to()}
			selectedRecordId={selected?.id ?? null}
			onSelect={selectRecord}
		/>
		<section class="markdown-panel" data-cid="p-3">
			<div class="toolbar">
				<strong>{m.markdown_files_title()}</strong>
				<label
					><input
						type="checkbox"
						bind:checked={linked}
						onchange={toggleLink}
					/>{m.markdown_files_sync()}</label
				>
			</div>
			<p class="hint">{m.markdown_files_sync_hint()}</p>
			<div
				class="markdown-scroll"
				bind:this={markdownPane}
				onscroll={markdownScrolled}
				data-cid="p-4"
			>
				{#if busy}
					<p role="status">{m.markdown_files_loading()}</p>
				{:else if error}
					<p role="alert">{m.markdown_files_error()}</p>
					<button onclick={() => selected && selectRecord(selected)}
						>{m.markdown_files_retry()}</button
					>
				{:else if unavailable}
					<p role="status">{m.markdown_files_unavailable()}</p>
				{:else if selected}
					<MarkdownViewer
						math={true}
						{source}
						allowImages
						allowHtmlTables
						{imageBaseUrl}
						emptyText={m.markdown_files_empty()}
						ariaLabel={m.markdown_files_title()}
					/>
				{:else}
					<p>{m.markdown_files_select()}</p>
				{/if}
			</div>
		</section>
		<section class="pdf-panel" data-cid="p-5" aria-label={m.markdown_files_source_pdf()}>
			{#if selected}
				<PdfViewWindow
					inputId={selected.id}
					fileUrl={`/api/v1/kb/inputs/${selected.id}/file`}
					{darkMode}
					bind:page
					bind:zoom
					bind:numPages
					bind:scrollProgress={progress}
					showSidebar={false}
					enableSelectionDialog={false}
					sidebarSettingsKey="markdown-files-pdf"
				/>
			{:else}
				<p>{m.markdown_files_select()}</p>
			{/if}
		</section>
	</div>
</div>

<style>
	.markdown-files {
		--bg: #faf7ee;
		--panel: #fffdf7;
		--ink: #27241e;
		--line: #dcd4bf;
		--page-bg: var(--bg);
		--panel-bg: var(--panel);
		--panel-bg-alt: var(--bg);
		--text-primary: var(--ink);
		--text-secondary: var(--ink);
		--text-muted: var(--ink);
		--ink-line: var(--line);
		--ink-line-soft: var(--line);
		--brass: #b68422;
		--crimson: #b94242;
		--font-serif: Georgia, serif;
		--font-mono: ui-monospace, monospace;
		height: 100%;
		min-height: 0;
		display: flex;
		flex-direction: column;
		background: var(--bg);
		color: var(--ink);
	}
	.markdown-files.dark {
		--bg: #171c28;
		--panel: #1c2332;
		--ink: #e4e7ee;
		--line: #354052;
	}
	header {
		padding: 18px 24px;
		border-bottom: 1px solid var(--line);
	}
	h1 {
		font-family: Georgia, serif;
		font-size: 28px;
		margin: 0 0 6px;
	}
	header p {
		margin: 0;
		opacity: 0.75;
	}
	.workspace {
		display: flex;
		flex: 1;
		min-height: 0;
		overflow: hidden;
	}
	.markdown-panel {
		width: 36%;
		min-width: 260px;
		resize: horizontal;
		overflow: hidden;
		display: flex;
		flex-direction: column;
		border-right: 1px solid var(--line);
		background: var(--panel);
	}
	.toolbar {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding: 14px 16px;
		border-bottom: 1px solid var(--line);
	}
	label {
		display: flex;
		align-items: center;
		gap: 6px;
		font-size: 13px;
	}
	.hint {
		font-size: 12px;
		opacity: 0.65;
		padding: 8px 16px;
		margin: 0;
	}
	.markdown-scroll {
		flex: 1;
		min-height: 0;
		overflow: auto;
		padding: 20px;
		overscroll-behavior: contain;
	}
	.pdf-panel {
		display: flex;
		flex-direction: column;
		flex: 1;
		min-width: 220px;
		min-height: 0;
		overflow: hidden;
	}
	.pdf-panel > p {
		padding: 20px;
	}
	button {
		border: 1px solid var(--line);
		border-radius: 6px;
		padding: 6px 12px;
		cursor: pointer;
	}
	@media (max-width: 1000px) {
		.workspace {
			flex-wrap: wrap;
			overflow: auto;
		}
		.markdown-panel,
		.pdf-panel {
			flex: 1 1 45%;
			height: 70vh;
			min-width: 300px;
		}
	}
</style>
