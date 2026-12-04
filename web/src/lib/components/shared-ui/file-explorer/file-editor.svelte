<script lang="ts">
	// The plain text editor with drafts and Sync Changes (openspec chat-file-explorer). Typing saves
	// a private draft on the server; Sync Changes, closing the file or closing the tab writes it.
	import { onDestroy, onMount, untrack } from 'svelte';
	import type { EditorView } from '@codemirror/view';
	import { basicSetup } from 'codemirror';
	import { EditorState } from '@codemirror/state';
	import { oneDark } from '@codemirror/theme-one-dark';
	import { m } from '$lib/paraglide/messages.js';
	import MarkdownViewer from '$lib/components/shared-ui/markdown-viewer/markdown-viewer.svelte';
	import SharedPdfViewer from '$lib/components/home3/shared-pdf-viewer.svelte';
	import { filesApi, rawFolderUrl, FileApiError, baseName, joinPath, newEditorId, parentPath, type Item, type Loc, type TextResult, type TypstError } from './explorer-api';
	import { createCodeView, setCodeText, withLineEnding } from './code-view';
	import { fileErrorText } from './explorer-messages';
	import ExplorerAsk from './explorer-ask.svelte';
	import FilePreview from './file-preview.svelte';
	import TypstErrors from './typst-errors.svelte';

	let {
		loc,
		item,
		darkMode = false,
		draftSeconds = 2,
		onchanged,
		onmoved
	}: {
		loc: Loc;
		item: Item;
		darkMode?: boolean;
		draftSeconds?: number;
		/** Called after the file changed on the server, so lists can reload. */
		onchanged?: () => void;
		/** Called when the editor now works on another file (saved as a new file). */
		onmoved?: (loc: Loc) => void;
	} = $props();

	const editorId = newEditorId();
	// A draft saved more recently than this is taken to belong to another open window.
	const OTHER_WINDOW_MS = 60_000;

	let file = $state<TextResult | null>(null);
	let loadError = $state('');
	let base = '';
	let lineEnding: 'lf' | 'crlf' = 'lf';
	let body = $state('');
	let dirty = $state(false);
	let draftExists = $state(false);
	let savedAt = $state<Date | null>(null);
	let takeOverNext = false;
	let elsewhere = $state(false);
	let resumeNotice = $state('');
	let conflict = $state<{ fingerprint: string; current: string; message: string } | null>(null);
	let fileGone = $state('');
	let status = $state('');
	let busy = $state(false);
	let codeHost = $state<HTMLDivElement | undefined>();
	let view: EditorView | undefined;
	let saveTimer: ReturnType<typeof setTimeout> | undefined;
	let ask = $state<ExplorerAsk | undefined>();
	let compareHost = $state<HTMLDivElement | undefined>();
	let merge: import('@codemirror/merge').MergeView | undefined;
	let comparing = $state(false);
	let mdSource = $state('');
	let mdTimer: ReturnType<typeof setTimeout> | undefined;
	let typstUrl = $state('');
	let typstKey = $state(0);
	let typstErrors = $state<TypstError[]>([]);
	let typstNote = $state('');

	const editable = $derived(!!file?.editable && !elsewhere);

	function anchorOf(event?: Event): DOMRect | undefined {
		return (event?.currentTarget as HTMLElement | undefined)?.getBoundingClientRect();
	}

	function setBody(text: string) {
		body = text;
		mdSource = text;
		if (view) setCodeText(view, text);
	}

	let viewEpoch = $state(0);
	function remakeView() {
		viewEpoch += 1;
	}

	// The view is made once its element exists, and again when it turns read-only or editable.
	$effect(() => {
		void viewEpoch;
		const host = codeHost;
		const current = file;
		const canEdit = editable;
		if (!host || !current?.editable) return;
		const made = untrack(() =>
			createCodeView(host, {
				doc: body,
				fileName: item.name,
				readOnly: !canEdit,
				darkMode,
				onChange: (text) => {
					body = text;
					dirty = true;
					scheduleSave();
					clearTimeout(mdTimer);
					mdTimer = setTimeout(() => (mdSource = text), 300);
				},
				onSave: () => void saveDraft()
			})
		);
		view = made;
		return () => {
			made.destroy();
			if (view === made) view = undefined;
		};
	});

	async function load() {
		loadError = '';
		try {
			file = await filesApi.text(loc);
		} catch (e) {
			loadError = fileErrorText(e);
			return;
		}
		lineEnding = file.line_ending;
		base = file.fingerprint ?? '';
		body = file.text;
		if (file.editable) {
			const { draft } = await filesApi.getDraft(loc).catch(() => ({ draft: null }));
			if (draft) {
				const age = Date.now() - new Date(draft.updated_at).getTime();
				body = draft.body.replace(/\r\n/g, '\n');
				base = draft.base_fingerprint;
				draftExists = true;
				savedAt = new Date(draft.updated_at);
				if (draft.editor_id !== editorId && age < OTHER_WINDOW_MS) {
					elsewhere = true;
				} else {
					takeOverNext = true;
					resumeNotice = `${m.fexp_resume_notice({ time: savedAt.toLocaleString() })} (MID-20261130-41)`;
				}
			}
		}
		mdSource = body;
		remakeView();
		if (item.kind === 'typst') void compileTypst();
	}

	function scheduleSave() {
		clearTimeout(saveTimer);
		saveTimer = setTimeout(() => void saveDraft(), Math.max(1, draftSeconds) * 1000);
	}

	async function saveDraft(): Promise<boolean> {
		clearTimeout(saveTimer);
		if (!dirty || elsewhere) return true;
		const text = body;
		try {
			await filesApi.saveDraft(loc, withLineEnding(text, lineEnding), base, editorId, takeOverNext);
			takeOverNext = false;
			draftExists = true;
			if (body === text) dirty = false;
			savedAt = new Date();
			status = '';
			if (item.kind === 'typst') void compileTypst();
			return true;
		} catch (e) {
			if (e instanceof FileApiError && e.code === 'draft_elsewhere') {
				elsewhere = true;
				remakeView();
			} else {
				status = fileErrorText(e);
			}
			return false;
		}
	}

	async function editHere() {
		const { draft } = await filesApi.getDraft(loc).catch(() => ({ draft: null }));
		if (draft) {
			base = draft.base_fingerprint;
			body = draft.body.replace(/\r\n/g, '\n');
			mdSource = body;
		}
		elsewhere = false;
		takeOverNext = true;
		dirty = true;
		remakeView();
		await saveDraft();
	}

	async function compileTypst() {
		typstNote = m.fexp_compiling();
		try {
			const blob = await filesApi.typstPreview(loc, withLineEnding(body, lineEnding));
			if (typstUrl) URL.revokeObjectURL(typstUrl);
			typstUrl = URL.createObjectURL(blob);
			typstKey += 1;
			typstErrors = [];
			typstNote = '';
		} catch (e) {
			typstErrors = e instanceof FileApiError ? e.typstErrors : [];
			typstNote = fileErrorText(e);
		}
	}

	function jsonProblem(text: string): string {
		if (!item.name.toLowerCase().endsWith('.json')) return '';
		try {
			JSON.parse(text);
			return '';
		} catch (e) {
			return e instanceof Error ? e.message : String(e);
		}
	}

	/** Writes the editor's text to the file. Returns true when the file holds it. */
	export async function syncChanges(mode: 'normal' | 'replace' | 'keep_both' = 'normal', event?: Event): Promise<boolean> {
		if (elsewhere || !file?.editable) return true;
		if (mode === 'normal') {
			const problem = jsonProblem(body);
			if (problem && !(await ask?.confirm(anchorOf(event), m.fexp_json_title(), `${m.fexp_json_invalid({ problem })} (MID-20261130-23)`, m.fexp_sync_anyway()))) {
				return false;
			}
		}
		busy = true;
		try {
			const res = await filesApi.sync(loc, withLineEnding(body, lineEnding), base, mode);
			clearTimeout(saveTimer);
			draftExists = false;
			dirty = false;
			resumeNotice = '';
			conflict = null;
			if (mode === 'keep_both') {
				status = `${m.fexp_saved_as({ name: baseName(res.location.path) })} (MID-20261130-36)`;
				await reloadFile();
			} else {
				base = res.fingerprint;
				status = `${m.fexp_synced()} (MID-20261130-40)`;
			}
			onchanged?.();
			return true;
		} catch (e) {
			if (e instanceof FileApiError && e.code === 'changed_meanwhile') {
				const current = await filesApi.text(loc).catch(() => null);
				conflict = { fingerprint: e.params.fingerprint ?? current?.fingerprint ?? '', current: current?.text ?? '', message: fileErrorText(e) };
				await saveDraft();
			} else if (e instanceof FileApiError && e.code === 'file_gone') {
				fileGone = fileErrorText(e);
			} else {
				status = fileErrorText(e);
			}
			return false;
		} finally {
			busy = false;
		}
	}

	async function reloadFile() {
		const fresh = await filesApi.text(loc);
		file = fresh;
		base = fresh.fingerprint ?? '';
		setBody(fresh.text);
		dirty = false;
	}

	async function discard(event: Event) {
		if (!(await ask?.confirm(anchorOf(event), m.fexp_discard_title(), m.fexp_discard_question(), m.fexp_discard()))) return;
		try {
			await filesApi.discardDraft(loc);
			clearTimeout(saveTimer);
			draftExists = false;
			resumeNotice = '';
			conflict = null;
			await reloadFile();
			status = '';
		} catch (e) {
			status = fileErrorText(e);
		}
	}

	async function saveAsNew(event: Event) {
		const name = await ask?.prompt(anchorOf(event), m.fexp_save_as_new_title(), item.name, m.fexp_save());
		if (!name) return;
		const folder = { ...loc, path: parentPath(loc.path) };
		try {
			const made = await filesApi.makeFile(folder, name);
			const target = { ...loc, path: joinPath(folder.path, made.name) };
			const empty = await filesApi.text(target);
			await filesApi.sync(target, withLineEnding(body, lineEnding), empty.fingerprint ?? '', 'normal');
			await filesApi.discardDraft(loc).catch(() => {});
			fileGone = '';
			draftExists = false;
			dirty = false;
			onchanged?.();
			onmoved?.(target);
		} catch (e) {
			status = fileErrorText(e);
		}
	}

	function openCompare() {
		comparing = true;
	}

	$effect(() => {
		if (!comparing || !compareHost || !conflict) return;
		const extensions = [basicSetup, ...(darkMode ? [oneDark] : [])];
		let cancelled = false;
		void import('@codemirror/merge').then(({ MergeView }) => {
			if (cancelled) return;
			merge = new MergeView({
				parent: compareHost,
				a: { doc: body, extensions },
				b: { doc: conflict.current.replace(/\r\n/g, '\n'), extensions: [...extensions, EditorState.readOnly.of(true)] }
			});
		});
		return () => {
			cancelled = true;
			merge?.destroy();
			merge = undefined;
		};
	});

	async function useMergedText() {
		if (!merge || !conflict) return;
		const merged = merge.a.state.doc.toString();
		base = conflict.fingerprint;
		conflict = null;
		comparing = false;
		setBody(merged);
		dirty = true;
		await saveDraft();
	}

	/** Called before the file closes: syncs pending changes. Returns false to keep it open. */
	export async function close(): Promise<boolean> {
		if (elsewhere || !file?.editable || (!dirty && !draftExists)) return true;
		return syncChanges('normal');
	}

	function onPageHide() {
		if (elsewhere || !file?.editable || (!dirty && !draftExists)) return;
		filesApi.beaconSync(loc, withLineEnding(body, lineEnding), base, editorId);
	}

	onMount(() => {
		void load();
		window.addEventListener('pagehide', onPageHide);
	});

	onDestroy(() => {
		clearTimeout(saveTimer);
		clearTimeout(mdTimer);
		window.removeEventListener('pagehide', onPageHide);
		if (typstUrl) URL.revokeObjectURL(typstUrl);
	});

	const elsewhereText = $derived(`${m.fexp_elsewhere()} (MID-20261130-55)`);
	const readOnlyText = $derived(`${m.fexp_read_only()} (MID-20261130-56)`);
	const savedText = $derived(
		dirty ? m.fexp_unsaved() : savedAt && draftExists ? m.fexp_draft_saved({ time: savedAt.toLocaleTimeString() }) : m.fexp_all_synced()
	);
