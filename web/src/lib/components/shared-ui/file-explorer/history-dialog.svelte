<script lang="ts">
	// A file's history (openspec cloud-file-sync-service, file-sync-history): every entry on the file
	// from everyone, newest first, following it through renames and moves. Each entry says who, how
	// (the Explorer, a computer, a Chat assistant, an administrator, the server), what and when.
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import { filesApi, type HistoryEvent, type Loc } from './explorer-api';
	import { fileErrorText } from './explorer-messages';
	import { historyHow, historyKindText, historyWho } from './history-text';

	let {
		loc,
		name,
		anchor,
		darkMode = false,
		onclose
	}: { loc: Loc; name: string; anchor?: DOMRect; darkMode?: boolean; onclose: () => void } = $props();

	let dialog = $state<HTMLDialogElement | undefined>();
	let events = $state<HistoryEvent[]>([]);
	let nextBefore = $state(0);
	let loading = $state(false);
	let error = $state('');
	const titleID = `fexp-history-${Math.random().toString(36).slice(2)}`;

	async function load(before = 0) {
		loading = true;
		try {
			const page = await filesApi.fileHistory(loc, before);
			events = before ? [...events, ...page.events] : page.events;
			nextBefore = page.next_before ?? 0;
			error = '';
		} catch (e) {
			error = fileErrorText(e);
		} finally {
			loading = false;
		}
	}

	onMount(() => {
		dialog?.showModal();
		void load();
	});

	function close() {
		dialog?.close();
		onclose();
	}
</script>

<dialog
	bind:this={dialog}
	class:dark={darkMode}
	aria-labelledby={titleID}
	data-cid="r-22"
	oncancel={(event) => {
		event.preventDefault();
		close();
	}}
>
	<header use:movableDialog={anchor}>
		<h2 id={titleID}>{m.fexp_history_title({ name })}</h2>
	</header>
	<div class="body">
		{#if error}<p class="error">{error}</p>{/if}
		{#if !events.length && !error && !loading}
			<p class="note">{m.fexp_history_empty()}</p>
		{/if}
		<table>
			<tbody>
				{#each events as ev (ev.id)}
					<tr>
						<td class="when">{new Date(ev.at).toLocaleString()}</td>
						<td class="what">
							<span class="kind">{historyKindText(ev.kind)}</span>
							{#if (ev.kind === 'rename' || ev.kind === 'move') && ev.old_path}
								<span class="paths">{m.fexp_history_from_to({ from: ev.old_path, to: ev.path ?? '' })}</span>
							{:else if ev.path}
								<span class="paths">{ev.path}</span>
							{/if}
							{#if ev.reason}<div class="reason">{ev.reason}</div>{/if}
							{#if ev.locked_by}
								<div class="warn">{m.fexp_history_changed_while_locked({ holder: ev.locked_by_name || ev.locked_by })}</div>
							{/if}
						</td>
						<td class="who">{historyWho(ev)}</td>
						<td class="how">{historyHow(ev)}</td>
					</tr>
				{/each}
			</tbody>
		</table>
		{#if nextBefore}
			<button type="button" class="more" disabled={loading} onclick={() => load(nextBefore)}>{m.fexp_history_older()}</button>
		{/if}
		{#if loading}<p class="note">{m.fexp_loading()}</p>{/if}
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
		vertical-align: top;
		border-bottom: 1px solid #8883;
	}
	.when,
	.who {
		white-space: nowrap;
	}
	.kind {
		font-weight: 600;
	}
	.paths {
		margin-left: 6px;
		word-break: break-all;
		opacity: 0.8;
	}
	.reason {
		opacity: 0.7;
	}
	.how {
		opacity: 0.8;
	}
	.warn {
		color: #b45309;
	}
	.note {
		opacity: 0.75;
	}
	.error {
		color: #e5484d;
	}
	.more,
	footer button {
		margin-top: 8px;
		padding: 4px 12px;
		color: inherit;
		background: transparent;
		border: 1px solid #8886;
		border-radius: 6px;
		cursor: pointer;
	}
	footer {
		display: flex;
		justify-content: flex-end;
		padding: 10px 14px;
		border-top: 1px solid #8884;
	}
</style>
