<script lang="ts">
	// Read-only preview of one file, chosen by its kind (openspec chat-file-explorer).
	import { onDestroy, untrack } from 'svelte';
	import type { EditorView } from '@codemirror/view';
	import { m } from '$lib/paraglide/messages.js';
	import MarkdownViewer from '$lib/components/shared-ui/markdown-viewer/markdown-viewer.svelte';
	import SharedPdfViewer from '$lib/components/home3/shared-pdf-viewer.svelte';
	import { fetchPdf, filesApi, pdfUrl, rawFolderUrl, rawUrl, FileApiError, type Item, type Loc, type TextResult, type TypstError } from './explorer-api';
	import { createCodeView } from './code-view';
	import { fileErrorText } from './explorer-messages';
	import TypstErrors from './typst-errors.svelte';

	let { loc, item, darkMode = false }: { loc: Loc; item: Item; darkMode?: boolean } = $props();

	let text = $state<TextResult | null>(null);
	let pdfBlobUrl = $state('');
	let pdfKey = $state(0);
	let error = $state('');
	let typstErrors = $state<TypstError[]>([]);
	let loading = $state(false);
	let codeHost = $state<HTMLDivElement | undefined>();
	let view: EditorView | undefined;
	let loadSeq = 0;
	let nextPdfKey = 1;

	function formatSize(bytes: number): string {
		if (bytes < 1024) return m.fexp_size_bytes({ count: String(bytes) });
		if (bytes < 1 << 20) return m.fexp_size_kb({ count: (bytes / 1024).toFixed(1) });
		return m.fexp_size_mb({ count: (bytes / (1 << 20)).toFixed(1) });
	}

	function reset() {
		view?.destroy();
		view = undefined;
		if (pdfBlobUrl) URL.revokeObjectURL(pdfBlobUrl);
		pdfBlobUrl = '';
		text = null;
		error = '';
		typstErrors = [];
	}

	async function load(target: Loc, file: Item) {
		const seq = ++loadSeq;
		reset();
		loading = true;
		try {
			if (file.kind === 'pdf' || file.kind === 'office' || file.kind === 'typst') {
				const blob = await fetchPdf(pdfUrl(target, file.modified));
				if (seq !== loadSeq) return;
				pdfBlobUrl = URL.createObjectURL(blob);
				pdfKey = nextPdfKey++;
			} else if (file.kind !== 'image') {
				const res = await filesApi.text(target);
				if (seq !== loadSeq) return;
				text = res;
			}
		} catch (e) {
			if (seq !== loadSeq) return;
			error = fileErrorText(e);
			if (e instanceof FileApiError) typstErrors = e.typstErrors;
		} finally {
			if (seq === loadSeq) loading = false;
		}
	}

	// Reloads when the file changes, and only then: load() reads and writes pdfBlobUrl, and an effect that
	// depended on it would start again each time a PDF arrived, revoking the address the viewer is using.
	$effect(() => {
		const target = loc;
		const file = item;
		untrack(() => void load(target, file));
	});

	$effect(() => {
		if (!codeHost || !text || text.binary || text.kind === 'markdown') return;
		view?.destroy();
		view = createCodeView(codeHost, { doc: text.text, fileName: item.name, readOnly: true, darkMode });
		return () => {
			view?.destroy();
			view = undefined;
		};
	});

	onDestroy(reset);

	const cutNote = $derived.by(() => {
		if (!text?.truncated) return '';
		const shown = formatSize(Math.min(text.size, new Blob([text.text]).size));
		const total = formatSize(text.size);
		return text.from_end ? m.fexp_preview_last_part({ shown, total }) : m.fexp_preview_first_part({ shown, total });
	});
</script>

<div class="preview select-text" class:dark={darkMode}>
	{#if loading}
		<p class="note">{m.fexp_loading()}</p>
	{/if}
	{#if error}
		<div class="none">
			<p>{error}</p>
			{#if typstErrors.length}
				<TypstErrors errors={typstErrors} />
			{/if}
			<a href={rawUrl(loc, true)}>{m.fexp_download()}</a>
		</div>
	{:else if item.kind === 'image'}
		<img src={`${rawUrl(loc)}?v=${encodeURIComponent(item.modified)}`} alt={item.name} />
	{:else if pdfBlobUrl}
		<div class="pdf">
			<SharedPdfViewer inputId={pdfKey} fileUrl={pdfBlobUrl} />
		</div>
	{:else if text}
		{#if text.binary}
			<div class="none">
				<p>{m.fexp_no_preview()}</p>
				<p class="note">{item.name} · {formatSize(item.size)} · {new Date(item.modified).toLocaleString()}</p>
				<a href={rawUrl(loc, true)}>{m.fexp_download()}</a>
			</div>
		{:else}
			{#if cutNote}<p class="note">{cutNote}</p>{/if}
			{#if text.kind === 'markdown'}
				<div class="markdown">
					<MarkdownViewer source={text.text} gfm math allowImages allowHtmlTables imageBaseUrl={rawFolderUrl(loc)} />
				</div>
			{:else}
				<div class="code" bind:this={codeHost}></div>
			{/if}
		{/if}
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
	.code {
		flex: 1;
		min-height: 0;
		overflow: auto;
	}
	.markdown {
		flex: 1;
		min-height: 0;
		overflow: auto;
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
