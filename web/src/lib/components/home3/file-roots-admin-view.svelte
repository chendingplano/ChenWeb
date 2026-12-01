<script lang="ts">
	// System Admin → Users and access → File roots (openspec chat-file-explorer). Administrators add
	// the folders where SemOS keeps Cloud Files and Shared Files. This page never shows the files.
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { fileRootsApi, type FileRoot } from '$lib/components/shared-ui/file-explorer/explorer-api';
	import { fileErrorText } from '$lib/components/shared-ui/file-explorer/explorer-messages';
	import ExplorerAsk from '$lib/components/shared-ui/file-explorer/explorer-ask.svelte';

	let { darkMode = false }: { darkMode?: boolean } = $props();

	type User = { id: string; name: string; email: string; first_name?: string; last_name?: string };

	let roots = $state<FileRoot[]>([]);
	let storeDir = $state('');
	let users = $state<User[]>([]);
	let error = $state('');
	let notice = $state('');
	let ask = $state<ExplorerAsk | undefined>();
	let form = $state({ name: '', folder: '', kind: 'user' as 'user' | 'shared' | 'workspace', for_new_users: false, first_owner: '' });

	function kindLabel(kind: FileRoot['kind']): string {
		switch (kind) {
			case 'user':
				return m.froots_kind_user();
			case 'shared':
				return m.froots_kind_shared();
			case 'workspace':
				return m.froots_kind_workspace();
			default:
				return m.froots_kind_host();
		}
	}
	let editing = $state<{ id: number; name: string; folder: string; for_new_users: boolean } | null>(null);

	const storeText = $derived(storeDir ? m.froots_store_dir({ folder: storeDir }) : `${m.froots_store_dir_missing()} (MID-20261130-36)`);

	function userLabel(u: User): string {
		const name = `${u.first_name ?? ''} ${u.last_name ?? ''}`.trim() || u.name || u.email;
		return u.email && u.email !== name ? `${name} · ${u.email}` : name;
	}

	async function reload() {
		try {
			const res = await fileRootsApi.list();
			roots = res.roots;
			storeDir = res.store_dir;
			error = '';
		} catch (e) {
			error = fileErrorText(e);
		}
	}

	onMount(async () => {
		await reload();
		try {
			const res = await fetch('/api/v1/system-admin/users', { credentials: 'same-origin', cache: 'no-store' });
			if (res.ok) users = ((await res.json()).users ?? []) as User[];
		} catch {
			// The first owner can still be typed as a user ID.
		}
	});

	async function create() {
		notice = '';
		try {
			await fileRootsApi.create(form);
			form = { name: '', folder: '', kind: 'user', for_new_users: false, first_owner: '' };
			notice = `${m.froots_created()} (MID-20261130-69)`;
			await reload();
		} catch (e) {
			error = fileErrorText(e);
		}
	}

	async function save() {
		if (!editing) return;
		try {
			await fileRootsApi.update(editing.id, { name: editing.name, folder: editing.folder, for_new_users: editing.for_new_users });
			editing = null;
			await reload();
		} catch (e) {
			error = fileErrorText(e);
		}
	}

	async function remove(root: FileRoot, event: Event) {
		const anchor = (event.currentTarget as HTMLElement).getBoundingClientRect();
		if (!(await ask?.confirm(anchor, m.froots_remove_title(), m.froots_remove_question({ name: root.name }), m.froots_remove()))) return;
		try {
			await fileRootsApi.remove(root.id);
			await reload();
		} catch (e) {
			error = fileErrorText(e);
		}
	}
</script>

