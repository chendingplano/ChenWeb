<script lang="ts">
	// The Share dialog for owners of a shared folder or file: who may use it, at which level, and
	// whether a folder grant includes its subfolders.
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import ChipPicker from '$lib/components/shared-ui/chip-picker/ChipPicker.svelte';
	import type { ChipValue } from '$lib/components/shared-ui/chip-picker/chip-picker';
	import { filesApi, type Grant, type Loc, type Person } from './explorer-api';
	import { fileErrorText } from './explorer-messages';

	let {
		loc,
		name,
		isFolder,
		anchor,
		darkMode = false,
		onclose
	}: { loc: Loc; name: string; isFolder: boolean; anchor?: DOMRect; darkMode?: boolean; onclose: () => void } = $props();

	type Level = 'view' | 'edit' | 'own';
	let dialog = $state<HTMLDialogElement | undefined>();
	let grants = $state<Grant[]>([]);
	let roles = $state<string[]>([]);
	let error = $state('');
	let kind = $state<'user' | 'role'>('user');
	let query = $state('');
	let people = $state<Person[]>([]);
	let person = $state<Person | null>(null);
	let chosenRoles = $state<ChipValue[]>([]);
	let level = $state<Level>('view');
	let subfolders = $state(true);
	let searchTimer: ReturnType<typeof setTimeout> | undefined;
	const titleID = `fexp-share-${Math.random().toString(36).slice(2)}`;

	const levels = $derived([
		{ value: 'view' as Level, label: m.fexp_level_view() },
		{ value: 'edit' as Level, label: m.fexp_level_edit() },
		{ value: 'own' as Level, label: m.fexp_level_own() }
	]);

	async function reload() {
		try {
			grants = (await filesApi.grants(loc)).grants;
			error = '';
		} catch (e) {
			error = fileErrorText(e);
		}
	}

	onMount(() => {
		dialog?.showModal();
		void reload();
		filesApi
			.roles()
			.then((r) => (roles = r.roles))
			.catch(() => {});
	});

	function search() {
		clearTimeout(searchTimer);
		person = null;
		if (query.trim().length < 2) {
			people = [];
			return;
		}
		searchTimer = setTimeout(async () => {
			try {
				people = (await filesApi.people(query.trim())).people;
				error = '';
			} catch (e) {
				error = fileErrorText(e);
			}
		}, 300);
	}

	async function change(grant: Grant, nextLevel: Level, nextSubfolders: boolean) {
		try {
			await filesApi.addGrant(loc, grant.principal_type, grant.principal, nextLevel, nextSubfolders);
			await reload();
		} catch (e) {
			error = fileErrorText(e);
			await reload();
		}
	}

	async function remove(grant: Grant) {
		try {
			await filesApi.removeGrant(grant.id);
			await reload();
		} catch (e) {
			error = fileErrorText(e);
		}
	}

	async function add() {
		const principals = kind === 'user' ? (person ? [person.id] : []) : chosenRoles.map(String);
		try {
			for (const principal of principals) {
				await filesApi.addGrant(loc, kind, principal, level, isFolder && subfolders);
			}
			person = null;
			query = '';
			people = [];
			chosenRoles = [];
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
		<h2 id={titleID}>{m.fexp_share_title({ name })}</h2>
	</header>
	<div class="body">
		{#if error}<p class="error">{error}</p>{/if}
		<table>
			<tbody>
				{#each grants as grant (grant.id)}
					<tr class:inherited={grant.inherited}>
						<td>
							<span class="badge">{grant.principal_type === 'user' ? m.fexp_principal_user() : m.fexp_principal_role()}</span>
							{grant.principal_name}
						</td>
						<td>
							<select
								value={grant.access_level}
								disabled={grant.inherited}
								aria-label={m.fexp_level()}
								onchange={(e) => change(grant, e.currentTarget.value as Level, grant.include_subfolders)}
							>
								{#each levels as option (option.value)}<option value={option.value}>{option.label}</option>{/each}
							</select>
						</td>
						<td>
							{#if grant.inherited}
								<span class="note">{m.fexp_inherited()}</span>
							{:else if isFolder}
								<label>
									<input
										type="checkbox"
										checked={grant.include_subfolders}
										onchange={(e) => change(grant, grant.access_level, e.currentTarget.checked)}
									/>
									{m.fexp_include_subfolders()}
								</label>
							{/if}
						</td>
						<td>
							{#if !grant.inherited}
								<button type="button" class="link" aria-label={m.fexp_remove()} title={m.fexp_remove()} onclick={() => remove(grant)}>×</button>
							{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>

		<fieldset>
			<legend>{m.fexp_add_people()}</legend>
			<div class="row">
				<label><input type="radio" bind:group={kind} value="user" /> {m.fexp_principal_user()}</label>
				<label><input type="radio" bind:group={kind} value="role" /> {m.fexp_principal_role()}</label>
			</div>
			{#if kind === 'user'}
				{#if person}
					<p class="chosen">{person.name} · {person.email} <button type="button" class="link" onclick={() => (person = null)}>×</button></p>
				{:else}
					<input type="search" bind:value={query} oninput={search} placeholder={m.fexp_search_people()} aria-label={m.fexp_search_people()} />
					{#if people.length}
						<ul class="people">
							{#each people as p (p.id)}
								<li><button type="button" class="link" onclick={() => (person = p)}>{p.name} · {p.email}</button></li>
							{/each}
						</ul>
					{/if}
				{/if}
			{:else}
				<ChipPicker options={roles.map((r) => ({ value: r, label: r }))} value={chosenRoles} onChange={(next) => (chosenRoles = next)} {darkMode} />
			{/if}
			<div class="row">
				<select bind:value={level} aria-label={m.fexp_level()}>
					{#each levels as option (option.value)}<option value={option.value}>{option.label}</option>{/each}
				</select>
				{#if isFolder}
					<label><input type="checkbox" bind:checked={subfolders} /> {m.fexp_include_subfolders()}</label>
				{/if}
				<button type="button" class="primary" disabled={kind === 'user' ? !person : !chosenRoles.length} onclick={add}>{m.fexp_add()}</button>
			</div>
		</fieldset>
	</div>
	<footer>
		<button type="button" onclick={close}>{m.fexp_close()}</button>
	</footer>
</dialog>

<style>
	dialog {
		position: fixed;
		box-sizing: border-box;
		width: min(560px, calc(100vw - 16px));
		min-width: min(320px, calc(100vw - 16px));
		min-height: min(260px, calc(100dvh - 16px));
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
		padding: 4px;
		border-bottom: 1px solid #8883;
	}
	tr.inherited {
		opacity: 0.65;
	}
	.badge {
		margin-right: 4px;
		padding: 0 6px;
		font-size: 11px;
		border: 1px solid #8886;
		border-radius: 8px;
	}
	fieldset {
		margin-top: 12px;
		padding: 8px;
		border: 1px solid #8885;
		border-radius: 8px;
	}
	.row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 10px;
		margin: 6px 0;
	}
	input[type='search'],
	select {
		padding: 4px 6px;
		font-size: 12px;
		color: inherit;
		background: transparent;
		border: 1px solid #8886;
		border-radius: 6px;
	}
	input[type='search'] {
		width: 100%;
		box-sizing: border-box;
	}
	.people {
		margin: 4px 0;
		padding: 0;
		list-style: none;
	}
	.link {
		color: inherit;
		background: none;
		border: none;
		cursor: pointer;
		text-align: left;
	}
	.primary {
		padding: 4px 12px;
		color: white;
		background: #2f6fde;
		border: 1px solid #2f6fde;
		border-radius: 6px;
		cursor: pointer;
	}
	.primary:disabled {
		opacity: 0.5;
		cursor: default;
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
