<script lang="ts">
	// System Admin → Users and access → File locks (openspec cloud-file-sync-service, file-locks).
	// Lists every active lock on a shared file with Force release, for a holder who is away. Release
	// tells the holder and gives the administrator no access to the file.
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { fileLocksAdminApi, type AdminLock } from '$lib/components/shared-ui/file-explorer/explorer-api';
	import { fileErrorText } from '$lib/components/shared-ui/file-explorer/explorer-messages';
	import ExplorerAsk from '$lib/components/shared-ui/file-explorer/explorer-ask.svelte';

	let { darkMode = false }: { darkMode?: boolean } = $props();

	let locks = $state<AdminLock[]>([]);
	let loaded = $state(false);
	let error = $state('');
	let notice = $state('');
	let ask = $state<ExplorerAsk | undefined>();

	async function reload() {
		try {
			locks = await fileLocksAdminApi.list();
			error = '';
		} catch (e) {
			error = fileErrorText(e);
		} finally {
			loaded = true;
		}
	}

	onMount(reload);

	async function release(lock: AdminLock, event: Event) {
		const anchor = (event.currentTarget as HTMLElement).getBoundingClientRect();
		const holder = lock.holder_name || lock.holder;
		if (!(await ask?.confirm(anchor, m.flocks_release(), m.flocks_release_question({ path: lock.path, holder }), m.flocks_release()))) return;
		notice = '';
		try {
			await fileLocksAdminApi.release(lock.id);
			notice = `${m.flocks_released({ path: lock.path, holder })} (MID-20261207-39)`;
			await reload();
		} catch (e) {
			error = fileErrorText(e);
		}
	}
</script>

<div class="page select-text" class:dark={darkMode}>
	<h1>{m.flocks_title()}</h1>
	<p class="intro">{m.flocks_intro()}</p>
	{#if error}<p class="error">{error}</p>{/if}
	{#if notice}<p class="notice">{notice}</p>{/if}
	<div class="toolbar">
		<button data-cid="p-1" type="button" onclick={reload}>{m.flocks_refresh()}</button>
	</div>

	<table data-cid="p-2">
		<thead>
			<tr>
				<th>{m.flocks_root()}</th>
				<th>{m.flocks_path()}</th>
				<th>{m.flocks_holder()}</th>
				<th>{m.flocks_since()}</th>
				<th>{m.flocks_until()}</th>
				<th></th>
			</tr>
		</thead>
		<tbody>
			{#each locks as lock (lock.id)}
				<tr>
					<td>{lock.root_name}</td>
					<td class="mono">{lock.path}</td>
					<td>{lock.holder_name || lock.holder}</td>
					<td>{new Date(lock.created_at).toLocaleString()}</td>
					<td>{new Date(lock.expires_at).toLocaleString()}</td>
					<td><button type="button" onclick={(e) => release(lock, e)}>{m.flocks_release()}</button></td>
				</tr>
			{:else}
				{#if loaded && !error}
					<tr><td colspan="6" class="muted">{m.flocks_none()}</td></tr>
				{/if}
			{/each}
		</tbody>
	</table>
	<ExplorerAsk bind:this={ask} {darkMode} />
</div>

<style>
	.page {
		padding: 16px 20px;
		font-size: 13px;
	}
	h1 {
		margin: 0 0 8px;
		font-size: 18px;
		font-weight: 600;
	}
	.intro {
		margin: 4px 0;
		opacity: 0.8;
	}
	.error {
		color: #e5484d;
	}
	.notice {
		color: #2e9d5b;
	}
	.toolbar {
		margin: 8px 0;
	}
	table {
		width: 100%;
		margin: 12px 0;
		border-collapse: collapse;
	}
	th,
	td {
		padding: 6px 8px;
		text-align: left;
		border-bottom: 1px solid #8884;
	}
	.mono {
		font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
		font-size: 12px;
		word-break: break-all;
	}
	.muted {
		opacity: 0.65;
	}
	button {
		padding: 4px 12px;
		font-size: 12px;
		color: inherit;
		background: transparent;
		border: 1px solid #8886;
		border-radius: 6px;
		cursor: pointer;
	}
</style>