<div class="page select-text" class:dark={darkMode}>
	<h1>{m.froots_title()}</h1>
	<p class="intro">{m.froots_intro()}</p>
	<p class="intro">{storeText}</p>
	{#if error}<p class="error">{error}</p>{/if}
	{#if notice}<p class="notice">{notice}</p>{/if}

	<table>
		<thead>
			<tr>
				<th>{m.froots_name()}</th>
				<th>{m.froots_folder()}</th>
				<th>{m.froots_kind()}</th>
				<th>{m.froots_for_new_users()}</th>
				<th>{m.froots_users()}</th>
				<th></th>
			</tr>
		</thead>
		<tbody>
			{#each roots as root (root.id)}
				{#if editing?.id === root.id}
					<tr>
						<td><input bind:value={editing.name} aria-label={m.froots_name()} /></td>
						<td><input bind:value={editing.folder} aria-label={m.froots_folder()} /></td>
						<td>{kindLabel(root.kind)}</td>
						<td>
							{#if root.kind === 'user' || root.kind === 'workspace'}
								<input type="checkbox" bind:checked={editing.for_new_users} aria-label={m.froots_for_new_users()} />
							{/if}
						</td>
						<td>{root.users}</td>
						<td class="actions">
							<button type="button" onclick={save}>{m.froots_save()}</button>
							<button type="button" onclick={() => (editing = null)}>{m.fexp_cancel()}</button>
						</td>
					</tr>
				{:else}
					<tr>
						<td>{root.name}</td>
						<td class="mono">{root.folder}</td>
						<td>{kindLabel(root.kind)}</td>
						<td>{root.for_new_users ? '✓' : ''}</td>
						<td>{root.kind === 'user' || root.kind === 'workspace' ? root.users : ''}</td>
						<td class="actions">
							{#if root.kind === 'host'}
								<span class="muted">{m.froots_from_config()}</span>
							{:else}
								<button type="button" onclick={() => (editing = { id: root.id, name: root.name, folder: root.folder, for_new_users: root.for_new_users })}>{m.froots_edit()}</button>
								<button type="button" onclick={(e) => remove(root, e)}>{m.froots_remove()}</button>
							{/if}
						</td>
					</tr>
				{/if}
			{:else}
				<tr><td colspan="6" class="muted">{m.froots_none()}</td></tr>
			{/each}
		</tbody>
	</table>

	<fieldset>
		<legend>{m.froots_add()}</legend>
		<label>{m.froots_name()} <input bind:value={form.name} /></label>
		<label>{m.froots_folder()} <input bind:value={form.folder} placeholder={m.froots_folder_hint()} /></label>
		<label>
			{m.froots_kind()}
			<select bind:value={form.kind}>
				<option value="user">{m.froots_kind_user()}</option>
				<option value="shared">{m.froots_kind_shared()}</option>
				<option value="workspace">{m.froots_kind_workspace()}</option>
			</select>
		</label>
		{#if form.kind === 'user'}
			<label><input type="checkbox" bind:checked={form.for_new_users} /> {m.froots_for_new_users()}</label>
		{:else if form.kind === 'workspace'}
			<label><input type="checkbox" bind:checked={form.for_new_users} /> {m.froots_for_new_workspaces()}</label>
		{:else}
			<label>
				{m.froots_first_owner()}
				{#if users.length}
					<select bind:value={form.first_owner}>
						<option value="">{m.froots_choose_owner()}</option>
						{#each users as u (u.id)}<option value={u.id}>{userLabel(u)}</option>{/each}
					</select>
				{:else}
					<input bind:value={form.first_owner} placeholder={m.froots_owner_id()} />
				{/if}
			</label>
		{/if}
		<button type="button" class="primary" onclick={create}>{m.froots_add()}</button>
	</fieldset>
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
	}
	.muted {
		opacity: 0.65;
	}
	.actions {
		display: flex;
		gap: 6px;
	}
	fieldset {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 12px;
		padding: 12px;
		border: 1px solid #8885;
		border-radius: 8px;
	}
	input,
	select {
		padding: 4px 6px;
		font-size: 13px;
		color: inherit;
		background: transparent;
		border: 1px solid #8886;
		border-radius: 6px;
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
	.primary {
		color: white;
		background: #2f6fde;
		border-color: #2f6fde;
	}
</style>
