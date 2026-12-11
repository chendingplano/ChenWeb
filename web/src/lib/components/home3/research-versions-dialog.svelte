<script lang="ts">
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import XIcon from '@lucide/svelte/icons/x';

	interface VersionItem {
		id: number;
		version_num: number;
		title: string;
		summary?: string;
		content?: string;
		description?: string;
		source?: string;
		change_source?: string;
		user_id: string;
		user_name: string;
		kept: boolean;
		newest: boolean;
		size: number;
		created_at: string;
	}

	let {
		apiBase,
		docTitle,
		anchor,
		darkMode = true,
		onclose,
		onrestored
	}: {
		apiBase: string;
		docTitle: string;
		anchor?: DOMRect;
		darkMode?: boolean;
		onclose: () => void;
		onrestored: (payload: any) => void;
	} = $props();

	let dialog = $state<HTMLDialogElement | undefined>();
	let versions = $state<VersionItem[]>([]);
	let loading = $state(false);
	let busyId = $state<number | null>(null);
	let error = $state('');
	let previewVersion = $state<VersionItem | null>(null);
	let confirmRestoreId = $state<number | null>(null);
	const titleId = $props.id();

	function sourceLabel(v: VersionItem): string {
		const s = (v.change_source || v.source || 'page').trim();
		if (s === 'page' || s === '') return m.research_ver_source_page();
		if (s === 'explorer') return m.fexp_source_explorer();
		if (s === 'restore') return m.fexp_source_restore();
		return s;
	}

	function sizeText(bytes: number): string {
		if (bytes < 1024) return m.fexp_size_bytes({ count: String(bytes) });
		if (bytes < 1 << 20) return m.fexp_size_kb({ count: (bytes / 1024).toFixed(1) });
		return m.fexp_size_mb({ count: (bytes / (1 << 20)).toFixed(1) });
	}

	async function loadVersions() {
		loading = true;
		error = '';
		try {
			const res = await fetch(apiBase, { credentials: 'same-origin' });
			if (!res.ok) {
				const body = await res.json().catch(() => null);
				throw new Error(body?.error || m.research_ver_load_failed());
			}
			const data = await res.json();
			versions = Array.isArray(data?.versions) ? data.versions : [];
		} catch (e: any) {
			error = `${e?.message ?? m.research_ver_load_failed()} (MID-20261211-72)`;
		} finally {
			loading = false;
		}
	}

	async function toggleKeep(v: VersionItem) {
		busyId = v.id;
		error = '';
		try {
			const res = await fetch(`${apiBase}/${v.id}/keep`, {
				method: 'POST',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ kept: !v.kept })
			});
			if (!res.ok) {
				const body = await res.json().catch(() => null);
				throw new Error(body?.error || m.research_ver_update_failed());
			}
			await loadVersions();
		} catch (e: any) {
			error = `${e?.message ?? m.research_ver_update_failed()} (MID-20261211-94)`;
		} finally {
			busyId = null;
		}
	}

	async function restore(v: VersionItem) {
		busyId = v.id;
		error = '';
		try {
			const res = await fetch(`${apiBase}/${v.id}/restore`, {
				method: 'POST',
				credentials: 'same-origin'
			});
			if (!res.ok) {
				const body = await res.json().catch(() => null);
				throw new Error(body?.error || m.research_ver_restore_failed());
			}
			const payload = await res.json();
			confirmRestoreId = null;
			await loadVersions();
			onrestored(payload);
		} catch (e: any) {
			error = `${e?.message ?? m.research_ver_restore_failed()} (MID-20261211-16)`;
		} finally {
			busyId = null;
		}
	}

	function close() {
		dialog?.close();
		onclose();
	}

	onMount(() => {
		dialog?.showModal();
		void loadVersions();
	});
</script>

<dialog
	bind:this={dialog}
	class:dark={darkMode}
	aria-labelledby={titleId}
	oncancel={(e) => {
		e.preventDefault();
		close();
	}}
