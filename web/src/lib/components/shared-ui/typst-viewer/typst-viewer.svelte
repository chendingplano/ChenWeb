<script lang="ts">
	// Typst file viewer: the source in an editor on the left, a PDF preview on the right.
	// It loads the source from sourceUrl and asks previewUrl (POST {body}) to compile the text as
	// it is edited. A 200 response is a PDF; a 422 response is JSON with the compile errors.
	import { onDestroy, onMount, tick } from 'svelte';
	import type { EditorView } from '@codemirror/view';
	import { m } from '$lib/paraglide/messages.js';
	import SharedPdfViewer from '$lib/components/home3/shared-pdf-viewer.svelte';
	import { createCodeView } from '$lib/components/shared-ui/file-explorer/code-view';

	type Diagnostic = { line: number; column: number; message: string };

	let {
		sourceUrl,
		previewUrl,
		fileName,
		darkMode = false,
		previewDelayMs = 800
	}: {
		/** GET address of the Typst source text. */
		sourceUrl: string;
		/** POST address that compiles {body} to a PDF, or returns {error_msg, errors} with status 422. */
		previewUrl: string;
		/** Name used for the editor's language and for the download. */
		fileName: string;
		darkMode?: boolean;
		/** Wait after the last edit before compiling again. */
		previewDelayMs?: number;
	} = $props();

	let text = $state('');
	let loaded = $state(false);
	let loadError = $state('');
	let host = $state<HTMLDivElement | undefined>();
	let pdfUrl = $state('');
	let pdfKey = $state(0);
	let diagnostics = $state<Diagnostic[]>([]);
	let previewError = $state('');
	let compiling = $state(false);

	// Width of the source pane, in percent of the panels; the preview takes the rest.
	let split = $state(50);
	let panelsEl = $state<HTMLDivElement | undefined>();
	// The preview's scroll position as a fraction of its scroll range (shared with the PDF viewer).
	let previewProgress = $state<number | null>(null);

	// Plain variables, not state: they are only used by event handlers and cleanup.
	let view: EditorView | undefined;
	let timer: ReturnType<typeof setTimeout> | undefined;
	let requestSeq = 0;
	// Which pane the user is scrolling. The other pane's scroll events are its echo, so they are ignored.
	let driver: 'source' | 'preview' | null = null;
	let driverTimer: ReturnType<typeof setTimeout> | undefined;
	let dragStart: { x: number; split: number; width: number } | undefined;

	function claim(side: 'source' | 'preview') {
		driver = side;
		clearTimeout(driverTimer);
		driverTimer = setTimeout(() => (driver = null), 200);
	}

	function scrollFraction(el: HTMLElement): number {
		const range = el.scrollHeight - el.clientHeight;
		return range > 0 ? el.scrollTop / range : 0;
	}

	function onSourceScroll() {
		if (!view || driver === 'preview') return;
		claim('source');
		previewProgress = scrollFraction(view.scrollDOM);
	}

	// A preview scroll (from the PDF viewer's binding) moves the source to the same fraction.
	$effect(() => {
		const progress = previewProgress;
		if (progress == null || !view || driver === 'source') return;
		claim('preview');
		const el = view.scrollDOM;
		const top = Math.max(0, Math.min(1, progress)) * Math.max(0, el.scrollHeight - el.clientHeight);
		if (Math.abs(el.scrollTop - top) > 1) el.scrollTop = top;
	});

	function clampSplit(value: number): number {
		return Math.max(20, Math.min(80, Math.round(value)));
	}

	function startSplit(event: PointerEvent) {
		if (event.button !== 0 || !panelsEl) return;
		dragStart = { x: event.clientX, split, width: panelsEl.getBoundingClientRect().width };
		(event.currentTarget as HTMLElement).setPointerCapture(event.pointerId);
	}

	function moveSplit(event: PointerEvent) {
		if (!dragStart) return;
		split = clampSplit(dragStart.split + ((event.clientX - dragStart.x) / dragStart.width) * 100);
	}

	function endSplit() {
		dragStart = undefined;
	}

	function nudgeSplit(event: KeyboardEvent) {
		if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return;
		event.preventDefault();
		split = clampSplit(split + (event.key === 'ArrowRight' ? 2 : -2));
	}

	async function load() {
		try {
			const res = await fetch(sourceUrl, { credentials: 'same-origin', cache: 'no-store' });
			if (!res.ok) throw new Error(String(res.status));
			text = await res.text();
		} catch {
			loadError = m.typst_viewer_load_failed();
			return;
		}
		loaded = true;
		await tick();
		if (!host) return;
		view = createCodeView(host, {
			doc: text,
			fileName,
			darkMode,
			onChange: (next) => {
				text = next;
				clearTimeout(timer);
				timer = setTimeout(() => void compile(), previewDelayMs);
			},
			onSave: () => void compile()
		});
		view.scrollDOM.addEventListener('scroll', onSourceScroll, { passive: true });
		void compile();
	}

	async function compile() {
		clearTimeout(timer);
		const seq = ++requestSeq;
		compiling = true;
		try {
			const res = await fetch(previewUrl, {
				method: 'POST',
				credentials: 'same-origin',
				cache: 'no-store',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ body: text })
			});
			if (seq !== requestSeq) return;
			if (res.ok) {
				const blob = await res.blob();
				if (pdfUrl) URL.revokeObjectURL(pdfUrl);
				pdfUrl = URL.createObjectURL(blob);
				pdfKey += 1;
				diagnostics = [];
				previewError = '';
			} else {
				// The last good preview stays on the right; the errors are shown above it.
				const body = await res.json().catch(() => ({}));
				diagnostics = Array.isArray(body.errors) ? body.errors : [];
				previewError = body.error_msg || m.typst_viewer_preview_failed();
			}
		} catch {
			if (seq === requestSeq) previewError = m.typst_viewer_preview_failed();
		} finally {
			if (seq === requestSeq) compiling = false;
		}
	}

	function download() {
		const url = URL.createObjectURL(new Blob([text], { type: 'text/plain;charset=utf-8' }));
		const a = document.createElement('a');
		a.href = url;
		a.download = fileName;
		a.click();
		setTimeout(() => URL.revokeObjectURL(url), 0);
	}

	onMount(() => {
		void load();
	});

	onDestroy(() => {
		clearTimeout(timer);
		view?.destroy();
		if (pdfUrl) URL.revokeObjectURL(pdfUrl);
	});
