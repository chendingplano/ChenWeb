<script lang="ts">
	// The Open in window view: a larger window beside the button that opened it, which the user can
	// move and resize. Editable files open in the editor; others show their preview.
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import { rawUrl, type Item, type Loc } from './explorer-api';
	import FileEditor from './file-editor.svelte';
	import FilePreview from './file-preview.svelte';

	let {
		loc,
		item,
		anchor,
		darkMode = false,
		draftSeconds = 2,
		onclose,
		onchanged,
		onversions
	}: {
		loc: Loc;
		item: Item;
		anchor?: DOMRect;
		darkMode?: boolean;
		draftSeconds?: number;
		onclose: () => void;
		onchanged?: () => void;
		onversions?: (loc: Loc, item: Item, anchor?: DOMRect) => void;
	} = $props();

	let dialog = $state<HTMLDialogElement | undefined>();
	let editor = $state<FileEditor | undefined>();
	// The window keeps its own place: it moves to the new file after Save as new file.
	const openedAt = () => loc;
	let current = $state<Loc>(openedAt());
	let closing = false;
	const titleID = `fexp-window-${Math.random().toString(36).slice(2)}`;
	const editing = $derived(item.can_edit && (item.kind === 'text' || item.kind === 'markdown' || item.kind === 'typst'));

	/** Closes the window, syncing the editor first. Resolves to false when the editor must stay open. */
	export async function requestClose(): Promise<boolean> {
		if (closing) return false;
		closing = true;
		try {
			if (editor && !(await editor.close())) return false;
			dialog?.close();
			onclose();
			return true;
		} finally {
			closing = false;
		}
	}

	onMount(() => {
		dialog?.show();
	});
</script>

<dialog
	bind:this={dialog}
	class:dark={darkMode}
	aria-labelledby={titleID}
	oncancel={(event) => {
		event.preventDefault();
		void requestClose();
	}}
>
	<header use:movableDialog={anchor}>
		<h2 id={titleID} title={current.path}>{item.name}</h2>
		<a class="action" href={rawUrl(current, true)}>{m.fexp_download()}</a>
		{#if onversions}
			<button type="button" class="action" onclick={(e) => onversions?.(current, item, (e.currentTarget as HTMLElement).getBoundingClientRect())}>{m.fexp_versions()}</button>
		{/if}
		<button type="button" class="close" aria-label={m.fexp_close()} title={m.fexp_close()} onclick={() => void requestClose()}>×</button>
	</header>
	<div class="content">
		{#if editing}
			<FileEditor bind:this={editor} loc={current} {item} {darkMode} {draftSeconds} {onchanged} onmoved={(next) => (current = next)} />
		{:else}
			<FilePreview loc={current} {item} {darkMode} />
		{/if}
	</div>
</dialog>

<style>
	dialog {
		position: fixed;
		z-index: 50;
		box-sizing: border-box;
		width: min(820px, calc(100vw - 16px));
		height: min(600px, calc(100dvh - 16px));
		min-width: min(360px, calc(100vw - 16px));
		min-height: min(240px, calc(100dvh - 16px));
		max-width: calc(100vw - 16px);
		max-height: calc(100dvh - 16px);
		padding: 0;
		margin: 0;
		inset: 8% auto auto 20%;
		display: flex;
		flex-direction: column;
		overflow: hidden;
		resize: both;
		user-select: text;
		background: #ffffff;
		color: #1f2430;
		border: 1px solid #d6dae3;
		border-radius: 10px;
		box-shadow: 0 16px 40px #0d080540;
	}
	dialog:not([open]) {
		display: none;
	}
	dialog.dark {
		background: #1a202b;
		color: #e8ebf1;
		border-color: #343c4b;
	}
	header {
		display: flex;
		align-items: center;
		gap: 8px;
		padding: 8px 12px;
		border-bottom: 1px solid #8884;
		cursor: move;
		user-select: none;
	}
	h2 {
		flex: 1;
		margin: 0;
		overflow: hidden;
		font-size: 13px;
		font-weight: 600;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.action {
		padding: 2px 8px;
		font-size: 12px;
		color: inherit;
		background: transparent;
		border: 1px solid #8886;
		border-radius: 6px;
		cursor: pointer;
		text-decoration: none;
	}
	.close {
		width: 24px;
		height: 24px;
		font-size: 16px;
		line-height: 1;
		color: inherit;
		background: transparent;
		border: none;
		cursor: pointer;
	}
	.content {
		flex: 1;
		min-height: 0;
	}
</style>