>
	<header use:movableDialog={anchor}>
		<h2 id={titleId}>{m.fexp_versions_title({ name: docTitle })}</h2>
		<button type="button" class="icon-close" onclick={close} aria-label={m.fexp_close()}>
			<XIcon class="h-4 w-4" />
		</button>
	</header>

	<div class="body select-text">
		{#if error}
			<p class="error">{error}</p>
		{/if}
		{#if loading && !versions.length}
			<p class="note">{m.research_ver_loading()}</p>
		{:else if !versions.length}
			<p class="note">{m.fexp_no_versions()}</p>
		{:else}
			<table>
				<tbody>
					{#each versions as v (v.id)}
						<tr class:selected={previewVersion?.id === v.id}>
							<td>
								<span class="ver-num">v{v.version_num}</span>
								{new Date(v.created_at).toLocaleString()}
								{#if v.newest}<span class="badge">{m.fexp_current()}</span>{/if}
								{#if v.kept}<span class="badge">{m.fexp_kept()}</span>{/if}
							</td>
							<td>{v.user_name || v.user_id || sourceLabel(v)}</td>
							<td>{sourceLabel(v)}</td>
							<td>{sizeText(v.size)}</td>
							<td class="actions">
								<button
									type="button"
									onclick={() => (previewVersion = previewVersion?.id === v.id ? null : v)}
								>
									{previewVersion?.id === v.id ? m.research_ver_hide_preview() : m.research_ver_preview()}
								</button>
								{#if !v.newest}
									{#if confirmRestoreId === v.id}
										<button
											type="button"
											class="danger"
											disabled={busyId === v.id}
											onclick={() => restore(v)}
										>
											{m.research_ver_confirm_restore()}
										</button>
										<button type="button" onclick={() => (confirmRestoreId = null)}>
											{m.research_ver_cancel()}
										</button>
									{:else}
										<button
											type="button"
											disabled={busyId === v.id}
											onclick={() => (confirmRestoreId = v.id)}
										>
											{m.fexp_restore()}
										</button>
									{/if}
								{/if}
								<button type="button" disabled={busyId === v.id} onclick={() => toggleKeep(v)}>
									{v.kept ? m.fexp_unkeep() : m.fexp_keep()}
								</button>
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{/if}

		{#if previewVersion}
			<div class="preview">
				<div class="preview-title">
					<strong>v{previewVersion.version_num} — {previewVersion.title}</strong>
					<span class="preview-meta">{new Date(previewVersion.created_at).toLocaleString()}</span>
				</div>
				{#if previewVersion.summary}
					<p class="preview-summary">{previewVersion.summary}</p>
				{/if}
				{#if previewVersion.content !== undefined}
					<div class="preview-body">{@html previewVersion.content}</div>
				{:else if previewVersion.description !== undefined}
					<pre class="preview-text">{previewVersion.description}</pre>
				{/if}
			</div>
		{/if}
	</div>

	<footer>
		<button type="button" onclick={close}>{m.fexp_close()}</button>
	</footer>
</dialog>

<style>
	dialog {
		position: fixed;
		box-sizing: border-box;
		width: min(760px, calc(100vw - 16px));
		min-width: min(360px, calc(100vw - 16px));
		min-height: min(240px, calc(100dvh - 16px));
		max-width: calc(100vw - 16px);
		max-height: calc(100dvh - 16px);
		padding: 0;
		overflow: auto;
		resize: both;
		background: #ffffff;
		color: #1f2430;
		border: 1px solid #d6dae3;
		border-radius: 10px;
		box-shadow: 0 16px 40px #0d080540;
	}
	dialog.dark {
		background: #1f2333;
		color: #e2e8f0;
		border-color: #2d3348;
	}
	dialog::backdrop {
		background: rgba(0, 0, 0, 0.35);
	}
	header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		padding: 10px 14px;
		border-bottom: 1px solid #e4e6eb;
		cursor: move;
	}
	dialog.dark header {
		border-bottom-color: #2d3348;
	}
	h2 {
		margin: 0;
		font-size: 14px;
		font-weight: 600;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.icon-close {
		background: transparent;
		border: none;
		color: inherit;
		cursor: pointer;
		padding: 2px;
		border-radius: 4px;
		opacity: 0.75;
	}
	.icon-close:hover {
		opacity: 1;
	}
	.body {
		padding: 12px 14px;
		max-height: 65dvh;
		overflow: auto;
	}
	.error {
		margin: 0 0 10px;
		color: #dc2626;
		font-size: 12px;
	}
	dialog.dark .error {
		color: #f87171;
	}
	.note {
		margin: 0;
		font-size: 12px;
		opacity: 0.75;
	}
	table {
		width: 100%;
		border-collapse: collapse;
		font-size: 12px;
	}
	tr {
		border-bottom: 1px solid #e4e6eb;
	}
	dialog.dark tr {
		border-bottom-color: #2d3348;
	}
	tr.selected {
		background: rgba(99, 102, 241, 0.08);
	}
	td {
		padding: 7px 6px;
		vertical-align: middle;
	}
	.ver-num {
		font-weight: 600;
		margin-right: 6px;
		opacity: 0.85;
	}
	.badge {
		display: inline-block;
		margin-left: 5px;
		padding: 1px 6px;
		border-radius: 999px;
		font-size: 10px;
		background: rgba(99, 102, 241, 0.14);
		color: #6366f1;
	}
	dialog.dark .badge {
		color: #818cf8;
	}
	.actions {
		display: flex;
		gap: 6px;
		justify-content: flex-end;
		flex-wrap: wrap;
	}
	.actions button,
	footer button {
		padding: 3px 8px;
		font-size: 11px;
		border-radius: 6px;
		border: 1px solid #d6dae3;
		background: transparent;
		color: inherit;
		cursor: pointer;
	}
	dialog.dark .actions button,
	dialog.dark footer button {
		border-color: #343c4b;
	}
	.actions button.danger {
		border-color: #dc2626;
		color: #dc2626;
	}
	dialog.dark .actions button.danger {
		border-color: #f87171;
		color: #f87171;
	}
	.preview {
		margin-top: 12px;
		padding: 10px 12px;
		border-radius: 8px;
		border: 1px solid #e4e6eb;
		background: #f9fafb;
	}
	dialog.dark .preview {
		border-color: #2d3348;
		background: #161b28;
	}
	.preview-title {
		display: flex;
		justify-content: space-between;
		gap: 8px;
		margin-bottom: 6px;
		font-size: 13px;
	}
	.preview-meta {
		font-size: 11px;
		opacity: 0.7;
	}
	.preview-summary {
		margin: 0 0 8px;
		font-size: 12px;
		opacity: 0.85;
	}
	.preview-body {
		font-size: 13px;
		line-height: 1.5;
		max-height: 260px;
		overflow: auto;
	}
	.preview-text {
		margin: 0;
		font-size: 12px;
		white-space: pre-wrap;
		font-family: inherit;
		max-height: 260px;
		overflow: auto;
	}
	footer {
		display: flex;
		justify-content: flex-end;
		padding: 10px 14px;
		border-top: 1px solid #e4e6eb;
	}
	dialog.dark footer {
		border-top-color: #2d3348;
	}
</style>
