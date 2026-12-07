<script lang="ts">
	// The page a Cloud File sync program opens to sign in (openspec cloud-file-sync-service,
	// cloud-file-driver): the signed-in user approves, and the browser goes to the program on this
	// computer with a one-time code. The query carries the program's port, state and PKCE
	// challenge. In code mode (`mode=code`, only a challenge) the program's browser is elsewhere:
	// the page shows the code for the user to paste into the program. A user who is not signed in
	// is sent to the login page and brought back here afterwards.
	import { page } from '$app/state';
	import { m } from '$lib/paraglide/messages.js';
	import { filesApi, FileApiError } from '$lib/components/shared-ui/file-explorer/explorer-api';
	import { fileErrorText } from '$lib/components/shared-ui/file-explorer/explorer-messages';
	import { loginAddress } from '$lib/auth/return-after-login';

	const codeMode = $derived(page.url.searchParams.get('mode') === 'code');
	const port = $derived(Number(page.url.searchParams.get('port') ?? ''));
	const driverState = $derived(page.url.searchParams.get('state') ?? '');
	const challenge = $derived(page.url.searchParams.get('challenge') ?? '');
	const complete = $derived(
		challenge !== '' && (codeMode || (Number.isInteger(port) && port > 0 && driverState !== ''))
	);

	let phase = $state<'ask' | 'working' | 'done' | 'code' | 'cancelled'>('ask');
	let error = $state('');
	let code = $state('');
	let copied = $state(false);

	async function approve() {
		phase = 'working';
		error = '';
		try {
			const res = codeMode
				? await filesApi.approveDevice(0, '', challenge)
				: await filesApi.approveDevice(port, driverState, challenge);
			if (codeMode) {
				code = res.code ?? '';
				phase = 'code';
				return;
			}
			phase = 'done';
			window.location.href = res.redirect ?? '';
		} catch (e) {
			if (e instanceof FileApiError && e.status === 401) {
				window.location.href = loginAddress(page.url.pathname + page.url.search);
				return;
			}
			phase = 'ask';
			error = fileErrorText(e);
		}
	}

	async function copyCode() {
		try {
			await navigator.clipboard.writeText(code);
			copied = true;
		} catch {
			// No clipboard access (plain http): the code stays selectable for copying by hand.
			copied = false;
		}
	}
</script>

<svelte:head><title>{m.sync_authorize_title()}</title></svelte:head>

<main class="flex min-h-screen items-center justify-center bg-muted/30 p-6" data-cid="r-27">
	<section class="w-full max-w-md space-y-4 rounded-lg border bg-background p-6 shadow-sm">
		<h1 class="text-lg font-semibold">{m.sync_authorize_title()}</h1>
		{#if !complete}
			<p class="text-sm text-destructive">{m.sync_authorize_bad_link()}</p>
		{:else if phase === 'done'}
			<p class="text-sm">{m.sync_authorize_done()}</p>
		{:else if phase === 'code'}
			<p class="text-sm">{m.sync_authorize_code_intro()}</p>
			<label class="block space-y-1 text-sm">
				<span class="text-muted-foreground">{m.sync_authorize_code_label()}</span>
				<input
					class="w-full select-all rounded-md border bg-muted/40 px-3 py-2 font-mono text-sm"
					readonly
					value={code}
					onfocus={(e) => e.currentTarget.select()}
				/>
			</label>
			<div class="flex justify-end">
				<button
					type="button"
					class="rounded-md bg-primary px-4 py-2 text-sm text-primary-foreground"
					onclick={copyCode}>{copied ? m.sync_authorize_copied() : m.sync_authorize_copy()}</button
				>
			</div>
		{:else if phase === 'cancelled'}
			<p class="text-sm">{m.sync_authorize_cancelled()}</p>
		{:else}
			<p class="text-sm">{codeMode ? m.sync_authorize_ask_code() : m.sync_authorize_ask()}</p>
			{#if !codeMode}
				<p class="text-sm text-muted-foreground">{m.sync_authorize_port({ port: String(port) })}</p>
			{/if}
			{#if error}
				<p class="text-sm text-destructive" role="alert">{error}</p>
			{/if}
			<div class="flex justify-end gap-2">
				<button
					type="button"
					class="rounded-md border px-4 py-2 text-sm"
					disabled={phase === 'working'}
					onclick={() => (phase = 'cancelled')}>{m.sync_authorize_cancel()}</button
				>
				<button
					type="button"
					class="rounded-md bg-primary px-4 py-2 text-sm text-primary-foreground disabled:opacity-60"
					disabled={phase === 'working'}
					onclick={approve}
					>{phase === 'working' ? m.sync_authorize_working() : m.sync_authorize_approve()}</button
				>
			</div>
		{/if}
	</section>
</main>