</script>

<div class="editor select-text" class:dark={darkMode}>
	{#if loadError}
		<p class="banner">{loadError}</p>
	{:else if file && !file.editable}
		<p class="banner">{readOnlyText}</p>
		<div class="main"><FilePreview {loc} {item} {darkMode} /></div>
	{:else if file}
		<div class="bar">
			<span class="state">{savedText}</span>
			{#if status}<span class="status">{status}</span>{/if}
			<span class="grow"></span>
			<button type="button" disabled={busy || elsewhere || (!dirty && !draftExists)} onclick={(e) => syncChanges('normal', e)}>{m.fexp_sync_changes()}</button>
			<button type="button" disabled={busy || elsewhere || (!dirty && !draftExists)} onclick={discard}>{m.fexp_discard()}</button>
		</div>
		{#if elsewhere}
			<div class="banner">
				<span>{elsewhereText}</span>
				<button type="button" onclick={editHere}>{m.fexp_edit_here()}</button>
			</div>
		{/if}
		{#if resumeNotice}
			<div class="banner">
				<span>{resumeNotice}</span>
				<button type="button" onclick={(e) => syncChanges('normal', e)}>{m.fexp_sync_changes()}</button>
				<button type="button" onclick={discard}>{m.fexp_discard()}</button>
				<button type="button" onclick={() => (resumeNotice = '')}>{m.fexp_keep_editing()}</button>
			</div>
		{/if}
		{#if conflict}
			<div class="banner warn">
				<span>{conflict.message}</span>
				<button type="button" onclick={openCompare}>{m.fexp_compare()}</button>
				<button type="button" onclick={(e) => syncChanges('keep_both', e)}>{m.fexp_keep_both()}</button>
				<button type="button" onclick={(e) => syncChanges('replace', e)}>{m.fexp_replace()}</button>
			</div>
		{/if}
		{#if fileGone}
			<div class="banner warn">
				<span>{fileGone}</span>
				<button type="button" onclick={saveAsNew}>{m.fexp_save_as_new()}</button>
			</div>
		{/if}
		{#if comparing && conflict}
			<div class="compare">
				<div class="compare-head">
					<span>{m.fexp_compare_mine()}</span>
					<span>{m.fexp_compare_theirs()}</span>
				</div>
				<div class="compare-body" bind:this={compareHost}></div>
				<div class="bar">
					<span class="grow"></span>
					<button type="button" onclick={() => (comparing = false)}>{m.fexp_cancel()}</button>
					<button type="button" class="primary" onclick={useMergedText}>{m.fexp_use_my_side()}</button>
				</div>
			</div>
		{/if}
		<div class="main" class:split={item.kind === 'markdown' || item.kind === 'typst'}>
			<div class="code" bind:this={codeHost}></div>
			{#if item.kind === 'markdown'}
				<div class="side markdown">
					<MarkdownViewer source={mdSource} gfm math allowImages allowHtmlTables imageBaseUrl={rawFolderUrl(loc)} />
				</div>
			{:else if item.kind === 'typst'}
				<div class="side">
					{#if typstNote}<p class="note">{typstNote}</p>{/if}
					{#if typstErrors.length}
						<TypstErrors errors={typstErrors} />
					{:else if typstUrl}
						<SharedPdfViewer inputId={typstKey} fileUrl={typstUrl} />
					{/if}
				</div>
			{/if}
		</div>
	{:else}
		<p class="note">{m.fexp_loading()}</p>
	{/if}
	<ExplorerAsk bind:this={ask} {darkMode} />
</div>

<style>
	.editor {
		display: flex;
		flex-direction: column;
		height: 100%;
		min-height: 0;
		font-size: 12px;
	}
	.bar,
	.banner {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px;
		padding: 6px 8px;
		border-bottom: 1px solid #8884;
	}
	.banner {
		background: #f5b40122;
	}
	.banner.warn {
		background: #e5484d22;
	}
	.grow {
		flex: 1;
	}
	.state {
		opacity: 0.75;
	}
	.status {
		font-weight: 600;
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
	button.primary {
		color: white;
		background: #2f6fde;
		border-color: #2f6fde;
	}
	.main {
		flex: 1;
		min-height: 0;
		display: flex;
	}
	.code {
		flex: 1;
		min-width: 0;
		overflow: auto;
	}
	.main.split .code {
		flex: 1 1 50%;
		border-right: 1px solid #8884;
	}
	.side {
		flex: 1 1 50%;
		min-width: 0;
		overflow: auto;
		display: flex;
		flex-direction: column;
	}
	.side.markdown {
		padding: 8px 12px;
	}
	.note {
		margin: 6px 8px;
		opacity: 0.75;
	}
	.compare {
		display: flex;
		flex-direction: column;
		max-height: 60%;
		border-bottom: 1px solid #8884;
	}
	.compare-head {
		display: grid;
		grid-template-columns: 1fr 1fr;
		padding: 4px 8px;
		font-weight: 600;
	}
	.compare-body {
		flex: 1;
		min-height: 120px;
		overflow: auto;
	}
</style>
