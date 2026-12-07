<script lang="ts">
	// Read-only preview of a file in the trash (openspec cloud-file-sync-service, file-explorer-tab):
	// PDFs and Office files as PDF, images, and text, Markdown and Typst source. Nothing can be edited.
	import { onDestroy, untrack } from 'svelte';
	import type { EditorView } from '@codemirror/view';
	import { m } from '$lib/paraglide/messages.js';
	import MarkdownViewer from '$lib/components/shared-ui/markdown-viewer/markdown-viewer.svelte';
	import SharedPdfViewer from '$lib/components/home3/shared-pdf-viewer.svelte';
	import { fetchPdf, trashPdfUrl, trashUrl, FileApiError, type TrashItem } from './explorer-api';
	import { createCodeView } from './code-view';
	import { fileErrorText } from './explorer-messages';

	let { item, darkMode = false }: { item: TrashItem; darkMode?: boolean } = $props();

	// Text larger than this is not shown; the user downloads it instead.
	const TEXT_MAX = 2 << 20;

	let text = $state<string | null>(null);
	let pdfBlobUrl = $state('');
	let pdfKey = $state(0);
	let error = $state('');
	let loading = $state(false);
	let codeHost = $state<HTMLDivElement | undefined>();
	let view: EditorView | undefined;
	let loadSeq = 0;
	let nextPdfKey = 1;

	const textKind = $derived(item.kind === 'text' || item.kind === 'markdown' || item.kind === 'typst');

	function reset() {
		view?.destroy();
		view = undefined;
		if (pdfBlobUrl) URL.revokeObjectURL(pdfBlobUrl);
		pdfBlobUrl = '';
		text = null;
		error = '';
	}

	async function load(target: TrashItem) {
		const seq = ++loadSeq;
		reset();
		const kind = target.kind;
		if (kind !== 'pdf' && kind !== 'office' && kind !== 'text' && kind !== 'markdown' && kind !== 'typst') return;
		if (kind !== 'pdf' && kind !== 'office' && target.size > TEXT_MAX) return;
		loading = true;
		try {
			if (kind === 'pdf' || kind === 'office') {
				const blob = await fetchPdf(trashPdfUrl(target.id));
				if (seq !== loadSeq) return;
				pdfBlobUrl = URL.createObjectURL(blob);
				pdfKey = nextPdfKey++;
			} else {
				const res = await fetch(trashUrl(target.id), { credentials: 'same-origin', cache: 'no-store' });
				if (!res.ok) {
					const body = await res.json().catch(() => ({}));
					throw new FileApiError(res.status, body.code ?? 'internal', body.error ?? `HTTP ${res.status}`, body.loc ?? '', body.params ?? {});
				}
				const body = await res.text();
				if (seq !== loadSeq) return;
				text = body;
			}
		} catch (e) {
			if (seq !== loadSeq) return;
			error = fileErrorText(e);
		} finally {
			if (seq === loadSeq) loading = false;
		}
	}

	// Reloads only when another item is shown (see file-preview.svelte for why load runs untracked).
	$effect(() => {
		const target = item;
		untrack(() => void load(target));
	});

	$effect(() => {
		if (!codeHost || text === null || item.kind === 'markdown') return;
		view?.destroy();
		view = createCodeView(codeHost, { doc: text, fileName: item.name, readOnly: true, darkMode });
		return () => {
			view?.destroy();
			view = undefined;
		};
	});

	onDestroy(reset);
</script>

<div class="preview select-text" class:dark={darkMode}>
	<p class="note">{m.fexp_trash_read_only()}</p>
	{#if loading}
		<p class="note">{m.fexp_loading()}</p>
	{/if}
	{#if error}
		<div class="none">
			<p>{error}</p>
			<a href={trashUrl(item.id, true)}>{m.fexp_download()}</a>
		</div>
	{:else if item.kind === 'image'}
		<img src={trashUrl(item.id)} alt={item.name} />
	{:else if pdfBlobUrl}
		<div class="pdf">
			<SharedPdfViewer inputId={pdfKey} fileUrl={pdfBlobUrl} />
		</div>
	{:else if text !== null}
		{#if item.kind === 'markdown'}
			<div class="markdown">
				<MarkdownViewer source={text} gfm math allowHtmlTables />
			</div>
		{:else}
			<div class="code" bind:this={codeHost}></div>
		{/if}
	{:else if !loading && (!textKind || item.size > TEXT_MAX) && item.kind !== 'pdf' && item.kind !== 'office'}
		<div class="none">
			<p>{m.fexp_no_preview()}</p>
			<a href={trashUrl(item.id, true)}>{m.fexp_download()}</a>
		</div>
	{/if}
</div>

<style>
	.preview {
		display: flex;
		flex-direction: column;
		height: 100%;
		min-height: 0;
		font-size: 12px;
	}
	.note {
		margin: 4px 8px;
		opacity: 0.7;
	}
	.none {
		padding: 16px;
	}
	.none a {
		text-decoration: underline;
	}
	.code,
	.markdown {
		flex: 1;
		min-height: 0;
		overflow: auto;
	}
	.markdown {
		padding: 8px 12px;
	}
	.pdf {
		flex: 1;
		min-height: 0;
		overflow: hidden;
	}
	img {
		max-width: 100%;
		max-height: 100%;
		object-fit: contain;
		margin: auto;
	}
</style>
