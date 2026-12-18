<script lang="ts">
	// System Admin → Users and access → Assistant spending (openspec assistant-spending-limits).
	// Administrators see what each user spent on the shared key and on their own accounts, set the
	// shared key's default limits and override them for a user. A user's own limits are shown and never
	// changed here.
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { formatUsd, getAdminView, limitText, parseLimit, setDefaultLimits, setOverride, type AdminUser, type AdminView, type Limit } from '$lib/components/shared-ui/assistant-accounts/spending-api';

	let view = $state<AdminView | null>(null);
	let error = $state('');
	let notice = $state('');
	let defaultFive = $state('');
	let defaultWeekly = $state('');
	// The user whose override is being edited, with the text of the two boxes.
	let editing = $state<{ id: string; five: string; weekly: string } | null>(null);

	function show(next: AdminView) {
		view = next;
		defaultFive = limitText(next.default?.five_hour_usd);
		defaultWeekly = limitText(next.default?.weekly_usd);
	}

	async function load() {
		try {
			show(await getAdminView());
			error = '';
		} catch (e) {
			error = e instanceof Error ? e.message : m.aspa_load_failed({ loc: 'MID-20261201-29' });
		}
	}
	onMount(load);

	async function write(action: () => Promise<AdminView>) {
		notice = '';
		try {
			show(await action());
			error = '';
			notice = m.aspa_saved();
			editing = null;
		} catch (e) {
			error = e instanceof Error ? e.message : m.aspa_save_failed({ loc: 'MID-20261201-42' });
		}
	}

	function limitsOf(five: string, weekly: string): Limit | undefined {
		const f = parseLimit(five);
		const w = parseLimit(weekly);
		if (f === undefined || w === undefined) {
			error = m.aspa_limit_invalid({ loc: 'MID-20261201-50' });
			return undefined;
		}
		return { five_hour_usd: f, weekly_usd: w };
	}

	function saveDefault() {
		const limit = limitsOf(defaultFive, defaultWeekly);
		if (limit) void write(() => setDefaultLimits(limit));
	}

	function saveOverride() {
		if (!editing) return;
		const limit = limitsOf(editing.five, editing.weekly);
		if (limit) void write(() => setOverride(editing!.id, limit));
	}

	const who = (u: AdminUser) => (u.name ? `${u.name}${u.email ? ` · ${u.email}` : ''}` : u.email || u.user_id);
	const limitCell = (l: Limit | null | undefined) => `${l?.five_hour_usd == null ? '—' : formatUsd(l.five_hour_usd)} / ${l?.weekly_usd == null ? '—' : formatUsd(l.weekly_usd)}`;
	const ownLimitsCell = (limits: Record<string, Limit> | undefined) => {
		const entries = Object.entries(limits ?? {});
		if (entries.length === 0) return '— / —';
		return entries.map(([assistant, l]) => `${assistant}: ${limitCell(l)}`).join(' · ');
	};
</script>

<div class="page">
	<h1>{m.aspa_title()}</h1>
	<p class="intro">{m.aspa_intro()}</p>
	{#if error}<p class="error">{error}</p>{/if}
	{#if notice}<p class="notice">{notice}</p>{/if}

	<fieldset>
		<legend>{m.aspa_default()}</legend>
		<label>{m.aspa_five_limit()} <input bind:value={defaultFive} inputmode="decimal" autocomplete="off" placeholder={m.aspa_no_limit()} /></label>
		<label>{m.aspa_weekly_limit()} <input bind:value={defaultWeekly} inputmode="decimal" autocomplete="off" placeholder={m.aspa_no_limit()} /></label>
		<button type="button" class="primary" onclick={saveDefault}>{m.aspa_save()}</button>
	</fieldset>

	<table>
		<thead>
			<tr>
				<th>{m.aspa_user()}</th>
				<th>{m.aspa_shared_spent()}</th>
				<th>{m.aspa_shared_limits()}</th>
				<th>{m.aspa_own_spent()}</th>
				<th>{m.aspa_own_limits()}</th>
				<th>{m.aspa_unpriced()}</th>
				<th></th>
			</tr>
		</thead>
		<tbody>
			{#each view?.users ?? [] as u (u.user_id)}
				<tr>
					<td>{who(u)}</td>
					<td>{formatUsd(u.shared_five_hour_usd)} / {formatUsd(u.shared_weekly_usd)}</td>
					{#if editing?.id === u.user_id}
						<td>
							<input class="narrow" bind:value={editing.five} inputmode="decimal" autocomplete="off" aria-label={m.aspa_five_limit()} placeholder={m.aspa_use_default()} />
							<input class="narrow" bind:value={editing.weekly} inputmode="decimal" autocomplete="off" aria-label={m.aspa_weekly_limit()} placeholder={m.aspa_use_default()} />
						</td>
					{:else}
						<td>{limitCell(u.shared_effective)}{#if u.shared_override}<span class="muted"> · {m.aspa_override()}</span>{/if}</td>
					{/if}
					<td>{formatUsd(u.own_five_hour_usd)} / {formatUsd(u.own_weekly_usd)}</td>
					<td>{ownLimitsCell(u.own_limits)}</td>
					<td>{u.unpriced_turns || ''}</td>
					<td class="actions">
						{#if editing?.id === u.user_id}
							<button type="button" onclick={saveOverride}>{m.aspa_save()}</button>
							<button type="button" onclick={() => (editing = null)}>{m.aspa_cancel()}</button>
						{:else}
							<button type="button" onclick={() => (editing = { id: u.user_id, five: limitText(u.shared_override?.five_hour_usd), weekly: limitText(u.shared_override?.weekly_usd) })}>{m.aspa_edit()}</button>
						{/if}
					</td>
				</tr>
			{:else}
				<tr><td colspan="7" class="muted">{m.aspa_none()}</td></tr>
			{/each}
		</tbody>
	</table>
	<p class="muted">{m.aspa_legend()}</p>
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
	input {
		padding: 4px 6px;
		font-size: 13px;
		color: inherit;
		background: transparent;
		border: 1px solid #8886;
		border-radius: 6px;
	}
	.narrow {
		width: 90px;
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
