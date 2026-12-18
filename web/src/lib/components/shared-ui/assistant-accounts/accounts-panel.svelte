<script lang="ts">
	// The Chat Settings tab's "Accounts" group (openspec assistant-accounts): for each assistant,
	// whose account its sessions use, and the user's own subscription or API key.
	import { m } from '$lib/paraglide/messages.js';
	import { onDestroy, onMount } from 'svelte';
	import SpendingBlock from './spending-block.svelte';
	import { AccountApiError, getAccounts, removeCredential, setCredential, setMode, signInState, startSignIn, submitSignInCode, type AccountView, type CredentialKind, type SignInStart, type SignInState } from './accounts-api';

	let { surface, card, border, muted, text, accent, reload = 0, onGeminiChange }: { surface: string; card: string; border: string; muted: string; text: string; accent: string; reload?: number; onGeminiChange?: () => void } = $props();

	// Assistants with an account choice. A subscription field is offered only where the gateway can use one.
	// signIn: the subscription is a sign-in the assistant keeps itself (a web address and a code), not a pasted token.
	const ASSISTANTS: Record<string, { name: string; subscription: boolean; signIn: boolean }> = {
		'claude-code': { name: 'Claude Code', subscription: true, signIn: true },
		codex: { name: 'Codex', subscription: true, signIn: true },
		gemini: { name: 'Google Gemini', subscription: true, signIn: true }
	};

	let accounts = $state<AccountView[]>([]);
	let canStore = $state(true);
	let loaded = $state(false);
	let problem = $state('');
	let busy = $state(false);
	// What the user typed, by assistant and kind. Cleared after saving; never shown again.
	let typed = $state<Record<string, string>>({});

	// The sign-in of an assistant that has one: what the user must do, and how far it got.
	let signIns = $state<Record<string, { start?: SignInStart; state?: SignInState }>>({});
	let polling: ReturnType<typeof setInterval> | undefined;
	// The code the user pastes back for an assistant whose sign-in asks for one (Claude Code).
	let codes = $state<Record<string, string>>({});

	let googleProblem = $state('');
	let finishing = $state('');

	async function finishSignIn(assistant: string) {
		finishing = assistant;
		googleProblem = '';
		busy = true;
		try {
			const state = await submitSignInCode(assistant, codes[assistant]?.trim() ?? '');
			if (assistant === 'gemini' && !state.signedIn) throw new Error();
			signIns[assistant] = { state };
			codes[assistant] = '';
			if (assistant === 'gemini') onGeminiChange?.();
			problem = '';
			await load();
		} catch (error) {
			if (assistant === 'gemini') {
				// The CLI can save the login before its completion response fails.
				// Check the saved account once without submitting the code again.
				const state = await signInState(assistant).catch(() => undefined);
				signIns[assistant] = { state };
				codes[assistant] = '';
				if (state?.signedIn) {
					onGeminiChange?.();
					await load();
				} else {
					googleProblem = m.acct_google_retry();
				}
			} else {
				problem = error instanceof Error ? error.message : m.acct_save_failed({ loc: 'MID-20261217-62' });
			}
		} finally {
			finishing = '';
			busy = false;
		}
	}

	async function refreshSignIn(assistant: string) {
		try {
			const state = await signInState(assistant);
			signIns[assistant] = { ...signIns[assistant], state };
			if (state.signedIn && !state.pending && polling) { clearInterval(polling); polling = undefined; await load(); }
		} catch { /* the sign-in line stays as it was */ }
	}

	async function beginSignIn(assistant: string) {
		if (assistant === 'gemini') {
			googleProblem = '';
			codes[assistant] = '';
		}
		busy = true;
		try {
			const start = await startSignIn(assistant);
			signIns[assistant] = { start, state: { signedIn: false, pending: true } };
			problem = '';
			clearInterval(polling);
			if (assistant === 'gemini') onGeminiChange?.();
			if (start.needsCode) { await load(); return; } // the sign-in ends when the user pastes the code
			let tries = 0;
			// Codex saves the sign-in itself once the user has approved in the browser; check every 3 seconds, for 10 minutes.
			polling = setInterval(() => { if (++tries > 200) { clearInterval(polling); polling = undefined; } else void refreshSignIn(assistant); }, 3000);
			await load();
		} catch (error) {
			problem = assistant === 'gemini' && error instanceof AccountApiError && error.status === 404
				? m.acct_google_gateway_missing()
				: error instanceof Error ? error.message : m.acct_save_failed({ loc: 'MID-20261217-98' });
		} finally {
			busy = false;
		}
	}

	onDestroy(() => clearInterval(polling));

	async function load() {
		try {
			const settings = await getAccounts();
			accounts = settings.accounts.filter((a) => ASSISTANTS[a.assistant]);
			canStore = settings.can_store;
			problem = '';
			for (const a of accounts) if (ASSISTANTS[a.assistant]?.signIn && a.subscription && !signIns[a.assistant]?.state) void refreshSignIn(a.assistant);
		} catch (error) {
			problem = error instanceof Error ? error.message : m.acct_load_failed({ loc: 'MID-20261217-14' });
		}
		loaded = true;
	}
	onMount(load);

	async function run(assistant: string, action: () => Promise<unknown>) {
		busy = true;
		try {
			await action();
			if (assistant === 'gemini') googleProblem = '';
			delete signIns[assistant];
			if (assistant === 'gemini') onGeminiChange?.();
			problem = '';
			await load();
		} catch (error) {
			problem = error instanceof Error ? error.message : m.acct_save_failed({ loc: 'MID-20261217-30' });
		} finally {
			busy = false;
		}
	}

	const key = (assistant: string, kind: CredentialKind) => `${assistant}:${kind}`;
	const save = (assistant: string, kind: CredentialKind) =>
		run(assistant, async () => {
			await setCredential(assistant, kind, typed[key(assistant, kind)] ?? '');
			typed[key(assistant, kind)] = '';
		});
