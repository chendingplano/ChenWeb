<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { getLocale } from '$lib/paraglide/runtime';
	import { onDestroy, tick, untrack } from 'svelte';
	import KbInputRecordBrowser from './kb-input-record-browser.svelte';
	import PdfViewWindow from './pdf-view-window.svelte';
	import SharedPdfViewer from './shared-pdf-viewer.svelte';
	import ImageViewer from '$lib/components/shared-ui/image-viewer/image-viewer.svelte';
	import MarkdownViewer from '$lib/components/shared-ui/markdown-viewer/markdown-viewer.svelte';
	import { splitMarkdownPages } from './markdown-page-sync';
	import { getKbInput, type KbInputRecord } from '$lib/services/kbService';

	let { darkMode = true, embedded = false, record = null }: { darkMode?: boolean; embedded?: boolean; record?: KbInputRecord | null } = $props();
	let selected = $state<KbInputRecord | null>(null);
	let source = $state('');
	let pages = $state<Array<{page: number; text: string}>>([]);
	let pagePosition = $state<number | null>(null);
	let pageLinked = $derived(linked && pages.length > 1);
	let busy = $state(false);
	let error = $state(false);
	let unavailable = $state(false);
	let linked = $state(true);
	let progress = $state<number | null>(0);
	let markdownPane = $state<HTMLDivElement | undefined>();
	let markdownPanel = $state<HTMLElement | undefined>();
	let pdfPanel = $state<HTMLElement | undefined>();
	let panelWidth = $state<number | null>(null);
	let resizeStart: { x: number; width: number; max: number } | null = null;
	function resizePanel(width: number, max: number) { panelWidth = Math.max(260, Math.min(max, width)); }
	function startPanelResize(event: PointerEvent) {
		if (!markdownPanel || !pdfPanel) return;
		resizeStart = { x: event.clientX, width: markdownPanel.offsetWidth, max: markdownPanel.offsetWidth + pdfPanel.offsetWidth - 220 };
		(event.currentTarget as HTMLElement).setPointerCapture(event.pointerId);
	}
	function movePanelResize(event: PointerEvent) {
		if (resizeStart) resizePanel(resizeStart.width + event.clientX - resizeStart.x, resizeStart.max);
	}
	function keyPanelResize(event: KeyboardEvent) {
		if (!markdownPanel || !pdfPanel || (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight')) return;
		event.preventDefault();
		resizePanel(markdownPanel.offsetWidth + (event.key === 'ArrowRight' ? 12 : -12), markdownPanel.offsetWidth + pdfPanel.offsetWidth - 220);
	}
	let expectedMarkdownScroll: number | null = null;
	let request: AbortController | undefined;
	let selectToken = 0;
	let page = $state(1);
	let numPages = $state(0);
	let zoom = $state(0.7);
	let imageBaseUrl = $state('');

	let viewMode = $state<'markdown' | 'office'>('markdown');
	let officeBusy = $state(false);
	let officeError = $state('');
	let officePdfUrl = $state('');
	let officePdfKey = $state(0);
	let officePage = $state(1);
	let officeNumPages = $state(0);
	let officeZoom = $state(0.65);
	let gdocBusy = $state(false);
	let actionError = $state('');
	let downloadMenuOpen = $state(false);
	let downloadMenuEl = $state<HTMLDivElement | undefined>();
	let locale = $derived(getLocale());
	$effect(() => {
		locale;
		const record = untrack(() => selected);
		if (record) untrack(() => { void selectRecord(record); });
	});

	$effect(() => {
		if (!embedded) return;
		const next = record;
		if (next) untrack(() => { void selectRecord(next); });
		else { request?.abort(); selected = null; source = ''; pages = []; busy = false; }
	});

	function clearOfficePreview() {
		if (officePdfUrl) {
			URL.revokeObjectURL(officePdfUrl);
			officePdfUrl = '';
		}
		officeBusy = false;
		officeError = '';
	}

	onDestroy(() => {
		clearOfficePreview();
	});

	$effect(() => {
		if (!downloadMenuOpen) return;
		const onDocClick = (e: MouseEvent) => {
			if (downloadMenuEl && !downloadMenuEl.contains(e.target as Node)) {
				downloadMenuOpen = false;
			}
		};
		const onKeyDown = (e: KeyboardEvent) => {
			if (e.key === 'Escape') downloadMenuOpen = false;
		};
		document.addEventListener('click', onDocClick);
		document.addEventListener('keydown', onKeyDown);
		return () => {
			document.removeEventListener('click', onDocClick);
			document.removeEventListener('keydown', onKeyDown);
		};
	});

	// A duplicate image has no files of its own: show the record it was duplicated from.
	async function resolveDuplicateSource(record: KbInputRecord): Promise<KbInputRecord> {
		const sourceId = record.status?.map((entry) => entry.dup_rcd_id).find((id): id is number => typeof id === 'number' && id > 0);
		if (sourceId === undefined) return record;
		try {
			return (await getKbInput(sourceId)).record;
		} catch {
			return record;
		}
	}
	async function selectRecord(input: KbInputRecord) {
		const token = ++selectToken;
		const record = await resolveDuplicateSource(input);
		if (token !== selectToken) return;
		request?.abort();
		const controller = new AbortController();
		request = controller;
		selected = record;
		source = '';
		pages = [];
		pagePosition = null;
		busy = true;
		error = false;
		unavailable = false;
		viewMode = 'markdown';
		clearOfficePreview();
		actionError = '';
		downloadMenuOpen = false;
		page = 1;
		numPages = 0;
		progress = linked ? 0 : null;
		if (markdownPane) markdownPane.scrollTop = 0;
		imageBaseUrl = new URL(
			`/api/v1/kb/inputs/${record.id}/markdown/assets/`,
			window.location.origin
		).href;
		try {
			const originalMarkdown = (record.type || '').toLowerCase() === 'markdown' || /\.md$/i.test(record.file_name || '');
			const response = await fetch(originalMarkdown ? `/api/v1/kb/inputs/${record.id}/file` : `/api/v1/kb/inputs/${record.id}/markdown?lang=${getLocale()}`, {
				signal: controller.signal
			});
			if (response.status === 404) {
				unavailable = true;
				return;
			}
			if (!response.ok) throw new Error(String(response.status));
			const text = await response.text();
			if (!controller.signal.aborted) {
				source = text;
				try {
					const meta = await fetch(`/api/v1/kb/inputs/${record.id}/markdown?pages=1`, {signal: controller.signal});
					if (meta.ok) {
						const data = await meta.json();
						if (!controller.signal.aborted && Array.isArray(data.pages)) pages = splitMarkdownPages(text, data.pages);
					}
				} catch { /* Older documents may not have a content list. */ }
				if (!controller.signal.aborted && linked && pages.length > 1) { progress = null; pagePosition = 1; }
			}
		} catch {
			if (!controller.signal.aborted) error = true;
		} finally {
			if (!controller.signal.aborted) busy = false;
		}
	}
	function markdownScrolled() {
		if (!linked || !markdownPane || busy || !source) return;
		if (expectedMarkdownScroll != null) {
			const expected = expectedMarkdownScroll;
			expectedMarkdownScroll = null;
			if (Math.abs(markdownPane.scrollTop - expected) < 2) return;
		}
		if (pageLinked) {
			const els = Array.from(markdownPane.querySelectorAll<HTMLElement>('[data-markdown-page]'));
			const top = markdownPane.getBoundingClientRect().top;
			let i = 0;
			for (let n = 0; n < els.length; n++) if (els[n].getBoundingClientRect().top <= top + 5) i = n;
			const el = els[i];
			if (el) {
				const height = els[i + 1] ? els[i + 1].getBoundingClientRect().top - el.getBoundingClientRect().top : el.offsetHeight;
				const fraction = Math.max(0, Math.min(0.999, (top - el.getBoundingClientRect().top) / Math.max(1, height)));
				pagePosition = pages[i].page + fraction * ((pages[i + 1]?.page ?? pages[i].page + 1) - pages[i].page);
			}
			return;
		}
		const range = markdownPane.scrollHeight - markdownPane.clientHeight;
		// A document that fits in its pane has no scroll position to synchronize.
		if (range > 0) progress = markdownPane.scrollTop / range;
	}
	function toggleLink() {
		if (linked) {
			progress = pageLinked ? null : 0;
			pagePosition = pageLinked ? 1 : null;
			markdownScrolled();
		} else { progress = null; pagePosition = null; }
	}
	$effect(() => {
		const position = pagePosition;
		const segments = pages;
		if (!pageLinked || position == null) return;
		void tick().then(() => {
			if (!markdownPane || pagePosition !== position) return;
			const els = markdownPane.querySelectorAll<HTMLElement>('[data-markdown-page]');
			let i = 0;
			for (let n = 0; n < segments.length; n++) if (segments[n].page <= position) i = n;
			const el = els[i];
			if (!el) return;
			const height = els[i + 1] ? els[i + 1].getBoundingClientRect().top - el.getBoundingClientRect().top : el.offsetHeight;
			const fraction = Math.max(0, Math.min(1, (position - segments[i].page) / ((segments[i + 1]?.page ?? segments[i].page + 1) - segments[i].page)));
			const top = el.getBoundingClientRect().top - markdownPane.getBoundingClientRect().top + markdownPane.scrollTop + fraction * height;
			const target = Math.max(0, Math.min(top, markdownPane.scrollHeight - markdownPane.clientHeight));
			if (Math.abs(markdownPane.scrollTop - target) > 2) {
				expectedMarkdownScroll = target;
				markdownPane.scrollTop = target;
			}
		});
	});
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
	async function viewAsOfficeDoc() {
		if (!selected) return;
		const recordId = selected.id;
		viewMode = 'office';
		actionError = '';
		if (officePdfUrl) return;
		officeBusy = true;
		officeError = '';
		try {
			const resp = await fetch(`/api/v1/kb/inputs/${recordId}/markdown/office-preview?lang=${getLocale()}`);
			if (!resp.ok) {
				let msg = m.markdown_files_office_error();
				try {
					const data = await resp.json();
					if (data?.error_msg) msg = data.error_msg;
				} catch { /* ignore */ }
				throw new Error(msg);
			}
			const blob = await resp.blob();
			if (selected?.id !== recordId) return;
			officePdfUrl = URL.createObjectURL(blob);
			officePdfKey += 1;
			officePage = 1;
			officeNumPages = 0;
		} catch (e) {
			if (selected?.id === recordId) {
				officeError = e instanceof Error ? e.message : m.markdown_files_office_error();
			}
		} finally {
			if (selected?.id === recordId) officeBusy = false;
		}
	}

	async function viewAsGoogleDoc() {
		if (!selected || gdocBusy) return;
		const recordId = selected.id;
		gdocBusy = true;
		actionError = '';
		try {
			const resp = await fetch(`/api/v1/kb/inputs/${recordId}/markdown/gdoc?lang=${getLocale()}`, {
				method: 'POST'
			});
			const data = await resp.json().catch(() => ({}));
			if (resp.status === 401 && data?.needs_auth && data?.auth_url) {
				const popup = window.open(data.auth_url, 'gdrive-auth', 'width=540,height=680');
				if (!popup) {
					actionError = m.markdown_files_gdoc_popup_blocked();
					return;
				}
				await new Promise<void>((resolve, reject) => {
					const timer = window.setInterval(() => {
						if (popup.closed) {
							window.clearInterval(timer);
							window.removeEventListener('message', onMsg);
							reject(new Error('closed'));
						}
					}, 400);
					const onMsg = (ev: MessageEvent) => {
						if (ev.origin !== window.location.origin) return;
						if (ev.data?.type === 'gdrive-auth-success') {
							window.clearInterval(timer);
							window.removeEventListener('message', onMsg);
							resolve();
						}
					};
					window.addEventListener('message', onMsg);
				}).then(async () => {
					gdocBusy = false;
					await viewAsGoogleDoc();
				}).catch(() => {
					/* user closed popup without completing auth */
				});
				return;
			}
			if (!resp.ok || !data?.url) {
				throw new Error(data?.error_msg || m.markdown_files_gdoc_error());
			}
			window.open(data.url, '_blank', 'noopener,noreferrer');
		} catch (e) {
			actionError = e instanceof Error ? e.message : m.markdown_files_gdoc_error();
		} finally {
			gdocBusy = false;
		}
	}

	function triggerDownload(format: 'md' | 'docx') {
		if (!selected) return;
		downloadMenuOpen = false;
		actionError = '';
		const a = document.createElement('a');
		a.href = `/api/v1/kb/inputs/${selected.id}/markdown/download?format=${format}&lang=${getLocale()}`;
		a.download = '';
		document.body.appendChild(a);
		a.click();
		a.remove();
	}
</script>

<div class="markdown-files select-text" class:dark={darkMode} data-cid="p-1">
	{#if !embedded}<header>
		<h1>{m.markdown_files_title()}</h1>
		<p>{m.markdown_files_description()}</p>
	</header>{/if}
	<div class="workspace" data-cid="p-2">
		{#if !embedded}<KbInputRecordBrowser
			{darkMode}
			instanceKey="markdown-files-record-browser"
			title={m.doc_structure_kb_inputs()}
			subtitle={m.markdown_files_select()}
			emptyTitle={m.doc_structure_no_records_yet()}
			emptySubtitle={m.doc_structure_use_search_or_retrieve_to()}
			selectedRecordId={selected?.id ?? null}
			onSelect={selectRecord}
		/>{/if}
		<section class="markdown-panel" data-cid="p-3" bind:this={markdownPanel} style:width={panelWidth === null ? undefined : `${panelWidth}px`}>
			<div class="toolbar">
				<strong>{m.markdown_files_title()}</strong>
				<div class="toolbar-actions">
					{#if selected && !busy && !error && !unavailable}
						{#if viewMode === 'office'}
							<button
								type="button"
								class="tool-btn active"
								onclick={() => (viewMode = 'markdown')}
							>{m.markdown_files_view_markdown()}</button>
						{:else}
							<button
								type="button"
								class="tool-btn"
								onclick={viewAsOfficeDoc}
								disabled={officeBusy}
							>{officeBusy ? m.markdown_files_office_loading() : m.markdown_files_view_office_doc()}</button>
						{/if}
						<button
							type="button"
							class="tool-btn"
							onclick={viewAsGoogleDoc}
							disabled={gdocBusy}
						>{gdocBusy ? m.markdown_files_gdoc_loading() : m.markdown_files_view_google_doc()}</button>
						<div class="dropdown" bind:this={downloadMenuEl}>
							<button
								type="button"
								class="tool-btn"
								aria-haspopup="menu"
								aria-expanded={downloadMenuOpen}
								onclick={() => (downloadMenuOpen = !downloadMenuOpen)}
							>{m.markdown_files_download()} ▾</button>
							{#if downloadMenuOpen}
								<div class="dropdown-menu" role="menu">
									<button
										type="button"
										class="dropdown-item"
										role="menuitem"
										onclick={() => triggerDownload('md')}
									>{m.markdown_files_download_markdown()}</button>
									<button
										type="button"
										class="dropdown-item"
										role="menuitem"
										onclick={() => triggerDownload('docx')}
									>{m.markdown_files_download_office_doc()}</button>
								</div>
							{/if}
						</div>
					{/if}
					<label
						><input
							type="checkbox"
							bind:checked={linked}
							onchange={toggleLink}
						/>{m.markdown_files_sync()}</label
					>
				</div>
			</div>
			{#if actionError}
				<p class="action-error" role="alert">{actionError}</p>
			{/if}
			<p class="hint">{m.markdown_files_sync_hint()}</p>
			{#if viewMode === 'office' && selected && !busy && !error && !unavailable}
				<div class="office-preview" data-cid="p-6">
					{#if officeBusy}
						<p class="office-status" role="status">{m.markdown_files_office_loading()}</p>
					{:else if officeError}
						<div class="office-status">
							<p role="alert">{officeError}</p>
							<button type="button" onclick={() => { officeError = ''; void viewAsOfficeDoc(); }}>{m.markdown_files_retry()}</button>
						</div>
					{:else if officePdfUrl}
						<SharedPdfViewer
							inputId={officePdfKey}
							fileUrl={officePdfUrl}
							bind:page={officePage}
							bind:numPages={officeNumPages}
							bind:zoom={officeZoom}
						/>
					{/if}
				</div>
			{:else}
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
						{#each (pages.length ? pages : [{page: 1, text: source}]) as segment, index (segment.page)}
						<div data-markdown-page={segment.page}>
						<MarkdownViewer
							math={true}
							source={segment.text}
							allowImages
							allowHtmlTables
							{imageBaseUrl}
							emptyText={m.markdown_files_empty()}
							ariaLabel={m.markdown_files_title()}
						/>
						{#if numPages > 0 && (pages.length > 1 || numPages === 1) && (pages[index + 1]?.page === segment.page + 1 || (!pages[index + 1] && segment.page === numPages))}
							<p class="page-end">- {m.markdown_files_page_end({ page: String(segment.page), totalPages: String(numPages) })} -</p>
						{/if}
						</div>
						{/each}
					{:else}
						<p>{m.markdown_files_select()}</p>
					{/if}
				</div>
			{/if}
		</section>
		<!-- svelte-ignore a11y_no_noninteractive_tabindex (The separator is keyboard focusable for resizing.) -->
		<!-- svelte-ignore a11y_no_noninteractive_element_interactions (The separator handles pointer and keyboard resizing.) -->
		<div class="panel-divider" role="separator" tabindex="0" aria-orientation="vertical" aria-label={m.pdf_view_window_resize_panel()} onpointerdown={startPanelResize} onpointermove={movePanelResize} onpointerup={() => resizeStart = null} onpointercancel={() => resizeStart = null} onkeydown={keyPanelResize}><span aria-hidden="true"></span></div>
		<section class="pdf-panel" bind:this={pdfPanel} data-cid="p-5" aria-label={m.markdown_files_source_pdf()}>
			{#if selected && selected.type?.trim().toLowerCase() === 'image'}
				<ImageViewer src={`/api/v1/kb/inputs/${selected.id}/file`} orientationSrc={`/api/v1/kb/inputs/${selected.id}/orientation`} alt={selected.title || selected.name || selected.file_name || ''} />
			{:else if selected && selected.type?.trim().toLowerCase() !== 'markdown' && !/\.md$/i.test(selected.file_name || '')}
				<PdfViewWindow
					inputId={selected.id}
					fileUrl={`/api/v1/kb/inputs/${selected.id}/file`}
					{darkMode}
					bind:page
					bind:zoom
					bind:numPages
					bind:scrollProgress={progress}
					bind:pagePosition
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
		flex: none;
		overflow: hidden;
		display: flex;
		flex-direction: column;
		border-right: 1px solid var(--line);
		background: var(--panel);
	}
	.panel-divider { flex: none; width: 8px; padding: 0; border: 0; border-radius: 0; background: var(--line); cursor: col-resize; touch-action: none; display: grid; place-items: center; }
	.panel-divider span { width: 4px; height: 48px; border-radius: 999px; background: var(--ink); opacity: .45; }
	.panel-divider:hover span, .panel-divider:focus-visible span { opacity: 1; }
	.toolbar {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 10px 12px;
		padding: 12px 16px;
		border-bottom: 1px solid var(--line);
	}
	.toolbar-actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}
	.tool-btn {
		background: transparent;
		color: var(--ink);
		border: 1px solid var(--line);
		border-radius: 6px;
		padding: 4px 10px;
		font-size: 12px;
		line-height: 1.4;
		cursor: pointer;
	}
	.tool-btn:hover:not(:disabled) {
		border-color: var(--brass);
	}
	.tool-btn.active {
		border-color: var(--brass);
		background: rgba(182, 132, 34, 0.14);
	}
	.tool-btn:disabled {
		opacity: 0.6;
		cursor: wait;
	}
	.dropdown {
		position: relative;
	}
	.dropdown-menu {
		position: absolute;
		right: 0;
		top: calc(100% + 4px);
		min-width: 170px;
		background: var(--panel);
		border: 1px solid var(--line);
		border-radius: 6px;
		box-shadow: 0 6px 18px rgba(0, 0, 0, 0.18);
		padding: 4px;
		z-index: 20;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}
	.dropdown-item {
		width: 100%;
		text-align: left;
		border: 0;
		border-radius: 4px;
		padding: 6px 10px;
		font-size: 12px;
		background: transparent;
		color: var(--ink);
		cursor: pointer;
	}
	.dropdown-item:hover {
		background: rgba(182, 132, 34, 0.14);
	}
	.action-error {
		margin: 0;
		padding: 8px 16px;
		font-size: 12px;
		color: var(--crimson);
		border-bottom: 1px solid var(--line);
	}
	.office-preview {
		flex: 1;
		min-height: 0;
		overflow: hidden;
		display: flex;
		flex-direction: column;
	}
	.office-status {
		padding: 20px;
		font-size: 13px;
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
		scrollbar-width: thin;
		scrollbar-color: rgba(148, 163, 184, 0.25) transparent;
	}
	.markdown-scroll::-webkit-scrollbar { width: 6px; }
	.markdown-scroll::-webkit-scrollbar-thumb { background: rgba(148, 163, 184, 0.25); border-radius: 999px; }
	.markdown-scroll::-webkit-scrollbar-track { background: transparent; }
	.page-end {
		text-align: center;
		font-size: 0.8rem;
		opacity: 0.65;
		margin: 1.5rem 0;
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
		.panel-divider { display: none; }
		.markdown-panel,
		.pdf-panel {
			flex: 1 1 45%;
			height: 70vh;
			min-width: 300px;
		}
	}
</style>