</script>

<div class="typst-viewer select-text">
	<div class="bar">
		<span class="name">{fileName}</span>
		<span class="state">{compiling ? m.typst_viewer_compiling() : ''}</span>
		<span class="grow"></span>
		<button type="button" disabled={!loaded} onclick={download}>{m.typst_viewer_download()}</button>
	</div>
	{#if loadError}
		<p class="note">{loadError}</p>
	{:else if !loaded}
		<p class="note">{m.typst_viewer_loading()}</p>
	{/if}
	<div class="panels" class:hidden={!loaded} bind:this={panelsEl}>
		<section class="pane source" style="flex: 0 0 {split}%;">
			<div class="pane-head">{m.typst_viewer_source()}</div>
			<div class="code" bind:this={host}></div>
		</section>
		<!-- A focusable separator is the WAI-ARIA window-splitter widget; Svelte's a11y rules treat "separator" as non-interactive. -->
		<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
		<div
			class="splitter"
			role="separator"
			aria-orientation="vertical"
			aria-label={m.typst_viewer_resize_panels()}
			aria-valuemin={20}
			aria-valuemax={80}
			aria-valuenow={split}
			tabindex="0"
			onpointerdown={startSplit}
			onpointermove={moveSplit}
			onpointerup={endSplit}
			onpointercancel={endSplit}
			onkeydown={nudgeSplit}
		></div>
		<section class="pane preview" style="flex: 1 1 0;">
			<div class="pane-head">{m.typst_viewer_preview()}</div>
			{#if diagnostics.length}
				<ul class="errors">
					{#each diagnostics as d, i (i)}
						<li>{m.typst_viewer_error_at({ line: String(d.line), column: String(d.column), message: d.message })}</li>
					{/each}
				</ul>
			{/if}
			{#if previewError}
				<p class="note error">{previewError}</p>
			{/if}
			{#if pdfUrl}
				<div class="pdf">
					<SharedPdfViewer inputId={pdfKey} fileUrl={pdfUrl} bind:scrollProgress={previewProgress} />
				</div>
			{:else if !previewError}
				<p class="note">{m.typst_viewer_no_preview()}</p>
			{/if}
		</section>
	</div>
</div>

<style>
	.typst-viewer {
		display: flex;
		flex-direction: column;
		height: 100%;
		min-height: 0;
		font-size: 12px;
	}
	.bar {
		display: flex;
		align-items: center;
		gap: 8px;
		padding: 6px 8px;
		border-bottom: 1px solid #8884;
	}
	.name {
		font-weight: 600;
	}
	.state {
		opacity: 0.75;
	}
	.grow {
		flex: 1;
	}
	button {
		padding: 3px 10px;
		font-size: 12px;
		border: 1px solid #8886;
		border-radius: 6px;
		background: transparent;
		color: inherit;
		cursor: pointer;
	}
	button:disabled {
		opacity: 0.45;
		cursor: default;
	}
	.panels {
		flex: 1;
		min-height: 0;
		display: flex;
	}
	.panels.hidden {
		display: none;
	}
	.pane {
		min-width: 0;
		min-height: 0;
		display: flex;
		flex-direction: column;
	}
	.splitter {
		flex: 0 0 6px;
		cursor: col-resize;
		touch-action: none;
		background: #8884;
	}
	.splitter:hover,
	.splitter:focus-visible {
		background: #2f6fde88;
		outline: none;
	}
	.pane-head {
		padding: 4px 8px;
		font-weight: 600;
		border-bottom: 1px solid #8884;
	}
	.code {
		flex: 1;
		min-height: 0;
		overflow: auto;
	}
	.pdf {
		flex: 1;
		min-height: 0;
		display: flex;
	}
	.errors {
		margin: 0;
		padding: 6px 12px 6px 24px;
		color: #e5484d;
		border-bottom: 1px solid #8884;
	}
	.note {
		margin: 6px 8px;
		opacity: 0.75;
	}
	.note.error {
		color: #e5484d;
		opacity: 1;
	}
</style>
