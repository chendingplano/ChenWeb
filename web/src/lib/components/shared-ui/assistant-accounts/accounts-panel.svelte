<script lang="ts">
	// The Chat Settings tab's "Accounts" group (openspec assistant-accounts): for each assistant,
	// whose account its sessions use, and the user's own subscription or API key.
	import { m } from '$lib/paraglide/messages.js';
	import { onMount } from 'svelte';
	import { getAccounts, removeCredential, setCredential, setMode, type AccountView, type CredentialKind } from './accounts-api';

	let { surface, card, border, muted, text, accent }: { surface: string; card: string; border: string; muted: string; text: string; accent: string } = $props();

	// Assistants with an account choice. A subscription field is offered only where the gateway can use one.
	const ASSISTANTS: Record<string, { name: string; subscription: boolean }> = {
		'claude-code': { name: 'Claude Code', subscription: true },
		codex: { name: 'Codex', subscription: false }
	};

	let accounts = $state<AccountView[]>([]);
	let canStore = $state(true);
	let loaded = $state(false);
	let problem = $state('');
	let busy = $state(false);
	// What the user typed, by assistant and kind. Cleared after saving; never shown again.
	let typed = $state<Record<string, string>>({});

	async function load() {
		try {
			const settings = await getAccounts();
			accounts = settings.accounts.filter((a) => ASSISTANTS[a.assistant]);
			canStore = settings.can_store;
			problem = '';
		} catch (error) {
			problem = error instanceof Error ? error.message : m.acct_load_failed({ loc: 'MID-20261201-31' });
		}
		loaded = true;
	}
	onMount(load);

	async function run(action: () => Promise<unknown>) {
		busy = true;
		try {
			await action();
			problem = '';
			await load();
		} catch (error) {
			problem = error instanceof Error ? error.message : m.acct_save_failed({ loc: 'MID-20261201-44' });
		} finally {
			busy = false;
		}
	}

	const key = (assistant: string, kind: CredentialKind) => `${assistant}:${kind}`;
	const save = (assistant: string, kind: CredentialKind) =>
		run(async () => {
			await setCredential(assistant, kind, typed[key(assistant, kind)] ?? '');
			typed[key(assistant, kind)] = '';
		});
</script>

<div data-cid="r-19" class="rounded-xl p-3" style="background:{surface}; border:1px solid {border};">
	<div class="mb-1 text-xs font-semibold" style="color:{muted};">{m.acct_title()}</div>
	<p class="mb-2 text-xs" style="color:{muted};">{m.acct_hint()}</p>
	{#if loaded && !canStore}
		<p class="mb-2 text-xs" style="color:#DC2626;">{m.acct_cannot_store({ loc: 'MID-20261201-62' })}</p>
	{/if}
	{#if problem}
		<p class="mb-2 text-xs" style="color:#DC2626;">{problem}</p>
	{/if}
	{#each accounts as account (account.assistant)}
		{@const meta = ASSISTANTS[account.assistant]!}
		<div class="mb-3 rounded-lg p-2" style="background:{card}; border:1px solid {border};">
			<div class="mb-1 text-xs font-semibold" style="color:{text};">{meta.name}</div>
			<select
				value={account.mode}
				disabled={busy}
				onchange={(event) => run(() => setMode(account.assistant, event.currentTarget.value as 'system' | 'own'))}
				class="w-full rounded-lg px-2 py-1.5 text-xs"
				style="background:{surface}; color:{text}; border:1px solid {border};"
				aria-label={meta.name}
			>
				<option value="system">{m.acct_mode_system()}</option>
				<option value="own">{m.acct_mode_own()}</option>
			</select>
			{#if account.mode === 'system'}
				<p class="mt-1 text-xs" style="color:{muted};">{m.acct_system_hint()}</p>
			{:else}
				{#each (meta.subscription ? ['subscription', 'api_key'] : ['api_key']) as kind (kind)}
					{@const stored = kind === 'subscription' ? account.subscription : account.api_key}
					<div class="mt-2">
						<label class="block text-xs" style="color:{muted};" for="acct-{account.assistant}-{kind}">
							{kind === 'subscription' ? m.acct_subscription() : m.acct_api_key()}
							<span class="ml-1">{stored ? m.acct_saved({ last: stored.last_four }) : m.acct_not_set()}</span>
						</label>
						<div class="mt-1 flex gap-1">
							<input
								id="acct-{account.assistant}-{kind}"
								type="password"
								autocomplete="off"
								bind:value={typed[key(account.assistant, kind as CredentialKind)]}
								placeholder={kind === 'subscription' ? m.acct_subscription_placeholder() : m.acct_api_key_placeholder()}
								class="min-w-0 flex-1 rounded-lg px-2 py-1 text-xs"
								style="background:{surface}; color:{text}; border:1px solid {border};"
							/>
							<button
								type="button"
								disabled={busy || !canStore || !(typed[key(account.assistant, kind as CredentialKind)] ?? '').trim()}
								onclick={() => save(account.assistant, kind as CredentialKind)}
								class="cursor-pointer rounded-lg px-2 py-1 text-xs font-semibold disabled:opacity-40"
								style="background:{accent}; color:#fff;">{m.acct_save()}</button
							>
							{#if stored}
								<button
									type="button"
									disabled={busy}
									onclick={() => run(() => removeCredential(account.assistant, kind as CredentialKind))}
									class="cursor-pointer rounded-lg px-2 py-1 text-xs"
									style="border:1px solid {border}; color:{text};">{m.acct_remove()}</button
								>
							{/if}
						</div>
					</div>
				{/each}
				<p class="mt-2 text-xs" style="color:{muted};">{meta.subscription ? m.acct_own_hint_claude_code() : m.acct_own_hint_codex()}</p>
			{/if}
		</div>
	{/each}
</div>