</script>

<div data-cid="r-19" class="rounded-xl p-3" style="background:{surface}; border:1px solid {border};">
	<div class="mb-1 text-xs font-semibold" style="color:{muted};">{m.acct_title()}</div>
	<p class="mb-2 text-xs" style="color:{muted};">{m.acct_hint()}</p>
	{#if loaded && !canStore}
		<p class="mb-2 text-xs" style="color:#DC2626;">{m.acct_cannot_store({ loc: 'MID-20261217-48' })}</p>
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
				onchange={(event) => run(account.assistant, () => setMode(account.assistant, event.currentTarget.value as 'system' | 'own'))}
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
				{#if meta.signIn}
					{@const sign = signIns[account.assistant]}
					<div class="mt-2">
						<div class="text-xs" style="color:{muted};">{account.assistant === 'gemini' ? m.acct_google_subscription() : account.assistant === 'claude-code' ? m.acct_claude_subscription() : m.acct_subscription_signin()}
							<span class="ml-1">
								{#if sign?.state?.signedIn}{m.acct_signed_in_as({ who: sign.state.email ?? sign.state.plan ?? '' })}{:else if sign?.state?.pending}{m.acct_signin_pending()}{:else}{m.acct_not_signed_in()}{/if}
							</span>
						</div>
						{#if account.assistant === 'gemini' && googleProblem}
							<p role="alert" class="mt-1 text-xs" style="color:#DC2626;">{googleProblem}</p>
						{/if}
						{#if sign?.start && !sign.state?.signedIn}
							<p class="mt-1 text-xs" style="color:{text};">
								{sign.start.needsCode ? m.acct_signin_steps_code() : m.acct_signin_steps()}
								<a class:block={account.assistant === 'gemini'} class="font-semibold" href={sign.start.verificationUrl} target="_blank" rel="noopener noreferrer" style="color:{accent}; text-decoration:underline;">{account.assistant === 'gemini' ? m.acct_google_link() : sign.start.verificationUrl}</a>
								{#if !sign.start.needsCode}<span class="ml-1 font-mono font-semibold" style="color:{text};">{sign.start.userCode}</span>{/if}
							</p>
							{#if sign.start.needsCode}
								<div class="mt-1 flex gap-1">
									<input
										id="acct-{account.assistant}-code"
										type={account.assistant === 'gemini' ? 'password' : 'text'}
										autocomplete="off"
										bind:value={codes[account.assistant]}
										placeholder={m.acct_signin_code_placeholder()}
										class="min-w-0 flex-1 rounded-lg px-2 py-1 text-xs"
										style="background:{surface}; color:{text}; border:1px solid {border};"
									/>
									<button type="button" disabled={busy || !(codes[account.assistant] ?? '').trim()} onclick={() => finishSignIn(account.assistant)}
										class="cursor-pointer rounded-lg px-2 py-1 text-xs font-semibold disabled:opacity-40" style="background:{accent}; color:#fff;">{finishing === account.assistant ? m.acct_signin_finishing() : m.acct_signin_finish()}</button>
								</div>
							{/if}
						{/if}
						<div class="mt-1 flex gap-1">
							<button type="button" disabled={busy || !canStore} onclick={() => beginSignIn(account.assistant)}
								class="cursor-pointer rounded-lg px-2 py-1 text-xs font-semibold disabled:opacity-40" style="background:{accent}; color:#fff;">{account.assistant === 'gemini' ? (sign?.start ? m.acct_google_restart() : m.acct_google_signin()) : account.assistant === 'claude-code' ? m.acct_signin_button_claude() : m.acct_signin_button()}</button>
							{#if account.subscription}
								<button type="button" disabled={busy} onclick={() => run(account.assistant, () => removeCredential(account.assistant, 'subscription'))}
									class="cursor-pointer rounded-lg px-2 py-1 text-xs" style="border:1px solid {border}; color:{text};">{m.acct_remove()}</button>
							{/if}
						</div>
					</div>
				{/if}
				{#each (account.assistant === 'gemini' && signIns.gemini?.start ? [] : meta.signIn ? ['api_key'] : meta.subscription ? ['subscription', 'api_key'] : ['api_key']) as kind (kind)}
					{@const stored = kind === 'subscription' ? account.subscription : account.api_key}
					<form
						class="mt-2"
						onsubmit={(e) => {
							e.preventDefault();
							if (!busy && canStore && (typed[key(account.assistant, kind as CredentialKind)] ?? '').trim()) {
								void save(account.assistant, kind as CredentialKind);
							}
						}}
					>
						<label class="block text-xs" style="color:{muted};" for="acct-{account.assistant}-{kind}">
							{kind === 'subscription' ? m.acct_subscription() : account.assistant === 'gemini' ? m.acct_google_optional_key() : m.acct_api_key()}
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
								type="submit"
								disabled={busy || !canStore || !(typed[key(account.assistant, kind as CredentialKind)] ?? '').trim()}
								class="cursor-pointer rounded-lg px-2 py-1 text-xs font-semibold disabled:opacity-40"
								style="background:{accent}; color:#fff;">{m.acct_save()}</button
							>
							{#if stored}
								<button
									type="button"
									disabled={busy}
									onclick={() => run(account.assistant, () => removeCredential(account.assistant, kind as CredentialKind))}
									class="cursor-pointer rounded-lg px-2 py-1 text-xs"
									style="border:1px solid {border}; color:{text};">{m.acct_remove()}</button
								>
							{/if}
						</div>
					</form>
				{/each}
				<p class="mt-2 text-xs" style="color:{muted};">{account.assistant === 'gemini' ? m.acct_google_hint() : account.assistant === 'claude-code' ? m.acct_own_hint_claude_code() : meta.signIn ? m.acct_own_hint_codex() : ''}</p>
			{/if}
		</div>
	{/each}
	<SpendingBlock {surface} {card} {border} {muted} {text} {accent} {reload} />
</div>
