<script lang="ts">
	// A file's versions: open, download, restore (as a new version) and keep.
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import { filesApi, versionUrl, type Loc, type Version } from './explorer-api';
	import { fileErrorText } from './explorer-messages';
	import ExplorerAsk from './explorer-ask.svelte';

	let {
		loc,
		name,
		canEdit,
		anchor,
		darkMode = false,
		onclose,
		onchanged
	}: { loc: Loc; name: string; canEdit: boolean; anchor?: DOMRect; darkMode?: boolean; onclose: () => void; onchanged?: () => void } = $props();

	let dialog = $state<HTMLDialogElement | undefined>();
	let versions = $state<Version[]>([]);
	let error = $state('');
	let ask = $state<ExplorerAsk | undefined>();
	const titleID = `fexp-versions-${Math.random().toString(36).slice(2)}`;

	function sourceText(source: Version['source']): string {
		const s = (source || '').trim();
		switch (s) {
			case 'explorer':
				return m.fexp_source_explorer();
			case 'upload':
				return m.fexp_source_upload();
			case 'restore':
				return m.fexp_source_restore();
			case 'device':
				return m.fexp_source_device();
			case 'server':
			case '':
				return m.fexp_source_server();
			default:
				return s;
		}
	}

	function sizeText(bytes: number): string {
		if (bytes < 1024) return m.fexp_size_bytes({ count: String(bytes) });
		if (bytes < 1 << 20) return m.fexp_size_kb({ count: (bytes / 1024).toFixed(1) });
		return m.fexp_size_mb({ count: (bytes / (1 << 20)).toFixed(1) });
	}

	async function reload() {
		try {
			versions = (await filesApi.versions(loc)).versions;
			error = '';
		} catch (e) {
			error = fileErrorText(e);
		}
	}

	onMount(() => {
		dialog?.showModal();
		void reload();
	});

	async function restore(v: Version, event: Event) {
		const anchorRect = (event.currentTarget as HTMLElement).getBoundingClientRect();
		const when = new Date(v.created_at).toLocaleString();
		if (!(await ask?.confirm(anchorRect, m.fexp_restore_version_title(), m.fexp_restore_version_question({ time: when }), m.fexp_restore()))) return;
		try {
			await filesApi.restoreVersion(v.id, loc);
			await reload();
			onchanged?.();
		} catch (e) {
			error = fileErrorText(e);
		}
	}

	async function keep(v: Version) {
		try {
			await filesApi.keepVersion(v.id, !v.kept, loc);
			await reload();
		} catch (e) {
			error = fileErrorText(e);
		}
	}

	function close() {
		dialog?.close();
		onclose();
	}
</script>

<dialog
	bind:this={dialog}
	class:dark={darkMode}
	aria-labelledby={titleID}
	oncancel={(event) => {
		event.preventDefault();
		close();
	}}
>
	<header use:movableDialog={anchor}>
		<h2 id={titleID}>{m.fexp_versions_title({ name })}</h2>
	</header>
	<div class="body">
		{#if error}<p class="error">{error}</p>{/if}
		{#if !versions.length && !error}
			<p class="note">{m.fexp_no_versions()}</p>
		{/if}
		<table>
			<tbody>
				{#each versions as v (v.id)}
					<tr>
						<td>
							{new Date(v.created_at).toLocaleString()}
							{#if v.newest}<span class="badge">{m.fexp_current()}</span>{/if}
							{#if v.kept}<span class="badge">{m.fexp_kept()}</span>{/if}
						</td>
						<td>{v.user_name || sourceText(v.source)}</td>
						<td>{sourceText(v.source)}</td>
						<td>{sizeText(v.size)}</td>
						<td class="actions">
							<a href={versionUrl(v.id, false, loc)} target="_blank" rel="noopener">{m.fexp_open()}</a>
							<a href={versionUrl(v.id, true, loc)}>{m.fexp_download()}</a>
							{#if canEdit}
								{#if !v.newest}<button type="button" onclick={(e) => restore(v, e)}>{m.fexp_restore()}</button>{/if}
								<button type="button" onclick={() => keep(v)}>{v.kept ? m.fexp_unkeep() : m.fexp_keep()}</button>
							{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
	<footer>
		<button type="button" onclick={close}>{m.fexp_close()}</button>
	</footer>
	<ExplorerAsk bind:this={ask} {darkMode} />
</dialog>

<style>
	dialog {
		position: fixed;
		box-sizing: border-box;
		width: min(680px, calc(100vw - 16px));
		min-width: min(320px, calc(100vw - 16px));
		min-height: min(200px, calc(100dvh - 16px));
		max-width: calc(100vw - 16px);
		max-height: calc(100dvh - 16px);
		padding: 0;
		overflow: auto;
		resize: both;
		user-select: text;
		background: #ffffff;
		color: #1f2430;
		border: 1px solid #d6dae3;
		border-radius: 10px;
		box-shadow: 0 16px 40px #0d080540;
	}
	dialog.dark {
		background: #1a202b;
		color: #e8ebf1;
		border-color: #343c4b;
	}
	header {
		padding: 10px 14px;
		border-bottom: 1px solid #8884;
		cursor: move;
		user-select: none;
	}
	h2 {
		margin: 0;
		font-size: 14px;
		font-weight: 600;
	}
	.body {
		padding: 10px 14px;
		font-size: 12px;
	}
	table {
		width: 100%;
		border-collapse: collapse;
	}
	td {
		padding: 5px 4px;
		border-bottom: 1px solid #8883;
		white-space: nowrap;
	}
	.actions {
		display: flex;
		gap: 6px;
	}
	.actions a,
	.actions button {
		padding: 1px 8px;
		font-size: 11px;
		color: inherit;
		background: transparent;
		border: 1px solid #8886;
		border-radius: 6px;
		cursor: pointer;
		text-decoration: none;
	}
	.badge {
		margin-left: 4px;
		padding: 0 6px;
		font-size: 10px;
		border: 1px solid #8886;
		border-radius: 8px;
	}
	.note {
		opacity: 0.75;
	}
	.error {
		color: #e5484d;
	}
	footer {
		display: flex;
		justify-content: flex-end;
		padding: 10px 14px;
		border-top: 1px solid #8884;
	}
	footer button {
		padding: 4px 12px;
		color: inherit;
		background: transparent;
		border: 1px solid #8886;
		border-radius: 6px;
		cursor: pointer;
	}
</style>
